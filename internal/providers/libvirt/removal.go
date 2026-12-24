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
	"io/fs"
	"os"
	"path/filepath"

	"github.com/digitalocean/go-libvirt"
)

func isGone(err error) bool {
	var libvirtErr libvirt.Error
	if !errors.As(err, &libvirtErr) {
		return false
	}
	return libvirtErr.Code == uint32(libvirt.ErrNoDomain) || libvirtErr.Code == uint32(libvirt.ErrNoNetwork)
}

func (p *Provider) diskPath(vmName string) string {
	return filepath.Join(p.config.StateDir, "disks", vmName+".qcow2")
}

func (p *Provider) cloudInitISOPath(vmName string) string {
	return filepath.Join(p.config.StateDir, "cloudinit", vmName+".iso")
}

func (p *Provider) removeDomain(name string) error {
	dom, err := p.conn.DomainLookupByName(name)
	if isGone(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up domain %s: %w", name, err)
	}
	destroyErr := p.conn.DomainDestroy(dom)
	undefineErr := p.conn.DomainUndefine(dom)
	if _, err := p.conn.DomainLookupByName(name); !isGone(err) {
		return fmt.Errorf("domain %s still exists: destroy: %v, undefine: %v, lookup: %v", name, destroyErr, undefineErr, err)
	}
	return nil
}

func (p *Provider) removeNetwork(name string) error {
	net, err := p.conn.NetworkLookupByName(name)
	if isGone(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up network %s: %w", name, err)
	}
	destroyErr := p.conn.NetworkDestroy(net)
	undefineErr := p.conn.NetworkUndefine(net)
	if _, err := p.conn.NetworkLookupByName(name); !isGone(err) {
		return fmt.Errorf("network %s still exists: destroy: %v, undefine: %v, lookup: %v", name, destroyErr, undefineErr, err)
	}
	return nil
}

func removeFiles(paths ...string) error {
	var failures []error
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("removing %s: %w", path, err))
		}
	}
	return errors.Join(failures...)
}
