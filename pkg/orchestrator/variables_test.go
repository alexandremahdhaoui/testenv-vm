//go:build unit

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

package orchestrator

import (
	"maps"
	"slices"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func TestTheArtifactHoldsExactlyTheVariablesThatTheSpecNames(t *testing.T) {
	names := []string{}
	for _, provided := range Provides(&v1.Spec{
		Keys:     []v1.KeyResource{{Name: "ssh-key"}},
		Networks: []v1.NetworkResource{{Name: "lab.net"}},
		Vms:      []v1.VMResource{{Name: "node-1"}},
	}) {
		if err := provided.Check(); err != nil {
			t.Error(err)
		}

		names = append(names, provided.Name)
	}

	want := []string{
		"TESTENV_VM_NAME_PREFIX",
		"TESTENV_KEY_SSH_KEY_PRIVATE_PATH",
		"TESTENV_NETWORK_LAB_NET_IP",
		"TESTENV_NETWORK_LAB_NET_INTERFACE",
		"TESTENV_VM_NODE_1_IP",
		"TESTENV_VM_NODE_1_DOMAIN",
		"TESTENV_VM_NODE_1_CONSOLE_OUTPUT",
		"TESTENV_VM_NODE_1_SSH",
	}
	if !slices.Equal(names, want) {
		t.Errorf("Provides() = %v, want %v", names, want)
	}

	orchestrator, err := NewOrchestrator(newTestConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = orchestrator.Close() }()

	withoutAddress := map[string]any{"name": "a1-node-1"}
	artifact := orchestrator.buildArtifact("test-1", &v1.EnvironmentState{Resources: v1.ResourceMap{
		Keys:     map[string]*v1.ResourceState{"ssh-key": {}},
		Networks: map[string]*v1.ResourceState{"lab.net": {}},
		VMs:      map[string]*v1.ResourceState{"node-1": {State: withoutAddress}},
	}}, &IsolationConfig{NamePrefix: "a1"})

	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(artifact.Env)); !slices.Equal(got, want) {
		t.Errorf("the artifact holds %v, want %v", got, want)
	}

	if artifact.Env["TESTENV_VM_NODE_1_DOMAIN"] != "a1-node-1" || artifact.Env["TESTENV_VM_NODE_1_IP"] != "" {
		t.Errorf("the variables of the VM are %v", artifact.Env)
	}
}
