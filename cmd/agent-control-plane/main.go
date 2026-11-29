// Command agent-control-plane 是多模型 Agent 控制面的进程入口。
//
// 职责：解析 flag、加载模型/持久化配置、组装 Engine / Agent / DurableRunner，
// 然后启动 HTTP 或一次性跑完场景。业务策略不写在本文件。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/configstore"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/controlplane"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/httpapi"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/modelconfig"
	deepseekprovider "github.com/zhangjing2018zj/agent-control-plane-go/internal/provider/deepseek"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/tools"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/vectorstore"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/eventbus"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/ratelimit"
	durableruntime "github.com/zhangjing2018zj/agent-control-plane-go/pkg/runtime"
)

// cliConfig 汇总进程启动参数；由 parseFlags 填充。
type cliConfig struct {
	addr                  string
	catalogPath           string
	configPath            string
	knowledgeDir          string
	persistenceConfigPath string
	redisConfigPath       string
	role                  string
	workerID              string
	leaseSeconds          int
	workerConcurrency     int
	workerPollMS          int
	tenantMaxRuns         int
	modelRateLimit        int
	modelRateWindow       int
	once                  bool
	asJSON                bool
}

func main() {
	cfg := parseFlags()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	if err := run(cfg, logger); err != nil {
		logger.Error("agent control plane stopped", "error", err)
		os.Exit(1)
	}
}

// parseFlags 定义并解析全部 CLI 参数。
func parseFlags() cliConfig {
	cfg := cliConfig{}
	flag.StringVar(&cfg.addr, "addr", "127.0.0.1:8766", "HTTP 监听地址")
	flag.StringVar(&cfg.catalogPath, "catalog", "", "可选的外部模型目录 JSON 路径")
	flag.StringVar(&cfg.configPath, "config", "", "本地模型配置 JSON；为空则使用模拟 Provider")
	flag.StringVar(&cfg.knowledgeDir, "knowledge-dir", "", "可选，覆盖配置中的 Markdown 知识库目录")
	flag.StringVar(&cfg.persistenceConfigPath, "persistence-config", "", "可选，SQLite/PostgreSQL/MariaDB 持久化配置 JSON")
	flag.StringVar(&cfg.redisConfigPath, "redis-config", "", "可选，Redis Streams 配置 JSON")
	flag.StringVar(&cfg.role, "role", "all", "进程角色：all、api 或 worker")
	flag.StringVar(&cfg.workerID, "worker-id", "", "持久化 Worker 身份")
	flag.IntVar(&cfg.leaseSeconds, "lease-seconds", 30, "Run Lease 时长")
	flag.IntVar(&cfg.workerConcurrency, "worker-concurrency", 4, "Worker 并发数")
	flag.IntVar(&cfg.workerPollMS, "worker-poll-ms", 1000, "Worker 轮询间隔毫秒")
	flag.IntVar(&cfg.tenantMaxRuns, "tenant-max-runs", 5, "单租户最大并发 Run")
	flag.IntVar(&cfg.modelRateLimit, "model-rate-limit", 60, "单租户单模型每分钟请求上限")
	flag.IntVar(&cfg.modelRateWindow, "model-rate-window-seconds", 60, "模型限流窗口秒数")
	flag.BoolVar(&cfg.once, "once", false, "跑完全部内置场景后退出")
	flag.BoolVar(&cfg.asJSON, "json", false, "与 -once 联用时以 JSON 输出结果")
	flag.Parse()
	return cfg
}

// run 按顺序装配核心组件，再按 role / -once 进入对应运行模式。
//
// 装配链路：模型配置 → Catalog/Engine/Agent → 可选 Durable 持久化 → 可选 Redis → 运行。
func run(cfg cliConfig, logger *slog.Logger) error {
	if cfg.role != "all" && cfg.role != "api" && cfg.role != "worker" {
		return fmt.Errorf("invalid process role %q", cfg.role)
	}

	core, err := setupCore(cfg)
	if err != nil {
		return err
	}

	durable, err := setupDurable(cfg, core, logger)
	if err != nil {
		return err
	}
	if durable.store != nil {
		defer durable.store.Close()
	}

	redis, err := setupRedis(cfg, durable.runner, logger)
	if err != nil {
		return err
	}
	if redis.bus != nil {
		defer redis.bus.Close()
	}
	if redis.limiter != nil {
		defer redis.limiter.Close()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	worker := maybeNewWorker(cfg, durable, logger)

	// worker 角色：只消费持久化队列，不启 HTTP。
	if cfg.role == "worker" {
		if worker == nil {
			return errors.New("worker role requires -persistence-config and a real model provider")
		}
		logger.Info("durable worker started", "worker_id", durable.runner.WorkerID())
		return worker.Run(ctx)
	}

	// CLI 演示模式：不启 HTTP，直接执行目录中的全部故障/策略场景。
	if cfg.once {
		return runOnce(core.engine, cfg.asJSON)
	}

	// all / api：启 HTTP；all 角色下顺带拉起同进程 Worker。
	return serveHTTP(ctx, cfg, core, durable, redis.bus, worker, logger)
}

// runtimeCore 是无状态控制面所需的最小运行时：引擎、Agent、模型配置。
type runtimeCore struct {
	modelConfig      modelconfig.Config
	engine           *controlplane.Engine
	simulation       bool
	runTimeout       time.Duration
	chatClient       llm.ChatClient
	agentRunner      *agent.Runner
	toolRegistry     *agent.Registry
	knowledgeEnabled bool
}

// setupCore 加载模型配置与目录，组装 Engine 与 Agent Runner。
func setupCore(cfg cliConfig) (runtimeCore, error) {
	modelConfig, err := loadModelConfig(context.Background(), cfg.configPath)
	if err != nil {
		return runtimeCore{}, fmt.Errorf("load model config: %w", err)
	}
	if cfg.knowledgeDir != "" {
		modelConfig.Agent.KnowledgeDir = cfg.knowledgeDir
	}

	catalog, err := loadCatalog(cfg.catalogPath, modelConfig.Provider, modelConfig.DeepSeek.Model)
	if err != nil {
		return runtimeCore{}, fmt.Errorf("load catalog: %w", err)
	}

	engine, simulation, runTimeout, chatClient, err := buildEngine(catalog, modelConfig)
	if err != nil {
		return runtimeCore{}, fmt.Errorf("configure model provider: %w", err)
	}

	agentRunner, toolRegistry, knowledgeEnabled, err := buildAgentRunner(chatClient, modelConfig)
	if err != nil {
		return runtimeCore{}, fmt.Errorf("configure agent: %w", err)
	}

	return runtimeCore{
		modelConfig:      modelConfig,
		engine:           engine,
		simulation:       simulation,
		runTimeout:       runTimeout,
		chatClient:       chatClient,
		agentRunner:      agentRunner,
		toolRegistry:     toolRegistry,
		knowledgeEnabled: knowledgeEnabled,
	}, nil
}

// durableRuntime 封装可选的 Session/Checkpoint 持久化层。
type durableRuntime struct {
	runner *durableruntime.DurableRunner
	store  persistence.Store
	// Agent 可能因共享向量库被重建，故把最终引用带回。
	agentRunner      *agent.Runner
	toolRegistry     *agent.Registry
	knowledgeEnabled bool
}

// setupDurable 在提供 -persistence-config 时启用 DurableRunner。
// 需要真实模型 Provider；若配置了知识库目录，则改用 SQL 共享向量库并重建 Agent。
func setupDurable(cfg cliConfig, core runtimeCore, logger *slog.Logger) (durableRuntime, error) {
	out := durableRuntime{
		agentRunner:      core.agentRunner,
		toolRegistry:     core.toolRegistry,
		knowledgeEnabled: core.knowledgeEnabled,
	}
	if cfg.persistenceConfigPath == "" {
		return out, nil
	}
	if core.chatClient == nil {
		return out, errors.New("persistence requires a real model provider")
	}

	dbConfig, err := configstore.LoadDatabase(cfg.persistenceConfigPath)
	if err != nil {
		return out, fmt.Errorf("load persistence config: %w", err)
	}
	persistenceConfig, err := dbConfig.PersistenceConfig()
	if err != nil {
		return out, fmt.Errorf("configure persistence: %w", err)
	}

	store, err := persistence.Open(context.Background(), persistenceConfig)
	if err != nil {
		return out, fmt.Errorf("open persistence: %w", err)
	}
	if err := store.Migrate(context.Background()); err != nil {
		_ = store.Close()
		return out, fmt.Errorf("migrate persistence: %w", err)
	}
	out.store = store

	// 知识库与 Durable 共用同一 SQL 后端时，把向量检索接到共享表。
	if core.modelConfig.Agent.KnowledgeDir != "" {
		sharedVectors := vectorstore.NewSQLStore(store.DB(), dbConfig.Driver, "agentguide")
		if err := sharedVectors.Migrate(context.Background()); err != nil {
			_ = store.Close()
			out.store = nil
			return out, fmt.Errorf("migrate shared vector store: %w", err)
		}
		knowledge, err := tools.NewKnowledgeBaseWithVectorStore(
			context.Background(), core.modelConfig.Agent.KnowledgeDir, sharedVectors,
		)
		if err != nil {
			_ = store.Close()
			out.store = nil
			return out, fmt.Errorf("configure shared knowledge vector store: %w", err)
		}
		out.toolRegistry = agent.NewRegistry(knowledge.Tools()...)
		out.agentRunner = agent.NewRunner(
			core.chatClient, out.toolRegistry, core.modelConfig.DeepSeek.Model, core.modelConfig.Agent.MaxSteps,
		)
		out.knowledgeEnabled = true
		logger.Info("shared SQL vector store enabled")
	}

	out.runner = durableruntime.NewDurableRunner(
		core.chatClient, out.toolRegistry, store, core.modelConfig.Agent.MaxSteps,
	)
	out.runner.SetWorkerIdentity(cfg.workerID, time.Duration(cfg.leaseSeconds)*time.Second)
	logger.Info("durable agent persistence enabled", "driver", persistenceConfig.Driver)
	return out, nil
}

// redisRuntime 封装可选的事件总线与限流器。
type redisRuntime struct {
	bus     *eventbus.RedisStreams
	limiter *ratelimit.RedisLimiter
}

// setupRedis 连接 Redis Streams，并在 Durable 模式下挂上事件总线与租户/模型限流。
func setupRedis(cfg cliConfig, durable *durableruntime.DurableRunner, logger *slog.Logger) (redisRuntime, error) {
	var out redisRuntime
	if cfg.redisConfigPath == "" {
		return out, nil
	}

	redisConfig, err := configstore.LoadRedis(cfg.redisConfigPath)
	if err != nil {
		return out, fmt.Errorf("load Redis config: %w", err)
	}

	bus, err := eventbus.NewRedisStreams(redisConfig.EventBusConfig())
	if err != nil {
		return out, fmt.Errorf("connect Redis: %w", err)
	}
	out.bus = bus
	if durable != nil {
		durable.SetEventBus(bus)
	}

	limiter, err := ratelimit.NewRedisLimiter(
		redisConfig.EventBusConfig().Address,
		redisConfig.Password,
		redisConfig.StreamPrefix+"limit:",
	)
	if err != nil {
		_ = bus.Close()
		out.bus = nil
		return out, fmt.Errorf("connect Redis limiter: %w", err)
	}
	out.limiter = limiter
	if durable != nil {
		durable.SetRateLimiter(
			limiter, cfg.tenantMaxRuns, cfg.modelRateLimit,
			time.Duration(cfg.modelRateWindow)*time.Second,
		)
	}

	logger.Info("Redis Streams event bus enabled")
	return out, nil
}

// maybeNewWorker 在 all/worker 角色且已启用 Durable 时创建后台 Worker。
func maybeNewWorker(cfg cliConfig, durable durableRuntime, logger *slog.Logger) *durableruntime.Worker {
	if (cfg.role != "all" && cfg.role != "worker") || durable.runner == nil {
		return nil
	}
	return durableruntime.NewWorker(
		durable.runner, durable.store,
		durableruntime.WorkerConfig{
			Concurrency:  cfg.workerConcurrency,
			PollInterval: time.Duration(cfg.workerPollMS) * time.Millisecond,
		},
		logger,
	)
}

// serveHTTP 启动 HTTP API；all 角色下同进程后台跑 Worker，并在信号到达时优雅关闭。
func serveHTTP(
	ctx context.Context,
	cfg cliConfig,
	core runtimeCore,
	durable durableRuntime,
	redisBus *eventbus.RedisStreams,
	worker *durableruntime.Worker,
	logger *slog.Logger,
) error {
	server := newHTTPServer(cfg, core, durable, redisBus, logger)

	if worker != nil {
		go func() {
			if err := worker.Run(ctx); err != nil {
				logger.Error("durable worker stopped", "error", err)
			}
		}()
	}

	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("agent control plane listening", "addr", "http://"+cfg.addr)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		return nil
	case err := <-serverErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}
}

// newHTTPServer 组装控制面 HTTP 服务；WriteTimeout 需覆盖场景跑批与 Agent 多轮/流式上限。
func newHTTPServer(
	cfg cliConfig,
	core runtimeCore,
	durable durableRuntime,
	redisBus *eventbus.RedisStreams,
	logger *slog.Logger,
) *http.Server {
	agentTimeout := time.Duration(core.modelConfig.Agent.TimeoutSeconds) * time.Second
	return &http.Server{
		Addr: cfg.addr,
		Handler: httpapi.NewWithOptions(core.engine, logger, httpapi.Options{
			Simulation:       core.simulation,
			RunTimeout:       core.runTimeout,
			Agent:            durable.agentRunner,
			AgentModel:       core.modelConfig.DeepSeek.Model,
			AgentModels:      []string{core.modelConfig.DeepSeek.Model},
			KnowledgeEnabled: durable.knowledgeEnabled,
			AgentTimeout:     agentTimeout,
			Durable:          durable.runner,
			RunInline:        durable.runner == nil,
			EventBus:         redisBus,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      max(core.runTimeout, agentTimeout) + 10*time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// loadCatalog 按 Provider 选择内置目录，或从外部 JSON 加载。
func loadCatalog(path, providerName, deepseekModel string) (controlplane.Catalog, error) {
	var (
		catalog controlplane.Catalog
		err     error
	)
	switch {
	case providerName == "deepseek" && path == "":
		catalog, err = controlplane.DeepSeekCatalog()
	case path == "":
		catalog, err = controlplane.DefaultCatalog()
	default:
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return controlplane.Catalog{}, fmt.Errorf("read catalog %q: %w", path, readErr)
		}
		catalog, err = controlplane.LoadCatalog(data)
	}
	if err != nil {
		return controlplane.Catalog{}, err
	}
	if providerName == "deepseek" {
		found := false
		for index := range catalog.Models {
			if catalog.Models[index].Provider == "DeepSeek" {
				if strings.TrimSpace(deepseekModel) != "" {
					catalog.Models[index].ID = strings.TrimSpace(deepseekModel)
				}
				found = true
				break
			}
		}
		if !found {
			return controlplane.Catalog{}, errors.New("catalog contains no model with provider DeepSeek")
		}
	}
	return catalog, nil
}

// buildEngine 组装控制面引擎与可选 ChatClient；bool 表示是否模拟模式。
func buildEngine(
	catalog controlplane.Catalog,
	config modelconfig.Config,
) (*controlplane.Engine, bool, time.Duration, llm.ChatClient, error) {
	switch config.Provider {
	case "simulated":
		return controlplane.NewEngine(catalog), true, 10 * time.Second, nil, nil
	case "deepseek":
		timeout := time.Duration(config.DeepSeek.TimeoutSeconds) * time.Second
		provider, err := deepseekprovider.New(deepseekprovider.Config{
			APIKey:  config.DeepSeek.APIKey,
			BaseURL: config.DeepSeek.BaseURL,
			HTTPClient: &http.Client{
				Timeout: timeout,
			},
		})
		if err != nil {
			return nil, false, 0, nil, err
		}
		engine := controlplane.NewEngineWithProvider(catalog, func() controlplane.ModelProvider {
			return provider
		})
		models := llm.NewMultiClient()
		if err := models.Register(config.DeepSeek.Model, provider); err != nil {
			return nil, false, 0, nil, err
		}
		return engine, false, timeout, models, nil
	default:
		return nil, false, 0, nil, fmt.Errorf("unsupported provider %q", config.Provider)
	}
}

// buildAgentRunner 装配工具注册表与 Agent Runner；Registry 同时供 DurableRunner 复用。
func buildAgentRunner(
	client llm.ChatClient,
	config modelconfig.Config,
) (*agent.Runner, *agent.Registry, bool, error) {
	if client == nil {
		return nil, nil, false, nil
	}
	registry := agent.NewRegistry()
	knowledgeEnabled := false
	if config.Agent.KnowledgeDir != "" {
		knowledge, err := tools.NewKnowledgeBase(config.Agent.KnowledgeDir)
		if err != nil {
			return nil, nil, false, err
		}
		registry = agent.NewRegistry(knowledge.Tools()...)
		knowledgeEnabled = true
	}
	runner := agent.NewRunner(client, registry, config.DeepSeek.Model, config.Agent.MaxSteps)
	return runner, registry, knowledgeEnabled, nil
}

// loadModelConfig 未传 -config 时回落到模拟配置。
func loadModelConfig(ctx context.Context, path string) (modelconfig.Config, error) {
	if path == "" {
		return modelconfig.Default(), nil
	}
	var source modelconfig.Source = modelconfig.FileSource{Path: path}
	return source.Load(ctx)
}

// runOnce 顺序执行目录中全部场景；refund 默认带审批标记。
func runOnce(engine *controlplane.Engine, asJSON bool) error {
	scenarios := engine.Catalog().Scenarios
	results := make(map[string]controlplane.RunResult, len(scenarios))
	for _, scenario := range scenarios {
		approved := scenario.Key == "refund"
		result, err := engine.Run(context.Background(), scenario.Key, approved)
		if err != nil {
			return err
		}
		results[scenario.Key] = result
	}
	if asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(results)
	}

	fmt.Println("Agent Control Plane scenario summary")
	fmt.Println("------------------------------------------------------------------------------")
	for _, scenario := range scenarios {
		result := results[scenario.Key]
		alertCodes := "none"
		if len(result.Alerts) > 0 {
			alertCodes = ""
			for index, alert := range result.Alerts {
				if index > 0 {
					alertCodes += ", "
				}
				alertCodes += alert.Code
			}
		}
		fmt.Printf("%-18s status=%-14s alerts=%s\n", scenario.Key, result.Status, alertCodes)
	}
	return nil
}
