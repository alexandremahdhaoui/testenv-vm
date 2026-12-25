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
	"fmt"
	"strings"

	"github.com/alexandremahdhaoui/forge/pkg/forge"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const namePrefixVariable = "TESTENV_VM_NAME_PREFIX"

type variable struct {
	suffix string
	field  string
	kind   string
}

type variablesOfResource struct {
	kind      string
	variables []variable
}

var (
	variablesOfKey = variablesOfResource{"KEY", []variable{
		{"PRIVATE_PATH", "privateKeyPath", forge.ProvidedFile},
	}}
	variablesOfNetwork = variablesOfResource{"NETWORK", []variable{
		{"IP", "ip", forge.ProvidedAddress},
		{"INTERFACE", "interfaceName", forge.ProvidedText},
	}}
	variablesOfVM = variablesOfResource{"VM", []variable{
		{"IP", "ip", forge.ProvidedAddress},
		{"DOMAIN", "name", forge.ProvidedText},
		{"CONSOLE_OUTPUT", "consoleOutput", forge.ProvidedFile},
		{"SSH", "sshCommand", forge.ProvidedMachine},
	}}
)

func Provides(spec *v1.Spec) []forge.ProvidedName {
	names := []forge.ProvidedName{{Name: namePrefixVariable, Kind: forge.ProvidedText}}

	for i, key := range spec.Keys {
		names = append(names, variablesOfKey.provided(key.Name, fmt.Sprintf("keys[%d]", i))...)
	}

	for i, network := range spec.Networks {
		names = append(names, variablesOfNetwork.provided(network.Name, fmt.Sprintf("networks[%d]", i))...)
	}

	for i, vm := range spec.Vms {
		names = append(names, variablesOfVM.provided(vm.Name, fmt.Sprintf("vms[%d]", i))...)
	}

	return names
}

func (r variablesOfResource) nameOf(resource string, one variable) string {
	return fmt.Sprintf("TESTENV_%s_%s_%s", r.kind, toEnvVarName(resource), one.suffix)
}

func (r variablesOfResource) provided(resource, place string) []forge.ProvidedName {
	names := make([]forge.ProvidedName, 0, len(r.variables))
	for _, one := range r.variables {
		names = append(names, forge.ProvidedName{Name: r.nameOf(resource, one), Kind: one.kind, Field: place})
	}

	return names
}

func (r variablesOfResource) export(env map[string]string, resources map[string]*v1.ResourceState) {
	for resource, state := range resources {
		for _, one := range r.variables {
			env[r.nameOf(resource, one)] = getString(state.State, one.field)
		}
	}
}

func toEnvVarName(s string) string {
	return strings.NewReplacer("-", "_", ".", "_").Replace(strings.ToUpper(s))
}
