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

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime/debug"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
	"github.com/alexandremahdhaoui/testenv-vm/internal/providers/libvirt"
)

var (
	Version        = ""
	CommitSHA      = "unknown"
	BuildTimestamp = "unknown"
)

func init() {
	if Version == "" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
			Version = info.Main.Version
		} else {
			Version = "dev"
		}
	}
}

func main() {
	mcpFlag := flag.Bool("mcp", false, "Run as MCP server")
	versionFlag := flag.Bool("version", false, "Show version information")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("testenv-vm-provider-libvirt %s (commit: %s, built: %s)\n", Version, CommitSHA, BuildTimestamp)
		os.Exit(0)
	}

	if !*mcpFlag {
		fmt.Fprintln(os.Stderr, "This binary must be run with --mcp flag")
		fmt.Fprintln(os.Stderr, "Usage: testenv-vm-provider-libvirt --mcp")
		os.Exit(1)
	}

	debugLogPath := fmt.Sprintf("/tmp/testenv-vm-provider-%d.log", os.Getpid())
	if f, err := os.OpenFile(debugLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		log.SetOutput(f)
		defer func() { _ = f.Close() }()
	}
	log.Printf("Provider starting: version=%s pid=%d", Version, os.Getpid())

	if err := runMCPServer(); err != nil {
		fmt.Fprintf(os.Stderr, "testenv-vm-provider-libvirt: %v\n", err)
		log.Fatalf("MCP server failed: %v", err)
	}
}

func runMCPServer() error {
	provider, err := libvirt.NewProvider()
	if err != nil {
		return fmt.Errorf("failed to create provider: %w", err)
	}
	provider.SetVersion(Version)
	defer func() {
		_ = provider.Close()
	}()

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "testenv-vm-provider-libvirt",
		Version: Version,
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "provider_capabilities",
		Description: "Get provider capabilities",
	}, makeCapabilitiesHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "key_create",
		Description: "Create an SSH key",
	}, makeKeyCreateHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "key_get",
		Description: "Get an SSH key by name",
	}, makeKeyGetHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "key_list",
		Description: "List all SSH keys",
	}, makeKeyListHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "key_delete",
		Description: "Delete an SSH key by name",
	}, makeKeyDeleteHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "network_create",
		Description: "Create a network",
	}, makeNetworkCreateHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "network_get",
		Description: "Get a network by name",
	}, makeNetworkGetHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "network_list",
		Description: "List all networks",
	}, makeNetworkListHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "network_delete",
		Description: "Delete a network by name",
	}, makeNetworkDeleteHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "vm_create",
		Description: "Create a virtual machine",
	}, makeVMCreateHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "vm_get",
		Description: "Get a virtual machine by name",
	}, makeVMGetHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "vm_list",
		Description: "List all virtual machines",
	}, makeVMListHandler(provider))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "vm_delete",
		Description: "Delete a virtual machine by name",
	}, makeVMDeleteHandler(provider))

	log.SetOutput(os.Stderr)
	log.Printf("Starting testenv-vm-provider-libvirt MCP server (version: %s)", Version)

	return server.Run(context.Background(), &mcp.StdioTransport{})
}

type EmptyInput struct{}

func errorResult(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: message},
		},
		IsError: true,
	}
}

func toMCPResult(result *providerv1.OperationResult) (*mcp.CallToolResult, any) {
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return errorResult("failed to serialize result: " + err.Error()), nil
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: string(resultJSON)},
		},
		IsError: false,
	}, nil
}

func makeCapabilitiesHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, EmptyInput) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input EmptyInput) (*mcp.CallToolResult, any, error) {
		log.Printf("provider_capabilities called")
		caps := p.Capabilities()

		result := providerv1.SuccessResult(caps)
		resultJSON, err := json.Marshal(result)
		if err != nil {
			return errorResult("failed to serialize capabilities: " + err.Error()), nil, nil
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: string(resultJSON)},
			},
			IsError: false,
		}, nil, nil
	}
}

func makeKeyCreateHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.KeyCreateRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.KeyCreateRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("key_create called: name=%s", input.Name)
		result := p.KeyCreate(&input)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeKeyGetHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.GetRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.GetRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("key_get called: name=%s", input.Name)
		result := p.KeyGet(input.Name)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeKeyListHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.ListRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.ListRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("key_list called")
		result := p.KeyList(input.Filter)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeKeyDeleteHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.DeleteRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.DeleteRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("key_delete called: name=%s", input.Name)
		result := p.KeyDelete(input.Name, libvirt.RecordedKeyFiles(input.Recorded)...)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeNetworkCreateHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.NetworkCreateRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.NetworkCreateRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("network_create called: name=%s, kind=%s", input.Name, input.Kind)
		result := p.NetworkCreate(&input)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeNetworkGetHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.GetRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.GetRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("network_get called: name=%s", input.Name)
		result := p.NetworkGet(input.Name)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeNetworkListHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.ListRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.ListRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("network_list called")
		result := p.NetworkList(input.Filter)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeNetworkDeleteHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.DeleteRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.DeleteRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("network_delete called: name=%s", input.Name)
		result := p.NetworkDelete(input.Name)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeVMCreateHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.VMCreateRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.VMCreateRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("vm_create called: name=%s", input.Name)
		result := p.VMCreate(ctx, &input)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeVMGetHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.GetRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.GetRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("vm_get called: name=%s", input.Name)
		result := p.VMGet(input.Name)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeVMListHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.ListRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.ListRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("vm_list called")
		result := p.VMList(input.Filter)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}

func makeVMDeleteHandler(p *libvirt.Provider) func(context.Context, *mcp.CallToolRequest, providerv1.DeleteRequest) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, input providerv1.DeleteRequest) (*mcp.CallToolResult, any, error) {
		log.Printf("vm_delete called: name=%s", input.Name)
		result := p.VMDelete(input.Name, libvirt.RecordedMachineFiles(input.Recorded)...)
		mcpResult, artifact := toMCPResult(result)
		return mcpResult, artifact, nil
	}
}
