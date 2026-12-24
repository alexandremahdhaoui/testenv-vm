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

package orchestrator

import (
	"slices"
	"strings"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func needsOf(t *testing.T, testenvSpec *v1.Spec, kind, name string) []string {
	t.Helper()
	dag, err := BuildDAG(testenvSpec)
	if err != nil {
		t.Fatalf("BuildDAG() error = %v", err)
	}
	needs := []string{}
	for _, need := range dag.GetNode(v1.ResourceRef{Kind: kind, Name: name}).Dependencies {
		needs = append(needs, need.Kind+"/"+need.Name)
	}
	slices.Sort(needs)
	return needs
}

func TestAMachineNeedsTheMachinesThatDependsOnNames(t *testing.T) {
	testenvSpec := &v1.Spec{Vms: []v1.VMResource{{Name: "client", DependsOn: []string{"server"}}, {Name: "server"}}}

	if needs := needsOf(t, testenvSpec, "vm", "client"); !slices.Equal(needs, []string{"vm/server"}) {
		t.Errorf("needs = %v, want vm/server", needs)
	}
	if needs := needsOf(t, testenvSpec, "vm", "server"); len(needs) != 0 {
		t.Errorf("needs = %v, want none, because the position in the list is not a need", needs)
	}
}

func TestDependsOnRefusesAMachineThatTheSpecDoesNotDeclare(t *testing.T) {
	_, err := BuildDAG(&v1.Spec{Vms: []v1.VMResource{{Name: "client", DependsOn: []string{"sever"}}}})
	if err == nil || !strings.Contains(err.Error(), "vm/client needs vm/sever") {
		t.Errorf("BuildDAG() error = %v, want an error that names vm/client and vm/sever", err)
	}
}

func TestACircleOfNeedsIsRefusedWithEveryResourceOfTheCircle(t *testing.T) {
	_, err := BuildDAG(&v1.Spec{Vms: []v1.VMResource{
		{Name: "a", DependsOn: []string{"b"}},
		{Name: "b", DependsOn: []string{"c"}},
		{Name: "c", DependsOn: []string{"a"}},
	}})
	if err == nil {
		t.Fatal("BuildDAG() accepted a circle")
	}
	for _, need := range []string{"vm/a needs vm/b", "vm/b needs vm/c", "vm/c needs vm/a"} {
		if !strings.Contains(err.Error(), need) {
			t.Errorf("BuildDAG() error = %v, want it to say %q", err, need)
		}
	}
}

func TestAMachineNeedsTheImageWhoseAliasItNames(t *testing.T) {
	testenvSpec := &v1.Spec{
		Images: []v1.ImageResource{{Name: "ubuntu-24-04", Spec: v1.ImageSpec{Source: "ubuntu:24.04", Alias: "base"}}},
		Vms:    []v1.VMResource{{Name: "a", Spec: v1.VMSpec{Disk: v1.DiskSpec{BaseImage: "{{ .Images.base.Path }}"}}}},
	}

	if needs := needsOf(t, testenvSpec, "vm", "a"); !slices.Equal(needs, []string{"image/ubuntu-24-04"}) {
		t.Errorf("needs = %v, want image/ubuntu-24-04", needs)
	}
}

func TestAMachineNeedsEveryResourceInsideATemplateExpression(t *testing.T) {
	for _, expression := range []string{
		`{{ .Keys.ssh.PublicKey }}`,
		`{{- .Keys.ssh.PublicKey -}}`,
		`{{ printf "%s %s" .Env.USER .Keys.ssh.PublicKey }}`,
		`{{ if .Keys.ssh.PublicKey }}yes{{ end }}`,
		`{{ (index .Keys "ssh").PublicKey }}`,
	} {
		testenvSpec := &v1.Spec{
			Keys: []v1.KeyResource{{Name: "ssh"}},
			Vms:  []v1.VMResource{{Name: "a", Spec: v1.VMSpec{CloudInit: v1.CloudInitSpec{Hostname: expression}}}},
		}
		if needs := needsOf(t, testenvSpec, "vm", "a"); !slices.Equal(needs, []string{"key/ssh"}) {
			t.Errorf("%s: needs = %v, want key/ssh", expression, needs)
		}
	}
}

func TestACircleIsRefusedBeforeAnyProviderStarts(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	a, b := smallVM("a", "one", "a"), smallVM("b", "one", "b")
	a["dependsOn"], b["dependsOn"] = []any{"b"}, []any{"a"}

	_, err := createEnv(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{a, b}))

	if err == nil || !strings.Contains(err.Error(), "vm/a needs vm/b") {
		t.Errorf("Create() error = %v, want the circle", err)
	}
	if started := o.manager.List(); len(started) != 0 {
		t.Errorf("providers %v started for a spec that cannot run", started)
	}
}
