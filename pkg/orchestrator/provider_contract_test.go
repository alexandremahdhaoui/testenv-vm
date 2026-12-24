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
	"testing"
	"time"
)

func threeMachines(provider *faultyStub) map[string]any {
	return provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{smallVM("a", "one", "a"), smallVM("b", "one", "b"), smallVM("c", "one", "c")},
	)
}

func TestAProviderThatDeclaresConcurrentRequestsGetsSeveralAtOnce(t *testing.T) {
	provider := newFaultyStub(t)
	provider.tell("wait.vm_create", "300ms")
	mustCreate(t, orchestratorIn(t, t.TempDir()), threeMachines(provider))

	if most := provider.mostAtOnce("vm_create"); most != 3 {
		t.Errorf("the provider worked on %d machines at once, want 3", most)
	}
}

func TestAProviderThatDeclaresNothingGetsOneRequestAtATime(t *testing.T) {
	provider := newFaultyStub(t)
	provider.start("silent-on-concurrency")
	provider.tell("wait.vm_create", "50ms")
	provider.tell("wait.vm_delete", "50ms")
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, threeMachines(provider))
	if err := deleteEnv(o); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	for _, tool := range []string{"vm_create", "vm_delete"} {
		if most := provider.mostAtOnce(tool); most != 1 {
			t.Errorf("the provider worked on %d %s requests at once, want 1", most, tool)
		}
	}
}

func TestACanceledCallStopsTheWorkOfTheProviderAndWaitsForItsAnswer(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec(nil, nil))
	provider.tell("wait.vm_create", "1m")

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	result, err := o.manager.Call(ctx, "stub", "vm_create", map[string]any{"name": "a"})

	if err != nil {
		t.Fatalf("Call() error = %v, want the answer of the provider", err)
	}
	if result.Success || result.Error.Message != "the stub stopped vm_create" {
		t.Errorf("Call() = %+v, want the answer that the stub stopped", result)
	}
}

func TestACanceledCallWaitsForAProviderThatCannotStop(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec(nil, nil))
	provider.tell("wait.vm_create", "1s")
	provider.start("deaf")

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	result, err := o.manager.Call(ctx, "stub", "vm_create", map[string]any{"name": "a"})

	if err != nil || !result.Success {
		t.Errorf("Call() = %+v, %v, want the machine that the provider finished", result, err)
	}
}

func TestACallAfterTheCancelNeverReachesTheProvider(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec(nil, nil))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := o.manager.Call(ctx, "stub", "vm_create", map[string]any{"name": "a"}); err == nil {
		t.Error("Call() reported success after the cancel")
	}
	if calls := provider.calls("vm_create"); len(calls) != 0 {
		t.Errorf("the provider got %v after the cancel", calls)
	}
}
