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
	"net"
	"time"

	"github.com/digitalocean/go-libvirt"
)

const cpuTimeOfABootingMachine = uint64(time.Second)

func waitForVMBoot(ctx context.Context, conn *libvirt.Libvirt, domain libvirt.Domain, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)

	_, _, _, _, initialCPUTime, err := conn.DomainGetInfo(domain)
	if err != nil {
		return fmt.Errorf("failed to query initial domain info: %w", err)
	}

	var lastCPUTime uint64
	pause(ctx, 5*time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		_, _, _, _, lastCPUTime, err = conn.DomainGetInfo(domain)
		if err != nil {
			return fmt.Errorf("failed to query domain info: %w", err)
		}
		if lastCPUTime > initialCPUTime+cpuTimeOfABootingMachine {
			return nil
		}
		pause(ctx, 5*time.Second)
	}

	return fmt.Errorf("VM not making boot progress: CPU time stuck at %d ns (initial: %d ns) after %v", lastCPUTime, initialCPUTime, timeout)
}

func validateIPReachability(ip string, port int, timeout time.Duration) error {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), timeout)
	if err != nil {
		return fmt.Errorf("IP %s port %d not reachable: %w", ip, port, err)
	}
	_ = c.Close()
	return nil
}
