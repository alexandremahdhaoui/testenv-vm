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
	"path/filepath"
	"strings"
	"sync"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const (
	StatusRunning = "running"
	StatusStopped = "stopped"
	StatusFailed  = "failed"
)

const EnvRunLocalEnabled = "FORGE_RUN_LOCAL_ENABLED"

type ProviderInfo struct {
	Config       v1.ProviderConfig
	Client       *Client
	Capabilities *providerv1.CapabilitiesResponse
	Status       string

	oneAtATime sync.Mutex
}

type Manager struct {
	providers map[string]*ProviderInfo
	mu        sync.RWMutex
}

func NewManager() *Manager {
	return &Manager{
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

	cmd, err := resolveEngine(config.Engine)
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

func resolveEngine(engine string) (*exec.Cmd, error) {
	if strings.HasPrefix(engine, "go://") {
		return resolveGoEngine(engine)
	}
	return resolveBinaryEngine(engine)
}

func resolveGoEngine(engine string) (*exec.Cmd, error) {
	pkgPath, version := stripVersion(strings.TrimPrefix(engine, "go://"))

	if isExternalModule(pkgPath) {
		if os.Getenv(EnvRunLocalEnabled) == "true" && isWorkspaceModule(pkgPath) {
			return exec.Command("go", "run", pkgPath, "--mcp"), nil
		}
		if version == "" {
			version = "@latest"
		}
		return exec.Command("go", "run", pkgPath+version, "--mcp"), nil
	}

	if version != "" {
		return nil, fmt.Errorf("go engine %q: version specifiers are not supported for internal packages; remove %s or use full external path", engine, version)
	}

	if os.Getenv(EnvRunLocalEnabled) == "true" {
		localPath := pkgPath
		if !strings.HasPrefix(localPath, "./") && !strings.HasPrefix(localPath, "../") {
			localPath = "./" + localPath
		}
		return exec.Command("go", "run", localPath, "--mcp"), nil
	}

	return nil, fmt.Errorf("go engine %q: internal package requires %s=true or use full external path (e.g., go://github.com/user/repo/cmd/tool@version)",
		engine, EnvRunLocalEnabled)
}

func stripVersion(pkgPath string) (path, version string) {
	if idx := strings.Index(pkgPath, "@"); idx != -1 {
		return pkgPath[:idx], pkgPath[idx:]
	}
	return pkgPath, ""
}

func isExternalModule(path string) bool {
	if strings.HasPrefix(path, "./") || strings.HasPrefix(path, "../") {
		return false
	}
	firstSegment, _, hasSlash := strings.Cut(path, "/")
	return hasSlash && strings.Contains(firstSegment, ".")
}

func isWorkspaceModule(modulePath string) bool {
	dir, err := os.Getwd()
	if err != nil {
		return false
	}

	var goWorkDir string
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, "go.work")); err == nil {
			goWorkDir = d
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}

	content, err := os.ReadFile(filepath.Join(goWorkDir, "go.work"))
	if err != nil {
		return false
	}

	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "go ") || strings.HasPrefix(line, "//") ||
			line == "use (" || line == ")" || line == "use" {
			continue
		}
		useDir := strings.TrimSpace(strings.TrimPrefix(line, "use "))
		if useDir == "" || useDir == "(" {
			continue
		}

		absDir := useDir
		if !filepath.IsAbs(useDir) {
			absDir = filepath.Join(goWorkDir, useDir)
		}

		modPath := readModulePath(filepath.Join(absDir, "go.mod"))
		if modPath != "" && strings.HasPrefix(modulePath, modPath) {
			return true
		}
	}
	return false
}

func readModulePath(goModPath string) string {
	content, err := os.ReadFile(goModPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

func resolveBinaryEngine(engine string) (*exec.Cmd, error) {
	if _, err := exec.LookPath(engine); err != nil {
		if _, err := os.Stat(engine); err != nil {
			return nil, fmt.Errorf("binary %q not found: %w", engine, err)
		}
	}
	return exec.Command(engine, "--mcp"), nil
}
