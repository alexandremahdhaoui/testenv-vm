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
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
	"github.com/alexandremahdhaoui/testenv-vm/pkg/spec"
)

type DAG struct {
	mu    sync.RWMutex
	nodes map[string]*Node
	edges map[string][]string
}

type Node struct {
	Ref          v1.ResourceRef
	Dependencies []v1.ResourceRef
	Dependents   []v1.ResourceRef
}

func nodeKey(ref v1.ResourceRef) string {
	return ref.Kind + ":" + ref.Name
}

func resourceLabel(ref v1.ResourceRef) string {
	return ref.Kind + "/" + ref.Name
}

func NewDAG() *DAG {
	return &DAG{
		nodes: make(map[string]*Node),
		edges: make(map[string][]string),
	}
}

func BuildDAG(testenvSpec *v1.Spec) (*DAG, error) {
	dag := NewDAG()
	needs := make(map[v1.ResourceRef][]v1.ResourceRef)
	namesOfKind := make(map[string][]string)
	imageOfAlias := make(map[string]string)
	var refusals []error

	add := func(ref v1.ResourceRef, needed []v1.ResourceRef, err error) {
		dag.AddNode(ref)
		needs[ref] = needed
		namesOfKind[ref.Kind] = append(namesOfKind[ref.Kind], ref.Name)
		if err != nil {
			refusals = append(refusals, fmt.Errorf("%s: %w", resourceLabel(ref), err))
		}
	}
	for _, image := range testenvSpec.Images {
		add(v1.ResourceRef{Kind: "image", Name: image.Name}, nil, nil)
		if image.Spec.Alias != "" {
			imageOfAlias[image.Spec.Alias] = image.Name
		}
	}
	for _, key := range testenvSpec.Keys {
		needed, err := spec.KeyNeeds(key)
		add(v1.ResourceRef{Kind: "key", Name: key.Name, Provider: key.Provider}, needed, err)
	}
	for _, network := range testenvSpec.Networks {
		needed, err := spec.NetworkNeeds(network)
		add(v1.ResourceRef{Kind: "network", Name: network.Name, Provider: network.Provider}, needed, err)
	}
	for _, vm := range testenvSpec.Vms {
		needed, err := spec.VMNeeds(vm)
		add(v1.ResourceRef{Kind: "vm", Name: vm.Name, Provider: vm.Provider}, needed, err)
	}
	if len(refusals) > 0 {
		return nil, errors.Join(refusals...)
	}

	for resource, needed := range needs {
		for _, need := range spec.ExpandNeeds(needed, func(kind string) []string { return namesOfKind[kind] }) {
			if image, isAlias := imageOfAlias[need.Name]; isAlias && need.Kind == "image" {
				need.Name = image
			}
			if err := dag.AddEdge(resource, need); err != nil {
				return nil, fmt.Errorf("%s needs %s: %w", resourceLabel(resource), resourceLabel(need), err)
			}
		}
	}

	if circle := dag.circle(); len(circle) > 0 {
		return nil, fmt.Errorf("the resources need each other in a circle: %s", strings.Join(circle, ", "))
	}
	return dag, nil
}

func (d *DAG) AddNode(ref v1.ResourceRef) {
	d.mu.Lock()
	defer d.mu.Unlock()

	key := nodeKey(ref)
	if _, exists := d.nodes[key]; exists {
		return
	}
	d.nodes[key] = &Node{
		Ref:          ref,
		Dependencies: []v1.ResourceRef{},
		Dependents:   []v1.ResourceRef{},
	}
}

func (d *DAG) AddEdge(from, to v1.ResourceRef) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	fromKey, toKey := nodeKey(from), nodeKey(to)
	fromNode, fromExists := d.nodes[fromKey]
	toNode, toExists := d.nodes[toKey]
	if !fromExists {
		return fmt.Errorf("source node %q does not exist", fromKey)
	}
	if !toExists {
		return fmt.Errorf("target node %q does not exist", toKey)
	}
	if slices.Contains(d.edges[fromKey], toKey) {
		return nil
	}

	d.edges[fromKey] = append(d.edges[fromKey], toKey)
	fromNode.Dependencies = append(fromNode.Dependencies, to)
	toNode.Dependents = append(toNode.Dependents, from)
	return nil
}

func (d *DAG) TopologicalSort() ([][]v1.ResourceRef, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	waiting := make(map[string]int)
	for key := range d.nodes {
		waiting[key] = len(d.edges[key])
	}

	var phases [][]v1.ResourceRef
	for len(waiting) > 0 {
		var phase []v1.ResourceRef
		for key, needs := range waiting {
			if needs == 0 {
				phase = append(phase, d.nodes[key].Ref)
			}
		}
		if len(phase) == 0 {
			return nil, fmt.Errorf("circular dependency detected during topological sort")
		}
		for _, ref := range phase {
			delete(waiting, nodeKey(ref))
			for _, dependent := range d.nodes[nodeKey(ref)].Dependents {
				waiting[nodeKey(dependent)]--
			}
		}
		phases = append(phases, phase)
	}
	return phases, nil
}

func (d *DAG) HasCycle() bool {
	return len(d.circle()) > 0
}

func (d *DAG) circle() []string {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var path []string
	finished := make(map[string]bool)

	var visit func(key string) []string
	visit = func(key string) []string {
		if start := slices.Index(path, key); start >= 0 {
			return d.describeCircle(append(slices.Clone(path[start:]), key))
		}
		if finished[key] {
			return nil
		}
		path = append(path, key)
		for _, need := range d.edges[key] {
			if circle := visit(need); circle != nil {
				return circle
			}
		}
		path = path[:len(path)-1]
		finished[key] = true
		return nil
	}

	for key := range d.nodes {
		if circle := visit(key); circle != nil {
			return circle
		}
	}
	return nil
}

func (d *DAG) describeCircle(keys []string) []string {
	var needs []string
	for i := range len(keys) - 1 {
		needs = append(needs, resourceLabel(d.nodes[keys[i]].Ref)+" needs "+resourceLabel(d.nodes[keys[i+1]].Ref))
	}
	return needs
}

func (d *DAG) DependsOn(from, to v1.ResourceRef) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()

	visited := make(map[string]bool)
	queue := slices.Clone(d.edges[nodeKey(from)])
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		if key == nodeKey(to) {
			return true
		}
		if !visited[key] {
			visited[key] = true
			queue = append(queue, d.edges[key]...)
		}
	}
	return false
}

func (d *DAG) GetNode(ref v1.ResourceRef) *Node {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.nodes[nodeKey(ref)]
}

func (d *DAG) Nodes() []*Node {
	d.mu.RLock()
	defer d.mu.RUnlock()

	nodes := make([]*Node, 0, len(d.nodes))
	for _, node := range d.nodes {
		nodes = append(nodes, node)
	}
	return nodes
}

func (d *DAG) NodeCount() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.nodes)
}

func (d *DAG) EdgeCount() int {
	d.mu.RLock()
	defer d.mu.RUnlock()

	count := 0
	for _, edges := range d.edges {
		count += len(edges)
	}
	return count
}
