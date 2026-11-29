// Package gemini 实现 Gemini generateContent API，并适配为 llm.ChatClient。
package gemini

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

// Config 描述 Gemini API 接入参数。
type Config struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// Client 将 Gemini contents/parts 与内部 llm 协议互相转换。
type Client struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

// New 校验 API Key 并设置默认 generativelanguage 根地址。
func New(config Config) (*Client, error) {
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, errors.New("Gemini API key is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("invalid Gemini base URL")
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &Client{baseURL: baseURL, apiKey: config.APIKey, client: client}, nil
}

type geminiRequest struct {
	SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
	Contents          []geminiContent `json:"contents"`
	Tools             []geminiTool    `json:"tools,omitempty"`
	GenerationConfig  map[string]any  `json:"generationConfig,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiTool struct {
	FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
}

type geminiFunctionDeclaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Chat 将内部消息协议转换为 Gemini generateContent 请求并回写为 ChatResponse。
func (c *Client) Chat(ctx context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	var systemParts []string
	contents := make([]geminiContent, 0, len(request.Messages))
	toolNames := make(map[string]string)
	for _, message := range request.Messages {
		switch message.Role {
		case "system":
			systemParts = append(systemParts, message.Content)
		case "tool":
			name := toolNames[message.ToolCallID]
			contents = append(contents, geminiContent{
				Role: "user",
				Parts: []geminiPart{{FunctionResponse: &geminiFunctionResponse{
					Name: name, Response: map[string]any{"result": message.Content},
				}}},
			})
		case "assistant":
			parts := make([]geminiPart, 0, 1+len(message.ToolCalls))
			if message.Content != "" {
				parts = append(parts, geminiPart{Text: message.Content})
			}
			for _, toolCall := range message.ToolCalls {
				var arguments map[string]any
				_ = json.Unmarshal([]byte(toolCall.Function.Arguments), &arguments)
				toolNames[toolCall.ID] = toolCall.Function.Name
				parts = append(parts, geminiPart{FunctionCall: &geminiFunctionCall{
					Name: toolCall.Function.Name, Args: arguments,
				}})
			}
			contents = append(contents, geminiContent{Role: "model", Parts: parts})
		default:
			contents = append(contents, geminiContent{Role: "user", Parts: []geminiPart{{Text: message.Content}}})
		}
	}
	payload := geminiRequest{Contents: contents}
	if len(systemParts) > 0 {
		payload.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: strings.Join(systemParts, "\n\n")}},
		}
	}
	if len(request.Tools) > 0 {
		declarations := make([]geminiFunctionDeclaration, 0, len(request.Tools))
		for _, tool := range request.Tools {
			declarations = append(declarations, geminiFunctionDeclaration{
				Name: tool.Function.Name, Description: tool.Function.Description, Parameters: tool.Function.Parameters,
			})
		}
		payload.Tools = []geminiTool{{FunctionDeclarations: declarations}}
	}
	if request.MaxTokens > 0 {
		payload.GenerationConfig = map[string]any{"maxOutputTokens": request.MaxTokens}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return llm.ChatResponse{}, err
	}
	endpoint := fmt.Sprintf("%s/models/%s:generateContent?key=%s", c.baseURL, url.PathEscape(request.Model), url.QueryEscape(c.apiKey))
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return llm.ChatResponse{}, err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	started := time.Now()
	response, err := c.client.Do(httpRequest)
	if err != nil {
		return llm.ChatResponse{}, err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	var decoded geminiResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return llm.ChatResponse{}, fmt.Errorf("decode Gemini response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if decoded.Error != nil {
			return llm.ChatResponse{}, fmt.Errorf("Gemini API %d: %s", response.StatusCode, decoded.Error.Message)
		}
		return llm.ChatResponse{}, fmt.Errorf("Gemini API returned status %d", response.StatusCode)
	}
	if len(decoded.Candidates) == 0 {
		return llm.ChatResponse{}, errors.New("Gemini response has no candidates")
	}
	result := llm.ChatResponse{
		Model: request.Model,
		Usage: llm.Usage{
			PromptTokens:     decoded.UsageMetadata.PromptTokenCount,
			CompletionTokens: decoded.UsageMetadata.CandidatesTokenCount,
		},
		LatencyMS: int(time.Since(started).Milliseconds()),
	}
	result.Message.Role = "assistant"
	for index, part := range decoded.Candidates[0].Content.Parts {
		if part.Text != "" {
			if result.Message.Content != "" {
				result.Message.Content += "\n"
			}
			result.Message.Content += part.Text
		}
		if part.FunctionCall != nil {
			arguments, _ := json.Marshal(part.FunctionCall.Args)
			result.Message.ToolCalls = append(result.Message.ToolCalls, llm.ToolCall{
				ID: fmt.Sprintf("gemini-call-%d", index), Type: "function",
				Function: llm.FunctionCall{Name: part.FunctionCall.Name, Arguments: string(arguments)},
			})
		}
	}
	return result, nil
}
