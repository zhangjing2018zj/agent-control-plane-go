package modelconfig

import (
	"context"
	"strings"
	"testing"
)

func TestParseDeepSeekDefaults(t *testing.T) {
	config, err := Parse([]byte(`{
		"version": 1,
		"provider": "deepseek",
		"deepseek": {
			"api_key": "test-key"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.DeepSeek.BaseURL != "https://api.deepseek.com" {
		t.Fatalf("base URL = %q", config.DeepSeek.BaseURL)
	}
	if config.DeepSeek.Model != "deepseek-chat" {
		t.Fatalf("model = %q", config.DeepSeek.Model)
	}
	if config.DeepSeek.TimeoutSeconds != 30 {
		t.Fatalf("timeout = %d", config.DeepSeek.TimeoutSeconds)
	}
	if config.Agent.MaxSteps != 6 {
		t.Fatalf("agent max steps = %d", config.Agent.MaxSteps)
	}
	if config.Agent.TimeoutSeconds != 120 {
		t.Fatalf("agent timeout = %d", config.Agent.TimeoutSeconds)
	}
}

func TestParseRequiresDeepSeekKey(t *testing.T) {
	_, err := Parse([]byte(`{"provider":"deepseek","deepseek":{"model":"deepseek-chat"}}`))
	if err == nil || !strings.Contains(err.Error(), "api_key") {
		t.Fatalf("error = %v", err)
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, err := Parse([]byte(`{"provider":"simulated","unknown":true}`))
	if err == nil {
		t.Fatal("expected unknown field error")
	}
}

func TestParseRejectsInvalidTimeout(t *testing.T) {
	_, err := Parse([]byte(`{
		"provider":"deepseek",
		"deepseek":{"api_key":"key","timeout_seconds":0.5}
	}`))
	if err == nil {
		t.Fatal("expected invalid timeout error")
	}
}

func TestParseSimulated(t *testing.T) {
	config, err := Parse([]byte(`{"provider":"simulated"}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Provider != "simulated" || config.Version != 1 {
		t.Fatalf("config = %+v", config)
	}
}

type stubSource struct {
	config Config
	err    error
}

func (s stubSource) Load(context.Context) (Config, error) {
	return s.config, s.err
}

func TestSourceInterface(t *testing.T) {
	var source Source = stubSource{config: Config{Provider: "simulated", Version: 1}}
	config, err := source.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if config.Provider != "simulated" {
		t.Fatalf("provider = %q", config.Provider)
	}
}
