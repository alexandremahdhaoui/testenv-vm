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

package spec

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"text/template/parse"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

const EveryResource = "*"

var kindOfCategory = map[string]string{"Keys": "key", "Networks": "network", "VMs": "vm", "Images": "image"}

func KeyNeeds(key v1.KeyResource) ([]v1.ResourceRef, error) {
	return templateNeeds(key)
}

func NetworkNeeds(network v1.NetworkResource) ([]v1.ResourceRef, error) {
	needs, err := templateNeeds(network)
	return append(needs, literalRefs("network", network.Spec.AttachTo)...), err
}

func VMNeeds(vm v1.VMResource) ([]v1.ResourceRef, error) {
	if slices.Contains(vm.DependsOn, "") {
		return nil, errors.New("dependsOn holds an empty name: write the name of a VM or delete the entry")
	}
	networks := vm.Spec.Networks
	if len(networks) == 0 {
		networks = []string{vm.Spec.Network}
	}
	needs, err := templateNeeds(vm)
	needs = append(needs, literalRefs("network", networks...)...)
	return append(needs, literalRefs("vm", vm.DependsOn...)...), err
}

func ExpandNeeds(needs []v1.ResourceRef, namesOfKind func(kind string) []string) []v1.ResourceRef {
	var expanded []v1.ResourceRef
	for _, need := range needs {
		names := []string{need.Name}
		if need.Name == EveryResource {
			names = namesOfKind(need.Kind)
		}
		for _, name := range names {
			expanded = append(expanded, v1.ResourceRef{Kind: need.Kind, Name: name})
		}
	}
	return expanded
}

func ExtractTemplateRefs(spec any) []v1.ResourceRef {
	return slices.DeleteFunc(readTemplates(spec).needs, func(need v1.ResourceRef) bool { return need.Name == EveryResource })
}

func literalRefs(kind string, names ...string) []v1.ResourceRef {
	var refs []v1.ResourceRef
	for _, name := range names {
		if name != "" && !IsTemplated(name) {
			refs = append(refs, v1.ResourceRef{Kind: kind, Name: name})
		}
	}
	return refs
}

func templateNeeds(spec any) ([]v1.ResourceRef, error) {
	read := readTemplates(spec)
	return read.needs, errors.Join(read.undecided...)
}

type templateReader struct {
	needs     []v1.ResourceRef
	undecided []error
}

func readTemplates(spec any) *templateReader {
	reader := &templateReader{}
	reader.value(reflect.ValueOf(spec))
	return reader
}

func (r *templateReader) value(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			r.value(v.Elem())
		}
	case reflect.String:
		r.text(v.String())
	case reflect.Struct:
		for i := range v.NumField() {
			r.value(v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			r.value(v.Index(i))
		}
	case reflect.Map:
		for iter := v.MapRange(); iter.Next(); {
			r.value(iter.Value())
		}
	}
}

func (r *templateReader) text(text string) {
	if !IsTemplated(text) {
		return
	}
	parsed, err := parseTemplate(text)
	if err != nil {
		r.undecided = append(r.undecided, err)
		return
	}
	if parsed.Tree != nil && !r.node(parsed.Root, true) {
		r.undecided = append(r.undecided, fmt.Errorf(
			"the template %q hands over all values at once, so the resources that it needs stay unknown: "+
				"name each value in place of a bare dot, a bare $ or another template, for example {{ .Keys.NAME.PublicKey }}", text))
	}
}

func (r *templateReader) node(node parse.Node, dotIsContext bool) (decided bool) {
	switch node := node.(type) {
	case *parse.ListNode:
		return node == nil || all(node.Nodes, func(child parse.Node) bool { return r.node(child, dotIsContext) })
	case *parse.ActionNode:
		return r.node(node.Pipe, dotIsContext)
	case *parse.PipeNode:
		return node == nil || all(node.Cmds, func(command *parse.CommandNode) bool { return r.command(command, dotIsContext) })
	case *parse.IfNode:
		return r.branch(node.BranchNode, dotIsContext, dotIsContext)
	case *parse.WithNode:
		return r.branch(node.BranchNode, dotIsContext, false)
	case *parse.RangeNode:
		return r.branch(node.BranchNode, dotIsContext, false)
	case *parse.ChainNode:
		return r.node(node.Node, dotIsContext)
	case *parse.FieldNode:
		if dotIsContext {
			r.path(node.Ident)
		}
	case *parse.VariableNode:
		if node.Ident[0] == "$" {
			r.path(node.Ident[1:])
			return len(node.Ident) > 1
		}
	case *parse.DotNode:
		return !dotIsContext
	case *parse.TemplateNode:
		return false
	}
	return true
}

func (r *templateReader) branch(branch parse.BranchNode, dotIsContext, dotOfListIsContext bool) bool {
	pipe := r.node(branch.Pipe, dotIsContext)
	list := r.node(branch.List, dotOfListIsContext)
	elseList := r.node(branch.ElseList, dotIsContext)
	return pipe && list && elseList
}

func (r *templateReader) command(command *parse.CommandNode, dotIsContext bool) bool {
	arguments := command.Args
	if category, name, ok := indexedResource(arguments, dotIsContext); ok {
		r.path([]string{category, name})
		arguments = arguments[3:]
	}
	return all(arguments, func(argument parse.Node) bool { return r.node(argument, dotIsContext) })
}

func indexedResource(arguments []parse.Node, dotIsContext bool) (category, name string, ok bool) {
	if len(arguments) < 3 {
		return "", "", false
	}
	function, isFunction := arguments[0].(*parse.IdentifierNode)
	key, isText := arguments[2].(*parse.StringNode)
	if !isFunction || function.Ident != "index" || !isText {
		return "", "", false
	}
	var path []string
	switch container := arguments[1].(type) {
	case *parse.FieldNode:
		if dotIsContext {
			path = container.Ident
		}
	case *parse.VariableNode:
		if container.Ident[0] == "$" {
			path = container.Ident[1:]
		}
	}
	if len(path) != 1 || kindOfCategory[path[0]] == "" {
		return "", "", false
	}
	return path[0], key.Text, true
}

func (r *templateReader) path(path []string) {
	if len(path) == 0 || kindOfCategory[path[0]] == "" {
		return
	}
	need := v1.ResourceRef{Kind: kindOfCategory[path[0]], Name: EveryResource}
	if len(path) > 1 {
		need.Name = path[1]
	}
	if !slices.Contains(r.needs, need) {
		r.needs = append(r.needs, need)
	}
}

func all[T any](items []T, decided func(T) bool) bool {
	result := true
	for _, item := range items {
		result = decided(item) && result
	}
	return result
}
