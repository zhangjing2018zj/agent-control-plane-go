// Package callback 为 chain / agent 提供轻量事件分发。
package callback

import (
	"context"
	"sync"
	"time"
)

// Event 是一次可观测事件。
type Event struct {
	Name      string         `json:"name"`
	RunID     string         `json:"run_id,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
	Data      map[string]any `json:"data,omitempty"`
}

// Handler 处理事件；实现应尽量非阻塞。
type Handler interface {
	Handle(context.Context, Event)
}

// HandlerFunc 把函数适配为 Handler。
type HandlerFunc func(context.Context, Event)

func (f HandlerFunc) Handle(ctx context.Context, event Event) {
	f(ctx, event)
}

// Dispatcher 维护 Handler 列表并同步广播事件。
type Dispatcher struct {
	mu       sync.RWMutex
	handlers []Handler
}

// NewDispatcher 创建分发器，可预置一组 Handler。
func NewDispatcher(handlers ...Handler) *Dispatcher {
	return &Dispatcher{handlers: append([]Handler(nil), handlers...)}
}

// Add 追加 Handler。
func (d *Dispatcher) Add(handler Handler) {
	if handler == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.handlers = append(d.handlers, handler)
}

// Emit 向所有 Handler 广播；自动补齐 Timestamp。
func (d *Dispatcher) Emit(ctx context.Context, event Event) {
	d.mu.RLock()
	handlers := append([]Handler(nil), d.handlers...)
	d.mu.RUnlock()
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	for _, handler := range handlers {
		handler.Handle(ctx, event)
	}
}
