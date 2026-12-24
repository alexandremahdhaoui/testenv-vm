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

package main

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alexandremahdhaoui/forge/pkg/engineframework"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/orchestrator"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/state"
)

const (
	defaultStateDir     = ".forge/testenv-vm/state"
	stateDirMetadataKey = "testenv-vm.stateDir"
)

var stateDirOfTheCaller = os.Getenv(orchestrator.StateDirVariable)

func stateDirsForCreate(specStateDir, projectDir string) (recordDir, providerDir string, err error) {
	declared := cmp.Or(stateDirOfTheCaller, specStateDir)
	recordDir, err = filepath.Abs(cmp.Or(declared, filepath.Join(projectDir, defaultStateDir)))
	if err != nil {
		return "", "", fmt.Errorf("resolving the state directory %q: %w", declared, err)
	}
	if declared == "" {
		return recordDir, "", nil
	}
	return recordDir, recordDir, nil
}

func stateDirsForDelete(input engineframework.DeleteInput) (recordDir, providerDir string, err error) {
	if recorded := input.Metadata[stateDirMetadataKey]; recorded != "" {
		if err := state.NewStore(recorded).CheckRecordDirectory(); err != nil {
			return "", "", fmt.Errorf(
				"finding the record of test environment %q: %w: %s: delete them by hand and remove the environment from the artifact store of forge",
				input.TestID, err, orchestrator.DescribeLostResources(input.TestID, input.Metadata))
		}
		return recorded, "", nil
	}
	recordDir, err = filepath.Abs(cmp.Or(stateDirOfTheCaller, defaultStateDir))
	if err != nil {
		return "", "", fmt.Errorf("resolving the state directory %q: %w", stateDirOfTheCaller, err)
	}
	if record := state.NewStore(recordDir).RecordPath(input.TestID); !state.NewStore(recordDir).Exists(input.TestID) {
		return "", "", fmt.Errorf(
			"finding the record of test environment %q: its metadata has no %s and %s does not exist: %s: set %s to the stateDir of forge.yaml and delete the environment again, or remove the environment from the artifact store of forge when none of them exists",
			input.TestID, stateDirMetadataKey, record,
			orchestrator.DescribeLostResources(input.TestID, input.Metadata), orchestrator.StateDirVariable)
	}
	return recordDir, stateDirOfTheCaller, nil
}
