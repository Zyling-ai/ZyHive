package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/tools"
)

type failingStreamLLM struct {
	err error
}

func (f *failingStreamLLM) Stream(_ context.Context, _ *llm.ChatRequest) (<-chan llm.StreamEvent, error) {
	return nil, f.err
}

func TestRunner_AutomaticFailoverToBackupModel(t *testing.T) {
	ws := t.TempDir()
	store, err := run.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	backup := &scriptedLLMClient{
		turns: [][]llm.StreamEvent{
			{
				{Type: llm.EventUsage, Usage: &llm.Usage{InputTokens: 80, OutputTokens: 25}},
				{Type: llm.EventTextDelta, Text: "来自备用模型的回复"},
				{Type: llm.EventStop, StopReason: "end_turn"},
			},
		},
	}

	r := New(Config{
		AgentID:          "sales-cs",
		WorkspaceDir:     ws,
		Model:            "anthropic/claude-sonnet-4-6",
		Provider:         "anthropic",
		LLM:              &failingStreamLLM{err: errors.New("upstream 503 overloaded")},
		FallbackLLM:      backup,
		FallbackModel:    "deepseek/deepseek-chat",
		FallbackProvider: "deepseek",
		Tools:            tools.New(ws, ws, "sales-cs"),
		RunStore:         store,
		RunSource:        "chat",
	})

	var gotFailover bool
	var gotText strings.Builder
	var runID string
	for ev := range r.Run(context.Background(), "查询退换货政策") {
		switch ev.Type {
		case "failover":
			gotFailover = true
		case "text_delta":
			gotText.WriteString(ev.Text)
		case "done":
			runID = ev.RunID
		case "error":
			t.Fatalf("unexpected error after failover: %v", ev.Error)
		}
	}

	if !gotFailover {
		t.Fatal("expected failover event")
	}
	if gotText.String() != "来自备用模型的回复" {
		t.Fatalf("unexpected text: %q", gotText.String())
	}
	detail, err := store.GetRun(runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if detail.Run.Status != run.StatusSucceeded {
		t.Fatalf("status=%s, want succeeded", detail.Run.Status)
	}
	hasFailoverStep := false
	for _, st := range detail.Steps {
		if st.Kind == "failover" {
			hasFailoverStep = true
		}
	}
	if !hasFailoverStep {
		t.Fatalf("expected failover step recorded in SQLite, steps=%+v", detail.Steps)
	}
}

func TestRunner_CleanCancelEmitsCancelledEvent(t *testing.T) {
	ws := t.TempDir()
	store, err := run.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	r := New(Config{
		AgentID:      "dev",
		WorkspaceDir: ws,
		Model:        "deepseek/deepseek-chat",
		Provider:     "deepseek",
		LLM:          &scriptedLLMClient{},
		Tools:        tools.New(ws, ws, "dev"),
		RunStore:     store,
		RunSource:    "chat",
	})

	var sawCancelled, sawError bool
	var runID string
	for ev := range r.Run(ctx, "cancel me") {
		if ev.Type == "cancelled" {
			sawCancelled = true
			runID = ev.RunID
		}
		if ev.Type == "error" {
			sawError = true
		}
	}
	if !sawCancelled || sawError {
		t.Fatalf("expected clean cancelled event without error, sawCancelled=%v sawError=%v", sawCancelled, sawError)
	}
	detail, err := store.GetRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Run.Status != run.StatusCancelled {
		t.Fatalf("run status=%s, want cancelled", detail.Run.Status)
	}
}
