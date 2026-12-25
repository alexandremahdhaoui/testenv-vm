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

package libvirt

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/digitalocean/go-libvirt"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

type ProviderConfig struct {
	URI         string
	StateDir    string
	ISOTool     string
	QemuImgPath string
}

type Provider struct {
	config   ProviderConfig
	conn     *libvirt.Libvirt
	mu       sync.RWMutex
	keys     map[string]*providerv1.KeyState
	networks map[string]*providerv1.NetworkState
	vms      map[string]*providerv1.VMState
	version  string
}

func NewProvider() (*Provider, error) {
	config, err := loadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	isoTool, err := findISOTool()
	if err != nil {
		return nil, err
	}
	config.ISOTool = isoTool

	qemuImgPath, err := exec.LookPath("qemu-img")
	if err != nil {
		return nil, fmt.Errorf("disk image creation requires qemu-img: %w", err)
	}
	config.QemuImgPath = qemuImgPath

	if err := createStateDirs(config.StateDir); err != nil {
		return nil, fmt.Errorf("failed to create state directories: %w", err)
	}

	conn, err := connectLibvirt(config.URI)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to libvirt: %w", err)
	}

	return &Provider{
		config:   config,
		conn:     conn,
		keys:     make(map[string]*providerv1.KeyState),
		networks: make(map[string]*providerv1.NetworkState),
		vms:      make(map[string]*providerv1.VMState),
	}, nil
}

func NewProviderWithConfig(config ProviderConfig, conn *libvirt.Libvirt) *Provider {
	return &Provider{
		config:   config,
		conn:     conn,
		keys:     make(map[string]*providerv1.KeyState),
		networks: make(map[string]*providerv1.NetworkState),
		vms:      make(map[string]*providerv1.VMState),
	}
}

func (p *Provider) Close() error {
	if p.conn != nil {
		return p.conn.Disconnect()
	}
	return nil
}

func (p *Provider) SetVersion(version string) {
	p.version = version
}

func (p *Provider) Version() string {
	if p.version == "" {
		return "dev"
	}
	return p.version
}

func loadConfig() (ProviderConfig, error) {
	uri := os.Getenv("TESTENV_VM_LIBVIRT_URI")
	if uri == "" {
		if os.Getuid() == 0 {
			uri = "qemu:///system"
		} else {
			uri = "qemu:///session"
		}
	}

	stateDir := os.Getenv("TESTENV_VM_STATE_DIR")
	if stateDir == "" {
		if os.Getuid() != 0 || strings.Contains(uri, "session") {
			stateDir = filepath.Join(os.TempDir(), fmt.Sprintf("testenv-vm-%d", os.Getuid()))
		} else {
			stateDir = "/var/lib/testenv-vm"
		}
	}

	return ProviderConfig{
		URI:      uri,
		StateDir: stateDir,
	}, nil
}

func findISOTool() (string, error) {
	tools := []string{"genisoimage", "mkisofs", "xorriso"}
	for _, tool := range tools {
		path, err := exec.LookPath(tool)
		if err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("cloud-init ISO generation requires genisoimage, mkisofs, or xorriso")
}

func createStateDirs(stateDir string) error {
	dirs := []string{
		stateDir,
		filepath.Join(stateDir, "keys"),
		filepath.Join(stateDir, "disks"),
		filepath.Join(stateDir, "cloudinit"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			return fmt.Errorf("failed to chmod directory %s: %w", dir, err)
		}
	}

	setLibvirtACLs(stateDir)
	setLibvirtACLs(filepath.Join(stateDir, "disks"))
	setLibvirtACLs(filepath.Join(stateDir, "cloudinit"))

	return nil
}

func setLibvirtACLs(dir string) {
	setfaclPath, err := exec.LookPath("setfacl")
	if err != nil {
		return
	}

	libvirtGroups := []string{"libvirt", "libvirt-qemu", "kvm", "qemu"}
	for _, group := range libvirtGroups {
		checkCmd := exec.Command("getent", "group", group)
		if err := checkCmd.Run(); err != nil {
			continue
		}

		aclCmd := exec.Command(setfaclPath, "-m", "g:"+group+":rwx", dir)
		_ = aclCmd.Run()

		defaultAclCmd := exec.Command(setfaclPath, "-d", "-m", "g:"+group+":rwx", dir)
		_ = defaultAclCmd.Run()
	}
}

func connectLibvirt(uri string) (*libvirt.Libvirt, error) {
	parsedURI, err := url.Parse(uri)
	if err != nil {
		return nil, fmt.Errorf("invalid libvirt URI: %w", err)
	}

	conn, err := libvirt.ConnectToURI(parsedURI)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to %s: %w", uri, err)
	}

	return conn, nil
}

func (p *Provider) Config() ProviderConfig {
	return p.config
}
