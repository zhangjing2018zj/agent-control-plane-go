// Package mcp 实现轻量 MCP JSON-RPC 客户端，面向 stdio 服务器。
// 可将远端 tools/list 适配为 pkg/llm 可注册的 ToolAdapter。
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
)

// Config 描述启动 MCP stdio 子进程与 initialize 握手参数。
type Config struct {
	Command         string
	Args            []string
	Env             []string
	ProtocolVersion string
	ClientName      string
	ClientVersion   string
}

// Client 是换行分隔的 JSON-RPC 传输客户端（请求/响应串行）。
type Client struct {
	reader *bufio.Reader
	writer io.Writer
	closer io.Closer

	mu     sync.Mutex
	nextID int64
}

// Tool 对应 MCP tools/list 返回的工具描述。
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// CallResult 是 tools/call 的结构化结果。
type CallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent any  `json:"structuredContent,omitempty"`
	IsError           bool `json:"isError,omitempty"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// StartStdio 拉起 MCP 子进程，完成 initialize，返回可用 Client。
func StartStdio(ctx context.Context, config Config) (*Client, error) {
	if strings.TrimSpace(config.Command) == "" {
		return nil, errors.New("MCP command is required")
	}
	command := exec.CommandContext(ctx, config.Command, config.Args...)
	command.Env = append(os.Environ(), config.Env...)
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start MCP server: %w", err)
	}
	client := &Client{
		reader: bufio.NewReaderSize(stdout, 64<<10),
		writer: stdin,
		closer: &processCloser{stdin: stdin, command: command},
	}
	if err := client.Initialize(ctx, config.ProtocolVersion, config.ClientName, config.ClientVersion); err != nil {
		_ = client.Close()
		return nil, err
	}
	return client, nil
}

// NewClient 用自定义读写端构造 Client，便于测试。
func NewClient(reader io.Reader, writer io.Writer, closer io.Closer) *Client {
	return &Client{
		reader: bufio.NewReaderSize(reader, 64<<10),
		writer: writer,
		closer: closer,
	}
}

// Initialize 发送 initialize 请求并通知 notifications/initialized。
func (c *Client) Initialize(
	ctx context.Context,
	protocolVersion, clientName, clientVersion string,
) error {
	if protocolVersion == "" {
		protocolVersion = "2025-06-18"
	}
	if clientName == "" {
		clientName = "agent-control-plane"
	}
	if clientVersion == "" {
		clientVersion = "0.1.0"
	}
	if err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]string{
			"name": clientName, "version": clientVersion,
		},
	}, nil); err != nil {
		return err
	}
	return c.notify(ctx, "notifications/initialized", map[string]any{})
}

// ListTools 调用 tools/list。
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var result struct {
		Tools []Tool `json:"tools"`
	}
	if err := c.call(ctx, "tools/list", map[string]any{}, &result); err != nil {
		return nil, err
	}
	return result.Tools, nil
}

// CallTool 调用远端 tools/call。
func (c *Client) CallTool(
	ctx context.Context,
	name string,
	arguments map[string]any,
) (CallResult, error) {
	var result CallResult
	if err := c.call(ctx, "tools/call", map[string]any{
		"name": name, "arguments": arguments,
	}, &result); err != nil {
		return CallResult{}, err
	}
	return result, nil
}

// Tools 把远端工具包装为可注册到 Agent Registry 的适配器；prefix 用于避免重名。
func (c *Client) Tools(ctx context.Context, prefix string) ([]*ToolAdapter, error) {
	tools, err := c.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	adapters := make([]*ToolAdapter, 0, len(tools))
	for _, tool := range tools {
		name := tool.Name
		if prefix != "" {
			name = prefix + name
		}
		adapters = append(adapters, &ToolAdapter{
			client: c, remoteName: tool.Name, name: name, description: tool.Description,
			inputSchema: tool.InputSchema,
		})
	}
	return adapters, nil
}

func (c *Client) Close() error {
	if c.closer == nil {
		return nil
	}
	return c.closer.Close()
}

func (c *Client) call(ctx context.Context, method string, params any, result any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	c.nextID++
	request := rpcRequest{JSONRPC: "2.0", ID: c.nextID, Method: method, Params: params}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if _, err := c.writer.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write MCP request: %w", err)
	}
	for {
		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("read MCP response: %w", err)
		}
		var response rpcResponse
		if err := json.Unmarshal(line, &response); err != nil {
			continue
		}
		if response.ID != request.ID {
			continue
		}
		if response.Error != nil {
			return fmt.Errorf("MCP %s failed: %s", method, response.Error.Message)
		}
		if result != nil && len(response.Result) > 0 {
			if err := json.Unmarshal(response.Result, result); err != nil {
				return fmt.Errorf("decode MCP %s result: %w", method, err)
			}
		}
		return nil
	}
}

func (c *Client) notify(ctx context.Context, method string, params any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	notification := rpcRequest{JSONRPC: "2.0", Method: method, Params: params}
	data, err := json.Marshal(notification)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.writer.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write MCP notification: %w", err)
	}
	return nil
}

// ToolAdapter 将单个 MCP 工具适配为 llm.ToolDefinition + Execute。
type ToolAdapter struct {
	client      *Client
	remoteName  string
	name        string
	description string
	inputSchema map[string]any
}

// Definition 返回可交给模型的 function schema。
func (t *ToolAdapter) Definition() llm.ToolDefinition {
	parameters := t.inputSchema
	if parameters == nil {
		parameters = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return llm.ToolDefinition{
		Type: "function",
		Function: llm.ToolFunction{
			Name: t.name, Description: t.description, Parameters: parameters,
		},
	}
}

// Execute 解析 JSON 参数并转发到远端 tools/call，拼接文本结果回传模型。
func (t *ToolAdapter) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var arguments map[string]any
	if err := json.Unmarshal(raw, &arguments); err != nil {
		return "", fmt.Errorf("decode MCP tool arguments: %w", err)
	}
	result, err := t.client.CallTool(ctx, t.remoteName, arguments)
	if err != nil {
		return "", err
	}
	texts := make([]string, 0, len(result.Content))
	for _, content := range result.Content {
		if content.Text != "" {
			texts = append(texts, content.Text)
		}
	}
	if len(texts) == 0 && result.StructuredContent != nil {
		data, _ := json.Marshal(result.StructuredContent)
		texts = append(texts, string(data))
	}
	output := strings.Join(texts, "\n")
	if result.IsError {
		return output, errors.New(output)
	}
	return output, nil
}

type processCloser struct {
	stdin   io.WriteCloser
	command *exec.Cmd
}

func (c *processCloser) Close() error {
	_ = c.stdin.Close()
	if c.command.Process != nil {
		_ = c.command.Process.Kill()
	}
	_ = c.command.Wait()
	return nil
}
