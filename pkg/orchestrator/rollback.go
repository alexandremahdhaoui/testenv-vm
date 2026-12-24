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

package orchestrator

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

func (e *Executor) Rollback(ctx context.Context, state *v1.EnvironmentState, isoConfig *IsolationConfig) []error {
	if state == nil {
		return []error{fmt.Errorf("state cannot be nil")}
	}

	var allErrors []error

	state.Status = v1.StatusDestroying
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := e.store.Save(state); err != nil {
		log.Printf("rollback: failed to save destroying state: %v", err)
		allErrors = append(allErrors, fmt.Errorf("failed to save destroying state: %w", err))
	}

	allErrors = append(allErrors, e.deleteResources(ctx, state, isoConfig)...)

	state.Status = v1.StatusDestroyed
	if len(allErrors) > 0 {
		state.Status = v1.StatusFailed
		for _, err := range allErrors {
			state.Errors = append(state.Errors, errorRecord("rollback", err))
		}
	}

	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := e.store.Save(state); err != nil {
		log.Printf("rollback: failed to save final state: %v", err)
		allErrors = append(allErrors, fmt.Errorf("failed to save final state: %w", err))
	}

	return allErrors
}

func (e *Executor) deleteResources(ctx context.Context, state *v1.EnvironmentState, isoConfig *IsolationConfig) []error {
	var mu sync.Mutex
	var failures []error

	visits := deletionGraph(state).walk(ctx, "delete", func(ctx context.Context, node *Node) error {
		err := e.deleteResource(ctx, node.Ref, state, isoConfig)
		if err != nil {
			mu.Lock()
			failures = append(failures, failedDeletion(node.Ref, isoConfig, err))
			mu.Unlock()
		}
		return err
	})

	for _, v := range visits {
		if v.skipped {
			failures = append(failures, failedDeletion(v.resource, isoConfig, fmt.Errorf("not started, %s", v.reasonOfSkip(ctx))))
		}
	}
	return failures
}

func failedDeletion(ref v1.ResourceRef, isoConfig *IsolationConfig, cause error) error {
	return &resourceError{resource: ref, label: labelAtProvider(ref, isoConfig), action: "delete", cause: cause}
}

func deletionGraph(state *v1.EnvironmentState) *DAG {
	graph := NewDAG()
	needs := make(map[v1.ResourceRef][]v1.ResourceRef)
	for kind, resources := range map[string]map[string]*v1.ResourceState{
		"key": state.Resources.Keys, "network": state.Resources.Networks, "vm": state.Resources.VMs,
	} {
		for name, resource := range resources {
			if resource.Status == v1.StatusDestroyed {
				continue
			}
			ref := v1.ResourceRef{Kind: kind, Name: name, Provider: resource.Provider}
			graph.AddNode(ref)
			needs[ref] = resource.Needs
		}
	}
	for resource, needed := range needs {
		graph.deleteBefore(resource, needed)
	}

	if state.ExecutionPlan != nil {
		var earlier []v1.ResourceRef
		for _, phase := range state.ExecutionPlan.Phases {
			for _, resource := range phase.Resources {
				graph.deleteBefore(resource, earlier)
			}
			earlier = append(earlier, phase.Resources...)
		}
	}
	return graph
}

func (d *DAG) deleteBefore(resource v1.ResourceRef, needed []v1.ResourceRef) {
	for _, need := range needed {
		if d.GetNode(resource) == nil || d.GetNode(need) == nil {
			continue
		}
		if nodeKey(resource) == nodeKey(need) || d.DependsOn(resource, need) {
			log.Printf("delete: %s needs %s, and the resources need each other in a circle: %s does not wait",
				resourceLabel(resource), resourceLabel(need), resourceLabel(need))
			continue
		}
		_ = d.AddEdge(need, resource)
	}
}
