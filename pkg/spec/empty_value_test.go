//go:build unit

// Copyright 2026 Alexandre Mahdhaoui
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
	"strings"
	"testing"
)

func contextWithAnEmptyAddress() *TemplateContext {
	ctx := NewTemplateContext()
	ctx.VMs["a"] = VMTemplateData{Name: "a"}
	ctx.Keys["with-hyphen"] = KeyTemplateData{PublicKey: "ssh-ed25519 AAAA"}
	ctx.Env["SET"] = "x"
	return ctx
}

func TestATemplateThatPrintsNothingIsAnError(t *testing.T) {
	for template, name := range map[string]string{
		`{{ .VMs.a.IP }}`: `.VMs.a.IP`,
		`x {{ if .Env.SET }}{{ .VMs.a.IP }}{{ end }}`:              `.VMs.a.IP`,
		`{{ range .VMs }}{{ .IP }}{{ end }}`:                       `.IP`,
		`{{ .VMs.nobody.IP }}`:                                     `nobody`,
		`{{ .Env.UNSET }}`:                                         `UNSET`,
		`{{ (index .Keys "no-body").PublicKey }}`:                  `no-body`,
		`{{ .Keys.no-body.PublicKey }}`:                            `no-body`,
		`{{ .DefaultBaseImage }}`:                                  `.DefaultBaseImage`,
		`{{ if .VMs.a.IP }}x{{ else }}{{ .VMs.a.IP }}{{ end }}`:    `.VMs.a.IP`,
		`{{ with .VMs.a.IP }}x{{ else }}{{ .VMs.a.IP }}{{ end }}`:  `.VMs.a.IP`,
		`{{ range .Networks }}x{{ else }}{{ .VMs.a.IP }}{{ end }}`: `.VMs.a.IP`,
		`{{ if .Env.UNSET }}x{{ end }}`:                            `{{ if index .Env "NAME" }}`,
	} {
		rendered, err := RenderString(template, contextWithAnEmptyAddress())
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("RenderString(%s) = %q, %v, want an error that names %s", template, rendered, err, name)
		}
	}
}

func TestATemplateMayAskWhetherAValueIsEmpty(t *testing.T) {
	for template, want := range map[string]string{
		`a{{ if .VMs.a.IP }}{{ .VMs.a.IP }}{{ end }}`:           "a",
		`{{ $x := .VMs.a.IP }}{{ .Env.SET }}`:                   "x",
		`a{{ if index .Env "UNSET" }}{{ .Env.UNSET }}{{ end }}`: "a",
		`{{/* nothing */}}`:                                     "",
		`{{ .Keys.with-hyphen.PublicKey }} .Keys.a-b.c`:         "ssh-ed25519 AAAA .Keys.a-b.c",
		`{{ range $name, $key := .Keys }}{{ $name }}{{ end }}`:  "with-hyphen",
	} {
		rendered, err := RenderString(template, contextWithAnEmptyAddress())
		if err != nil || rendered != want {
			t.Errorf("RenderString(%s) = %q, %v, want %q", template, rendered, err, want)
		}
	}
}
