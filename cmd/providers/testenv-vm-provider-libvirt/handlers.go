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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"

	"github.com/alexandremahdhaoui/forge/pkg/engineversion"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	"github.com/alexandremahdhaoui/testenv-vm/internal/providers/libvirt"
)

func NewHandlers() Handlers {
	return handlersOf(sync.OnceValues(func() (*libvirt.Provider, error) {
		provider, err := libvirt.NewProvider()
		if err != nil {
			return nil, fmt.Errorf("creating the libvirt provider: %w", err)
		}

		provider.SetVersion(engineversion.GetEffectiveVersion(Version))

		return provider, nil
	}))
}

func handlersOf(connect func() (*libvirt.Provider, error)) Handlers {
	return Handlers{
		ProviderCapabilities: func(_ context.Context, _ CapabilitiesRequest) (*OperationResult, error) {
			return answer(connect, "provider_capabilities", "", func(p *libvirt.Provider) *providerv1.OperationResult {
				return providerv1.SuccessResult(p.Capabilities())
			})
		},
		KeyCreate: func(_ context.Context, in KeyCreateRequest) (*OperationResult, error) {
			return create(connect, "key_create", in.Name, in, func(p *libvirt.Provider, request *providerv1.KeyCreateRequest) *providerv1.OperationResult {
				return p.KeyCreate(request)
			})
		},
		KeyGet: func(_ context.Context, in GetRequest) (*OperationResult, error) {
			return answer(connect, "key_get", in.Name, func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.KeyGet(in.Name)
			})
		},
		KeyList: func(_ context.Context, in ListRequest) (*OperationResult, error) {
			return answer(connect, "key_list", "", func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.KeyList(in.Filter)
			})
		},
		KeyDelete: func(_ context.Context, in DeleteRequest) (*OperationResult, error) {
			return answer(connect, "key_delete", in.Name, func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.KeyDelete(in.Name, libvirt.RecordedKeyFiles(in.Recorded)...)
			})
		},
		NetworkCreate: func(_ context.Context, in NetworkCreateRequest) (*OperationResult, error) {
			return create(connect, "network_create", in.Name, in, func(p *libvirt.Provider, request *providerv1.NetworkCreateRequest) *providerv1.OperationResult {
				return p.NetworkCreate(request)
			})
		},
		NetworkGet: func(_ context.Context, in GetRequest) (*OperationResult, error) {
			return answer(connect, "network_get", in.Name, func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.NetworkGet(in.Name)
			})
		},
		NetworkList: func(_ context.Context, in ListRequest) (*OperationResult, error) {
			return answer(connect, "network_list", "", func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.NetworkList(in.Filter)
			})
		},
		NetworkDelete: func(_ context.Context, in DeleteRequest) (*OperationResult, error) {
			return answer(connect, "network_delete", in.Name, func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.NetworkDelete(in.Name)
			})
		},
		VmCreate: func(ctx context.Context, in VMCreateRequest) (*OperationResult, error) {
			return create(connect, "vm_create", in.Name, in, func(p *libvirt.Provider, request *providerv1.VMCreateRequest) *providerv1.OperationResult {
				return p.VMCreate(ctx, request)
			})
		},
		VmGet: func(_ context.Context, in GetRequest) (*OperationResult, error) {
			return answer(connect, "vm_get", in.Name, func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.VMGet(in.Name)
			})
		},
		VmList: func(_ context.Context, in ListRequest) (*OperationResult, error) {
			return answer(connect, "vm_list", "", func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.VMList(in.Filter)
			})
		},
		VmDelete: func(_ context.Context, in DeleteRequest) (*OperationResult, error) {
			return answer(connect, "vm_delete", in.Name, func(p *libvirt.Provider) *providerv1.OperationResult {
				return p.VMDelete(in.Name, libvirt.RecordedMachineFiles(in.Recorded)...)
			})
		},
	}
}

func create[Request any](
	connect func() (*libvirt.Provider, error), tool, name string, input any,
	run func(*libvirt.Provider, *Request) *providerv1.OperationResult,
) (*OperationResult, error) {
	var request Request
	if err := convert(input, &request); err != nil {
		return nil, fmt.Errorf("reading the request %s: %w", tool, err)
	}

	return answer(connect, tool, name, func(p *libvirt.Provider) *providerv1.OperationResult {
		return run(p, &request)
	})
}

func answer(
	connect func() (*libvirt.Provider, error), tool, name string,
	run func(*libvirt.Provider) *providerv1.OperationResult,
) (*OperationResult, error) {
	log.Printf("%s called: name=%s", tool, name)

	provider, err := connect()
	if err != nil {
		return nil, err
	}

	var output OperationResult
	if err := convert(run(provider), &output); err != nil {
		return nil, fmt.Errorf("writing the answer of %s: %w", tool, err)
	}

	return &output, nil
}

func convert(from, into any) error {
	content, err := json.Marshal(from)
	if err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()

	return decoder.Decode(into)
}
