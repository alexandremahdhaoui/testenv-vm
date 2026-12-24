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
	"strings"

	"github.com/alexandremahdhaoui/forge/pkg/engineframework"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/orchestrator"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/state"
)

const (
	defaultStateDir     = ".forge/testenv-vm/state"
	metadataKeyPrefix   = "testenv-vm."
	stateDirMetadataKey = metadataKeyPrefix + "stateDir"
)

var stateDirOfTheCaller = os.Getenv(orchestrator.StateDirVariable)

func stateDirsForCreate(specStateDir string) (recordDir, providerDir string, err error) {
	declared := cmp.Or(stateDirOfTheCaller, specStateDir)
	recordDir, err = filepath.Abs(cmp.Or(declared, defaultStateDir))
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
		return recorded, "", nil
	}
	recordDir, err = filepath.Abs(cmp.Or(stateDirOfTheCaller, defaultStateDir))
	if err != nil {
		return "", "", fmt.Errorf("resolving the state directory %q: %w", stateDirOfTheCaller, err)
	}
	if stateDirOfTheCaller == "" && namesResourcesOfThisEngine(input.Metadata) && !state.NewStore(recordDir).Exists(input.TestID) {
		return "", "", fmt.Errorf(
			"finding the record of test environment %q: an older testenv-vm created it, its metadata names no state directory and %s holds no record of it, so its machines may still run: set %s to the stateDir of forge.yaml and delete the environment again",
			input.TestID, recordDir, orchestrator.StateDirVariable)
	}
	return recordDir, stateDirOfTheCaller, nil
}

func namesResourcesOfThisEngine(metadata map[string]string) bool {
	for key := range metadata {
		if strings.HasPrefix(key, metadataKeyPrefix) {
			return true
		}
	}
	return false
}
