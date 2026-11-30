package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/tools"
)

type scriptedLLMClient struct {
	turns [][]llm.StreamEvent
	idx   int
}

func (c *scriptedLLMClient) Stream(_ context.Context, _ *llm.ChatRequest) (<-chan llm.StreamEvent, error) {
	ch := make(chan llm.StreamEvent, 16)
	var evs []llm.StreamEvent
	if c.idx < len(c.turns) {
		evs = c.turns[c.idx]
		c.idx++
	}
	go func() {
		defer close(ch)
		for _, ev := range evs {
			ch <- ev
		}
	}()
	return ch, nil
}

func TestRunner_DurableRunStore_ModelToolAndTrace(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "note.txt"), []byte("hello zyhive durable runtime"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := run.Open(t.TempDir())
	if err != nil {
		t.Fatalf("run.Open: %v", err)
	}
	defer store.Close()

	client := &scriptedLLMClient{
		turns: [][]llm.StreamEvent{
			{
				{Type: llm.EventUsage, Usage: &llm.Usage{InputTokens: 300, OutputTokens: 50, CacheReadTokens: 1200, CacheWriteTokens: 100}},
				{Type: llm.EventToolCall, ToolCall: &llm.ToolCall{ID: "tc-1", Name: "read", Input: json.RawMessage(`{"path":"note.txt"}`)}},
				{Type: llm.EventStop, StopReason: "tool_use"},
			},
			{
				{Type: llm.EventUsage, Usage: &llm.Usage{InputTokens: 150, OutputTokens: 30, CacheReadTokens: 1500}},
				{Type: llm.EventTextDelta, Text: "Read complete: hello zyhive durable runtime"},
				{Type: llm.EventStop, StopReason: "end_turn"},
			},
		},
	}

	reg := tools.New(ws, ws, "dev-agent")
	r := New(Config{
		AgentID:       "dev-agent",
		WorkspaceDir:  ws,
		Model:         "anthropic/claude-sonnet-4-6",
		Provider:      "anthropic",
		SessionID:     "ses-durable",
		LLM:           client,
		Tools:         reg,
		SupportsTools: true,
		RunStore:      store,
		RunSource:     "chat",
	})

	var doneEv RunEvent
	for ev := range r.Run(context.Background(), "read note.txt") {
		if ev.Type == "error" {
			t.Fatalf("unexpected runner error: %v", ev.Error)
		}
		if ev.Type == "done" {
			doneEv = ev
		}
	}
	if doneEv.RunID == "" {
		t.Fatal("expected non-empty RunID on done event")
	}

	detail, err := store.GetRun(doneEv.RunID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if detail.Run.Status != run.StatusSucceeded {
		t.Fatalf("status=%s, want succeeded", detail.Run.Status)
	}
	if detail.Run.InputTokens != 450 || detail.Run.OutputTokens != 80 || detail.Run.CacheReadTokens != 2700 {
		t.Fatalf("unexpected token totals: %+v", detail.Run)
	}
	if detail.Run.CostUSD <= 0 {
		t.Fatalf("expected positive costUsd, got %f", detail.Run.CostUSD)
	}
	if len(detail.Steps) != 3 {
		t.Fatalf("expected 3 steps (model -> tool -> model), got %d: %+v", len(detail.Steps), detail.Steps)
	}
	if detail.Steps[0].Kind != "model" || detail.Steps[1].Kind != "tool" || detail.Steps[1].Name != "read" || detail.Steps[2].Kind != "model" {
		t.Fatalf("unexpected step kinds/order: %+v", detail.Steps)
	}
	if detail.Checkpoint == nil || detail.Checkpoint.StepSeq < 3 {
		t.Fatalf("expected checkpoint at step >= 3, got %+v", detail.Checkpoint)
	}

	spans, err := store.ExportOTelTrace(doneEv.RunID)
	if err != nil {
		t.Fatalf("ExportOTelTrace: %v", err)
	}
	if len(spans) != 4 {
		t.Fatalf("expected 4 OTel spans (1 root + 3 steps), got %d", len(spans))
	}
}

func TestRunner_DurableRunStore_RecordsFailure(t *testing.T) {
	ws := t.TempDir()
	store, err := run.Open(t.TempDir())
	if err != nil {
		t.Fatalf("run.Open: %v", err)
	}
	defer store.Close()

	client := &scriptedLLMClient{
		turns: [][]llm.StreamEvent{
			{
				{Type: llm.EventError, Err: errors.New("upstream 400 invalid request")},
			},
		},
	}

	r := New(Config{
		AgentID:       "dev-agent",
		WorkspaceDir:  ws,
		Model:         "openai/gpt-5.4",
		Provider:      "openai",
		LLM:           client,
		Tools:         tools.New(ws, ws, "dev-agent"),
		SupportsTools: false,
		RunStore:      store,
		RunSource:     "cron",
	})

	var gotErr error
	for ev := range r.Run(context.Background(), "failing prompt") {
		if ev.Type == "error" {
			gotErr = ev.Error
		}
	}
	if gotErr == nil {
		t.Fatal("expected error event")
	}

	runs, stats, err := store.ListRuns(run.ListFilter{AgentID: "dev-agent", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != run.StatusFailed || stats.Failed != 1 {
		t.Fatalf("expected 1 failed run, got runs=%+v stats=%+v", runs, stats)
	}
	if runs[0].Source != "cron" {
		t.Fatalf("source=%q, want cron", runs[0].Source)
	}
}
