# Go 生产架构说明

## 1. 系统目标

这个控制面解决五个问题：

- Agent 能在真实工具环境中执行任务
- 多厂商模型可以替换、路由和降级
- 敏感操作由确定性策略授权
- 错误可以定位，运行可以回放
- 质量、成本、延迟和安全可以持续观测

核心原则：

> 模型负责理解和建议，Go 控制面负责流程与授权，工具执行器负责落地，Trace 和评测负责证明结果。

## 2. 分层

```text
接入层
  Web / API / IM / Webhook / CLI
        |
控制平面
  模型目录 / 场景配置 / 租户 / 预算 / 数据等级 / 版本
        |
执行平面
  context.Context
    -> 输入检查
    -> 模型路由
    -> Provider 调用
    -> fallback
    -> 工具授权
    -> Tool 执行
    -> 审计
        |
基础设施
  HTTP Server / PostgreSQL / Redis / Queue / Object Storage
  Logs / Metrics / Trace / Alert
```

当前 MVP 将控制面、执行面和 UI 放在一个 Go 二进制中。生产扩展时仍应保持接口分层，而不是把所有逻辑塞进 Handler。

## 3. Go 包职责

### `controlplane`

纯领域和编排层，不依赖 HTTP：

- 模型、工具、场景类型
- 路由策略
- 安全策略
- Agent Run
- Trace 和告警

这一层应可以被 HTTP、消息队列、定时任务或 CLI 复用。

### `httpapi`

只负责协议边界：

- JSON 解码
- 请求大小限制
- 请求 ID
- HTTP 状态码
- 安全响应头
- 调用超时

业务规则不写在 Handler 中。

### `webui`

通过 `//go:embed` 将前端打进二进制，避免单独部署静态资源。

### `cmd/agent-control-plane`

进程生命周期：

- Flag 解析
- Catalog 加载
- Logger 初始化
- HTTP Server 配置
- Signal 监听
- Graceful Shutdown

## 4. 请求生命周期

```text
POST /api/run
  -> 1 MiB body limit
  -> strict JSON decode
  -> request ID
  -> 10s context timeout
  -> Engine.Run
  -> write JSON
  -> structured access log
```

```text
POST /api/agent/chat
  -> request and history validation
  -> model allowlist
  -> Agent timeout
  -> Agent Runner
  -> multi-step tool loop
  -> final answer, tool trace and token usage
```

`context.Context` 从 HTTP 请求贯穿 Provider 和 Tool。真实接入时，数据库、HTTP Client 和队列操作必须继续传递同一个 Context。

## 5. Provider 抽象

Provider 接口只负责供应商协议与返回格式：

```go
type ModelProvider interface {
    Invoke(context.Context, ModelSpec, RouteRequest, string) (ProviderResult, error)
}
```

路由和预算不在 Provider 内实现。Provider 不应感知整个应用有哪些备用模型。

每个 Run 使用独立 Provider 实例：

- 避免请求间计数、连接、重试状态互相污染
- 方便绑定一次 Run 的 Trace
- 便于注入 mock 和故障

生产环境中 Provider 还应增加：

- 请求 ID
- 供应商 Rate Limit
- 指数退避和 jitter
- 熔断
- 结构化输出校验
- 模型版本固定
- 响应内容安全
- 成本采集

### DeepSeek 接入

DeepSeek Provider 使用 OpenAI-compatible 协议，因此不引入第三方 SDK：

```text
Control Plane
  -> ModelProvider
  -> DeepSeek Provider
  -> POST /chat/completions
  -> usage / model / choices
```

模型 ID、Base URL、API Key 和超时通过 `modelconfig.Source` 注入。Provider 不参与路由，也不读取配置文件。

### 配置源抽象

```go
type Source interface {
    Load(context.Context) (Config, error)
}
```

当前实现是 `FileSource`，读取本地 JSON。Nacos 接入应新增 `NacosSource`，不要修改 Agent 编排和 Provider：

```text
Nacos Data ID / Group
  -> NacosSource.Load
  -> modelconfig.Config
  -> DeepSeek Provider Config
```

本地配置文件包含 API Key，因此：

- `config/*.local.json` 必须加入 `.gitignore`
- 普通日志不得输出完整 Config
- Nacos 场景应使用命名空间、最小读取权限和审计
- 密钥后续可继续升级为 KMS 或 Vault 引用

### 通用 ChatClient

控制面场景使用 `ModelProvider`，自由 Agent 使用通用 Chat 协议：

```go
type ChatClient interface {
    Chat(context.Context, ChatRequest) (ChatResponse, error)
}
```

消息协议支持：

- system / user / assistant / tool 消息
- Tool Definition
- 模型返回的 Tool Call
- Tool Call ID 与工具结果回填
- Prompt / Completion Token

### 多模型分发

`llm.MultiClient` 按逻辑模型 ID 分发：

```text
request.model
  -> MultiClient
  -> DeepSeek ChatClient
  -> Another Provider ChatClient
```

Provider 在启动时注册，之后只读；多个请求可以并发使用不同模型。Agent Loop、知识库工具和 HTTP 协议不感知厂商差异。

### Agent Loop

```text
system prompt
  -> user message
  -> Chat
  -> tool_calls?
       no  -> final answer
       yes -> execute tools
           -> append tool messages
           -> Chat again
  -> max steps guard
```

当前 Runner 的关键限制：

- 最大模型/工具循环步数
- 工具参数必须是合法 JSON
- 单个工具结果最大 24 KiB
- 工具错误回填给模型，允许模型恢复
- 只接受 user / assistant 历史，系统提示由服务端注入
- 所有工具调用必须注册后才可执行

## 6. 工具抽象

```go
type ToolExecutor interface {
    Execute(context.Context, string, map[string]any) (map[string]any, error)
}
```

Executor 只负责执行。权限、审批和幂等策略必须由控制面判断。

知识库 Agent 当前注册两个只读工具：

- `search_agentguide`
- `read_document`

知识库在启动时建立 Markdown 索引，搜索采用关键词、中文二元词组、标题和正文加权。`read_document` 只能读取已索引路径，不能通过 `..` 越出知识库根目录。

生产工具网关建议：

- 按工具名注册强类型 Handler，而不是无限 `switch`
- JSON Schema 校验
- 用户委托身份
- 短期凭证
- Sandbox
- 域名/路径 allowlist
- 超时与最大结果大小
- 幂等键存储
- 结构化错误
- 操作审计

## 7. 路由

### 硬约束

在评分之前直接淘汰：

- 数据等级不允许的 Trust Zone
- 缺少必要能力
- 预算不足
- 当前不可用

这种顺序很重要。不能先选便宜公有云模型，再尝试检查数据是否敏感。

### 评分

```text
score = quality_weight    * quality
      + cost_weight       * cost_score
      + latency_weight    * latency_score
      + provider_bonus
```

建议用固定评测集校准权重，而不是靠主观感觉。

### Fallback

- 只读操作可以自动跨供应商降级
- 写操作要确认前一次是否提交
- 不可逆操作不能因超时直接重放
- fallback 结果仍需 schema 验证
- 每次 fallback 都应有指标
- 新模型必须通过同一评测集

## 8. 安全

安全边界：

- 模型不可信
- 网页、邮件、PDF、工具结果不可信
- 第三方 MCP Server 不可信
- 模型提出工具调用不等于获得执行权限

确定性控制：

- 工具 allowlist
- egress domain allowlist
- Read / Write / Irreversible 分级
- 不可逆操作人工审批
- 幂等键
- Secret 脱敏
- 租户范围凭证
- 审计关闭时失败关闭

Prompt Injection 检测只是纵深防御的一层，不能替代执行权限控制。

## 9. Trace 与日志

当前 Trace 包含：

- Trace ID
- 时序
- Phase
- 状态
- 模型调用
- 路由拒绝原因
- 工具授权
- 工具结果摘要
- 成本、Token、延迟
- 告警

生产环境建议拆分：

- 普通应用日志：`slog`
- 运行 Trace：OpenTelemetry / 内部 Trace 系统
- 业务审计：不可篡改审计表
- 大对象：Object Storage
- 指标：Prometheus / OpenTelemetry Metrics

不要把密钥和完整敏感上下文写入普通日志。

## 10. 告警

- `P0`：注入成功、数据外发、未授权不可逆操作、策略绕过
- `P1`：高风险操作阻断、核心任务失败、大面积工具故障
- `P2`：供应商 fallback、错误率升高、评测退化
- `P3`：成本路由、容量和模型下线提示

告警需要：

- 用户影响
- `trace_id`
- 租户和功能
- 模型版本
- 指标与基线
- Owner
- Runbook
- 去重键

不要对每一次重试单独发告警。

## 11. 并发与幂等

Go 服务天然高并发，生产实现必须处理：

- Provider Client 并发安全
- 每 Run 状态隔离
- Context 取消
- Rate Limiter
- 单租户和全局预算
- 工具幂等键竞态
- 审批与执行之间的状态一致性
- HTTP Server 超时

当前 MVP 中：

- Provider 按 Run 创建
- Tool 是无状态模拟实现
- Catalog 只在启动时加载，之后只读
- Trace 只属于单次 Run

扩展到真实系统时，应保证共享可变状态通过锁、数据库事务或单写者模型管理。

## 12. 生产化路线

### 第一阶段：真实单模型

- 一个真实 Provider
- 一个只读工具
- 结构化输出校验
- Trace 持久化
- 50 条评测

### 第二阶段：多模型

- 两个供应商
- 路由和 fallback
- 预算
- 数据等级
- 模型版本评测

### 第三阶段：写操作

- 审批服务
- 幂等存储
- dry-run
- 回滚
- P0/P1 告警

### 第四阶段：生产治理

- 多租户
- PostgreSQL / Redis
- OpenTelemetry
- Canary
- 自动回滚
- 审计导出

### 第五阶段：自主性

- 长任务 checkpoint
- 定时任务
- Human-in-the-Loop
- Multi-Agent
- 受限自进化

自主性应建立在权限、评测、观测和回滚成熟之后。
