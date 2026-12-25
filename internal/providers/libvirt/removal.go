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
	"encoding/xml"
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

func (p *Provider) removeDomain(name string) (ownFiles []string, err error) {
	dom, err := p.conn.DomainLookupByName(name)
	if isGone(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("looking up domain %s: %w", name, err)
	}
	ownFiles, err = p.ownFilesOf(dom)
	if err != nil {
		return nil, fmt.Errorf("reading the files of domain %s: %w", name, err)
	}
	destroyErr := p.conn.DomainDestroy(dom)
	undefineErr := p.conn.DomainUndefine(dom)
	if _, err := p.conn.DomainLookupByName(name); !isGone(err) {
		return nil, fmt.Errorf("domain %s still exists: destroy: %v, undefine: %v, lookup: %v", name, destroyErr, undefineErr, err)
	}
	return ownFiles, nil
}

func (p *Provider) ownFilesOf(dom libvirt.Domain) ([]string, error) {
	description, err := p.conn.DomainGetXMLDesc(dom, 0)
	if err != nil {
		return nil, err
	}
	var domain struct {
		Disks []struct {
			Source struct {
				File string `xml:"file,attr"`
			} `xml:"source"`
		} `xml:"devices>disk"`
	}
	if err := xml.Unmarshal([]byte(description), &domain); err != nil {
		return nil, err
	}
	var files []string
	for _, disk := range domain.Disks {
		if isFileOfMachine(disk.Source.File, dom.Name) {
			files = append(files, disk.Source.File)
		}
	}
	return files, nil
}

func isFileOfMachine(path, name string) bool {
	inStateDir := filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))
	return inStateDir == filepath.Join("disks", name+".qcow2") || inStateDir == filepath.Join("cloudinit", name+".iso")
}

func RecordedMachineFiles(recorded map[string]any) []string {
	providerState, _ := recorded["providerState"].(map[string]any)
	return recordedPaths(providerState, "diskPath", "cloudInitISO")
}

func RecordedKeyFiles(recorded map[string]any) []string {
	return recordedPaths(recorded, "privateKeyPath", "publicKeyPath")
}

func recordedPaths(recorded map[string]any, fields ...string) []string {
	var paths []string
	for _, field := range fields {
		if path, _ := recorded[field].(string); path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

func removeRecordedFiles(isOwnFile func(path string) bool, paths []string) error {
	var failures []error
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("looking at the recorded file %s: %w", path, err))
			continue
		}
		direct, err := filepath.EvalSymlinks(path)
		if err != nil || direct != path || !filepath.IsAbs(path) || !info.Mode().IsRegular() || !isOwnFile(path) {
			failures = append(failures, fmt.Errorf("the record names %s, which is no absolute path, no regular file of this resource or lies behind a link: "+
				"look at it, delete it by hand and delete the environment again", path))
			continue
		}
		failures = append(failures, removeFiles(path))
	}
	return errors.Join(failures...)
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
