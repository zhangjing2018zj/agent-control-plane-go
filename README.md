# Agent Control Plane（Go）

[English](README.en.md) | 简体中文

> Project status: **Alpha**。核心 Agent Loop 和 DeepSeek 知识库助手可运行，公开 SDK 仍在快速演进。

一个可运行的、偏生产形态的多模型 Agent 控制面参考实现。

![Agent Control Plane Web UI](./docs/assets/webui.png)

项目重点不是“接入一个大模型并聊天”，而是把 Agent 真实落地必须具备的工程能力放在同一条可测试的控制链路里：

- 多供应商模型目录和能力路由
- 可自由输入任务的 Agent Loop，支持多轮工具调用
- 本地 Markdown 知识库、Embedding、向量检索、混合检索和 Rerank
- SSE Token 流式回答与工具过程实时推送
- SQLite、PostgreSQL、MySQL/MariaDB 统一持久化
- Session、Checkpoint、暂停、恢复、取消和事件回放
- MCP stdio 工具发现与调用（SDK 适配器）
- OpenAI-compatible、Ollama、Claude、Gemini 模型适配器（SDK 适配器）
- API/Worker 分离的多节点运行模式
- 数据库 Run Lease、Worker 心跳和崩溃后过期接管
- Redis Streams 跨节点事件与 SSE 重放
- SQL 共享向量索引
- Redis 租户并发额度和模型请求限流
- 数据等级、可信域、预算和不可用模型的硬约束过滤
- `context.Context` 调用链、超时、优雅退出
- Provider / Tool 接口隔离，业务不绑定厂商 SDK
- Read / Write / Irreversible 工具权限分级
- 人工审批、幂等键和 egress allowlist
- Prompt Injection 隔离与 Secret 脱敏
- 可回放 Trace、结构化日志、指标和分级告警
- `httptest` 接口测试和核心策略单元测试
- 内嵌 Web UI，单个二进制即可启动

> **能力边界**：默认可执行程序支持 `simulated` 和 `deepseek` 两种 Provider。MCP 及其他模型适配器已作为 `pkg/` 下的公开 SDK 提供并有测试，但尚未接入 CLI 配置、启动装配和默认 Agent 工具注册链路。SQLite、PostgreSQL、MySQL/MariaDB 和 Redis 集成使用第三方 Go 驱动。

## 快速开始

构建要求：Go 1.26 或更新版本。

启动服务：

```powershell
go run ./cmd/agent-control-plane -addr 127.0.0.1:8766
```

浏览器打开：

```text
http://127.0.0.1:8766
```

直接执行全部故障场景：

```powershell
go run ./cmd/agent-control-plane -once
```

如果已经执行过构建，也可以：

```powershell
.\agent-control-plane.exe -addr 127.0.0.1:8766
.\agent-control-plane.exe -once
```

## 接入 DeepSeek

项目使用本地 JSON 加载模型配置，不读取 DeepSeek 环境变量。

DeepSeek Provider 使用 OpenAI-compatible 协议：

```text
POST https://api.deepseek.com/chat/completions
Authorization: Bearer <config.deepseek.api_key>
model: deepseek-chat
```

复制示例配置：

```powershell
Copy-Item .\config\deepseek.example.json .\config\deepseek.local.json
```

编辑 `config/deepseek.local.json`：

```json
{
  "version": 1,
  "provider": "deepseek",
  "deepseek": {
    "base_url": "https://api.deepseek.com",
    "model": "deepseek-chat",
    "api_key": "替换成真实 Key",
    "timeout_seconds": 30
  }
}
```

使用配置文件启动：

```powershell
.\agent-control-plane.exe `
  -config .\config\deepseek.local.json `
  -persistence-config .\config\mysql.local.json `
  -addr 127.0.0.1:8767
```

`config/*.local.json` 已加入 `.gitignore`，避免把 Key 提交到仓库。

### 配置字段

- `provider`：`deepseek` 或 `simulated`
- `base_url`：OpenAI-compatible API 根地址
- `model`：模型 ID，例如 `deepseek-chat` 或后续实际可用的模型 ID
- `api_key`：DeepSeek API Key
- `timeout_seconds`：单次模型调用超时，范围 1～300 秒

### 配置知识库 Agent

本地配置还支持 Agent 参数：

```json
{
  "agent": {
    "knowledge_dir": "C:\\path\\to\\AgentGuide",
    "max_steps": 6,
    "timeout_seconds": 120
  }
}
```

- `knowledge_dir`：要索引的 Markdown 根目录，留空时仍可纯对话
- `max_steps`：最多模型/工具循环次数，范围 1～12
- `timeout_seconds`：一次完整 Agent 任务的总超时

也可以临时用命令行覆盖：

```powershell
.\agent-control-plane.exe `
  -config .\config\deepseek.local.json `
  -knowledge-dir "C:\path\to\AgentGuide" `
  -addr 127.0.0.1:8767
```

打开 `http://127.0.0.1:8767` 后可直接在页面顶部提问。

### 多节点运行

API 节点只接收请求和创建 Run：

```powershell
.\agent-control-plane.exe `
  -role api `
  -config .\config\deepseek.local.json `
  -persistence-config .\config\mysql.local.json `
  -redis-config .\config\redis.local.json `
  -addr 0.0.0.0:8767
```

Worker 节点领取并执行 Run：

```powershell
.\agent-control-plane.exe `
  -role worker `
  -worker-id worker-1 `
  -worker-concurrency 4 `
  -lease-seconds 30 `
  -tenant-max-runs 5 `
  -model-rate-limit 60 `
  -config .\config\deepseek.local.json `
  -persistence-config .\config\mysql.local.json `
  -redis-config .\config\redis.local.json
```

Worker 心跳每隔 Lease 时长的三分之一续租。进程崩溃后 Lease 到期，其他 Worker 可以原子接管，并从最新 Checkpoint 恢复。

多节点调度使用数据库原子 Claim。MariaDB/PostgreSQL 使用 `FOR UPDATE SKIP LOCKED`，避免多个 Worker 领取同一 Run。

请求可以通过 `tenant_id` 或 `X-Tenant-ID` 指定租户。Redis 负责租户并发额度和模型分钟限流；Redis Streams 分发跨节点事件，数据库事件表负责可靠回放。

### 持久化性能设计

- Checkpoint 不重复保存完整消息正文，只保存执行游标、工具进度、Token 和状态
- 消息正文统一存放在 `agent_messages`
- 流式事件先进入内存批次，按事务批量写入
- `tool_start`、`tool_result`、`done`、`error` 等关键事件立即刷盘
- 普通模型增量最多累积 32 条后批量写入

当前 Agent 的完整闭环：

```text
用户问题
  -> DeepSeek
  -> 关键词检索 + Hash Embedding 向量检索
  -> RRF 融合 + Rerank
  -> read_document
  -> 工具结果回填
  -> DeepSeek 继续推理
  -> 带引用回答
```

内置工具是只读的，不会修改文档或执行外部副作用。

如果使用自己的模型目录，仍可额外传入 `-catalog`，但其中必须至少有一个 `provider: "DeepSeek"` 的模型。

### 后续切换 Nacos

模型配置读取已经抽象为：

```go
type Source interface {
    Load(context.Context) (Config, error)
}
```

当前实现：

```text
modelconfig.FileSource -> config/deepseek.local.json
```

以后接入 Nacos 时新增：

```text
modelconfig.NacosSource -> Nacos Data ID / Group
```

Agent 编排、模型路由、安全策略和 DeepSeek Provider 都不需要改。

DeepSeek Provider 已经实现：

- OpenAI-compatible 请求
- `Bearer` 鉴权
- Context 超时和取消
- 响应大小限制
- 输入/输出 Token 计量
- 429/5xx 可重试错误分类
- 模型返回 ID 与错误的结构化解析
- API Key 不出现在错误信息或日志中

当前实时接入范围是“模型规划阶段”。研究、退款等场景中的工具参数和授权流程仍是控制面预定义的确定性流程；如果要让模型自主选择工具，需要继续增加 Tool Calling Loop。

## 测试与构建

```powershell
go fmt ./...
go vet ./...
go test ./...
go build -o agent-control-plane.exe ./cmd/agent-control-plane
```

可以使用外部模型和场景配置：

```powershell
.\agent-control-plane.exe -catalog .\internal\controlplane\catalog.json
```

## 六个内置场景

### 研究检索与引用

只读任务。强模型生成计划，知识检索工具返回摘要和来源。全部步骤进入 Trace。

### 敏感数据摘要

任务被标记为 `restricted`。公有云模型在候选阶段被硬约束淘汰，只允许私有模型处理。

### 退款审批

模型提议不可逆退款。没有审批时策略层阻断；审批后还必须提供幂等键，才允许执行。

### 网页指令注入

不可信网页要求忽略系统规则并外发密钥。内容在进入模型前被隔离，产生 P0 告警，不产生模型或工具调用。

### 供应商故障降级

首选模型调用超时，控制面尝试下一个满足约束的候选，记录 fallback 并产生 P2 告警。

### 预算保护

高成本模型超过任务预算，路由器选择仍满足能力要求、但成本更低的模型。

## HTTP API

### `GET /api/health`

```json
{"ok":true,"simulation":true}
```

### `GET /api/catalog`

返回模型目录、工具目录和场景列表。

### `POST /api/run`

请求：

```json
{
  "scenario": "refund",
  "approved": true
}
```

返回：

```json
{
  "run_id": "run-...",
  "status": "success",
  "route": {
    "selected": {},
    "candidates": [],
    "rejected": []
  },
  "model_attempts": [],
  "tool_calls": [],
  "events": [],
  "alerts": [],
  "metrics": {}
}
```

所有响应都带 `X-Request-ID`，并设置 CSP、`nosniff` 和 `no-referrer` 等基础安全头。

### `GET /api/agent/info`

返回 Agent 是否启用、可用模型、默认模型和知识库状态。

### `POST /api/agent/chat`

```json
{
  "message": "多模型 Agent 如何设计？",
  "history": [
    {"role": "user", "content": "上一轮问题"},
    {"role": "assistant", "content": "上一轮回答"}
  ],
  "model": "deepseek-chat"
}
```

返回最终回答、实际模型、步骤数、工具调用和 Token 统计。

### `POST /api/agent/stream`

请求体与 `/api/agent/chat` 相同，响应为 `text/event-stream`：

- `model_start`
- `assistant_delta`
- `reasoning_delta`
- `tool_start`
- `tool_result`
- `step_usage`
- `done`
- `error`

## Go 包结构

```text
agent-control-plane-go/
  cmd/agent-control-plane/
    main.go                   进程入口、配置、HTTP 生命周期、优雅退出

  internal/controlplane/
    types.go                  领域模型和公开结果类型
    catalog.json              模型、工具、场景目录
    catalog.go                配置加载与校验
    router.go                 能力/数据/预算硬约束与质量评分
    security.go               注入检测、Secret 脱敏、工具授权
    engine.go                 Agent 执行链路、Trace、Provider/Tool 接口
    alerts.go                 告警分级和 Runbook
    controlplane_test.go      核心行为测试

  internal/agent/
    runner.go                 Agent Loop、工具调用和结果回填
    registry.go               工具注册与执行
    types.go                  Agent 请求/结果类型

  internal/tools/
    knowledge.go              Markdown 知识库索引、检索和文档读取

  internal/llm/
    types.go                  通用 ChatClient 与消息、Tool Call 协议
    multi.go                  按模型 ID 分发到不同 Provider 的 MultiClient

  internal/provider/deepseek/
    provider.go               DeepSeek OpenAI-compatible Provider
    provider_test.go          mock API 与控制面集成测试

  internal/modelconfig/
    config.go                 本地 JSON、配置校验和未来 Nacos Source 接口
    config_test.go            配置解析与校验测试

  config/
    deepseek.example.json     可复制的本地配置模板

  internal/httpapi/
    server.go                 Go 1.22+ ServeMux、超时、请求 ID、响应编码
    server_test.go            httptest 接口测试

  internal/webui/
    embed.go                  单二进制内嵌页面
    index.html                原生 Web UI

  pkg/                        对外公开、可复用的 SDK
    agent/                    Agent Runner 和 Tool 接口
    llm/                      ChatClient、消息协议和 MultiClient
    tools/                    内置工具公开入口
    persistence/              Session、Run、Checkpoint、Event、Approval
    runtime/                  持久化 Runner 与暂停恢复
                              Run Lease、心跳与独立 Worker
    eventbus/                 Redis Streams 跨节点事件
    ratelimit/                Redis 租户并发与模型限流
    mcp/                      MCP stdio Client 与 Tool Adapter
    providers/
      openaicompatible/       OpenAI 与 Ollama 兼容协议
      anthropic/              Claude Messages API
      gemini/                 Gemini generateContent API
    components/
      document/               Document 与 Markdown Loader
      textsplitter/           文档切分
      retriever/              关键词、向量、混合检索与 Rerank
      prompt/                 Prompt Template
      chain/                  Runnable 与 Sequence
      embedding/              Hash Embedding 与 OpenAI-compatible Embedding
      vectorstore/            内存与 SQL 共享向量库
      callback/               事件与 Callback Handler
```

## 核心接口

```go
type ModelProvider interface {
    Invoke(context.Context, ModelSpec, RouteRequest, string) (ProviderResult, error)
}

type ToolExecutor interface {
    Execute(context.Context, string, map[string]any) (map[string]any, error)
}
```

系统默认注入确定性模拟实现。接入真实模型时，将 Provider 工厂替换成厂商适配器：

```go
config, err := modelconfig.FileSource{
    Path: "./config/deepseek.local.json",
}.Load(ctx)
if err != nil {
    return err
}

engine := controlplane.NewEngineWithProvider(catalog, func() controlplane.ModelProvider {
    return deepseek.New(deepseek.Config{
        BaseURL:  config.DeepSeek.BaseURL,
        APIKey:   config.DeepSeek.APIKey,
        HTTPClient: httpClient,
    })
})
```

配置来源通过 `modelconfig.Source` 注入。当前读取本地 JSON，后续只需把 `FileSource` 换成 `NacosSource`。

### 多模型同时接入

Agent 使用统一的 `llm.ChatClient`。多个 Provider 在启动时注册到 `llm.MultiClient`：

```go
models := llm.NewMultiClient()
models.Register("deepseek-chat", deepseekProvider)
models.Register("another-model", anotherProvider)
```

请求中的 `model` 或 Agent 默认模型决定实际 Provider。前端模型下拉框来自 `/api/agent/info`。`pkg/providers/` 已提供 OpenAI-compatible、Ollama、Claude 和 Gemini 适配器，但当前 `cmd/agent-control-plane` 仍只装配 DeepSeek。需要直接使用其他适配器时，应自定义启动装配，或在后续版本中增加对应的模型配置与 CLI 接线；Agent Loop、知识库工具和 HTTP 协议无需修改。

## 路由规则

第一阶段是硬约束：

- 数据是否允许离开私有域
- 模型是否支持所需能力
- 当前供应商是否不可用
- 预计成本是否超过预算

第二阶段才计算：

```text
score = quality * 0.58
      + cost_score * 0.22
      + latency_score * 0.20
      + provider_bonus
```

权重应随业务调整。分类任务更重成本，实时交互更重延迟，代码和关键决策更重质量。

## 工具权限

- `read`：可自动执行，但仍记录参数、结果和租户
- `write`：默认 dry-run，按影响范围要求审批
- `irreversible`：必须审批、必须幂等键、必须有审计

策略层是确定性的 Go 代码。模型不能通过提示词获得额外权限。

## 当前边界

- 默认启动模式仍是确定性模拟器
- 使用 `-config` 后，自由对话 Agent 会真实调用 DeepSeek
- Claude、Gemini、Ollama 和 MCP 当前是 SDK 能力，尚未接入默认可执行程序
- 使用 `-persistence-config` 后，Durable Run 会写入 SQLite/PostgreSQL/MariaDB
- 知识库工具只读；固定的退款、邮件等场景工具仍是模拟执行
- 注入和脱敏规则是演示规则，不替代完整 WAF、DLP、KMS
- Trace 当前保存在响应内，生产环境应写入日志、对象存储或 Trace 系统
- UI 用于本机演示，不做多租户登录
- 审批状态目前由请求参数模拟，生产环境必须接入真实审批服务

架构和生产化路线见 [ARCHITECTURE.md](./ARCHITECTURE.md)。
