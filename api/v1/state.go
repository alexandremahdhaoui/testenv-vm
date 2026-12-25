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

package v1

const (
	StatusPending    = "pending"
	StatusCreating   = "creating"
	StatusReady      = "ready"
	StatusFailed     = "failed"
	StatusDestroying = "destroying"
	StatusDestroyed  = "destroyed"
)

type EnvironmentState struct {
	ID            string         `json:"id"`
	EntryDigest   string         `json:"entryDigest,omitempty"`
	Stage         string         `json:"stage"`
	Status        string         `json:"status"`
	CreatedAt     string         `json:"createdAt"`
	UpdatedAt     string         `json:"updatedAt"`
	Spec          *Spec          `json:"spec,omitempty"`
	Resources     ResourceMap    `json:"resources"`
	ExecutionPlan *ExecutionPlan `json:"executionPlan,omitempty"`
	Errors        []ErrorRecord  `json:"errors,omitempty"`
	ArtifactDir   string         `json:"artifactDir,omitempty"`
}

type ResourceMap struct {
	Keys     map[string]*ResourceState `json:"keys,omitempty"`
	Networks map[string]*ResourceState `json:"networks,omitempty"`
	VMs      map[string]*ResourceState `json:"vms,omitempty"`
}

type ResourceState struct {
	Provider  string         `json:"provider"`
	Status    string         `json:"status"`
	Needs     []ResourceRef  `json:"needs,omitempty"`
	State     map[string]any `json:"state,omitempty"`
	CreatedAt string         `json:"createdAt,omitempty"`
	UpdatedAt string         `json:"updatedAt,omitempty"`
	Error     string         `json:"error,omitempty"`
}

type ExecutionPlan struct {
	Phases []Phase `json:"phases"`
}

type Phase struct {
	Resources []ResourceRef `json:"resources"`
}

type ErrorRecord struct {
	Resource  ResourceRef `json:"resource"`
	Operation string      `json:"operation"`
	Error     string      `json:"error"`
	Timestamp string      `json:"timestamp"`
}
