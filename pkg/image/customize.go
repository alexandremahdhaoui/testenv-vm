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

package image

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const (
	makeKernelReadable = "sudo chmod 0644 /boot/vmlinu?-*"
	installKernel      = "sudo apt-get install --yes --no-install-recommends linux-image-virtual && " + makeKernelReadable
)

func checkVirtCustomize() error {
	_, err := exec.LookPath("virt-customize")
	if err != nil {
		return fmt.Errorf("virt-customize not found in PATH; install libguestfs-tools (apt-get install libguestfs-tools)")
	}
	return nil
}

func checkKernel(root string, getenv func(string) string) error {
	if kernel := getenv("SUPERMIN_KERNEL"); kernel != "" {
		if err := checkReadable(kernel); err != nil {
			return fmt.Errorf("virt-customize needs a kernel that your user can read, and SUPERMIN_KERNEL names another file: %w", err)
		}
		modules := getenv("SUPERMIN_MODULES")
		if modules == "" {
			return nil
		}
		if err := checkReadable(filepath.Join(modules, "modules.dep")); err != nil {
			return fmt.Errorf("virt-customize needs the index that depmod writes into the directory of SUPERMIN_MODULES: %w", err)
		}
		return nil
	}

	kernels, err := kernelsBelow(root)
	if err != nil {
		return err
	}
	if len(kernels) == 0 {
		return fmt.Errorf("virt-customize needs a kernel, and this machine has none in /boot/vmlinu?-* or /lib/modules/*/vmlinuz; run once: %s", installKernel)
	}
	for _, kernel := range kernels {
		if err := checkReadable(kernel); err != nil {
			return fmt.Errorf("virt-customize needs a kernel that your user can read: %w; run once: %s", err, makeKernelReadable)
		}
	}
	return nil
}

func kernelsBelow(root string) ([]string, error) {
	for _, pattern := range []string{"lib/modules/*/vmlinuz", "boot/vmlinu?-*"} {
		kernels, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, fmt.Errorf("looking for kernels in %s: %w", pattern, err)
		}
		if len(kernels) > 0 {
			return kernels, nil
		}
	}
	return nil, nil
}

func checkReadable(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}

func createQcow2Overlay(basePath, overlayPath string) error {
	cmd := exec.Command("qemu-img", "create", "-f", "qcow2", "-F", "qcow2", "-b", basePath, overlayPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("qemu-img create overlay failed: %w\nOutput: %s", err, output)
	}
	return nil
}

func runVirtCustomize(ctx context.Context, imagePath string, spec *v1.ImageCustomizeSpec) error {
	virtArgs := []string{"-a", imagePath}

	if len(spec.Packages) > 0 {
		virtArgs = append(virtArgs, "--install", strings.Join(spec.Packages, ","))
	}

	for _, c := range spec.Runcmd {
		virtArgs = append(virtArgs, "--run-command", c)
	}

	cmd := exec.CommandContext(ctx, "virt-customize", virtArgs...)
	cmd.Env = append(os.Environ(), "LIBGUESTFS_BACKEND=direct")

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("virt-customize failed: %w\nOutput: %s", err, output)
	}
	return nil
}

func cleanupPartialImage(path string) {
	_ = os.Remove(path)
}
