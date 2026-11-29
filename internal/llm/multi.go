package llm

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// MultiClient 将逻辑模型 ID 分发到具体供应商的 ChatClient，可安全并发。
type MultiClient struct {
	mu      sync.RWMutex
	clients map[string]ChatClient
}

// NewMultiClient 创建空的模型路由表。
func NewMultiClient() *MultiClient {
	return &MultiClient{clients: make(map[string]ChatClient)}
}

// Register 绑定模型 ID 与客户端；重复注册返回错误。
func (c *MultiClient) Register(model string, client ChatClient) error {
	if model == "" {
		return fmt.Errorf("model ID is required")
	}
	if client == nil {
		return fmt.Errorf("chat client for %s is nil", model)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.clients[model]; exists {
		return fmt.Errorf("model %s is already registered", model)
	}
	c.clients[model] = client
	return nil
}

// Chat 按 request.Model 查找已注册客户端并转发。
func (c *MultiClient) Chat(ctx context.Context, request ChatRequest) (ChatResponse, error) {
	c.mu.RLock()
	client, ok := c.clients[request.Model]
	c.mu.RUnlock()
	if !ok {
		return ChatResponse{}, fmt.Errorf("model %q is not registered", request.Model)
	}
	return client.Chat(ctx, request)
}

func (c *MultiClient) Models() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	models := make([]string, 0, len(c.clients))
	for model := range c.clients {
		models = append(models, model)
	}
	sort.Strings(models)
	return models
}
