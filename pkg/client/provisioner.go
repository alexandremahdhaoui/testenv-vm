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

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/provider"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/spec"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/state"
)

var _ ClientProvider = (*RuntimeProvisioner)(nil)

func ConsoleOutputPath(artifactDir, vmName string) string {
	return filepath.Join(artifactDir, "console", vmName+".log")
}

func ProviderResourceName(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "-" + name
}

type RuntimeProvisioner struct {
	manager     *provider.Manager
	store       *state.Store
	envState    *v1.EnvironmentState
	templateCtx *spec.TemplateContext
	defaultProv string
	namePrefix  string
	mu          sync.RWMutex
}

type RuntimeProvisionerConfig struct {
	Manager     *provider.Manager
	Store       *state.Store
	EnvState    *v1.EnvironmentState
	TemplateCtx *spec.TemplateContext
	Spec        *v1.Spec
	NamePrefix  string
}

func NewRuntimeProvisioner(cfg RuntimeProvisionerConfig) (*RuntimeProvisioner, error) {
	if cfg.Manager == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: manager is required")
	}
	if cfg.Store == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: store is required")
	}
	if cfg.EnvState == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: envState is required")
	}
	if cfg.TemplateCtx == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: templateCtx is required")
	}
	if cfg.Spec == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: spec is required")
	}

	defaultProv := cfg.Spec.DefaultProvider
	if defaultProv == "" {
		for _, p := range cfg.Spec.Providers {
			if p.Default {
				defaultProv = p.Name
				break
			}
		}
	}

	if defaultProv == "" {
		return nil, fmt.Errorf("RuntimeProvisioner: no default provider found; set spec.DefaultProvider or mark a provider with Default: true")
	}

	return &RuntimeProvisioner{
		manager:     cfg.Manager,
		store:       cfg.Store,
		envState:    cfg.EnvState,
		templateCtx: cfg.TemplateCtx,
		defaultProv: defaultProv,
		namePrefix:  cfg.NamePrefix,
	}, nil
}

func (rp *RuntimeProvisioner) GetVMInfo(vmName string) (*VMInfo, error) {
	rp.mu.RLock()
	defer rp.mu.RUnlock()

	if rp.envState.Resources.VMs == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q not found (no VMs in state)", vmName)
	}

	resourceState, exists := rp.envState.Resources.VMs[vmName]
	if !exists {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q not found", vmName)
	}

	if resourceState.Status != v1.StatusReady {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q is not ready (status: %s)", vmName, resourceState.Status)
	}

	state := resourceState.State
	if state == nil {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q has no state data", vmName)
	}

	ip, ok := state["ip"].(string)
	if !ok || ip == "" {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q missing ip in state", vmName)
	}

	sshUser, ok := state["sshUser"].(string)
	if !ok || sshUser == "" {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q missing sshUser in state", vmName)
	}

	privateKeyPath, ok := state["privateKeyPath"].(string)
	if !ok || privateKeyPath == "" {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q missing privateKeyPath in state", vmName)
	}

	privateKey, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("RuntimeProvisioner: VM %q failed to read private key from %q: %w", vmName, privateKeyPath, err)
	}

	return &VMInfo{
		Host:       ip,
		Port:       "22",
		User:       sshUser,
		PrivateKey: privateKey,
	}, nil
}

func (rp *RuntimeProvisioner) GetTemplateContext() *spec.TemplateContext {
	rp.mu.RLock()
	defer rp.mu.RUnlock()
	return rp.templateCtx
}

func (rp *RuntimeProvisioner) renderVMSpec(vmSpec v1.VMSpec) (v1.VMSpec, error) {
	data, err := json.Marshal(vmSpec)
	if err != nil {
		return v1.VMSpec{}, fmt.Errorf("failed to marshal VM spec: %w", err)
	}
	var copy v1.VMSpec
	if err := json.Unmarshal(data, &copy); err != nil {
		return v1.VMSpec{}, fmt.Errorf("failed to unmarshal VM spec: %w", err)
	}

	if err := spec.RenderSpec(&copy, rp.templateCtx); err != nil {
		return v1.VMSpec{}, fmt.Errorf("failed to render templates: %w", err)
	}

	return copy, nil
}

var diskSizePattern = regexp.MustCompile(`^[1-9][0-9]*[GMTK]$`)

func (rp *RuntimeProvisioner) validateRuntimeVM(name string, vmSpec v1.VMSpec, providerName string) error {
	if vmSpec.Memory <= 0 {
		return fmt.Errorf("VM %q: memory must be greater than 0", name)
	}
	if vmSpec.Vcpus <= 0 {
		return fmt.Errorf("VM %q: vcpus must be greater than 0", name)
	}
	if vmSpec.Disk.Size == "" {
		return fmt.Errorf("VM %q: disk.size is required", name)
	}
	if !diskSizePattern.MatchString(vmSpec.Disk.Size) {
		return fmt.Errorf("VM %q: disk.size %q is invalid (expected format like '10G', '100M')", name, vmSpec.Disk.Size)
	}
	if vmSpec.Network == "" {
		return fmt.Errorf("VM %q: network is required", name)
	}

	if rp.envState.Resources.Networks == nil {
		return fmt.Errorf("VM %q: network %q not found (no networks in state)", name, vmSpec.Network)
	}
	networkState, exists := rp.envState.Resources.Networks[vmSpec.Network]
	if !exists {
		return fmt.Errorf("VM %q: network %q not found in state", name, vmSpec.Network)
	}
	if networkState.Status != v1.StatusReady {
		return fmt.Errorf("VM %q: network %q is not ready (status: %s)", name, vmSpec.Network, networkState.Status)
	}

	resolvedProvider := providerName
	if resolvedProvider == "" {
		resolvedProvider = rp.defaultProv
	}
	if _, exists := rp.manager.GetInfo(resolvedProvider); !exists {
		return fmt.Errorf("VM %q: provider %q not found", name, resolvedProvider)
	}

	return nil
}

func convertVMSpec(spec v1.VMSpec) providerv1.VMSpec {
	result := providerv1.VMSpec{
		Memory:  spec.Memory,
		VCPUs:   spec.Vcpus,
		Network: spec.Network,
		Disk: providerv1.DiskSpec{
			BaseImage: spec.Disk.BaseImage,
			Size:      spec.Disk.Size,
			Bus:       spec.Disk.Bus,
			WWN:       spec.Disk.Wwn,
		},
		Boot: providerv1.BootSpec{
			Order:    spec.Boot.Order,
			Firmware: spec.Boot.Firmware,
		},
	}

	if spec.CloudInit.Hostname != "" || len(spec.CloudInit.Users) > 0 || len(spec.CloudInit.Packages) > 0 {
		result.CloudInit = &providerv1.CloudInitSpec{
			Hostname: spec.CloudInit.Hostname,
			Packages: spec.CloudInit.Packages,
		}
		for _, u := range spec.CloudInit.Users {
			result.CloudInit.Users = append(result.CloudInit.Users, providerv1.UserSpec{
				Name:              u.Name,
				Sudo:              u.Sudo,
				SSHAuthorizedKeys: u.SshAuthorizedKeys,
			})
		}
	}

	if spec.Readiness.Ssh.Enabled {
		result.Readiness = &providerv1.ReadinessSpec{
			SSH: &providerv1.SSHReadinessSpec{
				Enabled:    spec.Readiness.Ssh.Enabled,
				Timeout:    spec.Readiness.Ssh.Timeout,
				User:       spec.Readiness.Ssh.User,
				PrivateKey: spec.Readiness.Ssh.PrivateKey,
			},
		}
	}

	return result
}

func (rp *RuntimeProvisioner) readyNames(kind string) []string {
	if kind == "image" {
		return slices.Collect(maps.Keys(rp.templateCtx.Images))
	}
	resources := map[string]map[string]*v1.ResourceState{
		"key": rp.envState.Resources.Keys, "network": rp.envState.Resources.Networks, "vm": rp.envState.Resources.VMs,
	}[kind]
	var names []string
	for name, resource := range resources {
		if resource.Status == v1.StatusReady {
			names = append(names, name)
		}
	}
	return names
}

func (rp *RuntimeProvisioner) readyNeeds(name string, vmSpec v1.VMSpec) ([]v1.ResourceRef, error) {
	needs, err := spec.VMNeeds(v1.VMResource{Name: name, Spec: vmSpec})
	if err != nil {
		return nil, fmt.Errorf("VM %q: %w", name, err)
	}
	needs = spec.ExpandNeeds(needs, rp.readyNames)
	for _, need := range needs {
		if !slices.Contains(rp.readyNames(need.Kind), need.Name) {
			return nil, fmt.Errorf("vm/%s needs %s/%s, which is not ready in this environment", name, need.Kind, need.Name)
		}
	}
	return needs, nil
}

func (rp *RuntimeProvisioner) recordStartingVM(name string, vmSpec v1.VMSpec) (v1.VMSpec, error) {
	rp.mu.Lock()
	defer rp.mu.Unlock()

	if _, exists := rp.envState.Resources.VMs[name]; exists {
		return v1.VMSpec{}, fmt.Errorf("VM %q already exists", name)
	}
	needs, err := rp.readyNeeds(name, vmSpec)
	if err != nil {
		return v1.VMSpec{}, err
	}
	renderedSpec, err := rp.renderVMSpec(vmSpec)
	if err != nil {
		return v1.VMSpec{}, err
	}
	if err := rp.validateRuntimeVM(name, renderedSpec, ""); err != nil {
		return v1.VMSpec{}, err
	}

	if rp.envState.Resources.VMs == nil {
		rp.envState.Resources.VMs = make(map[string]*v1.ResourceState)
	}
	rp.envState.Resources.VMs[name] = &v1.ResourceState{
		Provider:  rp.defaultProv,
		Status:    v1.StatusCreating,
		Needs:     needs,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := rp.store.Save(rp.envState); err != nil {
		return v1.VMSpec{}, fmt.Errorf("recording VM %q before its provider creates it: %w", name, err)
	}
	return renderedSpec, nil
}

func (rp *RuntimeProvisioner) CreateVM(ctx context.Context, name string, vmSpec v1.VMSpec) (*Client, error) {
	renderedSpec, err := rp.recordStartingVM(name, vmSpec)
	if err != nil {
		return nil, fmt.Errorf("CreateVM: %w", err)
	}

	providerSpec := convertVMSpec(renderedSpec)
	providerSpec.Network = ProviderResourceName(rp.namePrefix, providerSpec.Network)
	request := &providerv1.VMCreateRequest{
		Name:          ProviderResourceName(rp.namePrefix, name),
		Spec:          providerSpec,
		ConsoleOutput: ConsoleOutputPath(rp.envState.ArtifactDir, name),
		ProviderSpec:  nil,
	}

	result, err := rp.manager.Call(ctx, rp.defaultProv, "vm_create", request)

	rp.mu.Lock()
	defer rp.mu.Unlock()

	if err != nil {
		rp.envState.Resources.VMs[name].Status = v1.StatusFailed
		rp.envState.Resources.VMs[name].Error = err.Error()
		rp.envState.Resources.VMs[name].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if saveErr := rp.store.Save(rp.envState); saveErr != nil {
			return nil, fmt.Errorf("CreateVM: provider call failed: %v; failed to save state: %w", err, saveErr)
		}
		return nil, fmt.Errorf("CreateVM: provider call failed: %w", err)
	}

	if !result.Success {
		errMsg := "unknown error"
		if result.Error != nil {
			errMsg = result.Error.Message
		}
		rp.envState.Resources.VMs[name].Status = v1.StatusFailed
		rp.envState.Resources.VMs[name].Error = errMsg
		rp.envState.Resources.VMs[name].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if saveErr := rp.store.Save(rp.envState); saveErr != nil {
			return nil, fmt.Errorf("CreateVM: provider returned error: %s; failed to save state: %w", errMsg, saveErr)
		}
		return nil, fmt.Errorf("CreateVM: provider returned error: %s", errMsg)
	}

	resourceState, err := convertResourceToMap(result.Resource)
	if err != nil {
		rp.envState.Resources.VMs[name].Status = v1.StatusFailed
		rp.envState.Resources.VMs[name].Error = err.Error()
		rp.envState.Resources.VMs[name].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		_ = rp.store.Save(rp.envState)
		return nil, fmt.Errorf("CreateVM: failed to convert resource state: %w", err)
	}

	sshUser := "root"
	if len(renderedSpec.CloudInit.Users) > 0 {
		if renderedSpec.CloudInit.Users[0].Name != "" {
			sshUser = renderedSpec.CloudInit.Users[0].Name
		}
	}

	privateKeyPath := ""
	if len(renderedSpec.CloudInit.Users) > 0 {
		for _, keyData := range rp.templateCtx.Keys {
			for _, authKey := range renderedSpec.CloudInit.Users[0].SshAuthorizedKeys {
				if authKey == keyData.PublicKey {
					privateKeyPath = keyData.PrivateKeyPath
					break
				}
			}
			if privateKeyPath != "" {
				break
			}
		}
	}

	if resourceState == nil {
		resourceState = make(map[string]any)
	}
	resourceState["sshUser"] = sshUser
	resourceState["privateKeyPath"] = privateKeyPath

	now := time.Now().UTC().Format(time.RFC3339)
	rp.envState.Resources.VMs[name] = &v1.ResourceState{
		Provider:  rp.defaultProv,
		Status:    v1.StatusReady,
		Needs:     rp.envState.Resources.VMs[name].Needs,
		State:     resourceState,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if rp.templateCtx.VMs == nil {
		rp.templateCtx.VMs = make(map[string]spec.VMTemplateData)
	}
	ip := getString(resourceState, "ip")
	mac := getString(resourceState, "mac")
	rp.templateCtx.VMs[name] = spec.VMTemplateData{
		Name:       name,
		IP:         ip,
		MAC:        mac,
		SSHCommand: getString(resourceState, "sshCommand"),
	}

	rp.envState.UpdatedAt = now
	if err := rp.store.Save(rp.envState); err != nil {
		return nil, fmt.Errorf("CreateVM: failed to save state: %w", err)
	}

	client, err := NewClient(rp, name, WithProvisioner(rp))
	if err != nil {
		return nil, fmt.Errorf("CreateVM: failed to create client: %w", err)
	}

	return client, nil
}

func convertResourceToMap(resource any) (map[string]any, error) {
	if resource == nil {
		return nil, nil
	}

	if m, ok := resource.(map[string]any); ok {
		return m, nil
	}

	data, err := json.Marshal(resource)
	if err != nil {
		return nil, err
	}

	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}

	return result, nil
}

func getString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func (rp *RuntimeProvisioner) DeleteVM(ctx context.Context, name string) error {
	rp.mu.Lock()
	defer rp.mu.Unlock()

	if rp.envState.Resources.VMs == nil {
		return fmt.Errorf("DeleteVM: VM %q not found (no VMs in state)", name)
	}

	resourceState, exists := rp.envState.Resources.VMs[name]
	if !exists {
		return fmt.Errorf("DeleteVM: VM %q not found", name)
	}

	providerName := resourceState.Provider
	if providerName == "" {
		providerName = rp.defaultProv
	}

	deleteErr := rp.deleteFromProvider(ctx, providerName, name, resourceState.State)
	delete(rp.templateCtx.VMs, name)

	now := time.Now().UTC().Format(time.RFC3339)
	resourceState.Status = v1.StatusDestroyed
	resourceState.Error = ""
	if deleteErr != nil {
		resourceState.Status = v1.StatusFailed
		resourceState.Error = deleteErr.Error()
	}
	resourceState.UpdatedAt = now
	rp.envState.UpdatedAt = now

	if err := errors.Join(deleteErr, rp.store.Save(rp.envState)); err != nil {
		return fmt.Errorf("DeleteVM: deleting VM %q: %w", name, err)
	}
	return nil
}

func (rp *RuntimeProvisioner) deleteFromProvider(ctx context.Context, providerName, name string, recorded map[string]any) error {
	result, err := rp.manager.Delete(ctx, providerName, "vm_delete", ProviderResourceName(rp.namePrefix, name), recorded)
	if err != nil {
		return fmt.Errorf("provider call failed: %w", err)
	}
	if result.Success {
		return nil
	}
	if result.Error == nil {
		return errors.New("provider returned an error without a description")
	}
	if result.Error.Code == providerv1.ErrCodeNotFound {
		return nil
	}
	return fmt.Errorf("provider returned error: %s", result.Error.Message)
}
