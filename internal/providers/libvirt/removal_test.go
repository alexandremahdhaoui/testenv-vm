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
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitalocean/go-libvirt"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

type refusingDialer struct{}

func (refusingDialer) Dial() (net.Conn, error) {
	return nil, errors.New("libvirt does not answer")
}

func providerWithoutLibvirt(t *testing.T) *Provider {
	t.Helper()
	return NewProviderWithConfig(ProviderConfig{StateDir: t.TempDir()}, libvirt.NewWithDialer(refusingDialer{}))
}

func TestADeletionFailsWhenLibvirtDoesNotAnswer(t *testing.T) {
	provider := providerWithoutLibvirt(t)
	provider.vms["machine"] = &providerv1.VMState{Name: "machine"}
	provider.networks["network"] = &providerv1.NetworkState{Name: "network"}

	if result := provider.VMDelete("machine"); result.Success {
		t.Error("VMDelete reported success without an answer of libvirt")
	}
	if _, known := provider.vms["machine"]; !known {
		t.Error("VMDelete forgot a machine that it did not delete")
	}
	if result := provider.NetworkDelete("network"); result.Success {
		t.Error("NetworkDelete reported success without an answer of libvirt")
	}
	if _, known := provider.networks["network"]; !known {
		t.Error("NetworkDelete forgot a network that it did not delete")
	}
}

func TestOnlyTheMissingObjectErrorsOfLibvirtMeanGone(t *testing.T) {
	for code, gone := range map[libvirt.ErrorNumber]bool{
		libvirt.ErrNoDomain:         true,
		libvirt.ErrNoNetwork:        true,
		libvirt.ErrOperationInvalid: false,
	} {
		err := fmt.Errorf("asking libvirt: %w", libvirt.Error{Code: uint32(code), Message: "m"})
		if isGone(err) != gone {
			t.Errorf("isGone(error %d) = %v, want %v", code, !gone, gone)
		}
	}
	if isGone(nil) || isGone(errors.New("connection reset")) {
		t.Error("isGone accepts an answer that is no missing object")
	}
}

func TestRemovingAFileThatIsAlreadyGoneSucceedsAndAFileThatStaysIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := removeFiles(filepath.Join(dir, "gone")); err != nil {
		t.Errorf("removeFiles() error = %v for a missing file", err)
	}
	stays := filepath.Join(dir, "directory")
	if err := os.MkdirAll(filepath.Join(stays, "child"), 0o700); err != nil {
		t.Fatalf("creating %s: %v", stays, err)
	}
	if err := removeFiles(stays); err == nil {
		t.Error("removeFiles() reported success for a path that stays")
	}
}
