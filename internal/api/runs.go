// internal/api/runs.go — Durable Runs & OTel Trace timeline REST endpoints.
//
// Routes:
//   GET  /api/runs           — list recent runs + summary KPIs (cache hit rate, cost, latency)
//   GET  /api/runs/:id       — get RunDetail (run + ordered steps + latest checkpoint)
//   GET  /api/runs/:id/trace — export OpenTelemetry GenAI spans for a run
//   POST /api/runs/:id/retry — re-dispatch an interrupted/failed run's prompt
package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/gin-gonic/gin"
)

type runsHandler struct {
	store       *run.Store
	agentMgr    *agent.Manager
	subagentMgr *subagent.Manager
}

// List GET /api/runs?agentId=&sessionId=&status=&limit=50
func (h *runsHandler) List(c *gin.Context) {
	if h.store == nil {
		c.JSON(http.StatusOK, gin.H{"runs": []run.Run{}, "stats": run.SummaryStats{}})
		return
	}
	limit := 50
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	runs, stats, err := h.store.ListRuns(run.ListFilter{
		AgentID:   c.Query("agentId"),
		SessionID: c.Query("sessionId"),
		Status:    c.Query("status"),
		Limit:     limit,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs, "stats": stats})
}

// Get GET /api/runs/:id
func (h *runsHandler) Get(c *gin.Context) {
	if h.store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "durable run store unavailable"})
		return
	}
	detail, err := h.store.GetRun(c.Param("id"))
	if errors.Is(err, run.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, detail)
}

// Trace GET /api/runs/:id/trace
func (h *runsHandler) Trace(c *gin.Context) {
	if h.store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "durable run store unavailable"})
		return
	}
	id := c.Param("id")
	spans, err := h.store.ExportOTelTrace(id)
	if errors.Is(err, run.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	traceID := ""
	if len(spans) > 0 {
		traceID = spans[0].TraceID
	}
	c.JSON(http.StatusOK, gin.H{
		"runId":   id,
		"traceId": traceID,
		"spans":   spans,
	})
}

// Retry POST /api/runs/:id/retry
func (h *runsHandler) Retry(c *gin.Context) {
	if h.store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "durable run store unavailable"})
		return
	}
	detail, err := h.store.GetRun(c.Param("id"))
	if errors.Is(err, run.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if detail.Run.Status == run.StatusRunning || detail.Run.Status == run.StatusQueued || detail.Run.Status == run.StatusWaitingApproval {
		c.JSON(http.StatusConflict, gin.H{"error": "run is still active and cannot be retried"})
		return
	}
	if strings.TrimSpace(detail.Run.Prompt) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run has no recorded prompt to retry"})
		return
	}
	if h.agentMgr != nil {
		if _, ok := h.agentMgr.Get(detail.Run.AgentID); !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "agent no longer exists: " + detail.Run.AgentID})
			return
		}
	}
	if h.subagentMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "background task dispatcher unavailable"})
		return
	}

	task, err := h.subagentMgr.Spawn(subagent.SpawnOpts{
		AgentID: detail.Run.AgentID,
		Task:    detail.Run.Prompt,
		Label:   "retry-" + detail.Run.ID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{
		"ok":          true,
		"taskId":      task.ID,
		"agentId":     detail.Run.AgentID,
		"retriedFrom": detail.Run.ID,
	})
}
