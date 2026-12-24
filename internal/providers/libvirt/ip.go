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
	"context"
	"fmt"
	"strings"
	"time"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	"github.com/digitalocean/go-libvirt"
)

type domainHandle = libvirt.Domain

func resolveIP(ctx context.Context, conn *libvirt.Libvirt, networkName, macAddress string, timeout time.Duration) (string, error) {
	net, err := conn.NetworkLookupByName(networkName)
	if err != nil {
		return "", fmt.Errorf("network not found: %s", networkName)
	}

	macAddress = strings.ToLower(macAddress)

	deadline := time.Now().Add(timeout)
	pollInterval := 2 * time.Second

	for time.Now().Before(deadline) && ctx.Err() == nil {
		leases, _, err := conn.NetworkGetDhcpLeases(net, libvirt.OptString{}, 0, 0)
		if err == nil {
			for _, lease := range leases {
				leaseMAC := ""
				if len(lease.Mac) > 0 {
					leaseMAC = strings.ToLower(lease.Mac[0])
				}
				if leaseMAC == macAddress && lease.Ipaddr != "" {
					return lease.Ipaddr, nil
				}
			}
		}

		pause(ctx, pollInterval)
	}

	return "", fmt.Errorf("DHCP lease not found for MAC %s on network %s within %v", macAddress, networkName, timeout)
}

func resolveIPFromARP(conn *libvirt.Libvirt, dom libvirt.Domain) string {
	ifaces, err := conn.DomainInterfaceAddresses(dom, uint32(libvirt.DomainInterfaceAddressesSrcArp), 0)
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		for _, addr := range iface.Addrs {
			if addr.Addr != "" {
				return addr.Addr
			}
		}
	}
	return ""
}

func extractStaticIP(ci *providerv1.CloudInitSpec) string {
	if ci == nil || ci.NetworkConfig == nil {
		return ""
	}
	for _, eth := range ci.NetworkConfig.Ethernets {
		for _, addr := range eth.Addresses {
			ip, _, _ := strings.Cut(addr, "/")
			if ip != "" {
				return ip
			}
		}
	}
	return ""
}

func extractAllMACsFromDomainXML(xml string) []string {
	var macs []string
	remaining := xml
	for {
		macStart := strings.Index(remaining, "<mac address='")
		if macStart == -1 {
			break
		}
		macStart += len("<mac address='")
		remaining = remaining[macStart:]
		macEnd := strings.Index(remaining, "'")
		if macEnd == -1 {
			break
		}
		macs = append(macs, remaining[:macEnd])
		remaining = remaining[macEnd:]
	}
	return macs
}
