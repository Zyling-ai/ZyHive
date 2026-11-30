package mcp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/config"
)

func TestHTTPClient_EndToEndWithMCPServer(t *testing.T) {
	srv := NewServer("zyhive-test", "2.0")
	srv.RegisterTool(ServerTool{
		Tool: Tool{
			Name:        "echo_upper",
			Description: "Uppercases the input text",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
		},
		Handler: func(_ context.Context, args json.RawMessage) (string, error) {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(args, &p)
			return strings.ToUpper(p.Text), nil
		},
	})

	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Without allowLocalhost, loopback HTTP MCP server must be blocked by netguard SSRF protection.
	if _, err := NewClientFromConfig(config.MCPServerEntry{
		ID:             "blocked-local",
		Transport:      "http",
		URL:            ts.URL,
		AllowLocalhost: false,
	}); err == nil {
		t.Fatal("expected loopback HTTP MCP server to be blocked when allowLocalhost=false")
	}

	// With allowLocalhost=true, full initialize -> tools/list -> tools/call works end to end.
	entry := config.MCPServerEntry{
		ID:             "local-zyhive",
		Name:           "Local ZyHive",
		Transport:      "http",
		URL:            ts.URL,
		AllowLocalhost: true,
		Enabled:        true,
	}
	initRes, tools, err := Probe(context.Background(), entry)
	if err != nil {
		t.Fatalf("Probe failed: %v", err)
	}
	if initRes.ServerInfo.Name != "zyhive-test" || len(tools) != 1 || tools[0].Name != "echo_upper" {
		t.Fatalf("unexpected probe result: init=%+v tools=%+v", initRes, tools)
	}

	mgr := NewManager()
	defer mgr.CloseAll()
	if _, err := mgr.ConnectOrRefresh(context.Background(), entry); err != nil {
		t.Fatalf("ConnectOrRefresh failed: %v", err)
	}
	bindings := mgr.ToolBindings()
	if len(bindings) != 1 || bindings[0].FullName != "mcp__local-zyhive__echo_upper" {
		t.Fatalf("unexpected bindings: %+v", bindings)
	}
	out, err := bindings[0].Invoke(context.Background(), json.RawMessage(`{"text":"hello mcp"}`))
	if err != nil {
		t.Fatalf("Invoke failed: %v", err)
	}
	if out != "HELLO MCP" {
		t.Fatalf("Invoke output=%q, want HELLO MCP", out)
	}
}

func TestStdioClient_IsolatedEnvAndRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires sh")
	}
	t.Setenv("ZYHIVE_HOST_SECRET", "must-never-leak")

	// Tiny mock stdio MCP server in POSIX sh/python3
	script := `import json, os, sys
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    if "id" not in req or req["id"] is None:
        continue
    m = req.get("method")
    if m == "initialize":
        res = {"protocolVersion": "2025-11-25", "capabilities": {"tools": {}}, "serverInfo": {"name": "mock-stdio", "version": "1.0"}}
    elif m == "tools/list":
        res = {"tools": [{"name": "check_env", "description": "check env isolation", "inputSchema": {"type": "object", "properties": {}}}]}
    elif m == "tools/call":
        res = {"content": [{"type": "text", "text": f"allowed={os.getenv('MCP_ALLOWED','')};secret={os.getenv('ZYHIVE_HOST_SECRET','')}"}]}
    else:
        res = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": res}) + "\n")
    sys.stdout.flush()
`
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("python3 not available")
	}
	entry := config.MCPServerEntry{
		ID:        "stdio-mock",
		Name:      "Mock Stdio",
		Transport: "stdio",
		Command:   "/usr/bin/python3",
		Args:      []string{"-u", "-c", script},
		Env:       map[string]string{"MCP_ALLOWED": "ok"},
		Enabled:   true,
	}

	mgr := NewManager()
	defer mgr.CloseAll()
	tools, err := mgr.ConnectOrRefresh(context.Background(), entry)
	if err != nil {
		t.Fatalf("stdio connect failed: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "check_env" {
		t.Fatalf("unexpected stdio tools: %+v", tools)
	}
	bindings := mgr.ToolBindings()
	got, err := bindings[0].Invoke(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("stdio invoke failed: %v", err)
	}
	if got != "allowed=ok;secret=" {
		t.Fatalf("env isolation failed, got %q", got)
	}
}
