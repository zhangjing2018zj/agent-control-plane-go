// Package persistence 提供数据库无关的持久化抽象，支撑可恢复的 Durable Agent。
//
// 支持 SQLite / PostgreSQL / MySQL·MariaDB，统一存储 Session、Run、Message、
// Checkpoint、Event 与 Approval，供 runtime 与 HTTP API 复用。
package persistence

import (
	"context"
	"errors"
)

// Driver 标识底层 SQL 驱动。
type Driver string

const (
	DriverSQLite   Driver = "sqlite"
	DriverMariaDB  Driver = "mariadb"
	DriverMySQL    Driver = "mysql"
	DriverPostgres Driver = "postgres"
)

// ErrNotFound 表示查询目标记录不存在。
var ErrNotFound = errors.New("persistence record not found")
var ErrLeaseHeld = errors.New("run lease is held by another worker")
var ErrLeaseLost = errors.New("run lease was lost")

// RunStatus 是一次 durable run 的生命周期状态。
type RunStatus string

const (
	RunPending         RunStatus = "pending"
	RunRunning         RunStatus = "running"
	RunPaused          RunStatus = "paused"
	RunWaitingApproval RunStatus = "waiting_approval"
	RunCompleted       RunStatus = "completed"
	RunFailed          RunStatus = "failed"
	RunCancelled       RunStatus = "cancelled"
)

// Session 聚合同一用户/话题下的多次 Run。
type Session struct {
	ID        string
	UserID    string
	Title     string
	CreatedAt int64
	UpdatedAt int64
}

// Run 是一次可暂停、恢复、取消的 Agent 执行记录。
type Run struct {
	ID           string
	SessionID    string
	Model        string
	Status       RunStatus
	Step         int
	InputTokens  int
	OutputTokens int
	Error        string
	CreatedAt    int64
	UpdatedAt    int64
}

// Message 是 Run 上下文中的一条对话/工具消息。
type Message struct {
	ID            string
	RunID         string
	Sequence      int
	Role          string
	Content       string
	Name          string
	ToolCallID    string
	ToolCallsJSON string
	CreatedAt     int64
}

// Checkpoint 保存某一时刻的完整运行状态 JSON，用于恢复。
type Checkpoint struct {
	ID        string
	RunID     string
	Sequence  int
	StateJSON string
	CreatedAt int64
}

// Event 是可回放的运行事件（如 assistant_delta、tool_start）。
type Event struct {
	ID        string
	RunID     string
	Sequence  int64
	Type      string
	DataJSON  string
	CreatedAt int64
}

// ApprovalStatus 描述高风险工具审批结果。
type ApprovalStatus string

const (
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalRejected ApprovalStatus = "rejected"
)

// Approval 记录一次工具调用的人工审批请求。
type Approval struct {
	ID          string
	RunID       string
	ToolCallID  string
	Status      ApprovalStatus
	Reason      string
	RequestedAt int64
	DecidedAt   int64
}

type Lease struct {
	RunID       string
	WorkerID    string
	Token       string
	ExpiresAt   int64
	HeartbeatAt int64
}

type ClaimedRun struct {
	Run   Run
	Lease Lease
}

// Store 是持久化层的统一接口；SQLStore 是当前实现。
type Store interface {
	Ping(context.Context) error
	Migrate(context.Context) error
	Close() error

	CreateSession(context.Context, Session) error
	GetSession(context.Context, string) (Session, error)

	CreateRun(context.Context, Run) error
	GetRun(context.Context, string) (Run, error)
	UpdateRun(context.Context, Run) error
	ListRuns(context.Context, string, int) ([]Run, error)
	ListRunnableRuns(context.Context, int64, int) ([]Run, error)
	ClaimRuns(context.Context, string, int64, int64, int) ([]ClaimedRun, error)

	AppendMessage(context.Context, Message) error
	ListMessages(context.Context, string) ([]Message, error)

	SaveCheckpoint(context.Context, Checkpoint) error
	LatestCheckpoint(context.Context, string) (Checkpoint, error)
	ListCheckpoints(context.Context, string) ([]Checkpoint, error)

	AppendEvent(context.Context, Event) error
	AppendEvents(context.Context, []Event) error
	ListEvents(context.Context, string, int64) ([]Event, error)

	CreateApproval(context.Context, Approval) error
	GetApproval(context.Context, string) (Approval, error)
	DecideApproval(context.Context, string, ApprovalStatus, int64) error

	TryAcquireLease(context.Context, Lease, int64) error
	RenewLease(context.Context, string, string, string, int64, int64) error
	ReleaseLease(context.Context, string, string) error
	GetLease(context.Context, string) (Lease, error)
}
