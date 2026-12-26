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
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const engineOrderVariable = "TESTENV_VM_ENGINE_ORDER"

type engineOrder struct {
	Delete   bool           `json:"delete"`
	StateDir string         `json:"stateDir"`
	TmpDir   string         `json:"tmpDir"`
	Spec     map[string]any `json:"spec"`
}

func runEngineOrder(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var order engineOrder
	if err := json.Unmarshal(data, &order); err != nil {
		return err
	}
	o, err := NewOrchestrator(Config{Resolve: programOfTheAddress, StateDir: order.StateDir, ImageCacheDir: order.TmpDir, CleanupOnFailure: true})
	if err != nil {
		return err
	}
	defer func() { _ = o.Close() }()
	if order.Delete {
		return deleteEnv(o)
	}
	_, err = o.Create(context.Background(), &v1.CreateInput{TestID: "env", Stage: "s", TmpDir: order.TmpDir, Spec: order.Spec})
	return err
}

func runEngineInItsOwnProcess(t *testing.T, order engineOrder) (killed bool) {
	t.Helper()
	data, err := json.Marshal(order)
	if err != nil {
		t.Fatalf("writing the engine order: %v", err)
	}
	path := filepath.Join(t.TempDir(), "order")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("writing the engine order: %v", err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), engineOrderVariable+"="+path)
	err = cmd.Run()
	status, isStatus := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if isStatus && status.Signaled() {
		return true
	}
	if err != nil {
		t.Fatalf("the engine failed without a crash: %v", err)
	}
	return false
}

func environmentWithNeeds(provider *faultyStub) map[string]any {
	spec := provider.spec(twoNetworks(), []any{
		machineThatDependsOn("client", "one", "server"), smallVM("server", "one", "server"),
		smallVM("x", "two", "x"), smallVM("y", "two", "y"),
	})
	spec["keys"] = []any{map[string]any{"name": "ssh", "provider": "stub", "spec": map[string]any{"type": "ed25519"}}}
	return spec
}

const operationsOfTheEnvironment = 7

func TestACrashAtAnyStepOfTheCreateLosesNoResource(t *testing.T) {
	for operation := 1; operation <= operationsOfTheEnvironment; operation++ {
		for _, moment := range []string{"before", "after"} {
			t.Run(fmt.Sprintf("%s operation %d", moment, operation), func(t *testing.T) {
				t.Parallel()
				provider := newFaultyStub(t)
				provider.tell("crash", fmt.Sprintf("%s operation %d", moment, operation))
				order := engineOrder{StateDir: t.TempDir(), TmpDir: t.TempDir(), Spec: environmentWithNeeds(provider)}
				if !runEngineInItsOwnProcess(t, order) {
					t.Fatal("the engine survived")
				}
				provider.stop("crash")

				if err := deleteEnv(orchestratorIn(t, order.StateDir)); err != nil {
					t.Fatalf("Delete() error = %v", err)
				}
				assertNothingLeft(t, provider)
			})
		}
	}
}

func TestACrashAtAnyStepOfTheDeletionLosesNoResource(t *testing.T) {
	for operation := 1; operation <= operationsOfTheEnvironment; operation++ {
		for _, moment := range []string{"before", "after"} {
			t.Run(fmt.Sprintf("%s operation %d", moment, operation), func(t *testing.T) {
				t.Parallel()
				provider := newFaultyStub(t)
				order := engineOrder{StateDir: t.TempDir(), TmpDir: t.TempDir(), Spec: environmentWithNeeds(provider)}
				if runEngineInItsOwnProcess(t, order) {
					t.Fatal("the create crashed")
				}
				provider.tell("crash", fmt.Sprintf("%s operation %d", moment, operation))
				order.Delete = true
				if !runEngineInItsOwnProcess(t, order) {
					t.Fatal("the engine survived")
				}
				provider.stop("crash")

				o := orchestratorIn(t, order.StateDir)
				if err := deleteEnv(o); err != nil {
					t.Fatalf("Delete() error = %v", err)
				}
				assertNothingLeft(t, provider)
				if o.store.Exists("env") {
					t.Error("the record stays after a complete deletion")
				}
			})
		}
	}
}
