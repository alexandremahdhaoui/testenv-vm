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
	"reflect"
	"regexp"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

var (
	templateActionPattern = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	resourceNamePattern   = regexp.MustCompile(`\.(Keys|Networks|VMs|Images)(?:\.([\w-]+)|\s+"([^"]+)")`)
	kindOfCategory        = map[string]string{"Keys": "key", "Networks": "network", "VMs": "vm", "Images": "image"}
)

func KeyNeeds(key v1.KeyResource) []v1.ResourceRef {
	return ExtractTemplateRefs(key)
}

func NetworkNeeds(network v1.NetworkResource) []v1.ResourceRef {
	return append(ExtractTemplateRefs(network), literalRefs("network", network.Spec.AttachTo)...)
}

func VMNeeds(vm v1.VMResource) []v1.ResourceRef {
	networks := vm.Spec.Networks
	if len(networks) == 0 {
		networks = []string{vm.Spec.Network}
	}
	needs := append(ExtractTemplateRefs(vm), literalRefs("network", networks...)...)
	return append(needs, literalRefs("vm", vm.DependsOn...)...)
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

func ExtractTemplateRefs(spec interface{}) []v1.ResourceRef {
	var refs []v1.ResourceRef
	extractFromValue(reflect.ValueOf(spec), &refs, make(map[v1.ResourceRef]bool))
	return refs
}

func extractFromValue(v reflect.Value, refs *[]v1.ResourceRef, seen map[v1.ResourceRef]bool) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			extractFromValue(v.Elem(), refs, seen)
		}
	case reflect.String:
		extractFromString(v.String(), refs, seen)
	case reflect.Struct:
		for i := range v.NumField() {
			extractFromValue(v.Field(i), refs, seen)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			extractFromValue(v.Index(i), refs, seen)
		}
	case reflect.Map:
		for iter := v.MapRange(); iter.Next(); {
			extractFromValue(iter.Value(), refs, seen)
		}
	}
}

func extractFromString(s string, refs *[]v1.ResourceRef, seen map[v1.ResourceRef]bool) {
	for _, action := range templateActionPattern.FindAllString(s, -1) {
		for _, match := range resourceNamePattern.FindAllStringSubmatch(action, -1) {
			ref := v1.ResourceRef{Kind: kindOfCategory[match[1]], Name: match[2] + match[3]}
			if !seen[ref] {
				seen[ref] = true
				*refs = append(*refs, ref)
			}
		}
	}
}
