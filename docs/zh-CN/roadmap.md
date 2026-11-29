# 路线图

## v0.2 组件 SDK

- [x] 公开 `pkg/llm` 和 `pkg/agent`
- [x] Markdown 文档加载器
- [x] 递归文本切分
- [x] 关键词检索
- [x] Prompt 模板
- [x] `Runnable` 和 `Sequence`
- [x] Embedding 与 Vector Store 接口
- [x] Callback Dispatcher
- [ ] 中英文文档完整性复核

## v0.3 持久化 Agent

- [x] SQLite 会话存储
- [x] 节点级 Checkpoint
- [x] 恢复与取消
- [x] SSE 流式输出
- [ ] 人工审批中断
- [ ] 单任务 Token 与金额预算

## v0.4 RAG

- [x] 可配置文档加载器
- [x] Hash 与 OpenAI-compatible Embedding
- [x] 内存向量库
- [x] 持久化向量库
- [x] 混合检索
- [x] Reranker 接口与关键词 Reranker
- [ ] 检索评测数据集

## v0.5 集成

- [x] OpenAI-compatible Provider 系列（SDK）
- [x] Ollama 适配器（SDK）
- [x] MCP Client（SDK）
- [ ] OpenTelemetry
- [ ] Nacos 配置源
- [ ] PostgreSQL Trace 存储

SDK 适配器尚未接入默认可执行程序；当前 CLI 启动链路仅支持 `simulated` 和 `deepseek`。

## v0.6 工作流图

- [ ] Node、Edge 和条件路由
- [ ] 并行分支
- [ ] 子图与子 Agent
- [x] 持久化执行
- [ ] 图可视化

## v1.0 前

- 稳定公开接口
- 身份认证与多租户
- 兼容与废弃策略
- 性能基准
- 安全审查
- 发布自动化与签名二进制
