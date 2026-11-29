// Package ollama 适配 Ollama 的 OpenAI-compatible 端点。
// 内部直接复用 openaicompatible.Client。
package ollama

import (
	"net/http"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/providers/openaicompatible"
)

// Config 描述本地或远程 Ollama 服务地址。
type Config struct {
	BaseURL    string
	HTTPClient *http.Client
}

// New 默认连接到 http://127.0.0.1:11434/v1。
func New(config Config) (*openaicompatible.Client, error) {
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = "http://127.0.0.1:11434/v1"
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return openaicompatible.New(openaicompatible.Config{
		BaseURL: baseURL, HTTPClient: client,
	})
}
