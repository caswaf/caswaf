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
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// a small parser of the Structured Field Values of RFC 8941, enough for Signature-Input, Signature and
// Signature-Agent. Every item keeps its raw text, which the signature base of RFC 9421 repeats.

type sfParam struct {
	Name  string
	Value interface{}
}

type sfItem struct {
	Value  interface{} // string, sfToken, int64, float64, []byte, bool, or []*sfItem for an inner list
	Params []sfParam
	Raw    string
}

type sfToken string

type sfMember struct {
	Name string
	Item *sfItem
}

func (item *sfItem) param(name string) (interface{}, bool) {
	for _, p := range item.Params {
		if p.Name == name {
			return p.Value, true
		}
	}
	return nil, false
}

type sfParser struct {
	s   string
	pos int
}

func (p *sfParser) skipSpaces() {
	for p.pos < len(p.s) && p.s[p.pos] == ' ' {
		p.pos++
	}
}

func (p *sfParser) skipOws() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *sfParser) peek() byte {
	if p.pos < len(p.s) {
		return p.s[p.pos]
	}
	return 0
}

func parseSfDictionary(s string) ([]sfMember, error) {
	p := &sfParser{s: strings.TrimSpace(s)}
	members := []sfMember{}
	for p.pos < len(p.s) {
		name, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		var item *sfItem
		if p.peek() == '=' {
			p.pos++
			item, err = p.parseItemOrInnerList()
			if err != nil {
				return nil, err
			}
		} else {
			start := p.pos
			params, err := p.parseParams()
			if err != nil {
				return nil, err
			}
			item = &sfItem{Value: true, Params: params, Raw: p.s[start:p.pos]}
		}
		replaced := false
		for i := range members {
			if members[i].Name == name {
				members[i].Item = item
				replaced = true
			}
		}
		if !replaced {
			members = append(members, sfMember{Name: name, Item: item})
		}

		p.skipOws()
		if p.pos >= len(p.s) {
			break
		}
		if p.peek() != ',' {
			return nil, fmt.Errorf("expected a comma at %d", p.pos)
		}
		p.pos++
		p.skipOws()
		if p.pos >= len(p.s) {
			return nil, fmt.Errorf("trailing comma")
		}
	}
	return members, nil
}

func parseSfItem(s string) (*sfItem, error) {
	p := &sfParser{s: strings.TrimSpace(s)}
	item, err := p.parseItemOrInnerList()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.s) {
		return nil, fmt.Errorf("unexpected text after the item")
	}
	return item, nil
}

func (p *sfParser) parseItemOrInnerList() (*sfItem, error) {
	start := p.pos
	if p.peek() != '(' {
		value, err := p.parseBareItem()
		if err != nil {
			return nil, err
		}
		params, err := p.parseParams()
		if err != nil {
			return nil, err
		}
		return &sfItem{Value: value, Params: params, Raw: p.s[start:p.pos]}, nil
	}

	p.pos++
	items := []*sfItem{}
	for {
		p.skipSpaces()
		if p.peek() == ')' {
			p.pos++
			break
		}
		if p.pos >= len(p.s) {
			return nil, fmt.Errorf("unterminated inner list")
		}
		itemStart := p.pos
		value, err := p.parseBareItem()
		if err != nil {
			return nil, err
		}
		params, err := p.parseParams()
		if err != nil {
			return nil, err
		}
		items = append(items, &sfItem{Value: value, Params: params, Raw: p.s[itemStart:p.pos]})
		if c := p.peek(); c != ' ' && c != ')' {
			return nil, fmt.Errorf("expected a space or ) at %d", p.pos)
		}
	}
	params, err := p.parseParams()
	if err != nil {
		return nil, err
	}
	return &sfItem{Value: items, Params: params, Raw: p.s[start:p.pos]}, nil
}

func (p *sfParser) parseParams() ([]sfParam, error) {
	params := []sfParam{}
	for p.peek() == ';' {
		p.pos++
		p.skipSpaces()
		name, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		var value interface{} = true
		if p.peek() == '=' {
			p.pos++
			value, err = p.parseBareItem()
			if err != nil {
				return nil, err
			}
		}
		params = append(params, sfParam{Name: name, Value: value})
	}
	return params, nil
}

func (p *sfParser) parseKey() (string, error) {
	start := p.pos
	c := p.peek()
	if !(c >= 'a' && c <= 'z') && c != '*' {
		return "", fmt.Errorf("a key must start with a lowercase letter or * at %d", p.pos)
	}
	for p.pos < len(p.s) {
		c = p.s[p.pos]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == '*' {
			p.pos++
		} else {
			break
		}
	}
	return p.s[start:p.pos], nil
}

func (p *sfParser) parseBareItem() (interface{}, error) {
	c := p.peek()
	switch {
	case c == '"':
		return p.parseString()
	case c == ':':
		end := strings.IndexByte(p.s[p.pos+1:], ':')
		if end < 0 {
			return nil, fmt.Errorf("unterminated byte sequence")
		}
		data, err := base64.StdEncoding.DecodeString(p.s[p.pos+1 : p.pos+1+end])
		if err != nil {
			return nil, fmt.Errorf("invalid byte sequence: %v", err)
		}
		p.pos += end + 2
		return data, nil
	case c == '?':
		if p.pos+1 < len(p.s) && (p.s[p.pos+1] == '0' || p.s[p.pos+1] == '1') {
			p.pos += 2
			return p.s[p.pos-1] == '1', nil
		}
		return nil, fmt.Errorf("invalid boolean")
	case c == '-' || (c >= '0' && c <= '9'):
		start := p.pos
		p.pos++
		for p.pos < len(p.s) && ((p.s[p.pos] >= '0' && p.s[p.pos] <= '9') || p.s[p.pos] == '.') {
			p.pos++
		}
		text := p.s[start:p.pos]
		if strings.Contains(text, ".") {
			return strconv.ParseFloat(text, 64)
		}
		return strconv.ParseInt(text, 10, 64)
	case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '*':
		start := p.pos
		for p.pos < len(p.s) && strings.IndexByte(" ,;()=\"\t", p.s[p.pos]) < 0 {
			p.pos++
		}
		return sfToken(p.s[start:p.pos]), nil
	}
	return nil, fmt.Errorf("unexpected character at %d", p.pos)
}

func (p *sfParser) parseString() (string, error) {
	var sb strings.Builder
	p.pos++
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		p.pos++
		switch {
		case c == '\\':
			if p.pos >= len(p.s) || (p.s[p.pos] != '"' && p.s[p.pos] != '\\') {
				return "", fmt.Errorf("invalid escape in a string")
			}
			sb.WriteByte(p.s[p.pos])
			p.pos++
		case c == '"':
			return sb.String(), nil
		case c < 0x20 || c > 0x7e:
			return "", fmt.Errorf("invalid character in a string")
		default:
			sb.WriteByte(c)
		}
	}
	return "", fmt.Errorf("unterminated string")
}
