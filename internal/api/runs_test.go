package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/gin-gonic/gin"
)

func TestRunsAPI_ListGetTraceAndRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)

	store, err := run.Open(t.TempDir())
	if err != nil {
		t.Fatalf("run.Open: %v", err)
	}
	defer store.Close()

	if err := store.CreateRun(run.Run{
		ID:       "run-ok",
		AgentID:  "alpha",
		Source:   "chat",
		Provider: "anthropic",
		Model:    "claude-sonnet-4-6",
		Prompt:   "hello world",
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.StartStep(run.Step{ID: "st-1", RunID: "run-ok", Seq: 1, Kind: "model", Name: "claude-sonnet-4-6"})
	_ = store.FinishStep("st-1", "succeeded", "hi", 100, 20, 400, "")
	_ = store.FinishRun("run-ok", run.StatusSucceeded, 100, 20, 400, 0, 0.001, "")

	if err := store.CreateRun(run.Run{
		ID:      "run-err",
		AgentID: "alpha",
		Source:  "cron",
		Prompt:  "retry me",
		Status:  run.StatusRunning,
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.FinishRun("run-err", run.StatusInterrupted, 0, 0, 0, 0, 0, "interrupted by server restart")

	agMgr := agent.NewManager(t.TempDir())
	if _, err := agMgr.CreateWithOpts(agent.CreateOpts{ID: "alpha", Name: "Alpha"}); err != nil {
		t.Fatal(err)
	}

	subMgr := subagent.New(func(_ context.Context, _, _, _, _, _ string) <-chan subagent.RunEvent {
		ch := make(chan subagent.RunEvent, 1)
		ch <- subagent.RunEvent{Type: "text_delta", Text: "retried ok"}
		close(ch)
		return ch
	}, t.TempDir())

	h := &runsHandler{store: store, agentMgr: agMgr, subagentMgr: subMgr}
	r := gin.New()
	r.GET("/api/runs", h.List)
	r.GET("/api/runs/:id", h.Get)
	r.GET("/api/runs/:id/trace", h.Trace)
	r.POST("/api/runs/:id/retry", h.Retry)

	// 1. List
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/runs?agentId=alpha", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/runs status=%d body=%s", w.Code, w.Body.String())
	}
	var listResp struct {
		Runs  []run.Run        `json:"runs"`
		Stats run.SummaryStats `json:"stats"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Runs) != 2 || listResp.Stats.Succeeded != 1 || listResp.Stats.Interrupted != 1 {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 2. Detail
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/runs/run-ok", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/runs/run-ok status=%d body=%s", w.Code, w.Body.String())
	}
	var detail run.RunDetail
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].Kind != "model" {
		t.Fatalf("unexpected detail: %+v", detail)
	}

	// 3. OTel Trace
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/runs/run-ok/trace", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/runs/run-ok/trace status=%d body=%s", w.Code, w.Body.String())
	}
	var traceResp struct {
		TraceID string         `json:"traceId"`
		Spans   []run.OTelSpan `json:"spans"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &traceResp); err != nil {
		t.Fatal(err)
	}
	if traceResp.TraceID == "" || len(traceResp.Spans) != 2 {
		t.Fatalf("unexpected trace response: %+v", traceResp)
	}

	// 4. Retry interrupted run
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/runs/run-err/retry", nil))
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST /api/runs/run-err/retry status=%d body=%s", w.Code, w.Body.String())
	}
	var retryResp struct {
		OK          bool   `json:"ok"`
		TaskID      string `json:"taskId"`
		RetriedFrom string `json:"retriedFrom"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &retryResp); err != nil {
		t.Fatal(err)
	}
	if !retryResp.OK || retryResp.TaskID == "" || retryResp.RetriedFrom != "run-err" {
		t.Fatalf("unexpected retry response: %+v", retryResp)
	}
}
