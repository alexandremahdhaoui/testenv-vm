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
	"context"
	"strings"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func runtimeVMSpec() v1.VMSpec {
	return v1.VMSpec{Memory: 512, Vcpus: 1, Network: "one", Disk: v1.DiskSpec{Size: "4G"}}
}

func TestDeletingTheEnvironmentDeletesAMachineThatTheTestCreated(t *testing.T) {
	provider := newFaultyStub(t)
	stateDir := t.TempDir()
	o := orchestratorIn(t, stateDir)
	created := mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))
	prefix := created.Artifact.Env["TESTENV_VM_NAME_PREFIX"] + "-"

	_, _ = created.Provisioner.CreateVM(context.Background(), "extra", runtimeVMSpec())
	if running := runningVMs(t, o); len(running) != 1 || running[0] != prefix+"extra" {
		t.Fatalf("machines = %v, want %sextra", running, prefix)
	}
	if network := provider.vmRequest(prefix + "extra").Spec.Network; network != prefix+"one" {
		t.Errorf("the machine asks for network %q, want %q, the name that the provider knows", network, prefix+"one")
	}

	if err := deleteEnv(o); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if left := runningVMs(t, o); len(left) != 0 {
		t.Errorf("machines left after the deletion: %v", left)
	}
}

func TestDeletingTheEnvironmentDeletesAMachineWhoseRuntimeCreationFailed(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	created := mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))

	provider.start("fail.vm_create")
	if _, err := created.Provisioner.CreateVM(context.Background(), "extra", runtimeVMSpec()); err == nil {
		t.Fatal("CreateVM() reported success for a failed creation")
	}
	if err := deleteEnv(o); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if calls := provider.calls("vm_delete"); len(calls) != 1 || !strings.HasSuffix(calls[0], "-extra") {
		t.Errorf("vm_delete calls = %v, want the machine whose creation failed", calls)
	}
}

func TestATemplateNoLongerSeesAMachineThatTheTestDeleted(t *testing.T) {
	provider := newFaultyStub(t)
	created := mustCreate(t, orchestratorIn(t, t.TempDir()), provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))
	_, _ = created.Provisioner.CreateVM(context.Background(), "extra", runtimeVMSpec())
	if err := created.Provisioner.DeleteVM(context.Background(), "extra"); err != nil {
		t.Fatalf("DeleteVM() error = %v", err)
	}

	next := runtimeVMSpec()
	next.CloudInit.Hostname = "next{{ range .VMs }}-{{ .Name }}{{ end }}"
	_, _ = created.Provisioner.CreateVM(context.Background(), "next", next)

	request := provider.vmRequest(created.Artifact.Env["TESTENV_VM_NAME_PREFIX"] + "-next")
	if hostname := request.Spec.CloudInit.Hostname; hostname != "next" {
		t.Errorf("hostname = %q, want next, because the machine extra is deleted", hostname)
	}
}

func TestAMachineThatDeleteVMCouldNotDeleteStaysInTheRecord(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	created := mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))
	_, _ = created.Provisioner.CreateVM(context.Background(), "extra", runtimeVMSpec())

	provider.start("fail.vm_delete")
	if err := created.Provisioner.DeleteVM(context.Background(), "extra"); err == nil {
		t.Error("DeleteVM() reported success for a failed deletion")
	}
	provider.stop("fail.vm_delete")
	if err := deleteEnv(o); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if left := runningVMs(t, o); len(left) != 0 {
		t.Errorf("machines left after the deletion: %v", left)
	}
}
