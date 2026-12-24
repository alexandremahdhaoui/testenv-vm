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
	"os"
	"slices"
	"strings"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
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
		t.Errorf("network_delete calls = %v, want one, because the first deletion already removed the network", calls)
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
	<-created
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
