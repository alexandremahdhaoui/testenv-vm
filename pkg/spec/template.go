// Copyright 2025 Alexandre Mahdhaoui
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package spec

import (
	"bytes"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"text/template"
)

type TemplateContext struct {
	Keys             map[string]KeyTemplateData
	Networks         map[string]NetworkTemplateData
	VMs              map[string]VMTemplateData
	Images           map[string]ImageTemplateData
	DefaultBaseImage string
	Env              map[string]string
}

type KeyTemplateData struct {
	PublicKey      string
	PrivateKeyPath string
	PublicKeyPath  string
	Fingerprint    string
}

type NetworkTemplateData struct {
	Name          string
	IP            string
	CIDR          string
	InterfaceName string
	UUID          string
}

type VMTemplateData struct {
	Name       string
	IP         string
	MAC        string
	SSHCommand string
}

type ImageTemplateData struct {
	Path string
	Name string
}

func NewTemplateContext() *TemplateContext {
	return &TemplateContext{
		Keys:     make(map[string]KeyTemplateData),
		Networks: make(map[string]NetworkTemplateData),
		VMs:      make(map[string]VMTemplateData),
		Images:   make(map[string]ImageTemplateData),
		Env:      make(map[string]string),
	}
}

var hyphenKeyPattern = regexp.MustCompile(`\.(Keys|Networks|VMs|Images)\.([a-zA-Z0-9][a-zA-Z0-9_-]*[a-zA-Z0-9_-])\.(\w+)`)

func preprocessTemplate(tmpl string) string {
	return hyphenKeyPattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		parts := hyphenKeyPattern.FindStringSubmatch(match)
		if len(parts) != 4 {
			return match
		}
		category, name, field := parts[1], parts[2], parts[3]
		if strings.Contains(name, "-") {
			return fmt.Sprintf(`(index .%s "%s").%s`, category, name, field)
		}
		return match
	})
}

func RenderString(tmpl string, ctx *TemplateContext) (string, error) {
	if !strings.Contains(tmpl, "{{") {
		return tmpl, nil
	}

	t, err := template.New("tmpl").Parse(preprocessTemplate(tmpl))
	if err != nil {
		return "", fmt.Errorf("failed to parse template %q: %w", tmpl, err)
	}

	var buf bytes.Buffer
	if err := t.Execute(&buf, ctx); err != nil {
		return "", fmt.Errorf("failed to execute template %q: %w", tmpl, err)
	}

	return buf.String(), nil
}

func RenderSpec(spec interface{}, ctx *TemplateContext) error {
	return renderValue(reflect.ValueOf(spec), ctx)
}

func renderValue(v reflect.Value, ctx *TemplateContext) error {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return renderValue(v.Elem(), ctx)

	case reflect.String:
		if v.CanSet() {
			rendered, err := RenderString(v.String(), ctx)
			if err != nil {
				return err
			}
			v.SetString(rendered)
		}

	case reflect.Struct:
		for i := range v.NumField() {
			if err := renderValue(v.Field(i), ctx); err != nil {
				return err
			}
		}

	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			if err := renderValue(v.Index(i), ctx); err != nil {
				return err
			}
		}

	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			rendered, err := renderMapValue(iter.Value(), ctx)
			if err != nil {
				return err
			}
			if rendered != nil {
				v.SetMapIndex(iter.Key(), reflect.ValueOf(rendered))
			}
		}
	}

	return nil
}

func renderMapValue(v reflect.Value, ctx *TemplateContext) (interface{}, error) {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return nil, nil
		}
		return renderMapValue(v.Elem(), ctx)

	case reflect.String:
		rendered, err := RenderString(v.String(), ctx)
		if err != nil {
			return nil, err
		}
		return rendered, nil

	case reflect.Map:
		newMap := reflect.MakeMap(v.Type())
		iter := v.MapRange()
		for iter.Next() {
			renderedVal, err := renderMapValue(iter.Value(), ctx)
			if err != nil {
				return nil, err
			}
			if renderedVal != nil {
				newMap.SetMapIndex(iter.Key(), reflect.ValueOf(renderedVal))
			} else {
				newMap.SetMapIndex(iter.Key(), iter.Value())
			}
		}
		return newMap.Interface(), nil

	case reflect.Slice:
		newSlice := reflect.MakeSlice(v.Type(), v.Len(), v.Cap())
		for i := range v.Len() {
			renderedElem, err := renderMapValue(v.Index(i), ctx)
			if err != nil {
				return nil, err
			}
			if renderedElem != nil {
				newSlice.Index(i).Set(reflect.ValueOf(renderedElem))
			} else {
				newSlice.Index(i).Set(v.Index(i))
			}
		}
		return newSlice.Interface(), nil

	default:
		return nil, nil
	}
}
