package runtime

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
)

func TestWorkerClaimsAndCompletesRun(t *testing.T) {
	store := testStore(t)
	runner := NewDurableRunner(finalClient{}, agent.NewRegistry(), store, 3)
	run, err := runner.Start(context.Background(), StartRequest{Model: "test-model", Message: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	worker := NewWorker(
		runner,
		store,
		WorkerConfig{Concurrency: 2, PollInterval: 5 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		time.Sleep(10 * time.Millisecond)
		current, err := store.GetRun(context.Background(), run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status == persistence.RunCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not complete, status = %s", current.Status)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}
