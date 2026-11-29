package persistence

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestSQLStoreSQLite(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Config{
		Driver:       DriverSQLite,
		DSN:          "file:persistence_test?mode=memory&cache=shared",
		MaxOpenConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	if err := store.CreateSession(ctx, Session{
		ID: "session-1", UserID: "user-1", Title: "test", CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(ctx, Run{
		ID: "run-1", SessionID: "session-1", Model: "deepseek-chat",
		Status: RunPending, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	run, err := store.GetRun(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	run.Status = RunRunning
	run.Step = 1
	run.UpdatedAt = 2
	if err := store.UpdateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendMessage(ctx, Message{
		ID: "msg-1", RunID: "run-1", Sequence: 1, Role: "user", Content: "hello", CreatedAt: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCheckpoint(ctx, Checkpoint{
		ID: "cp-1", RunID: "run-1", Sequence: 1, StateJSON: `{"step":1}`, CreatedAt: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendEvent(ctx, Event{
		ID: "evt-1", RunID: "run-1", Sequence: 1, Type: "assistant_delta", DataJSON: `{"delta":"hi"}`, CreatedAt: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateApproval(ctx, Approval{
		ID: "approval-1", RunID: "run-1", ToolCallID: "call-1",
		Status: ApprovalPending, Reason: "refund", RequestedAt: 2,
	}); err != nil {
		t.Fatal(err)
	}

	messages, err := store.ListMessages(ctx, "run-1")
	if err != nil || len(messages) != 1 {
		t.Fatalf("messages = %+v, err = %v", messages, err)
	}
	checkpoint, err := store.LatestCheckpoint(ctx, "run-1")
	if err != nil || checkpoint.StateJSON != `{"step":1}` {
		t.Fatalf("checkpoint = %+v, err = %v", checkpoint, err)
	}
	events, err := store.ListEvents(ctx, "run-1", 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, err = %v", events, err)
	}
	if err := store.DecideApproval(ctx, "approval-1", ApprovalApproved, 3); err != nil {
		t.Fatal(err)
	}
	approval, err := store.GetApproval(ctx, "approval-1")
	if err != nil || approval.Status != ApprovalApproved {
		t.Fatalf("approval = %+v, err = %v", approval, err)
	}
}

func TestSQLStoreNotFound(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Config{Driver: DriverSQLite, DSN: "file:not_found?mode=memory&cache=shared", MaxOpenConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = store.GetRun(ctx, "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestRunLeaseAndRunnableQueue(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Config{
		Driver: DriverSQLite, DSN: "file:lease_test?mode=memory&cache=shared", MaxOpenConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, Session{ID: "s", UserID: "u", Title: "t", CreatedAt: 1, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(ctx, Run{ID: "r", SessionID: "s", Model: "m", Status: RunPending, CreatedAt: 1, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	runs, err := store.ListRunnableRuns(ctx, 10, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	first := Lease{RunID: "r", WorkerID: "worker-1", Token: "token-1", ExpiresAt: 20, HeartbeatAt: 10}
	if err := store.TryAcquireLease(ctx, first, 10); err != nil {
		t.Fatal(err)
	}
	if err := store.TryAcquireLease(ctx, Lease{
		RunID: "r", WorkerID: "worker-2", Token: "token-2", ExpiresAt: 30, HeartbeatAt: 10,
	}, 10); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("second lease error = %v, want ErrLeaseHeld", err)
	}
	if err := store.RenewLease(ctx, "r", "worker-2", "token-2", 30, 11); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("renew error = %v, want ErrLeaseLost", err)
	}
	if err := store.ReleaseLease(ctx, "r", "token-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.TryAcquireLease(ctx, Lease{
		RunID: "r", WorkerID: "worker-2", Token: "token-2", ExpiresAt: 30, HeartbeatAt: 11,
	}, 11); err != nil {
		t.Fatal(err)
	}
}

func TestClaimRunsIsExclusive(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, Config{
		Driver: DriverSQLite, DSN: "file:claim_test?mode=memory&cache=shared", MaxOpenConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, Session{ID: "s", UserID: "u", Title: "t", CreatedAt: 1, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"r1", "r2", "r3"} {
		if err := store.CreateRun(ctx, Run{ID: id, SessionID: "s", Model: "m", Status: RunPending, CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := store.ClaimRuns(ctx, "worker-1", 10, 20, 2)
	if err != nil || len(first) != 2 {
		t.Fatalf("first claims = %+v, err = %v", first, err)
	}
	second, err := store.ClaimRuns(ctx, "worker-2", 10, 20, 2)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claims = %+v, err = %v", second, err)
	}
	if second[0].Run.ID == first[0].Run.ID || second[0].Run.ID == first[1].Run.ID {
		t.Fatal("run was claimed by two workers")
	}
}

func TestMariaDBIntegration(t *testing.T) {
	dsn := os.Getenv("AGENT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("AGENT_TEST_MYSQL_DSN is not set")
	}
	ctx := context.Background()
	store, err := Open(ctx, Config{Driver: DriverMariaDB, DSN: dsn, MaxOpenConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	sessionID := "integration-session-" + strconv.FormatInt(now, 10)
	runID := "integration-run-" + strconv.FormatInt(now, 10)
	defer func() {
		_, _ = store.db.ExecContext(context.Background(), "DELETE FROM agent_approvals WHERE run_id = ?", runID)
		_, _ = store.db.ExecContext(context.Background(), "DELETE FROM agent_events WHERE run_id = ?", runID)
		_, _ = store.db.ExecContext(context.Background(), "DELETE FROM agent_checkpoints WHERE run_id = ?", runID)
		_, _ = store.db.ExecContext(context.Background(), "DELETE FROM agent_messages WHERE run_id = ?", runID)
		_, _ = store.db.ExecContext(context.Background(), "DELETE FROM agent_runs WHERE id = ?", runID)
		_, _ = store.db.ExecContext(context.Background(), "DELETE FROM agent_sessions WHERE id = ?", sessionID)
	}()
	if err := store.CreateSession(ctx, Session{ID: sessionID, UserID: "integration", Title: "test", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRun(ctx, Run{ID: runID, SessionID: sessionID, Model: "deepseek-chat", Status: RunPending, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	run, err := store.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	run.Status = RunRunning
	run.UpdatedAt = now + 1
	if err := store.UpdateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	claims, err := store.ClaimRuns(ctx, "integration-worker", now, now+30_000, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, claim := range claims {
		if claim.Run.ID == runID {
			found = true
			if err := store.ReleaseLease(ctx, runID, claim.Lease.Token); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatal("MariaDB claim did not return the test run")
	}
}
