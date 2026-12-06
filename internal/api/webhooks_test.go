package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/gin-gonic/gin"
)

func TestWebhookTrigger_SyncAndAsync(t *testing.T) {
	gin.SetMode(gin.TestMode)

	agMgr := agent.NewManager(t.TempDir())
	if _, err := agMgr.CreateWithOpts(agent.CreateOpts{ID: "ops", Name: "供应链运营"}); err != nil {
		t.Fatal(err)
	}
	subMgr := subagent.New(func(_ context.Context, _, _, _, _, _ string) <-chan subagent.RunEvent {
		ch := make(chan subagent.RunEvent, 1)
		ch <- subagent.RunEvent{Type: "text_delta", Text: "async handled"}
		close(ch)
		return ch
	}, t.TempDir())

	var gotPrompt string
	h := &webhookHandler{
		manager:     agMgr,
		subagentMgr: subMgr,
		runFn: func(_ context.Context, _, prompt string) (string, error) {
			gotPrompt = prompt
			return "已生成补货建议并通知采购部", nil
		},
	}

	r := gin.New()
	r.POST("/api/webhooks/trigger/:agentId", h.Trigger)

	// 1. Sync trigger
	body := `{"event":"erp.stock_low","title":"华东仓 SKU-882 库存预警","prompt":"请根据安全库存标准给出补货方案","payload":{"sku":"SKU-882","stock":12,"safety":100}}`
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/trigger/ops", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已生成补货建议") {
		t.Fatalf("sync webhook status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(gotPrompt, "SKU-882") || !strings.Contains(gotPrompt, "erp.stock_low") {
		t.Fatalf("formatted prompt missing fields:\n%s", gotPrompt)
	}

	// 2. Async trigger
	asyncBody := `{"event":"oa.approval_created","title":"新采购合同待初审","async":true,"payload":{"contractNo":"CT-2026-01"}}`
	req = httptest.NewRequest(http.MethodPost, "/api/webhooks/trigger/ops", strings.NewReader(asyncBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"accepted":true`) {
		t.Fatalf("async webhook status=%d body=%s", w.Code, w.Body.String())
	}
	// Wait for the background subagent task to finish writing its state file before TempDir cleanup.
	var asyncResp struct {
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &asyncResp); err != nil || asyncResp.TaskID == "" {
		t.Fatalf("missing taskId in async webhook response: %s", w.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if task, ok := subMgr.Get(asyncResp.TaskID); ok && string(task.Status) == "done" {
			// Brief pause so the manager's post-status persist completes before TempDir RemoveAll.
			time.Sleep(20 * time.Millisecond)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}
