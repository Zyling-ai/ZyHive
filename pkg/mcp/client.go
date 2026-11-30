package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/netguard"
)

// Client talks to one MCP server over stdio or Streamable HTTP.
type Client interface {
	Initialize(ctx context.Context) (*InitializeResult, error)
	ListTools(ctx context.Context) ([]Tool, error)
	CallTool(ctx context.Context, name string, args json.RawMessage) (*CallToolResult, error)
	Close() error
}

// NewClientFromConfig constructs the appropriate MCP client for a server entry.
func NewClientFromConfig(entry config.MCPServerEntry) (Client, error) {
	timeout := time.Duration(entry.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	switch strings.ToLower(strings.TrimSpace(entry.Transport)) {
	case "stdio":
		if strings.TrimSpace(entry.Command) == "" {
			return nil, fmt.Errorf("mcp stdio server %q requires command", entry.ID)
		}
		return newStdioClient(entry.Command, entry.Args, entry.Env, timeout)
	case "http", "streamable-http", "":
		if strings.TrimSpace(entry.URL) == "" {
			return nil, fmt.Errorf("mcp http server %q requires url", entry.ID)
		}
		return newHTTPClient(entry.URL, entry.Headers, entry.AllowLocalhost, timeout)
	default:
		return nil, fmt.Errorf("unsupported mcp transport %q", entry.Transport)
	}
}

// ── Isolated Stdio MCP Client ────────────────────────────────────────────────

type stdioClient struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	nextID  atomic.Int64
	pendMu  sync.Mutex
	pending map[string]chan RPCResponse
	closed  chan struct{}
	closeOnce sync.Once
	timeout time.Duration
}

// minimalStdioEnv builds a strictly scoped environment for a stdio MCP server
// subprocess so host secrets (API keys, admin tokens) are never leaked.
func minimalStdioEnv(extra map[string]string) []string {
	allowedHostKeys := []string{"PATH", "HOME", "USER", "LANG", "LC_ALL", "TMPDIR", "SHELL"}
	env := make([]string, 0, len(allowedHostKeys)+len(extra))
	for _, k := range allowedHostKeys {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	for k, v := range extra {
		k = strings.TrimSpace(k)
		if k != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func newStdioClient(command string, args []string, extraEnv map[string]string, timeout time.Duration) (*stdioClient, error) {
	cmd := exec.Command(command, args...)
	cmd.Env = minimalStdioEnv(extraEnv)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdio stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("mcp stdio stdout pipe: %w", err)
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start mcp server %q: %w", command, err)
	}

	c := &stdioClient{
		cmd:     cmd,
		stdin:   stdin,
		pending: make(map[string]chan RPCResponse),
		closed:  make(chan struct{}),
		timeout: timeout,
	}
	go c.readLoop(stdout)
	return c, nil
}

func (c *stdioClient) readLoop(stdout io.Reader) {
	defer c.closeOnce.Do(func() { close(c.closed) })
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var resp RPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			continue
		}
		if len(resp.ID) == 0 {
			continue // notification
		}
		idKey := string(bytes.TrimSpace(resp.ID))
		c.pendMu.Lock()
		ch, ok := c.pending[idKey]
		if ok {
			delete(c.pending, idKey)
		}
		c.pendMu.Unlock()
		if ok {
			ch <- resp
		}
	}
}

func (c *stdioClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	id := c.nextID.Add(1)
	idKey := fmt.Sprintf("%d", id)
	respCh := make(chan RPCResponse, 1)

	c.pendMu.Lock()
	c.pending[idKey] = respCh
	c.pendMu.Unlock()

	cleanup := func() {
		c.pendMu.Lock()
		delete(c.pending, idKey)
		c.pendMu.Unlock()
	}

	req := RPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	line, err := json.Marshal(req)
	if err != nil {
		cleanup()
		return nil, err
	}
	line = append(line, '\n')

	c.writeMu.Lock()
	_, writeErr := c.stdin.Write(line)
	c.writeMu.Unlock()
	if writeErr != nil {
		cleanup()
		return nil, fmt.Errorf("mcp stdio write: %w", writeErr)
	}

	select {
	case resp := <-respCh:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-c.closed:
		cleanup()
		return nil, errors.New("mcp stdio server closed unexpectedly")
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	}
}

func (c *stdioClient) notify(method string, params any) {
	req := RPCRequest{JSONRPC: "2.0", Method: method, Params: params}
	line, err := json.Marshal(req)
	if err != nil {
		return
	}
	line = append(line, '\n')
	c.writeMu.Lock()
	_, _ = c.stdin.Write(line)
	c.writeMu.Unlock()
}

func (c *stdioClient) Initialize(ctx context.Context) (*InitializeResult, error) {
	raw, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      Implementation{Name: "zyhive", Version: "2.0"},
	})
	if err != nil {
		return nil, err
	}
	var res InitializeResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	c.notify("notifications/initialized", map[string]any{})
	return &res, nil
}

func (c *stdioClient) ListTools(ctx context.Context) ([]Tool, error) {
	raw, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res ListToolsResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Tools, nil
}

func (c *stdioClient) CallTool(ctx context.Context, name string, args json.RawMessage) (*CallToolResult, error) {
	var parsedArgs any = map[string]any{}
	if len(bytes.TrimSpace(args)) > 0 {
		if err := json.Unmarshal(args, &parsedArgs); err != nil {
			parsedArgs = map[string]any{}
		}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": parsedArgs,
	})
	if err != nil {
		return nil, err
	}
	var res CallToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *stdioClient) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	_ = c.stdin.Close()
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
	return nil
}

// ── Streamable HTTP MCP Client (SSRF-guarded) ────────────────────────────────

type httpClient struct {
	endpoint   string
	headers    map[string]string
	client     *http.Client
	timeout    time.Duration
	nextID     atomic.Int64
	sessionMu  sync.RWMutex
	sessionID  string
}

func newHTTPClient(endpoint string, headers map[string]string, allowLocalhost bool, timeout time.Duration) (*httpClient, error) {
	endpoint = strings.TrimSpace(endpoint)
	var hc *http.Client
	if allowLocalhost {
		policy, err := netguard.ExactLoopbackPolicy(endpoint)
		if err == nil {
			hc, err = netguard.NewExactLoopbackClient(timeout, endpoint)
			if err != nil {
				return nil, err
			}
			_ = policy
		} else {
			// Not loopback — enforce normal public SSRF guard.
			if err := netguard.ValidateURL(context.Background(), endpoint); err != nil {
				return nil, fmt.Errorf("mcp http url blocked: %w", err)
			}
			hc = netguard.NewSafeClient(timeout)
		}
	} else {
		if err := netguard.ValidateURL(context.Background(), endpoint); err != nil {
			return nil, fmt.Errorf("mcp http url blocked: %w", err)
		}
		hc = netguard.NewSafeClient(timeout)
	}
	copiedHeaders := make(map[string]string, len(headers))
	for k, v := range headers {
		copiedHeaders[k] = v
	}
	return &httpClient{
		endpoint: endpoint,
		headers:  copiedHeaders,
		client:   hc,
		timeout:  timeout,
	}, nil
}

func (c *httpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	id := c.nextID.Add(1)
	body, err := json.Marshal(RPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", ProtocolVersion)
	c.sessionMu.RLock()
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	c.sessionMu.RUnlock()
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp http request: %w", err)
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionMu.Lock()
		c.sessionID = sid
		c.sessionMu.Unlock()
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp http status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	var rpcResp RPCResponse
	if strings.Contains(ct, "text/event-stream") {
		found, parseErr := extractRPCFromSSE(raw)
		if parseErr != nil {
			return nil, parseErr
		}
		rpcResp = found
	} else {
		if err := json.Unmarshal(raw, &rpcResp); err != nil {
			return nil, fmt.Errorf("decode mcp response: %w", err)
		}
	}

	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

func extractRPCFromSSE(raw []byte) (RPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var last RPCResponse
	found := false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		if data == "" || data == "[DONE]" {
			continue
		}
		var cand RPCResponse
		if json.Unmarshal([]byte(data), &cand) == nil && (len(cand.Result) > 0 || cand.Error != nil) {
			last = cand
			found = true
		}
	}
	if !found {
		return RPCResponse{}, errors.New("no json-rpc response found in mcp sse stream")
	}
	return last, nil
}

func (c *httpClient) Initialize(ctx context.Context) (*InitializeResult, error) {
	raw, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      Implementation{Name: "zyhive", Version: "2.0"},
	})
	if err != nil {
		return nil, err
	}
	var res InitializeResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	// Best-effort initialized notification (stateless servers may return 202/204/400)
	notifBody, _ := json.Marshal(RPCRequest{JSONRPC: "2.0", Method: "notifications/initialized", Params: map[string]any{}})
	if req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(notifBody)); err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("MCP-Protocol-Version", ProtocolVersion)
		c.sessionMu.RLock()
		if c.sessionID != "" {
			req.Header.Set("Mcp-Session-Id", c.sessionID)
		}
		c.sessionMu.RUnlock()
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		if r, err := c.client.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 4096))
			r.Body.Close()
		}
	}
	return &res, nil
}

func (c *httpClient) ListTools(ctx context.Context) ([]Tool, error) {
	raw, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res ListToolsResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Tools, nil
}

func (c *httpClient) CallTool(ctx context.Context, name string, args json.RawMessage) (*CallToolResult, error) {
	var parsedArgs any = map[string]any{}
	if len(bytes.TrimSpace(args)) > 0 {
		if err := json.Unmarshal(args, &parsedArgs); err != nil {
			parsedArgs = map[string]any{}
		}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": parsedArgs,
	})
	if err != nil {
		return nil, err
	}
	var res CallToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *httpClient) Close() error { return nil }
