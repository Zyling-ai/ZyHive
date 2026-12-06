package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/session"
	"github.com/gin-gonic/gin"
)

func TestConnectorsAPI_CRUDMaskAndLiveTest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Local enterprise ERP mock endpoint.
	erpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-ERP-Token") != "super-secret-erp-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"orderNo":"` + r.URL.Query().Get("orderNo") + `","status":"已发货"}`))
	}))
	defer erpSrv.Close()

	cfgPath := filepath.Join(t.TempDir(), "aipanel.json")
	cfg := &config.Config{}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	h := &connectorHandler{cfg: cfg, cfgPath: cfgPath}
	r := gin.New()
	r.GET("/api/connectors", h.List)
	r.POST("/api/connectors", h.Create)
	r.PATCH("/api/connectors/:id", h.Update)
	r.DELETE("/api/connectors/:id", h.Delete)
	r.POST("/api/connectors/:id/test", h.Test)

	// 1. Create connector with secret header.
	createBody := map[string]any{
		"id":                  "erp_order",
		"name":                "ERP 订单查询",
		"description":         "查询企业 ERP 订单状态",
		"method":              "GET",
		"url":                 erpSrv.URL + "/orders?orderNo={{orderNo}}",
		"allowPrivateNetwork": true,
		"headers": map[string]string{
			"X-ERP-Token": "super-secret-erp-key",
		},
		"params": []map[string]any{
			{"name": "orderNo", "type": "string", "description": "订单号", "required": true},
		},
	}
	raw, _ := json.Marshal(createBody)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/connectors", bytes.NewReader(raw)))
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/connectors status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "super-secret-erp-key") {
		t.Fatalf("expected secret header to be masked in create response, got %s", w.Body.String())
	}
	var createdResp struct {
		Connector struct {
			Headers map[string]string `json:"headers"`
		} `json:"connector"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createdResp); err != nil {
		t.Fatal(err)
	}
	maskedToken := createdResp.Connector.Headers["X-ERP-Token"]

	// 2. Patch description while sending masked header back — secret must be preserved!
	patchBody := map[string]any{
		"description": "查询企业 ERP 订单及物流状态",
		"headers": map[string]string{
			"X-ERP-Token": maskedToken,
		},
	}
	rawPatch, _ := json.Marshal(patchBody)
	w = httptest.NewRecorder()
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/connectors/erp_order", bytes.NewReader(rawPatch))
	patchReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, patchReq)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH /api/connectors/erp_order status=%d body=%s", w.Code, w.Body.String())
	}

	// 3. Test live execution — proves original secret was preserved and interpolation works.
	testBody := `{"params":{"orderNo":"SO-2026-009"}}`
	w = httptest.NewRecorder()
	testReq := httptest.NewRequest(http.MethodPost, "/api/connectors/erp_order/test", strings.NewReader(testBody))
	testReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, testReq)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/connectors/erp_order/test status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "SO-2026-009") || !strings.Contains(w.Body.String(), "已发货") {
		t.Fatalf("unexpected connector test output: %s", w.Body.String())
	}

	// 4. Delete connector.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/connectors/erp_order", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE /api/connectors/erp_order status=%d body=%s", w.Code, w.Body.String())
	}
	if len(cfg.EnterpriseConnectors) != 0 {
		t.Fatalf("expected 0 connectors after delete, got %d", len(cfg.EnterpriseConnectors))
	}
}

func TestChatHandler_StopChatCancelsWorker(t *testing.T) {
	gin.SetMode(gin.TestMode)

	agMgr := agent.NewManager(t.TempDir())
	if _, err := agMgr.CreateWithOpts(agent.CreateOpts{ID: "alpha", Name: "Alpha"}); err != nil {
		t.Fatal(err)
	}
	wp := session.NewWorkerPool()
	defer wp.StopAll()

	started := make(chan struct{})
	cancelled := make(chan struct{})
	worker := wp.GetOrCreate("alpha", "sess-stop-1")
	if err := worker.Enqueue(session.RunRequest{
		AgentID:   "alpha",
		SessionID: "sess-stop-1",
		Message:   "long task",
		RunFn: func(ctx context.Context, _ string, _ string, _ *session.Broadcaster) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	<-started

	h := &chatHandler{manager: agMgr, workerPool: wp}
	r := gin.New()
	r.POST("/api/agents/:id/chat/stop", h.StopChat)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/agents/alpha/chat/stop", strings.NewReader(`{"sessionId":"sess-stop-1"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("StopChat status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"stopped":true`) {
		t.Fatalf("expected stopped:true, got %s", w.Body.String())
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("worker turn was not cancelled by StopChat")
	}
}
