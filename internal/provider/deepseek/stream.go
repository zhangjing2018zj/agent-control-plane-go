package deepseek

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

// streamOptions 请求服务端在流结束时附带 usage。
type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatStreamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			ToolCalls        []struct {
				Index    int              `json:"index"`
				ID       string           `json:"id"`
				Type     string           `json:"type"`
				Function llm.FunctionCall `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *llm.Usage `json:"usage,omitempty"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// ChatStream 实现 llm.StreamingChatClient：解析 SSE data 行，拼出完整响应，
// 同时通过 onDelta 推送文本与工具调用增量。
func (p *Provider) ChatStream(
	ctx context.Context,
	request llm.ChatRequest,
	onDelta func(llm.ChatDelta) error,
) (llm.ChatResponse, error) {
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
	payload := chatRequest{
		Model:      request.Model,
		Messages:   request.Messages,
		Tools:      request.Tools,
		ToolChoice: request.ToolChoice,
		MaxTokens:  request.MaxTokens,
		Stream:     true,
		StreamOptions: &streamOptions{
			IncludeUsage: true,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.ChatResponse{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return llm.ChatResponse{}, err
	}
	httpRequest.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "text/event-stream")

	started := time.Now()
	response, err := p.client.Do(httpRequest)
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("call deepseek stream: %w", err)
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

	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	var (
		content          strings.Builder
		reasoningContent strings.Builder
		responseID       string
		responseModel    string
		finishReason     string
		usage            llm.Usage
		toolCalls        = make(map[int]*llm.ToolCall)
	)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return llm.ChatResponse{}, err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk chatStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return llm.ChatResponse{}, fmt.Errorf("decode deepseek stream: %w", err)
		}
		if chunk.Error != nil {
			return llm.ChatResponse{}, errors.New(chunk.Error.Message)
		}
		if chunk.ID != "" {
			responseID = chunk.ID
		}
		if chunk.Model != "" {
			responseModel = chunk.Model
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if choice.FinishReason != "" {
			finishReason = choice.FinishReason
		}
		content.WriteString(choice.Delta.Content)
		reasoningContent.WriteString(choice.Delta.ReasoningContent)
		deltas := make([]llm.ToolCallDelta, 0, len(choice.Delta.ToolCalls))
		for _, toolDelta := range choice.Delta.ToolCalls {
			deltas = append(deltas, llm.ToolCallDelta{
				Index:    toolDelta.Index,
				ID:       toolDelta.ID,
				Type:     toolDelta.Type,
				Function: toolDelta.Function,
			})
			call := toolCalls[toolDelta.Index]
			if call == nil {
				call = &llm.ToolCall{}
				toolCalls[toolDelta.Index] = call
			}
			if toolDelta.ID != "" {
				call.ID = toolDelta.ID
			}
			if toolDelta.Type != "" {
				call.Type = toolDelta.Type
			}
			if toolDelta.Function.Name != "" {
				call.Function.Name = toolDelta.Function.Name
			}
			call.Function.Arguments += toolDelta.Function.Arguments
		}
		if onDelta != nil {
			if err := onDelta(llm.ChatDelta{
				Content:          choice.Delta.Content,
				ReasoningContent: choice.Delta.ReasoningContent,
				ToolCalls:        deltas,
				FinishReason:     choice.FinishReason,
			}); err != nil {
				return llm.ChatResponse{}, err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return llm.ChatResponse{}, fmt.Errorf("read deepseek stream: %w", err)
	}
	if responseModel == "" {
		responseModel = request.Model
	}
	indices := make([]int, 0, len(toolCalls))
	for index := range toolCalls {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	finalToolCalls := make([]llm.ToolCall, 0, len(indices))
	for _, index := range indices {
		finalToolCalls = append(finalToolCalls, *toolCalls[index])
	}
	if usage != (llm.Usage{}) && onDelta != nil {
		usageCopy := usage
		if err := onDelta(llm.ChatDelta{Usage: &usageCopy, FinishReason: finishReason}); err != nil {
			return llm.ChatResponse{}, err
		}
	}
	return llm.ChatResponse{
		ID:    responseID,
		Model: responseModel,
		Message: llm.Message{
			Role:             "assistant",
			Content:          content.String(),
			ReasoningContent: reasoningContent.String(),
			ToolCalls:        finalToolCalls,
		},
		FinishReason: finishReason,
		Usage:        usage,
		LatencyMS:    int(time.Since(started).Milliseconds()),
	}, nil
}
