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
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alexandremahdhaoui/forge/pkg/engineframework"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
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

func digestOfTheEntry(spec map[string]any, env map[string]string) (string, error) {
	received, err := json.Marshal(struct {
		Spec map[string]any    `json:"spec,omitempty"`
		Env  map[string]string `json:"env,omitempty"`
	}{spec, env})
	if err != nil {
		return "", fmt.Errorf("computing the digest of the entry: %w", err)
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(received)), nil
}

func stateDirsForDelete(input engineframework.DeleteInput, specStateDir string) (recordDir, providerDir string, err error) {
	declaredDir, providerDir, err := stateDirsForCreate(specStateDir, input.RootDir)
	if err != nil {
		return "", "", err
	}
	dirOfTheMetadata := input.Metadata[stateDirMetadataKey]

	olderForgeHandsOverNoCreate := input.RootDir == ""
	if olderForgeHandsOverNoCreate {
		if dirOfTheMetadata != "" {
			return dirOfTheMetadata, "", refuseLostRecords(input, dirOfTheMetadata)
		}
		if !state.NewStore(declaredDir).Exists(input.TestID) {
			return "", "", refuseMissingRecord(input, declaredDir)
		}
		return declaredDir, providerDir, nil
	}

	digest, err := digestOfTheEntry(input.Spec, input.Env)
	if err != nil {
		return "", "", err
	}
	declared, err := recordIn(declaredDir, input.TestID)
	if err != nil {
		return "", "", err
	}
	isRecordOfAnOlderEngine := declared != nil && declared.EntryDigest == "" && dirOfTheMetadata == declaredDir
	switch {
	case declared != nil && (declared.EntryDigest == digest || isRecordOfAnOlderEngine):
		return declaredDir, providerDir, nil
	case declared != nil:
		return "", "", fmt.Errorf(
			"finding the record of this entry of testenv-vm in test environment %q: %s belongs to another entry, so nothing was deleted: delete the environment again after the other entry is gone",
			input.TestID, state.NewStore(declaredDir).RecordPath(input.TestID))
	case dirOfTheMetadata == declaredDir:
		return declaredDir, providerDir, refuseLostRecords(input, declaredDir)
	case dirOfTheMetadata == "":
		return "", "", refuseMissingRecord(input, declaredDir)
	}

	createdWithAnotherVariable, err := recordIn(dirOfTheMetadata, input.TestID)
	if err != nil {
		return "", "", err
	}
	if createdWithAnotherVariable == nil || createdWithAnotherVariable.EntryDigest != digest {
		return "", "", refuseMissingRecord(input, declaredDir)
	}
	return dirOfTheMetadata, "", nil
}

func recordIn(dir, testID string) (*v1.EnvironmentState, error) {
	store := state.NewStore(dir)
	if !store.Exists(testID) {
		return nil, nil
	}
	record, err := store.Load(testID)
	if err != nil {
		return nil, fmt.Errorf("reading the record of test environment %q: %w", testID, err)
	}
	return record, nil
}

func refuseLostRecords(input engineframework.DeleteInput, dir string) error {
	if err := state.NewStore(dir).CheckRecordDirectory(); err != nil {
		return fmt.Errorf(
			"finding the record of test environment %q: %w: %s: delete them by hand and remove the environment from the artifact store of forge",
			input.TestID, err, orchestrator.DescribeLostResources(input.TestID, input.Metadata))
	}
	return nil
}

func refuseMissingRecord(input engineframework.DeleteInput, dir string) error {
	return fmt.Errorf(
		"finding the record of test environment %q: %s does not exist: %s: set %s to the stateDir of forge.yaml and delete the environment again, or remove the environment from the artifact store of forge when none of them exists",
		input.TestID, state.NewStore(dir).RecordPath(input.TestID),
		orchestrator.DescribeLostResources(input.TestID, input.Metadata), orchestrator.StateDirVariable)
}
