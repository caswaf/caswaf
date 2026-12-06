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

package rule

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/casbin/caswaf/conf"
	"github.com/casbin/caswaf/object"
	"github.com/casbin/caswaf/webbotauth"
)

// WebBotAuthRule matches requests by their Web Bot Auth signature: "is verified / invalid / unsigned", or "is in"
// a list of Signature-Agent hosts whose signatures are verified
type WebBotAuthRule struct{}

func isAgentInList(agent string, list string) bool {
	for _, item := range strings.Split(list, ",") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if agent == item || (strings.HasPrefix(item, "*.") && strings.HasSuffix(agent, item[1:])) {
			return true
		}
	}
	return false
}

func (r *WebBotAuthRule) checkRule(expressions []*object.Expression, req *http.Request) (*RuleResult, error) {
	result := webbotauth.Verify(req, conf.GetConfigBool("webBotAuthAllowIntranet"))
	status := result.Status
	if result.Agent != "" {
		status = fmt.Sprintf("%s (%s)", status, result.Agent)
	}
	if result.Reason != "" {
		status = fmt.Sprintf("%s: %s", status, result.Reason)
	}

	for _, expression := range expressions {
		reason := fmt.Sprintf("expression matched: \"%s %s %s\"", status, expression.Operator, expression.Value)
		value := strings.ToLower(strings.TrimSpace(expression.Value))
		switch expression.Operator {
		case "is":
			if result.Status == value {
				return &RuleResult{Reason: reason}, nil
			}
		case "is not":
			if result.Status != value {
				return &RuleResult{Reason: reason}, nil
			}
		case "is in":
			if result.Status == webbotauth.StatusVerified && isAgentInList(result.Agent, value) {
				return &RuleResult{Reason: reason}, nil
			}
		case "is not in":
			if result.Status != webbotauth.StatusVerified || !isAgentInList(result.Agent, value) {
				return &RuleResult{Reason: reason}, nil
			}
		default:
			return nil, fmt.Errorf("unknown operator of the Web Bot Auth rule: %s", expression.Operator)
		}
	}
	return nil, nil
}
