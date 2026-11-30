package run

import (
	"math"
	"testing"
)

func TestRunStore_LifecycleCrashRecoveryAndOTelTrace(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// 1. Complete run with model + tool steps + checkpoint
	if err := store.CreateRun(Run{
		ID:        "run-1",
		AgentID:   "research-lead",
		SessionID: "ses-1",
		Source:    "chat",
		Provider:  "anthropic",
		Model:     "claude-sonnet-4-6",
		Prompt:    "summarize latest AI trends",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.StartStep(Step{ID: "st-1", RunID: "run-1", Seq: 1, Kind: "model", Name: "claude-sonnet-4-6"}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishStep("st-1", "succeeded", "calling web_search", 200, 40, 800, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.StartStep(Step{ID: "st-2", RunID: "run-1", Seq: 2, Kind: "tool", Name: "web_search", InputPreview: `{"q":"ai"}`}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishStep("st-2", "succeeded", "10 results", 0, 0, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCheckpoint("run-1", 2, map[string]any{"iteration": 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun("run-1", StatusSucceeded, 200, 40, 800, 100, 0.0025, ""); err != nil {
		t.Fatal(err)
	}

	// 2. Simulate an in-flight run interrupted by process crash
	if err := store.CreateRun(Run{
		ID:      "run-crash",
		AgentID: "dev-engineer",
		Source:  "subagent",
		Prompt:  "long refactor",
		Status:  StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.StartStep(Step{ID: "st-crash", RunID: "run-crash", Seq: 1, Kind: "tool", Name: "exec"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open DB (simulating server restart) and run crash recovery
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()

	recovered, err := reopened.RecoverInterrupted()
	if err != nil {
		t.Fatalf("RecoverInterrupted: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered=%d, want 1", recovered)
	}

	crashedDetail, err := reopened.GetRun("run-crash")
	if err != nil {
		t.Fatal(err)
	}
	if crashedDetail.Run.Status != StatusInterrupted || crashedDetail.Steps[0].Status != "failed" {
		t.Fatalf("unexpected crashed state after recovery: %+v", crashedDetail)
	}

	// 3. ListRuns + stats cache hit rate (800 / (200+800) = 0.80)
	runs, stats, err := reopened.ListRuns(ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || stats.Succeeded != 1 || stats.Interrupted != 1 {
		t.Fatalf("unexpected list/stats: len=%d stats=%+v", len(runs), stats)
	}
	if math.Abs(stats.CacheHitRate-0.8) > 0.001 {
		t.Fatalf("CacheHitRate=%f, want 0.8", stats.CacheHitRate)
	}

	// 4. OTel Trace export has 1 root span + 2 child spans with matching traceId
	spans, err := reopened.ExportOTelTrace("run-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 3 {
		t.Fatalf("expected 3 OTel spans, got %d", len(spans))
	}
	if spans[0].ParentSpanID != "" || spans[1].ParentSpanID != spans[0].SpanID || spans[2].ParentSpanID != spans[0].SpanID {
		t.Fatalf("invalid OTel parent-child linkage: %+v", spans)
	}
	if spans[1].TraceID != spans[0].TraceID || spans[2].TraceID != spans[0].TraceID {
		t.Fatalf("mismatched OTel trace IDs")
	}
}
