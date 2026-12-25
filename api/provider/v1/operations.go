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

package providerv1

type OperationResult struct {
	Success  bool            `json:"success"`
	Error    *OperationError `json:"error,omitempty"`
	Resource any             `json:"resource,omitempty"`
}

type OperationError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details,omitempty"`
}

const (
	ErrCodeNotImplemented   = "NOT_IMPLEMENTED"
	ErrCodeNotFound         = "NOT_FOUND"
	ErrCodeAlreadyExists    = "ALREADY_EXISTS"
	ErrCodeInvalidSpec      = "INVALID_SPEC"
	ErrCodeProviderError    = "PROVIDER_ERROR"
	ErrCodeTimeout          = "TIMEOUT"
	ErrCodePermissionDenied = "PERMISSION_DENIED"
	ErrCodeResourceBusy     = "RESOURCE_BUSY"
	ErrCodeDependencyFailed = "DEPENDENCY_FAILED"
)

type CapabilitiesResponse struct {
	ProviderName        string               `json:"providerName"`
	Version             string               `json:"version"`
	ConcurrentRequests  bool                 `json:"concurrentRequests,omitempty"`
	DeletesFromRecorded bool                 `json:"deletesFromRecorded,omitempty"`
	Resources           []ResourceCapability `json:"resources"`
}

type ResourceCapability struct {
	Kind         string   `json:"kind"`
	Operations   []string `json:"operations"`
	NetworkKinds []string `json:"networkKinds,omitempty"`
	KeyTypes     []string `json:"keyTypes,omitempty"`
	VMFeatures   []string `json:"vmFeatures,omitempty"`
}

type GetRequest struct {
	Name string `json:"name"`
}

type ListRequest struct {
	Filter map[string]any `json:"filter,omitempty"`
}

type DeleteRequest struct {
	Name     string         `json:"name"`
	Force    bool           `json:"force,omitempty"`
	Recorded map[string]any `json:"recorded,omitempty"`
}

type ListResult struct {
	Success   bool            `json:"success"`
	Error     *OperationError `json:"error,omitempty"`
	Resources []any           `json:"resources,omitempty"`
}
