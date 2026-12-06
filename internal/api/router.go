// Package api registers all REST API routes.
package api

import (
	"bufio"
	"context"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/budget"
	"github.com/Zyling-ai/zyhive/pkg/channel"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/cron"
	"github.com/Zyling-ai/zyhive/pkg/goal"
	"github.com/Zyling-ai/zyhive/pkg/logging"
	"github.com/Zyling-ai/zyhive/pkg/mcp"
	"github.com/Zyling-ai/zyhive/pkg/project"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/session"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/Zyling-ai/zyhive/pkg/usage"
	"github.com/gin-gonic/gin"
)

// configFilePath is the active config file path; set at startup from --config flag.
// All API writes go to this file so config changes survive restarts.
var configFilePath = "aipanel.json"

// AppVersion is set at startup from main.Version (injected via ldflags).
// Default "dev" is used when running without a proper build.
var AppVersion = "dev"

// BotControl groups the functions needed by the channel handler to manage running bots.
type BotControl struct {
	Start func(agentID, channelID, token string) // start or restart a bot
	Stop  func(agentID, channelID string)        // stop a bot
	// Notify runs the agent in the named channel's per-chat session and sends
	// the response to the specified chat. Pass channelID="" to use the first active bot.
	Notify func(ctx context.Context, agentID, channelID string, chatID, threadID int64, prompt string) error
}

// RegisterRoutes mounts all API handlers onto the Gin engine.
// cfgPath is the active config file path (--config flag value); all writes go there.
func RegisterRoutes(r *gin.Engine, cfg *config.Config, cfgPath string, mgr *agent.Manager, pool *agent.Pool, cronEngine *cron.Engine, uiFS fs.FS, runnerFunc channel.RunnerFunc, botCtrl BotControl, projectMgr *project.Manager, subagentMgr *subagent.Manager, workerPool *session.WorkerPool, usageStore *usage.Store, budgetStore *budget.Store) {
	configFilePath = cfgPath // wire the active config path for all API handlers
	rf := runnerFunc
	r.Use(securityHeadersMiddleware())
	r.Use(corsMiddleware(cfg.Gateway))
	// P0-01: trace_id middleware MUST run before requestLogger so logs can
	// reference it. We log the trace id later via slog.FromContext.
	r.Use(logging.TraceMiddleware())
	r.Use(requestLogger())
	// 26.5.10v4 (B003): cap request body at 4 MiB by default to defeat
	// OOM DoS via giant POST bodies. Override with env
	// ZYHIVE_MAX_REQUEST_BODY_MB. File-upload endpoints are exempted (they
	// have their own per-chunk io.LimitReader).
	r.Use(bodyLimitMiddleware())
	log.Printf("[api] request body limit: %s", describeBodyLimit())

	// File download endpoint — one-time, short-lived Artifact credential.
	// It is outside admin auth because the ticket itself is the scoped grant.
	dlH := &downloadHandler{manager: mgr}
	r.GET("/api/download", dlH.ServeFile)

	// Public: version info (no auth required — needed for login page)
	r.GET("/api/version", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"version": AppVersion})
	})

	// Public: update status (no auth — frontend polls during restart)
	updH := &updateHandler{fallbackPort: cfg.Gateway.Port}
	r.GET("/api/update/status", updH.Status)

	configGuard := &configAccessGuard{}
	v1 := r.Group("/api")
	v1.Use(configGuard.middleware)
	v1.Use(authMiddleware(cfg.Auth.Token))

	// Update (check + apply)
	v1.GET("/update/check", updH.Check)
	v1.POST("/update/apply", updH.Apply)

	// Agents
	agentH := &agentHandler{cfg: cfg, manager: mgr, pool: pool, botCtrl: botCtrl, cronEngine: cronEngine}
	agents := v1.Group("/agents")
	{
		agents.GET("", agentH.List)
		agents.POST("", agentH.Create)
		agents.GET("/:id", agentH.Get)
		agents.PATCH("/:id", agentH.Update)
		agents.DELETE("/:id", agentH.Delete)
		agents.POST("/:id/start", agentH.Start)
		agents.POST("/:id/stop", agentH.Stop)
		agents.POST("/:id/message", agentH.Message) // Agent 间通信
	}

	// Per-agent channels (each member has its own bot tokens)
	agChH := &agentChannelHandler{manager: mgr, runnerFunc: rf, botCtrl: botCtrl}
	agents.GET("/:id/channels", agChH.GetChannels)
	agents.PUT("/:id/channels", agChH.SetChannels)
	agents.POST("/:id/channels/check-token", agChH.CheckToken)
	agents.POST("/:id/channels/:chId/test", agChH.TestChannel)
	// Pending users (users who messaged the bot but aren't in allowlist yet)
	agents.GET("/:id/channels/:chId/pending", agChH.ListPending)
	agents.POST("/:id/channels/:chId/pending/:userId/allow", agChH.AllowPending)
	agents.DELETE("/:id/channels/:chId/pending/:userId", agChH.DismissPending)
	// Whitelist management
	agents.DELETE("/:id/channels/:chId/allowed/:userId", agChH.RemoveAllowed)

	var mcpMgr *mcp.Manager
	var runStore *run.Store
	if pool != nil {
		mcpMgr = pool.MCPManager()
		runStore = pool.RunStore()
	}

	// Chat (streaming SSE) — background worker architecture
	chatH := &chatHandler{cfg: cfg, manager: mgr, projectMgr: projectMgr, subagentMgr: subagentMgr, workerPool: workerPool, usageStore: usageStore, budgetStore: budgetStore, mcpMgr: mcpMgr, runStore: runStore}
	agents.POST("/:id/chat", chatH.Chat)                           // enqueue + stream
	agents.POST("/:id/chat/stop", chatH.StopChat)                  // real-time cancel active turn
	agents.GET("/:id/chat/stream", chatH.StreamSession)            // reconnect: subscribe to broadcaster
	agents.GET("/:id/chat/status", chatH.SessionStatus)            // poll status
	agents.GET("/:id/sessions", chatH.ListSessions)                // list sessions
	agents.GET("/:id/sessions/:sid", chatH.GetSession)             // get session messages
	agents.POST("/:id/sessions/:sid/compact", chatH.CompactSession) // manual context compaction

	notifyH := &notifyHandler{botCtrl: botCtrl}
	agents.POST("/:id/notify", notifyH.Notify) // proactive Telegram notification with session context

	// AI 能力扩展端点
	agentExtH := &agentExtHandler{cfg: cfg, manager: mgr}
	agents.GET("/:id/wishlist", agentExtH.Wishlist)
	agents.GET("/:id/tool-health", agentExtH.ToolHealth)

	// Workspace files
	fileH := &fileHandler{manager: mgr}
	agents.GET("/:id/files/*path", fileH.Read)
	agents.PUT("/:id/files/*path", fileH.Write)
	agents.DELETE("/:id/files/*path", fileH.Delete)

	// Relations (RELATIONS.md per agent + team graph)
	relH := &relationsHandler{manager: mgr}
	agents.GET("/:id/relations", relH.Get)
	agents.PUT("/:id/relations", relH.Put)
	v1.GET("/team/graph", relH.Graph)
	v1.DELETE("/team/relations", relH.ClearAllRelations)
	v1.PUT("/team/relations/edge", relH.PutEdge)
	v1.DELETE("/team/relations/edge", relH.DeleteEdge)

	// Network (通讯录 — per-agent contacts book, progressive-disclosure INDEX.md)
	netH := &networkHandler{manager: mgr}
	agents.GET("/:id/network/contacts", netH.ListContacts)
	agents.GET("/:id/network/contacts/:cid", netH.GetContact)
	agents.PATCH("/:id/network/contacts/:cid", netH.UpdateContact)
	agents.DELETE("/:id/network/contacts/:cid", netH.DeleteContact)
	agents.POST("/:id/network/contacts/:cid/merge", netH.MergeContact)
	agents.POST("/:id/network/refresh", netH.RefreshIndex)
	// 群档案 (Chat Profile, 26.4.24v1)
	agents.GET("/:id/network/chats", netH.ListChats)
	agents.GET("/:id/network/chats/:cid", netH.GetChat)
	agents.PATCH("/:id/network/chats/:cid", netH.UpdateChat)
	agents.DELETE("/:id/network/chats/:cid", netH.DeleteChat)

	// E-01 (26.5.12v1): contact avatar — Feishu/TG channel handlers fetch
	// asynchronously; user can also upload manually via the drawer.
	agents.GET("/:id/network/contacts/:cid/avatar", netH.GetContactAvatar)
	agents.POST("/:id/network/contacts/:cid/avatar", netH.UploadContactAvatar)
	agents.DELETE("/:id/network/contacts/:cid/avatar", netH.DeleteContactAvatar)

	// B-03 (26.5.12v1): cross-agent aggregated contacts / chats views.
	// Lives outside /api/agents/:id because it spans every agent. Mounted on
	// v1 so it gets the same auth middleware as the agents group.
	aggH := &aggregateHandler{manager: mgr}
	v1.GET("/network/contacts", aggH.ListAllContacts)
	v1.GET("/network/chats", aggH.ListAllChats)

	// F-03 (26.5.12v1): tool-call audit log.
	taH := &toolAuditHandler{manager: mgr}
	agents.GET("/:id/tool-audit/:toolCallId", taH.GetEntry)
	agents.GET("/:id/tool-audit/blobs/:name", taH.GetBlob)
	agents.GET("/:id/sessions/:sid/tool-audit", taH.ListBySession)
	taggH := &toolAuditAggregateHandler{manager: mgr}
	v1.GET("/tool-audit", taggH.ListAll)

	// F-01 (26.5.12v1): tool-call approval broker REST + SSE.
	apH := &approvalHandler{}
	v1.GET("/approvals/pending", apH.ListPending)
	v1.POST("/approvals/:id/approve", apH.Approve)
	v1.POST("/approvals/:id/deny", apH.Deny)
	v1.POST("/approvals/stream-ticket", apH.IssueStreamTicket)
	v1.GET("/approvals/stream", apH.Stream)

	// F1 (26.5.16v1): Feishu setup wizard — probe + connect test + per-channel status.
	fsH := &feishuSetupHandler{mgr: mgr}
	v1.POST("/feishu/probe", fsH.Probe)
	v1.POST("/feishu/test-connect", fsH.TestConnect)
	agents.GET("/:id/channels/:chId/feishu-status", fsH.ChannelStatus)

	// Memory tree API
	memH := &memoryHandler{manager: mgr, cronEngine: cronEngine, pool: pool}
	agents.GET("/:id/memory/tree", memH.Tree)
	agents.GET("/:id/memory/file/*path", memH.ReadFile)
	agents.PUT("/:id/memory/file/*path", memH.WriteFile)
	agents.POST("/:id/memory/daily", memH.DailyLog)
	agents.GET("/:id/memory/config", memH.GetConfig)
	agents.PUT("/:id/memory/config", memH.SetConfig)
	agents.POST("/:id/memory/consolidate", memH.ConsolidateNow)
	agents.GET("/:id/memory/run-log", memH.RunLog)

	// ── Global Config Registries ──────────────────────────────────────────

	// Model registry
	modelH := &modelHandler{cfg: cfg, configPath: configFilePath}
	models := v1.Group("/models")
	{
		models.GET("", modelH.List)
		models.POST("", modelH.Create)
		models.PATCH("/:id", modelH.Update)
		models.DELETE("/:id", modelH.Delete)
		models.POST("/:id/test", modelH.Test)
		models.GET("/probe", modelH.FetchModels) // GET /api/models/probe?baseUrl=...&apiKey=...
		models.GET("/env-keys", modelH.EnvKeys)  // GET /api/models/env-keys — detect system env API keys
	}

	// Provider API key registry
	providerH := &providerHandler{cfg: cfg, configPath: configFilePath}
	providers := v1.Group("/providers")
	{
		providers.GET("", providerH.List)
		providers.POST("", providerH.Create)
		providers.PUT("/:id", providerH.Update)
		providers.DELETE("/:id", providerH.Delete)
		providers.POST("/:id/test", providerH.Test)
	}

	// Channel registry
	channelH := &channelHandler{cfg: cfg, configPath: configFilePath}
	channels := v1.Group("/channels")
	{
		channels.GET("", channelH.List)
		channels.POST("", channelH.Create)
		channels.PATCH("/:id", channelH.Update)
		channels.DELETE("/:id", channelH.Delete)
		channels.POST("/:id/test", channelH.Test)
	}

	// Enterprise Chinese office channels (WeCom / DingTalk) webhooks + org-wide overview
	entChH := &enterpriseChannelHandler{cfg: cfg, manager: mgr, pool: pool}
	v1.GET("/channels/overview", entChH.Overview)
	r.POST("/dingtalk/callback/:agentId/:channelId", entChH.DingTalkCallback)
	r.GET("/wecom/callback/:agentId/:channelId", entChH.WeComVerify)
	r.POST("/wecom/callback/:agentId/:channelId", entChH.WeComCallback)

	// Tool/capability registry
	toolH := &toolHandler{cfg: cfg, configPath: configFilePath}
	toolsGroup := v1.Group("/tools")
	{
		toolsGroup.GET("", toolH.List)
		toolsGroup.POST("", toolH.Create)
		toolsGroup.PATCH("/:id", toolH.Update)
		toolsGroup.DELETE("/:id", toolH.Delete)
		toolsGroup.POST("/:id/test", toolH.Test)
	}

	// Enterprise zero-code HTTP connectors (ERP / CRM / OA / internal systems)
	connH := &connectorHandler{cfg: cfg, cfgPath: configFilePath}
	connectorsGroup := v1.Group("/connectors")
	{
		connectorsGroup.GET("", connH.List)
		connectorsGroup.POST("", connH.Create)
		connectorsGroup.PATCH("/:id", connH.Update)
		connectorsGroup.DELETE("/:id", connH.Delete)
		connectorsGroup.POST("/:id/test", connH.Test)
	}

	// Enterprise event webhook trigger (OA / ERP / 宜搭 / 简道云 → ZyHive agent)
	whH := &webhookHandler{manager: mgr, pool: pool, subagentMgr: subagentMgr}
	v1.POST("/webhooks/trigger/:agentId", whH.Trigger)

	// OpenAI-compatible Enterprise Gateway (/v1/models, /v1/chat/completions)
	// Allows any existing ERP/OA/BI/Python/Java/Dify/n8n system to invoke ZyHive
	// agents through standard OpenAI SDKs using the panel Bearer token.
	oaiH := &openAIGatewayHandler{manager: mgr, pool: pool}
	oaiV1 := r.Group("/v1")
	oaiV1.Use(authMiddleware(cfg.Auth.Token))
	{
		oaiV1.GET("/models", oaiH.ListModels)
		oaiV1.POST("/chat/completions", oaiH.ChatCompletions)
	}

	// MCP Client registry & ZyHive MCP Server (Streamable HTTP)
	mcpH := newMCPHandler(cfg, configFilePath, mcpMgr, mgr, pool, subagentMgr)
	v1.POST("/mcp", mcpH.ServeMCP)
	mcpServers := v1.Group("/mcp/servers")
	{
		mcpServers.GET("", mcpH.ListServers)
		mcpServers.POST("", mcpH.CreateServer)
		mcpServers.PATCH("/:id", mcpH.UpdateServer)
		mcpServers.DELETE("/:id", mcpH.DeleteServer)
		mcpServers.POST("/:id/test", mcpH.TestServer)
	}

	// Per-agent skill management
	agentSkillH := newAgentSkillHandler(mgr)
	agents.GET("/:id/skills", agentSkillH.List)
	agents.POST("/:id/skills", agentSkillH.Create)
	agents.PATCH("/:id/skills/:skillId", agentSkillH.Update)
	agents.DELETE("/:id/skills/:skillId", agentSkillH.Delete)

	// Conversation logs (permanent audit log — admin-only, agent-blind)
	convH := newConvHandler(mgr, mgr.AgentsDir())
	agents.GET("/:id/conversations", convH.List)
	agents.GET("/:id/conversations/:channelId", convH.Messages)
	// Global conversation view (all agents, all channels)
	v1.GET("/conversations", convH.GlobalList)

	// Skill registry
	skillH := &skillHandler{cfg: cfg, configPath: configFilePath}
	skillsGroup := v1.Group("/skills")
	{
		skillsGroup.GET("", skillH.List)
		skillsGroup.POST("/install", skillH.Install)
		skillsGroup.DELETE("/:id", skillH.Delete)
	}

	// Global Sessions (conversation management across all agents)
	sessH := &globalSessionsHandler{cfg: cfg, manager: mgr}
	globalSess := v1.Group("/sessions")
	{
		globalSess.GET("", sessH.List)
		globalSess.GET("/:agentId/:sid", sessH.Get)
		globalSess.DELETE("/:agentId/:sid", sessH.Delete)
		globalSess.PATCH("/:agentId/:sid", sessH.Patch)
	}

	// Cron jobs
	cronH := &cronHandler{engine: cronEngine, manager: mgr}
	cronGroup := v1.Group("/cron")
	{
		cronGroup.GET("", cronH.List)
		cronGroup.POST("", cronH.Create)
		cronGroup.PATCH("/:jobId", cronH.Update)
		cronGroup.DELETE("/:jobId", cronH.Delete)
		cronGroup.POST("/:jobId/run", cronH.Run)
		cronGroup.GET("/:jobId/runs", cronH.Runs)
		cronGroup.PUT("/:jobId/enable", cronH.Enable) // re-enable auto-disabled jobs
	}

	// Goals & Planning
	goalDataDir := "cron" // same directory as cron, goals.json lives alongside jobs.json
	goalMgr := goal.NewManager(goalDataDir, cronEngine)
	if err := goalMgr.Load(); err != nil {
		log.Printf("Warning: failed to load goals: %v", err)
	}
	goalH := &goalHandler{mgr: goalMgr}
	goalsGroup := v1.Group("/goals")
	{
		goalsGroup.GET("", goalH.List)
		goalsGroup.POST("", goalH.Create)
		goalsGroup.GET("/:id", goalH.Get)
		goalsGroup.PATCH("/:id", goalH.Update)
		goalsGroup.DELETE("/:id", goalH.Delete)
		goalsGroup.PATCH("/:id/progress", goalH.UpdateProgress)
		goalsGroup.PATCH("/:id/milestones/:mid", goalH.SetMilestoneDone)
		// Checks
		goalsGroup.GET("/:id/checks", goalH.ListChecks)
		goalsGroup.POST("/:id/checks", goalH.AddCheck)
		goalsGroup.PATCH("/:id/checks/:checkId", goalH.UpdateCheck)
		goalsGroup.DELETE("/:id/checks/:checkId", goalH.RemoveCheck)
		goalsGroup.POST("/:id/checks/:checkId/run", goalH.RunCheckNow)
		goalsGroup.GET("/:id/check-records", goalH.ListCheckRecords)
	}

	// Config (legacy)
	cfgH := &configHandler{
		cfg:             cfg,
		configPath:      configFilePath,
		activeGateway:   cfg.Gateway,
		activeAuthToken: cfg.Auth.Token,
	}
	v1.GET("/config", cfgH.Get)
	v1.PATCH("/config", cfgH.Patch)
	v1.POST("/config/test-key", cfgH.TestKey)

	// ── Public routes (no auth — web channel) ─────────────────────────────
	publicLimiter := newPublicAccessLimiterFromEnv()
	pubH := &publicChatHandler{
		manager: mgr, pool: pool, workerPool: workerPool, cfg: cfg,
		limiter: publicLimiter,
	}
	pub := r.Group("/pub", configGuard.middleware, publicLimiter.limitRequest)
	{
		// Per-channel routes (primary)
		pub.GET("/chat/:agentId/:channelId/info", pubH.Info)
		pub.GET("/chat/:agentId/:channelId/history", pubH.History)
		pub.POST("/chat/:agentId/:channelId/stream", pubH.Stream)
		pub.GET("/chat/:agentId/:channelId/reconnect", pubH.Reconnect)
		// Legacy compat (first enabled web channel)
		pub.GET("/chat/:agentId/info", pubH.InfoLegacy)
		pub.POST("/chat/:agentId/stream", pubH.StreamLegacy)
	}

	// ── Projects (shared across all agents) ──────────────────────────────
	projH := &projectHandler{mgr: projectMgr}
	projFileH := &projectFileHandler{mgr: projectMgr}
	projects := v1.Group("/projects")
	{
		projects.GET("", projH.List)
		projects.POST("", projH.Create)
		projects.GET("/:id", projH.Get)
		projects.PATCH("/:id", projH.Update)
		projects.DELETE("/:id", projH.Delete)
		projects.PUT("/:id/permissions", projH.SetPermissions)
		projects.GET("/:id/files/*path", projFileH.Read)
		projects.PUT("/:id/files/*path", projFileH.Write)
		projects.DELETE("/:id/files/*path", projFileH.Delete)
	}

	// Background Tasks (subagents)
	if subagentMgr != nil {
		taskH := &subagentHandler{mgr: subagentMgr, agentMgr: mgr}
		tasks := v1.Group("/tasks")
		{
			tasks.GET("", taskH.List)
			tasks.POST("", taskH.Spawn)
			tasks.GET("/eligible", taskH.EligibleTargets) // relationship-based eligible targets
			tasks.GET("/:id", taskH.Get)
			tasks.DELETE("/:id", taskH.Kill)
		}
		// Dispatch panel: subagent lifecycle events per parent session
		v1.GET("/subagent-events", taskH.ListEvents)
	}

	// Health & Stats
	v1.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "healthy"})
	})

	// Public health endpoint — no auth required
	hzH := &healthzHandler{manager: mgr, cronEngine: cronEngine, cfg: cfg, workerPool: workerPool}
	r.GET("/healthz", hzH.Handle)

	// Public readiness probe — no auth required.
	// 503 when cron has stopped ticking / session pool is overloaded /
	// every probed Provider is failing. 200 on cold start (no probes yet).
	rzH := &readyzHandler{cronEngine: cronEngine, workerPool: workerPool}
	r.GET("/readyz", rzH.Handle)

	// Feishu card action callback — no auth (Feishu calls this with its own token)
	feishuCbH := &feishuCardCallbackHandler{manager: mgr, pool: pool}
	r.POST("/feishu/card-callback", feishuCbH.Handle)
	r.GET("/feishu/card-callback", feishuCbH.Handle) // URL verification also comes as GET sometimes

	// Detailed status endpoint — auth required
	stsH := &statusHandler{manager: mgr, cronEngine: cronEngine}
	v1.GET("/status", stsH.Handle)

	statsH := &statsHandler{manager: mgr}
	v1.GET("/stats", statsH.Handle)

	// Budget (P1-02): per-agent + global daily USD cap, emergency topup.
	budH := &budgetHandler{store: budgetStore}
	v1.GET("/budget", budH.Get)
	v1.POST("/budget/topup", budH.Topup)
	v1.PATCH("/budget/limits/:id", budH.SetLimit)

	// LLM throttle (P1-03): read-only state snapshot.
	thrH := throttleHandler{}
	v1.GET("/llm/throttle", thrH.Get)

	// Usage statistics
	usageH := newUsageHandler(usageStore, mgr)
	v1.GET("/usage/summary", usageH.Summary)
	v1.GET("/usage/timeline", usageH.Timeline)
	v1.GET("/usage/records", usageH.Records)

	// Durable Runs & OTel Trace timeline (Phase 4)
	runH := &runsHandler{store: runStore, agentMgr: mgr, subagentMgr: subagentMgr}
	runsGroup := v1.Group("/runs")
	{
		runsGroup.GET("", runH.List)
		runsGroup.GET("/:id", runH.Get)
		runsGroup.GET("/:id/trace", runH.Trace)
		runsGroup.POST("/:id/retry", runH.Retry)
	}

	// Logs
	v1.GET("/logs", logsHandler)

	// Media serving uses one-time Artifact credentials.
	r.GET("/api/media", (&mediaHandler{manager: mgr}).ServeMedia)

	// WebSocket
	r.GET("/ws", wsHandler)

	// ── Serve embedded Vue SPA ────────────────────────────────────────────
	if uiFS != nil {
		fileServer := http.FileServer(http.FS(uiFS))
		r.NoRoute(func(c *gin.Context) {
			path := c.Request.URL.Path
			if !strings.HasPrefix(path, "/api") && !strings.HasPrefix(path, "/ws") && !strings.HasPrefix(path, "/v1/") {
				f, err := uiFS.Open(strings.TrimPrefix(path, "/"))
				if err == nil {
					f.Close()
					// Hashed assets (e.g. /assets/foo-abc123.js) can be cached long-term
					// index.html and SPA routes must never be cached so deploys take effect immediately
					if strings.HasPrefix(path, "/assets/") {
						c.Header("Cache-Control", "public, max-age=31536000, immutable")
					} else {
						c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
						c.Header("Pragma", "no-cache")
					}
					fileServer.ServeHTTP(c.Writer, c.Request)
					return
				}
				// SPA fallback → index.html, never cache
				c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
				c.Header("Pragma", "no-cache")
				c.Request.URL.Path = "/"
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		})
	} else {
		r.GET("/", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok", "version": "0.4.0", "message": "AI Company Panel — build UI with: cd ui && npm run build"})
		})
	}
}

func corsMiddleware(gateway config.GatewayConfig) gin.HandlerFunc {
	allowedOrigins := make(map[string]struct{}, len(gateway.CORS.AllowedOrigins)+1)
	for _, origin := range gateway.CORS.AllowedOrigins {
		if normalized := normalizeOrigin(origin); normalized != "" {
			allowedOrigins[normalized] = struct{}{}
		}
	}
	if normalized := normalizeOrigin(gateway.PublicURL); normalized != "" {
		allowedOrigins[normalized] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := normalizeOrigin(c.GetHeader("Origin"))
		if origin == "" {
			c.Next()
			return
		}

		_, explicitlyAllowed := allowedOrigins[origin]
		if !explicitlyAllowed && origin != requestOrigin(c.Request) {
			if c.Request.Method == http.MethodOptions {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "origin is not allowed"})
				return
			}
			c.Next()
			return
		}

		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Vary", "Origin")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	}
}

func normalizeOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return ""
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); forwarded == "http" || forwarded == "https" {
		scheme = forwarded
	}
	return normalizeOrigin(scheme + "://" + r.Host)
}

func requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		latency := time.Since(start)
		status := c.Writer.Status()
		log.Printf("[api] %s %s → %d (%s)", c.Request.Method, c.Request.URL.Path, status, latency.Round(time.Millisecond))
	}
}

func authMiddleware(token string) gin.HandlerFunc {
	if token == "" {
		// Authentication is a mandatory safety boundary. A missing token is a
		// configuration error, never a signal to expose the admin API.
		return func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "authentication is not configured"})
		}
	}
	if token == "changeme" {
		log.Println("[WARN] Auth token is set to the default value 'changeme'. " +
			"Please update auth.token in aipanel.json before exposing to the internet.")
	}
	expected := "Bearer " + token
	return func(c *gin.Context) {
		auth := c.GetHeader("Authorization")
		// 26.5.10v3 (B002): constant-time comparison defeats timing attacks
		// that would otherwise leak the token byte-by-byte.
		if !secretsEqual(auth, expected) {
			// EventSource cannot set headers. The frontend first requests a
			// short-lived, one-time stream ticket through authenticated REST.
			if c.Request.URL.Path == "/api/approvals/stream" {
				if approvalStreamTickets.consume(c.Query("ticket")) {
					c.Next()
					return
				}
			}
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Next()
	}
}

// statsHandler aggregates stats across all agents and their sessions.
type statsHandler struct {
	manager *agent.Manager
}

func (h *statsHandler) Handle(c *gin.Context) {
	agents := h.manager.List()

	type agentStats struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Sessions int    `json:"sessions"`
		Messages int    `json:"messages"`
		Tokens   int    `json:"tokens"`
	}

	totalSessions := 0
	totalMessages := 0
	totalTokens := 0
	runningCount := 0
	var topAgents []agentStats

	for _, ag := range agents {
		if ag.Status == "running" {
			runningCount++
		}
		store := session.NewStore(ag.SessionDir)
		sessions, err := store.ListSessions()
		if err != nil {
			continue
		}
		msgs := 0
		toks := 0
		for _, s := range sessions {
			msgs += s.MessageCount
			toks += s.TokenEstimate
		}
		totalSessions += len(sessions)
		totalMessages += msgs
		totalTokens += toks
		topAgents = append(topAgents, agentStats{
			ID:       ag.ID,
			Name:     ag.Name,
			Sessions: len(sessions),
			Messages: msgs,
			Tokens:   toks,
		})
	}

	// Sort topAgents by sessions desc
	sort.Slice(topAgents, func(i, j int) bool {
		return topAgents[i].Sessions > topAgents[j].Sessions
	})
	// Keep top 5
	if len(topAgents) > 5 {
		topAgents = topAgents[:5]
	}
	if topAgents == nil {
		topAgents = []agentStats{}
	}

	c.JSON(http.StatusOK, gin.H{
		"agents": gin.H{
			"total":   len(agents),
			"running": runningCount,
		},
		"sessions": gin.H{
			"total":         totalSessions,
			"totalMessages": totalMessages,
			"totalTokens":   totalTokens,
		},
		"topAgents": topAgents,
	})
}

// logsHandler 返回最近 N 条日志。
// GET /api/logs?limit=200
//
// 来源优先级：
//  1. 文件 /tmp/aipanel.log（历史兼容，legacy 直跑模式）
//  2. journalctl -u zyhive（Linux systemd 运行时的标准日志源）
//  3. log show --predicate 'subsystem == "zyhive"' (macOS launchd)
//  4. 文件都没有时返回空数组
func logsHandler(c *gin.Context) {
	limitStr := c.DefaultQuery("limit", "200")
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 || limit > 2000 {
		limit = 200
	}

	// 1) 优先文件日志（legacy/开发模式常用）
	if lines, ok := readLogFile("/tmp/aipanel.log", limit); ok && len(lines) > 0 {
		c.JSON(http.StatusOK, gin.H{"lines": lines, "source": "file"})
		return
	}

	// 2) Linux systemd journal
	if runtime.GOOS == "linux" {
		if lines := readJournalctl(limit); len(lines) > 0 {
			c.JSON(http.StatusOK, gin.H{"lines": lines, "source": "journal"})
			return
		}
	}

	// 3) macOS launchd log (best-effort)
	if runtime.GOOS == "darwin" {
		if lines := readMacLog(limit); len(lines) > 0 {
			c.JSON(http.StatusOK, gin.H{"lines": lines, "source": "oslog"})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"lines": []string{}, "source": "none"})
}

// readLogFile reads last N lines from a text log file. Returns (lines, ok).
// ok=false 表示文件不存在或读取失败（非关键错误，降级到下一个源）。
func readLogFile(path string, limit int) ([]string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var all []string
	scanner := bufio.NewScanner(f)
	// 扩大 scanner buffer 以免超长行 panic
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		all = append(all, scanner.Text())
	}
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all, true
}

// readJournalctl 用 journalctl 命令拉取 zyhive 服务最近的 N 条日志。
// 如果 journalctl 不可用 / 服务没对应 unit 会返回空 slice。
func readJournalctl(limit int) []string {
	if _, err := exec.LookPath("journalctl"); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", "-u", "zyhive",
		"-n", strconv.Itoa(limit), "--no-pager", "--output=short-iso")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return splitNonEmpty(string(out))
}

// readMacLog 用 macOS 的 log show 尝试拉日志（粗略实现，best-effort）。
func readMacLog(limit int) []string {
	if _, err := exec.LookPath("log"); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "log", "show", "--predicate",
		`processImagePath CONTAINS "zyhive"`, "--last", "1h", "--style", "compact")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	lines := splitNonEmpty(string(out))
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines
}

func splitNonEmpty(s string) []string {
	raw := strings.Split(strings.TrimSpace(s), "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func wsHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"message": "websocket not yet implemented"})
}
