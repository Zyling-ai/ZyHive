// Package runner implements the core agent conversation loop.
// Reference: pi-coding-agent/dist/core/agent-session.js (AgentSession._handleAgentEvent)
//
// The main loop:
//  1. Build system prompt (identity + soul + workspace files + skills)
//  2. Append user message to history
//  3. Call LLM with history + tools
//  4. If response contains tool_use blocks → execute tools → append results → goto 3
//  5. If response is plain text → return to caller
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Zyling-ai/zyhive/pkg/llm"
	"github.com/Zyling-ai/zyhive/pkg/run"
	"github.com/Zyling-ai/zyhive/pkg/session"
	"github.com/Zyling-ai/zyhive/pkg/toolaudit"
	"github.com/Zyling-ai/zyhive/pkg/tools"
)

// Config holds all dependencies for a Runner instance.
type Config struct {
	AgentID       string
	WorkspaceDir  string
	Model         string
	APIKey        string
	SessionID     string // persistent session ID; if set, history is loaded from/saved to JSONL
	LLM           llm.Client
	Tools         *tools.Registry
	SupportsTools bool // false = 模型不支持工具调用，发送请求时不附带 tools
	Session       *session.Store
	// Optional: shared project list injected into the system prompt
	ProjectContext string
	// Optional: extra context injected before the user message (e.g. page context, scenario)
	ExtraContext string
	// Optional: base64 image data URIs attached to the user message
	Images []string
	// Optional: preloaded conversation history (from client-side state, used when SessionID is empty)
	PreloadedHistory []llm.ChatMessage
	// Optional: per-agent env vars — tells the agent which credentials/env vars are available
	AgentEnv map[string]string
	// Optional: parent session ID — when set, the agent is running as a subagent.
	// Enables the report_to_parent tool and injects task-reporting instructions.
	ParentSessionID string
	// Optional: provider name for usage recording (e.g. "anthropic", "openai").
	Provider string
	// Optional: called after each LLM turn with token usage data.
	UsageRecorder func(inputTokens, outputTokens int, provider, model, agentID, sessionID string)

	// Optional: pre-flight budget check. When non-nil, called once at the very
	// start of Run; if it returns Allowed=false the runner emits an error event
	// instead of contacting the LLM. WarnInjection (when non-empty) is appended
	// to the system prompt as a soft warning.
	BudgetCheck func(agentID string) BudgetCheckResult

	// Optional: pre-formatted capabilities block (tool health + wishlist summary)
	// injected into the system prompt so the AI has accurate self-awareness about
	// what it can / cannot do. Built by internal/api or pkg/agent using
	// tools.FormatCapabilitiesForPrompt + tools.FormatWishlistForPrompt.
	CapabilitiesContext string

	// Optional: current session meta block. Added in 26.4.23v6 so the AI can
	// see the existing title of the conversation it's in and decide whether
	// to call session_rename when the title is stale / meaningless.
	// Built by chat.go when session.Store.GetMeta is available.
	//
	// Format (empty-safe; if this is "", nothing is injected):
	//   ## 当前会话
	//   - 标题: xxx
	//   - ID: ses-xxx
	//   - 消息数: 26
	//   - 当需要更新标题时调用 session_rename 工具...
	CurrentSessionContext string

	// Optional: tool-call audit log. When non-nil, every tool call's full
	// (un-truncated) input + result is appended to a per-agent JSONL log so
	// users can drill into a tool card and see the real data.
	// Added 26.5.12v1 (F-03).
	ToolAudit *toolaudit.Log

	// PublicMode isolates the system prompt for unauthenticated public channels
	// (e.g. public web chat). When true, only public persona files are loaded
	// and private memory, owner profile, network, env vars, and host metadata
	// are excluded.
	PublicMode bool

	// ReasoningEffort overrides the default reasoning/thinking intensity for
	// models that support it ("" | "none" | "low" | "medium" | "high").
	// When empty, inferred from user hashtag chips (#深思考 -> high, #简答/#急 -> low).
	ReasoningEffort string

	// Optional: durable SQLite Run/Step/Checkpoint store. When non-nil, every
	// turn records its lifecycle, model/tool/compaction steps, checkpoints, and
	// final cache-aware cost into SQLite for crash recovery & trace inspection.
	RunStore  *run.Store
	RunSource string // "chat" | "channel" | "cron" | "subagent" | "mcp" | "heartbeat" | "agent" | "gateway"

	// Optional: backup model failover chain. When the primary model fails
	// before producing output, Runner transparently switches to the fallback
	// model and records a failover step in the durable Run ledger.
	FallbackLLM           llm.Client
	FallbackModel         string
	FallbackAPIKey        string
	FallbackProvider      string
	FallbackSupportsTools *bool
}

// budgetExceededError is the typed error surfaced when BudgetCheck blocks
// a turn. The Error() string is intentionally human-readable Chinese so the
// SSE error event renders as-is in the UI without translation.
type budgetExceededErr struct {
	Scope        string
	Used         float64
	EffectiveCap float64
}

func (e budgetExceededErr) Error() string {
	scope := "agent"
	if e.Scope == "global" {
		scope = "global"
	}
	return fmt.Sprintf("预算超限 (scope=%s): 已用 $%.4f / 上限 $%.4f", scope, e.Used, e.EffectiveCap)
}

func budgetExceededError(r BudgetCheckResult) error {
	return budgetExceededErr{Scope: r.Scope, Used: r.Used, EffectiveCap: r.EffectiveCap}
}

// IsBudgetExceeded reports whether err originated from the BudgetCheck hook.
// API layer can use this to map to a structured error code (HTTP 402-style)
// when surfaced to the SSE stream.
func IsBudgetExceeded(err error) bool {
	_, ok := err.(budgetExceededErr)
	return ok
}

// BudgetCheckResult is the runner-side mirror of pkg/budget.CheckResult.
// We declare it here (rather than importing pkg/budget directly) to avoid
// pulling another package into pkg/runner's dependency graph; cfg.BudgetCheck
// is an adapter wired by main.go.
type BudgetCheckResult struct {
	Allowed       bool
	Scope         string // "agent" | "global"
	Used          float64
	EffectiveCap  float64
	Reason        string
	WarnInjection string
}

// Runner drives a single agent's conversation lifecycle.
type Runner struct {
	cfg     Config
	history []llm.ChatMessage
}

// New creates a Runner for the given agent.
// If cfg.SessionID is set, history is loaded from the session store.
// Otherwise, cfg.PreloadedHistory is used (legacy client-side history).
func New(cfg Config) *Runner {
	if cfg.LLM != nil {
		// P1-03: Throttle goes BENEATH retry — retry calls into the throttled
		// client repeatedly, so each retry is gated independently. Skipped
		// when no global throttle is installed (preserves today's behaviour).
		if t := llm.GlobalThrottle(); t != nil {
			cfg.LLM = llm.WithThrottle(cfg.LLM, t, cfg.Provider)
		}
		// P0.1 Wrap the LLM client in transient-error retry. This is idempotent —
		// nested retry wrappers are fine, but we only wrap if cfg.LLM is set and
		// not already a RetryClient.
		if _, isRetry := cfg.LLM.(*llm.RetryClient); !isRetry {
			cfg.LLM = llm.WithRetry(cfg.LLM)
		}
	}
	if cfg.FallbackLLM != nil {
		if t := llm.GlobalThrottle(); t != nil {
			cfg.FallbackLLM = llm.WithThrottle(cfg.FallbackLLM, t, cfg.FallbackProvider)
		}
		if _, isRetry := cfg.FallbackLLM.(*llm.RetryClient); !isRetry {
			cfg.FallbackLLM = llm.WithRetry(cfg.FallbackLLM)
		}
	}
	r := &Runner{cfg: cfg}

	// Load server-side session history (preferred)
	if cfg.SessionID != "" && cfg.Session != nil {
		msgs, summary, err := cfg.Session.ReadHistory(cfg.SessionID)
		if err == nil && len(msgs) > 0 {
			if summary != "" {
				// Prepend compaction summary as a system-style assistant message
				summaryJSON, _ := json.Marshal("[Previous conversation summary]\n" + summary)
				r.history = append(r.history, llm.ChatMessage{Role: "user", Content: summaryJSON})
				ackJSON, _ := json.Marshal("Understood. I have the context from the previous conversation.")
				r.history = append(r.history, llm.ChatMessage{Role: "assistant", Content: ackJSON})
			}
			for _, m := range msgs {
				r.history = append(r.history, llm.ChatMessage{Role: m.Role, Content: m.Content})
			}
			// Sanitize: remove consecutive same-role messages to prevent Anthropic 400 errors.
			// This can happen when concurrent requests or errors leave orphaned user messages.
			r.history = sanitizeHistory(r.history)
			return r
		}
	}

	// Fallback: client-supplied history
	if len(cfg.PreloadedHistory) > 0 {
		r.history = append(r.history, cfg.PreloadedHistory...)
		r.history = sanitizeHistory(r.history)
	}
	return r
}

// RunEvent is emitted to the caller during a conversation turn.
type RunEvent struct {
	Type string // "text_delta" | "tool_call" | "tool_result" | "usage" | "error" | "done"
	//                     | "compaction_start" | "compaction_end"  (P0.6)
	Text     string
	ToolCall *llm.ToolCall
	Error    error
	// tool_result 专属：对应的 tool_call ID（并行 tool 场景下前端必须按 ID 匹配，
	// 不能靠顺序或 activeToolId）
	ToolCallID string
	// Done event extras
	RunID         string
	SessionID     string
	TokenEstimate int
	// Usage event extras
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	// Compaction event extras (P0.6)
	CompactionTokensBefore int `json:",omitempty"`
	CompactionTokensAfter  int `json:",omitempty"`
}

// Run processes one user message and streams events until the model stops.
// The caller receives events via the returned channel.
func (r *Runner) Run(ctx context.Context, userMsg string) <-chan RunEvent {
	out := make(chan RunEvent, 32)
	go func() {
		defer close(out)
		if err := r.run(ctx, userMsg, out); err != nil {
			out <- RunEvent{Type: "error", Error: err}
		}
	}()
	return out
}

// sanitizeHistory fixes Anthropic-incompatible conversation history.
// Problems handled:
//  1. Consecutive same-role messages (user→user or assistant→assistant)
//  2. Orphaned tool_use in assistant messages (next user msg has no tool_result)
//  3. Orphaned tool_result in user messages (preceding assistant has no matching tool_use)
func sanitizeHistory(msgs []llm.ChatMessage) []llm.ChatMessage {
	if len(msgs) == 0 {
		return msgs
	}
	// Pass 1: deduplicate consecutive same-role messages
	deduped := make([]llm.ChatMessage, 0, len(msgs))
	for _, msg := range msgs {
		if len(deduped) == 0 {
			deduped = append(deduped, msg)
			continue
		}
		last := &deduped[len(deduped)-1]
		if msg.Role == last.Role {
			if msg.Role == "user" {
				*last = msg // keep latest user message
			}
			// For assistant: keep the first (skip duplicates)
		} else {
			deduped = append(deduped, msg)
		}
	}

	// Pass 1b: sanitise empty text blocks in any message content
	// (handles stale session data written before this fix was applied)
	for i, m := range deduped {
		if len(m.Content) > 0 && m.Content[0] == '[' {
			deduped[i].Content = sanitizeContentBlocksInHistory(m.Content)
		}
	}

	// Pass 2: fix orphaned tool_use / tool_result pairs
	result := make([]llm.ChatMessage, 0, len(deduped))
	for i, msg := range deduped {
		switch msg.Role {
		case "assistant":
			// Check if this assistant message has tool_use blocks
			toolIDs := extractToolUseIDs(msg.Content)
			if len(toolIDs) == 0 {
				result = append(result, msg)
				continue
			}
			// Check the NEXT message — it must be a user message with matching tool_result
			hasNextToolResult := false
			if i+1 < len(deduped) && deduped[i+1].Role == "user" {
				resultIDs := extractToolResultIDs(deduped[i+1].Content)
				hasNextToolResult = setsOverlap(toolIDs, resultIDs)
			}
			if hasNextToolResult {
				result = append(result, msg)
			} else {
				// Strip tool_use blocks, keep only text
				stripped := stripToolUseBlocks(msg.Content)
				if stripped != nil {
					result = append(result, llm.ChatMessage{Role: "assistant", Content: stripped})
				}
				// If stripped is nil (nothing left), skip this message entirely
			}
		case "user":
			// Check if this user message contains tool_result blocks
			resultIDs := extractToolResultIDs(msg.Content)
			if len(resultIDs) == 0 {
				result = append(result, msg)
				continue
			}
			// Verify the preceding assistant message has matching tool_use
			if len(result) > 0 && result[len(result)-1].Role == "assistant" {
				prevToolIDs := extractToolUseIDs(result[len(result)-1].Content)
				if setsOverlap(prevToolIDs, resultIDs) {
					result = append(result, msg)
					continue
				}
			}
			// Orphaned tool_result — strip tool_result blocks, keep plain text
			stripped := stripToolResultBlocks(msg.Content)
			if stripped != nil {
				result = append(result, llm.ChatMessage{Role: "user", Content: stripped})
			}
			// If stripped is nil, skip this message entirely
		default:
			result = append(result, msg)
		}
	}
	return result
}

// sanitizeContentBlocksInHistory replaces empty text blocks with a space,
// preventing Anthropic "text content blocks must be non-empty" errors
// when session history was written with empty text content.
func sanitizeContentBlocksInHistory(raw json.RawMessage) json.RawMessage {
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return raw
	}
	changed := false
	for i, b := range blocks {
		var probe struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(b, &probe); err != nil {
			continue
		}
		if probe.Type == "text" && strings.TrimSpace(probe.Text) == "" {
			if nb, err := json.Marshal(map[string]any{"type": "text", "text": "."}); err == nil {
				blocks[i] = nb
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(blocks)
	if err != nil {
		return raw
	}
	return out
}

// extractToolUseIDs returns the set of tool_use IDs in a message content block.
func extractToolUseIDs(raw json.RawMessage) map[string]bool {
	if len(raw) == 0 || raw[0] != '[' {
		return nil
	}
	var blocks []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, b := range blocks {
		if b.Type == "tool_use" && b.ID != "" {
			ids[b.ID] = true
		}
	}
	return ids
}

// extractToolResultIDs returns the set of tool_use_ids referenced in tool_result blocks.
func extractToolResultIDs(raw json.RawMessage) map[string]bool {
	if len(raw) == 0 || raw[0] != '[' {
		return nil
	}
	var blocks []struct {
		Type      string `json:"type"`
		ToolUseID string `json:"tool_use_id"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, b := range blocks {
		if b.Type == "tool_result" && b.ToolUseID != "" {
			ids[b.ToolUseID] = true
		}
	}
	return ids
}

// setsOverlap returns true if both sets share at least one element.
func setsOverlap(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// stripToolUseBlocks removes tool_use blocks from content, keeping only text blocks.
// Returns nil if nothing remains.
func stripToolUseBlocks(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || raw[0] != '[' {
		return raw
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return raw
	}
	kept := blocks[:0]
	for _, b := range blocks {
		var probe struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(b, &probe) == nil && probe.Type != "tool_use" {
			kept = append(kept, b)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	out, _ := json.Marshal(kept)
	return out
}

// stripToolResultBlocks removes tool_result blocks, keeping plain text/image blocks.
// Returns nil if nothing remains.
func stripToolResultBlocks(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || raw[0] != '[' {
		// Plain string user message — keep as-is
		return raw
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return raw
	}
	kept := blocks[:0]
	for _, b := range blocks {
		var probe struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(b, &probe) == nil && probe.Type != "tool_result" {
			kept = append(kept, b)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	out, _ := json.Marshal(kept)
	return out
}

// runRecorder wraps optional durable SQLite run/step/checkpoint tracking so
// Runner.run stays concise and race-free across parallel tool goroutines.
type runRecorder struct {
	store *run.Store
	runID string
	seq   atomic.Int32
}

func newRunRecorder(cfg Config, userMsg string) *runRecorder {
	if cfg.RunStore == nil {
		return nil
	}
	source := strings.TrimSpace(cfg.RunSource)
	if source == "" {
		if cfg.ParentSessionID != "" {
			source = "subagent"
		} else {
			source = "chat"
		}
	}
	id := "run-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if err := cfg.RunStore.CreateRun(run.Run{
		ID:        id,
		AgentID:   cfg.AgentID,
		SessionID: cfg.SessionID,
		Source:    source,
		Provider:  cfg.Provider,
		Model:     cfg.Model,
		Prompt:    userMsg,
		Status:    run.StatusRunning,
	}); err != nil {
		log.Printf("[run] CreateRun failed agent=%s: %v", cfg.AgentID, err)
		return nil
	}
	return &runRecorder{store: cfg.RunStore, runID: id}
}

func (rec *runRecorder) id() string {
	if rec == nil {
		return ""
	}
	return rec.runID
}

func (rec *runRecorder) startStep(kind, name, inputPreview string) string {
	if rec == nil {
		return ""
	}
	seq := int(rec.seq.Add(1))
	stepID := fmt.Sprintf("%s-s%03d", rec.runID, seq)
	if err := rec.store.StartStep(run.Step{
		ID:           stepID,
		RunID:        rec.runID,
		Seq:          seq,
		Kind:         kind,
		Name:         name,
		Status:       "running",
		InputPreview: inputPreview,
	}); err != nil {
		log.Printf("[run] StartStep failed run=%s step=%s: %v", rec.runID, stepID, err)
	}
	return stepID
}

func (rec *runRecorder) finishStep(stepID, status, outputPreview string, inTok, outTok, cacheRead int, errMsg string) {
	if rec == nil || stepID == "" {
		return
	}
	if err := rec.store.FinishStep(stepID, status, outputPreview, inTok, outTok, cacheRead, errMsg); err != nil {
		log.Printf("[run] FinishStep failed run=%s step=%s: %v", rec.runID, stepID, err)
	}
}

func (rec *runRecorder) saveCheckpoint(state map[string]any) {
	if rec == nil {
		return
	}
	if err := rec.store.SaveCheckpoint(rec.runID, int(rec.seq.Load()), state); err != nil {
		log.Printf("[run] SaveCheckpoint failed run=%s: %v", rec.runID, err)
	}
}

func (rec *runRecorder) finish(status run.Status, model string, inTok, outTok, cacheRead, cacheWrite int, errMsg string) {
	if rec == nil {
		return
	}
	cost := llm.EstimateUsageCost(model, llm.Usage{
		InputTokens:      inTok,
		OutputTokens:     outTok,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
	})
	if err := rec.store.FinishRun(rec.runID, status, inTok, outTok, cacheRead, cacheWrite, cost, errMsg); err != nil {
		log.Printf("[run] FinishRun failed run=%s: %v", rec.runID, err)
	}
}

func (r *Runner) run(ctx context.Context, userMsg string, out chan<- RunEvent) (runErr error) {
	// P1-02: Pre-flight budget check. When the operator has enabled budget
	// enforcement and this turn would breach the cap, we abort before doing
	// any LLM I/O — saves real money and keeps the failure mode obvious.
	var budgetWarn string
	if r.cfg.BudgetCheck != nil {
		bc := r.cfg.BudgetCheck(r.cfg.AgentID)
		if !bc.Allowed {
			return budgetExceededError(bc)
		}
		budgetWarn = bc.WarnInjection
	}

	// Phase 4: Durable Run/Step/Checkpoint ledger in SQLite.
	rec := newRunRecorder(r.cfg, userMsg)
	var (
		totalInputToks      int
		totalOutputToks     int
		totalCacheReadToks  int
		totalCacheWriteToks int
		runFinished         bool
	)
	if rec != nil {
		defer func() {
			if runFinished {
				return
			}
			status := run.StatusFailed
			errMsg := ""
			if runErr != nil {
				errMsg = runErr.Error()
			}
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(runErr, context.Canceled) {
				status = run.StatusCancelled
				if errMsg == "" {
					errMsg = "cancelled"
				}
			}
			rec.finish(status, r.cfg.Model, totalInputToks, totalOutputToks, totalCacheReadToks, totalCacheWriteToks, errMsg)
		}()
	}

	// P0.6: Synchronous compaction BEFORE the turn starts.
	// If this session already crossed the threshold, we run compaction first
	// and stream start/end events so the user sees "压缩历史上下文中…" rather
	// than a mysterious long pause.
	// Note: the session store's CompactionThreshold (50k) is per-session; this
	// fires early enough that the next LLM call won't blow the model's
	// context window.
	if r.cfg.SessionID != "" && r.cfg.Session != nil {
		r.maybeCompactSync(ctx, out, rec)
	}

	// Accumulates tool call display records across all iterations for session persistence.
	var allToolCallRecords []session.ToolCallRecord
	// 1. Append user message to history (with optional images)
	var userContent json.RawMessage
	if len(r.cfg.Images) > 0 {
		// Multimodal: build content array [image, ..., text]
		type imgSrc struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		}
		type imgBlock struct {
			Type   string `json:"type"`
			Source imgSrc `json:"source"`
		}
		type textBlock struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		parts := make([]any, 0, len(r.cfg.Images)+1)
		for _, img := range r.cfg.Images {
			// img is "data:image/png;base64,..." or just raw base64
			mediaType := "image/jpeg"
			data := img
			if idx := len("data:"); len(img) > idx {
				if img[:idx] == "data:" {
					semi := 0
					for i, c := range img[idx:] {
						if c == ';' {
							semi = idx + i
							break
						}
					}
					if semi > 0 {
						mediaType = img[idx:semi]
						// skip "base64,"
						comma := semi
						for i, c := range img[semi:] {
							if c == ',' {
								comma = semi + i + 1
								break
							}
						}
						data = img[comma:]
					}
				}
			}
			parts = append(parts, imgBlock{
				Type:   "image",
				Source: imgSrc{Type: "base64", MediaType: mediaType, Data: data},
			})
		}
		parts = append(parts, textBlock{Type: "text", Text: userMsg})
		userContent, _ = json.Marshal(parts)
	} else {
		userContent, _ = json.Marshal(userMsg)
	}
	// If history ends with a "user" message (orphaned from a failed turn),
	// replace it in-memory so we don't send consecutive user messages to the LLM.
	if len(r.history) > 0 && r.history[len(r.history)-1].Role == "user" {
		r.history[len(r.history)-1] = llm.ChatMessage{Role: "user", Content: userContent}
	} else {
		r.history = append(r.history, llm.ChatMessage{Role: "user", Content: userContent})
	}

	// Persist user message to session (server-side history)
	if r.cfg.SessionID != "" && r.cfg.Session != nil {
		_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "user", userContent)
	}

	// 2. Build system prompt once, split into Stable Prefix (cacheable across
	//    turns) + Dynamic Suffix (volatile per-turn metadata).
	var systemStable, systemDynamic string
	if r.cfg.PublicMode {
		systemStable, _ = BuildPublicSystemPrompt(r.cfg.WorkspaceDir)
		if r.cfg.ExtraContext != "" {
			systemDynamic = r.cfg.ExtraContext
		}
	} else {
		var dynParts []string
		var dynBase string
		systemStable, dynBase, _ = BuildSystemPromptSections(r.cfg.WorkspaceDir)
		if dynBase != "" {
			dynParts = append(dynParts, dynBase)
		}
		if r.cfg.CapabilitiesContext != "" {
			dynParts = append(dynParts, r.cfg.CapabilitiesContext)
		}
		if r.cfg.CurrentSessionContext != "" {
			dynParts = append(dynParts, r.cfg.CurrentSessionContext)
		}
		if r.cfg.ProjectContext != "" {
			dynParts = append(dynParts, r.cfg.ProjectContext)
		}
		if r.cfg.ExtraContext != "" {
			dynParts = append(dynParts, "---\n"+r.cfg.ExtraContext)
		}
		if budgetWarn != "" {
			dynParts = append(dynParts, budgetWarn)
		}
		if len(r.cfg.AgentEnv) > 0 {
			keys := make([]string, 0, len(r.cfg.AgentEnv))
			for k := range r.cfg.AgentEnv {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			dynParts = append(dynParts, "## 可用环境变量\n"+
				"以下环境变量已配置，exec 工具运行时自动可用（无需手动导出）：\n"+
				"- "+strings.Join(keys, "\n- "))
		}
		toolsFlag := "on"
		if !r.cfg.SupportsTools {
			toolsFlag = "off(model not supported)"
		}
		hostname, _ := os.Hostname()
		runtimeParts := []string{
			"agent=" + r.cfg.AgentID,
			"host=" + hostname,
			"model=" + r.cfg.Model,
			"workspace=" + r.cfg.WorkspaceDir,
			"tools=" + toolsFlag,
		}
		if r.cfg.ParentSessionID != "" {
			runtimeParts = append(runtimeParts, "subagent=true")
		}
		dynParts = append(dynParts, "Runtime: "+strings.Join(runtimeParts, " | "))
		if r.cfg.ParentSessionID != "" {
			dynParts = append(dynParts, "## 任务汇报\n你正在作为子成员执行上级委派的任务。请在完成重要步骤时调用 report_to_parent 工具汇报进展（20-100字，附上进度百分比）。任务全部完成时 status=done, progress=100。")
		}
		systemDynamic = strings.Join(dynParts, "\n\n")
	}
	systemPrompt := systemStable
	if systemDynamic != "" {
		if systemPrompt != "" {
			systemPrompt += "\n\n" + systemDynamic
		} else {
			systemPrompt = systemDynamic
		}
	}

	reasoningEffort := inferReasoningEffort(r.cfg.ReasoningEffort, userMsg)

	// 3. Agentic loop — call LLM, handle tools, repeat
	const maxIter = 30
	planningContinuations := 0 // track how many auto-continuations we've injected
	usedFallback := false
	emitCancelled := func(partialText string) {
		if r.cfg.SessionID != "" && r.cfg.Session != nil && strings.TrimSpace(partialText) != "" {
			partialContent := buildAssistantContent(partialText, nil)
			_ = r.cfg.Session.AppendMessageWithTools(r.cfg.SessionID, "assistant", partialContent, allToolCallRecords)
		}
		rec.finish(run.StatusCancelled, r.cfg.Model, totalInputToks, totalOutputToks, totalCacheReadToks, totalCacheWriteToks, "cancelled by user")
		runFinished = true
		tokenEstimate := 0
		if r.cfg.Session != nil {
			tokenEstimate = r.cfg.Session.EstimateTokens(r.cfg.SessionID)
		}
		out <- RunEvent{
			Type:             "cancelled",
			Text:             "已停止生成",
			RunID:            rec.id(),
			SessionID:        r.cfg.SessionID,
			TokenEstimate:    tokenEstimate,
			InputTokens:      totalInputToks,
			OutputTokens:     totalOutputToks,
			CacheReadTokens:  totalCacheReadToks,
			CacheWriteTokens: totalCacheWriteToks,
		}
	}
	tryFailover := func(cause error) bool {
		if usedFallback || r.cfg.FallbackLLM == nil || r.cfg.FallbackModel == "" {
			return false
		}
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(cause, context.Canceled) {
			return false
		}
		oldModel := r.cfg.Model
		usedFallback = true
		r.cfg.LLM = r.cfg.FallbackLLM
		r.cfg.Model = r.cfg.FallbackModel
		r.cfg.APIKey = r.cfg.FallbackAPIKey
		r.cfg.Provider = r.cfg.FallbackProvider
		if r.cfg.FallbackSupportsTools != nil {
			r.cfg.SupportsTools = *r.cfg.FallbackSupportsTools
		}
		fsID := rec.startStep("failover", r.cfg.Model, fmt.Sprintf("from=%s cause=%v", oldModel, cause))
		rec.finishStep(fsID, "succeeded", "switched to "+r.cfg.Model, 0, 0, 0, "")
		log.Printf("[runner] failover agent=%s from=%s to=%s err=%v", r.cfg.AgentID, oldModel, r.cfg.Model, cause)
		out <- RunEvent{
			Type: "failover",
			Text: fmt.Sprintf("主模型（%s）暂不可用，已自动切换至备用模型（%s）继续执行。", oldModel, r.cfg.Model),
		}
		return true
	}

	for i := 0; i < maxIter; i++ {
		if errors.Is(ctx.Err(), context.Canceled) {
			emitCancelled("")
			return nil
		}
		// Sanitize history before each API call to catch any orphaned tool_use/tool_result
		// blocks that may have accumulated from previous runs, interruptions, or continuation injections.
		r.history = sanitizeHistory(r.history)

		var toolDefs []llm.ToolDef
		if r.cfg.SupportsTools {
			toolDefs = r.cfg.Tools.Definitions()
		}
		req := &llm.ChatRequest{
			Model:           r.cfg.Model,
			APIKey:          r.cfg.APIKey,
			System:          systemPrompt,
			SystemStable:    systemStable,
			SystemDynamic:   systemDynamic,
			CacheRetention:  "short",
			ReasoningEffort: reasoningEffort,
			Messages:        r.history,
			Tools:           toolDefs,
		}

		modelStepID := rec.startStep("model", r.cfg.Model, fmt.Sprintf("iter=%d messages=%d tools=%d", i+1, len(r.history), len(toolDefs)))
		events, err := r.cfg.LLM.Stream(ctx, req)
		if err != nil {
			rec.finishStep(modelStepID, "failed", "", 0, 0, 0, err.Error())
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
				emitCancelled("")
				return nil
			}
			if tryFailover(err) {
				i--
				continue
			}
			return fmt.Errorf("llm stream: %w", err)
		}

		var (
			assistantText      string
			toolCalls          []llm.ToolCall
			stopReason         string
			turnInputToks      int
			turnOutputToks     int
			turnCacheReadToks  int
			turnCacheWriteToks int
			streamErr          error
		)

		for ev := range events {
			switch ev.Type {
			case llm.EventThinkingDelta:
				out <- RunEvent{Type: "thinking_delta", Text: ev.Text}
			case llm.EventTextDelta:
				assistantText += ev.Text
				out <- RunEvent{Type: "text_delta", Text: ev.Text}
			case llm.EventToolCall:
				if ev.ToolCall != nil {
					toolCalls = append(toolCalls, *ev.ToolCall)
					out <- RunEvent{Type: "tool_call", ToolCall: ev.ToolCall}
				}
			case llm.EventUsage:
				if ev.Usage != nil {
					turnInputToks += ev.Usage.InputTokens
					turnOutputToks += ev.Usage.OutputTokens
					turnCacheReadToks += ev.Usage.CacheReadTokens
					turnCacheWriteToks += ev.Usage.CacheWriteTokens
					if turnInputToks > 0 || turnOutputToks > 0 || turnCacheReadToks > 0 {
						out <- RunEvent{
							Type:             "usage",
							InputTokens:      turnInputToks,
							OutputTokens:     turnOutputToks,
							CacheReadTokens:  turnCacheReadToks,
							CacheWriteTokens: turnCacheWriteToks,
						}
					}
				}
			case llm.EventStop:
				stopReason = ev.StopReason
			case llm.EventError:
				streamErr = ev.Err
			}
		}
		if streamErr != nil {
			totalInputToks += turnInputToks
			totalOutputToks += turnOutputToks
			totalCacheReadToks += turnCacheReadToks
			totalCacheWriteToks += turnCacheWriteToks
			rec.finishStep(modelStepID, "failed", assistantText, turnInputToks, turnOutputToks, turnCacheReadToks, streamErr.Error())
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(streamErr, context.Canceled) {
				emitCancelled(assistantText)
				return nil
			}
			if strings.TrimSpace(assistantText) == "" && len(toolCalls) == 0 && tryFailover(streamErr) {
				i--
				continue
			}
			return streamErr
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			totalInputToks += turnInputToks
			totalOutputToks += turnOutputToks
			totalCacheReadToks += turnCacheReadToks
			totalCacheWriteToks += turnCacheWriteToks
			rec.finishStep(modelStepID, "failed", assistantText, turnInputToks, turnOutputToks, turnCacheReadToks, "cancelled by user")
			emitCancelled(assistantText)
			return nil
		}
		// Accumulate total tokens and record usage after each LLM turn
		totalInputToks += turnInputToks
		totalOutputToks += turnOutputToks
		totalCacheReadToks += turnCacheReadToks
		totalCacheWriteToks += turnCacheWriteToks
		modelOutPreview := assistantText
		if strings.TrimSpace(modelOutPreview) == "" && len(toolCalls) > 0 {
			names := make([]string, 0, len(toolCalls))
			for _, tc := range toolCalls {
				names = append(names, tc.Name)
			}
			modelOutPreview = "tool_calls: " + strings.Join(names, ", ")
		}
		rec.finishStep(modelStepID, "succeeded", modelOutPreview, turnInputToks, turnOutputToks, turnCacheReadToks, "")
		rec.saveCheckpoint(map[string]any{
			"iteration":  i + 1,
			"phase":      "post_model",
			"stopReason": stopReason,
			"toolCalls":  len(toolCalls),
			"historyLen": len(r.history) + 1,
		})
		if r.cfg.UsageRecorder != nil && (turnInputToks+turnOutputToks+turnCacheReadToks) > 0 {
			r.cfg.UsageRecorder(turnInputToks+turnCacheReadToks, turnOutputToks, r.cfg.Provider, r.cfg.Model, r.cfg.AgentID, r.cfg.SessionID)
		}

		// 3. Append assistant turn to history
		assistantContent := buildAssistantContent(assistantText, toolCalls)
		r.history = append(r.history, llm.ChatMessage{
			Role:    "assistant",
			Content: assistantContent,
		})

		// 4. Decide whether to continue or finish.
		//
		// max_tokens: model hit output limit mid-response — inject a continuation.
		// end_turn + planning colon: AI said "I'll do X:" but stopped — push it to execute.
		// end_turn (or no tool calls otherwise): genuinely done.
		if stopReason == "max_tokens" && len(toolCalls) == 0 && strings.TrimSpace(assistantText) != "" {
			// Auto-continue: model ran out of tokens while generating text.
			// Persist the partial assistant text so session stays in sync with in-memory history.
			if r.cfg.SessionID != "" && r.cfg.Session != nil {
				_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "assistant", assistantContent)
			}
			contMsg := json.RawMessage(`[{"type":"text","text":"继续，从你刚才中断的地方继续，不要重复已有内容。"}]`)
			r.history = append(r.history, llm.ChatMessage{Role: "user", Content: contMsg})
			if r.cfg.SessionID != "" && r.cfg.Session != nil {
				_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "user", contMsg)
			}
			out <- RunEvent{Type: "text_delta", Text: "\n\n*(自动续写)*\n\n"}
			assistantText = ""
			continue
		}
		if stopReason == "end_turn" && len(toolCalls) == 0 && planningContinuations < 2 {
			t := strings.TrimSpace(assistantText)
			// Detect planning-only responses: ends with "：" ":" or similar unfinished markers
			if strings.HasSuffix(t, "：") || strings.HasSuffix(t, ":") ||
				strings.HasSuffix(t, "如下") || strings.HasSuffix(t, "如下：") ||
				strings.HasSuffix(t, "开始生成：") || strings.HasSuffix(t, "开始执行：") ||
				strings.HasSuffix(t, "执行：") || strings.HasSuffix(t, "生成：") {
				planningContinuations++
				// Persist assistant planning msg + continuation user msg so session stays in sync
				if r.cfg.SessionID != "" && r.cfg.Session != nil {
					safeContent := stripToolUseBlocks(assistantContent)
					if safeContent == nil {
						safeContent = assistantContent
					}
					_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "assistant", safeContent)
				}
				contMsg := json.RawMessage(`[{"type":"text","text":"继续，立即调用工具执行，不要只描述计划。"}]`)
				r.history = append(r.history, llm.ChatMessage{Role: "user", Content: contMsg})
				if r.cfg.SessionID != "" && r.cfg.Session != nil {
					_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "user", contMsg)
				}
				out <- RunEvent{Type: "text_delta", Text: "\n"}
				assistantText = ""
				continue
			}
		}
		if stopReason == "end_turn" || len(toolCalls) == 0 {
			// Only persist if we have actual content (avoid saving null/empty assistant turns
			// that would corrupt the session history and cause Anthropic 400 errors later).
			if r.cfg.SessionID != "" && r.cfg.Session != nil && strings.TrimSpace(assistantText) != "" {
				// Final assistant turn: save TEXT ONLY (no tool_use). Attach accumulated
				// tool call display records so the UI can reconstruct the tool timeline.
				safeContent := stripToolUseBlocks(assistantContent)
				if safeContent == nil {
					safeContent = assistantContent
				}
				var records []session.ToolCallRecord
				if len(allToolCallRecords) > 0 {
					records = allToolCallRecords
				}
				_ = r.cfg.Session.AppendMessageWithTools(r.cfg.SessionID, "assistant", safeContent, records)
			}
			tokenEstimate := 0
			if r.cfg.Session != nil {
				tokenEstimate = r.cfg.Session.EstimateTokens(r.cfg.SessionID)
			}
			rec.finish(run.StatusSucceeded, r.cfg.Model, totalInputToks, totalOutputToks, totalCacheReadToks, totalCacheWriteToks, "")
			runFinished = true
			out <- RunEvent{
				Type:             "done",
				RunID:            rec.id(),
				SessionID:        r.cfg.SessionID,
				TokenEstimate:    tokenEstimate,
				InputTokens:      totalInputToks,
				OutputTokens:     totalOutputToks,
				CacheReadTokens:  totalCacheReadToks,
				CacheWriteTokens: totalCacheWriteToks,
			}
			// P0.6: Compaction trigger moved to the START of the next turn
			// (see maybeCompactSync at top of run()). This gives us clean
			// start/end events streamed within a single RunEvent session.
			//
			// 26.4.23v3: Async auto-retitle — fire-and-forget. Will only
			// actually call the LLM at milestone message counts (4/12/30/80).
			// TitleOverridden=true (user manual rename) is always respected.
			if r.cfg.SessionID != "" && r.cfg.Session != nil {
				session.MaybeAutoRetitle(r.cfg.Session, r.cfg.SessionID, r.makeSimpleLLMCaller())
			}
			return nil
		}

		// 5. Execute tools and append results
		toolResults, toolRecords := r.executeTools(ctx, toolCalls, out, rec)
		allToolCallRecords = append(allToolCallRecords, toolRecords...)
		toolResultContent, _ := json.Marshal(toolResults)
		r.history = append(r.history, llm.ChatMessage{
			Role:    "user",
			Content: toolResultContent,
		})
		rec.saveCheckpoint(map[string]any{
			"iteration":     i + 1,
			"phase":         "post_tools",
			"toolsExecuted": len(toolCalls),
			"historyLen":    len(r.history),
		})

		// Persist intermediate tool turns to session history so the LLM gets full context
		// on the next request. Save both sides of the tool exchange:
		//   assistant: content array with tool_use block(s) (+ optional text prefix)
		//   user:      content array with tool_result block(s)
		// This preserves the tool call / result pairs that the Anthropic API requires.
		if r.cfg.SessionID != "" && r.cfg.Session != nil {
			_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "assistant", assistantContent)
			_ = r.cfg.Session.AppendMessage(r.cfg.SessionID, "user", toolResultContent)
		}
	}

	return fmt.Errorf("exceeded max iterations (%d)", maxIter)
}

// executeTools runs all tool calls in parallel and returns results + display records.
// Results are returned in the original call order (required by Anthropic API).
func (r *Runner) executeTools(ctx context.Context, calls []llm.ToolCall, out chan<- RunEvent, rec *runRecorder) ([]map[string]any, []session.ToolCallRecord) {
	type slot struct {
		result string
		record session.ToolCallRecord
	}
	slots := make([]slot, len(calls))
	var wg sync.WaitGroup
	for i, tc := range calls {
		wg.Add(1)
		go func(i int, tc llm.ToolCall) {
			defer wg.Done()
			stepID := rec.startStep("tool", tc.Name, string(tc.Input))
			start := time.Now()
			result, err := r.cfg.Tools.Execute(ctx, tc.Name, tc.Input)
			dur := time.Since(start)
			origErr := err
			if err != nil {
				// Combine any partial output with the error so the LLM
				// sees both the failure reason AND any command output.
				if result != "" {
					result = fmt.Sprintf("ERROR: %v\n\nOutput:\n%s", err, result)
				} else {
					result = fmt.Sprintf("ERROR: %v", err)
				}
			}
			stepStatus := "succeeded"
			stepErr := ""
			if origErr != nil {
				stepStatus = "failed"
				stepErr = origErr.Error()
			}
			rec.finishStep(stepID, stepStatus, result, 0, 0, 0, stepErr)
			inputStr := string(tc.Input)
			if len(inputStr) > 500 {
				inputStr = inputStr[:500] + "…"
			}
			resultStr := result
			if len(resultStr) > 500 {
				resultStr = resultStr[:500] + "…"
			}
			slots[i] = slot{
				result: result,
				record: session.ToolCallRecord{ID: tc.ID, Name: tc.Name, Input: inputStr, Result: resultStr},
			}
			// F-03 (26.5.12v1): persist FULL input/result to audit log.
			if r.cfg.ToolAudit != nil {
				errStr := ""
				if origErr != nil {
					errStr = origErr.Error()
				}
				if auditErr := r.cfg.ToolAudit.Append(toolaudit.Entry{
					AgentID:    r.cfg.AgentID,
					SessionID:  r.cfg.SessionID,
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Input:      tc.Input,
					Result:     result,
					DurationMs: int(dur.Milliseconds()),
					Error:      errStr,
				}); auditErr != nil {
					log.Printf("[toolaudit] append failed agent=%s session=%s call=%s: %v",
						r.cfg.AgentID, r.cfg.SessionID, tc.ID, auditErr)
				}
			}
		}(i, tc)
	}
	wg.Wait()

	results := make([]map[string]any, len(calls))
	records := make([]session.ToolCallRecord, len(calls))
	for i, s := range slots {
		results[i] = map[string]any{
			"type":        "tool_result",
			"tool_use_id": calls[i].ID,
			"content":     s.result,
		}
		records[i] = s.record
		out <- RunEvent{Type: "tool_result", Text: s.result, ToolCallID: calls[i].ID}
	}
	return results, records
}

// makeSimpleLLMCaller returns a function suitable for compaction summarization.
// It calls the LLM non-streamingly and returns the full response text.
func (r *Runner) makeSimpleLLMCaller() func(ctx context.Context, system, userMsg string) (string, error) {
	return func(ctx context.Context, system, userMsg string) (string, error) {
		userContent, _ := json.Marshal(userMsg)
		req := &llm.ChatRequest{
			Model:  r.cfg.Model,
			APIKey: r.cfg.APIKey,
			System: system,
			Messages: []llm.ChatMessage{
				{Role: "user", Content: userContent},
			},
		}
		events, err := r.cfg.LLM.Stream(ctx, req)
		if err != nil {
			return "", err
		}
		var text string
		for ev := range events {
			if ev.Type == llm.EventTextDelta {
				text += ev.Text
			}
			if ev.Type == llm.EventError {
				return text, ev.Err
			}
		}
		return text, nil
	}
}

// buildAssistantContent constructs the assistant message content array.
// Guarantees at least one valid block (Anthropic rejects empty arrays and
// empty text blocks).
//
// IMPORTANT: tool_use blocks use a typed struct rather than map[string]any to
// avoid the json.RawMessage("") empty-bytes bug: when input is an empty
// json.RawMessage, json.Marshal of a map with that value produces malformed
// JSON (empty bytes as a value), returns an error, and silently yields nil —
// which causes the tool_use block to disappear, making the subsequent
// tool_result orphaned ("unexpected tool_use_id" Anthropic 400).
func buildAssistantContent(text string, toolCalls []llm.ToolCall) json.RawMessage {
	type textBlock struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type toolUseBlock struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}

	parts := make([]any, 0, 1+len(toolCalls))
	if strings.TrimSpace(text) != "" {
		parts = append(parts, textBlock{Type: "text", Text: text})
	}
	for _, tc := range toolCalls {
		input := tc.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		parts = append(parts, toolUseBlock{
			Type:  "tool_use",
			ID:    tc.ID,
			Name:  tc.Name,
			Input: input,
		})
	}
	// Guard: Anthropic rejects empty content arrays and empty/whitespace text blocks
	if len(parts) == 0 {
		parts = append(parts, textBlock{Type: "text", Text: "."})
	}
	data, err := json.Marshal(parts)
	if err != nil {
		// Fallback: drop tool_use blocks, keep only text
		fallback := []textBlock{{Type: "text", Text: text}}
		if strings.TrimSpace(text) == "" {
			fallback[0].Text = "."
		}
		data, _ = json.Marshal(fallback)
	}
	return data
}

// maybeCompactSync runs compaction synchronously BEFORE the current turn if
// the session has crossed CompactionThreshold. Emits compaction_start /
// compaction_end events so the user sees "压缩历史上下文中…" instead of an
// unexplained long pause.
//
// If compaction fails, the error is logged and the turn continues with the
// uncompacted history — we don't want a compaction blip to break the user's
// actual request.
func inferReasoningEffort(explicit, userMsg string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	if strings.Contains(userMsg, "#深思考") {
		return "high"
	}
	if strings.Contains(userMsg, "#简答") || strings.Contains(userMsg, "#急") {
		return "low"
	}
	return ""
}

func (r *Runner) maybeCompactSync(ctx context.Context, out chan<- RunEvent, rec *runRecorder) {
	if r.cfg.Session == nil || r.cfg.SessionID == "" {
		return
	}
	tokensBefore := r.cfg.Session.EstimateTokens(r.cfg.SessionID)
	threshold := llm.LookupModel(r.cfg.Model).CompactionThreshold()
	if threshold <= 0 {
		threshold = session.CompactionThreshold
	}
	if tokensBefore < threshold {
		return
	}

	stepID := rec.startStep("compaction", "session.compact", fmt.Sprintf("tokens_before=%d", tokensBefore))

	// Emit start event so the UI can show a spinner / banner.
	select {
	case out <- RunEvent{
		Type:                   "compaction_start",
		CompactionTokensBefore: tokensBefore,
	}:
	case <-ctx.Done():
		rec.finishStep(stepID, "failed", "", 0, 0, 0, ctx.Err().Error())
		return
	}

	// Run compaction synchronously with a generous timeout.
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	err := session.Compact(cctx, r.cfg.Session, r.cfg.SessionID, r.makeSimpleLLMCaller(), r.cfg.WorkspaceDir)

	tokensAfter := r.cfg.Session.EstimateTokens(r.cfg.SessionID)
	endEv := RunEvent{
		Type:                   "compaction_end",
		CompactionTokensBefore: tokensBefore,
		CompactionTokensAfter:  tokensAfter,
	}
	if err != nil {
		// Surface error but don't abort turn; uncompacted history still usable.
		endEv.Text = err.Error()
		rec.finishStep(stepID, "failed", fmt.Sprintf("tokens_after=%d", tokensAfter), 0, 0, 0, err.Error())
	} else {
		rec.finishStep(stepID, "succeeded", fmt.Sprintf("tokens_after=%d", tokensAfter), 0, 0, 0, "")
	}
	select {
	case out <- endEv:
	case <-ctx.Done():
		return
	}

	// Reload history now that the session JSONL has a CompactionEntry + summary.
	// Without this, the current turn still uses the pre-compaction r.history.
	if msgs, summary, rerr := r.cfg.Session.ReadHistory(r.cfg.SessionID); rerr == nil {
		r.history = r.history[:0]
		if summary != "" {
			summaryJSON, _ := json.Marshal("[Previous conversation summary]\n" + summary)
			r.history = append(r.history, llm.ChatMessage{Role: "user", Content: summaryJSON})
			ackJSON, _ := json.Marshal("Understood. I have the context from the previous conversation.")
			r.history = append(r.history, llm.ChatMessage{Role: "assistant", Content: ackJSON})
		}
		for _, m := range msgs {
			r.history = append(r.history, llm.ChatMessage{Role: m.Role, Content: m.Content})
		}
		r.history = sanitizeHistory(r.history)
	}
}
