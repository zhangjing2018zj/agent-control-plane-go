// Package httpapi 只处理协议边界：路由、JSON/SSE、超时、状态码与安全响应头。
// 业务规则委托 controlplane / agent / runtime，不在 Handler 中实现。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/controlplane"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/webui"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/eventbus"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/ratelimit"
	durableruntime "github.com/zhangjing2018zj/agent-control-plane-go/pkg/runtime"
)

// Server 持有控制面引擎、可选 Agent，以及可选的 DurableRunner。
type Server struct {
	engine           *controlplane.Engine
	logger           *slog.Logger
	simulation       bool
	runTimeout       time.Duration
	agent            *agent.Runner
	agentModel       string
	agentModels      []string
	knowledgeEnabled bool
	agentTimeout     time.Duration
	durable          *durableruntime.DurableRunner
	runInline        bool
	eventBus         *eventbus.RedisStreams
}

// Options 描述 HTTP 服务启动时的可选依赖与超时。
type Options struct {
	Simulation       bool
	RunTimeout       time.Duration
	Agent            *agent.Runner
	AgentModel       string
	AgentModels      []string
	KnowledgeEnabled bool
	AgentTimeout     time.Duration
	Durable          *durableruntime.DurableRunner
	RunInline        bool
	EventBus         *eventbus.RedisStreams
}

type runRequest struct {
	Scenario string `json:"scenario"`
	Approved bool   `json:"approved"`
}

type agentChatRequest struct {
	Message   string        `json:"message"`
	History   []llm.Message `json:"history,omitempty"`
	Model     string        `json:"model,omitempty"`
	SessionID string        `json:"session_id,omitempty"`
	TenantID  string        `json:"tenant_id,omitempty"`
}

// New 使用默认模拟选项构造 Handler。
func New(engine *controlplane.Engine, logger *slog.Logger) http.Handler {
	return NewWithOptions(engine, logger, Options{Simulation: true})
}

// NewWithOptions 注册场景 API、Agent 对话/SSE、Durable Run 控制面与内嵌 UI。
func NewWithOptions(engine *controlplane.Engine, logger *slog.Logger, options Options) http.Handler {
	if options.RunTimeout <= 0 {
		options.RunTimeout = 10 * time.Second
	}
	if options.AgentTimeout <= 0 {
		options.AgentTimeout = 120 * time.Second
	}
	server := &Server{
		engine:           engine,
		logger:           logger,
		simulation:       options.Simulation,
		runTimeout:       options.RunTimeout,
		agent:            options.Agent,
		agentModel:       options.AgentModel,
		agentModels:      append([]string(nil), options.AgentModels...),
		knowledgeEnabled: options.KnowledgeEnabled,
		agentTimeout:     options.AgentTimeout,
		durable:          options.Durable,
		runInline:        options.RunInline,
		eventBus:         options.EventBus,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", server.health)
	mux.HandleFunc("GET /api/catalog", server.catalog)
	mux.HandleFunc("GET /api/run", server.runGET)
	mux.HandleFunc("POST /api/run", server.runPOST)
	mux.HandleFunc("GET /api/agent/info", server.agentInfo)
	mux.HandleFunc("POST /api/agent/chat", server.agentChat)
	mux.HandleFunc("POST /api/agent/stream", server.agentStream)
	mux.HandleFunc("POST /api/agent/runs", server.startDurableRun)
	mux.HandleFunc("GET /api/agent/runs/{id}", server.getDurableRun)
	mux.HandleFunc("POST /api/agent/runs/{id}/pause", server.pauseDurableRun)
	mux.HandleFunc("POST /api/agent/runs/{id}/resume", server.resumeDurableRun)
	mux.HandleFunc("POST /api/agent/runs/{id}/cancel", server.cancelDurableRun)
	mux.HandleFunc("GET /api/agent/runs/{id}/checkpoints", server.listCheckpoints)
	mux.HandleFunc("GET /api/agent/runs/{id}/events", server.listRunEvents)
	mux.HandleFunc("GET /api/agent/runs/{id}/stream", server.streamRunEvents)
	mux.HandleFunc("GET /", server.index)
	return server.withMiddleware(mux)
}

func (s *Server) agentInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":           s.agent != nil,
		"model":             s.agentModel,
		"models":            s.agentModels,
		"knowledge_enabled": s.knowledgeEnabled,
	})
}

func (s *Server) agentChat(w http.ResponseWriter, r *http.Request) {
	request, ok := s.decodeAgentRequest(w, r)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.agentTimeout)
	defer cancel()
	result, err := s.agent.Run(ctx, agent.Request{
		Message: request.Message,
		History: request.History,
		Model:   request.Model,
	})
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "agent execution timed out")
	case errors.Is(err, agent.ErrMaxSteps):
		writeError(w, http.StatusUnprocessableEntity, "agent exceeded maximum steps")
	case err != nil:
		s.logger.Error("agent chat failed", "error", err)
		writeError(w, http.StatusBadGateway, "agent execution failed")
	default:
		writeJSON(w, http.StatusOK, result)
	}
}

// agentStream 以 SSE 推送 Agent 的 token 增量与工具事件。
func (s *Server) agentStream(w http.ResponseWriter, r *http.Request) {
	request, ok := s.decodeAgentRequest(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	send := func(_ context.Context, event agent.StreamEvent) error {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, data); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.agentTimeout)
	defer cancel()
	_, err := s.agent.RunStream(ctx, agent.Request{
		Message: request.Message,
		History: request.History,
		Model:   request.Model,
	}, send)
	if err == nil {
		return
	}
	message := "agent execution failed"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		message = "agent execution timed out"
	case errors.Is(err, agent.ErrMaxSteps):
		message = "agent exceeded maximum steps"
	default:
		s.logger.Error("agent stream failed", "error", err)
	}
	_ = send(context.Background(), agent.StreamEvent{Type: "error", Error: message})
}

// startDurableRun 创建可恢复 Run 并异步 Execute；需启用 -persistence-config。
func (s *Server) startDurableRun(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	request, ok := s.decodeAgentRequest(w, r)
	if !ok {
		return
	}
	run, err := s.durable.Start(r.Context(), durableruntime.StartRequest{
		SessionID: request.SessionID,
		TenantID:  request.TenantID,
		Model:     request.Model,
		Message:   request.Message,
		History:   request.History,
	})
	if err != nil {
		if errors.Is(err, ratelimit.ErrTenantConcurrency) {
			writeError(w, http.StatusTooManyRequests, "tenant concurrency limit reached")
			return
		}
		s.logger.Error("start durable run failed", "error", err)
		writeError(w, http.StatusInternalServerError, "failed to start durable run")
		return
	}
	if s.runInline {
		go s.executeDurableRun(run.ID)
	}
	writeJSON(w, http.StatusAccepted, run)
}

// getDurableRun 返回 Run 元数据与最新状态快照。
func (s *Server) getDurableRun(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	runID := r.PathValue("id")
	run, err := s.durable.GetRun(r.Context(), runID)
	if errors.Is(err, persistence.ErrNotFound) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load run")
		return
	}
	state, stateErr := s.durable.LatestState(r.Context(), runID)
	if stateErr != nil {
		writeJSON(w, http.StatusOK, map[string]any{"run": run})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "state": state})
}

// pauseDurableRun 将 Run 标记为 paused。
func (s *Server) pauseDurableRun(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	if err := s.durable.Pause(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

// resumeDurableRun 恢复并继续 Execute。
func (s *Server) resumeDurableRun(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	run, err := s.durable.Resume(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if s.runInline {
		go s.executeDurableRun(run.ID)
	}
	writeJSON(w, http.StatusAccepted, run)
}

// cancelDurableRun 取消进行中的 Run。
func (s *Server) cancelDurableRun(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	if err := s.durable.Cancel(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// listCheckpoints 列出某 Run 的全部 Checkpoint。
func (s *Server) listCheckpoints(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	checkpoints, err := s.durable.ListCheckpoints(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list checkpoints")
		return
	}
	writeJSON(w, http.StatusOK, checkpoints)
}

// listRunEvents 按 sequence 回放 Run 事件，支持 after 游标。
func (s *Server) listRunEvents(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	events, err := s.durable.ListEvents(r.Context(), r.PathValue("id"), after)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list events")
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) streamRunEvents(w http.ResponseWriter, r *http.Request) {
	if s.durable == nil {
		writeError(w, http.StatusServiceUnavailable, "durable agent is not configured")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported")
		return
	}
	runID := r.PathValue("id")
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	if s.eventBus != nil {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		events, streamErrors := s.eventBus.Subscribe(ctx, runID, after)
		for {
			select {
			case event, open := <-events:
				if !open {
					return
				}
				if event.Sequence > after {
					after = event.Sequence
					if !writeSSEEvent(w, flusher, event.Sequence, event.Type, event.DataJSON) {
						return
					}
					if event.Type == "done" || event.Type == "error" {
						return
					}
				}
			case err := <-streamErrors:
				if err != nil {
					s.logger.Error("Redis stream error", "run_id", runID, "error", err)
				}
				return
			case <-ctx.Done():
				return
			}
		}
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		events, err := s.durable.ListEvents(r.Context(), runID, after)
		if err != nil {
			return
		}
		for _, event := range events {
			after = event.Sequence
			if !writeSSEEvent(w, flusher, event.Sequence, event.Type, event.DataJSON) {
				return
			}
			if event.Type == "done" || event.Type == "error" {
				return
			}
		}
		run, err := s.durable.GetRun(r.Context(), runID)
		if err != nil {
			return
		}
		switch run.Status {
		case persistence.RunCompleted, persistence.RunFailed, persistence.RunCancelled:
			if len(events) == 0 {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func writeSSEEvent(
	w http.ResponseWriter,
	flusher http.Flusher,
	sequence int64,
	eventType, data string,
) bool {
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", sequence, eventType, data); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (s *Server) executeDurableRun(runID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := s.durable.Execute(ctx, runID, nil); err != nil &&
		!errors.Is(err, durableruntime.ErrRunPaused) &&
		!errors.Is(err, durableruntime.ErrRunCancelled) &&
		!errors.Is(err, durableruntime.ErrRunTerminal) {
		s.logger.Error("durable run failed", "run_id", runID, "error", err)
	}
}

func (s *Server) decodeAgentRequest(w http.ResponseWriter, r *http.Request) (agentChatRequest, bool) {
	if s.agent == nil {
		writeError(w, http.StatusServiceUnavailable, "agent is not configured")
		return agentChatRequest{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request agentChatRequest
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return agentChatRequest{}, false
	}
	if err := ensureEOF(decoder); err != nil {
		writeError(w, http.StatusBadRequest, "request body must contain one JSON object")
		return agentChatRequest{}, false
	}
	request.Message = strings.TrimSpace(request.Message)
	if request.Message == "" {
		writeError(w, http.StatusBadRequest, "message is required")
		return agentChatRequest{}, false
	}
	if len([]rune(request.Message)) > 12000 {
		writeError(w, http.StatusBadRequest, "message is too long")
		return agentChatRequest{}, false
	}
	if len(request.History) > 20 {
		writeError(w, http.StatusBadRequest, "history is limited to 20 messages")
		return agentChatRequest{}, false
	}
	for index, message := range request.History {
		if message.Role != "user" && message.Role != "assistant" {
			writeError(w, http.StatusBadRequest, "history roles must be user or assistant")
			return agentChatRequest{}, false
		}
		if len([]rune(message.Content)) > 12000 {
			writeError(w, http.StatusBadRequest, "history message is too long")
			return agentChatRequest{}, false
		}
		request.History[index].ToolCalls = nil
		request.History[index].ToolCallID = ""
	}
	request.Model = strings.TrimSpace(request.Model)
	if request.Model == "" {
		request.Model = s.agentModel
	}
	if len(s.agentModels) > 0 && !containsString(s.agentModels, request.Model) {
		writeError(w, http.StatusBadRequest, "model is not enabled")
		return agentChatRequest{}, false
	}
	if tenantID := strings.TrimSpace(r.Header.Get("X-Tenant-ID")); tenantID != "" {
		request.TenantID = tenantID
	}
	request.TenantID = strings.TrimSpace(request.TenantID)
	if request.TenantID == "" {
		request.TenantID = "local"
	}
	return request, true
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "simulation": s.simulation})
}

func (s *Server) catalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Catalog())
}

func (s *Server) runGET(w http.ResponseWriter, r *http.Request) {
	scenario := r.URL.Query().Get("scenario")
	if scenario == "" {
		scenario = "research"
	}
	approved := r.URL.Query().Get("approved") == "1" || r.URL.Query().Get("approved") == "true"
	s.execute(w, r, scenario, approved)
}

func (s *Server) runPOST(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request runRequest
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := ensureEOF(decoder); err != nil {
		writeError(w, http.StatusBadRequest, "request body must contain one JSON object")
		return
	}
	if request.Scenario == "" {
		request.Scenario = "research"
	}
	s.execute(w, r, request.Scenario, request.Approved)
}

func (s *Server) execute(w http.ResponseWriter, r *http.Request, scenario string, approved bool) {
	ctx, cancel := context.WithTimeout(r.Context(), s.runTimeout)
	defer cancel()

	result, err := s.engine.Run(ctx, scenario, approved)
	switch {
	case errors.Is(err, controlplane.ErrScenarioNotFound):
		writeError(w, http.StatusNotFound, "scenario not found")
		return
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "scenario execution timed out")
		return
	case err != nil:
		s.logger.Error("scenario failed", "error", err, "scenario", scenario)
		writeError(w, http.StatusInternalServerError, "scenario execution failed")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(webui.Index())
}

// withMiddleware 统一注入请求 ID、安全头、panic 恢复与访问日志。
func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = newRequestID()
		}
		w.Header().Set("X-Request-ID", requestID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src 'self'")

		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error(
					"panic recovered",
					"panic", recovered,
					"stack", string(debug.Stack()),
					"request_id", requestID,
				)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
			s.logger.Info(
				"http request",
				"method", r.Method,
				"path", r.URL.Path,
				"request_id", requestID,
				"duration_ms", time.Since(started).Milliseconds(),
			)
		}()

		next.ServeHTTP(w, r)
	})
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("unexpected trailing JSON")
	}
	return err
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		http.Error(w, `{"error":"encode response"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func newRequestID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return "req-fallback"
	}
	return "req-" + hex.EncodeToString(buffer)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
