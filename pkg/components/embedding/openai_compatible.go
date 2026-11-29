package embedding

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
)

// OpenAICompatibleConfig 描述 OpenAI-compatible /embeddings 接入参数。
type OpenAICompatibleConfig struct {
	BaseURL    string
	APIKey     string
	Model      string
	Dimensions int
	HTTPClient *http.Client
}

// OpenAICompatible 调用兼容协议的 Embedding 接口。
type OpenAICompatible struct {
	endpoint   string
	apiKey     string
	model      string
	dimensions int
	client     *http.Client
}

// NewOpenAICompatible 校验必填项并规范化 /embeddings 端点。
func NewOpenAICompatible(config OpenAICompatibleConfig) (*OpenAICompatible, error) {
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, errors.New("embedding API key is required")
	}
	if strings.TrimSpace(config.Model) == "" {
		return nil, errors.New("embedding model is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("embedding base URL is required")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("invalid embedding base URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("embedding base URL must use http or https")
	}
	endpoint := baseURL
	if !strings.HasSuffix(endpoint, "/embeddings") {
		endpoint += "/embeddings"
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &OpenAICompatible{
		endpoint:   endpoint,
		apiKey:     config.APIKey,
		model:      config.Model,
		dimensions: config.Dimensions,
		client:     client,
	}, nil
}

type embeddingRequest struct {
	Model          string   `json:"model"`
	Input          []string `json:"input"`
	EncodingFormat string   `json:"encoding_format,omitempty"`
	Dimensions     int      `json:"dimensions,omitempty"`
}

type embeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// EmbedDocuments 批量向量化文档。
func (m *OpenAICompatible) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	response, err := m.embed(ctx, texts)
	if err != nil {
		return nil, err
	}
	if len(response.Data) != len(texts) {
		return nil, fmt.Errorf("embedding response count %d does not match input count %d", len(response.Data), len(texts))
	}
	vectors := make([][]float32, len(texts))
	for _, item := range response.Data {
		if item.Index < 0 || item.Index >= len(vectors) {
			return nil, errors.New("embedding response contains invalid index")
		}
		vectors[item.Index] = item.Embedding
	}
	return vectors, nil
}

// EmbedQuery 向量化单条查询。
func (m *OpenAICompatible) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	vectors, err := m.EmbedDocuments(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (m *OpenAICompatible) embed(ctx context.Context, texts []string) (embeddingResponse, error) {
	payload := embeddingRequest{
		Model:          m.model,
		Input:          texts,
		EncodingFormat: "float",
		Dimensions:     m.dimensions,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return embeddingResponse{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(body))
	if err != nil {
		return embeddingResponse{}, err
	}
	request.Header.Set("Authorization", "Bearer "+m.apiKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := m.client.Do(request)
	if err != nil {
		return embeddingResponse{}, fmt.Errorf("call embedding API: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return embeddingResponse{}, err
	}
	var decoded embeddingResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return embeddingResponse{}, fmt.Errorf("decode embedding response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if decoded.Error != nil && decoded.Error.Message != "" {
			return embeddingResponse{}, fmt.Errorf("embedding API %d: %s", response.StatusCode, decoded.Error.Message)
		}
		return embeddingResponse{}, fmt.Errorf("embedding API returned status %d", response.StatusCode)
	}
	if decoded.Error != nil {
		return embeddingResponse{}, errors.New(decoded.Error.Message)
	}
	return decoded, nil
}
