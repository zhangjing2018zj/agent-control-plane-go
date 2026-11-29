// Package tools 对外暴露内置工具，供外部集成复用。
// 当前主要是本地 Markdown 知识库检索与文档读取。
package tools

import internal "github.com/zhangjing2018zj/agent-control-plane-go/internal/tools"

type KnowledgeBase = internal.KnowledgeBase
type SearchResult = internal.SearchResult

var NewKnowledgeBase = internal.NewKnowledgeBase
