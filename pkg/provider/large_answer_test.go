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

package provider

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

const providerWithALargeAnswer = `
read -r initialize
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}'
read -r initialized
read -r call
printf '{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"'
head -c 20000000 /dev/zero | tr '\0' a
echo '"}]}}'
`

func TestAProviderMayAnswerTwentyMegabytesInOneLine(t *testing.T) {
	client, err := NewClient(exec.CommandContext(t.Context(), "sh", "-c", providerWithALargeAnswer))
	require.NoError(t, err)

	defer func() { _ = client.Close() }()

	result, err := client.Call("vm_list", nil)
	require.NoError(t, err)

	text, isText := result.Resource.(string)
	require.True(t, isText)
	require.Len(t, []byte(text), 20_000_000)
}
