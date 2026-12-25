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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

const (
	machineRecordOfV0150 = `{
  "name": "e2e-a", "status": "running", "ip": "192.168.100.2", "mac": "52:54:00:00:00:01", "uuid": "u",
  "sshCommand": "ssh -i %[1]s/keys/e2e-ssh ubuntu@192.168.100.2",
  "providerState": {"cloudInitISO": "%[1]s/cloudinit/e2e-a.iso", "diskPath": "%[1]s/disks/e2e-a.qcow2", "keys": ["e2e-ssh"]}
}`
	keyRecordOfV0150 = `{
  "name": "e2e-ssh", "type": "ed25519", "publicKey": "ssh-ed25519 AAAA", "fingerprint": "SHA256:x",
  "publicKeyPath": "%[1]s/keys/e2e-ssh.pub", "privateKeyPath": "%[1]s/keys/e2e-ssh"
}`
)

func recordOf(t *testing.T, format, stateDir string) map[string]any {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal(fmt.Appendf(nil, format, stateDir), &record); err != nil {
		t.Fatal(err)
	}
	return record
}

func writeFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func stays(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestADeletionRemovesTheRecordedFilesOfAnEarlierVersionWhenTheMachineIsAlreadyGone(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true})
	old := t.TempDir()
	files := []string{
		writeFile(t, filepath.Join(old, "disks", "e2e-a.qcow2")), writeFile(t, filepath.Join(old, "cloudinit", "e2e-a.iso")),
		writeFile(t, filepath.Join(old, "keys", "e2e-ssh")), writeFile(t, filepath.Join(old, "keys", "e2e-ssh.pub")),
	}

	if result := provider.VMDelete("e2e-a", RecordedMachineFiles(recordOf(t, machineRecordOfV0150, old))...); !result.Success {
		t.Errorf("VMDelete() = %+v", result.Error)
	}
	if result := provider.KeyDelete("e2e-ssh", RecordedKeyFiles(recordOf(t, keyRecordOfV0150, old))...); !result.Success {
		t.Errorf("KeyDelete() = %+v", result.Error)
	}

	for _, file := range files {
		if stays(file) {
			t.Errorf("the deletion reported success and left %s", file)
		}
	}
}

func TestARepeatedDeletionAcceptsRecordedFilesThatAreGone(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true})
	old := filepath.Join(t.TempDir(), "gone")

	if result := provider.VMDelete("e2e-a", RecordedMachineFiles(recordOf(t, machineRecordOfV0150, old))...); !result.Success {
		t.Errorf("VMDelete() = %+v", result.Error)
	}
	if result := provider.KeyDelete("e2e-ssh", RecordedKeyFiles(recordOf(t, keyRecordOfV0150, old))...); !result.Success {
		t.Errorf("KeyDelete() = %+v", result.Error)
	}
}

func TestADeletionRefusesARecordedPathThatTestenvVMDidNotWrite(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true})
	dir := t.TempDir()
	elsewhere := writeFile(t, filepath.Join(dir, "real", "disks", "e2e-a.qcow2"))
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "disks", "e2e-a.qcow2")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(dir, "other", "disks", "e2e-a.qcow2")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{
		"another file":              writeFile(t, filepath.Join(dir, "disks", "e2e-b.qcow2")),
		"another directory":         writeFile(t, filepath.Join(dir, "images", "e2e-a.qcow2")),
		"a link":                    link,
		"a file behind a link":      filepath.Join(dir, "link", "disks", "e2e-a.qcow2"),
		"a directory":               directory,
		"a path that is not direct": filepath.Join(dir, "real", "disks") + "/../disks/e2e-a.qcow2",
	} {
		result := provider.VMDelete("e2e-a", path)
		if result.Success || !strings.Contains(result.Error.Message, path) {
			t.Errorf("%s: VMDelete(%s) = %+v, want a refusal that names the path", name, path, result.Error)
		}
		if !stays(path) || !stays(elsewhere) {
			t.Errorf("%s: VMDelete removed %s", name, path)
		}
	}
	key := writeFile(t, filepath.Join(dir, "keys", "id_ed25519"))
	if result := provider.KeyDelete("e2e-ssh", key); result.Success || !stays(key) {
		t.Errorf("KeyDelete() = %+v, want a refusal for the key of another name", result)
	}
}

func TestANewProviderDeletesAKeyThatWasCreatedInARelativeDirectoryOrBehindALink(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("real", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", "link"); err != nil {
		t.Fatal(err)
	}

	for _, outputDir := range []string{"out", filepath.Join(dir, "link", "keys")} {
		created := providerWithLibvirt(t, &answeringLibvirt{obeys: true}).KeyCreate(&providerv1.KeyCreateRequest{
			Name: "e2e-ssh", Spec: providerv1.KeySpec{Type: "ed25519", OutputDir: outputDir},
		})
		if !created.Success {
			t.Fatalf("KeyCreate(%s) = %+v", outputDir, created.Error)
		}
		record, err := json.Marshal(created.Resource)
		if err != nil {
			t.Fatal(err)
		}
		var recorded map[string]any
		if err := json.Unmarshal(record, &recorded); err != nil {
			t.Fatal(err)
		}

		if result := providerWithLibvirt(t, &answeringLibvirt{obeys: true}).KeyDelete("e2e-ssh", RecordedKeyFiles(recorded)...); !result.Success {
			t.Errorf("KeyDelete() for %s = %+v", outputDir, result.Error)
		}
		for _, file := range []string{"e2e-ssh", "e2e-ssh.pub"} {
			if stays(filepath.Join(outputDir, file)) {
				t.Errorf("the deletion left %s in %s", file, outputDir)
			}
		}
	}
}

func TestADeletionRefusesARelativePathOfAnEarlierVersion(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true})
	t.Chdir(t.TempDir())
	key := writeFile(t, filepath.Join("out", "e2e-ssh"))

	if result := provider.KeyDelete("e2e-ssh", key); result.Success || !strings.Contains(result.Error.Message, key) || !stays(key) {
		t.Errorf("KeyDelete(%s) = %+v, want a refusal that names the path", key, result)
	}
}

func TestAKeyFileThatStaysMakesTheDeletionFail(t *testing.T) {
	provider := providerWithLibvirt(t, &answeringLibvirt{obeys: true})
	blocked := filepath.Join(provider.config.StateDir, "keys", "e2e-ssh")
	writeFile(t, filepath.Join(blocked, "child"))

	if result := provider.KeyDelete("e2e-ssh"); result.Success {
		t.Errorf("KeyDelete reported success and left %s", blocked)
	}
}
