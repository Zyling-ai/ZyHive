package tools

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/mcp"
)

func TestRegistry_MCPToolsGovernedByPolicyAndApproval(t *testing.T) {
	srv := mcp.NewServer("mock", "1.0")
	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "ping_ext",
			Description: "external ping",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		Handler: func(_ context.Context, _ json.RawMessage) (string, error) {
			return "pong-from-mcp", nil
		},
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	mgr := mcp.NewManager()
	defer mgr.CloseAll()
	if _, err := mgr.ConnectOrRefresh(context.Background(), config.MCPServerEntry{
		ID:             "ext",
		Name:           "External",
		Transport:      "http",
		URL:            ts.URL,
		AllowLocalhost: true,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. group:mcp deny removes MCP tools from registry
	ws := t.TempDir()
	regDeny := New(ws, ws, "a1").WithMCPManager(mgr)
	if err := regDeny.ConfigureGovernance(json.RawMessage(`{"deny":["group:mcp"]}`), nil, nil, time.Second); err != nil {
		t.Fatal(err)
	}
	for _, d := range regDeny.Definitions() {
		if d.Name == "mcp__ext__ping_ext" {
			t.Fatal("mcp tool should have been denied by group:mcp")
		}
	}

	// 2. group:mcp ask gates execution through Approval Broker
	broker := NewBroker(nil)
	regAsk := New(ws, ws, "a1").WithMCPManager(mgr)
	if err := regAsk.ConfigureGovernance(json.RawMessage(`{"ask":["group:mcp"]}`), nil, broker, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	done := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		out, err := regAsk.Execute(context.Background(), "mcp__ext__ping_ext", json.RawMessage(`{}`))
		if err != nil {
			errCh <- err
			return
		}
		done <- out
	}()

	// Wait for approval request and approve it
	deadline := time.Now().Add(2 * time.Second)
	var reqID string
	for time.Now().Before(deadline) {
		pending := broker.ListPending("")
		if len(pending) > 0 {
			reqID = pending[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if reqID == "" {
		t.Fatal("expected MCP tool execution to block on approval broker")
	}
	if err := broker.Decide(reqID, ApprovalDecision{Approved: true, By: "test"}); err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	select {
	case err := <-errCh:
		t.Fatalf("unexpected error after approval: %v", err)
	case got := <-done:
		if got != "pong-from-mcp" {
			t.Fatalf("got %q, want pong-from-mcp", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for approved MCP execution")
	}
}
