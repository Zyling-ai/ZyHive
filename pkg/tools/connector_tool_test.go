package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/config"
)

func TestEnterpriseConnector_InterpolationGovernanceAndApproval(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Corp-Key") != "secret-erp" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path":    r.URL.Path,
			"keyword": r.URL.Query().Get("q"),
			"status":  "shipped",
		})
	}))
	defer srv.Close()

	ws := t.TempDir()
	reg := New(ws, ws, "sales-agent")
	reg.WithEnterpriseConnectors([]config.EnterpriseConnectorEntry{
		{
			ID:                  "erp-order",
			Name:                "ERP 订单查询",
			Description:         "按订单号查询发货状态",
			Method:              "GET",
			URL:                 srv.URL + "/orders/{{orderId}}?q={{q}}",
			Headers:             map[string]string{"X-Corp-Key": "secret-erp"},
			Params:              []config.ConnectorParam{{Name: "orderId", Type: "string", Required: true}, {Name: "q", Type: "string"}},
			AllowPrivateNetwork: true,
			ReadOnly:            true,
			Enabled:             true,
		},
	})

	// Apply enterprise "business" profile — should allow biz__erp_order but block exec!
	err := reg.ConfigureGovernance(
		json.RawMessage(`{"profile":"business"}`),
		nil,
		nil,
		DefaultApprovalTimeout,
	)
	if err != nil {
		t.Fatalf("ConfigureGovernance: %v", err)
	}

	// Verify exec is blocked under business profile
	if _, err := reg.Execute(context.Background(), "exec", json.RawMessage(`{"command":"echo hi"}`)); err == nil {
		t.Fatal("expected exec to be blocked under business profile")
	}

	// Verify biz__erp_order succeeds with URL interpolation
	out, err := reg.Execute(context.Background(), "biz__erp_order", json.RawMessage(`{"orderId":"SO-2026-001","q":"上海仓"}`))
	if err != nil {
		t.Fatalf("Execute biz__erp_order failed: %v", err)
	}
	if !strings.Contains(out, "SO-2026-001") || !strings.Contains(out, "shipped") {
		t.Fatalf("unexpected connector response: %s", out)
	}

	// Verify SSRF block when AllowPrivateNetwork is false
	_, ssrfErr := ExecuteEnterpriseConnector(context.Background(), config.EnterpriseConnectorEntry{
		ID:                  "ssrf-test",
		Method:              "GET",
		URL:                 srv.URL + "/orders/1",
		AllowPrivateNetwork: false,
	}, nil)
	if ssrfErr == nil {
		t.Fatal("expected SSRF guard to block private/loopback address when AllowPrivateNetwork=false")
	}

	// Verify readonly profile blocks write & biz tools
	regRO := New(ws, ws, "cs-agent")
	regRO.WithEnterpriseConnectors([]config.EnterpriseConnectorEntry{{
		ID: "erp-order", Method: "GET", URL: srv.URL + "/orders/1", AllowPrivateNetwork: true, Enabled: true,
	}})
	if err := regRO.ConfigureGovernance(json.RawMessage(`{"profile":"readonly"}`), nil, nil, DefaultApprovalTimeout); err != nil {
		t.Fatal(err)
	}
	if _, err := regRO.Execute(context.Background(), "write", json.RawMessage(`{"path":"a.txt","content":"x"}`)); err == nil {
		t.Fatal("expected write to be blocked under readonly profile")
	}
	if _, err := regRO.Execute(context.Background(), "biz__erp_order", json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected biz tool to be blocked under readonly profile")
	}
}
