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

package image

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func machineWithFiles(t *testing.T, modeOfFile map[string]os.FileMode) string {
	t.Helper()
	root := t.TempDir()
	for name, mode := range modeOfFile {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("creating the directory of %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte("content"), mode); err != nil {
			t.Fatalf("writing %s: %v", path, err)
		}
	}
	return root
}

func readFilesAsNormalUser(t *testing.T, root string, read func() error) error {
	t.Helper()
	if os.Geteuid() != 0 {
		return read()
	}
	const normalUser = 65534
	if err := os.Chmod(filepath.Dir(root), 0o755); err != nil {
		t.Fatalf("opening the directory above %s for a normal user: %v", root, err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := syscall.Setfsuid(normalUser); err != nil {
		t.Fatalf("giving up the file rights of root: %v", err)
	}
	defer func() {
		if err := syscall.Setfsuid(0); err != nil {
			t.Errorf("taking the file rights of root back: %v", err)
		}
	}()
	return read()
}

func TestTheImageStepRefusesAMachineWithoutAReadableKernelByName(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		files    map[string]os.FileMode
		settings map[string]string
		want     []string
	}{
		{name: "a readable kernel in boot", files: map[string]os.FileMode{"boot/vmlinuz-1": 0o644}},
		{name: "a readable kernel without compression in boot", files: map[string]os.FileMode{"boot/vmlinux-1": 0o644}},
		{name: "a readable kernel beside its modules", files: map[string]os.FileMode{"lib/modules/1/vmlinuz": 0o644}},
		{
			name:  "no kernel at all",
			files: map[string]os.FileMode{"boot/config-1": 0o644},
			want:  []string{"boot/vmlinu?-*", "lib/modules/*/vmlinuz", installKernel},
		},
		{
			name:  "a kernel that only root reads",
			files: map[string]os.FileMode{"boot/vmlinuz-1": 0o000},
			want:  []string{"boot/vmlinuz-1", "permission denied", makeKernelReadable},
		},
		{
			name:  "a new kernel that only root reads beside an old one",
			files: map[string]os.FileMode{"boot/vmlinuz-1": 0o644, "boot/vmlinuz-2": 0o000},
			want:  []string{"boot/vmlinuz-2", makeKernelReadable},
		},
		{
			name:     "a named kernel with the index of its modules",
			files:    map[string]os.FileMode{"boot/vmlinuz-1": 0o000, "k/vmlinuz": 0o644, "k/modules/modules.dep": 0o644},
			settings: map[string]string{"SUPERMIN_KERNEL": "k/vmlinuz", "SUPERMIN_MODULES": "k/modules"},
		},
		{
			name:     "a named kernel that does not exist",
			files:    map[string]os.FileMode{"boot/vmlinuz-1": 0o644},
			settings: map[string]string{"SUPERMIN_KERNEL": "k/vmlinuz"},
			want:     []string{"k/vmlinuz", "SUPERMIN_KERNEL"},
		},
		{
			name:     "named modules without an index",
			files:    map[string]os.FileMode{"k/vmlinuz": 0o644, "k/modules/modules.order": 0o644},
			settings: map[string]string{"SUPERMIN_KERNEL": "k/vmlinuz", "SUPERMIN_MODULES": "k/modules"},
			want:     []string{"k/modules/modules.dep", "SUPERMIN_MODULES", "depmod"},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root := machineWithFiles(t, testCase.files)
			getenv := func(name string) string {
				if value := testCase.settings[name]; value != "" {
					return filepath.Join(root, value)
				}
				return ""
			}

			err := readFilesAsNormalUser(t, root, func() error { return checkKernel(root, getenv) })

			if len(testCase.want) == 0 {
				if err != nil {
					t.Fatalf("the check refuses a correct machine: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("the check accepts the machine")
			}
			for _, part := range testCase.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("the refusal %q does not name %q", err, part)
				}
			}
		})
	}
}

func TestTheImageStepChecksTheKernelBeforeItDownloadsTheImage(t *testing.T) {
	programs := t.TempDir()
	if err := os.WriteFile(filepath.Join(programs, "virt-customize"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("writing the program virt-customize: %v", err)
	}
	t.Setenv("PATH", programs+string(os.PathListSeparator)+os.Getenv("PATH"))
	missingKernel := filepath.Join(programs, "vmlinuz-missing")
	t.Setenv("SUPERMIN_KERNEL", missingKernel)
	images, err := NewCacheManager(t.TempDir())
	if err != nil {
		t.Fatalf("creating the image cache: %v", err)
	}

	_, err = images.EnsureImage(t.Context(), "base", v1.ImageSpec{
		Source:    "https://127.0.0.1:1/no-server-answers-here.qcow2",
		Customize: &v1.ImageCustomizeSpec{Packages: []string{"curl"}},
	})

	if err == nil || !strings.Contains(err.Error(), missingKernel) {
		t.Errorf("the image step answered %v, want a refusal that names %s", err, missingKernel)
	}
}

func TestVirtCustomizeStartsWithoutAnyProgramInFrontOfIt(t *testing.T) {
	dir := t.TempDir()
	arguments := filepath.Join(dir, "arguments")
	script := "#!/bin/sh\necho \"$@\" > " + arguments + "\n"
	if err := os.WriteFile(filepath.Join(dir, "virt-customize"), []byte(script), 0o700); err != nil {
		t.Fatalf("writing the program that records its arguments: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ELEVATED_PREPEND_CMD", "false")

	err := runVirtCustomize(t.Context(), "disk.qcow2", &v1.ImageCustomizeSpec{Packages: []string{"curl"}, Runcmd: []string{"true"}})
	if err != nil {
		t.Fatalf("virt-customize did not start alone: %v", err)
	}

	recorded, err := os.ReadFile(arguments)
	if err != nil {
		t.Fatalf("reading the recorded arguments: %v", err)
	}
	if want := "-a disk.qcow2 --install curl --run-command true\n"; string(recorded) != want {
		t.Errorf("virt-customize got %q, want %q", recorded, want)
	}
}
