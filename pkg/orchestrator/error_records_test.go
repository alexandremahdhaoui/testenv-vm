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
	"testing"
)

func TestAnErrorInTheRecordNamesTheResourceThatFailed(t *testing.T) {
	for _, failing := range []string{"a", "b", "c"} {
		t.Run(failing, func(t *testing.T) { errorRecordNames(t, failing) })
	}
}

func errorRecordNames(t *testing.T, failing string) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	provider.start("fail.vm_create." + shortHash("env") + "-" + failing)
	provider.start("fail.network_delete")

	_, err := createEnv(t, o, provider.spec(
		[]any{natNetwork("one", "192.168.100.0/24")},
		[]any{smallVM("a", "one", "a"), smallVM("b", "one", "b"), smallVM("c", "one", "c")},
	))
	if err == nil {
		t.Fatal("Create() reported success for a failed machine")
	}

	record, err := o.store.Load("env")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	named := map[string]string{}
	for _, failure := range record.Errors {
		if _, known := named[failure.Operation]; !known {
			named[failure.Operation] = failure.Resource.Kind + "/" + failure.Resource.Name
		}
	}
	if want := "vm/" + failing; named["create"] != want {
		t.Errorf("the create error names %q, want %q", named["create"], want)
	}
	if named["rollback"] != "network/one" {
		t.Errorf("the rollback error names %q, want network/one", named["rollback"])
	}
}
