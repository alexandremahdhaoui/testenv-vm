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
	"testing"
)

func TestMachinesOfOnePhaseReadTemplateValuesWhileOthersWriteThem(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	vms := []any{smallVM("a", "one", "a")}
	for i := range 40 {
		vms = append(vms, smallVM(fmt.Sprintf("b%d", i), "one", "{{ .VMs.a.IP }}"))
	}

	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24")}, vms))

	if running := runningVMs(t, o); len(running) != 41 {
		t.Errorf("%d machines run, want 41", len(running))
	}
}
