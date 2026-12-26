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

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if err := run(os.Getenv("TESTENV_VM_RECORDING_DIR")); err != nil {
		fmt.Fprintln(os.Stderr, "recording the calls of the provider:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	if err := appendLine(filepath.Join(dir, "state-dirs"), os.Getenv("TESTENV_VM_STATE_DIR")); err != nil {
		return err
	}

	stub := exec.Command("testenv-vm-provider-stub", "--mcp")
	stub.Stdout, stub.Stderr = os.Stdout, os.Stderr

	calls, err := stub.StdinPipe()
	if err != nil {
		return err
	}

	if err := stub.Start(); err != nil {
		return err
	}

	return errors.Join(forward(filepath.Join(dir, "calls"), calls), calls.Close(), stub.Wait())
}

func forward(record string, to io.Writer) error {
	for lines := bufio.NewReader(os.Stdin); ; {
		line, err := lines.ReadString('\n')
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}

		if err := appendLine(record, strings.TrimSuffix(line, "\n")); err != nil {
			return err
		}

		if strings.Contains(line, `"vm_create"`) {
			time.Sleep(3 * time.Second)
		}

		if _, err := io.WriteString(to, line); err != nil {
			return err
		}
	}
}

func appendLine(path, line string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	_, err = file.WriteString(line + "\n")

	return errors.Join(err, file.Close())
}
