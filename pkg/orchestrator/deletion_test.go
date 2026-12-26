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
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/state"
)

func TestAFailedDeletionReturnsAnErrorAndKeepsTheRecordUntilARetrySucceeds(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))

	provider.start("fail.vm_delete")
	err := deleteEnv(o)
	if err == nil || !strings.Contains(err.Error(), "vm/a") {
		t.Fatalf("Delete() error = %v, want an error that names vm/a", err)
	}
	record, err := o.store.Load("env")
	if err != nil {
		t.Fatalf("the failed deletion lost the record: %v", err)
	}
	if record.Status != v1.StatusFailed {
		t.Errorf("record status = %q, want %q", record.Status, v1.StatusFailed)
	}
	if !fileExists(record.ArtifactDir) {
		t.Errorf("the failed deletion removed the artifact directory %s", record.ArtifactDir)
	}

	provider.stop("fail.vm_delete")
	if err := deleteEnv(o); err != nil {
		t.Fatalf("the second Delete() error = %v", err)
	}
	if o.store.Exists("env") {
		t.Error("the record stays after a complete deletion")
	}
	if left := runningVMs(t, o); len(left) != 0 {
		t.Errorf("machines left: %v", left)
	}
	if calls := provider.calls("network_delete"); len(calls) != 1 {
		t.Errorf("network_delete calls = %v, want one, because the network stays until its machine is deleted", calls)
	}
}

func TestASecondCreateWithTheSameIDNeverReplacesTheRecordOfRunningMachines(t *testing.T) {
	provider := newFaultyStub(t)
	stateDir := t.TempDir()
	o := orchestratorIn(t, stateDir)
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))

	_, err := createEnv(t, o, map[string]any{"providers": []any{}})
	if err == nil || !strings.Contains(err.Error(), "already has a record") {
		t.Errorf("Create() error = %v, want the refusal of a second create", err)
	}
	if err := deleteEnv(orchestratorIn(t, stateDir)); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	assertNothingLeft(t, provider)
}

func TestADeletionHandsTheRecordedStateOnlyToAProviderThatAsksForIt(t *testing.T) {
	for _, asks := range []bool{true, false} {
		provider := newFaultyStub(t)
		if asks {
			provider.start("deletes-from-recorded")
		}
		stateDir := t.TempDir()
		mustCreate(t, orchestratorIn(t, stateDir), provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))

		if err := deleteEnv(orchestratorIn(t, stateDir)); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}

		arguments, err := os.ReadFile(filepath.Join(provider.dir, "arguments.vm_delete."+shortHash("env")+"-a"))
		if err != nil {
			t.Fatal(err)
		}
		if handed := strings.Contains(string(arguments), `"recorded":{`); handed != asks {
			t.Errorf("the provider asks = %v, and got %s", asks, arguments)
		}
	}
}

func TestDeletingAMachineAtRuntimeHandsOverItsRecordedState(t *testing.T) {
	provider := newFaultyStub(t)
	provider.start("deletes-from-recorded")
	created := mustCreate(t, orchestratorIn(t, t.TempDir()), provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))

	if err := created.Provisioner.DeleteVM(t.Context(), "a"); err != nil {
		t.Fatalf("DeleteVM() error = %v", err)
	}

	arguments, err := os.ReadFile(filepath.Join(provider.dir, "arguments.vm_delete."+shortHash("env")+"-a"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(arguments), `"recorded":{`) {
		t.Errorf("the provider got no recorded state: %s", arguments)
	}
}

func TestTheErrorNamesTheRecordToRemoveWhenAProviderNeverDeletes(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))
	provider.start("fail.network_delete")
	record := o.store.RecordPath("env")

	err := deleteEnv(o)
	if err == nil || !strings.Contains(err.Error(), "remove "+record+" and delete the environment again") {
		t.Fatalf("Delete() error = %v, want the way out with the record %s", err, record)
	}

	if err := os.Remove(record); err != nil {
		t.Fatalf("removing the record that the error names: %v", err)
	}
	if err := deleteEnv(o); err != nil {
		t.Errorf("Delete() error = %v after the way out", err)
	}
}

func TestAFailedDeletionNamesEveryLeftResourceAsItsProviderKnowsIt(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("v", "one", "v")}))
	provider.start("fail.vm_delete")

	err := deleteEnv(o)
	if err == nil {
		t.Fatal("Delete() succeeded although the provider fails")
	}
	prefix := shortHash("env")
	for _, name := range []string{"vm/v named " + prefix + "-v by its provider", "network/one named " + prefix + "-one by its provider"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("Delete() error = %v, want %q in it", err, name)
		}
	}
}

func TestTheResourcesOfALostRecordAreNamedFromTheMetadata(t *testing.T) {
	prefix := shortHash("env")
	for want, metadata := range map[string]map[string]string{
		"resources may still exist, their provider names start with " + prefix + "-": {
			"testenv-kind.clusterName": "c", "testenv-vm.stateDir": "/s",
		},
		"resources may still exist, their provider names start with " + prefix + "-, known are network/a.b named " + prefix +
			"-a.b by its provider, vm/v named " + prefix + "-v by its provider": {
			"testenv-vm.vm.v.ip": "1", "testenv-vm.vm.v.mac": "2", "testenv-vm.network.a.b.ip": "3",
		},
	} {
		if got := DescribeLostResources("env", metadata); got != want {
			t.Errorf("DescribeLostResources() = %q, want %q", got, want)
		}
	}
}

func TestTheRefusedDeletionOfAnOldEnvironmentNamesTheWayOutAndTheWayOutWorks(t *testing.T) {
	for _, scheme := range []string{"", "go://"} {
		provider := newFaultyStub(t)
		stateDir := t.TempDir()
		mustCreate(t, orchestratorIn(t, stateDir), provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))
		writeEngineIntoTheRecord(t, stateDir, scheme+provider.engine)

		err := deleteEnv(orchestratorIn(t, stateDir))
		if err == nil {
			t.Fatalf("Delete() started the engine %s", scheme+provider.engine)
		}
		record := state.NewStore(stateDir).RecordPath("env")
		wayOut := fmt.Sprintf("open %s, replace the engine %q of the provider \"stub\" with its forge:// address", record, scheme+provider.engine)
		if !strings.Contains(err.Error(), wayOut) {
			t.Errorf("Delete() error = %v, want the way out %q", err, wayOut)
		}

		writeEngineIntoTheRecord(t, stateDir, "forge://"+provider.engine)
		if err := deleteEnv(orchestratorIn(t, stateDir)); err != nil {
			t.Fatalf("Delete() after the way out, error = %v", err)
		}
		if state.NewStore(stateDir).Exists("env") {
			t.Error("the record stays after the way out")
		}
	}
}

func writeEngineIntoTheRecord(t *testing.T, stateDir, engine string) {
	t.Helper()
	store := state.NewStore(stateDir)
	record, err := store.Load("env")
	if err != nil {
		t.Fatalf("reading the record: %v", err)
	}
	record.Spec.Providers[0].Engine = engine
	if err := store.Save(record); err != nil {
		t.Fatalf("writing the record: %v", err)
	}
}

func TestADeletionWithoutItsProviderReturnsAnErrorAndARetryStartsTheProvider(t *testing.T) {
	provider := newFaultyStub(t)
	stateDir := t.TempDir()
	creator := orchestratorIn(t, stateDir)
	mustCreate(t, creator, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))

	provider.uninstall()
	deleter := orchestratorIn(t, stateDir)
	err := deleteEnv(deleter)
	if err == nil || !strings.Contains(err.Error(), provider.engine) {
		t.Fatalf("Delete() error = %v, want an error that names the missing engine %s", err, provider.engine)
	}
	if !deleter.store.Exists("env") {
		t.Fatal("the failed deletion lost the record")
	}

	provider.install()
	if err := deleteEnv(deleter); err != nil {
		t.Fatalf("the second Delete() error = %v", err)
	}
	if deleter.store.Exists("env") {
		t.Error("the record stays after a complete deletion")
	}
}

func TestAMachineStandsInTheRecordBeforeItsProviderStartsIt(t *testing.T) {
	provider := newFaultyStub(t)
	stateDir := t.TempDir()
	o := orchestratorIn(t, stateDir)
	provider.start("hang.vm_create")
	created := make(chan error, 1)
	go func() {
		_, err := createEnv(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))
		created <- err
	}()
	provider.waitForCall("vm_create")

	engineAfterTheCrash := orchestratorIn(t, stateDir)
	deleteErr := deleteEnv(engineAfterTheCrash)

	provider.stop("hang.vm_create")
	t.Logf("the create that was running answered: %v", <-created)
	if deleteErr != nil {
		t.Fatalf("Delete() error = %v", deleteErr)
	}
	if started, deleted := provider.calls("vm_create"), provider.calls("vm_delete"); !slices.Equal(started, deleted) {
		t.Errorf("vm_delete calls = %v, want the machine that was starting: %v", deleted, started)
	}
}

func TestACreateWhoseRollbackFailsNamesWhatStays(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	provider.start("fail.vm_create")
	provider.start("fail.network_delete")

	_, err := createEnv(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, []any{smallVM("a", "one", "a")}))

	if err == nil || !strings.Contains(err.Error(), "the stub fails network_delete") {
		t.Fatalf("Create() error = %v, want the failed rollback of network one", err)
	}
	if !o.store.Exists("env") {
		t.Error("the failed rollback lost the record")
	}
}

func TestADeletionRemovesTheArtifactDirectoryAndTheRecord(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, nil))
	record, err := o.store.Load("env")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if err := deleteEnv(o); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	if _, err := os.Stat(record.ArtifactDir); !os.IsNotExist(err) {
		t.Errorf("the artifact directory %s stays", record.ArtifactDir)
	}
}
