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

package libvirt

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

type blockedDiskTool struct {
	t   *testing.T
	dir string
}

func providerWithABlockedDiskTool(t *testing.T) (*Provider, *blockedDiskTool) {
	t.Helper()
	tool := &blockedDiskTool{t: t, dir: t.TempDir()}
	script := fmt.Sprintf("#!/bin/sh\ntouch %[1]s/begun.$$\nwhile [ ! -e %[1]s/go ]; do sleep 0.01; done\n", tool.dir)
	path := filepath.Join(tool.dir, "qemu-img")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("writing the disk tool: %v", err)
	}
	provider := providerWithoutLibvirt(t)
	provider.config.QemuImgPath = path
	provider.networks["network"] = &providerv1.NetworkState{Name: "network", Status: "active"}
	return provider, tool
}

func (b *blockedDiskTool) waitForDisks(count int) {
	b.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if begun, _ := filepath.Glob(filepath.Join(b.dir, "begun.*")); len(begun) == count {
			return
		}
	}
	b.t.Fatalf("the provider never worked on %d disks at once", count)
}

func (b *blockedDiskTool) release() {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.dir, "go"), nil, 0o600); err != nil {
		b.t.Fatalf("releasing the disk tool: %v", err)
	}
}

func startMachine(ctx context.Context, t *testing.T, provider *Provider, name string) <-chan *providerv1.OperationResult {
	t.Helper()
	answer := make(chan *providerv1.OperationResult, 1)
	request := &providerv1.VMCreateRequest{
		Name:          name,
		ConsoleOutput: filepath.Join(t.TempDir(), "console", name),
		Spec:          providerv1.VMSpec{Memory: 256, VCPUs: 1, Network: "network"},
	}
	go func() { answer <- provider.VMCreate(ctx, request) }()
	return answer
}

func assertCode(t *testing.T, what string, result *providerv1.OperationResult, code string) {
	t.Helper()
	if result.Success || result.Error.Code != code {
		t.Errorf("%s = %+v %+v, want %s", what, result, result.Error, code)
	}
}

func TestTheProviderDeclaresThatItWorksOnSeveralRequestsAtOnce(t *testing.T) {
	if !(&Provider{}).Capabilities().ConcurrentRequests {
		t.Error("the provider does not declare concurrentRequests")
	}
}

func TestTwoMachinesStartAtTheSameTimeAndTheProviderStillAnswers(t *testing.T) {
	provider, tool := providerWithABlockedDiskTool(t)
	first := startMachine(context.Background(), t, provider, "first")
	second := startMachine(context.Background(), t, provider, "second")
	tool.waitForDisks(2)

	if result := provider.VMList(nil); len(result.Resource.([]*providerv1.VMState)) != 2 {
		t.Errorf("VMList() = %+v, want both starting machines", result.Resource)
	}
	assertCode(t, "a second start of one machine", <-startMachine(context.Background(), t, provider, "first"), providerv1.ErrCodeAlreadyExists)
	assertCode(t, "deleting a starting machine", provider.VMDelete("first"), providerv1.ErrCodeResourceBusy)
	assertCode(t, "deleting the network of a starting machine", provider.NetworkDelete("network"), providerv1.ErrCodeResourceBusy)

	tool.release()
	<-first
	<-second
	if len(provider.vms) != 0 {
		t.Errorf("machines %v stay although their start failed", provider.vms)
	}
}

func TestACanceledStartRemovesItsDiskAndNeverStartsTheMachine(t *testing.T) {
	provider, tool := providerWithABlockedDiskTool(t)
	ctx, cancel := context.WithCancel(context.Background())
	answer := startMachine(ctx, t, provider, "machine")
	tool.waitForDisks(1)
	disk := provider.diskPath("machine")
	if err := os.MkdirAll(filepath.Dir(disk), 0o755); err != nil {
		t.Fatalf("creating the disk directory: %v", err)
	}
	if err := os.WriteFile(disk, nil, 0o600); err != nil {
		t.Fatalf("writing the disk: %v", err)
	}
	cancel()
	tool.release()

	result := <-answer
	if result.Success || !strings.Contains(result.Error.Message, "the start of vm machine was stopped") {
		t.Errorf("VMCreate() = %+v %+v, want the stopped start", result, result.Error)
	}
	if _, err := os.Stat(disk); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the disk %s stays", disk)
	}
}

func TestAWaitForAPortEndsWithTheCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	begin := time.Now()
	if err := waitForTCP(ctx, &providerv1.TCPReadinessSpec{Port: 1, Timeout: "1m"}, "127.0.0.1"); err == nil {
		t.Error("waitForTCP() reported a port that nobody opened")
	}
	if waited := time.Since(begin); waited > 10*time.Second {
		t.Errorf("the wait ended after %s", waited)
	}
}
