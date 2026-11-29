package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/modelconfig"
)

func TestLoadCatalogChoosesDeepSeekDefaults(t *testing.T) {
	catalog, err := loadCatalog("", "deepseek", "deepseek-reasoner")
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Models) != 1 {
		t.Fatalf("models = %d, want 1", len(catalog.Models))
	}
	if catalog.Models[0].Provider != "DeepSeek" {
		t.Fatalf("provider = %q", catalog.Models[0].Provider)
	}
	if catalog.Models[0].ID != "deepseek-reasoner" {
		t.Fatalf("model = %q", catalog.Models[0].ID)
	}
}

func TestLoadModelConfigFromLocalJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deepseek.json")
	writeTestConfig(t, path, `{
		"version": 1,
		"provider": "deepseek",
		"deepseek": {
			"base_url": "https://api.deepseek.com",
			"model": "deepseek-chat",
			"api_key": "local-file-key",
			"timeout_seconds": 45
		}
	}`)
	config, err := loadModelConfig(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Provider != "deepseek" || config.DeepSeek.APIKey != "local-file-key" {
		t.Fatalf("config = %+v", config)
	}
}

func TestBuildDeepSeekEngineFromLocalConfig(t *testing.T) {
	catalog, err := loadCatalog("", "deepseek", "")
	if err != nil {
		t.Fatal(err)
	}
	config := modelconfig.Config{
		Version:  1,
		Provider: "deepseek",
		DeepSeek: modelconfig.DeepSeekConfig{
			BaseURL:        "http://127.0.0.1:1",
			Model:          "deepseek-chat",
			APIKey:         "local-file-key",
			TimeoutSeconds: 15,
		},
	}
	engine, simulation, timeout, client, err := buildEngine(catalog, config)
	if err != nil {
		t.Fatal(err)
	}
	if engine == nil || client == nil || simulation || timeout.Seconds() != 15 {
		t.Fatalf("engine=%v client=%v simulation=%v timeout=%s", engine, client, simulation, timeout)
	}
	runner, registry, knowledgeEnabled, err := buildAgentRunner(client, config)
	if err != nil {
		t.Fatal(err)
	}
	if runner == nil || registry == nil || knowledgeEnabled {
		t.Fatalf("runner=%v registry=%v knowledgeEnabled=%v", runner, registry, knowledgeEnabled)
	}
}

func TestBuildSimulatedEngine(t *testing.T) {
	catalog, err := loadCatalog("", "simulated", "")
	if err != nil {
		t.Fatal(err)
	}
	engine, simulation, _, client, err := buildEngine(catalog, modelconfig.Default())
	if err != nil {
		t.Fatal(err)
	}
	if engine == nil || client != nil || !simulation {
		t.Fatal("expected simulated engine")
	}
}

func writeTestConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
