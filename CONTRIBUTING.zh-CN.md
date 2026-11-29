# 贡献指南

[English](CONTRIBUTING.md)

## 开始之前

- 使用 Go 1.26 或更新版本
- 不要提交真实 API Key 或本地配置
- 大幅修改公开 API 前先创建 Issue
- 保持依赖精简；只有长期价值明确的依赖才应引入

## 开发检查

```bash
go fmt ./...
go vet ./...
go test -race ./...
go build ./cmd/agent-control-plane
```

## Pull Request

请说明：

- 用户可见行为的变化
- 新行为的测试
- 安全影响
- `pkg/` 公开包的兼容性影响
- 用户接口变化时同步更新中英文文档

## 代码规范

- 优先使用标准库
- 接口保持小而明确
- 错误信息必须可操作
- I/O 边界必须传递 `context.Context`
- 限制输入大小、循环次数和内存使用
- 避免隐藏的全局状态

## 安全

请遵循 [SECURITY.zh-CN.md](SECURITY.zh-CN.md)。不要在 Issue、测试、截图或日志中出现凭证。
