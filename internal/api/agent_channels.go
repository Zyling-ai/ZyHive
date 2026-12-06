// Per-agent channel configuration handlers.
// Each AI member manages its own messaging channels (e.g. its own Telegram Bot Token).
// Routes: GET/PUT /api/agents/:id/channels
package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/channel"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/gin-gonic/gin"
)

type agentChannelHandler struct {
	manager    *agent.Manager
	runnerFunc channel.RunnerFunc
	botCtrl    BotControl // start/stop Telegram bots dynamically
}

// GetChannels GET /api/agents/:id/channels
func (h *agentChannelHandler) GetChannels(c *gin.Context) {
	ag, ok := h.manager.Get(c.Param("id"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	channels := ag.Channels
	if channels == nil {
		channels = []config.ChannelEntry{}
	}
	// Mask secrets
	result := make([]config.ChannelEntry, len(channels))
	copy(result, channels)
	for i := range result {
		mc := make(map[string]string)
		for k, v := range result[i].Config {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "token") || strings.Contains(lk, "key") || strings.Contains(lk, "secret") || strings.Contains(lk, "aes") {
				mc[k] = maskKey(v)
			} else {
				mc[k] = v
			}
		}
		result[i].Config = mc
	}
	// Enrich with approved user display info (username/firstName for whitelist entries)
	// UserInfo uses interface{} for ID to support both int64 (Telegram) and string (Feishu).
	type UserInfo struct {
		ID        interface{} `json:"id"`
		Username  string      `json:"username,omitempty"`
		FirstName string      `json:"firstName,omitempty"`
	}
	type RichChannel struct {
		config.ChannelEntry
		AllowedFromUsers []UserInfo `json:"allowedFromUsers,omitempty"`
	}
	rich := make([]RichChannel, len(result))
	pd := pendingDir(ag)
	for i, ch := range result {
		rc := RichChannel{ChannelEntry: ch}
		if ch.Config["allowedFrom"] != "" {
			switch ch.Type {
			case "telegram":
				as := channel.NewApprovedStore(pd, ch.ID)
				for _, idStr := range strings.Split(ch.Config["allowedFrom"], ",") {
					idStr = strings.TrimSpace(idStr)
					if idStr == "" {
						continue
					}
					id, err := strconv.ParseInt(idStr, 10, 64)
					if err != nil {
						continue
					}
					ui := UserInfo{ID: id}
					if u := as.Get(id); u != nil {
						ui.Username = u.Username
						ui.FirstName = u.FirstName
					}
					rc.AllowedFromUsers = append(rc.AllowedFromUsers, ui)
				}
			case "feishu", "wecom", "dingtalk":
				as := channel.NewApprovedStoreStr(pd, ch.ID)
				for _, idStr := range strings.Split(ch.Config["allowedFrom"], ",") {
					idStr = strings.TrimSpace(idStr)
					if idStr == "" {
						continue
					}
					ui := UserInfo{ID: idStr}
					if u := as.Get(idStr); u != nil {
						ui.FirstName = u.FirstName
					}
					rc.AllowedFromUsers = append(rc.AllowedFromUsers, ui)
				}
			}
		}
		rich[i] = rc
	}
	c.JSON(http.StatusOK, rich)
}

// SetChannels PUT /api/agents/:id/channels
// Accepts the full list; saves to agent's config.json.
func (h *agentChannelHandler) SetChannels(c *gin.Context) {
	agentID := c.Param("id")
	ag, ok := h.manager.Get(agentID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	var incoming []config.ChannelEntry
	if err := c.ShouldBindJSON(&incoming); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Preserve existing secrets: if the frontend sent a masked value, keep the real one
	existing := ag.Channels
	for i := range incoming {
		ch := &incoming[i]
		if ch.Config == nil {
			ch.Config = map[string]string{}
		}
		// Find matching existing channel by ID to restore masked keys
		for _, ex := range existing {
			if ex.ID == ch.ID {
				for k, v := range ch.Config {
					if ismasked(v) {
						if real, ok := ex.Config[k]; ok {
							ch.Config[k] = real
						}
					}
				}
				break
			}
		}
		// Auto-assign ID if empty
		if ch.ID == "" {
			ch.ID = ch.Type + "-" + agentID + "-" + timeStampShort()
		}
		if ch.Status == "" {
			ch.Status = "untested"
		}
	}

	// ── Uniqueness check: a Telegram bot token can only belong to one agent ──
	for _, ch := range incoming {
		if ch.Type != "telegram" {
			continue
		}
		token := ch.Config["botToken"]
		if token == "" || ismasked(token) {
			continue
		}
		if owner, ownerCh := h.manager.FindAgentByBotToken(token, agentID); owner != nil {
			c.JSON(http.StatusConflict, gin.H{
				"error": fmt.Sprintf(
					"Bot Token 已被成员「%s」的渠道「%s」使用，每个 Bot 只能绑定一个 AI 成员",
					owner.Name, ownerCh,
				),
			})
			return
		}
	}

	// Find channels that were removed and clean up their pending stores
	incomingIDs := make(map[string]bool)
	for _, ch := range incoming {
		incomingIDs[ch.ID] = true
	}
	pendingStoresDir := pendingDir(ag)
	for _, ex := range existing {
		if !incomingIDs[ex.ID] {
			channel.RemoveChannelStores(pendingStoresDir, ex.ID)
		}
	}

	if err := h.manager.UpdateChannels(agentID, incoming); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// ── Hot-sync bots: start new/changed channels, stop removed/disabled ones ──
	if h.botCtrl.Start != nil {
		incomingMap := make(map[string]config.ChannelEntry)
		for _, ch := range incoming {
			incomingMap[ch.ID] = ch
		}
		existingMap := make(map[string]config.ChannelEntry)
		for _, ch := range existing {
			existingMap[ch.ID] = ch
		}
		// Stop removed or disabled channels
		for _, ex := range existing {
			if ex.Type != "telegram" {
				continue
			}
			inc, still := incomingMap[ex.ID]
			if !still || !inc.Enabled {
				h.botCtrl.Stop(agentID, ex.ID)
			}
		}
		// Start new or token-changed channels
		for _, ch := range incoming {
			if ch.Type != "telegram" || !ch.Enabled || ch.Config["botToken"] == "" || ismasked(ch.Config["botToken"]) {
				continue
			}
			ex, existed := existingMap[ch.ID]
			tokenChanged := !existed || ex.Config["botToken"] != ch.Config["botToken"]
			if !existed || tokenChanged {
				h.botCtrl.Start(agentID, ch.ID, ch.Config["botToken"])
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"ok": true, "count": len(incoming)})
}

// TestChannel POST /api/agents/:id/channels/:chId/test
// For Telegram: calls getMe to verify the bot token.
func (h *agentChannelHandler) TestChannel(c *gin.Context) {
	agentID := c.Param("id")
	chID := c.Param("chId")

	ag, ok := h.manager.Get(agentID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	var ch *config.ChannelEntry
	for i := range ag.Channels {
		if ag.Channels[i].ID == chID {
			ch = &ag.Channels[i]
			break
		}
	}
	if ch == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}

	switch ch.Type {
	case "telegram":
		token := ch.Config["botToken"]
		if token == "" || ismasked(token) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "botToken is required"})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		botName, err := channel.TestTelegramBot(ctx, token)
		if err != nil {
			ch.Status = "error"
			_ = h.manager.UpdateChannels(agentID, ag.Channels)
			c.JSON(http.StatusOK, gin.H{"valid": false, "error": err.Error()})
			return
		}
		ch.Status = "ok"
		if botName != "" {
			ch.Config["botName"] = botName
		}
		_ = h.manager.UpdateChannels(agentID, ag.Channels)
		c.JSON(http.StatusOK, gin.H{"valid": true, "botName": botName})

	case "wecom":
		ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		defer cancel()
		if err := channel.TestWeComCredentials(ctx, ch.Config); err != nil {
			ch.Status = "error"
			_ = h.manager.UpdateChannels(agentID, ag.Channels)
			c.JSON(http.StatusOK, gin.H{"valid": false, "error": err.Error()})
			return
		}
		ch.Status = "ok"
		_ = h.manager.UpdateChannels(agentID, ag.Channels)
		c.JSON(http.StatusOK, gin.H{"valid": true, "botName": "企业微信应用已连通"})

	case "dingtalk":
		if err := channel.ValidateDingTalkConfig(ch.Config); err != nil {
			ch.Status = "error"
			_ = h.manager.UpdateChannels(agentID, ag.Channels)
			c.JSON(http.StatusOK, gin.H{"valid": false, "error": err.Error()})
			return
		}
		ch.Status = "ok"
		_ = h.manager.UpdateChannels(agentID, ag.Channels)
		c.JSON(http.StatusOK, gin.H{"valid": true, "botName": "钉钉回调签名配置有效"})

	default:
		// Generic: just mark ok
		ch.Status = "ok"
		_ = h.manager.UpdateChannels(agentID, ag.Channels)
		c.JSON(http.StatusOK, gin.H{"valid": true})
	}
}

// CheckToken POST /api/agents/:id/channels/check-token
// Validates a bot token (Telegram getMe) AND checks for duplicates across all agents.
// Used for real-time inline feedback in the dialog before saving.
// Body: { "token": "..." }
func (h *agentChannelHandler) CheckToken(c *gin.Context) {
	agentID := c.Param("id")

	var body struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token required"})
		return
	}

	// 1. Duplicate check (exclude self)
	if owner, ownerCh := h.manager.FindAgentByBotToken(body.Token, agentID); owner != nil {
		c.JSON(http.StatusOK, gin.H{
			"valid":     false,
			"duplicate": true,
			"usedBy":    owner.Name,
			"usedByCh":  ownerCh,
			"error":     fmt.Sprintf("已被成员「%s」的渠道「%s」使用", owner.Name, ownerCh),
		})
		return
	}

	// 2. Validate with Telegram
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	botName, err := channel.TestTelegramBot(ctx, body.Token)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"valid": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"valid": true, "botName": botName})
}

func timeStampShort() string {
	return strings.ToLower(strings.ReplaceAll(
		time.Now().Format("0102150405"),
		":", "",
	))
}

// ── Pending users (users who messaged bot but not yet in allowlist) ────────

// pendingDir returns the channels-pending directory for an agent.
func pendingDir(ag *agent.Agent) string {
	// WorkspaceDir = {agentsDir}/{agentId}/workspace → parent = {agentsDir}/{agentId}
	return filepath.Join(filepath.Dir(ag.WorkspaceDir), "channels-pending")
}

// ListPending GET /api/agents/:id/channels/:chId/pending
func (h *agentChannelHandler) ListPending(c *gin.Context) {
	agentID := c.Param("id")
	chID := c.Param("chId")
	ag, ok := h.manager.Get(agentID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	// Detect channel type
	chType := ""
	for _, ch := range ag.Channels {
		if ch.ID == chID {
			chType = ch.Type
			break
		}
	}
	if chType == "feishu" || chType == "wecom" || chType == "dingtalk" {
		ps := channel.NewPendingStoreStr(pendingDir(ag), chID)
		c.JSON(http.StatusOK, ps.List())
		return
	}
	ps := channel.NewPendingStore(pendingDir(ag), chID)
	c.JSON(http.StatusOK, ps.List())
}

// AllowPending POST /api/agents/:id/channels/:chId/pending/:userId/allow
// Adds the user to the channel's allowedFrom list and removes from pending.
func (h *agentChannelHandler) AllowPending(c *gin.Context) {
	agentID := c.Param("id")
	chID := c.Param("chId")
	userIDStr := c.Param("userId")

	ag, ok := h.manager.Get(agentID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	// Find the channel
	chIdx := -1
	for i, ch := range ag.Channels {
		if ch.ID == chID {
			chIdx = i
			break
		}
	}
	if chIdx < 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}

	ch := &ag.Channels[chIdx]
	if ch.Config == nil {
		ch.Config = map[string]string{}
	}

	// String-ID enterprise channels: Feishu open_id, WeCom UserID, DingTalk staffId
	if ch.Type == "feishu" || ch.Type == "wecom" || ch.Type == "dingtalk" {
		existing := ch.Config["allowedFrom"]
		ids := parseIDList(existing)
		ids = appendUnique(ids, userIDStr)
		ch.Config["allowedFrom"] = strings.Join(ids, ",")

		if err := h.manager.UpdateChannels(agentID, ag.Channels); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		// Save to approved store and remove from pending
		ps := channel.NewPendingStoreStr(pendingDir(ag), chID)
		for _, pu := range ps.List() {
			if pu.ID == userIDStr {
				as := channel.NewApprovedStoreStr(pendingDir(ag), chID)
				as.Upsert(pu)
				break
			}
		}
		ps.Remove(userIDStr)

		// Notify the user via Feishu that they have been approved
		if ch.Type == "feishu" {
			go func(appID, appSecret, openID string) {
				if appID == "" || appSecret == "" || openID == "" {
					return
				}
				if err := channel.SendFeishuApprovedNotice(appID, appSecret, openID); err != nil {
					log.Printf("[api] feishu approved notice error: %v", err)
				}
			}(ch.Config["appId"], ch.Config["appSecret"], userIDStr)
		}

		c.JSON(http.StatusOK, gin.H{"ok": true, "allowedFrom": ch.Config["allowedFrom"]})
		return
	}

	// Telegram: int64 user ID
	userID, err := strconv.ParseInt(userIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
		return
	}

	// Parse existing allowedFrom, add new ID (dedup)
	existing := ch.Config["allowedFrom"]
	ids := parseIDList(existing)
	ids = appendUnique(ids, fmt.Sprintf("%d", userID))
	ch.Config["allowedFrom"] = strings.Join(ids, ",")

	// Save channels
	if err := h.manager.UpdateChannels(agentID, ag.Channels); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Save user info to approved store (so Web UI can display username)
	ps := channel.NewPendingStore(pendingDir(ag), chID)
	pendingList := ps.List()
	for _, pu := range pendingList {
		if pu.ID == userID {
			as := channel.NewApprovedStore(pendingDir(ag), chID)
			as.Upsert(pu)
			break
		}
	}
	// Remove from pending store
	ps.Remove(userID)

	// Send welcome message to the newly approved user
	if botToken := ch.Config["botToken"]; botToken != "" {
		agentName := ag.Name
		go func() {
			if err := channel.SendApprovalWelcome(botToken, userID, agentName); err != nil {
				log.Printf("[allow-pending] welcome message failed for user=%d: %v", userID, err)
			}
		}()
	}

	c.JSON(http.StatusOK, gin.H{"ok": true, "allowedFrom": ch.Config["allowedFrom"]})
}

// RemoveAllowed DELETE /api/agents/:id/channels/:chId/allowed/:userId
// Removes a user from the channel's allowedFrom whitelist.
func (h *agentChannelHandler) RemoveAllowed(c *gin.Context) {
	agentID := c.Param("id")
	chID := c.Param("chId")
	userIDStr := c.Param("userId")

	ag, ok := h.manager.Get(agentID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	// Find the channel
	chIdx := -1
	for i, ch := range ag.Channels {
		if ch.ID == chID {
			chIdx = i
			break
		}
	}
	if chIdx < 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel not found"})
		return
	}

	ch := &ag.Channels[chIdx]
	if ch.Config == nil {
		ch.Config = map[string]string{}
	}

	// String-ID enterprise channels: Feishu / WeCom / DingTalk
	if ch.Type == "feishu" || ch.Type == "wecom" || ch.Type == "dingtalk" {
		existing := ch.Config["allowedFrom"]
		ids := parseIDList(existing)
		filtered := make([]string, 0, len(ids))
		for _, id := range ids {
			if id != userIDStr {
				filtered = append(filtered, id)
			}
		}
		ch.Config["allowedFrom"] = strings.Join(filtered, ",")

		if err := h.manager.UpdateChannels(agentID, ag.Channels); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		as := channel.NewApprovedStoreStr(pendingDir(ag), chID)
		as.Remove(userIDStr)

		log.Printf("[channels] removed %s user=%s from whitelist of agent=%s channel=%s", ch.Type, userIDStr, agentID, chID)
		c.JSON(http.StatusOK, gin.H{"ok": true, "allowedFrom": ch.Config["allowedFrom"]})
		return
	}

	// Telegram: int64 user ID
	userID, err := strconv.ParseInt(userIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
		return
	}

	// Remove the user ID from allowedFrom
	existing := ch.Config["allowedFrom"]
	ids := parseIDList(existing)
	target := fmt.Sprintf("%d", userID)
	filtered := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != target {
			filtered = append(filtered, id)
		}
	}
	ch.Config["allowedFrom"] = strings.Join(filtered, ",")

	// Save channels
	if err := h.manager.UpdateChannels(agentID, ag.Channels); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Also remove from approved store (cleanup display info)
	as := channel.NewApprovedStore(pendingDir(ag), chID)
	as.Remove(userID)

	log.Printf("[channels] removed user=%d from whitelist of agent=%s channel=%s", userID, agentID, chID)
	c.JSON(http.StatusOK, gin.H{"ok": true, "allowedFrom": ch.Config["allowedFrom"]})
}

// DismissPending DELETE /api/agents/:id/channels/:chId/pending/:userId
// Removes the user from the pending list without adding to allowlist.
func (h *agentChannelHandler) DismissPending(c *gin.Context) {
	agentID := c.Param("id")
	chID := c.Param("chId")
	userIDStr := c.Param("userId")

	ag, ok := h.manager.Get(agentID)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}

	// Detect channel type
	chType := ""
	for _, ch := range ag.Channels {
		if ch.ID == chID {
			chType = ch.Type
			break
		}
	}

	if chType == "feishu" || chType == "wecom" || chType == "dingtalk" {
		ps := channel.NewPendingStoreStr(pendingDir(ag), chID)
		ps.Remove(userIDStr)
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}

	userID, err := strconv.ParseInt(userIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
		return
	}

	ps := channel.NewPendingStore(pendingDir(ag), chID)
	ps.Remove(userID)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// parseIDList splits a comma-separated ID string into a slice.
func parseIDList(s string) []string {
	if s == "" {
		return []string{}
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// appendUnique adds id to list if not already present.
func appendUnique(list []string, id string) []string {
	for _, v := range list {
		if v == id {
			return list
		}
	}
	return append(list, id)
}
