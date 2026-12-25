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
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type engineInATerminal struct {
	t           *testing.T
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	providerLog string
	exited      chan struct{}
}

func providerThatNeedsThreeSecondsForAMachine(t *testing.T) (engine, logPath string) {
	t.Helper()
	dir := t.TempDir()
	engine, logPath = filepath.Join(dir, "provider"), filepath.Join(dir, "log")
	script := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %[1]q
  case "$line" in *'"vm_create"'*) sleep 3;; esac
  printf '%%s\n' "$line"
done | %[2]q --mcp
`, logPath, stubProviderBinary)
	if err := os.WriteFile(engine, []byte(script), 0o700); err != nil {
		t.Fatalf("writing the provider script: %v", err)
	}
	return engine, logPath
}

func createInATerminal(t *testing.T) *engineInATerminal {
	t.Helper()
	engine, logPath := providerThatNeedsThreeSecondsForAMachine(t)
	workDir := t.TempDir()
	cmd := exec.Command(engineBinary, "--mcp")
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), "TESTENV_VM_IMAGE_CACHE_DIR="+t.TempDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("opening the input of the engine: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("opening the output of the engine: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the engine: %v", err)
	}
	terminal := &engineInATerminal{t: t, cmd: cmd, stdin: stdin, stdout: stdout, providerLog: logPath, exited: make(chan struct{})}

	terminal.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "1"},
	}})
	terminal.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	terminal.send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{
		"name": "create",
		"arguments": map[string]any{
			"testID": "env", "stage": "e2e", "tmpDir": workDir, "metadata": map[string]string{},
			"spec": map[string]any{
				"providers": []any{map[string]any{"name": "stub", "engine": engine, "default": true}},
				"networks":  []any{map[string]any{"name": "one", "kind": "nat", "spec": map[string]any{"cidr": "192.168.100.0/24"}}},
				"vms": []any{map[string]any{"name": "a", "spec": map[string]any{
					"memory": 512, "vcpus": 1, "network": "one",
					"disk": map[string]any{"size": "4G"}, "boot": map[string]any{"order": []any{"hd"}},
				}}},
			},
		},
	}})
	terminal.waitForProviderCall("vm_create")
	return terminal
}

func (e *engineInATerminal) send(message map[string]any) {
	e.t.Helper()
	data, err := json.Marshal(message)
	if err != nil {
		e.t.Fatalf("writing a message: %v", err)
	}
	if _, err := e.stdin.Write(append(data, '\n')); err != nil {
		e.t.Fatalf("sending a message: %v", err)
	}
}

func (e *engineInATerminal) providerCalls() string {
	data, _ := os.ReadFile(e.providerLog)
	return string(data)
}

func (e *engineInATerminal) waitForProviderCall(tool string) {
	e.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(e.providerCalls(), `"`+tool+`"`) {
			return
		}
	}
	e.t.Fatalf("the engine never called %s: %s", tool, e.providerCalls())
}

func (e *engineInATerminal) pressCtrlC() {
	e.t.Helper()
	if err := syscall.Kill(-e.cmd.Process.Pid, syscall.SIGINT); err != nil {
		e.t.Fatalf("interrupting the engine: %v", err)
	}
}

func (e *engineInATerminal) waitForExit() {
	e.t.Helper()
	go func() {
		defer close(e.exited)
		_ = e.cmd.Wait()
	}()
	select {
	case <-e.exited:
	case <-time.After(20 * time.Second):
		_ = e.cmd.Process.Kill()
		e.t.Fatal("the engine did not end")
	}
}

func TestCtrlCDeletesTheMachineThatWasStarting(t *testing.T) {
	engine := createInATerminal(t)
	engine.pressCtrlC()

	var answer string
	for output := bufio.NewScanner(engine.stdout); output.Scan(); {
		if strings.Contains(output.Text(), `"id":2`) {
			answer = output.Text()
			break
		}
	}
	if !strings.Contains(answer, "the create was stopped") {
		t.Errorf("the engine answered %q, want that the create was stopped", answer)
	}
	for _, tool := range []string{"vm_delete", "network_delete"} {
		if !strings.Contains(engine.providerCalls(), tool) {
			t.Errorf("the provider never got %s: %s", tool, engine.providerCalls())
		}
	}
	_ = engine.stdin.Close()
	engine.waitForExit()
}

func TestCtrlCDeletesTheMachineAlsoWhenTheCallerEndsAtOnce(t *testing.T) {
	engine := createInATerminal(t)
	engine.pressCtrlC()
	_ = engine.stdin.Close()
	_ = engine.stdout.Close()

	engine.waitForExit()

	for _, tool := range []string{"vm_delete", "network_delete"} {
		if !strings.Contains(engine.providerCalls(), tool) {
			t.Errorf("the provider never got %s: %s", tool, engine.providerCalls())
		}
	}
}

func TestTheFirstCtrlCAfterTheCallerLeftDoesNotEndTheEngine(t *testing.T) {
	caller, leave := context.WithCancel(context.Background())
	interrupted, done := untilInterrupted(caller)
	defer done()
	leave()
	<-interrupted.Done()
	time.Sleep(50 * time.Millisecond)

	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
}

func TestASecondCtrlCEndsTheEngineAtOnceAndTheRecordStays(t *testing.T) {
	engine := createInATerminal(t)
	engine.pressCtrlC()
	time.Sleep(300 * time.Millisecond)
	begin := time.Now()
	engine.pressCtrlC()

	engine.waitForExit()

	if waited := time.Since(begin); waited > 2*time.Second {
		t.Errorf("the engine ended %s after the second interrupt", waited)
	}
	if records := recordedEnvironments(t, filepath.Join(engine.cmd.Dir, ".forge", "testenv-vm", "state")); len(records) != 1 {
		t.Errorf("records = %v, want the one of the interrupted create", records)
	}
}
