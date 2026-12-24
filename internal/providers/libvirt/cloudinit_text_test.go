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
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

func parsedYAML(t *testing.T, document string) map[string]any {
	t.Helper()
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
		t.Fatalf("the guest cannot parse this document: %v\n%s", err, document)
	}
	return parsed
}

func TestTheGuestReadsEveryCommandAsItWasWritten(t *testing.T) {
	commands := []string{
		"echo hello",
		`echo "status: ready" > /tmp/x`,
		"echo a # b",
		"[ -f /x ] && echo y",
		"- dash",
		"it's 'quoted'",
		"true",
		"cat > /x << 'EOF'\n  indented: yes\nEOF\n",
		"\n  \tstarts: with space\n",
		"  12:30:45",
	}
	parsed := parsedYAML(t, generateUserData(&CloudInitConfig{VMName: "v", Runcmd: commands}))

	want := []any{}
	for _, command := range commands {
		want = append(want, command)
	}
	want = append(want, "touch /var/lib/cloud/instance/boot-finished")
	if !reflect.DeepEqual(parsed["runcmd"], want) {
		t.Errorf("runcmd = %#v, want %#v", parsed["runcmd"], want)
	}
}

func TestTheGuestReadsTheTextsThatYAMLGivesAMeaning(t *testing.T) {
	texts := []string{"=", "<<", "\nstarts with a line end", "\n"}
	for _, text := range texts {
		config := &CloudInitConfig{
			VMName: "v", Hostname: text, Packages: []string{text}, Runcmd: []string{text},
			Users:      []providerv1.UserSpec{{Name: text, Shell: text}},
			WriteFiles: []providerv1.WriteFileSpec{{Path: text}},
		}
		document := generateUserData(config)
		parsed := parsedYAML(t, document)

		user := parsed["users"].([]any)[0].(map[string]any)
		file := parsed["write_files"].([]any)[0].(map[string]any)
		command := strings.TrimSuffix(parsed["runcmd"].([]any)[0].(string), "\n")
		if command != strings.TrimSuffix(text, "\n") {
			t.Errorf("runcmd = %q, want %q", command, text)
		}
		for field, read := range map[string]any{
			"packages": parsed["packages"].([]any)[0], "name": user["name"], "shell": user["shell"], "path": file["path"],
			"hostname": parsedYAML(t, generateMetaData(config))["hostname"],
		} {
			if read != text {
				t.Errorf("%s = %#v, want %q", field, read, text)
			}
		}
		if strings.Contains(document, "- =\n") || strings.Contains(document, "- <<\n") || strings.Contains(document, "name: =\n") {
			t.Errorf("cloud-init reads YAML 1.1, where a plain = or << is no text:\n%s", document)
		}
	}
}

func TestTextThatCloudInitWouldReadAsAnotherTypeIsQuoted(t *testing.T) {
	document := generateUserData(&CloudInitConfig{VMName: "v", Runcmd: []string{"yes", "on", "12:30:45"}})
	for _, quoted := range []string{`- "yes"`, `- "on"`, `- "12:30:45"`} {
		if !strings.Contains(document, quoted) {
			t.Errorf("the document does not hold %s, but cloud-init reads YAML 1.1:\n%s", quoted, document)
		}
	}
}

func TestTheGuestReadsEveryFileAsItWasWritten(t *testing.T) {
	for written, read := range map[string]string{
		"  first\nsecond\n":     "  first\nsecond\n",
		"\n\nafter two lines\n": "\n\nafter two lines\n",
		"a: b # c\n":            "a: b # c\n",
		"\ttab\n\n\n":           "\ttab\n\n\n",
		"no final line end":     "no final line end\n",
		"":                      "",
	} {
		parsed := parsedYAML(t, generateUserData(&CloudInitConfig{VMName: "v", WriteFiles: []providerv1.WriteFileSpec{
			{Path: "/a: b", Content: written, Permissions: "0644"},
		}}))

		want := []any{map[string]any{"path": "/a: b", "content": read, "permissions": "0644"}}
		if !reflect.DeepEqual(parsed["write_files"], want) {
			t.Errorf("write_files = %#v, want %#v", parsed["write_files"], want)
		}
	}
}

func TestTheGuestReadsEveryUserPackageAndNameAsItWasWritten(t *testing.T) {
	config := &CloudInitConfig{
		VMName:   "1e3",
		Packages: []string{"a: b"},
		Users: []providerv1.UserSpec{{
			Name: "yes", Sudo: "ALL=(ALL) NOPASSWD:/bin/sh -c 'x'", Shell: "/bin/sh # x",
			SSHAuthorizedKeys: []string{"ssh-ed25519 AAAA me: my # key\n"},
		}},
	}
	userData := parsedYAML(t, generateUserData(config))

	if want := []any{"a: b"}; !reflect.DeepEqual(userData["packages"], want) {
		t.Errorf("packages = %#v, want %#v", userData["packages"], want)
	}
	wantUsers := []any{map[string]any{
		"name": "yes", "sudo": []any{"ALL=(ALL) NOPASSWD:/bin/sh -c 'x'"}, "shell": "/bin/sh # x",
		"ssh-authorized-keys": []any{"ssh-ed25519 AAAA me: my # key"},
	}}
	if !reflect.DeepEqual(userData["users"], wantUsers) {
		t.Errorf("users = %#v, want %#v", userData["users"], wantUsers)
	}

	metaData := parsedYAML(t, generateMetaData(config))
	for _, key := range []string{"instance-id", "hostname", "local-hostname"} {
		if metaData[key] != "1e3" {
			t.Errorf("%s = %#v, want the text 1e3", key, metaData[key])
		}
	}
}

func TestTheGuestReadsTheNetworkCardsThatTheSpecDeclares(t *testing.T) {
	parsed := parsedYAML(t, generateNetworkConfig(&providerv1.CloudInitNetworkConfig{Ethernets: []providerv1.CloudInitEthernetConfig{
		{
			Name: "ens2", Addresses: []string{"10.0.0.2/24", "fe80::1/64"}, Gateway4: "10.0.0.1",
			Nameservers: &providerv1.CloudInitNameservers{Addresses: []string{"::1"}},
		},
		{Name: "en-*"},
	}}))

	want := map[string]any{"version": 2, "ethernets": map[string]any{
		"ens2": map[string]any{
			"dhcp4":       false,
			"addresses":   []any{"10.0.0.2/24", "fe80::1/64"},
			"routes":      []any{map[string]any{"to": "default", "via": "10.0.0.1"}},
			"nameservers": map[string]any{"addresses": []any{"::1"}},
		},
		"en_all": map[string]any{"match": map[string]any{"name": "en-*"}, "dhcp4": true},
	}}
	if !reflect.DeepEqual(parsed, want) {
		t.Errorf("network config = %#v, want %#v", parsed, want)
	}
}
