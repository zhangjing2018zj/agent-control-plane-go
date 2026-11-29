// Package deepseek 通过 OpenAI-compatible HTTP 协议接入 DeepSeek。
// 同时实现 llm.ChatClient / StreamingChatClient 与 controlplane.ModelProvider。
package deepseek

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

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/controlplane"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

const (
	DefaultBaseURL = "https://api.deepseek.com"
	maxErrorBody   = 64 << 10
	maxSuccessBody = 4 << 20
)

// Config 是构造 Provider 所需的最小连接参数。
type Config struct {
	APIKey     string
	BaseURL    string
	HTTPClient *http.Client
}

// Provider 封装对 /chat/completions 的调用（含流式，见 stream.go）。
type Provider struct {
	apiKey   string
	endpoint string
	client   *http.Client
}

// APIError 携带上游 HTTP 状态与可选错误消息。
type APIError struct {
	StatusCode int
	Message    string
	Body       string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("deepseek API %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("deepseek API returned status %d", e.StatusCode)
}

func (e *APIError) Retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500
}

func New(config Config) (*Provider, error) {
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, errors.New("deepseek API key is required")
	}
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse deepseek base URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("deepseek base URL must use http or https")
	}
	if parsed.Host == "" {
		return nil, errors.New("deepseek base URL requires a host")
	}
	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}

	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &Provider{
		apiKey:   config.APIKey,
		endpoint: endpoint,
		client:   client,
	}, nil
}

type chatRequest struct {
	Model         string               `json:"model"`
	Messages      []llm.Message        `json:"messages"`
	Tools         []llm.ToolDefinition `json:"tools,omitempty"`
	ToolChoice    any                  `json:"tool_choice,omitempty"`
	MaxTokens     int                  `json:"max_tokens,omitempty"`
	Stream        bool                 `json:"stream"`
	StreamOptions *streamOptions       `json:"stream_options,omitempty"`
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
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error,omitempty"`
}

func (p *Provider) Chat(ctx context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	if err := ctx.Err(); err != nil {
		return llm.ChatResponse{}, err
	}
	if strings.TrimSpace(request.Model) == "" {
		return llm.ChatResponse{}, errors.New("deepseek model is required")
	}
	if len(request.Messages) == 0 {
		return llm.ChatResponse{}, errors.New("deepseek messages are required")
	}
	if request.MaxTokens <= 0 {
		request.MaxTokens = 1024
	}
	return p.complete(ctx, chatRequest{
		Model:      request.Model,
		Messages:   request.Messages,
		Tools:      request.Tools,
		ToolChoice: request.ToolChoice,
		MaxTokens:  request.MaxTokens,
		Stream:     false,
	})
}

func (p *Provider) Invoke(
	ctx context.Context,
	model controlplane.ModelSpec,
	request controlplane.RouteRequest,
	_ string,
) (controlplane.ProviderResult, error) {
	response, err := p.Chat(ctx, llm.ChatRequest{
		Model: model.ID,
		Messages: []llm.Message{
			{
				Role: "system",
				Content: "You are the planning stage of a governed agent. " +
					"Return one concise plan for the user's task. " +
					"Do not claim to have executed tools or external actions.",
			},
			{Role: "user", Content: request.Task},
		},
		MaxTokens: max(128, request.EstimatedOutputTokens),
	})
	if err != nil {
		return controlplane.ProviderResult{}, err
	}

	content := response.Message.Content
	if content == "" {
		content = response.Message.ReasoningContent
	}
	if content == "" {
		return controlplane.ProviderResult{}, errors.New("deepseek response has empty content")
	}
	responseModel := response.Model
	if responseModel == "" {
		responseModel = model.ID
	}
	inputTokens := response.Usage.PromptTokens
	if inputTokens == 0 {
		inputTokens = request.EstimatedInputTokens
	}
	outputTokens := response.Usage.CompletionTokens
	if outputTokens == 0 {
		outputTokens = request.EstimatedOutputTokens
	}
	return controlplane.ProviderResult{
		Type:         "plan",
		Model:        responseModel,
		Content:      content,
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		LatencyMS:    response.LatencyMS,
	}, nil
}

func (p *Provider) complete(ctx context.Context, payload chatRequest) (llm.ChatResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("encode deepseek request: %w", err)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("create deepseek request: %w", err)
	}
	httpRequest.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")

	started := time.Now()
	response, err := p.client.Do(httpRequest)
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("call deepseek: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
		apiError := &APIError{
			StatusCode: response.StatusCode,
			Body:       strings.TrimSpace(string(raw)),
		}
		var decoded chatResponse
		if json.Unmarshal(raw, &decoded) == nil && decoded.Error != nil {
			apiError.Message = decoded.Error.Message
		}
		return llm.ChatResponse{}, apiError
	}

	var decoded chatResponse
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxSuccessBody))
	if err := decoder.Decode(&decoded); err != nil {
		return llm.ChatResponse{}, fmt.Errorf("decode deepseek response: %w", err)
	}
	if decoded.Error != nil {
		return llm.ChatResponse{}, &APIError{
			StatusCode: response.StatusCode,
			Message:    decoded.Error.Message,
		}
	}
	if len(decoded.Choices) == 0 {
		return llm.ChatResponse{}, errors.New("deepseek response has no choices")
	}
	responseModel := decoded.Model
	if responseModel == "" {
		responseModel = payload.Model
	}
	return llm.ChatResponse{
		ID:           decoded.ID,
		Model:        responseModel,
		Message:      decoded.Choices[0].Message,
		FinishReason: decoded.Choices[0].FinishReason,
		Usage:        decoded.Usage,
		LatencyMS:    int(time.Since(started).Milliseconds()),
	}, nil
}
