// Package modelconfig 负责本地模型配置的加载与校验。
// Source 接口预留了后续接入配置中心的扩展点。
package modelconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	deepseekprovider "github.com/zhangjing2018zj/agent-control-plane-go/internal/provider/deepseek"
)

const maxConfigSize = 1 << 20

// Config 是进程启动时的模型与 Agent 配置根对象。
type Config struct {
	Version  int            `json:"version"`
	Provider string         `json:"provider"` // simulated | deepseek
	DeepSeek DeepSeekConfig `json:"deepseek"`
	Agent    AgentConfig    `json:"agent"`
}

// DeepSeekConfig 描述 OpenAI-compatible DeepSeek 接入参数。
type DeepSeekConfig struct {
	BaseURL        string `json:"base_url"`
	Model          string `json:"model"`
	APIKey         string `json:"api_key"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// AgentConfig 控制自由对话 Agent 的知识库、步数与超时。
type AgentConfig struct {
	KnowledgeDir   string `json:"knowledge_dir"`
	MaxSteps       int    `json:"max_steps"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// Source 抽象配置来源。后续可加 Nacos 实现而不改控制面或 Provider。
type Source interface {
	Load(context.Context) (Config, error)
}

// FileSource 从本地 JSON 文件加载配置。
type FileSource struct {
	Path string
}

// Default 返回无 Key 的模拟模式配置。
func Default() Config {
	return Config{Version: 1, Provider: "simulated"}
}

func (s FileSource) Load(ctx context.Context) (Config, error) {
	if strings.TrimSpace(s.Path) == "" {
		return Config{}, errors.New("model config path is empty")
	}
	if err := ctx.Err(); err != nil {
		return Config{}, err
	}

	file, err := os.Open(s.Path)
	if err != nil {
		return Config{}, fmt.Errorf("open model config: %w", err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxConfigSize+1))
	if err != nil {
		return Config{}, fmt.Errorf("read model config: %w", err)
	}
	if len(data) > maxConfigSize {
		return Config{}, errors.New("model config exceeds 1 MiB")
	}
	return Parse(data)
}

func Parse(data []byte) (Config, error) {
	var config Config
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("decode model config: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, errors.New("model config must contain one JSON object")
		}
		return Config{}, fmt.Errorf("decode model config trailing data: %w", err)
	}
	return config.normalized()
}

func (c Config) normalized() (Config, error) {
	c.Version = max(1, c.Version)
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	c.DeepSeek.BaseURL = strings.TrimSpace(c.DeepSeek.BaseURL)
	c.DeepSeek.Model = strings.TrimSpace(c.DeepSeek.Model)
	c.DeepSeek.APIKey = strings.TrimSpace(c.DeepSeek.APIKey)
	c.Agent.KnowledgeDir = strings.TrimSpace(c.Agent.KnowledgeDir)
	if c.Agent.MaxSteps == 0 {
		c.Agent.MaxSteps = 6
	}
	if c.Agent.MaxSteps < 1 || c.Agent.MaxSteps > 12 {
		return Config{}, errors.New("agent.max_steps must be between 1 and 12")
	}
	if c.Agent.TimeoutSeconds == 0 {
		c.Agent.TimeoutSeconds = 120
	}
	if c.Agent.TimeoutSeconds < 10 || c.Agent.TimeoutSeconds > 600 {
		return Config{}, errors.New("agent.timeout_seconds must be between 10 and 600")
	}

	if c.Provider == "" {
		c.Provider = "simulated"
	}
	switch c.Provider {
	case "simulated":
		return c, nil
	case "deepseek":
		if c.DeepSeek.APIKey == "" {
			return Config{}, errors.New("deepseek.api_key is required")
		}
		if c.DeepSeek.BaseURL == "" {
			c.DeepSeek.BaseURL = deepseekprovider.DefaultBaseURL
		}
		if c.DeepSeek.Model == "" {
			c.DeepSeek.Model = "deepseek-chat"
		}
		if c.DeepSeek.TimeoutSeconds == 0 {
			c.DeepSeek.TimeoutSeconds = 30
		}
		if c.DeepSeek.TimeoutSeconds < 1 || c.DeepSeek.TimeoutSeconds > 300 {
			return Config{}, errors.New("deepseek.timeout_seconds must be between 1 and 300")
		}
		return c, nil
	default:
		return Config{}, fmt.Errorf("unsupported model provider %q", c.Provider)
	}
}
