package run

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested Run does not exist.
var ErrNotFound = errors.New("run not found")

// Store persists Runs, Steps, and Checkpoints in a local WAL-mode SQLite database.
type Store struct {
	db   *sql.DB
	path string
	mu   sync.Mutex
}

// Open opens (and migrates) the SQLite runtime database at dir/runs.db.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create run store dir: %w", err)
	}
	dbPath := filepath.Join(dir, "runs.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite run store: %w", err)
	}
	// Single-connection pool guarantees serialized writes without SQLITE_BUSY races.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure sqlite (%s): %w", pragma, err)
		}
	}

	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0o600)
	return &Store{db: db, path: dbPath}, nil
}

func migrate(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS runs (
	id                 TEXT PRIMARY KEY,
	agent_id           TEXT NOT NULL,
	session_id         TEXT NOT NULL DEFAULT '',
	source             TEXT NOT NULL DEFAULT 'chat',
	provider           TEXT NOT NULL DEFAULT '',
	model              TEXT NOT NULL DEFAULT '',
	prompt             TEXT NOT NULL DEFAULT '',
	status             TEXT NOT NULL,
	input_tokens       INTEGER NOT NULL DEFAULT 0,
	output_tokens      INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
	cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	cost_usd           REAL NOT NULL DEFAULT 0,
	error_message      TEXT NOT NULL DEFAULT '',
	started_at         INTEGER NOT NULL,
	finished_at        INTEGER NOT NULL DEFAULT 0,
	duration_ms        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_runs_started_at ON runs(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_agent_started ON runs(agent_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_status ON runs(status);

CREATE TABLE IF NOT EXISTS steps (
	id                TEXT PRIMARY KEY,
	run_id            TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
	seq               INTEGER NOT NULL,
	kind              TEXT NOT NULL,
	name              TEXT NOT NULL,
	status            TEXT NOT NULL,
	input_preview     TEXT NOT NULL DEFAULT '',
	output_preview    TEXT NOT NULL DEFAULT '',
	input_tokens      INTEGER NOT NULL DEFAULT 0,
	output_tokens     INTEGER NOT NULL DEFAULT 0,
	cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	error_message     TEXT NOT NULL DEFAULT '',
	started_at        INTEGER NOT NULL,
	finished_at       INTEGER NOT NULL DEFAULT 0,
	duration_ms       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_steps_run_seq ON steps(run_id, seq ASC);

CREATE TABLE IF NOT EXISTS checkpoints (
	run_id     TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
	step_seq   INTEGER NOT NULL,
	state_json TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("migrate run store: %w", err)
	}
	return nil
}

// Close cleanly shuts down the SQLite handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// RecoverInterrupted marks any runs left in running/waiting_approval state from
// a previous crash or restart as interrupted so operators can inspect and retry.
func (s *Store) RecoverInterrupted() (int64, error) {
	if s == nil {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := nowMs()
	res, err := s.db.Exec(
		`UPDATE runs
		 SET status = ?, error_message = CASE WHEN error_message = '' THEN 'interrupted by server restart' ELSE error_message END,
		     finished_at = ?, duration_ms = CASE WHEN started_at > 0 THEN ? - started_at ELSE 0 END
		 WHERE status IN (?, ?)`,
		string(StatusInterrupted), now, now, string(StatusRunning), string(StatusWaitingApproval),
	)
	if err != nil {
		return 0, err
	}
	_, _ = s.db.Exec(
		`UPDATE steps
		 SET status = 'failed', error_message = CASE WHEN error_message = '' THEN 'interrupted by server restart' ELSE error_message END,
		     finished_at = ?, duration_ms = CASE WHEN started_at > 0 THEN ? - started_at ELSE 0 END
		 WHERE status IN ('running', 'waiting')`,
		now, now,
	)
	return res.RowsAffected()
}

// CreateRun inserts a new durable Run record.
func (s *Store) CreateRun(r Run) error {
	if s == nil {
		return nil
	}
	if r.StartedAt == 0 {
		r.StartedAt = nowMs()
	}
	if r.Status == "" {
		r.Status = StatusRunning
	}
	if r.Source == "" {
		r.Source = "chat"
	}
	r.Prompt = truncatePreview(r.Prompt, 4000)

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO runs (id, agent_id, session_id, source, provider, model, prompt, status, started_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.AgentID, r.SessionID, r.Source, r.Provider, r.Model, r.Prompt, string(r.Status), r.StartedAt,
	)
	return err
}

// FinishRun transitions a Run to its terminal status and persists final token
// counts, cache savings, cost, duration, and any error.
func (s *Store) FinishRun(id string, status Status, inTok, outTok, cacheRead, cacheWrite int, costUSD float64, errMsg string) error {
	if s == nil || id == "" {
		return nil
	}
	now := nowMs()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`UPDATE runs
		 SET status = ?, input_tokens = ?, output_tokens = ?, cache_read_tokens = ?, cache_write_tokens = ?,
		     cost_usd = ?, error_message = ?, finished_at = ?,
		     duration_ms = CASE WHEN started_at > 0 THEN MAX(0, ? - started_at) ELSE 0 END
		 WHERE id = ?`,
		string(status), inTok, outTok, cacheRead, cacheWrite, costUSD, truncatePreview(errMsg, 2000), now, now, id,
	)
	return err
}

// StartStep records the beginning of a Step inside a Run.
func (s *Store) StartStep(st Step) error {
	if s == nil {
		return nil
	}
	if st.StartedAt == 0 {
		st.StartedAt = nowMs()
	}
	if st.Status == "" {
		st.Status = "running"
	}
	st.InputPreview = truncatePreview(st.InputPreview, 2000)

	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO steps (id, run_id, seq, kind, name, status, input_preview, started_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		st.ID, st.RunID, st.Seq, st.Kind, st.Name, st.Status, st.InputPreview, st.StartedAt,
	)
	return err
}

// FinishStep updates a Step upon completion or failure.
func (s *Store) FinishStep(id, status, outputPreview string, inTok, outTok, cacheRead int, errMsg string) error {
	if s == nil || id == "" {
		return nil
	}
	now := nowMs()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`UPDATE steps
		 SET status = ?, output_preview = ?, input_tokens = ?, output_tokens = ?, cache_read_tokens = ?,
		     error_message = ?, finished_at = ?,
		     duration_ms = CASE WHEN started_at > 0 THEN MAX(0, ? - started_at) ELSE 0 END
		 WHERE id = ?`,
		status, truncatePreview(outputPreview, 2000), inTok, outTok, cacheRead, truncatePreview(errMsg, 1000), now, now, id,
	)
	return err
}

// SaveCheckpoint persists the latest resumable state for a Run.
func (s *Store) SaveCheckpoint(runID string, stepSeq int, state any) error {
	if s == nil || runID == "" {
		return nil
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(
		`INSERT INTO checkpoints (run_id, step_seq, state_json, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(run_id) DO UPDATE SET step_seq=excluded.step_seq, state_json=excluded.state_json, updated_at=excluded.updated_at`,
		runID, stepSeq, string(raw), nowMs(),
	)
	return err
}

// GetRun returns the Run, all ordered Steps, and latest Checkpoint.
func (s *Store) GetRun(id string) (*RunDetail, error) {
	if s == nil {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var r Run
	var statusStr string
	err := s.db.QueryRow(
		`SELECT id, agent_id, session_id, source, provider, model, prompt, status,
		        input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
		        cost_usd, error_message, started_at, finished_at, duration_ms
		 FROM runs WHERE id = ?`, id,
	).Scan(
		&r.ID, &r.AgentID, &r.SessionID, &r.Source, &r.Provider, &r.Model, &r.Prompt, &statusStr,
		&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens,
		&r.CostUSD, &r.Error, &r.StartedAt, &r.FinishedAt, &r.DurationMs,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Status = Status(statusStr)

	rows, err := s.db.Query(
		`SELECT id, run_id, seq, kind, name, status, input_preview, output_preview,
		        input_tokens, output_tokens, cache_read_tokens, error_message,
		        started_at, finished_at, duration_ms
		 FROM steps WHERE run_id = ? ORDER BY seq ASC, started_at ASC`, id,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	steps := make([]Step, 0)
	for rows.Next() {
		var st Step
		if err := rows.Scan(
			&st.ID, &st.RunID, &st.Seq, &st.Kind, &st.Name, &st.Status, &st.InputPreview, &st.OutputPreview,
			&st.InputTokens, &st.OutputTokens, &st.CacheReadTokens, &st.Error,
			&st.StartedAt, &st.FinishedAt, &st.DurationMs,
		); err != nil {
			return nil, err
		}
		steps = append(steps, st)
	}

	var cp Checkpoint
	var cpPtr *Checkpoint
	cpErr := s.db.QueryRow(
		`SELECT run_id, step_seq, state_json, updated_at FROM checkpoints WHERE run_id = ?`, id,
	).Scan(&cp.RunID, &cp.StepSeq, &cp.StateJSON, &cp.UpdatedAt)
	if cpErr == nil {
		cpPtr = &cp
	}

	return &RunDetail{Run: r, Steps: steps, Checkpoint: cpPtr}, nil
}

// ListRuns returns filtered runs ordered newest-first plus aggregated summary stats.
func (s *Store) ListRuns(f ListFilter) ([]Run, SummaryStats, error) {
	if s == nil {
		return []Run{}, SummaryStats{}, nil
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	var where []string
	var args []any
	if strings.TrimSpace(f.AgentID) != "" {
		where = append(where, "agent_id = ?")
		args = append(args, strings.TrimSpace(f.AgentID))
	}
	if strings.TrimSpace(f.SessionID) != "" {
		where = append(where, "session_id = ?")
		args = append(args, strings.TrimSpace(f.SessionID))
	}
	if strings.TrimSpace(f.Status) != "" {
		where = append(where, "status = ?")
		args = append(args, strings.TrimSpace(f.Status))
	}

	query := `SELECT id, agent_id, session_id, source, provider, model, prompt, status,
	                 input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
	                 cost_usd, error_message, started_at, finished_at, duration_ms
	          FROM runs`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY started_at DESC LIMIT ?"
	args = append(args, limit)

	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, SummaryStats{}, err
	}
	defer rows.Close()

	runs := make([]Run, 0)
	var stats SummaryStats
	var totalDurationMs int64
	var completedCount int64

	for rows.Next() {
		var r Run
		var statusStr string
		if err := rows.Scan(
			&r.ID, &r.AgentID, &r.SessionID, &r.Source, &r.Provider, &r.Model, &r.Prompt, &statusStr,
			&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens,
			&r.CostUSD, &r.Error, &r.StartedAt, &r.FinishedAt, &r.DurationMs,
		); err != nil {
			return nil, SummaryStats{}, err
		}
		r.Status = Status(statusStr)
		runs = append(runs, r)

		stats.TotalRuns++
		switch r.Status {
		case StatusSucceeded:
			stats.Succeeded++
		case StatusFailed:
			stats.Failed++
		case StatusInterrupted:
			stats.Interrupted++
		case StatusRunning, StatusWaitingApproval, StatusQueued:
			stats.Running++
		}
		stats.TotalCostUSD += r.CostUSD
		stats.TotalInputTokens += int64(r.InputTokens)
		stats.TotalOutputTokens += int64(r.OutputTokens)
		stats.TotalCacheReadTokens += int64(r.CacheReadTokens)
		if r.DurationMs > 0 {
			totalDurationMs += r.DurationMs
			completedCount++
		}
	}

	if completedCount > 0 {
		stats.AvgDurationMs = totalDurationMs / completedCount
	}
	totalPrompt := stats.TotalInputTokens + stats.TotalCacheReadTokens
	if totalPrompt > 0 {
		stats.CacheHitRate = float64(stats.TotalCacheReadTokens) / float64(totalPrompt)
	}
	return runs, stats, nil
}

// ExportOTelTrace converts a durable Run and its Steps into OpenTelemetry GenAI
// spans ready for local visualization or OTLP export.
func (s *Store) ExportOTelTrace(runID string) ([]OTelSpan, error) {
	detail, err := s.GetRun(runID)
	if err != nil {
		return nil, err
	}
	traceID := stableHexID("trace:"+detail.Run.ID, 16)
	rootSpanID := stableHexID("root:"+detail.Run.ID, 8)

	rootEnd := detail.Run.FinishedAt
	if rootEnd == 0 {
		rootEnd = detail.Run.StartedAt + detail.Run.DurationMs
	}
	spans := make([]OTelSpan, 0, len(detail.Steps)+1)
	spans = append(spans, OTelSpan{
		TraceID:           traceID,
		SpanID:            rootSpanID,
		Name:              "zyhive.run " + detail.Run.AgentID,
		Kind:              "SERVER",
		StartTimeUnixNano: detail.Run.StartedAt * 1_000_000,
		EndTimeUnixNano:   rootEnd * 1_000_000,
		Status:            string(detail.Run.Status),
		Attributes: map[string]any{
			"zyhive.run.id":                  detail.Run.ID,
			"zyhive.agent.id":                detail.Run.AgentID,
			"zyhive.session.id":              detail.Run.SessionID,
			"zyhive.source":                  detail.Run.Source,
			"gen_ai.system":                  detail.Run.Provider,
			"gen_ai.request.model":           detail.Run.Model,
			"gen_ai.usage.input_tokens":      detail.Run.InputTokens,
			"gen_ai.usage.output_tokens":     detail.Run.OutputTokens,
			"gen_ai.usage.cache_read_tokens": detail.Run.CacheReadTokens,
			"zyhive.cost_usd":                detail.Run.CostUSD,
		},
	})

	for _, st := range detail.Steps {
		endMs := st.FinishedAt
		if endMs == 0 {
			endMs = st.StartedAt + st.DurationMs
		}
		attrs := map[string]any{
			"zyhive.step.kind": st.Kind,
			"zyhive.step.seq":  st.Seq,
		}
		if st.InputTokens > 0 {
			attrs["gen_ai.usage.input_tokens"] = st.InputTokens
		}
		if st.OutputTokens > 0 {
			attrs["gen_ai.usage.output_tokens"] = st.OutputTokens
		}
		if st.CacheReadTokens > 0 {
			attrs["gen_ai.usage.cache_read_tokens"] = st.CacheReadTokens
		}
		if st.Error != "" {
			attrs["error.message"] = st.Error
		}
		spans = append(spans, OTelSpan{
			TraceID:           traceID,
			SpanID:            stableHexID("step:"+st.ID, 8),
			ParentSpanID:      rootSpanID,
			Name:              fmt.Sprintf("zyhive.%s %s", st.Kind, st.Name),
			Kind:              "INTERNAL",
			StartTimeUnixNano: st.StartedAt * 1_000_000,
			EndTimeUnixNano:   endMs * 1_000_000,
			Status:            st.Status,
			Attributes:        attrs,
		})
	}
	return spans, nil
}

func stableHexID(seed string, numBytes int) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:numBytes])
}
