// Package openaicompatible 实现 OpenAI Chat Completions 兼容协议。
// DeepSeek、Ollama 等兼容端点可复用本客户端。
package openaicompatible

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

// Config 描述兼容端点的地址、鉴权与可选自定义头。
type Config struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
	Headers    map[string]string
}

// Client 实现 llm.ChatClient。
type Client struct {
	endpoint string
	apiKey   string
	client   *http.Client
	headers  map[string]string
}

// New 规范化 /chat/completions 端点并构造客户端。
func New(config Config) (*Client, error) {
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("invalid OpenAI-compatible base URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("OpenAI-compatible base URL must use http or https")
	}
	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &Client{
		endpoint: endpoint, apiKey: config.APIKey, client: client,
		headers: cloneHeaders(config.Headers),
	}, nil
}

type chatRequest struct {
	Model     string               `json:"model"`
	Messages  []llm.Message        `json:"messages"`
	Tools     []llm.ToolDefinition `json:"tools,omitempty"`
	MaxTokens int                  `json:"max_tokens,omitempty"`
	Stream    bool                 `json:"stream"`
}

type chatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message      llm.Message `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage llm.Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Chat 发送非流式补全请求。
func (c *Client) Chat(ctx context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	if strings.TrimSpace(request.Model) == "" {
		return llm.ChatResponse{}, errors.New("model is required")
	}
	payload := chatRequest{
		Model: request.Model, Messages: request.Messages, Tools: request.Tools,
		MaxTokens: request.MaxTokens, Stream: false,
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
	if c.apiKey != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	for key, value := range c.headers {
		httpRequest.Header.Set(key, value)
	}
	started := time.Now()
	response, err := c.client.Do(httpRequest)
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("call OpenAI-compatible API: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return llm.ChatResponse{}, err
	}
	var decoded chatResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return llm.ChatResponse{}, fmt.Errorf("decode OpenAI-compatible response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if decoded.Error != nil && decoded.Error.Message != "" {
			return llm.ChatResponse{}, fmt.Errorf("OpenAI-compatible API %d: %s", response.StatusCode, decoded.Error.Message)
		}
		return llm.ChatResponse{}, fmt.Errorf("OpenAI-compatible API returned status %d", response.StatusCode)
	}
	if len(decoded.Choices) == 0 {
		return llm.ChatResponse{}, errors.New("OpenAI-compatible response has no choices")
	}
	model := decoded.Model
	if model == "" {
		model = request.Model
	}
	return llm.ChatResponse{
		ID: decoded.ID, Model: model, Message: decoded.Choices[0].Message,
		FinishReason: decoded.Choices[0].FinishReason, Usage: decoded.Usage,
		LatencyMS: int(time.Since(started).Milliseconds()),
	}, nil
}

func cloneHeaders(headers map[string]string) map[string]string {
	copy := make(map[string]string, len(headers))
	for key, value := range headers {
		copy[key] = value
	}
	return copy
}
