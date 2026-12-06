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

// Package webbotauth verifies Web Bot Auth: HTTP Message Signatures (RFC 9421) that agents and crawlers put on
// their requests, with the keys published in the HTTP Message Signatures Directory that Signature-Agent names.
package webbotauth

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	StatusVerified = "verified"
	StatusInvalid  = "invalid"
	StatusUnsigned = "unsigned"

	webBotAuthTag = "web-bot-auth"
	// the clocks of the agent and the WAF may differ a little
	clockSkew = 60
)

type Result struct {
	Status string
	// Agent is the host of the Signature-Agent of a verified request, such as id.casdoor.com
	Agent  string
	KeyId  string
	Reason string
}

func invalid(format string, args ...interface{}) *Result {
	return &Result{Status: StatusInvalid, Reason: fmt.Sprintf(format, args...)}
}

// Verify checks the Web Bot Auth signature of a request that reached the WAF. allowIntranet lets Signature-Agent
// point to a directory on a private address.
func Verify(req *http.Request, allowIntranet bool) *Result {
	signatureInput := strings.Join(req.Header.Values("Signature-Input"), ", ")
	signatureHeader := strings.Join(req.Header.Values("Signature"), ", ")
	if signatureInput == "" && signatureHeader == "" {
		return &Result{Status: StatusUnsigned}
	}

	inputs, err := parseSfDictionary(signatureInput)
	if err != nil {
		return invalid("Signature-Input is malformed: %v", err)
	}
	signatures, err := parseSfDictionary(signatureHeader)
	if err != nil {
		return invalid("Signature is malformed: %v", err)
	}

	var last *Result
	found := false
	for _, input := range inputs {
		if tag, _ := input.Item.param("tag"); tag != webBotAuthTag {
			continue
		}
		found = true
		var signature []byte
		for _, member := range signatures {
			if member.Name == input.Name {
				signature, _ = member.Item.Value.([]byte)
			}
		}
		if signature == nil {
			last = invalid("no Signature for the label: %s", input.Name)
			continue
		}
		last = verifySignature(req, input.Item, signature, allowIntranet)
		if last.Status == StatusVerified {
			return last
		}
	}
	if !found {
		return &Result{Status: StatusUnsigned, Reason: "no signature has the tag web-bot-auth"}
	}
	return last
}

func verifySignature(req *http.Request, input *sfItem, signature []byte, allowIntranet bool) *Result {
	components, ok := input.Value.([]*sfItem)
	if !ok {
		return invalid("the signature parameters must be an inner list")
	}
	created, _ := input.param("created")
	expires, _ := input.param("expires")
	keyId, _ := input.param("keyid")
	alg, _ := input.param("alg")
	createdTime, ok1 := created.(int64)
	expiresTime, ok2 := expires.(int64)
	keyIdText, ok3 := keyId.(string)
	if !ok1 || !ok2 || !ok3 || keyIdText == "" {
		return invalid("the signature needs created, expires and keyid")
	}
	if alg != nil && alg != "ed25519" {
		return invalid("unsupported alg: %v", alg)
	}
	now := time.Now().Unix()
	if createdTime > now+clockSkew {
		return invalid("the signature is created in the future")
	}
	if expiresTime < now-clockSkew {
		return invalid("the signature has expired")
	}

	scheme := "http"
	if req.TLS != nil {
		scheme = "https"
	}
	lines := []string{}
	hasAuthority := false
	agentKey := ""
	coversAgent := false
	for _, component := range components {
		name, ok := component.Value.(string)
		if !ok {
			return invalid("a covered component must be a string")
		}
		value, err := getComponentValue(req, scheme, name, component)
		if err != nil {
			return invalid("%v", err)
		}
		if name == "@authority" {
			hasAuthority = true
		}
		if name == "signature-agent" {
			coversAgent = true
			if key, ok := component.param("key"); ok {
				agentKey, _ = key.(string)
			}
		}
		lines = append(lines, fmt.Sprintf("%s: %s", component.Raw, value))
	}
	if !hasAuthority {
		return invalid("the signature must cover @authority")
	}
	lines = append(lines, fmt.Sprintf(`"@signature-params": %s`, input.Raw))
	base := strings.Join(lines, "\n")

	agentUrl, err := getSignatureAgent(req, agentKey)
	if err != nil {
		return invalid("%v", err)
	}
	if agentUrl == "" {
		return invalid("no Signature-Agent to find the key")
	}
	if !coversAgent {
		return invalid("the signature must cover the Signature-Agent header")
	}

	keys, err := getDirectory(agentUrl, allowIntranet)
	if err != nil {
		return invalid("%v", err)
	}
	publicKey, ok := keys[keyIdText]
	if !ok {
		return invalid("the directory of %s has no key: %s", agentUrl, keyIdText)
	}
	if !ed25519.Verify(publicKey, []byte(base), signature) {
		return invalid("the signature doesn't match")
	}

	agentHost := agentUrl
	if u, err := url.Parse(agentUrl); err == nil && u.Host != "" {
		agentHost = strings.ToLower(u.Host)
	}
	return &Result{Status: StatusVerified, Agent: agentHost, KeyId: keyIdText}
}

func getAuthority(scheme string, host string) string {
	host = strings.ToLower(host)
	if hostname, port, err := net.SplitHostPort(host); err == nil {
		if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
			return hostname
		}
	}
	return host
}

// getComponentValue is the value of a covered component in the signature base (RFC 9421 section 2)
func getComponentValue(req *http.Request, scheme string, name string, component *sfItem) (string, error) {
	for _, p := range component.Params {
		if p.Name != "key" {
			return "", fmt.Errorf("unsupported parameter of the component %s: %s", name, p.Name)
		}
	}
	authority := getAuthority(scheme, req.Host)
	switch name {
	case "@authority":
		return authority, nil
	case "@method":
		return strings.ToUpper(req.Method), nil
	case "@scheme":
		return scheme, nil
	case "@path":
		path := req.URL.EscapedPath()
		if path == "" {
			path = "/"
		}
		return path, nil
	case "@query":
		return "?" + req.URL.RawQuery, nil
	case "@request-target":
		return req.RequestURI, nil
	case "@target-uri":
		return fmt.Sprintf("%s://%s%s", scheme, authority, req.RequestURI), nil
	}
	if strings.HasPrefix(name, "@") {
		return "", fmt.Errorf("unsupported derived component: %s", name)
	}

	values := req.Header.Values(name)
	if len(values) == 0 {
		return "", fmt.Errorf("the covered header %s is missing", name)
	}
	for i := range values {
		values[i] = strings.TrimSpace(values[i])
	}
	value := strings.Join(values, ", ")
	if key, ok := component.param("key"); ok {
		members, err := parseSfDictionary(value)
		if err != nil {
			return "", fmt.Errorf("the header %s isn't a dictionary: %v", name, err)
		}
		for _, member := range members {
			if member.Name == key {
				return member.Item.Raw, nil
			}
		}
		return "", fmt.Errorf("the header %s has no member %v", name, key)
	}
	return value, nil
}

// getSignatureAgent reads the URI in Signature-Agent: the member that the signature covers, or the header as a
// string in the older form of the draft
func getSignatureAgent(req *http.Request, key string) (string, error) {
	header := strings.Join(req.Header.Values("Signature-Agent"), ", ")
	if header == "" {
		return "", nil
	}
	if key == "" {
		item, err := parseSfItem(header)
		if err == nil {
			if s, ok := item.Value.(string); ok {
				return s, nil
			}
		}
	}
	members, err := parseSfDictionary(header)
	if err != nil {
		return "", fmt.Errorf("Signature-Agent is malformed: %v", err)
	}
	for _, member := range members {
		if key == "" || member.Name == key {
			s, ok := member.Item.Value.(string)
			if !ok {
				return "", fmt.Errorf("the members of Signature-Agent must be strings")
			}
			return s, nil
		}
	}
	return "", fmt.Errorf("Signature-Agent has no member %s", key)
}

// getEd25519Thumbprint is the JWK SHA-256 thumbprint (RFC 7638, RFC 8037 appendix A.3) that Web Bot Auth uses as keyid
func getEd25519Thumbprint(publicKey []byte) string {
	x := base64.RawURLEncoding.EncodeToString(publicKey)
	hash := sha256.Sum256([]byte(fmt.Sprintf(`{"crv":"Ed25519","kty":"OKP","x":"%s"}`, x)))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}
