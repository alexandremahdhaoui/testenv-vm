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

package orchestrator

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"log"
	"net/netip"
	"regexp"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const (
	firstOctet     = 2
	octetCount     = 252
	rangeBits      = 24
	newRangeFormat = "192.168.%d."

	rangeOfLibvirtDefaultNetwork = "192.168.122."
)

var firstThreeOctets = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.`)

type IsolationConfig struct {
	NamePrefix string
	Ranges     map[string]string
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", h[:4])
}

func hashToOctet(testID string) int {
	h := sha256.Sum256([]byte(testID))
	val := binary.BigEndian.Uint16(h[:2])
	return int(val%octetCount) + firstOctet
}

func newIsolationConfig(testID string, testenvSpec *v1.Spec) *IsolationConfig {
	isoConfig := &IsolationConfig{NamePrefix: shortHash(testID), Ranges: map[string]string{}}
	if testenvSpec == nil {
		return isoConfig
	}

	taken := map[string]bool{}
	var declared []string
	for _, network := range testenvSpec.Networks {
		cidr, err := netip.ParsePrefix(network.Spec.Cidr)
		if err != nil || !cidr.Addr().Is4() {
			continue
		}
		original := firstThreeOctets.FindString(cidr.Addr().String())
		if taken[original] {
			continue
		}
		taken[original] = true
		if cidr.Bits() < rangeBits {
			log.Printf("network %q keeps its range %s, because it is wider than /%d", network.Name, cidr, rangeBits)
			continue
		}
		declared = append(declared, original)
	}

	fixed := rangesWithFixedGuestAddresses(testenvSpec.Vms)
	octet := hashToOctet(testID)
	for _, original := range declared {
		if guest, holdsAddress := fixed[original]; holdsAddress {
			log.Printf("the range %s0/%d stays, because the guest %q holds a fixed address in it", original, rangeBits, guest)
			continue
		}
		for range octetCount {
			candidate := fmt.Sprintf(newRangeFormat, octet)
			octet = (octet-firstOctet+1)%octetCount + firstOctet
			if !taken[candidate] && candidate != rangeOfLibvirtDefaultNetwork {
				taken[candidate] = true
				isoConfig.Ranges[original] = candidate
				break
			}
		}
	}
	return isoConfig
}

func rangesWithFixedGuestAddresses(vms []v1.VMResource) map[string]string {
	fixed := map[string]string{}
	for _, vm := range vms {
		if original := firstThreeOctets.FindString(vm.Spec.Readiness.Tcp.Address); original != "" {
			fixed[original] = vm.Name
		}
	}
	return fixed
}

func (c *IsolationConfig) move(text string) string {
	if c == nil || len(c.Ranges) == 0 {
		return text
	}
	return firstThreeOctets.ReplaceAllStringFunc(text, func(original string) string {
		if moved, exists := c.Ranges[original]; exists {
			return moved
		}
		return original
	})
}

func (c *IsolationConfig) moveAll(texts []string) []string {
	moved := make([]string, len(texts))
	for i, text := range texts {
		moved[i] = c.move(text)
	}
	return moved
}

func (c *IsolationConfig) moveNetwork(spec *providerv1.NetworkSpec) {
	spec.CIDR = c.move(spec.CIDR)
	spec.Gateway = c.move(spec.Gateway)
	if spec.DHCP != nil {
		spec.DHCP.RangeStart = c.move(spec.DHCP.RangeStart)
		spec.DHCP.RangeEnd = c.move(spec.DHCP.RangeEnd)
		spec.DHCP.Router = c.move(spec.DHCP.Router)
		spec.DHCP.DNSServers = c.moveAll(spec.DHCP.DNSServers)
	}
	if spec.DNS != nil {
		spec.DNS.Servers = c.moveAll(spec.DNS.Servers)
	}
}

func (c *IsolationConfig) moveCloudInit(cloudInit *providerv1.CloudInitSpec) {
	if cloudInit == nil {
		return
	}
	for i := range cloudInit.WriteFiles {
		cloudInit.WriteFiles[i].Content = c.move(cloudInit.WriteFiles[i].Content)
	}
	cloudInit.Runcmd = c.moveAll(cloudInit.Runcmd)
	if cloudInit.NetworkConfig == nil {
		return
	}
	for i := range cloudInit.NetworkConfig.Ethernets {
		card := &cloudInit.NetworkConfig.Ethernets[i]
		card.Addresses = c.moveAll(card.Addresses)
		card.Gateway4 = c.move(card.Gateway4)
		if card.Nameservers != nil {
			card.Nameservers.Addresses = c.moveAll(card.Nameservers.Addresses)
		}
	}
}
