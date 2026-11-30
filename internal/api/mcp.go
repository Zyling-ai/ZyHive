// internal/api/mcp.go — MCP Server registry CRUD + probe + ZyHive MCP Server endpoint.
//
// Routes:
//   POST   /api/mcp                  — ZyHive MCP Server (Streamable HTTP JSON-RPC 2.0)
//   GET    /api/mcp/servers          — list configured external MCP servers
//   POST   /api/mcp/servers          — add external MCP server
//   PATCH  /api/mcp/servers/:id      — update external MCP server
//   DELETE /api/mcp/servers/:id      — delete external MCP server
//   POST   /api/mcp/servers/:id/test — probe server & return discovered tools
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/mcp"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/Zyling-ai/zyhive/pkg/tools"
	"github.com/gin-gonic/gin"
)

var errMCPServerNotFound = errors.New("mcp server not found")

type mcpHandler struct {
	cfg         *config.Config
	cfgPath     string
	mcpMgr      *mcp.Manager
	agentMgr    *agent.Manager
	pool        *agent.Pool
	subagentMgr *subagent.Manager
	server      *mcp.Server
}

func newMCPHandler(
	cfg *config.Config,
	cfgPath string,
	mcpMgr *mcp.Manager,
	agentMgr *agent.Manager,
	pool *agent.Pool,
	subagentMgr *subagent.Manager,
) *mcpHandler {
	h := &mcpHandler{
		cfg:         cfg,
		cfgPath:     cfgPath,
		mcpMgr:      mcpMgr,
		agentMgr:    agentMgr,
		pool:        pool,
		subagentMgr: subagentMgr,
	}
	h.server = h.buildZyHiveMCPServer()
	return h
}

func (h *mcpHandler) buildZyHiveMCPServer() *mcp.Server {
	srv := mcp.NewServer("zyhive", AppVersion)

	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "zyhive_list_agents",
			Description: "List all AI team members managed by this ZyHive instance (id, name, model, status, description).",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		Handler: func(_ context.Context, _ json.RawMessage) (string, error) {
			if h.agentMgr == nil {
				return "[]", nil
			}
			agents := h.agentMgr.List()
			out := make([]AgentInfo, 0, len(agents))
			for _, a := range agents {
				out = append(out, agentToInfo(a))
			}
			data, _ := json.MarshalIndent(out, "", "  ")
			return string(data), nil
		},
	})

	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "zyhive_dispatch_task",
			Description: "Dispatch a task or prompt to a specific ZyHive AI member. Set async=true to spawn a background task and immediately return its taskId.",
			InputSchema: json.RawMessage(`{
				"type":"object",
				"properties":{
					"agentId":{"type":"string","description":"Target AI member ID (e.g. main, research-lead)"},
					"task":{"type":"string","description":"Instruction or task description for the agent"},
					"async":{"type":"boolean","description":"If true, spawn asynchronously and return taskId"}
				},
				"required":["agentId","task"]
			}`),
		},
		Handler: func(ctx context.Context, args json.RawMessage) (string, error) {
			var p struct {
				AgentID string `json:"agentId"`
				Task    string `json:"task"`
				Async   bool   `json:"async"`
			}
			if err := json.Unmarshal(args, &p); err != nil || strings.TrimSpace(p.AgentID) == "" || strings.TrimSpace(p.Task) == "" {
				return "", fmt.Errorf("agentId and task are required")
			}
			if h.agentMgr == nil {
				return "", fmt.Errorf("agent manager unavailable")
			}
			if _, ok := h.agentMgr.Get(p.AgentID); !ok {
				return "", fmt.Errorf("agent %q not found", p.AgentID)
			}
			if p.Async && h.subagentMgr != nil {
				task, err := h.subagentMgr.Spawn(subagent.SpawnOpts{
					AgentID: p.AgentID,
					Task:    p.Task,
					Label:   "mcp-dispatch",
				})
				if err != nil {
					return "", err
				}
				data, _ := json.Marshal(map[string]any{"taskId": task.ID, "status": "queued", "agentId": p.AgentID})
				return string(data), nil
			}
			if h.pool == nil {
				return "", fmt.Errorf("agent runner pool unavailable")
			}
			return h.pool.RunWithSource(ctx, p.AgentID, p.Task, "mcp")
		},
	})

	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "zyhive_list_tasks",
			Description: "List background tasks dispatched across the ZyHive team.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer","description":"Maximum tasks to return (default 20)"}}}`),
		},
		Handler: func(_ context.Context, args json.RawMessage) (string, error) {
			if h.subagentMgr == nil {
				return "[]", nil
			}
			var p struct {
				Limit int `json:"limit"`
			}
			_ = json.Unmarshal(args, &p)
			if p.Limit <= 0 {
				p.Limit = 20
			}
			tasks := h.subagentMgr.List("")
			if len(tasks) > p.Limit {
				tasks = tasks[:p.Limit]
			}
			data, _ := json.MarshalIndent(tasks, "", "  ")
			return string(data), nil
		},
	})

	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "zyhive_list_approvals",
			Description: "List pending tool-call approval requests waiting for human confirmation.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		},
		Handler: func(_ context.Context, _ json.RawMessage) (string, error) {
			broker := ApprovalBroker()
			if broker == nil {
				return "[]", nil
			}
			data, _ := json.MarshalIndent(broker.ListPending(""), "", "  ")
			return string(data), nil
		},
	})

	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "zyhive_decide_approval",
			Description: "Approve or deny a pending ZyHive tool approval request by ID.",
			InputSchema: json.RawMessage(`{
				"type":"object",
				"properties":{
					"id":{"type":"string","description":"Approval request ID"},
					"approved":{"type":"boolean","description":"true to approve, false to deny"},
					"reason":{"type":"string","description":"Optional operator note"}
				},
				"required":["id","approved"]
			}`),
		},
		Handler: func(_ context.Context, args json.RawMessage) (string, error) {
			var p struct {
				ID       string `json:"id"`
				Approved bool   `json:"approved"`
				Reason   string `json:"reason"`
			}
			if err := json.Unmarshal(args, &p); err != nil || p.ID == "" {
				return "", fmt.Errorf("id is required")
			}
			broker := ApprovalBroker()
			if broker == nil {
				return "", fmt.Errorf("approval broker unavailable")
			}
			if err := broker.Decide(p.ID, tools.ApprovalDecision{
				Approved: p.Approved,
				Reason:   p.Reason,
				By:       "mcp",
			}); err != nil {
				return "", err
			}
			data, _ := json.Marshal(map[string]any{"ok": true, "id": p.ID, "approved": p.Approved})
			return string(data), nil
		},
	})

	srv.RegisterTool(mcp.ServerTool{
		Tool: mcp.Tool{
			Name:        "zyhive_list_runs",
			Description: "List recent durable agent Runs with token usage, prompt cache hit rate, cost, and execution status.",
			InputSchema: json.RawMessage(`{
				"type":"object",
				"properties":{
					"agentId":{"type":"string","description":"Optional filter by agent ID"},
					"status":{"type":"string","description":"Optional filter by status (succeeded|failed|interrupted|running)"},
					"limit":{"type":"integer","description":"Max runs to return (default 20)"}
				}
			}`),
		},
		Handler: func(_ context.Context, args json.RawMessage) (string, error) {
			var store *run.Store
			if h.pool != nil {
				store = h.pool.RunStore()
			}
			if store == nil {
				return `{"runs":[],"stats":{}}`, nil
			}
			var p struct {
				AgentID string `json:"agentId"`
				Status  string `json:"status"`
				Limit   int    `json:"limit"`
			}
			_ = json.Unmarshal(args, &p)
			if p.Limit <= 0 {
				p.Limit = 20
			}
			runs, stats, err := store.ListRuns(run.ListFilter{
				AgentID: p.AgentID,
				Status:  p.Status,
				Limit:   p.Limit,
			})
			if err != nil {
				return "", err
			}
			data, _ := json.MarshalIndent(map[string]any{"runs": runs, "stats": stats}, "", "  ")
			return string(data), nil
		},
	})

	return srv
}

// ServeMCP handles POST /api/mcp (ZyHive MCP Server endpoint).
func (h *mcpHandler) ServeMCP(c *gin.Context) {
	h.server.ServeHTTP(c.Writer, c.Request)
}

type mcpServerView struct {
	config.MCPServerEntry
	ToolCount int `json:"toolCount"`
}

func maskHeaders(hdrs map[string]string) map[string]string {
	if len(hdrs) == 0 {
		return nil
	}
	out := make(map[string]string, len(hdrs))
	for k, v := range hdrs {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "auth") || strings.Contains(lk, "key") || strings.Contains(lk, "token") || strings.Contains(lk, "secret") {
			out[k] = maskKey(v)
		} else {
			out[k] = v
		}
	}
	return out
}

func maskEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = maskKey(v)
	}
	return out
}

// ListServers GET /api/mcp/servers
func (h *mcpHandler) ListServers(c *gin.Context) {
	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	views := make([]mcpServerView, 0, len(snapshot.MCPServers))
	for _, s := range snapshot.MCPServers {
		sanitized := s
		sanitized.Headers = maskHeaders(s.Headers)
		sanitized.Env = maskEnv(s.Env)
		views = append(views, mcpServerView{
			MCPServerEntry: sanitized,
			ToolCount:      h.mcpMgr.DiscoveredToolCount(s.ID),
		})
	}
	c.JSON(http.StatusOK, gin.H{"servers": views})
}

// CreateServer POST /api/mcp/servers
func (h *mcpHandler) CreateServer(c *gin.Context) {
	var body config.MCPServerEntry
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Transport = strings.ToLower(strings.TrimSpace(body.Transport))
	body.Command = strings.TrimSpace(body.Command)
	body.URL = strings.TrimSpace(body.URL)
	if body.Transport == "" {
		if body.Command != "" {
			body.Transport = "stdio"
		} else {
			body.Transport = "http"
		}
	}
	if body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}
	if body.Transport == "stdio" && body.Command == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "command is required for stdio transport"})
		return
	}
	if body.Transport == "http" && body.URL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url is required for http transport"})
		return
	}
	if body.Transport != "stdio" && body.Transport != "http" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "transport must be stdio or http"})
		return
	}
	if body.ID == "" {
		body.ID = "mcp-" + config.RandID()
	}
	if body.Status == "" {
		body.Status = "untested"
	}

	var updatedList []config.MCPServerEntry
	if err := config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		candidate.MCPServers = append(candidate.MCPServers, body)
		updatedList = append([]config.MCPServerEntry(nil), candidate.MCPServers...)
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.mcpMgr != nil {
		h.mcpMgr.Sync(updatedList)
	}
	resp := body
	resp.Headers = maskHeaders(resp.Headers)
	resp.Env = maskEnv(resp.Env)
	c.JSON(http.StatusCreated, gin.H{"server": resp})
}

// UpdateServer PATCH /api/mcp/servers/:id
func (h *mcpHandler) UpdateServer(c *gin.Context) {
	id := c.Param("id")
	var patch struct {
		Name           *string           `json:"name"`
		Transport      *string           `json:"transport"`
		Command        *string           `json:"command"`
		Args           []string          `json:"args"`
		Env            map[string]string `json:"env"`
		URL            *string           `json:"url"`
		Headers        map[string]string `json:"headers"`
		AllowLocalhost *bool             `json:"allowLocalhost"`
		TimeoutSec     *int              `json:"timeoutSec"`
		Enabled        *bool             `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&patch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body: " + err.Error()})
		return
	}

	var updated config.MCPServerEntry
	var updatedList []config.MCPServerEntry
	err := config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		for i := range candidate.MCPServers {
			if candidate.MCPServers[i].ID != id {
				continue
			}
			s := &candidate.MCPServers[i]
			if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
				s.Name = strings.TrimSpace(*patch.Name)
			}
			if patch.Transport != nil && strings.TrimSpace(*patch.Transport) != "" {
				s.Transport = strings.ToLower(strings.TrimSpace(*patch.Transport))
			}
			if patch.Command != nil {
				s.Command = strings.TrimSpace(*patch.Command)
			}
			if patch.Args != nil {
				s.Args = patch.Args
			}
			if patch.Env != nil {
				if s.Env == nil {
					s.Env = map[string]string{}
				}
				for k, v := range patch.Env {
					if !ismasked(v) {
						s.Env[k] = v
					}
				}
			}
			if patch.URL != nil {
				s.URL = strings.TrimSpace(*patch.URL)
			}
			if patch.Headers != nil {
				if s.Headers == nil {
					s.Headers = map[string]string{}
				}
				for k, v := range patch.Headers {
					if !ismasked(v) {
						s.Headers[k] = v
					}
				}
			}
			if patch.AllowLocalhost != nil {
				s.AllowLocalhost = *patch.AllowLocalhost
			}
			if patch.TimeoutSec != nil {
				s.TimeoutSec = *patch.TimeoutSec
			}
			if patch.Enabled != nil {
				s.Enabled = *patch.Enabled
			}
			updated = *s
			updatedList = append([]config.MCPServerEntry(nil), candidate.MCPServers...)
			return nil
		}
		return errMCPServerNotFound
	})
	if errors.Is(err, errMCPServerNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "mcp server not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.mcpMgr != nil {
		h.mcpMgr.Sync(updatedList)
	}
	updated.Headers = maskHeaders(updated.Headers)
	updated.Env = maskEnv(updated.Env)
	c.JSON(http.StatusOK, gin.H{"server": updated})
}

// DeleteServer DELETE /api/mcp/servers/:id
func (h *mcpHandler) DeleteServer(c *gin.Context) {
	id := c.Param("id")
	var updatedList []config.MCPServerEntry
	err := config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		found := false
		next := make([]config.MCPServerEntry, 0, len(candidate.MCPServers))
		for _, s := range candidate.MCPServers {
			if s.ID == id {
				found = true
				continue
			}
			next = append(next, s)
		}
		if !found {
			return errMCPServerNotFound
		}
		candidate.MCPServers = next
		updatedList = append([]config.MCPServerEntry(nil), next...)
		return nil
	})
	if errors.Is(err, errMCPServerNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "mcp server not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if h.mcpMgr != nil {
		h.mcpMgr.Sync(updatedList)
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// TestServer POST /api/mcp/servers/:id/test
func (h *mcpHandler) TestServer(c *gin.Context) {
	id := c.Param("id")
	snapshot, err := config.Snapshot(h.cfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var entry *config.MCPServerEntry
	for i := range snapshot.MCPServers {
		if snapshot.MCPServers[i].ID == id {
			entry = &snapshot.MCPServers[i]
			break
		}
	}
	if entry == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "mcp server not found"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()

	var (
		toolsList []mcp.Tool
		probeErr  error
	)
	if entry.Enabled && h.mcpMgr != nil {
		toolsList, probeErr = h.mcpMgr.ConnectOrRefresh(ctx, *entry)
	} else {
		_, toolsList, probeErr = mcp.Probe(ctx, *entry)
	}

	status := "ok"
	errMsg := ""
	if probeErr != nil {
		status = "error"
		errMsg = probeErr.Error()
	}

	_ = config.Transaction(h.cfgPath, h.cfg, func(candidate *config.Config) error {
		for i := range candidate.MCPServers {
			if candidate.MCPServers[i].ID == id {
				candidate.MCPServers[i].Status = status
				return nil
			}
		}
		return nil
	})

	if probeErr != nil {
		c.JSON(http.StatusOK, gin.H{"status": status, "error": errMsg, "tools": []mcp.Tool{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": status, "tools": toolsList, "toolCount": len(toolsList)})
}
