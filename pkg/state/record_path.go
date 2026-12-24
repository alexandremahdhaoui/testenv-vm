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

package state

import (
	"fmt"
	"os"
)

func (s *Store) CheckRecordDirectory() error {
	info, err := os.Stat(s.stateDir())
	if err != nil {
		return fmt.Errorf("looking for the directory of the records: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("looking for the directory of the records: %s is a file", s.stateDir())
	}
	return nil
}

func (s *Store) RecordPath(testID string) string {
	return s.statePath(testID)
}
