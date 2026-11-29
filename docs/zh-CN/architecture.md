# 架构说明

## 分层

```text
接入层
  Web UI / HTTP API / CLI

Agent 层
  Runner / Tool Registry / 有界循环 / 历史校验

模型层
  ChatClient / MultiClient / Provider Adapter

上下文层
  Markdown Loader / Splitter / Retriever / Prompt Template

控制面
  模型路由 / 数据等级 / 预算 / 权限 / Trace / 告警

运行保障
  结构化日志 / Request ID / 超时 / 优雅退出
```

## Agent 请求流程

```text
用户消息
  -> 注入服务端系统提示
  -> 加载允许的对话历史
  -> 调用指定模型
  -> 解析 Tool Call
  -> 授权并执行已注册工具
  -> 回填工具结果
  -> 继续调用模型
  -> 最终回答或达到最大步数
```

Agent Loop 同时受 `agent.max_steps` 和整次请求超时限制。

## 多模型分发

`llm.MultiClient` 把逻辑模型 ID 映射到具体 Provider 的 `ChatClient`。Agent、工具和 HTTP API 不感知具体厂商。

Provider 适配器应负责：

- 消息与工具协议转换
- 结构化输出校验
- 可重试错误分类
- 用量和延迟统计
- 凭证隔离与日志脱敏

## 知识检索

当前实现：

- 加载本地 Markdown
- 递归文档切分
- 生成本地确定性 Hash Embedding
- 写入线程安全内存向量库
- 同时执行关键词检索和向量检索
- 使用 RRF 融合召回结果
- 使用关键词 Rerank 精排

同时提供 OpenAI-compatible Embedding 实现，可接入语义模型。下一阶段需要增加持久化向量存储、外部 Embedding 配置、混合评分校准和检索评测集。

## 流式输出

`POST /api/agent/stream` 通过 SSE 推送模型增量、工具执行、Token 统计、完成和错误事件。

## 安全

- 模型意图与工具执行分离
- 内置 Agent 工具只读
- 外部内容一律视为不可信数据
- API Key 只从被 Git 忽略的本地配置加载
- 请求不能通过历史消息覆盖系统提示
- 请求体和工具结果都有大小上限

## 可观测

当前 Trace 记录模型调用、工具调用、参数、结果、耗时和 Token。后续计划接入 OpenTelemetry、持久化 Trace 和评测注册表。

## 多节点

生产运行拆分为 API 和 Worker：

```text
API Nodes -> agent_runs
Worker Nodes -> acquire lease -> execute -> checkpoint
MariaDB / PostgreSQL -> source of truth
```

Worker 使用数据库 Lease 和心跳续租。进程崩溃后 Lease 过期，另一个 Worker 通过最新 Checkpoint 恢复。事件已持久化，可以按事件序号回放。

Worker 使用原子 Claim，MariaDB/PostgreSQL 查询带 `FOR UPDATE SKIP LOCKED`。Checkpoint 只保存运行游标和状态，完整消息从 `agent_messages` 恢复；流式事件按批事务写入，减少数据库写放大。

跨节点事件通过 Redis Streams 分发，数据库事件表作为可靠回放源。知识向量写入共享 SQL 表，避免每个 Worker 维护独立索引。Redis 同时负责租户并发额度和模型分钟限流。
