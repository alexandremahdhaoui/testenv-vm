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
	"time"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

const (
	statusCreating = "creating"
	statusDeleting = "deleting"
)

type vmReservation struct {
	networkNames   []string
	cloudInit      *CloudInitConfig
	privateKeyPath string
}

func (p *Provider) reserveVM(req *providerv1.VMCreateRequest) (*vmReservation, *providerv1.OperationError) {
	networkNames, specErr := requestedNetworkNames(&req.Spec)
	if specErr != nil {
		return nil, specErr
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.vms[req.Name]; exists {
		return nil, providerv1.NewAlreadyExistsError("vm", req.Name)
	}
	for _, name := range networkNames {
		network, exists := p.networks[name]
		if !exists {
			return nil, providerv1.NewNotFoundError("network", name)
		}
		if network.Status == statusCreating || network.Status == statusDeleting {
			return nil, providerv1.NewResourceBusyError("network", name)
		}
	}

	reservation := &vmReservation{
		networkNames: networkNames,
		cloudInit:    cloudInitConfigFromVMSpec(req.Name, &req.Spec, p.keys),
	}
	if matched := reservation.cloudInit.MatchedKeyNames; len(matched) > 0 {
		reservation.privateKeyPath = p.keys[matched[0]].PrivateKeyPath
	}
	p.vms[req.Name] = &providerv1.VMState{
		Name:   req.Name,
		Status: statusCreating,
		ProviderState: map[string]any{
			"networks": networkNames,
			"keys":     reservation.cloudInit.MatchedKeyNames,
		},
	}
	return reservation, nil
}

func (p *Provider) settleVM(name string, result *providerv1.OperationResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if state, started := result.Resource.(*providerv1.VMState); started && result.Success {
		p.vms[name] = state
		return
	}
	delete(p.vms, name)
}

func (p *Provider) reserveNetwork(name string) *providerv1.OperationError {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.networks[name]; exists {
		return providerv1.NewAlreadyExistsError("network", name)
	}
	p.networks[name] = &providerv1.NetworkState{Name: name, Status: statusCreating}
	return nil
}

func (p *Provider) settleNetwork(name string, result *providerv1.OperationResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if state, started := result.Resource.(*providerv1.NetworkState); started && result.Success {
		p.networks[name] = state
		return
	}
	delete(p.networks, name)
}

func (p *Provider) reserveNetworkDeletion(name string) (*providerv1.NetworkState, *providerv1.OperationError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	network, exists := p.networks[name]
	if !exists {
		return nil, nil
	}
	if network.Status == statusCreating || network.Status == statusDeleting {
		return nil, providerv1.NewResourceBusyError("network", name)
	}
	for _, vm := range p.vms {
		if vmUsesNetwork(vm, name) {
			return nil, providerv1.NewResourceBusyError("network", name)
		}
	}
	p.networks[name] = &providerv1.NetworkState{Name: name, Status: statusDeleting}
	return network, nil
}

func (p *Provider) settleNetworkDeletion(name string, network *providerv1.NetworkState, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil && network != nil {
		p.networks[name] = network
		return
	}
	delete(p.networks, name)
}

func (p *Provider) vmIsStarting(name string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	vm, exists := p.vms[name]
	return exists && vm.Status == statusCreating
}

func pause(ctx context.Context, duration time.Duration) {
	select {
	case <-time.After(duration):
	case <-ctx.Done():
	}
}
