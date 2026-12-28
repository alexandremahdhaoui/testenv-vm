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

package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	providerv1 "github.com/alexandremahdhaoui/testenv-vm/api/provider/v1"
)

const DefaultTimeout = 30 * time.Second

type jsonrpcRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int            `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

type jsonrpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonrpcError   `json:"error,omitempty"`
}

type jsonrpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type mcpInitializeParams struct {
	ProtocolVersion string            `json:"protocolVersion"`
	ClientInfo      mcpImplementation `json:"clientInfo"`
	Capabilities    mcpCapabilities   `json:"capabilities"`
}

type mcpImplementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type mcpCapabilities struct{}

type mcpInitializeResult struct {
	ProtocolVersion string            `json:"protocolVersion"`
	ServerInfo      mcpImplementation `json:"serverInfo"`
	Capabilities    any               `json:"capabilities"`
}

type mcpToolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

type mcpCancelledParams struct {
	RequestID int    `json:"requestId"`
	Reason    string `json:"reason,omitempty"`
}

type mcpToolCallResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
	Meta    any          `json:"_meta,omitempty"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type Client struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	scanner *bufio.Scanner
	encoder *json.Encoder

	requestID   atomic.Int64
	initialized bool
	writeMu     sync.Mutex

	pending   map[int]chan jsonrpcResponse
	pendingMu sync.Mutex

	routerDone chan struct{}
	routerErr  error

	timeout time.Duration
}

func NewClient(cmd *exec.Cmd) (*Client, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("failed to get stdin pipe: %w", err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("failed to get stdout pipe: %w", err)
	}

	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("failed to start provider process: %w", err)
	}

	client := &Client{
		cmd:        cmd,
		stdin:      stdin,
		stdout:     stdout,
		scanner:    linesOfAnySize(stdout),
		encoder:    json.NewEncoder(stdin),
		timeout:    DefaultTimeout,
		pending:    make(map[int]chan jsonrpcResponse),
		routerDone: make(chan struct{}),
	}

	if err := client.initialize(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("MCP initialization failed: %w", err)
	}

	go client.responseRouter()

	return client, nil
}

func linesOfAnySize(output io.Reader) *bufio.Scanner {
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, math.MaxInt)

	return lines
}

func (c *Client) SetTimeout(timeout time.Duration) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	c.timeout = timeout
}

func (c *Client) initialize() error {
	params := mcpInitializeParams{
		ProtocolVersion: "2024-11-05",
		ClientInfo: mcpImplementation{
			Name:    "testenv-vm",
			Version: "1.0.0",
		},
		Capabilities: mcpCapabilities{},
	}

	var result mcpInitializeResult
	if err := c.callSync("initialize", params, &result); err != nil {
		return fmt.Errorf("initialize request failed: %w", err)
	}

	if err := c.notify("notifications/initialized", nil); err != nil {
		return fmt.Errorf("initialized notification failed: %w", err)
	}

	c.initialized = true
	return nil
}

func (c *Client) callSync(method string, params any, result any) error {
	id := int(c.requestID.Add(1))

	paramsMap, err := toParamsMap(params)
	if err != nil {
		return err
	}

	req := jsonrpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  paramsMap,
	}

	if err := c.encoder.Encode(req); err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}

	if !c.scanner.Scan() {
		if err := c.scanner.Err(); err != nil {
			return fmt.Errorf("failed to read response: %w", err)
		}
		return fmt.Errorf("unexpected end of response stream")
	}

	data := make([]byte, len(c.scanner.Bytes()))
	copy(data, c.scanner.Bytes())

	var resp jsonrpcResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	if resp.ID != id {
		return fmt.Errorf("response ID mismatch: expected %d, got %d", id, resp.ID)
	}

	if resp.Error != nil {
		return fmt.Errorf("JSON-RPC error %d: %s", resp.Error.Code, resp.Error.Message)
	}

	if result != nil && resp.Result != nil {
		if err := json.Unmarshal(resp.Result, result); err != nil {
			return fmt.Errorf("failed to unmarshal result: %w", err)
		}
	}

	return nil
}

func (c *Client) exchange(answerCtx, workCtx context.Context, method string, params any, result any) error {
	id := int(c.requestID.Add(1))

	paramsMap, err := toParamsMap(params)
	if err != nil {
		return err
	}

	req := jsonrpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  paramsMap,
	}

	responseCh := make(chan jsonrpcResponse, 1)
	c.pendingMu.Lock()
	c.pending[id] = responseCh
	c.pendingMu.Unlock()

	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()

	c.writeMu.Lock()
	encodeErr := c.encoder.Encode(req)
	c.writeMu.Unlock()
	if encodeErr != nil {
		return fmt.Errorf("failed to send request: %w", encodeErr)
	}

	defer context.AfterFunc(workCtx, func() { c.askToStop(id, workCtx) })()

	select {
	case resp := <-responseCh:
		if resp.Error != nil {
			return fmt.Errorf("JSON-RPC error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		if result != nil && resp.Result != nil {
			if err := json.Unmarshal(resp.Result, result); err != nil {
				return fmt.Errorf("failed to unmarshal result: %w", err)
			}
		}
		return nil
	case <-c.routerDone:
		if c.routerErr != nil {
			return c.routerErr
		}
		return fmt.Errorf("response router exited unexpectedly")
	case <-answerCtx.Done():
		return answerCtx.Err()
	}
}

func (c *Client) askToStop(requestID int, workCtx context.Context) {
	params := mcpCancelledParams{RequestID: requestID, Reason: context.Cause(workCtx).Error()}
	if err := c.notify("notifications/cancelled", params); err != nil {
		log.Printf("warning: asking the provider to stop request %d: %v", requestID, err)
	}
}

func toParamsMap(params any) (map[string]any, error) {
	if params == nil {
		return nil, nil
	}
	data, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal params: %w", err)
	}
	var paramsMap map[string]any
	if err := json.Unmarshal(data, &paramsMap); err != nil {
		return nil, fmt.Errorf("failed to convert params to map: %w", err)
	}
	return paramsMap, nil
}

func (c *Client) responseRouter() {
	defer close(c.routerDone)

	for c.scanner.Scan() {
		data := make([]byte, len(c.scanner.Bytes()))
		copy(data, c.scanner.Bytes())

		var resp jsonrpcResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			log.Printf("warning: failed to parse response from provider: %v", err)
			continue
		}

		c.pendingMu.Lock()
		ch, ok := c.pending[resp.ID]
		if ok {
			delete(c.pending, resp.ID)
		}
		c.pendingMu.Unlock()

		if !ok {
			log.Printf("warning: received response for unknown ID %d", resp.ID)
			continue
		}

		ch <- resp
	}

	if err := c.scanner.Err(); err != nil {
		c.routerErr = fmt.Errorf("response router: scanner error: %w", err)
	} else {
		c.routerErr = fmt.Errorf("response router: provider process exited")
	}
}

func (c *Client) notify(method string, params any) error {
	paramsMap, err := toParamsMap(params)
	if err != nil {
		return err
	}

	req := struct {
		JSONRPC string         `json:"jsonrpc"`
		Method  string         `json:"method"`
		Params  map[string]any `json:"params,omitempty"`
	}{
		JSONRPC: "2.0",
		Method:  method,
		Params:  paramsMap,
	}

	c.writeMu.Lock()
	encodeErr := c.encoder.Encode(req)
	c.writeMu.Unlock()
	if encodeErr != nil {
		return fmt.Errorf("failed to send notification: %w", encodeErr)
	}

	return nil
}

func (c *Client) Call(tool string, input any) (*providerv1.OperationResult, error) {
	return c.CallWithContext(context.Background(), tool, input)
}

func (c *Client) CallWithContext(ctx context.Context, tool string, input any) (*providerv1.OperationResult, error) {
	return c.callTool(ctx, context.Background(), tool, input)
}

func (c *Client) CallUntilAnswered(ctx context.Context, tool string, input any) (*providerv1.OperationResult, error) {
	return c.callTool(context.WithoutCancel(ctx), ctx, tool, input)
}

func (c *Client) callTool(answerCtx, workCtx context.Context, tool string, input any) (*providerv1.OperationResult, error) {
	if !c.initialized {
		return nil, fmt.Errorf("client not initialized")
	}

	args, err := toParamsMap(input)
	if err != nil {
		return nil, fmt.Errorf("reading the input of %s: %w", tool, err)
	}

	var result mcpToolCallResult
	if err := c.exchange(answerCtx, workCtx, "tools/call", mcpToolCallParams{Name: tool, Arguments: args}, &result); err != nil {
		return nil, err
	}

	if result.IsError {
		errMsg := "unknown error"
		if len(result.Content) > 0 {
			errMsg = result.Content[0].Text
		}
		return providerv1.ErrorResult(providerv1.NewProviderError(errMsg, false)), nil
	}

	if len(result.Content) == 0 {
		return providerv1.ErrorResult(providerv1.NewProviderError("empty response from provider", false)), nil
	}

	var opResult providerv1.OperationResult
	if err := json.Unmarshal([]byte(result.Content[0].Text), &opResult); err != nil {
		return providerv1.SuccessResult(result.Content[0].Text), nil
	}

	return &opResult, nil
}

func (c *Client) Capabilities() (*providerv1.CapabilitiesResponse, error) {
	result, err := c.Call("provider_capabilities", nil)
	if err != nil {
		return nil, err
	}

	if !result.Success {
		return nil, fmt.Errorf("capabilities call failed: %s", result.Error.Message)
	}

	data, err := json.Marshal(result.Resource)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal capabilities: %w", err)
	}

	var caps providerv1.CapabilitiesResponse
	if err := json.Unmarshal(data, &caps); err != nil {
		return nil, fmt.Errorf("failed to unmarshal capabilities: %w", err)
	}

	return &caps, nil
}

func (c *Client) Close() error {
	var errs []error

	if c.stdin != nil {
		if err := c.stdin.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close stdin: %w", err))
		}
	}

	if c.routerDone != nil && c.initialized {
		select {
		case <-c.routerDone:
		case <-time.After(5 * time.Second):
			if c.cmd != nil && c.cmd.Process != nil {
				if err := c.cmd.Process.Kill(); err != nil {
					errs = append(errs, fmt.Errorf("failed to kill process: %w", err))
				}
			}
			<-c.routerDone
		}
	}

	if c.stdout != nil {
		if err := c.stdout.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close stdout: %w", err))
		}
	}

	if c.cmd != nil && c.cmd.Process != nil {
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			_ = c.cmd.Wait()
		}()

		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			if err := c.cmd.Process.Kill(); err != nil {
				errs = append(errs, fmt.Errorf("failed to kill process: %w", err))
			}
		}
	}

	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

func (c *Client) IsRunning() bool {
	if c.cmd == nil || c.cmd.Process == nil {
		return false
	}
	return c.cmd.ProcessState == nil
}
