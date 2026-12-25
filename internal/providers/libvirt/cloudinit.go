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
	"bytes"
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

type CloudInitConfig struct {
	VMName          string
	Hostname        string
	Users           []providerv1.UserSpec
	Packages        []string
	WriteFiles      []providerv1.WriteFileSpec
	Runcmd          []string
	NetworkConfig   *providerv1.CloudInitNetworkConfig
	MatchedKeyNames []string
}

type guestText string

func (text guestText) MarshalYAML() (any, error) {
	hasMeaning := text == "=" || text == "<<"
	if hasMeaning || text != "" && strings.ContainsAny(string(text[:1]), " \t\n") {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: string(text), Style: yaml.DoubleQuotedStyle}, nil
	}
	return string(text), nil
}

type metaData struct {
	InstanceID    guestText `yaml:"instance-id"`
	Hostname      guestText `yaml:"hostname"`
	LocalHostname guestText `yaml:"local-hostname"`
}

type userData struct {
	Users      []userDataUser `yaml:"users"`
	Packages   []guestText    `yaml:"packages,omitempty"`
	WriteFiles []userDataFile `yaml:"write_files,omitempty"`
	Runcmd     []any          `yaml:"runcmd"`
}

type userDataUser struct {
	Name              guestText    `yaml:"name"`
	Sudo              []*yaml.Node `yaml:"sudo,flow"`
	Shell             guestText    `yaml:"shell"`
	SSHAuthorizedKeys []guestText  `yaml:"ssh-authorized-keys,omitempty"`
}

type userDataFile struct {
	Path        guestText  `yaml:"path"`
	Content     *yaml.Node `yaml:"content"`
	Permissions *yaml.Node `yaml:"permissions,omitempty"`
}

type networkConfig struct {
	Version   int                     `yaml:"version"`
	Ethernets map[string]ethernetCard `yaml:"ethernets"`
}

type ethernetCard struct {
	Match       *cardMatch   `yaml:"match,omitempty"`
	DHCP4       bool         `yaml:"dhcp4"`
	Addresses   []string     `yaml:"addresses,omitempty"`
	Routes      []route      `yaml:"routes,omitempty"`
	Nameservers *nameservers `yaml:"nameservers,omitempty"`
}

type cardMatch struct {
	Name string `yaml:"name"`
}

type route struct {
	To  string `yaml:"to"`
	Via string `yaml:"via"`
}

type nameservers struct {
	Addresses []string `yaml:"addresses"`
}

func mustYAML(document any) string {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		panic(fmt.Sprintf("encoding a cloud-init document of plain text fields: %v", err))
	}
	return buffer.String()
}

func singleQuoted(text string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: text, Style: yaml.SingleQuotedStyle}
}

func linesNode(text string) *yaml.Node {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	style := yaml.LiteralStyle
	if text == "" || strings.ContainsAny(text[:1], " \t\n") {
		style = yaml.DoubleQuotedStyle
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: text, Style: style}
}

func commandText(command string) any {
	if strings.Contains(command, "\n") {
		return linesNode(command)
	}
	return guestText(command)
}

func generateMetaData(config *CloudInitConfig) string {
	hostname := guestText(cmp.Or(config.Hostname, config.VMName))
	return mustYAML(metaData{InstanceID: guestText(config.VMName), Hostname: hostname, LocalHostname: hostname})
}

func generateUserData(config *CloudInitConfig) string {
	document := userData{}
	for _, name := range config.Packages {
		document.Packages = append(document.Packages, guestText(name))
	}

	users := config.Users
	if len(users) == 0 {
		users = []providerv1.UserSpec{{Name: "ubuntu"}}
	}
	for _, user := range users {
		entry := userDataUser{
			Name:  guestText(user.Name),
			Sudo:  []*yaml.Node{singleQuoted(cmp.Or(user.Sudo, "ALL=(ALL) NOPASSWD:ALL"))},
			Shell: guestText(cmp.Or(user.Shell, "/bin/bash")),
		}
		for _, key := range user.SSHAuthorizedKeys {
			entry.SSHAuthorizedKeys = append(entry.SSHAuthorizedKeys, guestText(strings.TrimSpace(key)))
		}
		document.Users = append(document.Users, entry)
	}

	for _, file := range config.WriteFiles {
		entry := userDataFile{Path: guestText(file.Path), Content: linesNode(file.Content)}
		if file.Permissions != "" {
			entry.Permissions = singleQuoted(file.Permissions)
		}
		document.WriteFiles = append(document.WriteFiles, entry)
	}

	for _, command := range config.Runcmd {
		document.Runcmd = append(document.Runcmd, commandText(command))
	}
	document.Runcmd = append(document.Runcmd, "touch /var/lib/cloud/instance/boot-finished")

	return "#cloud-config\n\n" + mustYAML(document)
}

func generateNetworkConfig(config *providerv1.CloudInitNetworkConfig) string {
	if config == nil || len(config.Ethernets) == 0 {
		return `version: 2
ethernets:
  all-en:
    match:
      name: "en*"
    dhcp4: true
  all-eth:
    match:
      name: "eth*"
    dhcp4: true
`
	}

	document := networkConfig{Version: 2, Ethernets: map[string]ethernetCard{}}
	for i, eth := range config.Ethernets {
		name := cmp.Or(eth.Name, fmt.Sprintf("eth%d", i))
		card := ethernetCard{DHCP4: true}
		if strings.Contains(name, "*") {
			card.Match = &cardMatch{Name: name}
			name = sanitizeInterfaceName(name)
		}
		if usesDHCP := eth.DHCP4 != nil && *eth.DHCP4; !usesDHCP && len(eth.Addresses) > 0 {
			card.DHCP4 = false
			card.Addresses = eth.Addresses
			if eth.Gateway4 != "" {
				card.Routes = []route{{To: "default", Via: eth.Gateway4}}
			}
			if eth.Nameservers != nil && len(eth.Nameservers.Addresses) > 0 {
				card.Nameservers = &nameservers{Addresses: eth.Nameservers.Addresses}
			}
		}
		document.Ethernets[name] = card
	}
	return mustYAML(document)
}

func sanitizeInterfaceName(name string) string {
	result := strings.ReplaceAll(name, "*", "all")
	result = strings.ReplaceAll(result, "-", "_")
	return result
}

func generateCloudInitISO(config *CloudInitConfig, outputPath, isoTool string) error {
	tmpDir, err := os.MkdirTemp("", "cidata-")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	metaDataPath := filepath.Join(tmpDir, "meta-data")
	if err := os.WriteFile(metaDataPath, []byte(generateMetaData(config)), 0o644); err != nil {
		return fmt.Errorf("failed to write meta-data: %w", err)
	}

	userDataPath := filepath.Join(tmpDir, "user-data")
	if err := os.WriteFile(userDataPath, []byte(generateUserData(config)), 0o644); err != nil {
		return fmt.Errorf("failed to write user-data: %w", err)
	}

	networkConfigPath := filepath.Join(tmpDir, "network-config")
	if err := os.WriteFile(networkConfigPath, []byte(generateNetworkConfig(config.NetworkConfig)), 0o644); err != nil {
		return fmt.Errorf("failed to write network-config: %w", err)
	}

	var cmd *exec.Cmd
	if strings.Contains(isoTool, "xorriso") {
		cmd = exec.Command(isoTool,
			"-as", "genisoimage",
			"-output", outputPath,
			"-volid", "cidata",
			"-joliet", "-rock",
			metaDataPath, userDataPath, networkConfigPath)
	} else {
		cmd = exec.Command(isoTool,
			"-output", outputPath,
			"-volid", "cidata",
			"-joliet", "-rock",
			metaDataPath, userDataPath, networkConfigPath)
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to generate ISO: %w, output: %s", err, string(output))
	}

	return nil
}

func cloudInitConfigFromVMSpec(vmName string, spec *providerv1.VMSpec, keys map[string]*providerv1.KeyState) *CloudInitConfig {
	config := &CloudInitConfig{
		VMName:          vmName,
		MatchedKeyNames: make([]string, 0),
	}

	if spec.CloudInit != nil {
		config.Hostname = spec.CloudInit.Hostname
		config.Users = spec.CloudInit.Users
		config.Packages = spec.CloudInit.Packages
		config.WriteFiles = spec.CloudInit.WriteFiles
		config.Runcmd = spec.CloudInit.Runcmd
		config.NetworkConfig = spec.CloudInit.NetworkConfig
	}

	for _, user := range config.Users {
		for _, sshKey := range user.SSHAuthorizedKeys {
			sshKeyTrimmed := strings.TrimSpace(sshKey)
			for keyName, keyState := range keys {
				if strings.TrimSpace(keyState.PublicKey) == sshKeyTrimmed {
					config.MatchedKeyNames = append(config.MatchedKeyNames, keyName)
					break
				}
			}
		}
	}

	return config
}
