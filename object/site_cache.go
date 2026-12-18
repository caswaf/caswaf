// Copyright 2023 The casbin Authors. All Rights Reserved.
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

package object

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/casdoor/casdoor-go-sdk/casdoorsdk"
)

var siteMap = map[string]*Site{}
var certMap = map[string]*Cert{}
var healthCheckNeededDomains []string

func InitSiteMap() {
	retryAtStartup("refreshSiteMap()", refreshSiteMap)
}

func getCasdoorCertMap() (map[string]*casdoorsdk.Cert, error) {
	certs, err := casdoorsdk.GetCerts()
	if err != nil {
		return nil, fmt.Errorf("casdoorsdk.GetCerts() error: %s", err.Error())
	}

	res := map[string]*casdoorsdk.Cert{}
	for _, cert := range certs {
		res[cert.Name] = cert
	}
	return res, nil
}

func getCasdoorApplicationMap() (map[string]*casdoorsdk.Application, error) {
	casdoorCertMap, err := getCasdoorCertMap()
	if err != nil {
		return nil, err
	}

	applications, err := casdoorsdk.GetOrganizationApplications()
	if err != nil {
		return nil, fmt.Errorf("casdoorsdk.GetOrganizationApplications() error: %s", err.Error())
	}

	res := map[string]*casdoorsdk.Application{}
	for _, application := range applications {
		if application.Cert != "" {
			if cert, ok := casdoorCertMap[application.Cert]; ok {
				application.CertObj = cert
			}
		}

		res[application.Name] = application
	}
	return res, nil
}

const casdoorApplicationMapInterval = time.Minute

var (
	casdoorApplicationMap        map[string]*casdoorsdk.Application
	casdoorApplicationMapTime    time.Time
	casdoorApplicationMapLoading bool
	casdoorApplicationMapMutex   sync.Mutex
)

func loadCasdoorApplicationMap() {
	applicationMap, err := getCasdoorApplicationMap()

	casdoorApplicationMapMutex.Lock()
	defer casdoorApplicationMapMutex.Unlock()
	casdoorApplicationMapLoading = false
	casdoorApplicationMapTime = time.Now()
	if err != nil {
		fmt.Println(err)
		return
	}
	casdoorApplicationMap = applicationMap
}

// getCachedCasdoorApplicationMap asks Casdoor only when a site uses its login, and in the background except the first
// time, as listing the applications of a large Casdoor takes many seconds and the site map must not wait for it
func getCachedCasdoorApplicationMap(sites []*Site) map[string]*casdoorsdk.Application {
	casdoorApplicationMapMutex.Lock()
	applicationMap := casdoorApplicationMap
	used := false
	missing := false
	for _, site := range sites {
		if site.CasdoorApplication != "" {
			used = true
			if applicationMap[site.CasdoorApplication] == nil {
				missing = true
			}
		}
	}

	elapsed := time.Since(casdoorApplicationMapTime)
	needed := (missing && elapsed > casdoorApplicationMapInterval/6) || (used && elapsed > casdoorApplicationMapInterval)
	if !needed || casdoorApplicationMapLoading {
		casdoorApplicationMapMutex.Unlock()
		return applicationMap
	}
	casdoorApplicationMapLoading = true
	isFirstLoad := casdoorApplicationMapTime.IsZero()
	casdoorApplicationMapMutex.Unlock()

	if !isFirstLoad {
		go loadCasdoorApplicationMap()
		return applicationMap
	}

	loadCasdoorApplicationMap()
	casdoorApplicationMapMutex.Lock()
	defer casdoorApplicationMapMutex.Unlock()
	return casdoorApplicationMap
}

func refreshSiteMap() error {
	newSiteMap := map[string]*Site{}
	newHealthCheckNeededDomains := make([]string, 0)
	sites, err := GetGlobalSites()
	if err != nil {
		return err
	}

	applicationMap := getCachedCasdoorApplicationMap(sites)

	newCertMap, err := getCertMap()
	if err != nil {
		return err
	}

	for _, site := range sites {
		if applicationMap != nil {
			if site.CasdoorApplication != "" && site.ApplicationObj == nil {
				if v, ok2 := applicationMap[site.CasdoorApplication]; ok2 {
					site.ApplicationObj = v
				}
			}
		}

		if site.Domain != "" && site.PublicIp == "" {
			go func(site *Site) {
				site.PublicIp = resolveDomainToIp(site.Domain)
				_, err = UpdateSiteNoRefresh(site.GetId(), site, "public_ip")
				if err != nil {
					fmt.Printf("UpdateSiteNoRefresh() error: %v\n", err)
				}
			}(site)
		}

		newSiteMap[strings.ToLower(site.Domain)] = site
		if !shouldStopHealthCheck(site) {
			newHealthCheckNeededDomains = append(newHealthCheckNeededDomains, strings.ToLower(site.Domain))
		}
		for _, domain := range site.OtherDomains {
			if domain != "" {
				newSiteMap[strings.ToLower(domain)] = site
			}
		}
	}

	siteMap = newSiteMap
	certMap = newCertMap
	healthCheckNeededDomains = newHealthCheckNeededDomains
	return nil
}

// GetSiteByDomain returns the site of a host, or of a wildcard domain like *.example.com among
// the site domains, which covers the hosts one level below it.
func GetSiteByDomain(domain string) *Site {
	domain = strings.ToLower(domain)
	if site, ok := siteMap[domain]; ok {
		return site
	}

	if i := strings.Index(domain, "."); i > 0 {
		if site, ok := siteMap["*"+domain[i:]]; ok {
			return site
		}
	}
	return nil
}
