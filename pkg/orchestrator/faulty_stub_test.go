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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/alexandremahdhaoui/forge/pkg/enginestart"
	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
	"github.com/alexandremahdhaoui/testenv-vm/internal/providers/stub"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const faultyStubDirVariable = "TESTENV_VM_FAULTY_STUB_DIR"

func TestMain(m *testing.M) {
	if dir := os.Getenv(faultyStubDirVariable); dir != "" {
		if err := serveFaultyStub(dir); err != nil {
			fmt.Fprintln(os.Stderr, "serving the faulty stub:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if order := os.Getenv(engineOrderVariable); order != "" {
		if err := runEngineOrder(order); err != nil {
			fmt.Fprintln(os.Stderr, "running the engine order:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func serveFaultyStub(dir string) error {
	provider := stub.NewProvider()
	server := mcp.NewServer(&mcp.Implementation{Name: "faulty-stub", Version: "1"}, nil)
	for _, tool := range []string{
		"provider_capabilities", "key_create", "key_delete", "network_create", "network_delete",
		"network_list", "vm_create", "vm_delete", "vm_list",
	} {
		server.AddTool(
			&mcp.Tool{Name: tool, InputSchema: map[string]any{"type": "object"}},
			func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				answer, err := faultyStubAnswer(ctx, provider, dir, tool, request.Params.Arguments)
				if err != nil {
					return nil, err
				}
				data, err := json.Marshal(answer)
				if err != nil {
					return nil, err
				}
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil
			},
		)
	}
	return server.Run(context.Background(), &mcp.StdioTransport{})
}

var faultyStubOperations atomic.Int64

func waitAsTold(ctx context.Context, dir, tool, name string) bool {
	told, err := os.ReadFile(filepath.Join(dir, "wait."+tool+"."+name))
	if err != nil {
		told, err = os.ReadFile(filepath.Join(dir, "wait."+tool))
	}
	if err != nil {
		return true
	}
	duration, err := time.ParseDuration(string(told))
	if err != nil {
		panic(err)
	}
	if fileExists(filepath.Join(dir, "deaf")) {
		ctx = context.Background()
	}
	select {
	case <-time.After(duration):
		return true
	case <-ctx.Done():
		return false
	}
}

func killEngineAsTold(dir string, operation int64, moment string) {
	told, err := os.ReadFile(filepath.Join(dir, "crash"))
	if err == nil && string(told) == fmt.Sprintf("%s operation %d", moment, operation) {
		_ = syscall.Kill(os.Getppid(), syscall.SIGKILL)
	}
}

func faultyStubAnswer(ctx context.Context, provider *stub.Provider, dir, tool string, arguments json.RawMessage) (*providerv1.OperationResult, error) {
	var named struct {
		Name string `json:"name"`
	}
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &named); err != nil {
			return nil, err
		}
	}
	if named.Name != "" {
		if err := appendLine(filepath.Join(dir, "calls"), tool+" "+named.Name); err != nil {
			return nil, err
		}
		trace := filepath.Join(dir, "trace")
		if err := appendLine(trace, "begin "+tool+" "+named.Name); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "arguments."+tool+"."+named.Name), arguments, 0o600); err != nil {
			return nil, err
		}
		operation := faultyStubOperations.Add(1)
		killEngineAsTold(dir, operation, "before")
		defer func() {
			_ = appendLine(trace, "end "+tool+" "+named.Name)
			killEngineAsTold(dir, operation, "after")
		}()
	}
	if !waitAsTold(ctx, dir, tool, named.Name) {
		return providerv1.ErrorResult(providerv1.NewProviderError("the stub stopped "+tool, true)), nil
	}
	for fileExists(filepath.Join(dir, "hang."+tool)) {
		time.Sleep(5 * time.Millisecond)
	}
	if fileExists(filepath.Join(dir, "fail."+tool)) || fileExists(filepath.Join(dir, "fail."+tool+"."+named.Name)) {
		return providerv1.ErrorResult(providerv1.NewProviderError("the stub fails "+tool, false)), nil
	}

	switch tool {
	case "provider_capabilities":
		capabilities := provider.Capabilities()
		if fileExists(filepath.Join(dir, "silent-on-concurrency")) {
			capabilities.ConcurrentRequests = false
		}
		capabilities.DeletesFromRecorded = fileExists(filepath.Join(dir, "deletes-from-recorded"))
		return providerv1.SuccessResult(capabilities), nil
	case "key_create":
		var request providerv1.KeyCreateRequest
		if err := json.Unmarshal(arguments, &request); err != nil {
			return nil, err
		}
		return provider.KeyCreate(&request), nil
	case "network_create":
		var request providerv1.NetworkCreateRequest
		if err := json.Unmarshal(arguments, &request); err != nil {
			return nil, err
		}
		return provider.NetworkCreate(&request), nil
	case "vm_create":
		var request providerv1.VMCreateRequest
		if err := json.Unmarshal(arguments, &request); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "request."+request.Name), arguments, 0o600); err != nil {
			return nil, err
		}
		return provider.VMCreate(&request), nil
	case "key_delete":
		return provider.KeyDelete(named.Name), nil
	case "network_delete":
		return provider.NetworkDelete(named.Name), nil
	case "vm_delete":
		return provider.VMDelete(named.Name), nil
	case "network_list":
		return provider.NetworkList(nil), nil
	case "vm_list":
		return provider.VMList(nil), nil
	}
	return nil, fmt.Errorf("the faulty stub does not know the tool %q", tool)
}

func appendLine(path, line string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(line + "\n")
	return errors.Join(writeErr, file.Close())
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

type faultyStub struct {
	t      *testing.T
	dir    string
	engine string
}

func programOfTheAddress(engine, _ string) (enginestart.Program, error) {
	program := strings.TrimPrefix(engine, "forge://")
	_, err := os.Stat(program)
	return enginestart.Program{Path: program}, err
}

func newFaultyStub(t *testing.T) *faultyStub {
	t.Helper()
	dir := t.TempDir()
	s := &faultyStub{t: t, dir: dir, engine: filepath.Join(dir, "engine")}
	s.install()
	return s
}

func (s *faultyStub) install() {
	s.t.Helper()
	script := fmt.Sprintf("#!/bin/sh\n%s=%q exec %q \"$@\"\n", faultyStubDirVariable, s.dir, os.Args[0])
	if err := os.WriteFile(s.engine, []byte(script), 0o700); err != nil {
		s.t.Fatalf("installing the faulty stub: %v", err)
	}
}

func (s *faultyStub) uninstall() {
	s.t.Helper()
	if err := os.Remove(s.engine); err != nil {
		s.t.Fatalf("removing the faulty stub: %v", err)
	}
}

func (s *faultyStub) start(fault string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, fault), nil, 0o600); err != nil {
		s.t.Fatalf("starting the fault %s: %v", fault, err)
	}
}

func (s *faultyStub) stop(fault string) {
	s.t.Helper()
	if err := os.Remove(filepath.Join(s.dir, fault)); err != nil {
		s.t.Fatalf("stopping the fault %s: %v", fault, err)
	}
}

func (s *faultyStub) calls(tool string) []string {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "calls"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.t.Fatalf("reading the calls: %v", err)
	}
	var names []string
	for line := range strings.Lines(string(data)) {
		if name, found := strings.CutPrefix(strings.TrimSpace(line), tool+" "); found {
			names = append(names, name)
		}
	}
	return names
}

func (s *faultyStub) tell(order, content string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, order), []byte(content), 0o600); err != nil {
		s.t.Fatalf("telling the stub %s: %v", order, err)
	}
}

func (s *faultyStub) trace() []string {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "trace"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.t.Fatalf("reading the trace: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func (s *faultyStub) position(event, tool, name string) int {
	s.t.Helper()
	line := event + " " + tool + " " + shortHash("env") + "-" + name
	position := slices.Index(s.trace(), line)
	if position < 0 {
		s.t.Fatalf("the trace holds no %q: %v", line, s.trace())
	}
	return position
}

func (s *faultyStub) mostAtOnce(tool string) int {
	s.t.Helper()
	running, most := 0, 0
	for _, line := range s.trace() {
		if strings.HasPrefix(line, "begin "+tool+" ") {
			running++
		}
		if strings.HasPrefix(line, "end "+tool+" ") {
			running--
		}
		most = max(most, running)
	}
	return most
}

func (s *faultyStub) leftResources() []string {
	s.t.Helper()
	left := map[string]bool{}
	for _, line := range s.trace() {
		event, operation, _ := strings.Cut(line, " ")
		tool, name, _ := strings.Cut(operation, " ")
		if kind, creates := strings.CutSuffix(tool, "_create"); creates && event == "begin" {
			left[kind+"/"+name] = true
		}
		if kind, deletes := strings.CutSuffix(tool, "_delete"); deletes && event == "end" {
			delete(left, kind+"/"+name)
		}
	}
	return slices.Sorted(maps.Keys(left))
}

func (s *faultyStub) vmRequest(name string) providerv1.VMCreateRequest {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "request."+name))
	if err != nil {
		s.t.Fatalf("reading the vm_create request of %s: %v", name, err)
	}
	var request providerv1.VMCreateRequest
	if err := json.Unmarshal(data, &request); err != nil {
		s.t.Fatalf("parsing the vm_create request of %s: %v", name, err)
	}
	return request
}

func (s *faultyStub) waitForCall(tool string) {
	s.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if len(s.calls(tool)) > 0 {
			return
		}
	}
	s.t.Fatalf("the engine never called %s", tool)
}

func (s *faultyStub) spec(networks, vms []any) map[string]any {
	return map[string]any{
		"providers": []any{map[string]any{"name": "stub", "engine": "forge://" + s.engine, "default": true}},
		"networks":  networks,
		"vms":       vms,
	}
}

func natNetwork(name, cidr string) map[string]any {
	return map[string]any{"name": name, "kind": "nat", "provider": "stub", "spec": map[string]any{"cidr": cidr}}
}

func smallVM(name, network, hostname string) map[string]any {
	return map[string]any{"name": name, "provider": "stub", "spec": map[string]any{
		"memory": 512, "vcpus": 1, "network": network,
		"disk":      map[string]any{"size": "4G"},
		"boot":      map[string]any{"order": []any{"hd"}},
		"cloudInit": map[string]any{"hostname": hostname},
	}}
}

func orchestratorIn(t *testing.T, stateDir string) *Orchestrator {
	t.Helper()
	o, err := NewOrchestrator(Config{Resolve: programOfTheAddress, StateDir: stateDir, ImageCacheDir: t.TempDir(), CleanupOnFailure: true})
	if err != nil {
		t.Fatalf("NewOrchestrator() error = %v", err)
	}
	t.Cleanup(func() { _ = o.Close() })
	return o
}

func mustCreate(t *testing.T, o *Orchestrator, spec map[string]any) *CreateResult {
	t.Helper()
	result, err := createEnv(t, o, spec)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	return result
}

func createEnv(t *testing.T, o *Orchestrator, spec map[string]any) (*CreateResult, error) {
	t.Helper()
	return o.Create(context.Background(), &v1.CreateInput{TestID: "env", Stage: "s", TmpDir: t.TempDir(), Spec: spec})
}

func deleteEnv(o *Orchestrator) error {
	return o.Delete(context.Background(), &v1.DeleteInput{TestID: "env"})
}

func runningVMs(t *testing.T, o *Orchestrator) []string {
	t.Helper()
	return listed(t, o, "vm_list", "name")
}

func listed(t *testing.T, o *Orchestrator, tool, key string) []string {
	t.Helper()
	result, err := o.manager.Call(context.Background(), "stub", tool, map[string]any{})
	if err != nil {
		t.Fatalf("calling %s: %v", tool, err)
	}
	data, err := json.Marshal(result.Resource)
	if err != nil {
		t.Fatalf("reading the answer of %s: %v", tool, err)
	}
	var resources []map[string]any
	if err := json.Unmarshal(data, &resources); err != nil {
		t.Fatalf("parsing the answer of %s: %v", tool, err)
	}
	values := []string{}
	for _, resource := range resources {
		values = append(values, fmt.Sprint(resource[key]))
	}
	slices.Sort(values)
	return values
}
