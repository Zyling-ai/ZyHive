// Chat handler — streaming SSE conversation endpoint.
//
// Architecture (post-worker refactor):
//
//	Browser → POST /api/agents/:id/chat
//	           ├─ Resolves session, builds RunFn closure, enqueues into SessionWorker
//	           └─ Subscribes this HTTP connection to the Broadcaster (SSE stream)
//
//	Runner executes in background goroutine — independent of HTTP connections.
//	Browser disconnect stops SSE but does NOT cancel the runner.
//
//	Browser reconnects → GET /api/agents/:id/chat/stream?sessionId=...
//	           └─ Subscribes to Broadcaster; gets buffered events first, then live.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/artifact"
	"github.com/Zyling-ai/zyhive/pkg/budget"
	"github.com/Zyling-ai/zyhive/pkg/chatlog"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/mcp"
	"github.com/Zyling-ai/zyhive/pkg/project"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/runner"
	"github.com/Zyling-ai/zyhive/pkg/session"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/Zyling-ai/zyhive/pkg/toolaudit"
	"github.com/Zyling-ai/zyhive/pkg/tools"
	"github.com/Zyling-ai/zyhive/pkg/usage"
	"github.com/gin-gonic/gin"
)

var subCounter atomic.Uint64

type chatHandler struct {
	cfg         *config.Config
	manager     *agent.Manager
	projectMgr  *project.Manager
	subagentMgr *subagent.Manager
	workerPool  *session.WorkerPool
	usageStore  *usage.Store // 记录每轮 token 用量到 .usage/*.jsonl
	// budgetStore — P1-02 budget brake. May be nil (disabled). When non-nil,
	// the SSE chat handler installs a BudgetCheck adapter on the runner so
	// turns are pre-flighted before any LLM call.
	budgetStore *budget.Store
	mcpMgr      *mcp.Manager
	runStore    *run.Store
}

// Chat POST /api/agents/:id/chat
// Enqueues the message into a background SessionWorker, then SSE-streams
// the broadcaster output. Disconnecting does NOT stop the runner.
func (h *chatHandler) Chat(c *gin.Context) {
	id := c.Param("id")
	ag, ok := h.manager.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	var body struct {
		Message   string   `json:"message" binding:"required"`
		SessionID string   `json:"sessionId"`
		Context   string   `json:"context"`
		Scenario  string   `json:"scenario"`
		SkillID   string   `json:"skillId"`
		Images    []string `json:"images"`
		History   []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"history"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	me, apiKey, model, err := h.resolveModel(ag)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	modelProvider := me.Provider
	_, resolvedBaseURL := config.ResolveCredentials(me, h.cfg.Providers)
	modelBaseURL := resolvedBaseURL

	store := session.NewStore(ag.SessionDir)
	sessionID, _, err := store.GetOrCreate(body.SessionID, ag.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "session error: " + err.Error()})
		return
	}

	// Snapshot legacy history (closure capture, no aliasing)
	legacyHist := make([]struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}, len(body.History))
	copy(legacyHist, body.History)

	// agCopy is a value copy; ag pointer is stable but we copy fields we need
	agID := ag.ID
	workspaceDir := ag.WorkspaceDir
	sessionDir := ag.SessionDir
	agEnv := ag.Env
	scenario := body.Scenario
	skillID := body.SkillID
	images := append([]string{}, body.Images...)
	extraContext := body.Context

	// RunFn is called by the worker goroutine with ctx=context.Background()
	modelSupportsTools := config.ModelSupportsTools(me)
	runFn := func(ctx context.Context, sid string, message string, bc *session.Broadcaster) error {
		return h.execRunner(ctx, agID, workspaceDir, sessionDir, model, apiKey,
			modelProvider, modelBaseURL,
			sid, message, extraContext, scenario, skillID, images, legacyHist, agEnv, bc,
			modelSupportsTools)
	}

	worker := h.workerPool.GetOrCreate(ag.ID, sessionID)

	if err := worker.Enqueue(session.RunRequest{
		AgentID:   ag.ID,
		SessionID: sessionID,
		Message:   body.Message,
		RunFn:     runFn,
	}); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}

	h.pipeSSE(c, worker)
}

// StreamSession GET /api/agents/:id/chat/stream?sessionId=...
// Reconnect: subscribe to an existing session's broadcaster.
func (h *chatHandler) StreamSession(c *gin.Context) {
	id := c.Param("id")
	if _, ok := h.manager.Get(id); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	sessionID := c.Query("sessionId")
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sessionId required"})
		return
	}
	worker := h.workerPool.Get(id, sessionID)
	if worker == nil {
		// Worker gone — generation finished before reconnect; signal idle
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		data, _ := json.Marshal(map[string]any{"type": "idle"})
		fmt.Fprintf(c.Writer, "data: %s\n\n", data)
		c.Writer.Flush()
		return
	}
	h.pipeSSE(c, worker)
}

// SessionStatus GET /api/agents/:id/chat/status?sessionId=...
func (h *chatHandler) SessionStatus(c *gin.Context) {
	sessionID := c.Query("sessionId")
	w := h.workerPool.Get(c.Param("id"), sessionID)
	if w == nil {
		c.JSON(http.StatusOK, gin.H{"status": "idle", "hasWorker": false})
		return
	}
	status := "idle"
	if w.IsBusy() {
		status = "generating"
	}
	c.JSON(http.StatusOK, gin.H{
		"status":         status,
		"hasWorker":      true,
		"bufferedEvents": w.Broadcaster.BufferLen(),
	})
}

// StopChat POST /api/agents/:id/chat/stop
// Cancels the currently active turn in the agent's SessionWorker so the LLM stream
// and any in-flight tool execution stop immediately while preserving partial output.
func (h *chatHandler) StopChat(c *gin.Context) {
	id := c.Param("id")
	if _, ok := h.manager.Get(id); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	var body struct {
		SessionID string `json:"sessionId"`
	}
	_ = c.ShouldBindJSON(&body)
	sid := strings.TrimSpace(body.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(c.Query("sessionId"))
	}
	if sid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sessionId required"})
		return
	}
	w := h.workerPool.Get(id, sid)
	if w == nil {
		c.JSON(http.StatusOK, gin.H{"ok": true, "stopped": false})
		return
	}
	stopped := w.CancelCurrent()
	c.JSON(http.StatusOK, gin.H{"ok": true, "stopped": stopped})
}

// CompactSession POST /api/agents/:id/sessions/:sid/compact
// Manually summarizes older turns in a session (like mainstream /compact) to free
// context window space and reduce per-turn token spend.
func (h *chatHandler) CompactSession(c *gin.Context) {
	id := c.Param("id")
	ag, ok := h.manager.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	sid := strings.TrimSpace(c.Param("sid"))
	if sid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sessionId required"})
		return
	}
	if h.workerPool != nil {
		if w := h.workerPool.Get(id, sid); w != nil && w.IsBusy() {
			c.JSON(http.StatusConflict, gin.H{"error": "当前会话正在生成回复，请等待完成或先停止后再压缩上下文"})
			return
		}
	}

	me, apiKey, model, err := h.resolveModel(ag)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, resolvedBaseURL := config.ResolveCredentials(me, h.cfg.Providers)
	llmClient := llm.NewClient(me.Provider, resolvedBaseURL)

	callLLM := func(ctx context.Context, systemPrompt, userMsg string) (string, error) {
		userJSON, _ := json.Marshal(userMsg)
		req := &llm.ChatRequest{
			Model:     model,
			APIKey:    apiKey,
			System:    systemPrompt,
			Messages:  []llm.ChatMessage{{Role: "user", Content: userJSON}},
			MaxTokens: 2048,
		}
		ch, err := llmClient.Stream(ctx, req)
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		for ev := range ch {
			if ev.Type == llm.EventTextDelta {
				sb.WriteString(ev.Text)
			}
			if ev.Type == llm.EventError && ev.Err != nil {
				return sb.String(), ev.Err
			}
		}
		return sb.String(), nil
	}

	store := session.NewStore(ag.SessionDir)
	tokensBefore := store.EstimateTokens(sid)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()

	compacted, err := session.CompactWithKeep(ctx, store, sid, callLLM, ag.WorkspaceDir, 4)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "压缩失败: " + err.Error()})
		return
	}
	tokensAfter := store.EstimateTokens(sid)
	c.JSON(http.StatusOK, gin.H{
		"ok":           true,
		"compacted":    compacted,
		"tokensBefore": tokensBefore,
		"tokensAfter":  tokensAfter,
	})
}

// pipeSSE subscribes to the worker's broadcaster and streams events via SSE.
// Browser disconnect stops the SSE pipe but does NOT cancel the runner.
func (h *chatHandler) pipeSSE(c *gin.Context, worker *session.SessionWorker) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	subKey := fmt.Sprintf("sse-%d", subCounter.Add(1))
	ch, unsub := worker.Broadcaster.Subscribe(subKey)
	defer unsub()

	// Keepalive ticker: send SSE comment every 15s so intermediate proxies
	// (Clash, nginx, CF) don't drop the connection during long LLM processing.
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	c.Stream(func(w io.Writer) bool {
		select {
		case ev, ok := <-ch:
			if !ok {
				return false
			}
			fmt.Fprintf(w, "data: %s\n\n", ev.Data)
			return ev.Type != "done" && ev.Type != "error" && ev.Type != "cancelled"
		case <-ticker.C:
			// SSE comment — ignored by browser but resets any proxy idle timer
			fmt.Fprintf(w, ": keepalive\n\n")
			return true
		case <-c.Request.Context().Done():
			return false // browser left; runner continues
		}
	})
}

// execRunner creates and runs a runner.Runner, publishing events to bc.
// Called exclusively from inside a SessionWorker goroutine with context.Background().
func (h *chatHandler) execRunner(
	ctx context.Context,
	agentID, workspaceDir, sessionDir,
	model, apiKey,
	provider, baseURL,
	sessionID, message,
	extraContext, scenario, skillID string,
	images []string,
	legacyHistory []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	},
	agEnv map[string]string,
	bc *session.Broadcaster,
	supportsTools bool,
) error {
	llmClient := llm.NewClient(provider, baseURL)
	store := session.NewStore(sessionDir)

	var toolRegistry *tools.Registry
	if scenario == "skill-studio" && skillID != "" {
		toolRegistry = tools.NewSkillStudio(workspaceDir, filepath.Dir(workspaceDir), agentID, skillID)
	} else {
		toolRegistry = tools.New(workspaceDir, filepath.Dir(workspaceDir), agentID)
		if h.projectMgr != nil {
			toolRegistry.WithProjectAccess(h.projectMgr)
		}
		if h.mcpMgr != nil {
			toolRegistry.WithMCPManager(h.mcpMgr)
		}
		if len(h.cfg.EnterpriseConnectors) > 0 {
			toolRegistry.WithEnterpriseConnectors(h.cfg.EnterpriseConnectors)
		}
	}
	if len(agEnv) > 0 {
		toolRegistry.WithEnv(agEnv)
	}
	if h.subagentMgr != nil {
		toolRegistry.WithSubagentManager(h.subagentMgr)
		toolRegistry.WithAgentLister(func() []tools.AgentSummary {
			list := h.manager.List()
			out := make([]tools.AgentSummary, 0, len(list))
			for _, a := range list {
				if !a.System {
					out = append(out, tools.AgentSummary{ID: a.ID, Name: a.Name, Description: a.Description})
				}
			}
			return out
		})
	}
	toolRegistry.WithSessionID(sessionID)

	// Allow the agent to update its own env vars via self_set_env / self_delete_env.
	if scenario != "skill-studio" {
		agIDcopy := agentID
		toolRegistry.WithEnvUpdater(func(key, value string, remove bool) error {
			return h.manager.SetAgentEnvVar(agIDcopy, key, value, remove)
		})
	}

	// Web UI file sender: render files inline in the chat window.
	//   Images      → [media_url:URL] → AiChat.vue renders as <img>
	//   Other files → [file_card:URL|NAME|SIZE] → AiChat.vue renders as download card
	if scenario != "skill-studio" {
		baseURL := h.cfg.Gateway.BaseURL()
		webSender := func(filePath string) (string, error) {
			info, err := os.Stat(filePath)
			if err != nil {
				return "", fmt.Errorf("file not found: %v", err)
			}
			name := filepath.Base(filePath)
			ext := strings.ToLower(filepath.Ext(name))

			// Images use the same one-time Artifact credential as downloads.
			imageExts := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}
			if imageExts[ext] {
				mediaURL, err := artifact.DefaultTickets.IssueURLFor(baseURL, "/api/media", filePath, 0)
				if err != nil {
					return "", fmt.Errorf("create media credential: %w", err)
				}
				sizeKB := float64(info.Size()) / 1024
				return fmt.Sprintf("[media_url:%s] (%.1f KB)", mediaURL, sizeKB), nil
			}

			// Other files: file card marker rendered by AiChat.vue
			dlURL, err := artifact.DefaultTickets.IssueURL(baseURL, filePath, 0)
			if err != nil {
				return "", fmt.Errorf("create download credential: %w", err)
			}
			sizeKB := float64(info.Size()) / 1024
			var sizeStr string
			if sizeKB < 1024 {
				sizeStr = fmt.Sprintf("%.1f KB", sizeKB)
			} else {
				sizeStr = fmt.Sprintf("%.2f MB", sizeKB/1024)
			}
			return fmt.Sprintf("[file_card:%s|%s|%s]", dlURL, name, sizeStr), nil
		}
		toolRegistry.WithFileSender(webSender, baseURL)
	}
	var agentPolicy json.RawMessage
	if ag, ok := h.manager.Get(agentID); ok {
		agentPolicy = ag.ToolPolicyRaw
	}
	if err := toolRegistry.ConfigureGovernance(
		h.cfg.ToolPolicyRaw,
		agentPolicy,
		ApprovalBroker(),
		approvalTimeout(),
	); err != nil {
		// ConfigureGovernance has already removed every tool.
		log.Printf("[policy] blocked all tools for agent %s: %v", agentID, err)
	}

	var preHistory []llm.ChatMessage
	if sessionID == "" {
		for _, m := range legacyHistory {
			if m.Role == "user" || m.Role == "assistant" {
				content, _ := json.Marshal(m.Content)
				preHistory = append(preHistory, llm.ChatMessage{Role: m.Role, Content: content})
			}
		}
	}

	// 构造 UsageRecorder (chat API 之前遗漏此字段, 导致所有对话 output_tokens 记录为 0)
	var usageRec func(in, out int, provider, model, agentID, sessionID string)
	if h.usageStore != nil {
		us := h.usageStore
		usageRec = func(in, out int, providerIn, modelIn, agentIDIn, sessionIDIn string) {
			rec := usage.Record{
				ID:           usage.NewID(),
				AgentID:      agentIDIn,
				SessionID:    sessionIDIn,
				Provider:     providerIn,
				Model:        modelIn,
				InputTokens:  in,
				OutputTokens: out,
				Cost:         usage.EstimateCost(modelIn, in, out),
				CreatedAt:    time.Now().Unix(),
			}
			_ = us.Append(rec)
		}
	}
	// 构造能力上下文（工具体检 + WISHLIST）让 AI 感知真实能力边界
	ag, _ := h.manager.Get(agentID)
	capCtx := ""
	if ag != nil {
		capCtx = agent.BuildCapabilitiesContext(toolRegistry, ag, h.cfg, workspaceDir)
	}
	fbClient, fbModel, fbKey, fbProvider, fbSupportsTools := h.resolveFallback(ag, model)
	r := runner.New(runner.Config{
		AgentID:               agentID,
		WorkspaceDir:          workspaceDir,
		Model:                 model,
		APIKey:                apiKey,
		Provider:              provider,
		SessionID:             sessionID,
		LLM:                   llmClient,
		FallbackLLM:           fbClient,
		FallbackModel:         fbModel,
		FallbackAPIKey:        fbKey,
		FallbackProvider:      fbProvider,
		FallbackSupportsTools: fbSupportsTools,
		Tools:                 toolRegistry,
		SupportsTools:         supportsTools,
		Session:               store,
		ExtraContext:          extraContext,
		Images:                images,
		PreloadedHistory:      preHistory,
		ProjectContext:        runner.BuildProjectContext(h.projectMgr, agentID),
		AgentEnv:              agEnv,
		UsageRecorder:         usageRec,
		BudgetCheck:           h.budgetCheckAdapter(),
		CapabilitiesContext:   capCtx,
		CurrentSessionContext: agent.BuildSessionContext(store, sessionID),
		ToolAudit:             toolaudit.New(filepath.Dir(workspaceDir)),
		RunStore:              h.runStore,
		RunSource:             "chat",
	})

	// Chatlog: write user message entry
	clMgr := chatlog.NewManager(workspaceDir)
	channelID := "web"
	if sessionID != "" {
		channelID = "web"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_ = clMgr.Append(chatlog.Entry{
		Ts:          now,
		SessionID:   sessionID,
		ChannelID:   channelID,
		ChannelType: "web",
		Role:        "user",
		Content:     message,
	})

	// Run and collect assistant response for chatlog
	var assistantText strings.Builder
	for ev := range r.Run(ctx, message) {
		bc.Publish(session.BroadcastEvent{
			Type: ev.Type,
			Data: runEventToJSON(ev),
		})
		if ev.Type == "text_delta" {
			assistantText.WriteString(ev.Text)
		}
	}

	// Chatlog: write assistant response entry
	if assistantText.Len() > 0 {
		_ = clMgr.Append(chatlog.Entry{
			Ts:          time.Now().UTC().Format(time.RFC3339),
			SessionID:   sessionID,
			ChannelID:   channelID,
			ChannelType: "web",
			Role:        "assistant",
			Content:     assistantText.String(),
		})
	}

	return nil
}

// runEventToJSON serialises a RunEvent to SSE-ready JSON bytes.
func runEventToJSON(ev runner.RunEvent) []byte {
	m := map[string]any{"type": ev.Type}
	switch ev.Type {
	case "text_delta", "thinking_delta":
		m["text"] = ev.Text
	case "tool_result":
		m["text"] = ev.Text
		// 并行 tool 场景下前端必须按此 ID 精准匹配, 不能靠 activeToolId 猜测
		if ev.ToolCallID != "" {
			m["tool_call_id"] = ev.ToolCallID
		}
	case "tool_call":
		if ev.ToolCall != nil {
			m["tool_call"] = ev.ToolCall
		}
	case "error":
		m["error"] = fmt.Sprintf("%v", ev.Error)
	case "usage":
		m["input_tokens"] = ev.InputTokens
		m["output_tokens"] = ev.OutputTokens
		if ev.CacheReadTokens > 0 {
			m["cache_read_tokens"] = ev.CacheReadTokens
		}
		if ev.CacheWriteTokens > 0 {
			m["cache_write_tokens"] = ev.CacheWriteTokens
		}
	case "done":
		m["sessionId"] = ev.SessionID
		m["tokenEstimate"] = ev.TokenEstimate
		if ev.RunID != "" {
			m["runId"] = ev.RunID
		}
		// Only include token counts if both are non-zero (complete data)
		// Avoids overwriting a correct usage event with a partial done event
		if ev.InputTokens > 0 && ev.OutputTokens > 0 {
			m["input_tokens"] = ev.InputTokens
			m["output_tokens"] = ev.OutputTokens
		}
		if ev.CacheReadTokens > 0 {
			m["cache_read_tokens"] = ev.CacheReadTokens
		}
	case "cancelled":
		m["sessionId"] = ev.SessionID
		m["tokenEstimate"] = ev.TokenEstimate
		m["text"] = ev.Text
		if ev.RunID != "" {
			m["runId"] = ev.RunID
		}
		if ev.InputTokens > 0 || ev.OutputTokens > 0 {
			m["input_tokens"] = ev.InputTokens
			m["output_tokens"] = ev.OutputTokens
		}
		if ev.CacheReadTokens > 0 {
			m["cache_read_tokens"] = ev.CacheReadTokens
		}
	case "failover":
		m["text"] = ev.Text
	case "compaction_start":
		m["tokens_before"] = ev.CompactionTokensBefore
	case "compaction_end":
		m["tokens_before"] = ev.CompactionTokensBefore
		m["tokens_after"] = ev.CompactionTokensAfter
		if ev.Text != "" {
			m["error"] = ev.Text
		}
	}
	data, _ := json.Marshal(m)
	return data
}

// budgetCheckAdapter returns a runner BudgetCheck callback wired to
// h.budgetStore, or nil when no budget store is configured. The runner
// treats nil as "no enforcement", preserving today's behaviour.
func (h *chatHandler) budgetCheckAdapter() func(string) runner.BudgetCheckResult {
	if h.budgetStore == nil {
		return nil
	}
	store := h.budgetStore
	return func(agentID string) runner.BudgetCheckResult {
		r := store.BeforeRun(agentID)
		return runner.BudgetCheckResult{
			Allowed:       r.Allowed,
			Scope:         r.Scope,
			Used:          r.Used,
			EffectiveCap:  r.EffectiveCap,
			Reason:        r.Reason,
			WarnInjection: r.WarnInjection,
		}
	}
}

// resolveModel finds the model entry and API key for an agent.
func (h *chatHandler) resolveModel(ag *agent.Agent) (*config.ModelEntry, string, string, error) {
	var me *config.ModelEntry
	if ag.ModelID != "" {
		me = h.cfg.FindModel(ag.ModelID)
	}
	if me == nil && ag.Model != "" {
		for i := range h.cfg.Models {
			if h.cfg.Models[i].ProviderModel() == ag.Model {
				me = &h.cfg.Models[i]
				break
			}
		}
	}
	if me == nil {
		me = h.cfg.DefaultModel()
	}
	if me == nil {
		return nil, "", "", fmt.Errorf("no model configured")
	}
	key := resolveKeyWithProviders(me, h.cfg.Providers)
	if key == "" && llm.RequiresAPIKey(me.Provider) {
		return nil, "", "", fmt.Errorf("no API key configured (set %s env var or add key in model settings)", envVarForProvider[me.Provider])
	}
	// 检查 provider 健康状态: 用了一个已测试为 error 的 provider, 提前给出明确提示
	// (不阻止调用——也许是临时故障, 但提示用户)
	if me.ProviderID != "" {
		for _, p := range h.cfg.Providers {
			if p.ID == me.ProviderID && p.Status == "error" {
				return nil, "", "", fmt.Errorf("当前模型 %q 绑定的 API Key（%s）上次测试失败（invalid/expired），请先去「模型配置」重新测试或更换 API Key", me.Name, p.Name)
			}
		}
	}
	return me, key, me.ProviderModel(), nil
}

// resolveFallback returns the backup LLM client and credentials when the agent
// has configured a valid FallbackModelID different from its primary model.
func (h *chatHandler) resolveFallback(ag *agent.Agent, primaryModel string) (llm.Client, string, string, string, *bool) {
	if ag == nil || ag.FallbackModelID == "" {
		return nil, "", "", "", nil
	}
	fb := h.cfg.FindModel(ag.FallbackModelID)
	if fb == nil {
		return nil, "", "", "", nil
	}
	fbModel := fb.ProviderModel()
	if fbModel == "" || fbModel == primaryModel {
		return nil, "", "", "", nil
	}
	apiKey, baseURL := config.ResolveCredentials(fb, h.cfg.Providers)
	if apiKey == "" && llm.RequiresAPIKey(fb.Provider) {
		return nil, "", "", "", nil
	}
	st := config.ModelSupportsTools(fb)
	return llm.NewClient(fb.Provider, baseURL), fbModel, apiKey, fb.Provider, &st
}

// ListSessions GET /api/agents/:id/sessions
func (h *chatHandler) ListSessions(c *gin.Context) {
	id := c.Param("id")
	ag, ok := h.manager.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	store := session.NewStore(ag.SessionDir)
	sessions, err := store.ListSessions()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, sessions)
}

// GetSession GET /api/agents/:id/sessions/:sid
func (h *chatHandler) GetSession(c *gin.Context) {
	id := c.Param("id")
	ag, ok := h.manager.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	sid := c.Param("sid")
	store := session.NewStore(ag.SessionDir)
	entries, err := store.ReadAll(sid)
	if err != nil {
		// Subagent sessions are stored in a "subagent/" subdirectory; fall back to it.
		subStore := session.NewStore(filepath.Join(ag.SessionDir, "subagent"))
		entries, err = subStore.ReadAll(sid)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
	}

	// Convert raw JSONL entries to UI-friendly {messages:[{role,text,toolCalls,isCompact}]} format.
	type UIMessage struct {
		Role      string                   `json:"role"`
		Text      string                   `json:"text"`
		ToolCalls []session.ToolCallRecord `json:"toolCalls,omitempty"`
		IsCompact bool                     `json:"isCompact,omitempty"`
	}
	type UISession struct {
		Messages []UIMessage `json:"messages"`
	}

	var msgs []UIMessage
	for _, raw := range entries {
		var base struct {
			Type string `json:"type"`
		}
		if err2 := json.Unmarshal(raw, &base); err2 != nil {
			continue
		}
		switch base.Type {
		case "message":
			var me session.MessageEntry
			if err2 := json.Unmarshal(raw, &me); err2 != nil {
				continue
			}
			// Extract displayable text from content (string or block array)
			text := extractTextFromContent(me.Message.Content)
			msgs = append(msgs, UIMessage{
				Role:      me.Message.Role,
				Text:      text,
				ToolCalls: me.Message.ToolCalls,
			})
		case "compaction":
			msgs = append(msgs, UIMessage{
				Role:      "system",
				Text:      "更早的内容已压缩",
				IsCompact: true,
			})
		}
	}
	if msgs == nil {
		msgs = []UIMessage{}
	}
	c.JSON(http.StatusOK, UISession{Messages: msgs})
}

// extractTextFromContent pulls displayable text from a message content field.
// Content can be a plain string or an array of content blocks.
func extractTextFromContent(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	// Try plain string first
	var s string
	if err := json.Unmarshal(content, &s); err == nil {
		return s
	}
	// Try content block array
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &blocks); err == nil {
		var parts []string
		for _, b := range blocks {
			if b.Type == "text" && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}
