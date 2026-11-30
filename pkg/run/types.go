// Package run provides a durable SQLite-backed Run / Step / Checkpoint runtime
// ledger and OpenTelemetry-compatible Trace exporter for ZyHive agent turns.
package run

import "time"

// Status represents the lifecycle state of a durable Run.
type Status string

const (
	StatusQueued          Status = "queued"
	StatusRunning         Status = "running"
	StatusWaitingApproval Status = "waiting_approval"
	StatusSucceeded       Status = "succeeded"
	StatusFailed          Status = "failed"
	StatusInterrupted     Status = "interrupted"
	StatusCancelled       Status = "cancelled"
)

// Run captures one end-to-end agent turn or dispatched task execution.
type Run struct {
	ID               string  `json:"id"`
	AgentID          string  `json:"agentId"`
	SessionID        string  `json:"sessionId,omitempty"`
	Source           string  `json:"source"` // "chat" | "channel" | "cron" | "subagent" | "mcp"
	Provider         string  `json:"provider,omitempty"`
	Model            string  `json:"model,omitempty"`
	Prompt           string  `json:"prompt"`
	Status           Status  `json:"status"`
	InputTokens      int     `json:"inputTokens"`
	OutputTokens     int     `json:"outputTokens"`
	CacheReadTokens  int     `json:"cacheReadTokens"`
	CacheWriteTokens int     `json:"cacheWriteTokens"`
	CostUSD          float64 `json:"costUsd"`
	Error            string  `json:"error,omitempty"`
	StartedAt        int64   `json:"startedAt"`  // unix ms
	FinishedAt       int64   `json:"finishedAt"` // unix ms (0 if running)
	DurationMs       int64   `json:"durationMs"`
}

// Step captures one model call, tool invocation, approval wait, or compaction
// inside a Run.
type Step struct {
	ID              string `json:"id"`
	RunID           string `json:"runId"`
	Seq             int    `json:"seq"`
	Kind            string `json:"kind"` // "model" | "tool" | "approval" | "compaction"
	Name            string `json:"name"`
	Status          string `json:"status"` // "running" | "succeeded" | "failed" | "waiting"
	InputPreview    string `json:"inputPreview,omitempty"`
	OutputPreview   string `json:"outputPreview,omitempty"`
	InputTokens     int    `json:"inputTokens,omitempty"`
	OutputTokens    int    `json:"outputTokens,omitempty"`
	CacheReadTokens int    `json:"cacheReadTokens,omitempty"`
	Error           string `json:"error,omitempty"`
	StartedAt       int64  `json:"startedAt"`
	FinishedAt      int64  `json:"finishedAt"`
	DurationMs      int64  `json:"durationMs"`
}

// Checkpoint records resumable state at a step boundary within a Run.
type Checkpoint struct {
	RunID     string `json:"runId"`
	StepSeq   int    `json:"stepSeq"`
	StateJSON string `json:"stateJson"`
	UpdatedAt int64  `json:"updatedAt"`
}

// RunDetail bundles a Run with its ordered Steps and latest Checkpoint.
type RunDetail struct {
	Run        Run         `json:"run"`
	Steps      []Step      `json:"steps"`
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
}

// ListFilter filters Run list queries.
type ListFilter struct {
	AgentID   string
	SessionID string
	Status    string
	Limit     int
}

// SummaryStats aggregates recent operational health across Runs.
type SummaryStats struct {
	TotalRuns            int     `json:"totalRuns"`
	Succeeded            int     `json:"succeeded"`
	Failed               int     `json:"failed"`
	Interrupted          int     `json:"interrupted"`
	Running              int     `json:"running"`
	TotalCostUSD         float64 `json:"totalCostUsd"`
	TotalInputTokens     int64   `json:"totalInputTokens"`
	TotalOutputTokens    int64   `json:"totalOutputTokens"`
	TotalCacheReadTokens int64   `json:"totalCacheReadTokens"`
	CacheHitRate         float64 `json:"cacheHitRate"` // 0..1
	AvgDurationMs        int64   `json:"avgDurationMs"`
}

// OTelSpan represents an OpenTelemetry-compatible trace span (GenAI semantic
// conventions) exported from a durable Run and its Steps.
type OTelSpan struct {
	TraceID           string         `json:"traceId"`
	SpanID            string         `json:"spanId"`
	ParentSpanID      string         `json:"parentSpanId,omitempty"`
	Name              string         `json:"name"`
	Kind              string         `json:"kind"`
	StartTimeUnixNano int64          `json:"startTimeUnixNano"`
	EndTimeUnixNano   int64          `json:"endTimeUnixNano"`
	Status            string         `json:"status"`
	Attributes        map[string]any `json:"attributes,omitempty"`
}

func nowMs() int64 { return time.Now().UnixMilli() }

func truncatePreview(s string, max int) string {
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}
