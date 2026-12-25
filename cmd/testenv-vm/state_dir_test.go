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

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const prefixOfEnv = "b77349bf"

var (
	engineBinary       string
	stubProviderBinary string
)

func TestMain(m *testing.M) {
	os.Exit(runWithBuiltPrograms(m))
}

func runWithBuiltPrograms(m *testing.M) int {
	dir, err := os.MkdirTemp("", "testenv-vm-engine-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating the directory of the built programs:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()

	engineBinary = filepath.Join(dir, "testenv-vm")
	stubProviderBinary = filepath.Join(dir, "testenv-vm-provider-stub")
	for binary, source := range map[string]string{
		engineBinary:       ".",
		stubProviderBinary: "../providers/testenv-vm-provider-stub",
	} {
		if output, err := exec.Command("go", "build", "-o", binary, source).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "building %s: %v\n%s", source, err, output)
			return 1
		}
	}
	return m.Run()
}

type engineCall struct {
	workDir  string
	stateDir string
	tool     string
	args     map[string]any
}

type engineAnswer struct {
	failed   bool
	message  string
	metadata map[string]string
}

func callEngineInNewProcess(t *testing.T, call engineCall) engineAnswer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	cmd := exec.Command(engineBinary, "--mcp")
	cmd.Dir = call.workDir
	cmd.Env = append(os.Environ(),
		"TESTENV_VM_STATE_DIR="+call.stateDir,
		"TESTENV_VM_IMAGE_CACHE_DIR="+t.TempDir(),
	)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("starting the engine: %v", err)
	}
	defer func() { _ = session.Close() }()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: call.tool, Arguments: call.args})
	if err != nil {
		t.Fatalf("calling %s: %v", call.tool, err)
	}
	answer := engineAnswer{failed: result.IsError}
	if text, ok := result.Content[0].(*mcp.TextContent); ok {
		answer.message = text.Text
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("reading the artifact: %v", err)
	}
	var artifact struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatalf("parsing the artifact: %v", err)
	}
	answer.metadata = artifact.Metadata
	return answer
}

func createWithDeclaredStateDir(t *testing.T, workDir, declaredStateDir string) engineAnswer {
	t.Helper()
	return createWithProvider(t, workDir, declaredStateDir, stubProviderBinary)
}

func providerThatLogsItsStateDir(t *testing.T) (engine, logPath string) {
	t.Helper()
	dir := t.TempDir()
	engine, logPath = filepath.Join(dir, "provider"), filepath.Join(dir, "log")
	script := fmt.Sprintf("#!/bin/sh\necho \"$TESTENV_VM_STATE_DIR\" >> %q\nexec %q \"$@\"\n", logPath, stubProviderBinary)
	if err := os.WriteFile(engine, []byte(script), 0o700); err != nil {
		t.Fatalf("writing the provider script: %v", err)
	}
	return engine, logPath
}

func createWithProvider(t *testing.T, workDir, declaredStateDir, engine string) engineAnswer {
	t.Helper()
	spec := map[string]any{
		"providers": []any{map[string]any{"name": "stub", "engine": engine, "default": true}},
		"networks": []any{map[string]any{
			"name": "one", "kind": "nat", "provider": "stub",
			"spec": map[string]any{"cidr": "192.168.100.0/24"},
		}},
	}
	if declaredStateDir != "" {
		spec["stateDir"] = declaredStateDir
	}
	answer := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "create", args: map[string]any{
		"testID": "env", "stage": "e2e", "tmpDir": workDir, "metadata": map[string]string{}, "spec": spec,
	}})
	if answer.failed {
		t.Fatalf("create failed: %s", answer.message)
	}
	return answer
}

func deleteArgs(metadata map[string]string) map[string]any {
	return map[string]any{"testID": "env", "metadata": metadata}
}

func recordedEnvironments(t *testing.T, stateDir string) []string {
	t.Helper()
	records, err := filepath.Glob(filepath.Join(stateDir, "state", "testenv-*.json"))
	if err != nil {
		t.Fatalf("listing the records in %s: %v", stateDir, err)
	}
	return records
}

func metadataOfAnOlderEngine(metadata map[string]string) map[string]string {
	older := map[string]string{}
	for key, value := range metadata {
		if key != "testenv-vm.stateDir" {
			older[key] = value
		}
	}
	return older
}

func TestDeleteInANewProcessFindsTheStateDirectoryThatTheSpecDeclared(t *testing.T) {
	workDir := t.TempDir()
	stateDir := filepath.Join(workDir, "declared")
	created := createWithDeclaredStateDir(t, workDir, stateDir)
	if len(recordedEnvironments(t, stateDir)) != 1 {
		t.Fatalf("create left no record in %s", stateDir)
	}

	deleted := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "delete", args: deleteArgs(created.metadata)})

	if deleted.failed {
		t.Fatalf("delete failed: %s", deleted.message)
	}
	if records := recordedEnvironments(t, stateDir); len(records) != 0 {
		t.Errorf("delete reported success and left %v", records)
	}
}

func TestDeleteFromAnotherWorkingDirectoryFindsARelativeStateDirectory(t *testing.T) {
	for _, declared := range []string{"relative", ""} {
		workDir := t.TempDir()
		stateDir := filepath.Join(workDir, declared)
		if declared == "" {
			stateDir = filepath.Join(workDir, ".forge", "testenv-vm", "state")
		}
		created := createWithDeclaredStateDir(t, workDir, declared)
		if len(recordedEnvironments(t, stateDir)) != 1 {
			t.Fatalf("create left no record in %s", stateDir)
		}

		deleted := callEngineInNewProcess(t, engineCall{workDir: t.TempDir(), tool: "delete", args: deleteArgs(created.metadata)})

		if deleted.failed {
			t.Fatalf("delete failed: %s", deleted.message)
		}
		if records := recordedEnvironments(t, stateDir); len(records) != 0 {
			t.Errorf("stateDir %q: delete reported success and left %v", declared, records)
		}
	}
}

func TestTheProviderOfADeleteUsesTheStateDirectoryOfTheProviderOfTheCreate(t *testing.T) {
	for _, declared := range []string{"declared", ""} {
		workDir := t.TempDir()
		engine, logPath := providerThatLogsItsStateDir(t)
		created := createWithProvider(t, workDir, declared, engine)
		deleted := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "delete", args: deleteArgs(created.metadata)})
		if deleted.failed {
			t.Fatalf("delete failed: %s", deleted.message)
		}

		providerDir := ""
		if declared != "" {
			providerDir = filepath.Join(workDir, declared)
		}
		log, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("reading the provider log: %v", err)
		}
		if want := providerDir + "\n" + providerDir + "\n"; string(log) != want {
			t.Errorf("stateDir %q: the providers of create and delete got %q, want %q", declared, log, want)
		}
	}
}

func TestDeleteRefusesAnOlderEnvironmentWhoseStateDirectoryNobodyNames(t *testing.T) {
	workDir := t.TempDir()
	stateDir := filepath.Join(workDir, "declared")
	created := createWithDeclaredStateDir(t, workDir, stateDir)
	older := metadataOfAnOlderEngine(created.metadata)

	refused := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "delete", args: deleteArgs(older)})
	if !refused.failed || !strings.Contains(refused.message, "TESTENV_VM_STATE_DIR") {
		t.Fatalf("delete answered failed=%v %q, want a refusal that names TESTENV_VM_STATE_DIR", refused.failed, refused.message)
	}

	deleted := callEngineInNewProcess(t, engineCall{workDir: workDir, stateDir: stateDir, tool: "delete", args: deleteArgs(older)})
	if deleted.failed {
		t.Fatalf("delete failed although TESTENV_VM_STATE_DIR names the directory: %s", deleted.message)
	}
	if records := recordedEnvironments(t, stateDir); len(records) != 0 {
		t.Errorf("delete reported success and left %v", records)
	}
}

func TestDeleteRefusesWhenNeitherTheMetadataNorARecordNamesTheEnvironment(t *testing.T) {
	workDir := t.TempDir()
	stateDir := filepath.Join(workDir, "declared")
	created := createWithDeclaredStateDir(t, workDir, stateDir)

	for name, call := range map[string]engineCall{
		"a typo in TESTENV_VM_STATE_DIR": {stateDir: stateDir + "-typo", args: deleteArgs(metadataOfAnOlderEngine(created.metadata))},
		"empty metadata":                 {args: deleteArgs(map[string]string{})},
		"metadata of another engine":     {args: deleteArgs(map[string]string{"testenv-kind.clusterName": "c"})},
	} {
		call.workDir, call.tool = workDir, "delete"
		if answer := callEngineInNewProcess(t, call); !answer.failed || !strings.Contains(answer.message, "TESTENV_VM_STATE_DIR") {
			t.Errorf("%s: delete answered failed=%v %q, want a refusal that names TESTENV_VM_STATE_DIR", name, answer.failed, answer.message)
		} else if !strings.Contains(answer.message, prefixOfEnv+"-") {
			t.Errorf("%s: delete answered %q, want the provider names of the resources in it", name, answer.message)
		}
	}
	if records := recordedEnvironments(t, stateDir); len(records) != 1 {
		t.Errorf("records = %v, want the one of the environment that still exists", records)
	}
}

func TestASecondDeleteSucceedsWhenTheMetadataNamesTheStateDirectory(t *testing.T) {
	workDir := t.TempDir()
	created := createWithDeclaredStateDir(t, workDir, filepath.Join(workDir, "declared"))
	for range 2 {
		deleted := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "delete", args: deleteArgs(created.metadata)})
		if deleted.failed {
			t.Fatalf("delete failed: %s", deleted.message)
		}
	}
}

func TestDeleteRefusesWhenTheDirectoryOfTheRecordsIsLost(t *testing.T) {
	workDir := t.TempDir()
	stateDir := filepath.Join(workDir, "declared")
	created := createWithDeclaredStateDir(t, workDir, stateDir)
	records := filepath.Join(stateDir, "state")

	for _, lost := range []string{records, stateDir} {
		if err := os.RemoveAll(lost); err != nil {
			t.Fatalf("losing the directory: %v", err)
		}
		refused := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "delete", args: deleteArgs(created.metadata)})
		if !refused.failed {
			t.Fatalf("delete reported success although %s is gone and the network still exists", lost)
		}
		for _, part := range []string{records, prefixOfEnv + "-one", "artifact store of forge"} {
			if !strings.Contains(refused.message, part) {
				t.Errorf("delete answered %q, want %q in it", refused.message, part)
			}
		}
		if _, err := os.Stat(records); err == nil {
			t.Fatalf("the refused delete created %s, so the next delete would report success", records)
		}
	}
}

func createThatNeverStartsItsProvider(t *testing.T, workDir, rootDir string) {
	t.Helper()
	answer := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "create", args: map[string]any{
		"testID": "env", "stage": "e2e", "tmpDir": t.TempDir(), "rootDir": rootDir, "metadata": map[string]string{},
		"spec": map[string]any{
			"providers": []any{map[string]any{"name": "stub", "engine": filepath.Join(workDir, "missing"), "default": true}},
		},
	}})
	if !answer.failed {
		t.Fatal("create succeeded without a provider")
	}
}

func TestDeleteSucceedsAfterACreateThatFailedBeforeItsFirstResource(t *testing.T) {
	workDir := t.TempDir()
	createThatNeverStartsItsProvider(t, workDir, workDir)

	deleted := callEngineInNewProcess(t, engineCall{workDir: workDir, tool: "delete", args: deleteArgs(map[string]string{})})

	if deleted.failed {
		t.Fatalf("delete failed: %s", deleted.message)
	}
	if records := recordedEnvironments(t, filepath.Join(workDir, ".forge", "testenv-vm", "state")); len(records) != 0 {
		t.Errorf("delete left %v", records)
	}
}

func TestDeleteAfterAFailedCreateFindsTheStateDirectoryInWhatTheCreateReceived(t *testing.T) {
	for _, declared := range []string{"declared", ""} {
		project := t.TempDir()
		args := map[string]any{
			"testID": "env", "stage": "e2e", "tmpDir": t.TempDir(), "rootDir": project, "metadata": map[string]string{},
			"spec": map[string]any{
				"providers": []any{map[string]any{"name": "stub", "engine": filepath.Join(project, "missing"), "default": true}},
			},
		}
		stateDir := filepath.Join(project, ".forge", "testenv-vm", "state")
		if declared != "" {
			stateDir = filepath.Join(project, declared)
			args["spec"].(map[string]any)["stateDir"] = stateDir
		}
		if created := callEngineInNewProcess(t, engineCall{workDir: t.TempDir(), tool: "create", args: args}); !created.failed {
			t.Fatal("create succeeded without a provider")
		}
		if len(recordedEnvironments(t, stateDir)) != 1 {
			t.Fatalf("the failed create left no record in %s", stateDir)
		}

		deleted := callEngineInNewProcess(t, engineCall{workDir: t.TempDir(), tool: "delete", args: args})

		if deleted.failed {
			t.Fatalf("stateDir %q: delete failed: %s", declared, deleted.message)
		}
		if records := recordedEnvironments(t, stateDir); len(records) != 0 {
			t.Errorf("stateDir %q: delete reported success and left %v", declared, records)
		}
	}
}

func TestTheDefaultStateDirectoryLiesInTheProjectAlsoWhenTheEngineRunsElsewhere(t *testing.T) {
	project := t.TempDir()
	createThatNeverStartsItsProvider(t, t.TempDir(), project)

	if records := recordedEnvironments(t, filepath.Join(project, ".forge", "testenv-vm", "state")); len(records) != 1 {
		t.Errorf("records in the project = %v, want one", records)
	}
}
