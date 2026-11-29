// Package anthropic 实现 Anthropic Messages API，并适配为 llm.ChatClient。
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
)

// Config 描述 Claude API 接入参数。
type Config struct {
	BaseURL    string
	APIKey     string
	Version    string
	HTTPClient *http.Client
}

// Client 将 Anthropic 消息格式与内部 llm 协议互相转换。
type Client struct {
	endpoint string
	apiKey   string
	version  string
	client   *http.Client
}

// New 校验 API Key 并规范化 /v1/messages 端点。
func New(config Config) (*Client, error) {
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, errors.New("Anthropic API key is required")
	}
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("invalid Anthropic base URL")
	}
	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(endpoint, "/v1/messages") {
		endpoint += "/v1/messages"
	}
	version := config.Version
	if version == "" {
		version = "2023-06-01"
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &Client{endpoint: endpoint, apiKey: config.APIKey, version: version, client: client}, nil
}

type messageRequest struct {
	Model     string             `json:"model"`
	System    string             `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	Tools     []anthropicTool    `json:"tools,omitempty"`
	MaxTokens int                `json:"max_tokens"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text,omitempty"`
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name,omitempty"`
	Input     map[string]any `json:"input,omitempty"`
	ToolUseID string         `json:"tool_use_id,omitempty"`
	Content   string         `json:"content,omitempty"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type messageResponse struct {
	ID         string           `json:"id"`
	Model      string           `json:"model"`
	Content    []anthropicBlock `json:"content"`
	StopReason string           `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Chat 将内部消息协议转换为 Anthropic Messages 请求并回写为 ChatResponse。
func (c *Client) Chat(ctx context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	var systemParts []string
	messages := make([]anthropicMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		switch message.Role {
		case "system":
			systemParts = append(systemParts, message.Content)
		case "tool":
			messages = append(messages, anthropicMessage{
				Role: "user",
				Content: []anthropicBlock{{
					Type: "tool_result", ToolUseID: message.ToolCallID, Content: message.Content,
				}},
			})
		case "assistant":
			blocks := make([]anthropicBlock, 0, 1+len(message.ToolCalls))
			if message.Content != "" {
				blocks = append(blocks, anthropicBlock{Type: "text", Text: message.Content})
			}
			for _, toolCall := range message.ToolCalls {
				var arguments map[string]any
				_ = json.Unmarshal([]byte(toolCall.Function.Arguments), &arguments)
				blocks = append(blocks, anthropicBlock{
					Type: "tool_use", ID: toolCall.ID, Name: toolCall.Function.Name, Input: arguments,
				})
			}
			messages = append(messages, anthropicMessage{Role: "assistant", Content: blocks})
		default:
			messages = append(messages, anthropicMessage{
				Role: "user", Content: []anthropicBlock{{Type: "text", Text: message.Content}},
			})
		}
	}
	tools := make([]anthropicTool, 0, len(request.Tools))
	for _, tool := range request.Tools {
		tools = append(tools, anthropicTool{
			Name: tool.Function.Name, Description: tool.Function.Description, InputSchema: tool.Function.Parameters,
		})
	}
	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1024
	}
	payload := messageRequest{
		Model: request.Model, System: strings.Join(systemParts, "\n\n"),
		Messages: messages, Tools: tools, MaxTokens: maxTokens,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return llm.ChatResponse{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(data))
	if err != nil {
		return llm.ChatResponse{}, err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("x-api-key", c.apiKey)
	httpRequest.Header.Set("anthropic-version", c.version)
	started := time.Now()
	response, err := c.client.Do(httpRequest)
	if err != nil {
		return llm.ChatResponse{}, err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	var decoded messageResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return llm.ChatResponse{}, fmt.Errorf("decode Anthropic response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if decoded.Error != nil {
			return llm.ChatResponse{}, fmt.Errorf("Anthropic API %d: %s", response.StatusCode, decoded.Error.Message)
		}
		return llm.ChatResponse{}, fmt.Errorf("Anthropic API returned status %d", response.StatusCode)
	}
	result := llm.ChatResponse{
		ID: decoded.ID, Model: decoded.Model, FinishReason: decoded.StopReason,
		Usage:     llm.Usage{PromptTokens: decoded.Usage.InputTokens, CompletionTokens: decoded.Usage.OutputTokens},
		LatencyMS: int(time.Since(started).Milliseconds()),
	}
	result.Message.Role = "assistant"
	for _, block := range decoded.Content {
		switch block.Type {
		case "text":
			if result.Message.Content != "" {
				result.Message.Content += "\n"
			}
			result.Message.Content += block.Text
		case "tool_use":
			arguments, _ := json.Marshal(block.Input)
			result.Message.ToolCalls = append(result.Message.ToolCalls, llm.ToolCall{
				ID: block.ID, Type: "function",
				Function: llm.FunctionCall{Name: block.Name, Arguments: string(arguments)},
			})
		}
	}
	return result, nil
}
