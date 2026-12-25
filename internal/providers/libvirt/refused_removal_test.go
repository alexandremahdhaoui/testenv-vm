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
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/digitalocean/go-libvirt"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

const (
	procedureDomainDestroy       = 12
	procedureDomainGetXMLDesc    = 14
	procedureDomainLookupByName  = 23
	procedureNetworkDestroy      = 42
	procedureNetworkLookupByName = 46
	procedureAuthList            = 66

	replyType    = 1
	statusOK     = 0
	statusError  = 1
	headerLength = 28
)

type answeringLibvirt struct {
	mu            sync.Mutex
	obeys         bool
	domainExists  bool
	domainXML     string
	networkExists bool
}

func (a *answeringLibvirt) Dial() (net.Conn, error) {
	server, client := net.Pipe()
	go a.serve(server)
	return client, nil
}

func (a *answeringLibvirt) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	for {
		header := make([]byte, headerLength)
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		payload := make([]byte, binary.BigEndian.Uint32(header)-headerLength)
		if _, err := io.ReadFull(conn, payload); err != nil {
			return
		}
		status, answer := a.answer(binary.BigEndian.Uint32(header[12:]))
		binary.BigEndian.PutUint32(header, uint32(headerLength+len(answer)))
		binary.BigEndian.PutUint32(header[16:], replyType)
		binary.BigEndian.PutUint32(header[24:], status)
		if _, err := conn.Write(append(header, answer...)); err != nil {
			return
		}
	}
}

func (a *answeringLibvirt) answer(procedure uint32) (status uint32, payload []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	uuid := make([]byte, 16)
	switch procedure {
	case procedureAuthList:
		return statusOK, words(1, 0)
	case procedureDomainLookupByName:
		if !a.domainExists {
			return statusError, libvirtError(libvirt.ErrNoDomain, "no domain")
		}
		return statusOK, append(append(xdrText("machine"), uuid...), words(7)...)
	case procedureDomainGetXMLDesc:
		return statusOK, xdrText(cmp.Or(a.domainXML, "<domain/>"))
	case procedureNetworkLookupByName:
		if !a.networkExists {
			return statusError, libvirtError(libvirt.ErrNoNetwork, "no network")
		}
		return statusOK, append(xdrText("network"), uuid...)
	case procedureDomainDestroy, procedureNetworkDestroy:
		if !a.obeys {
			return statusError, libvirtError(libvirt.ErrOperationDenied, "access denied")
		}
		if procedure == procedureDomainDestroy {
			a.domainExists = false
		} else {
			a.networkExists = false
		}
	}
	return statusOK, nil
}

func words(values ...uint32) []byte {
	var data []byte
	for _, value := range values {
		data = binary.BigEndian.AppendUint32(data, value)
	}
	return data
}

func xdrText(text string) []byte {
	data := append(words(uint32(len(text))), text...)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	return data
}

func libvirtError(code libvirt.ErrorNumber, message string) []byte {
	return append(append(words(uint32(code), 0, 1), xdrText(message)...), words(2)...)
}

func providerWithLibvirt(t *testing.T, server *answeringLibvirt) *Provider {
	t.Helper()
	conn := libvirt.NewWithDialer(server)
	if err := conn.Connect(); err != nil {
		t.Fatalf("connecting to the answering libvirt: %v", err)
	}
	t.Cleanup(func() { _ = conn.Disconnect() })
	return NewProviderWithConfig(ProviderConfig{StateDir: t.TempDir()}, conn)
}

func TestADeletionFailsWhenLibvirtRefusesItAndTheObjectStillExists(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{domainExists: true, networkExists: true})
	provider.vms["machine"] = &providerv1.VMState{Name: "machine"}
	provider.networks["network"] = &providerv1.NetworkState{Name: "network"}

	machine := provider.VMDelete("machine")
	if machine.Success || !strings.Contains(machine.Error.Message, "domain machine still exists: destroy: access denied") {
		t.Errorf("VMDelete() = %+v %+v, want the refusal of libvirt", machine, machine.Error)
	}
	if _, known := provider.vms["machine"]; !known {
		t.Error("VMDelete forgot a machine that still exists")
	}

	delete(provider.vms, "machine")
	network := provider.NetworkDelete("network")
	if network.Success || !strings.Contains(network.Error.Message, "network network still exists: destroy: access denied") {
		t.Errorf("NetworkDelete() = %+v %+v, want the refusal of libvirt", network, network.Error)
	}
	if _, known := provider.networks["network"]; !known {
		t.Error("NetworkDelete forgot a network that still exists")
	}
}

func TestADeletionRemovesTheDiskOfTheMachineAlsoFromTheStateDirectoryOfAnEarlierRun(t *testing.T) {
	earlier := t.TempDir()
	disk, iso := filepath.Join(earlier, "disks", "machine.qcow2"), filepath.Join(earlier, "cloudinit", "machine.iso")
	base := filepath.Join(earlier, "images", "machine.qcow2")
	for _, path := range []string{disk, iso, base} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	domainXML := fmt.Sprintf("<domain><devices><disk><source file='%s'/><backingStore><source file='%s'/></backingStore></disk>"+
		"<disk><source file='%s'/></disk><disk><source file='%s'/></disk></devices></domain>", disk, base, iso, base)
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true, domainExists: true, domainXML: domainXML})

	if result := provider.VMDelete("machine"); !result.Success {
		t.Fatalf("VMDelete() = %+v", result.Error)
	}

	for _, path := range []string{disk, iso} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("VMDelete reported success and left %s", path)
		}
	}
	if _, err := os.Stat(base); err != nil {
		t.Errorf("VMDelete removed the base image: %v", err)
	}
}

func TestADeletionSucceedsWhenTheObjectIsGoneAfterwards(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true, domainExists: true, networkExists: true})

	if result := provider.VMDelete("machine"); !result.Success {
		t.Errorf("VMDelete() = %+v", result.Error)
	}
	if result := provider.NetworkDelete("network"); !result.Success {
		t.Errorf("NetworkDelete() = %+v", result.Error)
	}
}
