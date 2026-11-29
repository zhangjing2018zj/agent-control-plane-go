// Package runtime 提供可持久化的 Durable Agent 执行器：
// Start → Execute → Pause / Resume / Cancel，并通过 Checkpoint 与 Event 支持恢复与回放。
package runtime

import (
	"encoding/json"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
)

// State 是写入 Checkpoint 的完整运行快照，恢复时从 LatestCheckpoint 反序列化。
type State struct {
	Version          int                   `json:"version"`
	RunID            string                `json:"run_id"`
	SessionID        string                `json:"session_id"`
	TenantID         string                `json:"tenant_id"`
	Model            string                `json:"model"`
	Status           persistence.RunStatus `json:"status"`
	Step             int                   `json:"step"`
	Messages         []llm.Message         `json:"-"`
	PendingToolCalls []llm.ToolCall        `json:"pending_tool_calls,omitempty"` // 当前步尚未执行完的工具调用
	ToolIndex        int                   `json:"tool_index"`                   // PendingToolCalls 中的进度游标
	CompletedTools   []agent.ToolExecution `json:"-"`
	Answer           string                `json:"answer,omitempty"`
	InputTokens      int                   `json:"input_tokens"`
	OutputTokens     int                   `json:"output_tokens"`
	MessageSequence  int                   `json:"message_sequence"`
	EventSequence    int64                 `json:"event_sequence"`
	CheckpointSeq    int                   `json:"checkpoint_sequence"`
	LastError        string                `json:"last_error,omitempty"`
	pendingEvents    []persistence.Event
}

// MarshalJSONState 将状态序列化为 Checkpoint.StateJSON。
func (s State) MarshalJSONState() (string, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ParseState 从 Checkpoint.StateJSON 恢复运行快照。
func ParseState(data string) (State, error) {
	var state State
	if err := json.Unmarshal([]byte(data), &state); err != nil {
		return State{}, err
	}
	return state, nil
}
