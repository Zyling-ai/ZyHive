// cmd/aipanel/main.go — entry point for 引巢 · ZyHive (zyling AI 团队操作系统)
package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Zyling-ai/zyhive/internal/agentcli"
	"github.com/Zyling-ai/zyhive/internal/api"
	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/budget"
	"github.com/Zyling-ai/zyhive/pkg/channel"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/Zyling-ai/zyhive/pkg/cron"
	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/logging"
	"github.com/Zyling-ai/zyhive/pkg/mcp"
	"github.com/Zyling-ai/zyhive/pkg/netguard"
	"github.com/Zyling-ai/zyhive/pkg/project"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/session"
	"github.com/Zyling-ai/zyhive/pkg/subagent"
	"github.com/Zyling-ai/zyhive/pkg/toolaudit"
	"github.com/Zyling-ai/zyhive/pkg/tools"
	"github.com/Zyling-ai/zyhive/pkg/usage"
)

// Version 由 Makefile ldflags 在编译时注入：-X main.Version=v0.9.15
// 未注入时默认显示 "dev"
var Version = "dev"

//go:embed all:ui_dist
var embeddedUI embed.FS

func main() {
	if handled, err := api.RunUpdateWatchdogCommand(os.Args[1:]); handled {
		if err != nil {
			log.Printf("[update-watchdog] failed: %v", err)
			os.Exit(1)
		}
		return
	}

	// ── 面向 Agent 的业务 CLI 路由 ─────────────────────────────────────────
	// zyhive agent/cron/goal/api/... 由 agentcli 自行解析参数（含 --help），
	// 必须放在下面的 help 预扫描与 flag.Parse() 之前，否则 `zyhive agent --help`
	// 之类会被运维 help 拦截。运维子命令 / 服务模式不是业务命令，会继续往下走。
	if agentcli.LooksLikeCommand(os.Args[1:]) {
		os.Exit(agentcli.Dispatch(os.Args[1:]))
	}
	if backupArgs, backupConfig, ok, err := backupCommandArgs(os.Args[1:]); ok || err != nil {
		if err == nil {
			err = runBackupCLI(backupArgs, backupConfig)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "backup:", err)
			os.Exit(1)
		}
		return
	}

	// ── help/--help/-h 提前拦截 ────────────────────────────────────────────
	// Go flag.Parse() 会把 --help/-h 当作 "帮助请求" 并打印它自己的 Usage，
	// 导致永远走不到后面的 case "help"。这里在 Parse 前先检查，统一用
	// printSubcmdHelp() 给出中文帮助。
	for _, a := range os.Args[1:] {
		if a == "help" || a == "--help" || a == "-help" || a == "-h" {
			printSubcmdHelp()
			os.Exit(0)
		}
	}

	// Parse flags
	defaultCfg := "aipanel.json"
	if env := os.Getenv("AIPANEL_CONFIG"); env != "" {
		defaultCfg = env
	}
	// 自定义 Usage（万一有人用 `zyhive -unknownflag` 触发 flag 包自己的 Usage）
	flag.Usage = printSubcmdHelp
	configPath := flag.String("config", defaultCfg, "path to aipanel.json config file")
	serveMode := flag.Bool("serve", false, "直接启动服务（跳过 CLI 菜单）")
	showVersion := flag.Bool("version", false, "打印版本号并退出")

	flag.Parse()

	// P0-01: structured logging facade. Honours LOG_FORMAT (text|json) and
	// LOG_LEVEL (debug|info|warn|error) env vars. Idempotent — fine even if
	// a subcommand later re-Inits.
	logging.Init(os.Getenv("LOG_FORMAT"), os.Getenv("LOG_LEVEL"))

	if *showVersion {
		fmt.Println("ZyHive " + Version)
		os.Exit(0)
	}

	// ── 子命令处理 ──────────────────────────────────────────────────────────
	// 支持：zyhive token / start / stop / restart / status / version
	args := flag.Args()
	if len(args) > 0 {
		switch args[0] {
		case "version":
			fmt.Println("ZyHive " + Version)
			os.Exit(0)

		case "token":
			// 打印当前访问令牌（明文）
			cfg := loadConfigForSubcmd(defaultCfg)
			if cfg == nil || cfg.Auth.Token == "" {
				fmt.Fprintln(os.Stderr, "❌ 未找到访问令牌，请先运行 zyhive 进入管理面板配置")
				os.Exit(1)
			}
			fmt.Println(cfg.Auth.Token)
			os.Exit(0)

		case "start", "stop", "restart", "status", "enable", "disable":
			runServiceSubcmd(args[0])
			os.Exit(0)

		case "help", "--help", "-h":
			printSubcmdHelp()
			os.Exit(0)

		default:
			fmt.Fprintf(os.Stderr, "❌ 未知子命令：%s\n\n", args[0])
			printSubcmdHelp()
			os.Exit(1)
		}
	}

	// 无参数 且 无环境变量 → 进入 CLI 管理面板
	// 判断：config 是默认值 且 没有 --serve 且 没有 AIPANEL_CONFIG 环境变量
	configExplicitlySet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configExplicitlySet = true
		}
	})
	if !configExplicitlySet && !*serveMode && os.Getenv("AIPANEL_CONFIG") == "" {
		RunCLI()
		return
	}

	// Load config
	generatedDefaultConfig := false
	cfg, err := config.Load(*configPath)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("Config not found at %s; generating a secure default config", *configPath)
			cfg = config.Default()
			if saveErr := config.Save(*configPath, cfg); saveErr != nil {
				log.Fatalf("Failed to create default config %s: %v", *configPath, saveErr)
			}
			generatedDefaultConfig = true
		} else {
			log.Fatalf("Failed to load config %s: %v", *configPath, err)
		}
	}
	defer tools.CloseBackgroundProcesses()

	// Initialize agent manager
	agentsDir := cfg.Agents.Dir
	if agentsDir == "" {
		agentsDir = "./agents"
	}
	// Convert to absolute path so Remove(os.RemoveAll) works regardless of CWD changes
	if abs, err := filepath.Abs(agentsDir); err == nil {
		agentsDir = abs
	}
	mgr := agent.NewManager(agentsDir)
	if err := mgr.LoadAll(); err != nil {
		log.Printf("Warning: failed to load agents: %v", err)
	}

	// Initialize project manager (shared workspace for all agents)
	projectsDir := "projects"
	projectMgr := project.NewManager(projectsDir)
	if err := projectMgr.LoadAll(); err != nil {
		log.Printf("Warning: failed to load projects: %v", err)
	}

	// Always ensure the built-in config assistant exists (system agent, cannot be deleted)
	if err := mgr.EnsureSystemConfigAgent(cfg); err != nil {
		log.Printf("Warning: failed to ensure system config agent: %v", err)
	}

	// Create default "main" agent on first startup if no non-system agents exist
	nonSystem := 0
	for _, a := range mgr.List() {
		if !a.System {
			nonSystem++
		}
	}
	if nonSystem == 0 {
		defaultModel := "anthropic/claude-sonnet-4-6"
		defaultModelID := ""
		if m := cfg.DefaultModel(); m != nil {
			defaultModel = m.ProviderModel()
			defaultModelID = m.ID
		}
		if _, err := mgr.CreateWithOpts(agent.CreateOpts{
			ID: "main", Name: "主助手", Model: defaultModel, ModelID: defaultModelID,
		}); err != nil {
			log.Printf("Warning: failed to create default agent: %v", err)
		} else {
			log.Println("Created default agent: main (主助手)")
		}
	}

	// Initialize multi-agent runner pool
	pool := agent.NewPool(cfg, mgr)
	pool.SetProjectManager(projectMgr)

	// Initialize subagent manager — background task execution
	subagentStoreDir := filepath.Join(agentsDir, ".subagent-tasks")
	subagentMgr := subagent.New(pool.SubagentRunFunc(), subagentStoreDir)
	pool.SetSubagentManager(subagentMgr)
	log.Println("Subagent manager initialized")

	// Wire up completion notify: when a background task finishes, inject a message
	// into the parent session so the user sees the result on next open.
	subagentMgr.SetNotify(func(spawnedBy, spawnedBySession, taskID, label, output, notifXML string, status subagent.TaskStatus) {
		if spawnedBy == "" || spawnedBySession == "" {
			return
		}
		ag, ok := mgr.Get(spawnedBy)
		if !ok {
			return
		}
		store := session.NewStore(ag.SessionDir)

		// Inject <task-notification> XML as a user-role message into the parent session.
		// This follows the Coordinator pattern: the XML block is delivered as a
		// "user" message so the Coordinator agent sees it on its next turn and can
		// continue or spawn follow-up workers accordingly.
		//
		// Format: <task-notification>...</task-notification> (see subagent/coordinator.go)
		//
		// Legacy fallback: also append a human-readable assistant message so the UI
		// shows the result even if the agent hasn't processed the XML yet.
		var statusIcon string
		switch status {
		case subagent.TaskDone:
			statusIcon = "✅"
		case subagent.TaskError:
			statusIcon = "❌"
		case subagent.TaskKilled:
			statusIcon = "🛑"
		default:
			statusIcon = "⚠️"
		}
		taskLabel := label
		if taskLabel == "" {
			taskLabel = taskID
		}

		// 1. Inject XML notification as "user" message (for Coordinator to process)
		if notifXML != "" {
			xmlContent, _ := json.Marshal(notifXML)
			_ = store.AppendMessage(spawnedBySession, "user", xmlContent)
		}

		// 2. Append human-readable summary as "assistant" for UI display
		msg := fmt.Sprintf("[后台任务完成] %s **%s**（任务 ID: %s）\n\n%s", statusIcon, taskLabel, taskID, output)
		content, _ := json.Marshal(msg)
		_ = store.AppendMessage(spawnedBySession, "assistant", content)

		log.Printf("[subagent] notify: task %s (%s) → session %s", taskID, status, spawnedBySession)
	})

	// ── Cron: isolated session runner ────────────────────────────────────────
	// Each cron job invocation gets its own fresh session ("cron-{jobID}-{runID}"),
	// completely isolated from the main conversation history.
	cronRunFunc := func(ctx context.Context, agentID, model, jobID, runID, message string) (string, error) {
		sessionID := "cron-" + jobID + "-" + runID
		subRun := pool.SubagentRunFunc()
		ch := subRun(ctx, agentID, model, sessionID, "" /*no parent*/, message)
		var sb strings.Builder
		for ev := range ch {
			switch ev.Type {
			case "text_delta":
				sb.WriteString(ev.Text)
			case "error":
				if ev.Error != nil {
					return "", ev.Error
				}
			}
		}
		return sb.String(), nil
	}

	// ── Cron: announce delivery (botPool captured by closure, lazy eval) ──
	var botPool *channel.BotPool // forward-declared; assigned below
	cronAnnounceFunc := func(agentID, jobName, output string) {
		if botPool == nil {
			return
		}
		bot, _, ok := botPool.GetFirstBot(agentID)
		if !ok {
			return
		}
		header := fmt.Sprintf("📋 **%s**\n\n", jobName)
		_ = bot.ProactiveSend(header + output)
	}

	// runnerFunc: simple blocking runner for Telegram bot & API (runs in shared session).
	runnerFunc := func(ctx context.Context, agentID, message string) (string, error) {
		return pool.Run(ctx, agentID, message)
	}
	_ = runnerFunc // used below in api.RegisterRoutes

	// Initialize cron engine with isolated runner + announce func
	cronDataDir := "cron"
	cronEngine := cron.NewEngine(cronDataDir, cronRunFunc, cronAnnounceFunc)
	if err := cronEngine.Load(); err != nil {
		log.Printf("Warning: failed to load cron jobs: %v", err)
	} else {
		cronEngine.Start()
		log.Printf("Cron engine started (%d jobs loaded)", len(cronEngine.ListJobs()))
	}

	// Wire cron engine into agent pool so agents can manage cron jobs via tools.
	pool.SetCronEngine(cronEngine)

	// Durable SQLite Run/Step/Checkpoint runtime ledger (Phase 4)
	runStore, runStoreErr := run.Open(filepath.Join(agentsDir, ".runs"))
	if runStoreErr != nil {
		log.Printf("Warning: durable run store unavailable: %v", runStoreErr)
	} else {
		defer runStore.Close()
		if recovered, err := runStore.RecoverInterrupted(); err != nil {
			log.Printf("Warning: failed to recover interrupted runs: %v", err)
		} else if recovered > 0 {
			log.Printf("Recovered %d interrupted run(s) from previous session", recovered)
		}
		pool.SetRunStore(runStore)
	}

	// External MCP tool server manager (stdio + Streamable HTTP)
	mcpMgr := mcp.NewManager()
	defer mcpMgr.CloseAll()
	if len(cfg.MCPServers) > 0 {
		mcpMgr.Sync(cfg.MCPServers)
		log.Printf("MCP servers configured: %d", len(cfg.MCPServers))
	}
	pool.SetMCPManager(mcpMgr)

	// Tool-call approval broker must be attached before any heartbeat, channel,
	// cron, or subagent can create a Runner.
	approvalAuditDir := filepath.Join(agentsDir, "approvals")
	approvalAuditLog, approvalAuditErr := toolaudit.NewApprovalLog(approvalAuditDir)
	if approvalAuditErr != nil {
		log.Printf("[approval] audit log unavailable: %v", approvalAuditErr)
	}
	approvalBroker := tools.NewBroker(func(req tools.ApprovalRequest, dec tools.ApprovalDecision, ev string) {
		if approvalAuditLog == nil {
			return
		}
		if err := approvalAuditLog.Append(toolaudit.ApprovalEntry{
			Type:      ev,
			AgentID:   req.AgentID,
			SessionID: req.SessionID,
			Detail: map[string]any{
				"approvalId": req.ID,
				"toolName":   req.ToolName,
				"approved":   dec.Approved,
				"reason":     dec.Reason,
				"by":         dec.By,
			},
		}); err != nil {
			log.Printf("[approval] audit append failed id=%s: %v", req.ID, err)
		}
	})
	api.SetApprovalBroker(approvalBroker)
	pool.SetApprovalBroker(approvalBroker)

	// Start built-in heartbeats for all agents that have heartbeat.enabled=true.
	pool.StartHeartbeats()
	log.Printf("Heartbeats started")

	// Initialize Telegram bot (if enabled)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// BotPool manages running Telegram bot goroutines — supports hot-add/remove.
	// Assigned here (not `:=`) because botPool is forward-declared above for the cron closure.
	botPool = channel.NewBotPool(ctx)

	// Wire send_message tool: agents (especially those in isolated cron sessions) can call
	// send_message to proactively push notifications to the agent's authorised Telegram users.
	// The closure captures botPool (now assigned) and looks up the live bot at call time.
	pool.SetMessageSenderFn(func(agentID string) tools.MessageSenderFunc {
		return func(ctx context.Context, text string) error {
			bot, _, ok := botPool.GetFirstBot(agentID)
			if !ok {
				return fmt.Errorf("send_message: no active Telegram bot for agent %q", agentID)
			}
			return bot.ProactiveSend(text)
		}
	})

	// startBotForChannel creates and starts a TelegramBot via the pool.
	// Safe to call at any time (API handler uses it when channels are updated).
	startBotForChannel := func(agentID, chID, token string) {
		aID := agentID
		cID := chID
		pdDir := filepath.Join(agentsDir, aID, "channels-pending")
		pending := channel.NewPendingStore(pdDir, cID)
		sf := func(ctx2 context.Context, aid, msg, sessionID string, media []channel.MediaInput, fileSender channel.FileSenderFunc, extraCtx ...string) (<-chan channel.StreamEvent, error) {
			return pool.RunStreamEvents(ctx2, aid, msg, sessionID, media, fileSender, extraCtx...)
		}
		getAllowFrom := func() []int64 { return mgr.GetAllowFrom(aID, cID) }
		agentDir := filepath.Join(agentsDir, aID)
		bot := channel.NewTelegramBotWithStream(token, aID, agentDir, cID, getAllowFrom, sf, pending)
		// On successful getMe, mark channel status "ok" and save botName
		bot.SetOnConnected(func(botUsername string) {
			mgr.UpdateChannelStatus(aID, cID, "ok", botUsername)
		})
		botPool.StartBot(aID, cID, bot)
	}

	// startFeishuBotForChannel creates and starts a FeishuBot via the pool.
	startFeishuBotForChannel := func(agentID, chID, appID, appSecret string) {
		aID := agentID
		cID := chID
		sf := func(ctx2 context.Context, aid, msg, sessionID string, media []channel.MediaInput, fileSender channel.FileSenderFunc, extraCtx ...string) (<-chan channel.StreamEvent, error) {
			return pool.RunStreamEvents(ctx2, aid, msg, sessionID, media, fileSender, extraCtx...)
		}
		getAllowFrom := func() []string {
			raw := mgr.GetAllowFromStr(aID, cID)
			return raw
		}
		agentDir := filepath.Join(agentsDir, aID)
		pdDir := filepath.Join(agentsDir, aID, "channels-pending")
		pending := channel.NewPendingStoreStr(pdDir, cID)
		bot := channel.NewFeishuBotWithStream(appID, appSecret, aID, agentDir, cID, getAllowFrom, sf, pending)
		bot.SetPanelBaseURL(cfg.Gateway.BaseURL())
		bot.SetOnConnected(func(name string) {
			mgr.UpdateChannelStatus(aID, cID, "ok", name)
		})
		botPool.StartFeishuBot(aID, cID, bot)
	}

	// Start Telegram bots — one per AI member (per-agent channel config)
	for _, ag := range mgr.List() {
		for _, ch := range ag.Channels {
			if ch.Type == "telegram" && ch.Enabled && ch.Config["botToken"] != "" {
				startBotForChannel(ag.ID, ch.ID, ch.Config["botToken"])
			}
			if ch.Type == "feishu" && ch.Enabled && ch.Config["appId"] != "" && ch.Config["appSecret"] != "" {
				startFeishuBotForChannel(ag.ID, ch.ID, ch.Config["appId"], ch.Config["appSecret"])
			}
		}
	}

	// Try to get embedded UI filesystem
	var uiFS fs.FS
	if sub, err := fs.Sub(embeddedUI, "ui_dist"); err == nil {
		if entries, err := fs.ReadDir(sub, "."); err == nil && len(entries) > 0 {
			uiFS = sub
			log.Println("Serving embedded Vue UI")
		}
	}

	// Initialize session worker pool — decouples runner lifecycle from HTTP connections.
	// Workers run in background goroutines; closing the browser does not stop generation.
	workerPool := session.NewWorkerPool()

	// Start session reaper for every agent — cleans up stale session files every 24h.
	for _, ag := range mgr.List() {
		reaper := session.NewReaper(session.NewStore(ag.SessionDir))
		reaper.Start(ctx)
	}

	// Wire pool ↔ worker pool so subagent events can be broadcast to parent SSE subscribers.
	pool.SetWorkerPool(workerPool)

	// Wire agent info function so dispatch panel shows real names and avatar colors.
	subagentMgr.SetAgentInfoFn(func(agentID string) (name, avatarColor string) {
		ag, ok := mgr.Get(agentID)
		if !ok {
			return "", ""
		}
		return ag.Name, ag.AvatarColor
	})

	// Inject build version into API layer
	api.AppVersion = Version

	// Setup router (default to ReleaseMode unless explicitly overridden via GIN_MODE)
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.Use(gin.Recovery())
	botCtrl := api.BotControl{
		Start: startBotForChannel,
		Stop:  botPool.StopBot,
		Notify: func(ctx context.Context, agentID, channelID string, chatID, threadID int64, prompt string) error {
			var bot *channel.TelegramBot
			var ok bool
			if channelID != "" {
				bot, ok = botPool.GetBot(agentID, channelID)
			} else {
				bot, _, ok = botPool.GetFirstBot(agentID)
			}
			if !ok {
				return fmt.Errorf("no active Telegram bot found for agent %q", agentID)
			}
			return bot.Notify(ctx, chatID, threadID, prompt)
		},
	}
	// Usage store: records are written to {agentsDir}/.usage/YYYY-MM.jsonl
	usageStore := usage.NewStore(agentsDir)
	pool.SetUsageStore(usageStore)

	// P1-02: Budget store. Disabled by default; reads cfg.Budget. Wired to
	// usageStore via SetBudgetCharger so every recorded LLM call is also
	// charged to the running daily total.
	budgetStore := budget.NewStore(budget.Config{
		Enabled:              cfg.Budget.Enabled,
		GlobalDailyUSD:       cfg.Budget.GlobalDailyUSD,
		DefaultAgentDailyUSD: cfg.Budget.DefaultAgentDailyUSD,
		WarnAtPct:            cfg.Budget.WarnAtPct,
		TZ:                   cfg.Budget.TZ,
	})
	usageStore.SetBudgetCharger(func(agentID string, costUSD float64) {
		budgetStore.Charge(agentID, costUSD)
	})
	pool.SetBudgetStore(budgetStore)

	// P1-03: Install the configured LLM throttle (process-global). When
	// kind="" or "fixed" with GlobalMaxInflight=0, behaviour is identical
	// to today (no gating). kind="adaptive" enables AIMD per-provider.
	if t := buildLLMThrottle(cfg.Throttle); t != nil {
		llm.SetGlobalThrottle(t)
	}

	api.RegisterRoutes(r, cfg, *configPath, mgr, pool, cronEngine, uiFS, runnerFunc, botCtrl, projectMgr, subagentMgr, workerPool, usageStore, budgetStore)

	// Print access URLs
	port := cfg.Gateway.Port
	if port == 0 {
		port = 8080
	}
	bindMode := cfg.Gateway.Bind
	if bindMode == "" {
		bindMode = "lan"
	}
	lanIP := getLocalIP()
	addr, err := resolveListenAddress(bindMode, port, lanIP)
	if err != nil {
		log.Fatalf("invalid gateway.bind: %v", err)
	}

	// 若当前进程是刚替换的新版本，在监听端口前先向独立更新守护进程登记 PID。
	// 守护进程仍会要求 /healthz 正常且版本精确匹配，才会最终确认更新。
	api.ResumePendingUpdate(Version)

	// 启动后台模型连通性检测（首次启动 / 升级后状态为 untested 时自动测试）
	go checkDefaultModelOnStartup(cfg, *configPath)

	fmt.Println("")
	fmt.Println("✅ 引巢 · ZyHive 启动成功！")
	fmt.Println("")
	switch bindMode {
	case "localhost":
		fmt.Printf("  本地访问：  http://localhost:%d\n", port)
	case "lan":
		if lanIP == "" {
			fmt.Printf("  本地访问：  http://localhost:%d\n", port)
			fmt.Println("  提示：未发现局域网地址，已安全回退为仅本机监听")
		} else {
			fmt.Printf("  内网访问：  http://%s:%d\n", lanIP, port)
		}
	case "all":
		fmt.Printf("  本地访问：  http://localhost:%d\n", port)
		if lanIP != "" {
			fmt.Printf("  内网访问：  http://%s:%d\n", lanIP, port)
		}
		if pub := getPublicIP(); pub != "" {
			fmt.Printf("  公网地址：  http://%s:%d（请确认防火墙与反向代理）\n", pub, port)
		}
	default:
		fmt.Printf("  监听地址：  http://%s\n", addr)
	}
	if cfg.Gateway.PublicURL != "" {
		fmt.Printf("  对外地址：  %s\n", strings.TrimRight(cfg.Gateway.PublicURL, "/"))
	}
	if generatedDefaultConfig {
		fmt.Printf("  管理令牌：  %s（已写入 %s）\n", cfg.Auth.Token, *configPath)
	}
	fmt.Println("")

	// Graceful shutdown.
	//
	// 26.5.10v5 (B004): set timeouts to defeat Slowloris-style attacks where a
	// malicious client opens many TCP connections and sends headers byte-by-byte,
	// holding file descriptors forever.
	//
	// - ReadHeaderTimeout: 10s — kills connections stuck in header read
	// - IdleTimeout:       120s — closes idle keep-alive connections
	// - ReadTimeout / WriteTimeout: NOT set, because SSE streams (chat) need
	//   to stay open for minutes. Per-request body size is bounded by the
	//   bodyLimitMiddleware (B003 fix).
	srv := &http.Server{
		Addr:              addr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		log.Println("Shutting down...")
		cancel() // stop telegram bot

		workerPool.StopAll() // stop all background session workers

		shutdownCtx := cronEngine.Stop() // stop cron
		<-shutdownCtx.Done()

		pool.CloseBrowser() // shut down headless browser if running

		srvCtx, srvCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer srvCancel()
		srv.Shutdown(srvCtx)

		if runStore != nil {
			_ = runStore.Close()
		}
	}()

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func resolveListenAddress(bind string, port int, lanIP string) (string, error) {
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("port out of range: %d", port)
	}
	switch bind {
	case "localhost":
		return fmt.Sprintf("127.0.0.1:%d", port), nil
	case "lan":
		if lanIP == "" {
			return fmt.Sprintf("127.0.0.1:%d", port), nil
		}
		return net.JoinHostPort(lanIP, fmt.Sprintf("%d", port)), nil
	case "all":
		return fmt.Sprintf(":%d", port), nil
	default:
		if net.ParseIP(bind) == nil {
			return "", fmt.Errorf("unsupported mode %q", bind)
		}
		return net.JoinHostPort(bind, fmt.Sprintf("%d", port)), nil
	}
}

func getLocalIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
			if ip := ipnet.IP.To4(); ip != nil && ip.IsPrivate() {
				return ip.String()
			}
		}
	}
	return ""
}

func getPublicIP() string {
	client := netguard.NewSafeClient(3 * time.Second)
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		return os.Getenv("PUBLIC_IP")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil || resp.StatusCode != 200 {
		return os.Getenv("PUBLIC_IP")
	}
	return string(body)
}

// checkDefaultModelOnStartup 在服务启动后后台自动检测默认模型连通性。
// 若默认模型状态为 "untested"，则发起一次真实请求判断是否可达，
// 并将结果写回配置（"ok" 或 "error"）。
// 这解决了用户升级后从未手动测试、status 永远为 untested、仪表盘警告不触发的问题。
func checkDefaultModelOnStartup(cfg *config.Config, cfgPath string) {
	// 等待服务完全就绪
	time.Sleep(5 * time.Second)

	def := cfg.DefaultModel()
	if def == nil || def.Status != "untested" {
		return // 无模型 或 已测过，跳过
	}

	key, resolvedBaseURL := config.ResolveCredentials(def, cfg.Providers)
	if key == "" {
		key = os.Getenv(envVarName(def.Provider))
	}
	if key == "" && llm.RequiresAPIKey(def.Provider) {
		return // 无 key，无法测试
	}

	log.Printf("[startup-check] 检测默认模型 %s/%s 连通性...", def.Provider, def.Model)

	var ok bool
	var errMsg string

	switch def.Provider {
	case "anthropic":
		ok, errMsg = startupTestAnthropic(key, resolvedBaseURL)
	default:
		// OpenAI-compatible providers
		baseURL := resolvedBaseURL
		if baseURL == "" {
			baseURL = startupDefaultBaseURL(def.Provider)
		}
		ok, errMsg = startupTestOpenAICompat(def.Provider, key, baseURL)
	}

	for i := range cfg.Models {
		if cfg.Models[i].ID == def.ID {
			if ok {
				cfg.Models[i].Status = "ok"
				log.Printf("[startup-check] ✅ 默认模型 %s 连通正常", def.ProviderModel())
			} else {
				cfg.Models[i].Status = "error"
				log.Printf("[startup-check] ❌ 默认模型 %s 连接失败: %s", def.ProviderModel(), errMsg)
			}
			break
		}
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		log.Printf("[startup-check] 保存配置失败: %v", err)
	}
}

func envVarName(provider string) string {
	switch provider {
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "openai":
		return "OPENAI_API_KEY"
	case "deepseek":
		return "DEEPSEEK_API_KEY"
	default:
		return ""
	}
}

func startupTestAnthropic(key, baseURL string) (bool, string) {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com/v1"
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	if !strings.HasSuffix(baseURL, "/v1") {
		baseURL += "/v1"
	}
	payload := `{"model":"claude-sonnet-4-20250514","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", baseURL+"/messages", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	client, clientErr := llm.NewProviderHTTPClient("anthropic", baseURL, 12*time.Second)
	if clientErr != nil {
		return false, clientErr.Error()
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		return true, ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return false, fmt.Sprintf("status %d: %s", resp.StatusCode, body)
}

func startupTestOpenAICompat(provider, key, baseURL string) (bool, string) {
	if baseURL == "" {
		return false, "no baseURL"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	baseURL = llm.NormalizeProviderBaseURL(provider, baseURL)
	req, _ := http.NewRequestWithContext(ctx, "GET",
		strings.TrimSuffix(baseURL, "/")+"/models", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	client, clientErr := llm.NewProviderHTTPClient(provider, baseURL, 12*time.Second)
	if clientErr != nil {
		return false, clientErr.Error()
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		return true, ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return false, fmt.Sprintf("status %d: %s", resp.StatusCode, body)
}

func startupDefaultBaseURL(provider string) string {
	switch provider {
	case "openai":
		return "https://api.openai.com/v1"
	case "deepseek":
		return "https://api.deepseek.com/v1"
	case "moonshot", "kimi":
		return "https://api.moonshot.cn/v1"
	case "zhipu", "glm":
		return "https://open.bigmodel.cn/api/paas/v4"
	case "minimax":
		return "https://api.minimax.chat/v1"
	case "qwen", "dashscope":
		return "https://dashscope.aliyuncs.com/compatible-mode/v1"
	case "openrouter":
		return "https://openrouter.ai/api/v1"
	case "ollama":
		return "http://localhost:11434/v1"
	default:
		return ""
	}
}

// buildLLMThrottle constructs the configured throttle. Returns nil when
// no enforcement is requested (kind="" or "fixed" with GlobalMaxInflight=0)
// so callers can leave the global slot empty (identical to pre-P1-03 behaviour).
func buildLLMThrottle(cfg config.ThrottleConfig) llm.Throttle {
	switch cfg.Kind {
	case "", "fixed":
		if cfg.GlobalMaxInflight <= 0 {
			return nil
		}
		return llm.NewFixedThrottle(cfg.GlobalMaxInflight)
	case "adaptive":
		def := convertProviderConfig(cfg.Default)
		perProv := map[string]llm.AdaptiveConfig{}
		for k, v := range cfg.Providers {
			perProv[k] = convertProviderConfig(v)
		}
		return llm.NewAdaptiveThrottle(def, perProv)
	default:
		log.Printf("[throttle] unknown kind %q, falling back to no-op", cfg.Kind)
		return nil
	}
}

func convertProviderConfig(p config.ThrottleProviderConfig) llm.AdaptiveConfig {
	out := llm.AdaptiveConfig{
		Min:       p.Min,
		Max:       p.Max,
		Init:      p.Init,
		GrowEvery: p.GrowEvery,
	}
	if p.MaxBackoffMs > 0 {
		out.MaxBackoff = time.Duration(p.MaxBackoffMs) * time.Millisecond
	}
	return out
}
