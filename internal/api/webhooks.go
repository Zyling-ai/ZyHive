// internal/api/webhooks.go — Enterprise Event Webhook Trigger API.
//
// Route (under Bearer auth):
//   POST /api/webhooks/trigger/:agentId
//
// Designed for OA approval hooks (泛微 / 致远 / 钉钉审批), ERP inventory/order
// alerts (用友 / 金蝶 / SAP), CRM deal updates, and low-code platforms (宜搭 / 简道云).
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/gin-gonic/gin"
)

type webhookHandler struct {
	manager     *agent.Manager
	pool        *agent.Pool
	subagentMgr *subagent.Manager
	runFn       func(ctx context.Context, agentID, prompt string) (string, error)
}

type webhookTriggerReq struct {
	Event   string          `json:"event"`
	Title   string          `json:"title"`
	Prompt  string          `json:"prompt"`
	Payload json.RawMessage `json:"payload"`
	Async   bool            `json:"async"`
}

func formatWebhookPrompt(req webhookTriggerReq) string {
	var sb strings.Builder
	sb.WriteString("【企业业务系统事件触发】\n")
	if ev := strings.TrimSpace(req.Event); ev != "" {
		sb.WriteString("- 事件类型：")
		sb.WriteString(ev)
		sb.WriteByte('\n')
	}
	if title := strings.TrimSpace(req.Title); title != "" {
		sb.WriteString("- 事件标题：")
		sb.WriteString(title)
		sb.WriteByte('\n')
	}
	if p := strings.TrimSpace(req.Prompt); p != "" {
		sb.WriteString("\n处理指令：\n")
		sb.WriteString(p)
		sb.WriteByte('\n')
	}
	if len(req.Payload) > 0 && string(req.Payload) != "null" {
		var pretty json.RawMessage
		if json.Unmarshal(req.Payload, &pretty) == nil {
			if b, err := json.MarshalIndent(pretty, "", "  "); err == nil {
				sb.WriteString("\n业务数据（JSON）：\n```json\n")
				sb.Write(b)
				sb.WriteString("\n```\n")
			}
		}
	}
	return strings.TrimSpace(sb.String())
}

// Trigger POST /api/webhooks/trigger/:agentId
func (h *webhookHandler) Trigger(c *gin.Context) {
	agentID := c.Param("agentId")
	ag, ok := h.manager.Get(agentID)
	if !ok || ag.System {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	var req webhookTriggerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid webhook JSON: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Prompt) == "" && strings.TrimSpace(req.Event) == "" && len(req.Payload) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请至少提供 prompt、event 或 payload 字段之一"})
		return
	}

	formatted := formatWebhookPrompt(req)

	if req.Async {
		if h.subagentMgr == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "background task manager unavailable"})
			return
		}
		label := "webhook"
		if req.Event != "" {
			label = "webhook:" + req.Event
		}
		task, err := h.subagentMgr.Spawn(subagent.SpawnOpts{
			AgentID: agentID,
			Task:    formatted,
			Label:   label,
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusAccepted, gin.H{
			"ok":       true,
			"accepted": true,
			"agentId":  agentID,
			"taskId":   task.ID,
		})
		return
	}

	var (
		resp string
		err  error
	)
	if h.runFn != nil {
		resp, err = h.runFn(c.Request.Context(), agentID, formatted)
	} else if h.pool != nil {
		resp, err = h.pool.RunWithSource(c.Request.Context(), agentID, formatted, "webhook")
	} else {
		err = fmt.Errorf("agent pool unavailable")
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"agentId":  agentID,
		"event":    req.Event,
		"response": resp,
	})
}
