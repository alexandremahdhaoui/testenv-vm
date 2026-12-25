//go:build unit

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
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEveryRequiredTextAndListOfTheSpecRefusesAnEmptyValue(t *testing.T) {
	var document struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string
				Properties map[string]struct {
					Type      string
					MinLength int `yaml:"minLength"`
					MinItems  int `yaml:"minItems"`
				}
			}
		}
	}
	if err := yaml.Unmarshal([]byte(openAPIDocument), &document); err != nil {
		t.Fatalf("parsing the OpenAPI document of the engine: %v", err)
	}

	checked := 0
	for name, schema := range document.Components.Schemas {
		for _, key := range schema.Required {
			property := schema.Properties[key]
			switch {
			case property.Type == "string" && property.MinLength < 1:
				t.Errorf("%s.%s accepts an empty text, want minLength: 1", name, key)
			case property.Type == "array" && property.MinItems < 1:
				t.Errorf("%s.%s accepts an empty list, want minItems: 1", name, key)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("the OpenAPI document of the engine has no required key")
	}
}

func TestTheCheckRefusesAMachineWithoutADiskSizeOrABootOrder(t *testing.T) {
	specWith := func(size string, order []any) map[string]any {
		return map[string]any{
			"providers": []any{map[string]any{"name": "stub", "engine": "stub"}},
			"vms": []any{map[string]any{"name": "one", "spec": map[string]any{
				"memory": 512, "vcpus": 1,
				"disk": map[string]any{"size": size},
				"boot": map[string]any{"order": order},
			}}},
		}
	}

	if output := ValidateMap(specWith("4G", []any{"hd"})); !output.Valid {
		t.Fatalf("the check refuses a correct machine: %v", output.Errors)
	}
	for name, spec := range map[string]map[string]any{
		"empty disk.size":  specWith("", []any{"hd"}),
		"empty boot.order": specWith("4G", []any{}),
	} {
		if ValidateMap(spec).Valid {
			t.Errorf("the check accepts an %s", name)
		}
	}
}
