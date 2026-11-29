package configstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/eventbus"
)

type Redis struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Password     string `json:"password"`
	StreamPrefix string `json:"stream_prefix"`
}

func LoadRedis(path string) (Redis, error) {
	if strings.TrimSpace(path) == "" {
		return Redis{}, errors.New("Redis config path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Redis{}, fmt.Errorf("read Redis config: %w", err)
	}
	var config Redis
	if err := json.Unmarshal(data, &config); err != nil {
		return Redis{}, fmt.Errorf("decode Redis config: %w", err)
	}
	if config.Host == "" || config.Port <= 0 {
		return Redis{}, errors.New("Redis host and port are required")
	}
	return config, nil
}

func (r Redis) EventBusConfig() eventbus.Config {
	return eventbus.Config{
		Address:  fmt.Sprintf("%s:%d", r.Host, r.Port),
		Password: r.Password,
		Prefix:   r.StreamPrefix,
		MaxLen:   20000,
	}
}
