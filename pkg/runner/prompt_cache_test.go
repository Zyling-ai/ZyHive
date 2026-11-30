package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/tools"
)

type captureRequestLLM struct {
	req *llm.ChatRequest
}

func (c *captureRequestLLM) Stream(_ context.Context, req *llm.ChatRequest) (<-chan llm.StreamEvent, error) {
	c.req = req
	ch := make(chan llm.StreamEvent, 3)
	ch <- llm.StreamEvent{Type: llm.EventUsage, Usage: &llm.Usage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 800}}
	ch <- llm.StreamEvent{Type: llm.EventTextDelta, Text: "done"}
	ch <- llm.StreamEvent{Type: llm.EventStop, StopReason: "end_turn"}
	close(ch)
	return ch, nil
}

func TestBuildSystemPromptSections_StablePrefixHasNoClock(t *testing.T) {
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "IDENTITY.md"), []byte("Agent Alpha"), 0o600)
	_ = os.WriteFile(filepath.Join(ws, "SOUL.md"), []byte("Be crisp."), 0o600)

	stable, dynamic, err := BuildSystemPromptSections(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stable, "Agent Alpha") || !strings.Contains(stable, "Be crisp.") {
		t.Fatalf("stable prefix missing identity/soul")
	}
	if strings.Contains(stable, "Current date") {
		t.Fatalf("volatile date must live in dynamic suffix, not stable prefix")
	}
	if !strings.Contains(dynamic, "Current date:") {
		t.Fatalf("expected date in dynamic suffix, got %q", dynamic)
	}
}

func TestRunner_WiresPromptCacheAndHashtagReasoningEffort(t *testing.T) {
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "IDENTITY.md"), []byte("Analyst"), 0o600)

	mock := &captureRequestLLM{}
	r := New(Config{
		AgentID:       "analyst",
		WorkspaceDir:  ws,
		Model:         "anthropic/claude-sonnet-4-6",
		LLM:           mock,
		Tools:         tools.New(ws, ws, "analyst"),
		SupportsTools: false,
	})

	var doneEv *RunEvent
	for ev := range r.Run(context.Background(), "分析方案利弊 #深思考") {
		if ev.Type == "done" {
			cp := ev
			doneEv = &cp
		}
	}

	if mock.req == nil {
		t.Fatal("LLM was not called")
	}
	if mock.req.CacheRetention != "short" {
		t.Fatalf("CacheRetention=%q, want short", mock.req.CacheRetention)
	}
	if mock.req.ReasoningEffort != "high" {
		t.Fatalf("ReasoningEffort=%q, want high for #深思考", mock.req.ReasoningEffort)
	}
	if !strings.Contains(mock.req.SystemStable, "Analyst") {
		t.Fatalf("SystemStable missing Analyst")
	}
	if !strings.Contains(mock.req.SystemDynamic, "Runtime: ") {
		t.Fatalf("SystemDynamic missing Runtime line")
	}
	if doneEv == nil || doneEv.CacheReadTokens != 800 {
		t.Fatalf("expected done event to surface CacheReadTokens=800, got %+v", doneEv)
	}
}
