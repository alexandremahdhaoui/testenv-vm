//go:build unit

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

package provider

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alexandremahdhaoui/forge/pkg/enginestart"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const versionOfTheTests = "v1.2.3"

func newManagerOfTheTests() *Manager {
	return NewManager(versionOfTheTests, enginestart.Resolve)
}

func TestNewManager(t *testing.T) {
	m := newManagerOfTheTests()
	if m == nil {
		t.Fatal("NewManager returned nil")
	}
	if m.providers == nil {
		t.Error("providers map is nil")
	}
}

func TestManagerGet(t *testing.T) {
	t.Run("non-existent provider", func(t *testing.T) {
		m := newManagerOfTheTests()
		_, err := m.Get("non-existent")
		if err == nil {
			t.Error("expected error for non-existent provider")
		}
	})

	t.Run("stopped provider", func(t *testing.T) {
		m := newManagerOfTheTests()
		m.mu.Lock()
		m.providers["test"] = &ProviderInfo{
			Status: StatusStopped,
		}
		m.mu.Unlock()

		_, err := m.Get("test")
		if err == nil {
			t.Error("expected error for stopped provider")
		}
	})

	t.Run("failed provider", func(t *testing.T) {
		m := newManagerOfTheTests()
		m.mu.Lock()
		m.providers["test"] = &ProviderInfo{
			Status: StatusFailed,
		}
		m.mu.Unlock()

		_, err := m.Get("test")
		if err == nil {
			t.Error("expected error for failed provider")
		}
	})

	t.Run("running provider without client", func(t *testing.T) {
		m := newManagerOfTheTests()
		m.mu.Lock()
		m.providers["test"] = &ProviderInfo{
			Status: StatusRunning,
			Client: nil,
		}
		m.mu.Unlock()

		_, err := m.Get("test")
		if err == nil {
			t.Error("expected error for provider without client")
		}
	})
}

func TestManagerGetInfo(t *testing.T) {
	m := newManagerOfTheTests()

	t.Run("non-existent provider", func(t *testing.T) {
		info, exists := m.GetInfo("non-existent")
		if exists {
			t.Error("expected exists=false for non-existent provider")
		}
		if info != nil {
			t.Error("expected nil info for non-existent provider")
		}
	})

	t.Run("existing provider", func(t *testing.T) {
		expectedInfo := &ProviderInfo{
			Status: StatusRunning,
			Config: v1.ProviderConfig{Name: "test"},
		}
		m.mu.Lock()
		m.providers["test"] = expectedInfo
		m.mu.Unlock()

		info, exists := m.GetInfo("test")
		if !exists {
			t.Error("expected exists=true for existing provider")
		}
		if info != expectedInfo {
			t.Error("info does not match expected")
		}
	})
}

func TestManagerList(t *testing.T) {
	m := newManagerOfTheTests()

	names := m.List()
	if len(names) != 0 {
		t.Errorf("expected empty list, got %d items", len(names))
	}

	m.mu.Lock()
	m.providers["provider1"] = &ProviderInfo{Status: StatusRunning}
	m.providers["provider2"] = &ProviderInfo{Status: StatusStopped}
	m.providers["provider3"] = &ProviderInfo{Status: StatusFailed}
	m.mu.Unlock()

	names = m.List()
	if len(names) != 3 {
		t.Errorf("expected 3 providers, got %d", len(names))
	}

	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}
	for _, expected := range []string{"provider1", "provider2", "provider3"} {
		if !nameMap[expected] {
			t.Errorf("expected provider %s in list", expected)
		}
	}
}

func TestManagerStopNonExistent(t *testing.T) {
	m := newManagerOfTheTests()
	err := m.Stop("non-existent")
	if err == nil {
		t.Error("expected error for non-existent provider")
	}
}

func TestManagerStopAlreadyStopped(t *testing.T) {
	m := newManagerOfTheTests()
	m.mu.Lock()
	m.providers["test"] = &ProviderInfo{
		Status: StatusStopped,
	}
	m.mu.Unlock()

	err := m.Stop("test")
	if err != nil {
		t.Errorf("expected no error for already stopped provider, got: %v", err)
	}
}

func TestManagerStopAll(t *testing.T) {
	m := newManagerOfTheTests()

	m.mu.Lock()
	m.providers["provider1"] = &ProviderInfo{Status: StatusStopped}
	m.providers["provider2"] = &ProviderInfo{Status: StatusStopped}
	m.mu.Unlock()

	err := m.StopAll()
	if err != nil {
		t.Errorf("StopAll returned error: %v", err)
	}
}

func TestManagerConcurrentAccess(t *testing.T) {
	m := newManagerOfTheTests()

	m.mu.Lock()
	m.providers["test"] = &ProviderInfo{
		Status: StatusRunning,
		Client: nil,
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			_, _ = m.GetInfo("test")
			_ = m.List()
		})
		wg.Go(func() {
			m.mu.Lock()
			m.providers["test"].Status = StatusRunning
			m.mu.Unlock()
		})
	}
	wg.Wait()
}

func TestTheResolverOfForgeFindsTheProviderWithTheVersionOfTestenvVM(t *testing.T) {
	const engine = "forge://github.com/alexandremahdhaoui/testenv-vm/cmd/providers/testenv-vm-provider-stub"
	m := newManagerOfTheTests()
	var received []string
	m.resolve = func(engineURI, toolVersion string) (enginestart.Program, error) {
		received = append(received, engineURI, toolVersion)
		return enginestart.Program{Path: "go", Args: []string{"run", "provider"}}, nil
	}

	cmd, err := m.commandOf(engine)
	if err != nil {
		t.Fatalf("the manager refuses %s: %v", engine, err)
	}

	if want := []string{engine, versionOfTheTests}; !slices.Equal(received, want) {
		t.Errorf("the resolver received %q, want %q", received, want)
	}
	if want := []string{"go", "run", "provider", "--mcp"}; !slices.Equal(cmd.Args, want) {
		t.Errorf("the provider starts with %q, want %q", cmd.Args, want)
	}
}

func TestAnAddressWithTheSchemeGoIsRefusedWithItsNewForm(t *testing.T) {
	m := newManagerOfTheTests()

	err := m.Start(v1.ProviderConfig{Name: "libvirt", Engine: "go://github.com/user/repo/cmd/tool@v1.0.0"})

	if err == nil {
		t.Fatal("the manager accepts an address with the scheme go://")
	}
	for _, part := range []string{`"libvirt"`, `"go://github.com/user/repo/cmd/tool@v1.0.0"`, `"forge://github.com/user/repo/cmd/tool@v1.0.0"`, "complete address"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("the refusal %q does not name %s", err, part)
		}
	}
}

func TestEveryOtherSchemeIsRefusedByTheResolverOfForge(t *testing.T) {
	m := newManagerOfTheTests()

	if _, err := m.commandOf("https://github.com/user/repo"); !errors.Is(err, enginestart.ErrScheme) {
		t.Errorf("https:// answered %v, want %v", err, enginestart.ErrScheme)
	}
	if _, err := m.commandOf("alias://provider"); !errors.Is(err, enginestart.ErrAlias) {
		t.Errorf("alias:// answered %v, want %v", err, enginestart.ErrAlias)
	}
}

func TestThePathOfAProgramIsRefusedWithTheAddressToWrite(t *testing.T) {
	m := newManagerOfTheTests()

	for path, address := range map[string]string{
		"sh":                                   "forge://sh",
		"/bin/sh":                              "forge://sh",
		"./build/bin/testenv-vm-provider-stub": "forge://testenv-vm-provider-stub",
	} {
		err := m.Start(v1.ProviderConfig{Name: "local", Engine: path})
		if err == nil {
			t.Fatalf("the manager starts the path %s", path)
		}
		for _, part := range []string{`"local"`, `"` + path + `"`, "Write a forge:// address, for example " + address} {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("the refusal %q does not name %s", err, part)
			}
		}
	}
}

func TestManagerStartWithInvalidEngine(t *testing.T) {
	m := newManagerOfTheTests()

	config := v1.ProviderConfig{
		Name:   "test-provider",
		Engine: "/nonexistent/binary/path",
	}

	err := m.Start(config)
	if err == nil {
		t.Error("expected error for invalid engine path")
	}

	info, exists := m.GetInfo("test-provider")
	if !exists {
		t.Error("expected provider info to exist even on failure")
	}
	if info != nil && info.Status != StatusFailed {
		t.Errorf("expected status=failed, got %s", info.Status)
	}
}

func TestManagerStartDuplicateProvider(t *testing.T) {
	m := newManagerOfTheTests()

	m.mu.Lock()
	m.providers["test-provider"] = &ProviderInfo{
		Config: v1.ProviderConfig{Name: "test-provider"},
		Status: StatusRunning,
	}
	m.mu.Unlock()

	config := v1.ProviderConfig{
		Name:   "test-provider",
		Engine: "echo",
	}

	err := m.Start(config)
	if err == nil {
		t.Error("expected error for duplicate running provider")
	}
}
