package persistence

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS agent_sessions (
		id VARCHAR(64) PRIMARY KEY,
		user_id VARCHAR(128) NOT NULL,
		title TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		updated_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS agent_runs (
		id VARCHAR(64) PRIMARY KEY,
		session_id VARCHAR(64) NOT NULL,
		model VARCHAR(128) NOT NULL,
		status VARCHAR(32) NOT NULL,
		step INTEGER NOT NULL,
		input_tokens INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		error TEXT,
		created_at BIGINT NOT NULL,
		updated_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS agent_messages (
		id VARCHAR(64) PRIMARY KEY,
		run_id VARCHAR(64) NOT NULL,
		sequence INTEGER NOT NULL,
		role VARCHAR(32) NOT NULL,
		content TEXT,
		name VARCHAR(128),
		tool_call_id VARCHAR(128),
		tool_calls_json TEXT,
		created_at BIGINT NOT NULL,
		UNIQUE (run_id, sequence)
	)`,
	`CREATE TABLE IF NOT EXISTS agent_checkpoints (
		id VARCHAR(64) PRIMARY KEY,
		run_id VARCHAR(64) NOT NULL,
		sequence INTEGER NOT NULL,
		state_json TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		UNIQUE (run_id, sequence)
	)`,
	`CREATE TABLE IF NOT EXISTS agent_events (
		id VARCHAR(64) PRIMARY KEY,
		run_id VARCHAR(64) NOT NULL,
		sequence BIGINT NOT NULL,
		type VARCHAR(64) NOT NULL,
		data_json TEXT NOT NULL,
		created_at BIGINT NOT NULL,
		UNIQUE (run_id, sequence)
	)`,
	`CREATE TABLE IF NOT EXISTS agent_approvals (
		id VARCHAR(64) PRIMARY KEY,
		run_id VARCHAR(64) NOT NULL,
		tool_call_id VARCHAR(128) NOT NULL,
		status VARCHAR(32) NOT NULL,
		reason TEXT,
		requested_at BIGINT NOT NULL,
		decided_at BIGINT NOT NULL,
		UNIQUE (run_id, tool_call_id)
	)`,
	`CREATE TABLE IF NOT EXISTS agent_run_leases (
		run_id VARCHAR(64) PRIMARY KEY,
		worker_id VARCHAR(128) NOT NULL,
		lease_token VARCHAR(128) NOT NULL,
		expires_at BIGINT NOT NULL,
		heartbeat_at BIGINT NOT NULL
	)`,
}
