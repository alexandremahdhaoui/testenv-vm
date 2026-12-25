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
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/alexandremahdhaoui/forge/pkg/enginestart"
	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const (
	StatusRunning = "running"
	StatusStopped = "stopped"
	StatusFailed  = "failed"
)

type ProviderInfo struct {
	Config       v1.ProviderConfig
	Client       *Client
	Capabilities *providerv1.CapabilitiesResponse
	Status       string

	oneAtATime sync.Mutex
}

type Manager struct {
	version   string
	resolve   func(engineURI, toolVersion string) (enginestart.Program, error)
	providers map[string]*ProviderInfo
	mu        sync.RWMutex
}

func NewManager(version string) *Manager {
	return &Manager{
		version:   version,
		resolve:   enginestart.Resolve,
		providers: make(map[string]*ProviderInfo),
	}
}

func (m *Manager) Start(config v1.ProviderConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if info, exists := m.providers[config.Name]; exists {
		if info.Status == StatusRunning {
			return fmt.Errorf("provider %q is already running", config.Name)
		}
	}

	log.Printf("Starting provider %q with engine %q", config.Name, config.Engine)

	cmd, err := m.commandOf(config.Engine)
	if err != nil {
		m.providers[config.Name] = &ProviderInfo{Config: config, Status: StatusFailed}
		return fmt.Errorf("failed to resolve engine for provider %q: %w", config.Name, err)
	}

	client, err := NewClient(cmd)
	if err != nil {
		m.providers[config.Name] = &ProviderInfo{Config: config, Status: StatusFailed}
		return fmt.Errorf("failed to start provider %q: %w", config.Name, err)
	}

	capabilities, err := client.Capabilities()
	if err != nil {
		_ = client.Close()
		m.providers[config.Name] = &ProviderInfo{Config: config, Status: StatusFailed}
		return fmt.Errorf("failed to fetch capabilities for provider %q: %w", config.Name, err)
	}

	m.providers[config.Name] = &ProviderInfo{
		Config:       config,
		Client:       client,
		Capabilities: capabilities,
		Status:       StatusRunning,
	}

	log.Printf("Provider %q started: version=%s, concurrentRequests=%t",
		config.Name, capabilities.Version, capabilities.ConcurrentRequests)
	return nil
}

func (m *Manager) Stop(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	info, exists := m.providers[name]
	if !exists {
		return fmt.Errorf("provider %q not found", name)
	}

	if info.Status != StatusRunning {
		return nil
	}

	log.Printf("Stopping provider %q", name)

	if info.Client != nil {
		if err := info.Client.Close(); err != nil {
			info.Status = StatusFailed
			return fmt.Errorf("failed to stop provider %q: %w", name, err)
		}
	}

	info.Status = StatusStopped
	log.Printf("Provider %q stopped", name)
	return nil
}

func (m *Manager) StopAll() error {
	var errs []error
	for _, name := range m.List() {
		if err := m.Stop(name); err != nil {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("failed to stop some providers: %v", errs)
	}
	return nil
}

func (m *Manager) Get(name string) (*Client, error) {
	info, err := m.running(name)
	if err != nil {
		return nil, err
	}
	return info.Client, nil
}

func (m *Manager) running(name string) (*ProviderInfo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	info, exists := m.providers[name]
	if !exists {
		return nil, fmt.Errorf("provider %q not found", name)
	}

	if info.Status != StatusRunning {
		return nil, fmt.Errorf("provider %q is not running (status: %s)", name, info.Status)
	}

	if info.Client == nil {
		return nil, fmt.Errorf("provider %q has no client", name)
	}

	return info, nil
}

func (m *Manager) Call(ctx context.Context, provider, tool string, input interface{}) (*providerv1.OperationResult, error) {
	info, err := m.running(provider)
	if err != nil {
		return nil, err
	}

	if info.Capabilities == nil || !info.Capabilities.ConcurrentRequests {
		info.oneAtATime.Lock()
		defer info.oneAtATime.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%s was not sent to provider %q: %w", tool, provider, err)
	}
	return info.Client.CallUntilAnswered(ctx, tool, input)
}

func (m *Manager) Delete(ctx context.Context, provider, tool, name string, recorded map[string]any) (*providerv1.OperationResult, error) {
	info, err := m.running(provider)
	if err != nil {
		return nil, err
	}
	request := &providerv1.DeleteRequest{Name: name}
	if info.Capabilities != nil && info.Capabilities.DeletesFromRecorded {
		request.Recorded = recorded
	}
	return m.Call(ctx, provider, tool, request)
}

func (m *Manager) GetInfo(name string) (*ProviderInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	info, exists := m.providers[name]
	return info, exists
}

func (m *Manager) List() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.providers))
	for name := range m.providers {
		names = append(names, name)
	}
	return names
}

func (m *Manager) commandOf(engine string) (*exec.Cmd, error) {
	if address, isOldForm := strings.CutPrefix(engine, "go://"); isOldForm {
		return nil, fmt.Errorf("the scheme of %q does not exist any more, write %q: a complete address starts with its host, for example github.com", engine, "forge://"+address)
	}
	if !strings.Contains(engine, "://") {
		return commandOfProgram(engine)
	}
	program, err := m.resolve(engine, m.version)
	if err != nil {
		return nil, err
	}
	return exec.Command(program.Path, append(program.Args, "--mcp")...), nil
}

func commandOfProgram(engine string) (*exec.Cmd, error) {
	if _, err := exec.LookPath(engine); err != nil {
		if _, err := os.Stat(engine); err != nil {
			return nil, fmt.Errorf("binary %q not found: %w", engine, err)
		}
	}
	return exec.Command(engine, "--mcp"), nil
}
