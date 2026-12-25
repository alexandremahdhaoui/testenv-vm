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
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

func (p *Provider) KeyCreate(req *providerv1.KeyCreateRequest) *providerv1.OperationResult {
	keyType := req.Spec.Type
	if keyType == "" {
		keyType = "ed25519"
	}
	privateKeyPEM, publicKey, opErr := generateKey(keyType, req.Spec.Bits)
	if opErr != nil {
		return providerv1.ErrorResult(opErr)
	}
	publicKeyStr := string(ssh.MarshalAuthorizedKey(publicKey))

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.keys[req.Name]; exists {
		return providerv1.ErrorResult(providerv1.NewAlreadyExistsError("key", req.Name))
	}

	keyDir := filepath.Join(p.config.StateDir, "keys")
	if req.Spec.OutputDir != "" {
		var err error
		if keyDir, err = createdDirectory(req.Spec.OutputDir); err != nil {
			return providerv1.ErrorResult(providerv1.NewProviderError("failed to create key output directory: "+err.Error(), false))
		}
	}
	privateKeyPath := filepath.Join(keyDir, req.Name)
	publicKeyPath := filepath.Join(keyDir, req.Name+".pub")

	if err := os.WriteFile(privateKeyPath, privateKeyPEM, 0o600); err != nil {
		return providerv1.ErrorResult(providerv1.NewProviderError("failed to write private key: "+err.Error(), false))
	}
	if err := os.WriteFile(publicKeyPath, []byte(publicKeyStr), 0o644); err != nil {
		_ = os.Remove(privateKeyPath)
		return providerv1.ErrorResult(providerv1.NewProviderError("failed to write public key: "+err.Error(), false))
	}

	state := &providerv1.KeyState{
		Name:           req.Name,
		Type:           keyType,
		PublicKey:      publicKeyStr,
		PublicKeyPath:  publicKeyPath,
		PrivateKeyPath: privateKeyPath,
		Fingerprint:    ssh.FingerprintSHA256(publicKey),
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
	}

	p.keys[req.Name] = state
	return providerv1.SuccessResult(state)
}

func createdDirectory(path string) (absoluteWithoutLinks string, err error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func (p *Provider) KeyGet(name string) *providerv1.OperationResult {
	p.mu.RLock()
	defer p.mu.RUnlock()

	key, exists := p.keys[name]
	if !exists {
		return providerv1.ErrorResult(providerv1.NewNotFoundError("key", name))
	}

	return providerv1.SuccessResult(key)
}

func (p *Provider) KeyList(filter map[string]any) *providerv1.OperationResult {
	p.mu.RLock()
	defer p.mu.RUnlock()

	keys := make([]*providerv1.KeyState, 0, len(p.keys))
	for _, key := range p.keys {
		keys = append(keys, key)
	}

	return providerv1.SuccessResult(keys)
}

func (p *Provider) KeyDelete(name string, recordedFiles ...string) *providerv1.OperationResult {
	p.mu.Lock()
	defer p.mu.Unlock()

	key, exists := p.keys[name]
	if exists {
		for _, vm := range p.vms {
			if keys, ok := vm.ProviderState["keys"].([]string); ok {
				for _, k := range keys {
					if k == name {
						return providerv1.ErrorResult(providerv1.NewResourceBusyError("key", name))
					}
				}
			}
		}
	}

	privateKeyPath := filepath.Join(p.config.StateDir, "keys", name)
	publicKeyPath := privateKeyPath + ".pub"
	if key != nil {
		privateKeyPath, publicKeyPath = key.PrivateKeyPath, key.PublicKeyPath
	}
	isOwnFile := func(path string) bool { return filepath.Base(path) == name || filepath.Base(path) == name+".pub" }
	if err := errors.Join(removeFiles(privateKeyPath, publicKeyPath), removeRecordedFiles(isOwnFile, recordedFiles)); err != nil {
		return providerv1.ErrorResult(providerv1.NewProviderError(err.Error(), true))
	}

	delete(p.keys, name)
	return providerv1.SuccessResult(nil)
}

func generateKey(keyType string, bits int) ([]byte, ssh.PublicKey, *providerv1.OperationError) {
	var (
		privateKeyPEM []byte
		publicKey     ssh.PublicKey
		err           error
	)
	switch keyType {
	case "ed25519":
		privateKeyPEM, publicKey, err = generateED25519Key()
	case "rsa":
		if bits <= 0 {
			bits = 4096
		}
		privateKeyPEM, publicKey, err = generateRSAKey(bits)
	default:
		return nil, nil, providerv1.NewInvalidSpecError("unsupported key type: " + keyType)
	}
	if err != nil {
		return nil, nil, providerv1.NewProviderError("failed to generate key: "+err.Error(), true)
	}
	return privateKeyPEM, publicKey, nil
}

func generateED25519Key() ([]byte, ssh.PublicKey, error) {
	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}

	sshPubKey, err := ssh.NewPublicKey(pubKey)
	if err != nil {
		return nil, nil, err
	}

	pemBlock, err := ssh.MarshalPrivateKey(privKey, "")
	if err != nil {
		return nil, nil, err
	}

	return pem.EncodeToMemory(pemBlock), sshPubKey, nil
}

func generateRSAKey(bits int) ([]byte, ssh.PublicKey, error) {
	privKey, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, nil, err
	}

	sshPubKey, err := ssh.NewPublicKey(&privKey.PublicKey)
	if err != nil {
		return nil, nil, err
	}

	pemBlock, err := ssh.MarshalPrivateKey(privKey, "")
	if err != nil {
		return nil, nil, err
	}

	return pem.EncodeToMemory(pemBlock), sshPubKey, nil
}
