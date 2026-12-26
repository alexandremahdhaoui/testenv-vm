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

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"

	"github.com/alexandremahdhaoui/forge/pkg/engineframework"
	"github.com/alexandremahdhaoui/forge/pkg/enginestart"
	"github.com/alexandremahdhaoui/forge/pkg/engineversion"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/orchestrator"
)

var (
	orchestratorsMu sync.Mutex
	orchestrators   = map[string]*orchestrator.Orchestrator{}
)

func orchestratorFor(recordDir, providerDir string) (*orchestrator.Orchestrator, error) {
	orchestratorsMu.Lock()
	defer orchestratorsMu.Unlock()

	if err := os.Setenv(orchestrator.StateDirVariable, providerDir); err != nil {
		return nil, fmt.Errorf("setting %s to %q: %w", orchestrator.StateDirVariable, providerDir, err)
	}
	if o, exists := orchestrators[recordDir]; exists {
		return o, nil
	}
	o, err := orchestrator.NewOrchestrator(orchestrator.Config{
		Version:          engineversion.GetEffectiveVersion(Version),
		Resolve:          enginestart.Resolve,
		StateDir:         recordDir,
		ImageCacheDir:    os.Getenv("TESTENV_VM_IMAGE_CACHE_DIR"),
		CleanupOnFailure: getEnvOrDefault("TESTENV_VM_CLEANUP_ON_FAILURE", "true") == "true",
	})
	if err != nil {
		return nil, fmt.Errorf("creating the orchestrator of %s: %w", recordDir, err)
	}
	orchestrators[recordDir] = o
	return o, nil
}

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func Create(ctx context.Context, input engineframework.CreateInput, spec *v1.Spec) (*engineframework.TestEnvArtifact, error) {
	log.Printf("Handling create request: testID=%s, stage=%s", input.TestID, input.Stage)
	ctx, done := untilInterrupted(ctx)
	defer done()

	digest, err := digestOfTheEntry(input.Spec, input.Env)
	if err != nil {
		return nil, err
	}
	recordDir, providerDir, err := stateDirsForCreate(spec.StateDir, input.RootDir)
	if err != nil {
		return nil, err
	}
	spec.StateDir = providerDir

	o, err := orchestratorFor(recordDir, providerDir)
	if err != nil {
		return nil, err
	}

	createResult, err := o.Create(ctx, &v1.CreateInput{
		TestID:      input.TestID,
		EntryDigest: digest,
		Stage:       input.Stage,
		TmpDir:      input.TmpDir,
		RootDir:     input.RootDir,
		Metadata:    input.Metadata,
		Spec:        spec.ToMap(),
		Env:         input.Env,
	})
	if err != nil {
		log.Printf("Create failed: %v", err)
		return nil, err
	}

	result := &engineframework.TestEnvArtifact{
		TestID:           createResult.Artifact.TestID,
		Files:            createResult.Artifact.Files,
		Metadata:         createResult.Artifact.Metadata,
		ManagedResources: createResult.Artifact.ManagedResources,
		Env:              createResult.Artifact.Env,
	}
	result.Metadata[stateDirMetadataKey] = recordDir

	log.Printf("Create succeeded: testID=%s", input.TestID)
	return result, nil
}
