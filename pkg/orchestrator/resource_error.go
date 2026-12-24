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
	"errors"
	"fmt"
	"time"

	v1 "github.com/alexandremahdhaoui/testenv-vm/api/v1"
)

type resourceError struct {
	resource v1.ResourceRef
	action   string
	cause    error
}

func (e *resourceError) Error() string {
	return fmt.Sprintf("failed to %s %s/%s: %v", e.action, e.resource.Kind, e.resource.Name, e.cause)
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
