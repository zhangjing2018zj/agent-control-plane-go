package runtime

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
)

type WorkerConfig struct {
	Concurrency  int
	PollInterval time.Duration
}

type Worker struct {
	runner *DurableRunner
	store  persistence.Store
	config WorkerConfig
	logger *slog.Logger

	mu       sync.Mutex
	wg       sync.WaitGroup
	inflight map[string]struct{}
}

func NewWorker(
	runner *DurableRunner,
	store persistence.Store,
	config WorkerConfig,
	logger *slog.Logger,
) *Worker {
	if config.Concurrency <= 0 {
		config.Concurrency = 4
	}
	if config.PollInterval <= 0 {
		config.PollInterval = time.Second
	}
	return &Worker{
		runner: runner, store: store, config: config, logger: logger,
		inflight: make(map[string]struct{}),
	}
}

func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.config.PollInterval)
	defer ticker.Stop()
	for {
		w.poll(ctx)
		select {
		case <-ctx.Done():
			w.wg.Wait()
			return nil
		case <-ticker.C:
		}
	}
}

func (w *Worker) poll(ctx context.Context) {
	available := w.config.Concurrency - w.activeCount()
	if available <= 0 {
		return
	}
	now := time.Now()
	claimed, err := w.store.ClaimRuns(
		ctx, w.runner.WorkerID(), now.UnixMilli(),
		now.Add(w.runner.leaseTTL).UnixMilli(), available,
	)
	if err != nil {
		w.logger.Error("claim runnable agent runs", "error", err)
		return
	}
	for _, claim := range claimed {
		if !w.markInflight(claim.Run.ID) {
			_ = w.store.ReleaseLease(context.Background(), claim.Run.ID, claim.Lease.Token)
			continue
		}
		w.wg.Add(1)
		go func(claim persistence.ClaimedRun) {
			defer w.wg.Done()
			defer w.clearInflight(claim.Run.ID)
			sink := func(context.Context, agent.StreamEvent) error { return nil }
			if err := w.runner.ExecuteClaimed(ctx, claim.Run.ID, sink, claim.Lease); err != nil &&
				!errors.Is(err, ErrAlreadyRunning) &&
				!errors.Is(err, ErrRunPaused) &&
				!errors.Is(err, ErrRunCancelled) &&
				!errors.Is(err, ErrRunTerminal) &&
				!errors.Is(err, context.Canceled) {
				w.logger.Error("durable worker run failed", "run_id", claim.Run.ID, "error", err)
			}
		}(claim)
	}
}

func (w *Worker) markInflight(runID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.inflight[runID]; exists {
		return false
	}
	w.inflight[runID] = struct{}{}
	return true
}

func (w *Worker) clearInflight(runID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.inflight, runID)
}

func (w *Worker) activeCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.inflight)
}
