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

package orchestrator

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

var metadataOfResource = regexp.MustCompile(`^testenv-vm\.(key|network|vm)\.(.+)\.[^.]+$`)

type resourceError struct {
	resource v1.ResourceRef
	label    string
	action   string
	cause    error
}

func (e *resourceError) Error() string {
	return fmt.Sprintf("failed to %s %s: %v", e.action, cmp.Or(e.label, resourceLabel(e.resource)), e.cause)
}

func (e *resourceError) Unwrap() error {
	return e.cause
}

func errorRecord(operation string, err error) v1.ErrorRecord {
	record := v1.ErrorRecord{
		Operation: operation,
		Error:     err.Error(),
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	var failed *resourceError
	if errors.As(err, &failed) {
		record.Resource = failed.resource
	}
	return record
}

func labelAtProvider(ref v1.ResourceRef, isoConfig *IsolationConfig) string {
	return fmt.Sprintf("%s named %s by its provider", resourceLabel(ref), prefixedName(isoConfig, ref.Name))
}

func DescribeLostResources(testID string, metadata map[string]string) string {
	isoConfig := &IsolationConfig{NamePrefix: shortHash(testID)}
	var known []string
	for key := range metadata {
		if parts := metadataOfResource.FindStringSubmatch(key); parts != nil {
			known = append(known, labelAtProvider(v1.ResourceRef{Kind: parts[1], Name: parts[2]}, isoConfig))
		}
	}
	description := fmt.Sprintf("resources may still exist, their provider names start with %s", prefixedName(isoConfig, ""))
	if len(known) == 0 {
		return description
	}
	slices.Sort(known)
	return description + ", known are " + strings.Join(slices.Compact(known), ", ")
}
