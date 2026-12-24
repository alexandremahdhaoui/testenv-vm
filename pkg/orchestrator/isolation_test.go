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

package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func rangesOf(t *testing.T, testID string, spec map[string]any) map[string]string {
	t.Helper()
	o := orchestratorIn(t, t.TempDir())
	if _, err := o.Create(context.Background(), &v1.CreateInput{TestID: testID, Stage: "s", TmpDir: t.TempDir(), Spec: spec}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	record, err := o.store.Load(testID)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	ranges := map[string]string{}
	for name, network := range record.Resources.Networks {
		ranges[name] = fmt.Sprint(network.State["cidr"])
	}
	return ranges
}

func TestEveryNetworkOfTwoEnvironmentsGetsItsOwnAddressRange(t *testing.T) {
	provider := newFaultyStub(t)
	spec := provider.spec([]any{natNetwork("one", "192.168.100.0/24"), natNetwork("two", "10.7.0.0/24")}, nil)
	users := map[string]string{}
	for _, testID := range []string{"run-a", "run-b"} {
		for name, cidr := range rangesOf(t, testID, spec) {
			if user, taken := users[cidr]; taken {
				t.Errorf("%s/%s and %s share the range %s", testID, name, user, cidr)
			}
			users[cidr] = testID + "/" + name
		}
	}
}

func TestTheCloudInitOfAMachineFollowsTheRangeOfEachNetwork(t *testing.T) {
	provider := newFaultyStub(t)
	o := orchestratorIn(t, t.TempDir())
	vm := smallVM("a", "two", "a")
	vm["spec"].(map[string]any)["cloudInit"] = map[string]any{
		"hostname":   "a",
		"writeFiles": []any{map[string]any{"path": "/hosts", "content": "192.168.100.5 one\n10.7.0.5 two\n110.7.0.5 other\n"}},
		"runcmd":     []any{"ping 10.7.0.1"},
		"networkConfig": map[string]any{"ethernets": []any{map[string]any{
			"name": "ens2", "addresses": []any{"10.7.0.5/24"}, "gateway4": "10.7.0.1",
			"nameservers": map[string]any{"addresses": []any{"10.7.0.1", "8.8.8.8"}},
		}}},
	}
	mustCreate(t, o, provider.spec([]any{natNetwork("one", "192.168.100.0/24"), natNetwork("two", "10.7.0.0/24")}, []any{vm}))
	record, err := o.store.Load("env")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	prefixOf := func(network string) string {
		return strings.TrimSuffix(fmt.Sprint(record.Resources.Networks[network].State["cidr"]), "0/24")
	}
	one, two := prefixOf("one"), prefixOf("two")

	cloudInit := provider.vmRequest(shortHash("env") + "-a").Spec.CloudInit

	if want := one + "5 one\n" + two + "5 two\n110.7.0.5 other\n"; cloudInit.WriteFiles[0].Content != want {
		t.Errorf("file content = %q, want %q", cloudInit.WriteFiles[0].Content, want)
	}
	if want := "ping " + two + "1"; cloudInit.Runcmd[0] != want {
		t.Errorf("runcmd = %q, want %q", cloudInit.Runcmd[0], want)
	}
	card := cloudInit.NetworkConfig.Ethernets[0]
	if card.Addresses[0] != two+"5/24" || card.Gateway4 != two+"1" {
		t.Errorf("the card has address %s and gateway %s, want the range %s", card.Addresses[0], card.Gateway4, two)
	}
	if card.Nameservers.Addresses[0] != two+"1" || card.Nameservers.Addresses[1] != "8.8.8.8" {
		t.Errorf("name servers = %v, want %s1 and 8.8.8.8", card.Nameservers.Addresses, two)
	}
}

func TestANetworkKeepsItsRangeWhenAGuestHoldsAFixedAddressInIt(t *testing.T) {
	provider := newFaultyStub(t)
	router := smallVM("router", "lan", "router")
	router["spec"].(map[string]any)["readiness"] = map[string]any{"tcp": map[string]any{"address": "192.168.1.1", "port": 22}}
	spec := provider.spec([]any{natNetwork("lan", "192.168.1.0/24"), natNetwork("two", "10.7.0.0/24")}, []any{router})

	ranges := rangesOf(t, "env", spec)

	if ranges["lan"] != "192.168.1.0/24" {
		t.Errorf("range of lan = %s, but the guest answers on 192.168.1.1", ranges["lan"])
	}
	if ranges["two"] == "10.7.0.0/24" {
		t.Error("network two shares its range with every other environment")
	}
}

func TestANewRangeIsNeverTheDeclaredRangeOfAnotherNetwork(t *testing.T) {
	for third := 2; third < 254; third++ {
		spec := &v1.Spec{Networks: []v1.NetworkResource{
			{Name: "one", Spec: v1.NetworkSpec{Cidr: "10.7.0.0/24"}},
			{Name: "two", Spec: v1.NetworkSpec{Cidr: fmt.Sprintf("192.168.%d.0/24", third)}},
		}}
		ranges := newIsolationConfig("env", spec).Ranges
		if len(ranges) != 2 || ranges["10.7.0."] == ranges[fmt.Sprintf("192.168.%d.", third)] {
			t.Fatalf("ranges = %v, want two different ranges", ranges)
		}
		for _, moved := range ranges {
			if _, declared := ranges[moved]; declared {
				t.Fatalf("ranges = %v, the new range %s would move twice", ranges, moved)
			}
		}
	}
}

func TestANewRangeIsNeverTheOneOfTheDefaultNetworkOfLibvirt(t *testing.T) {
	for _, declared := range []string{"10.7.0.", "192.168.122."} {
		spec := &v1.Spec{Networks: []v1.NetworkResource{{Name: "one", Spec: v1.NetworkSpec{Cidr: declared + "0/24"}}}}
		for i := range 2000 {
			moved := newIsolationConfig(fmt.Sprintf("env-%d", i), spec).Ranges[declared]
			if moved == "" || moved == "192.168.122." {
				t.Fatalf("env-%d moves %s to %q", i, declared, moved)
			}
		}
	}
}

func TestANetworkThatIsWiderThanTheNewRangesKeepsItsRange(t *testing.T) {
	spec := &v1.Spec{Networks: []v1.NetworkResource{{Name: "wide", Spec: v1.NetworkSpec{Cidr: "10.7.0.0/16"}}}}
	if ranges := newIsolationConfig("env", spec).Ranges; len(ranges) != 0 {
		t.Errorf("ranges = %v, but 65536 addresses do not fit into 256", ranges)
	}
}
