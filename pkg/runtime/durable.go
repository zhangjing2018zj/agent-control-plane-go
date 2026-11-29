package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/eventbus"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/ratelimit"

	"github.com/google/uuid"
)

var (
	// ErrRunPaused 表示 Run 处于 paused / waiting_approval，Execute 应停止并等待 Resume。
	ErrRunPaused = errors.New("agent run is paused")
	// ErrRunCancelled 表示 Run 已被取消。
	ErrRunCancelled = errors.New("agent run is cancelled")
	// ErrRunTerminal 表示 Run 已完成或失败，不可再执行。
	ErrRunTerminal = errors.New("agent run is already terminal")
	// ErrAlreadyRunning 表示同一 Run 已有并发 Execute 在进行。
	ErrAlreadyRunning = errors.New("agent run is already running")
)

const eventBatchSize = 32

// DurableRunner 将 Agent Loop 与持久化绑定：每步写入消息、事件与 checkpoint。
type DurableRunner struct {
	client        llm.ChatClient
	tools         *agent.Registry
	store         persistence.Store
	maxSteps      int
	now           func() time.Time
	workerID      string
	leaseTTL      time.Duration
	eventBus      *eventbus.RedisStreams
	limiter       *ratelimit.RedisLimiter
	tenantMaxRuns int
	modelLimit    int
	modelWindow   time.Duration

	mu    sync.Mutex
	locks map[string]struct{} // 进程内互斥，防止同一 runID 并发 Execute
}

// StartRequest 创建一次新 Run 所需的最小输入。
type StartRequest struct {
	SessionID string
	TenantID  string
	Model     string
	Message   string
	History   []llm.Message
}

// NewDurableRunner 组装持久化 Runner；maxSteps<=0 时默认 6。
func NewDurableRunner(
	client llm.ChatClient,
	tools *agent.Registry,
	store persistence.Store,
	maxSteps int,
) *DurableRunner {
	if tools == nil {
		tools = agent.NewRegistry()
	}
	if maxSteps <= 0 {
		maxSteps = 6
	}
	return &DurableRunner{
		client:   client,
		tools:    tools,
		store:    store,
		maxSteps: maxSteps,
		now:      time.Now,
		locks:    make(map[string]struct{}),
		workerID: defaultWorkerID(),
		leaseTTL: 30 * time.Second,
	}
}

func (r *DurableRunner) SetWorkerIdentity(workerID string, leaseTTL time.Duration) {
	if strings.TrimSpace(workerID) != "" {
		r.workerID = workerID
	}
	if leaseTTL >= 3*time.Second {
		r.leaseTTL = leaseTTL
	}
}

func (r *DurableRunner) WorkerID() string {
	return r.workerID
}

func (r *DurableRunner) SetEventBus(bus *eventbus.RedisStreams) {
	r.eventBus = bus
}

func (r *DurableRunner) SetRateLimiter(
	limiter *ratelimit.RedisLimiter,
	tenantMaxRuns, modelLimit int,
	modelWindow time.Duration,
) {
	r.limiter = limiter
	r.tenantMaxRuns = tenantMaxRuns
	r.modelLimit = modelLimit
	r.modelWindow = modelWindow
}

// Start 创建 Session（如需要）与 pending Run，写入初始消息与首个 Checkpoint。
// 不自动执行；调用方需再调 Execute。
func (r *DurableRunner) Start(ctx context.Context, request StartRequest) (persistence.Run, error) {
	message := strings.TrimSpace(request.Message)
	if message == "" {
		return persistence.Run{}, errors.New("message is required")
	}
	model := strings.TrimSpace(request.Model)
	if model == "" {
		return persistence.Run{}, errors.New("model is required")
	}
	now := r.now().UnixMilli()
	tenantID := strings.TrimSpace(request.TenantID)
	if tenantID == "" {
		tenantID = "local"
	}
	sessionID := strings.TrimSpace(request.SessionID)
	if sessionID == "" {
		sessionID = "session-" + uuid.NewString()
	}
	if _, err := r.store.GetSession(ctx, sessionID); errors.Is(err, persistence.ErrNotFound) {
		title := message
		if len([]rune(title)) > 80 {
			title = string([]rune(title)[:80])
		}
		if err := r.store.CreateSession(ctx, persistence.Session{
			ID: sessionID, UserID: "local", Title: title, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return persistence.Run{}, err
		}
	} else if err != nil {
		return persistence.Run{}, err
	}

	runID := "run-" + uuid.NewString()
	if r.limiter != nil {
		if err := r.limiter.AcquireRun(ctx, tenantID, runID, r.tenantMaxRuns, 30*time.Minute); err != nil {
			return persistence.Run{}, err
		}
	}
	run := persistence.Run{
		ID: runID, SessionID: sessionID, Model: model, Status: persistence.RunPending,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := r.store.CreateRun(ctx, run); err != nil {
		if r.limiter != nil {
			_ = r.limiter.ReleaseRun(context.Background(), tenantID, runID)
		}
		return persistence.Run{}, err
	}

	messages := make([]llm.Message, 0, len(request.History)+2)
	messages = append(messages, llm.Message{
		Role: "system",
		Content: "你是 AgentGuide 知识库与 Agent 工程助手。回答要具体、可执行。 " +
			"当问题涉及 AgentGuide 项目、Agent 架构、RAG、评测、安全或求职资料时，" +
			"必须先调用 search_agentguide 检索；必要时调用 read_document 阅读原文。 " +
			"引用资料时使用 [相对路径] 标注来源。不要声称访问了未提供的网络或系统。",
	})
	for _, historyMessage := range request.History {
		if historyMessage.Role != "user" && historyMessage.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(historyMessage.Content) == "" {
			continue
		}
		messages = append(messages, llm.Message{Role: historyMessage.Role, Content: historyMessage.Content})
	}
	messages = append(messages, llm.Message{Role: "user", Content: message})
	state := State{
		Version:   1,
		RunID:     runID,
		SessionID: sessionID,
		TenantID:  tenantID,
		Model:     model,
		Status:    persistence.RunPending,
		Messages:  messages,
	}
	for _, initialMessage := range messages {
		if err := r.appendMessage(ctx, &state, initialMessage); err != nil {
			return persistence.Run{}, err
		}
	}
	if err := r.saveCheckpoint(ctx, &state); err != nil {
		return persistence.Run{}, err
	}
	return run, nil
}

// Execute 从最新 Checkpoint 恢复并推进 Agent Loop，直到完成、失败、暂停或取消。
// sink 非 nil 时推送流式事件；事件同时落库便于事后回放。
func (r *DurableRunner) Execute(
	ctx context.Context,
	runID string,
	sink agent.StreamSink,
) error {
	if !r.acquire(runID) {
		return ErrAlreadyRunning
	}
	defer r.release(runID)

	now := r.now()
	lease := persistence.Lease{
		RunID: runID, WorkerID: r.workerID, Token: uuid.NewString(),
		ExpiresAt: now.Add(r.leaseTTL).UnixMilli(), HeartbeatAt: now.UnixMilli(),
	}
	if err := r.store.TryAcquireLease(ctx, lease, now.UnixMilli()); err != nil {
		if errors.Is(err, persistence.ErrLeaseHeld) {
			return ErrAlreadyRunning
		}
		return err
	}
	return r.executeWithLease(ctx, runID, sink, lease)
}

func (r *DurableRunner) ExecuteClaimed(
	ctx context.Context,
	runID string,
	sink agent.StreamSink,
	lease persistence.Lease,
) error {
	if lease.WorkerID != r.workerID {
		return persistence.ErrLeaseLost
	}
	if !r.acquire(runID) {
		return ErrAlreadyRunning
	}
	defer r.release(runID)
	return r.executeWithLease(ctx, runID, sink, lease)
}

func (r *DurableRunner) executeWithLease(
	ctx context.Context,
	runID string,
	sink agent.StreamSink,
	lease persistence.Lease,
) error {
	defer r.store.ReleaseLease(context.Background(), runID, lease.Token)
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	go r.heartbeat(runCtx, cancelRun, lease)
	ctx = runCtx

	run, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if err := r.controlStatus(run.Status); err != nil {
		return err
	}
	checkpoint, err := r.store.LatestCheckpoint(ctx, runID)
	if err != nil {
		return err
	}
	state, err := ParseState(checkpoint.StateJSON)
	if err != nil {
		return err
	}
	if err := r.loadMessages(ctx, &state); err != nil {
		return err
	}
	state.Status = persistence.RunRunning
	defer func() {
		_ = r.flushEvents(context.Background(), &state)
	}()
	if err := r.persistProgress(ctx, &state); err != nil {
		return err
	}
	definitions := r.tools.Definitions()

	// 模型一步 →（可选）多工具执行；每完成一个工具就 checkpoint，便于中断恢复。
	for state.Step < r.maxSteps {
		if err := r.waitIfPaused(ctx, &state); err != nil {
			return err
		}
		state.Step++
		response, streamed, err := r.chat(ctx, &state, definitions, sink)
		if err != nil {
			return r.fail(ctx, &state, err)
		}
		state.InputTokens += response.Usage.PromptTokens
		state.OutputTokens += response.Usage.CompletionTokens
		assistantMessage := llm.Message{
			Role:      "assistant",
			Content:   response.Message.Content,
			ToolCalls: response.Message.ToolCalls,
		}
		state.Messages = append(state.Messages, assistantMessage)
		if err := r.appendMessage(ctx, &state, assistantMessage); err != nil {
			return err
		}
		if !streamed && response.Message.Content != "" {
			if err := r.emit(ctx, &state, sink, agent.StreamEvent{
				Type: "assistant_delta", Step: state.Step, Delta: response.Message.Content,
			}); err != nil {
				return err
			}
		}
		state.PendingToolCalls = append([]llm.ToolCall(nil), response.Message.ToolCalls...)
		state.ToolIndex = 0
		if err := r.saveCheckpoint(ctx, &state); err != nil {
			return err
		}
		if len(response.Message.ToolCalls) == 0 {
			state.Answer = strings.TrimSpace(response.Message.Content)
			if state.Answer == "" {
				return r.fail(ctx, &state, errors.New("model returned no final answer"))
			}
			state.Status = persistence.RunCompleted
			if err := r.emit(ctx, &state, sink, agent.StreamEvent{
				Type: "done", Step: state.Step, Model: response.Model, Answer: state.Answer,
			}); err != nil {
				return err
			}
			state.PendingToolCalls = nil
			return r.complete(ctx, &state)
		}
		for state.ToolIndex < len(state.PendingToolCalls) {
			if err := r.waitIfPaused(ctx, &state); err != nil {
				return err
			}
			call := state.PendingToolCalls[state.ToolIndex]
			if err := r.emit(ctx, &state, sink, agent.StreamEvent{
				Type: "tool_start", Step: state.Step, Tool: call.Function.Name, Arguments: call.Function.Arguments,
			}); err != nil {
				return err
			}
			execution := r.tools.Execute(ctx, call)
			state.CompletedTools = append(state.CompletedTools, execution)
			toolMessage := llm.Message{Role: "tool", ToolCallID: call.ID, Content: execution.Result}
			state.Messages = append(state.Messages, toolMessage)
			if err := r.appendMessage(ctx, &state, toolMessage); err != nil {
				return err
			}
			if err := r.emit(ctx, &state, sink, agent.StreamEvent{
				Type: "tool_result", Step: state.Step, Tool: execution.Name,
				Arguments: execution.Arguments, Result: execution.Result, Error: execution.Error,
			}); err != nil {
				return err
			}
			state.ToolIndex++
			if err := r.saveCheckpoint(ctx, &state); err != nil {
				return err
			}
		}
		state.PendingToolCalls = nil
		state.ToolIndex = 0
		if err := r.persistProgress(ctx, &state); err != nil {
			return err
		}
	}
	return r.fail(ctx, &state, fmt.Errorf("%w: limit=%d", agent.ErrMaxSteps, r.maxSteps))
}

func (r *DurableRunner) heartbeat(ctx context.Context, cancel context.CancelFunc, lease persistence.Lease) {
	interval := r.leaseTTL / 3
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := r.now()
			if err := r.store.RenewLease(
				ctx, lease.RunID, lease.WorkerID, lease.Token,
				now.Add(r.leaseTTL).UnixMilli(), now.UnixMilli(),
			); err != nil {
				cancel()
				return
			}
		}
	}
}

// Pause 将 Run 标记为 paused；正在执行的循环会在下一步边界检测到并返回 ErrRunPaused。
func (r *DurableRunner) Pause(ctx context.Context, runID string) error {
	run, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status == persistence.RunCompleted || run.Status == persistence.RunFailed || run.Status == persistence.RunCancelled {
		return ErrRunTerminal
	}
	run.Status = persistence.RunPaused
	run.UpdatedAt = r.now().UnixMilli()
	if err := r.store.UpdateRun(ctx, run); err != nil {
		return err
	}
	if state, err := r.LatestState(ctx, runID); err == nil {
		r.releaseTenantSlot(ctx, &state)
	}
	return nil
}

// Cancel 将 Run 标记为 cancelled。
func (r *DurableRunner) Cancel(ctx context.Context, runID string) error {
	run, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	run.Status = persistence.RunCancelled
	run.UpdatedAt = r.now().UnixMilli()
	if err := r.store.UpdateRun(ctx, run); err != nil {
		return err
	}
	if state, err := r.LatestState(ctx, runID); err == nil {
		r.releaseTenantSlot(ctx, &state)
	}
	return nil
}

// Resume 把 paused / pending / waiting_approval 的 Run 切回 running，供再次 Execute。
func (r *DurableRunner) Resume(ctx context.Context, runID string) (persistence.Run, error) {
	run, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return persistence.Run{}, err
	}
	if run.Status != persistence.RunPaused && run.Status != persistence.RunPending && run.Status != persistence.RunWaitingApproval {
		return persistence.Run{}, fmt.Errorf("cannot resume run in status %s", run.Status)
	}
	if r.limiter != nil {
		state, err := r.LatestState(ctx, runID)
		if err != nil {
			return persistence.Run{}, err
		}
		if err := r.limiter.AcquireRun(ctx, state.TenantID, runID, r.tenantMaxRuns, 30*time.Minute); err != nil {
			return persistence.Run{}, err
		}
	}
	run.Status = persistence.RunRunning
	run.UpdatedAt = r.now().UnixMilli()
	if err := r.store.UpdateRun(ctx, run); err != nil {
		return persistence.Run{}, err
	}
	return run, nil
}

// LatestState 返回最新 Checkpoint 解析出的运行快照。
func (r *DurableRunner) LatestState(ctx context.Context, runID string) (State, error) {
	checkpoint, err := r.store.LatestCheckpoint(ctx, runID)
	if err != nil {
		return State{}, err
	}
	state, err := ParseState(checkpoint.StateJSON)
	if err != nil {
		return State{}, err
	}
	if err := r.loadMessages(ctx, &state); err != nil {
		return State{}, err
	}
	return state, nil
}

func (r *DurableRunner) GetRun(ctx context.Context, runID string) (persistence.Run, error) {
	return r.store.GetRun(ctx, runID)
}

func (r *DurableRunner) ListCheckpoints(ctx context.Context, runID string) ([]persistence.Checkpoint, error) {
	return r.store.ListCheckpoints(ctx, runID)
}

func (r *DurableRunner) ListEvents(
	ctx context.Context,
	runID string,
	afterSequence int64,
) ([]persistence.Event, error) {
	return r.store.ListEvents(ctx, runID, afterSequence)
}

// chat 优先走流式接口；客户端不支持流或无 sink 时回退到一次性 Chat。
func (r *DurableRunner) chat(
	ctx context.Context,
	state *State,
	definitions []llm.ToolDefinition,
	sink agent.StreamSink,
) (llm.ChatResponse, bool, error) {
	if r.limiter != nil {
		if err := r.limiter.WaitModel(ctx, state.TenantID, state.Model, r.modelLimit, r.modelWindow); err != nil {
			return llm.ChatResponse{}, false, err
		}
	}
	request := llm.ChatRequest{
		Model: state.Model, Messages: state.Messages, Tools: definitions, MaxTokens: 2048,
	}
	streaming, ok := r.client.(llm.StreamingChatClient)
	if !ok || sink == nil {
		response, err := r.client.Chat(ctx, request)
		return response, false, err
	}
	response, err := streaming.ChatStream(ctx, request, func(delta llm.ChatDelta) error {
		if delta.Content == "" {
			return nil
		}
		return r.emit(ctx, state, sink, agent.StreamEvent{
			Type: "assistant_delta", Step: state.Step, Delta: delta.Content,
		})
	})
	return response, true, err
}

func (r *DurableRunner) waitIfPaused(ctx context.Context, state *State) error {
	run, err := r.store.GetRun(ctx, state.RunID)
	if err != nil {
		return err
	}
	switch run.Status {
	case persistence.RunPaused, persistence.RunWaitingApproval:
		state.Status = run.Status
		if err := r.saveCheckpoint(ctx, state); err != nil {
			return err
		}
		r.releaseTenantSlot(context.Background(), state)
		return ErrRunPaused
	case persistence.RunCancelled:
		state.Status = persistence.RunCancelled
		if err := r.saveCheckpoint(ctx, state); err != nil {
			return err
		}
		r.releaseTenantSlot(context.Background(), state)
		return ErrRunCancelled
	}
	return nil
}

func (r *DurableRunner) saveCheckpoint(ctx context.Context, state *State) error {
	if err := r.flushEvents(ctx, state); err != nil {
		return err
	}
	state.CheckpointSeq++
	data, err := state.MarshalJSONState()
	if err != nil {
		return err
	}
	now := r.now().UnixMilli()
	return r.store.SaveCheckpoint(ctx, persistence.Checkpoint{
		ID: "cp-" + uuid.NewString(), RunID: state.RunID,
		Sequence: state.CheckpointSeq, StateJSON: data, CreatedAt: now,
	})
}

func (r *DurableRunner) appendMessage(ctx context.Context, state *State, message llm.Message) error {
	state.MessageSequence++
	toolCallsJSON := ""
	if len(message.ToolCalls) > 0 {
		data, err := json.Marshal(message.ToolCalls)
		if err != nil {
			return err
		}
		toolCallsJSON = string(data)
	}
	return r.store.AppendMessage(ctx, persistence.Message{
		ID: "msg-" + uuid.NewString(), RunID: state.RunID, Sequence: state.MessageSequence,
		Role: message.Role, Content: message.Content, ToolCallID: message.ToolCallID,
		ToolCallsJSON: toolCallsJSON, CreatedAt: r.now().UnixMilli(),
	})
}

func (r *DurableRunner) loadMessages(ctx context.Context, state *State) error {
	records, err := r.store.ListMessages(ctx, state.RunID)
	if err != nil {
		return err
	}
	messages := make([]llm.Message, 0, len(records))
	for _, record := range records {
		message := llm.Message{
			Role: record.Role, Content: record.Content, ToolCallID: record.ToolCallID,
		}
		if record.ToolCallsJSON != "" {
			if err := json.Unmarshal([]byte(record.ToolCallsJSON), &message.ToolCalls); err != nil {
				return fmt.Errorf("decode checkpoint tool calls: %w", err)
			}
		}
		messages = append(messages, message)
	}
	state.Messages = messages
	return nil
}

func (r *DurableRunner) emit(
	ctx context.Context,
	state *State,
	sink agent.StreamSink,
	event agent.StreamEvent,
) error {
	state.EventSequence++
	event.Step = state.Step
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	record := persistence.Event{
		ID: "evt-" + uuid.NewString(), RunID: state.RunID, Sequence: state.EventSequence,
		Type: event.Type, DataJSON: string(data), CreatedAt: r.now().UnixMilli(),
	}
	state.pendingEvents = append(state.pendingEvents, record)
	if len(state.pendingEvents) >= eventBatchSize || criticalEvent(event.Type) {
		if err := r.flushEvents(ctx, state); err != nil {
			return err
		}
	}
	if sink != nil {
		return sink(ctx, event)
	}
	return nil
}

func (r *DurableRunner) flushEvents(ctx context.Context, state *State) error {
	if len(state.pendingEvents) == 0 {
		return nil
	}
	if err := r.store.AppendEvents(ctx, state.pendingEvents); err != nil {
		return err
	}
	if r.eventBus != nil {
		for _, event := range state.pendingEvents {
			_ = r.eventBus.Publish(ctx, eventbus.Event{
				RunID: event.RunID, Sequence: event.Sequence,
				Type: event.Type, DataJSON: event.DataJSON,
			})
		}
	}
	state.pendingEvents = state.pendingEvents[:0]
	return nil
}

func criticalEvent(eventType string) bool {
	switch eventType {
	case "tool_start", "tool_result", "done", "error":
		return true
	default:
		return false
	}
}

func (r *DurableRunner) persistProgress(ctx context.Context, state *State) error {
	run, err := r.store.GetRun(ctx, state.RunID)
	if err != nil {
		return err
	}
	run.Model = state.Model
	run.Step = state.Step
	run.InputTokens = state.InputTokens
	run.OutputTokens = state.OutputTokens
	run.UpdatedAt = r.now().UnixMilli()
	if run.Status != persistence.RunPaused && run.Status != persistence.RunWaitingApproval && run.Status != persistence.RunCancelled {
		run.Status = persistence.RunRunning
		state.Status = persistence.RunRunning
	}
	if err := r.store.UpdateRun(ctx, run); err != nil {
		return err
	}
	return r.saveCheckpoint(ctx, state)
}

func (r *DurableRunner) complete(ctx context.Context, state *State) error {
	run, err := r.store.GetRun(ctx, state.RunID)
	if err != nil {
		return err
	}
	run.Status = persistence.RunCompleted
	run.Step = state.Step
	run.InputTokens = state.InputTokens
	run.OutputTokens = state.OutputTokens
	run.UpdatedAt = r.now().UnixMilli()
	if err := r.store.UpdateRun(ctx, run); err != nil {
		return err
	}
	r.releaseTenantSlot(ctx, state)
	return r.saveCheckpoint(ctx, state)
}

func (r *DurableRunner) fail(ctx context.Context, state *State, runErr error) error {
	state.Status = persistence.RunFailed
	state.LastError = runErr.Error()
	run, err := r.store.GetRun(ctx, state.RunID)
	if err == nil {
		run.Status = persistence.RunFailed
		run.Error = runErr.Error()
		run.UpdatedAt = r.now().UnixMilli()
		_ = r.store.UpdateRun(ctx, run)
	}
	r.releaseTenantSlot(ctx, state)
	_ = r.saveCheckpoint(ctx, state)
	return runErr
}

func (r *DurableRunner) releaseTenantSlot(ctx context.Context, state *State) {
	if r.limiter != nil && state.TenantID != "" {
		_ = r.limiter.ReleaseRun(ctx, state.TenantID, state.RunID)
	}
}

func (r *DurableRunner) controlStatus(status persistence.RunStatus) error {
	switch status {
	case persistence.RunPaused, persistence.RunWaitingApproval:
		return ErrRunPaused
	case persistence.RunCancelled:
		return ErrRunCancelled
	case persistence.RunCompleted, persistence.RunFailed:
		return ErrRunTerminal
	default:
		return nil
	}
}

func (r *DurableRunner) acquire(runID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.locks[runID]; exists {
		return false
	}
	r.locks[runID] = struct{}{}
	return true
}

func (r *DurableRunner) release(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.locks, runID)
}

func defaultWorkerID() string {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "worker"
	}
	return hostname + "-" + uuid.NewString()
}
