// Copyright 2026 The casbin Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package webbotauth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	directoryPath      = "/.well-known/http-message-signatures-directory"
	directoryMediaType = "application/http-message-signatures-directory+json"
	directoryMaxSize   = 1 << 20
	directoryCacheSize = 1000
	directoryTtl       = time.Hour
	directoryFailTtl   = 5 * time.Minute
)

type directoryEntry struct {
	keys    map[string]ed25519.PublicKey
	err     error
	expires time.Time
}

var (
	directoryCache     = map[string]*directoryEntry{}
	directoryCacheLock sync.Mutex
	// at most a few fetches at a time, so a flood of requests naming new agents can't use up the WAF
	directoryFetchSlots = make(chan struct{}, 8)
)

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
}

func isPrivateIp(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) ||
		// carrier-grade NAT, used by some clouds for metadata and internal services
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64)
}

func getHttpClient(allowIntranet bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if !allowIntranet {
		dialer.Control = func(network string, address string, c syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || isPrivateIp(ip) {
				return fmt.Errorf("the directory is on a private address: %s", host)
			}
			return nil
		}
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network string, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, address)
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
				return fmt.Errorf("unsupported redirect: %s", req.URL.Scheme)
			}
			return nil
		},
	}
}

func getDirectoryUrl(agentUrl string) (string, error) {
	u, err := url.Parse(agentUrl)
	if err != nil {
		return "", fmt.Errorf("Signature-Agent isn't a URL: %s", agentUrl)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("unsupported Signature-Agent scheme: %s", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("Signature-Agent has no host: %s", agentUrl)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = directoryPath
	}
	u.Fragment = ""
	return u.String(), nil
}

func fetchDirectory(directoryUrl string, allowIntranet bool) (map[string]ed25519.PublicKey, error) {
	select {
	case directoryFetchSlots <- struct{}{}:
		defer func() { <-directoryFetchSlots }()
	default:
		return nil, fmt.Errorf("too many directories are being fetched")
	}

	req, err := http.NewRequest("GET", directoryUrl, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", directoryMediaType+", application/json")
	resp, err := getHttpClient(allowIntranet).Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch the directory %s: %v", directoryUrl, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the directory %s returned %d", directoryUrl, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, directoryMaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > directoryMaxSize {
		return nil, fmt.Errorf("the directory %s is too large", directoryUrl)
	}

	var directory struct {
		Keys []jwk `json:"keys"`
	}
	if err = json.Unmarshal(body, &directory); err != nil {
		return nil, fmt.Errorf("the directory %s isn't a JWK set: %v", directoryUrl, err)
	}
	keys := map[string]ed25519.PublicKey{}
	for _, key := range directory.Keys {
		if key.Kty != "OKP" || key.Crv != "Ed25519" {
			continue
		}
		x, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(key.X, "="))
		if err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		keys[getEd25519Thumbprint(x)] = ed25519.PublicKey(x)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("the directory %s has no Ed25519 key", directoryUrl)
	}
	return keys, nil
}

// getDirectory gets the keys in the directory of a Signature-Agent by their JWK thumbprints, cached for an hour
func getDirectory(agentUrl string, allowIntranet bool) (map[string]ed25519.PublicKey, error) {
	directoryUrl, err := getDirectoryUrl(agentUrl)
	if err != nil {
		return nil, err
	}
	cacheKey := fmt.Sprintf("%t|%s", allowIntranet, directoryUrl)

	directoryCacheLock.Lock()
	entry, ok := directoryCache[cacheKey]
	directoryCacheLock.Unlock()
	if ok && time.Now().Before(entry.expires) {
		return entry.keys, entry.err
	}

	keys, err := fetchDirectory(directoryUrl, allowIntranet)
	ttl := directoryTtl
	if err != nil {
		ttl = directoryFailTtl
	}

	directoryCacheLock.Lock()
	defer directoryCacheLock.Unlock()
	if len(directoryCache) >= directoryCacheSize {
		now := time.Now()
		for key, e := range directoryCache {
			if now.After(e.expires) {
				delete(directoryCache, key)
			}
		}
		if len(directoryCache) >= directoryCacheSize {
			for key := range directoryCache {
				delete(directoryCache, key)
				break
			}
		}
	}
	directoryCache[cacheKey] = &directoryEntry{keys: keys, err: err, expires: time.Now().Add(ttl)}
	return keys, err
}
