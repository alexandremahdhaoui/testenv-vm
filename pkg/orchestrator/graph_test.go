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
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func machineThatDependsOn(name, network string, needed ...any) map[string]any {
	machine := smallVM(name, network, name)
	machine["dependsOn"] = needed
	return machine
}

func twoNetworks() []any {
	return []any{natNetwork("one", "192.168.100.0/24"), natNetwork("two", "192.168.101.0/24")}
}

func assertBefore(t *testing.T, provider *faultyStub, first, second [3]string) {
	t.Helper()
	if provider.position(first[0], first[1], first[2]) > provider.position(second[0], second[1], second[2]) {
		t.Errorf("%v came after %v: %v", first, second, provider.trace())
	}
}

func assertNothingLeft(t *testing.T, provider *faultyStub) {
	t.Helper()
	if left := provider.leftResources(); len(left) != 0 {
		t.Errorf("resources left: %v, trace: %v", left, provider.trace())
	}
}

func TestAMachineStartsWhileANetworkThatItDoesNotNeedIsStillStarting(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.network_create."+shortHash("env")+"-two", "2s")
	mustCreate(t, orchestratorIn(t, t.TempDir()), provider.spec(twoNetworks(), []any{smallVM("a", "one", "a"), smallVM("b", "two", "b")}))

	assertBefore(t, provider, [3]string{"end", "vm_create", "a"}, [3]string{"end", "network_create", "two"})
	assertBefore(t, provider, [3]string{"end", "network_create", "two"}, [3]string{"begin", "vm_create", "b"})
}

func TestEightMachinesWithoutNeedsStartAtTheSameTime(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.vm_create", "1s")
	provider.tell("wait.vm_delete", "1s")
	var machines []any
	for i := range 8 {
		machines = append(machines, smallVM(fmt.Sprintf("m%d", i), "one", "m"))
	}
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, machines))
	if err := deleteEnv(o); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	for _, tool := range []string{"vm_create", "vm_delete"} {
		if most := provider.mostAtOnce(tool); most != 8 {
			t.Errorf("%d %s requests ran at once, want 8", most, tool)
		}
	}
}

func TestTheDeletionFollowsTheNeedsInTheOtherDirectionInANewProcess(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.vm_delete", "100ms")
	stateDir := t.TempDir()
	mustCreate(t, orchestratorIn(t, stateDir), provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{machineThatDependsOn("client", "one", "server"), smallVM("server", "one", "server")},
	))
	assertBefore(t, provider, [3]string{"end", "vm_create", "server"}, [3]string{"begin", "vm_create", "client"})

	if err := deleteEnv(orchestratorIn(t, stateDir)); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	assertBefore(t, provider, [3]string{"end", "vm_delete", "client"}, [3]string{"begin", "vm_delete", "server"})
	assertBefore(t, provider, [3]string{"end", "vm_delete", "server"}, [3]string{"begin", "network_delete", "one"})
	assertNothingLeft(t, provider)
}

func TestAResourceStaysWhenTheMachineThatNeedsItCannotBeDeleted(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec(twoNetworks(), []any{smallVM("a", "one", "a"), smallVM("b", "two", "b")}))
	fault := "fail.vm_delete." + shortHash("env") + "-a"
	provider.start(fault)

	err := deleteEnv(o)

	if err == nil || !strings.Contains(err.Error(), "failed to delete vm/a") || !strings.Contains(err.Error(), "network/one") {
		t.Fatalf("Delete() error = %v, want vm/a and network/one", err)
	}
	if deleted := provider.calls("network_delete"); len(deleted) != 1 || !strings.HasSuffix(deleted[0], "-two") {
		t.Errorf("network_delete calls = %v, want network two and not network one", deleted)
	}

	provider.stop(fault)
	if err := deleteEnv(o); err != nil {
		t.Fatalf("the second Delete() error = %v", err)
	}
	assertNothingLeft(t, provider)
}

func TestARecordOfAnOlderEngineIsDeletedInTheReverseOrderOfItsPhases(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.vm_delete", "200ms")
	stateDir := t.TempDir()
	o := orchestratorIn(t, stateDir)
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))
	record, err := o.store.Load("env")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	record.Resources.VMs["a"].Needs = nil
	record.ExecutionPlan = &v1.ExecutionPlan{Phases: []v1.Phase{
		{Resources: []v1.ResourceRef{{Kind: "network", Name: "one"}}},
		{Resources: []v1.ResourceRef{{Kind: "vm", Name: "a"}}},
	}}
	if err := o.store.Save(record); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	if err := deleteEnv(orchestratorIn(t, stateDir)); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	assertBefore(t, provider, [3]string{"end", "vm_delete", "a"}, [3]string{"begin", "network_delete", "one"})
}

func TestTheFirstFailureStopsTheRunningStartsAndNothingThatNeedsItStarts(t *testing.T) {
	provider := newFaultyStub(t)
	prefix := shortHash("env") + "-"
	provider.start("fail.vm_create." + prefix + "a")
	provider.tell("wait.vm_create."+prefix+"a", "300ms")
	provider.tell("wait.vm_create."+prefix+"b", "1m")

	_, err := createEnv(t, orchestratorIn(t, t.TempDir()), provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{smallVM("a", "one", "a"), smallVM("b", "one", "b"), machineThatDependsOn("c", "one", "a")},
	))

	if err == nil || !strings.HasPrefix(err.Error(), "create failed: [failed to create vm/a: provider returned error: the stub fails vm_create") {
		t.Errorf("Create() error = %v, want vm/a first", err)
	}
	if !strings.Contains(err.Error(), "failed to create vm/b: stopped") {
		t.Errorf("Create() error = %v, want it to say that vm/b was stopped", err)
	}
	for _, name := range provider.calls("vm_create") {
		if name == prefix+"c" {
			t.Error("vm/c started although vm/a failed")
		}
	}
	assertNothingLeft(t, provider)
}

func TestAMachineThatFinishesAfterTheFirstFailureIsDeleted(t *testing.T) {
	provider := newFaultyStub(t)
	prefix := shortHash("env") + "-"
	provider.start("deaf")
	provider.start("fail.vm_create." + prefix + "a")
	provider.tell("wait.vm_create."+prefix+"a", "500ms")
	provider.tell("wait.vm_create."+prefix+"b", "1s")

	_, err := createEnv(t, orchestratorIn(t, t.TempDir()), provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{smallVM("a", "one", "a"), smallVM("b", "one", "b")},
	))

	if err == nil {
		t.Fatal("Create() reported success for a failed machine")
	}
	assertBefore(t, provider, [3]string{"end", "vm_create", "b"}, [3]string{"begin", "vm_delete", "b"})
	assertNothingLeft(t, provider)
}

func TestACancelStopsTheCreateAndDeletesEverythingThatStarted(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.vm_create", "1m")
	o := orchestratorIn(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	created := make(chan error, 1)
	go func() {
		_, err := o.Create(ctx, &v1.CreateInput{TestID: "env", Stage: "s", TmpDir: t.TempDir(), Spec: threeMachines(provider)})
		created <- err
	}()
	provider.waitForCall("vm_create")
	cancel()

	select {
	case err := <-created:
		if err == nil || !strings.HasPrefix(err.Error(), "create failed: [the create was stopped: context canceled") {
			t.Errorf("Create() error = %v, want the cancel first", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the create did not stop after the cancel")
	}
	assertNothingLeft(t, provider)
}

func TestACancelStopsTheDeletionAndTheRecordKeepsWhatStays(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, threeMachines(provider))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := o.Delete(ctx, &v1.DeleteInput{TestID: "env"}); err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("Delete() error = %v, want the cancel", err)
	}
	if err := deleteEnv(o); err != nil {
		t.Fatalf("the second Delete() error = %v", err)
	}
	assertNothingLeft(t, provider)
}

func TestTheLogNamesWhatEachResourceWaitedForAndTheLongestPath(t *testing.T) {
	var output bytes.Buffer
	log.SetOutput(&output)
	defer log.SetOutput(os.Stderr)
	provider := newFaultyStub(t)
	provider.tell("wait.network_create", "300ms")
	provider.tell("wait.vm_create."+shortHash("env")+"-server", "300ms")
	mustCreate(t, orchestratorIn(t, t.TempDir()), provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{machineThatDependsOn("client", "one", "server"), smallVM("server", "one", "server"), smallVM("alone", "one", "alone")},
	))

	for _, want := range []string{
		"plan: network/one needs nothing",
		"plan: vm/client needs network/one, vm/server",
		"create vm/client: starts after 0.",
		"it waited for vm/server",
		"create vm/client: done in 0.",
		"create: the longest path is network/one 0.",
	} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("the log misses %q:\n%s", want, output.String())
		}
	}
}
