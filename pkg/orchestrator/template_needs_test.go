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
	"bytes"
	"context"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func specWithHostname(hostname string) *v1.Spec {
	return &v1.Spec{
		Keys:     []v1.KeyResource{{Name: "ssh"}, {Name: "with-hyphen"}},
		Networks: []v1.NetworkResource{{Name: "n1"}, {Name: "n2"}},
		Images:   []v1.ImageResource{{Name: "i1"}, {Name: "i2"}},
		Vms:      []v1.VMResource{{Name: "a", Spec: v1.VMSpec{CloudInit: v1.CloudInitSpec{Hostname: hostname}}}, {Name: "b"}},
	}
}

func TestAMachineNeedsWhatTheParsedTemplateNames(t *testing.T) {
	bothKeys := []string{"key/ssh", "key/with-hyphen"}
	bothNetworks := []string{"network/n1", "network/n2"}
	for template, want := range map[string][]string{
		`{{ range .Keys }}{{ .PublicKey }}{{ end }}`:                                        bothKeys,
		`{{ range $name, $key := .Keys }}{{ $name }}{{ end }}`:                              bothKeys,
		`{{ with .Keys }}{{ .ssh.PublicKey }}{{ end }}`:                                     bothKeys,
		`{{ $keys := .Keys }}{{ $keys.ssh.PublicKey }}`:                                     bothKeys,
		`{{ (.Keys).ssh.PublicKey }}`:                                                       bothKeys,
		`{{ (index .Keys .Env.KEY).PublicKey }}`:                                            bothKeys,
		`{{ len .Networks }}`:                                                               bothNetworks,
		`{{ range .Images }}{{ .Path }}{{ end }}`:                                           {"image/i1", "image/i2"},
		"{{ (index .Keys `ssh`).PublicKey }}":                                               {"key/ssh"},
		`{{ (index $.Keys "ssh").PublicKey }}`:                                              {"key/ssh"},
		`{{ $.Keys.ssh.PublicKey }}`:                                                        {"key/ssh"},
		`{{ $.Keys.with-hyphen.PublicKey }}`:                                                {"key/with-hyphen"},
		`{{ with .Keys.with-hyphen }}{{ .PublicKey }}{{ end }}`:                             {"key/with-hyphen"},
		`{{ with .Env.X }}{{ $.VMs.b.IP }}{{ else }}{{ .Keys.ssh.PublicKey }}{{ end }}`:     {"key/ssh", "vm/b"},
		`{{ if eq .Env.X "y" }}{{ .Networks.n1.IP }}{{ else if .Networks.n2.IP }}{{ end }}`: bothNetworks,
		`{{/* .Keys.ssh.PublicKey */}}{{ .Env.X }} .Keys.ssh.PublicKey`:                     {},
		`{{ "}}" }}{{ .Keys.ssh.PublicKey }}`:                                               {"key/ssh"},
	} {
		if needs := needsOf(t, specWithHostname(template), "vm", "a"); !slices.Equal(needs, want) {
			t.Errorf("%s: needs = %v, want %v", template, needs, want)
		}
	}
}

func TestATemplateWhoseNeedsStayUnknownIsRefusedWithTheWayToWriteIt(t *testing.T) {
	for _, template := range []string{
		`{{ . }}`,
		`{{ printf "%v" $ }}`,
		`{{ $all := . }}{{ $all.Keys.ssh.PublicKey }}`,
		`{{ with . }}{{ .Keys.ssh.PublicKey }}{{ end }}`,
		`{{ define "x" }}{{ .Keys.ssh.PublicKey }}{{ end }}{{ template "x" $ }}`,
	} {
		_, err := BuildDAG(specWithHostname(template))
		if err == nil || !strings.Contains(err.Error(), "vm/a") || !strings.Contains(err.Error(), "{{ .Keys.NAME.PublicKey }}") {
			t.Errorf("%s: BuildDAG() error = %v, want a refusal that names vm/a and the way to write it", template, err)
		}
	}
}

func TestAMachineThatRangesOverTheKeysGetsTheKeyOfASlowProvider(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.key_create", "300ms")
	spec := provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{smallVM("a", "one", "h{{ range .Keys }}{{ .PublicKeyPath }}{{ end }}")},
	)
	spec["keys"] = []any{map[string]any{"name": "slow", "provider": "stub", "spec": map[string]any{"type": "ed25519"}}}

	mustCreate(t, orchestratorIn(t, t.TempDir()), spec)

	if hostname := provider.vmRequest(shortHash("env") + "-a").Spec.CloudInit.Hostname; hostname == "h" {
		t.Error("the machine started without the path of the slow key")
	}
}

func TestDependsOnRefusesAnEmptyName(t *testing.T) {
	_, err := BuildDAG(&v1.Spec{Vms: []v1.VMResource{{Name: "a", DependsOn: []string{""}}}})
	if err == nil || !strings.Contains(err.Error(), "vm/a") || !strings.Contains(err.Error(), "dependsOn") {
		t.Errorf("BuildDAG() error = %v, want a refusal that names vm/a and dependsOn", err)
	}
}

func TestAMachineCreatedDuringATestCannotNeedWhatIsNotReady(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	created := mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))

	for template, missing := range map[string]string{
		"{{ .VMs.extra.Name }}":                     "vm/extra",
		"{{ if .Keys.nobody.PublicKey }}x{{ end }}": "key/nobody",
	} {
		vm := runtimeVMSpec()
		vm.CloudInit.Hostname = template
		_, err := created.Provisioner.CreateVM(context.Background(), "extra", vm)
		if err == nil || !strings.Contains(err.Error(), "needs "+missing) {
			t.Errorf("%s: CreateVM() error = %v, want a refusal that names %s", template, err, missing)
		}
	}
	if calls := provider.calls("vm_create"); len(calls) != 0 {
		t.Errorf("the provider got %v for a refused machine", calls)
	}
}

func recordWithACircle(t *testing.T, provider *faultyStub, stateDir string) {
	t.Helper()
	o := orchestratorIn(t, stateDir)
	mustCreate(t, o, provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{smallVM("a", "one", "a"), smallVM("b", "one", "b"), smallVM("self", "one", "self")},
	))
	record, err := o.store.Load("env")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	network := v1.ResourceRef{Kind: "network", Name: "one"}
	record.Resources.VMs["a"].Needs = []v1.ResourceRef{network, {Kind: "vm", Name: "b"}}
	record.Resources.VMs["b"].Needs = []v1.ResourceRef{network, {Kind: "vm", Name: "a"}}
	record.Resources.VMs["self"].Needs = []v1.ResourceRef{network, {Kind: "vm", Name: "self"}}
	if err := o.store.Save(record); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
}

func logOf(t *testing.T, act func()) string {
	t.Helper()
	var output bytes.Buffer
	log.SetOutput(&output)
	defer log.SetOutput(os.Stderr)
	act()
	return output.String()
}

func returnsWithin(t *testing.T, limit time.Duration, act func() error) error {
	t.Helper()
	answer := make(chan error, 1)
	go func() { answer <- act() }()
	select {
	case err := <-answer:
		return err
	case <-time.After(limit):
		t.Fatalf("no answer after %s", limit)
		return nil
	}
}

func TestADeletionDeletesTheResourcesOfACircleAndSaysSo(t *testing.T) {
	provider := newFaultyStub(t)
	stateDir := t.TempDir()
	recordWithACircle(t, provider, stateDir)

	var err error
	output := logOf(t, func() {
		err = returnsWithin(t, 20*time.Second, func() error { return deleteEnv(orchestratorIn(t, stateDir)) })
	})

	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	assertNothingLeft(t, provider)
	for _, line := range []string{"vm/self needs vm/self", "need each other in a circle"} {
		if !strings.Contains(output, line) {
			t.Errorf("the log does not say %q:\n%s", line, output)
		}
	}
	for _, name := range []string{"a", "b", "self"} {
		assertBefore(t, provider, [3]string{"end", "vm_delete", name}, [3]string{"begin", "network_delete", "one"})
	}
}

func TestACancelEndsAWalkWhoseResourcesWaitForEachOther(t *testing.T) {
	a, b := v1.ResourceRef{Kind: "vm", Name: "a"}, v1.ResourceRef{Kind: "vm", Name: "b"}
	graph := NewDAG()
	graph.AddNode(a)
	graph.AddNode(b)
	for _, edge := range [][2]v1.ResourceRef{{a, b}, {b, a}} {
		if err := graph.AddEdge(edge[0], edge[1]); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_ = returnsWithin(t, 5*time.Second, func() error {
		graph.walk(ctx, "delete", func(context.Context, *Node) error { return nil })
		return nil
	})
}

func TestTheDefaultBaseImageOfTheSpecReachesTheMachine(t *testing.T) {
	provider := newFaultyStub(t)
	image := t.TempDir() + "/base.qcow2"
	if err := os.WriteFile(image, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	vm := smallVM("a", "one", "a")
	vm["spec"].(map[string]any)["disk"] = map[string]any{"size": "4G", "baseImage": "{{ .DefaultBaseImage }}"}
	spec := provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{vm})
	spec["defaultBaseImage"] = image

	mustCreate(t, orchestratorIn(t, t.TempDir()), spec)

	if got := provider.vmRequest(shortHash("env") + "-a").Spec.Disk.BaseImage; got != image {
		t.Errorf("baseImage = %q, want %q", got, image)
	}
}
