package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
)

type finalClient struct{}

func (finalClient) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{
		Model:   "test-model",
		Message: llm.Message{Role: "assistant", Content: "durable answer"},
		Usage:   llm.Usage{PromptTokens: 10, CompletionTokens: 5},
	}, nil
}

func testStore(t *testing.T) persistence.Store {
	t.Helper()
	store, err := persistence.Open(context.Background(), persistence.Config{
		Driver: persistence.DriverSQLite, DSN: "file:" + t.Name() + "?mode=memory&cache=shared", MaxOpenConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestDurableRunnerCompletesAndPersistsCheckpoint(t *testing.T) {
	store := testStore(t)
	runner := NewDurableRunner(finalClient{}, agent.NewRegistry(), store, 3)
	run, err := runner.Start(context.Background(), StartRequest{
		Model: "test-model", Message: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Execute(context.Background(), run.ID, nil); err != nil {
		t.Fatal(err)
	}
	state, err := runner.LatestState(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Answer != "durable answer" || state.Status != persistence.RunCompleted {
		t.Fatalf("state = %+v", state)
	}
	checkpoint, err := store.LatestCheckpoint(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(checkpoint.StateJSON, `"messages"`) {
		t.Fatalf("checkpoint duplicates message history: %s", checkpoint.StateJSON)
	}
	messages, err := store.ListMessages(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) < 3 {
		t.Fatalf("messages = %d", len(messages))
	}
}

func TestDurableRunnerPauseBeforeResume(t *testing.T) {
	store := testStore(t)
	runner := NewDurableRunner(finalClient{}, agent.NewRegistry(), store, 3)
	run, err := runner.Start(context.Background(), StartRequest{
		Model: "test-model", Message: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Pause(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	if err := runner.Execute(context.Background(), run.ID, nil); !errors.Is(err, ErrRunPaused) {
		t.Fatalf("execute error = %v, want ErrRunPaused", err)
	}
	if _, err := runner.Resume(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	if err := runner.Execute(context.Background(), run.ID, nil); err != nil {
		t.Fatal(err)
	}
}
