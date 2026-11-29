package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Config 描述打开 SQLStore 所需的驱动与连接池参数。
type Config struct {
	Driver          Driver
	DSN             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime int
}

// SQLStore 基于 database/sql 实现 Store，通过占位符适配多驱动。
type SQLStore struct {
	db     *sql.DB
	driver Driver
}

// Open 打开数据库连接并 Ping；调用方通常接着执行 Migrate。
func Open(ctx context.Context, config Config) (*SQLStore, error) {
	driverName, err := sqlDriverName(config.Driver)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.DSN) == "" {
		return nil, errors.New("database DSN is required")
	}
	db, err := sql.Open(driverName, config.DSN)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if config.MaxOpenConns > 0 {
		db.SetMaxOpenConns(config.MaxOpenConns)
	}
	if config.MaxIdleConns > 0 {
		db.SetMaxIdleConns(config.MaxIdleConns)
	}
	store := &SQLStore{db: db, driver: config.Driver}
	if err := store.Ping(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func sqlDriverName(driver Driver) (string, error) {
	switch driver {
	case DriverSQLite:
		return "sqlite", nil
	case DriverPostgres:
		return "pgx", nil
	case DriverMySQL, DriverMariaDB:
		return "mysql", nil
	default:
		return "", fmt.Errorf("unsupported database driver %q", driver)
	}
}

// Ping 检查数据库连通性。
func (s *SQLStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close 关闭底层连接池。
func (s *SQLStore) Close() error {
	return s.db.Close()
}

func (s *SQLStore) DB() *sql.DB {
	return s.db
}

// Migrate 应用内置 schema（幂等建表）。
func (s *SQLStore) Migrate(ctx context.Context) error {
	for _, statement := range schemaStatements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply schema: %w", err)
		}
	}
	return nil
}

func (s *SQLStore) CreateSession(ctx context.Context, session Session) error {
	_, err := s.db.ExecContext(ctx, s.query(`
		INSERT INTO agent_sessions (id, user_id, title, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`),
		session.ID, session.UserID, session.Title, session.CreatedAt, session.UpdatedAt,
	)
	return err
}

func (s *SQLStore) GetSession(ctx context.Context, id string) (Session, error) {
	var session Session
	err := s.db.QueryRowContext(ctx, s.query(`
		SELECT id, user_id, title, created_at, updated_at
		FROM agent_sessions WHERE id = ?`), id,
	).Scan(&session.ID, &session.UserID, &session.Title, &session.CreatedAt, &session.UpdatedAt)
	return session, normalizeNotFound(err)
}

func (s *SQLStore) CreateRun(ctx context.Context, run Run) error {
	_, err := s.db.ExecContext(ctx, s.query(`
		INSERT INTO agent_runs (
			id, session_id, model, status, step, input_tokens, output_tokens, error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		run.ID, run.SessionID, run.Model, run.Status, run.Step, run.InputTokens,
		run.OutputTokens, run.Error, run.CreatedAt, run.UpdatedAt,
	)
	return err
}

func (s *SQLStore) GetRun(ctx context.Context, id string) (Run, error) {
	var run Run
	err := s.db.QueryRowContext(ctx, s.query(`
		SELECT id, session_id, model, status, step, input_tokens, output_tokens, error, created_at, updated_at
		FROM agent_runs WHERE id = ?`), id,
	).Scan(
		&run.ID, &run.SessionID, &run.Model, &run.Status, &run.Step, &run.InputTokens,
		&run.OutputTokens, &run.Error, &run.CreatedAt, &run.UpdatedAt,
	)
	return run, normalizeNotFound(err)
}

func (s *SQLStore) UpdateRun(ctx context.Context, run Run) error {
	result, err := s.db.ExecContext(ctx, s.query(`
		UPDATE agent_runs
		SET model = ?, status = ?, step = ?, input_tokens = ?, output_tokens = ?, error = ?, updated_at = ?
		WHERE id = ?`),
		run.Model, run.Status, run.Step, run.InputTokens, run.OutputTokens,
		run.Error, run.UpdatedAt, run.ID,
	)
	return affectOne(result, err)
}

func (s *SQLStore) ListRuns(ctx context.Context, sessionID string, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT id, session_id, model, status, step, input_tokens, output_tokens, error, created_at, updated_at
		FROM agent_runs WHERE session_id = ? ORDER BY created_at DESC LIMIT ?`),
		sessionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]Run, 0)
	for rows.Next() {
		var run Run
		if err := rows.Scan(
			&run.ID, &run.SessionID, &run.Model, &run.Status, &run.Step,
			&run.InputTokens, &run.OutputTokens, &run.Error, &run.CreatedAt, &run.UpdatedAt,
		); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func (s *SQLStore) ListRunnableRuns(ctx context.Context, now int64, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT r.id, r.session_id, r.model, r.status, r.step, r.input_tokens, r.output_tokens,
		       r.error, r.created_at, r.updated_at
		FROM agent_runs r
		LEFT JOIN agent_run_leases l ON l.run_id = r.id
		WHERE r.status IN (?, ?) AND (l.run_id IS NULL OR l.expires_at <= ?)
		ORDER BY r.created_at LIMIT ?`),
		string(RunPending), string(RunRunning), now, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := make([]Run, 0)
	for rows.Next() {
		var run Run
		if err := rows.Scan(
			&run.ID, &run.SessionID, &run.Model, &run.Status, &run.Step,
			&run.InputTokens, &run.OutputTokens, &run.Error, &run.CreatedAt, &run.UpdatedAt,
		); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func (s *SQLStore) ClaimRuns(
	ctx context.Context,
	workerID string,
	now, expiresAt int64,
	limit int,
) ([]ClaimedRun, error) {
	if limit <= 0 {
		limit = 20
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	query := `
		SELECT r.id, r.session_id, r.model, r.status, r.step, r.input_tokens, r.output_tokens,
		       r.error, r.created_at, r.updated_at
		FROM agent_runs r
		LEFT JOIN agent_run_leases l ON l.run_id = r.id
		WHERE r.status IN (?, ?) AND (l.run_id IS NULL OR l.expires_at <= ?)
		ORDER BY r.created_at LIMIT ?`
	if s.driver != DriverSQLite {
		query += " FOR UPDATE SKIP LOCKED"
	}
	rows, err := tx.QueryContext(ctx, s.query(query),
		string(RunPending), string(RunRunning), now, limit,
	)
	if err != nil {
		return nil, err
	}
	runs := make([]Run, 0)
	for rows.Next() {
		var run Run
		if err := rows.Scan(
			&run.ID, &run.SessionID, &run.Model, &run.Status, &run.Step,
			&run.InputTokens, &run.OutputTokens, &run.Error, &run.CreatedAt, &run.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		runs = append(runs, run)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	claimed := make([]ClaimedRun, 0, len(runs))
	for _, run := range runs {
		if _, err := tx.ExecContext(ctx, s.query(`
			DELETE FROM agent_run_leases WHERE run_id = ? AND expires_at <= ?`), run.ID, now,
		); err != nil {
			return nil, err
		}
		lease := Lease{
			RunID: run.ID, WorkerID: workerID, Token: uuid.NewString(),
			ExpiresAt: expiresAt, HeartbeatAt: now,
		}
		if _, err := tx.ExecContext(ctx, s.query(`
			INSERT INTO agent_run_leases (run_id, worker_id, lease_token, expires_at, heartbeat_at)
			VALUES (?, ?, ?, ?, ?)`),
			lease.RunID, lease.WorkerID, lease.Token, lease.ExpiresAt, lease.HeartbeatAt,
		); err != nil {
			return nil, err
		}
		claimed = append(claimed, ClaimedRun{Run: run, Lease: lease})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claimed, nil
}

func (s *SQLStore) AppendMessage(ctx context.Context, message Message) error {
	_, err := s.db.ExecContext(ctx, s.query(`
		INSERT INTO agent_messages (
			id, run_id, sequence, role, content, name, tool_call_id, tool_calls_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		message.ID, message.RunID, message.Sequence, message.Role, message.Content,
		message.Name, message.ToolCallID, message.ToolCallsJSON, message.CreatedAt,
	)
	return err
}

func (s *SQLStore) ListMessages(ctx context.Context, runID string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT id, run_id, sequence, role, content, name, tool_call_id, tool_calls_json, created_at
		FROM agent_messages WHERE run_id = ? ORDER BY sequence`), runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		if err := rows.Scan(
			&message.ID, &message.RunID, &message.Sequence, &message.Role, &message.Content,
			&message.Name, &message.ToolCallID, &message.ToolCallsJSON, &message.CreatedAt,
		); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

func (s *SQLStore) SaveCheckpoint(ctx context.Context, checkpoint Checkpoint) error {
	_, err := s.db.ExecContext(ctx, s.query(`
		INSERT INTO agent_checkpoints (id, run_id, sequence, state_json, created_at)
		VALUES (?, ?, ?, ?, ?)`),
		checkpoint.ID, checkpoint.RunID, checkpoint.Sequence, checkpoint.StateJSON, checkpoint.CreatedAt,
	)
	return err
}

func (s *SQLStore) LatestCheckpoint(ctx context.Context, runID string) (Checkpoint, error) {
	var checkpoint Checkpoint
	err := s.db.QueryRowContext(ctx, s.query(`
		SELECT id, run_id, sequence, state_json, created_at
		FROM agent_checkpoints WHERE run_id = ? ORDER BY sequence DESC LIMIT 1`), runID,
	).Scan(&checkpoint.ID, &checkpoint.RunID, &checkpoint.Sequence, &checkpoint.StateJSON, &checkpoint.CreatedAt)
	return checkpoint, normalizeNotFound(err)
}

func (s *SQLStore) ListCheckpoints(ctx context.Context, runID string) ([]Checkpoint, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT id, run_id, sequence, state_json, created_at
		FROM agent_checkpoints WHERE run_id = ? ORDER BY sequence`), runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checkpoints := make([]Checkpoint, 0)
	for rows.Next() {
		var checkpoint Checkpoint
		if err := rows.Scan(&checkpoint.ID, &checkpoint.RunID, &checkpoint.Sequence, &checkpoint.StateJSON, &checkpoint.CreatedAt); err != nil {
			return nil, err
		}
		checkpoints = append(checkpoints, checkpoint)
	}
	return checkpoints, rows.Err()
}

func (s *SQLStore) AppendEvent(ctx context.Context, event Event) error {
	return s.AppendEvents(ctx, []Event{event})
}

func (s *SQLStore) AppendEvents(ctx context.Context, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statement, err := tx.PrepareContext(ctx, s.query(`
		INSERT INTO agent_events (id, run_id, sequence, type, data_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`))
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, event := range events {
		if _, err := statement.ExecContext(
			ctx, event.ID, event.RunID, event.Sequence, event.Type, event.DataJSON, event.CreatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLStore) ListEvents(ctx context.Context, runID string, afterSequence int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT id, run_id, sequence, type, data_json, created_at
		FROM agent_events WHERE run_id = ? AND sequence > ? ORDER BY sequence`),
		runID, afterSequence,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]Event, 0)
	for rows.Next() {
		var event Event
		if err := rows.Scan(&event.ID, &event.RunID, &event.Sequence, &event.Type, &event.DataJSON, &event.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *SQLStore) CreateApproval(ctx context.Context, approval Approval) error {
	_, err := s.db.ExecContext(ctx, s.query(`
		INSERT INTO agent_approvals (id, run_id, tool_call_id, status, reason, requested_at, decided_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`),
		approval.ID, approval.RunID, approval.ToolCallID, approval.Status,
		approval.Reason, approval.RequestedAt, approval.DecidedAt,
	)
	return err
}

func (s *SQLStore) GetApproval(ctx context.Context, id string) (Approval, error) {
	var approval Approval
	err := s.db.QueryRowContext(ctx, s.query(`
		SELECT id, run_id, tool_call_id, status, reason, requested_at, decided_at
		FROM agent_approvals WHERE id = ?`), id,
	).Scan(
		&approval.ID, &approval.RunID, &approval.ToolCallID, &approval.Status,
		&approval.Reason, &approval.RequestedAt, &approval.DecidedAt,
	)
	return approval, normalizeNotFound(err)
}

func (s *SQLStore) DecideApproval(
	ctx context.Context,
	id string,
	status ApprovalStatus,
	decidedAt int64,
) error {
	if status != ApprovalApproved && status != ApprovalRejected {
		return errors.New("approval status must be approved or rejected")
	}
	result, err := s.db.ExecContext(ctx, s.query(`
		UPDATE agent_approvals SET status = ?, decided_at = ?
		WHERE id = ? AND status = ?`),
		status, decidedAt, id, ApprovalPending,
	)
	return affectOne(result, err)
}

func (s *SQLStore) TryAcquireLease(ctx context.Context, lease Lease, now int64) error {
	if _, err := s.db.ExecContext(ctx, s.query(`
		DELETE FROM agent_run_leases WHERE run_id = ? AND expires_at <= ?`),
		lease.RunID, now,
	); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, s.query(`
		INSERT INTO agent_run_leases (run_id, worker_id, lease_token, expires_at, heartbeat_at)
		VALUES (?, ?, ?, ?, ?)`),
		lease.RunID, lease.WorkerID, lease.Token, lease.ExpiresAt, lease.HeartbeatAt,
	)
	if err == nil {
		return nil
	}
	existing, getErr := s.GetLease(ctx, lease.RunID)
	if getErr == nil && existing.ExpiresAt > now {
		return ErrLeaseHeld
	}
	return err
}

func (s *SQLStore) RenewLease(
	ctx context.Context,
	runID, workerID, token string,
	expiresAt, heartbeatAt int64,
) error {
	result, err := s.db.ExecContext(ctx, s.query(`
		UPDATE agent_run_leases
		SET expires_at = ?, heartbeat_at = ?
		WHERE run_id = ? AND worker_id = ? AND lease_token = ?`),
		expiresAt, heartbeatAt, runID, workerID, token,
	)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *SQLStore) ReleaseLease(ctx context.Context, runID, token string) error {
	_, err := s.db.ExecContext(ctx, s.query(`
		DELETE FROM agent_run_leases WHERE run_id = ? AND lease_token = ?`), runID, token)
	return err
}

func (s *SQLStore) GetLease(ctx context.Context, runID string) (Lease, error) {
	var lease Lease
	err := s.db.QueryRowContext(ctx, s.query(`
		SELECT run_id, worker_id, lease_token, expires_at, heartbeat_at
		FROM agent_run_leases WHERE run_id = ?`), runID,
	).Scan(&lease.RunID, &lease.WorkerID, &lease.Token, &lease.ExpiresAt, &lease.HeartbeatAt)
	return lease, normalizeNotFound(err)
}

func (s *SQLStore) query(query string) string {
	if s.driver != DriverPostgres {
		return query
	}
	var builder strings.Builder
	index := 1
	for _, character := range query {
		if character == '?' {
			builder.WriteByte('$')
			builder.WriteString(strconv.Itoa(index))
			index++
			continue
		}
		builder.WriteRune(character)
	}
	return builder.String()
}

func normalizeNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func affectOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}
