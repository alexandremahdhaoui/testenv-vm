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
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	"github.com/alexandremahdhaoui/testenv-vm/internal/providers/libvirt"
)

func TestTheRequestOfTestenvVMArrivesWithoutALoss(t *testing.T) {
	enabled := true
	sent := providerv1.VMCreateRequest{
		Name:          "worker",
		ConsoleOutput: "/tmp/console.log",
		ProviderSpec:  map[string]any{"a": "b"},
		Spec: providerv1.VMSpec{
			Memory:   2048,
			VCPUs:    2,
			Networks: []string{"first", "second"},
			Disk:     providerv1.DiskSpec{BaseImage: "/images/ubuntu.qcow2", Size: "20G"},
			Boot:     providerv1.BootSpec{Order: []string{"network", "hd"}},
			CloudInit: &providerv1.CloudInitSpec{NetworkConfig: &providerv1.CloudInitNetworkConfig{
				Ethernets: []providerv1.CloudInitEthernetConfig{{Name: "ens2", DHCP4: &enabled}},
			}},
			Readiness: &providerv1.ReadinessSpec{TCP: &providerv1.TCPReadinessSpec{Port: 22, Timeout: "5m"}},
		},
	}

	var received VMCreateRequest
	if err := throughJSON(sent, &received); err != nil {
		t.Fatalf("the tool vm_create refuses the request: %v", err)
	}

	var read providerv1.VMCreateRequest
	if err := convert(received, &read); err != nil {
		t.Fatalf("reading the request: %v", err)
	}

	if !reflect.DeepEqual(read, sent) {
		t.Errorf("the provider reads %+v, want %+v", read, sent)
	}
}

func TestAKeyThatTheProviderDoesNotKnowIsRefused(t *testing.T) {
	_, err := handlersOf(nil).KeyCreate(t.Context(), KeyCreateRequest{Name: "a", Spec: map[string]any{"typ": "rsa"}})
	if err == nil || !strings.Contains(err.Error(), `unknown field "typ"`) {
		t.Errorf("the provider answers %v, want the unknown key", err)
	}
}

func TestTheAnswerOfAFailureKeepsItsCode(t *testing.T) {
	connected := func() (*libvirt.Provider, error) { return nil, nil }

	output, err := answer(connected, "vm_get", "gone", func(*libvirt.Provider) *providerv1.OperationResult {
		return providerv1.ErrorResult(providerv1.NewNotFoundError("vm", "gone"))
	})
	if err != nil {
		t.Fatalf("answering: %v", err)
	}

	var read providerv1.OperationResult
	if err := throughJSON(output, &read); err != nil {
		t.Fatalf("reading the answer: %v", err)
	}

	if read.Success || read.Error == nil || read.Error.Code != providerv1.ErrCodeNotFound {
		t.Errorf("testenv-vm reads %+v, want the code %s", read, providerv1.ErrCodeNotFound)
	}
}

func TestTheServerStartsWithoutLibvirtAndTheToolNamesTheReason(t *testing.T) {
	if _, err := SetupMCPServer(Name, Version, NewHandlers()); err != nil {
		t.Fatalf("creating the server: %v", err)
	}

	handlers := handlersOf(func() (*libvirt.Provider, error) { return nil, errors.New("no socket of libvirt") })

	_, errOfRead := handlers.ProviderCapabilities(t.Context(), CapabilitiesRequest{})
	_, errOfCreate := handlers.VmCreate(t.Context(), VMCreateRequest{Name: "a"})

	for _, err := range []error{errOfRead, errOfCreate} {
		if err == nil || !strings.Contains(err.Error(), "no socket of libvirt") {
			t.Errorf("the tool answers %v, want the reason", err)
		}
	}
}

func throughJSON(from, into any) error {
	content, err := json.Marshal(from)
	if err != nil {
		return err
	}

	return json.Unmarshal(content, into)
}
