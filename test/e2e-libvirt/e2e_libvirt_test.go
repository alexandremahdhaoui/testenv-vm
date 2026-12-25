//go:build e2e_libvirt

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

package e2e_libvirt_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/client"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/client/provider"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/orchestrator"
	"gopkg.in/yaml.v3"
)

const (
	defaultImageName = "ubuntu-24.04-server-cloudimg-amd64.img"
	defaultImageURL  = "https://cloud-images.ubuntu.com/releases/noble/release/" + defaultImageName
)

func checkLibvirtAvailable(t *testing.T) {
	t.Helper()

	cmd := exec.Command("virsh", "--connect", "qemu:///session", "version")
	if err := cmd.Run(); err != nil {
		t.Skip("libvirt not available, skipping e2e-libvirt test")
	}

	if _, err := exec.LookPath("qemu-img"); err != nil {
		t.Skip("qemu-img not available, skipping e2e-libvirt test")
	}

	isoToolAvailable := false
	for _, tool := range []string{"genisoimage", "mkisofs", "xorriso"} {
		if _, err := exec.LookPath(tool); err == nil {
			isoToolAvailable = true
			break
		}
	}
	if !isoToolAvailable {
		t.Skip("no ISO generation tool available, skipping e2e-libvirt test")
	}

	if _, err := exec.LookPath("wget"); err != nil {
		t.Skip("wget not available for image download, skipping e2e-libvirt test")
	}
}

func ensureBaseImage(t *testing.T) string {
	t.Helper()

	cacheDir := os.Getenv("TESTENV_VM_IMAGE_CACHE_DIR")
	if cacheDir == "" {
		cacheDir = "/tmp/testenv-vm-images"
	}

	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatalf("failed to create image cache directory: %v", err)
	}

	prepareLibvirtDir(t, cacheDir)

	imagePath := filepath.Join(cacheDir, defaultImageName)

	if _, err := os.Stat(imagePath); err == nil {
		t.Logf("Using cached base image: %s", imagePath)
		return imagePath
	}

	t.Logf("Downloading base image from %s (this may take a few minutes)...", defaultImageURL)

	cmd := exec.Command("wget", "--progress=dot:giga", "-O", imagePath, defaultImageURL)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		_ = os.Remove(imagePath)
		t.Fatalf("failed to download base image: %v", err)
	}

	t.Logf("Successfully downloaded base image: %s", imagePath)
	return imagePath
}

func prepareLibvirtDir(t *testing.T, dir string) {
	t.Helper()

	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("opening the directory for libvirt: %v", err)
	}

	setfaclPath, err := exec.LookPath("setfacl")
	if err != nil {
		return
	}

	for _, group := range []string{"libvirt", "libvirt-qemu", "kvm", "qemu"} {
		checkCmd := exec.Command("getent", "group", group)
		if err := checkCmd.Run(); err != nil {
			continue
		}
		_ = exec.Command(setfaclPath, "-m", "g:"+group+":rwx", dir).Run()
		_ = exec.Command(setfaclPath, "-d", "-m", "g:"+group+":rwx", dir).Run()
	}
}

func TestLibvirtVMLifecycle(t *testing.T) {
	checkLibvirtAvailable(t)

	baseImage := ensureBaseImage(t)

	scenarioPath := filepath.Join(getProjectRoot(t), "test", "e2e", "scenarios", "libvirt_vm.yaml")
	data, err := os.ReadFile(scenarioPath)
	if err != nil {
		t.Fatalf("failed to read scenario: %v", err)
	}

	var specMap map[string]any
	if err := yaml.Unmarshal(data, &specMap); err != nil {
		t.Fatalf("failed to parse scenario: %v", err)
	}

	projectRoot := getProjectRoot(t)
	if providers, ok := specMap["providers"].([]any); ok {
		for _, p := range providers {
			if provider, ok := p.(map[string]any); ok {
				if engine, ok := provider["engine"].(string); ok {
					if len(engine) > 2 && engine[:2] == "./" {
						provider["engine"] = filepath.Join(projectRoot, engine[2:])
					}
				}
			}
		}
	}

	tmpDir := t.TempDir()
	stateDir := filepath.Join(tmpDir, "state")
	artifactDir := filepath.Join(tmpDir, "artifacts")

	for _, dir := range []string{stateDir, artifactDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
	}
	prepareLibvirtDir(t, tmpDir)
	prepareLibvirtDir(t, stateDir)
	prepareLibvirtDir(t, artifactDir)

	orch, err := orchestrator.NewOrchestrator(orchestrator.Config{
		StateDir:         stateDir,
		ImageCacheDir:    filepath.Join(tmpDir, "images"),
		CleanupOnFailure: true,
	})
	if err != nil {
		t.Fatalf("failed to create orchestrator: %v", err)
	}
	t.Cleanup(func() { _ = orch.Close() })

	testID := "e2e-libvirt-" + time.Now().Format("20060102-150405")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	input := &v1.CreateInput{
		TestID: testID,
		Stage:  "e2e-libvirt",
		TmpDir: artifactDir,
		Spec:   specMap,
		Env: map[string]string{
			"TESTENV_VM_BASE_IMAGE": baseImage,
		},
		RootDir:  projectRoot,
		Metadata: map[string]string{},
	}

	t.Log("Creating test environment...")
	result, err := orch.Create(ctx, input)
	if err != nil {
		t.Fatalf("failed to create test environment: %v", err)
	}
	artifact := result.Artifact
	t.Cleanup(func() {
		t.Log("Deleting test environment...")
		deleteCtx, deleteCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer deleteCancel()
		if err := orch.Delete(deleteCtx, &v1.DeleteInput{
			TestID:           testID,
			Metadata:         artifact.Metadata,
			ManagedResources: artifact.ManagedResources,
		}); err != nil {
			t.Errorf("failed to delete test environment: %v", err)
		}
	})

	t.Log("Verifying resources were created...")

	if vmIP, ok := artifact.Metadata["testenv-vm.vm.e2e-libvirt-vm.ip"]; ok {
		t.Logf("VM IP: %s", vmIP)
	} else {
		t.Log("VM IP not found in metadata (VM may still be booting)")
	}

	if _, ok := artifact.Metadata["testenv-vm.network.e2e-libvirt-network.ip"]; !ok {
		t.Error("Network IP not found in metadata")
	}

	keyPath, ok := artifact.Files["testenv-vm.key.e2e-libvirt-key"]
	if !ok {
		t.Fatal("Key file not found in artifact")
	}
	if !filepath.IsAbs(keyPath) {
		keyPath = filepath.Join(artifactDir, keyPath)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Errorf("the key file of the artifact does not exist: %v", err)
	}

	if sshCmd, ok := artifact.Env["TESTENV_VM_E2E_LIBVIRT_VM_SSH"]; ok {
		t.Logf("SSH command: %s", sshCmd)
	} else {
		t.Log("SSH command not in env (VM may not have IP yet)")
	}

	expectedResources := []string{
		"testenv-vm://key/e2e-libvirt-key",
		"testenv-vm://network/e2e-libvirt-network",
		"testenv-vm://vm/e2e-libvirt-vm",
	}
	for _, expected := range expectedResources {
		found := false
		for _, managed := range artifact.ManagedResources {
			if strings.Contains(managed, expected) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected managed resource %s not found", expected)
		}
	}

	t.Log("Test environment created successfully!")

	libvirtVMName := "e2e-libvirt-vm"
	if prefix := artifact.Env["TESTENV_VM_NAME_PREFIX"]; prefix != "" {
		libvirtVMName = prefix + "-" + libvirtVMName
	}
	testSSHConnectivity(t, keyPath, libvirtVMName)
}

func testSSHConnectivity(t *testing.T, keyPath, vmName string) {
	t.Helper()

	prov := provider.NewLibvirtProvider(
		provider.WithUser("testuser"),
		provider.WithKeyPath(keyPath),
		provider.WithConnectionURI("qemu:///system"),
	)
	c, err := client.NewClient(prov, vmName)
	if err != nil {
		t.Fatalf("failed to create client: %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	t.Log("Waiting for VM to be ready (SSH + cloud-init)...")
	err = c.WaitReady(ctx, 2*time.Minute)
	if err != nil {
		t.Fatalf("VM failed to become ready: %v", err)
	}

	stdout, stderr, err := c.Run(ctx, "echo", "SSH connection successful")
	if err != nil {
		t.Fatalf("SSH command failed: %v, stderr: %s", err, stderr)
	}

	if !strings.Contains(stdout, "SSH connection successful") {
		t.Errorf("stdout = %q, want the text of echo", stdout)
	}

	stdout, _, err = c.Run(ctx, "hostname")
	if err != nil {
		t.Errorf("hostname command failed: %v", err)
	} else {
		t.Logf("VM hostname: %s", strings.TrimSpace(stdout))
	}
}

func getProjectRoot(t *testing.T) string {
	t.Helper()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get cwd: %v", err)
	}

	dir := cwd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find project root from %s", cwd)
		}
		dir = parent
	}
}
