// internal/api/enterprise_channels.go — Chinese Enterprise Messaging Channels:
//   - DingTalk (钉钉) Outgoing Robot callback: POST /dingtalk/callback/:agentId/:channelId
//   - WeCom (企业微信) callback verification & messaging: GET/POST /wecom/callback/:agentId/:channelId
//   - Org-wide Channels Overview API: GET /api/channels/overview
package api

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/channel"
	"github.com/Zyling-ai/zyhive/pkg/chatlog"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/gin-gonic/gin"
)

type enterpriseChannelHandler struct {
	cfg            *config.Config
	manager        *agent.Manager
	pool           *agent.Pool
	runFn          func(ctx context.Context, agentID, message, sessionID, extraCtx string) (string, error)
	wecomClient    *channel.WeComClient
	dingtalkClient *http.Client
	nowFn          func() time.Time
}

func (h *enterpriseChannelHandler) now() time.Time {
	if h.nowFn != nil {
		return h.nowFn()
	}
	return time.Now()
}

func (h *enterpriseChannelHandler) executeTurn(ctx context.Context, agentID, message, sessionID, extraCtx string) (string, error) {
	if h.runFn != nil {
		return h.runFn(ctx, agentID, message, sessionID, extraCtx)
	}
	if h.pool == nil {
		return "", fmt.Errorf("agent pool unavailable")
	}
	ch, err := h.pool.RunStreamEvents(ctx, agentID, message, sessionID, nil, nil, extraCtx)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for ev := range ch {
		switch ev.Type {
		case "text_delta":
			sb.WriteString(ev.Text)
		case "error":
			if ev.Err != nil {
				return sb.String(), ev.Err
			}
		}
	}
	return strings.TrimSpace(sb.String()), nil
}

func (h *enterpriseChannelHandler) findAgentChannel(agentID, channelID, wantType string) (*agent.Agent, *config.ChannelEntry) {
	ag, ok := h.manager.Get(agentID)
	if !ok {
		return nil, nil
	}
	for i := range ag.Channels {
		ch := &ag.Channels[i]
		if ch.ID == channelID && ch.Type == wantType {
			return ag, ch
		}
	}
	return ag, nil
}

func isAllowedEnterpriseSender(allowedFrom, senderID string) bool {
	allowedFrom = strings.TrimSpace(allowedFrom)
	if allowedFrom == "" || allowedFrom == "*" {
		return true
	}
	for _, entry := range parseIDList(allowedFrom) {
		if entry == "*" || entry == senderID {
			return true
		}
	}
	return false
}

func sanitizeChannelSessionID(prefix, raw string) string {
	var sb strings.Builder
	sb.WriteString(prefix)
	sb.WriteByte('-')
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	res := sb.String()
	if len(res) > 96 {
		res = res[:96]
	}
	return res
}

// DingTalkCallback POST /dingtalk/callback/:agentId/:channelId
// Verified by HMAC-SHA256 `timestamp` + `sign` headers using the channel's `appSecret`.
func (h *enterpriseChannelHandler) DingTalkCallback(c *gin.Context) {
	agentID := c.Param("agentId")
	channelID := c.Param("channelId")

	ag, ch := h.findAgentChannel(agentID, channelID, "dingtalk")
	if ag == nil || ch == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "dingtalk channel not found"})
		return
	}
	if !ch.Enabled {
		c.JSON(http.StatusForbidden, gin.H{"error": "dingtalk channel is disabled"})
		return
	}

	ts := c.GetHeader("timestamp")
	sig := c.GetHeader("sign")
	if err := channel.VerifyDingTalkSignature(ts, sig, ch.Config["appSecret"], h.now()); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	var payload channel.DingTalkCallbackPayload
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid dingtalk payload"})
		return
	}

	text := strings.TrimSpace(payload.Text.Content)
	if text == "" {
		c.JSON(http.StatusOK, gin.H{"msgtype": "empty"})
		return
	}

	senderID := strings.TrimSpace(payload.SenderStaffID)
	if senderID == "" {
		senderID = strings.TrimSpace(payload.SenderID)
	}
	if !isAllowedEnterpriseSender(ch.Config["allowedFrom"], senderID) {
		ps := channel.NewPendingStoreStr(pendingDir(ag), ch.ID)
		ps.Add(senderID, payload.SenderNick)
		c.JSON(http.StatusOK, gin.H{
			"msgtype": "text",
			"text":    gin.H{"content": "您尚未在白名单中，已向管理员提交访问申请，通过后即可使用。"},
		})
		return
	}

	// Acknowledge immediately so DingTalk does not time out during multi-step tool calls.
	c.JSON(http.StatusOK, gin.H{"msgtype": "empty"})

	convID := strings.TrimSpace(payload.ConversationID)
	if convID == "" {
		convID = senderID
	}
	sessionID := sanitizeChannelSessionID("dingtalk", convID)
	webhook := strings.TrimSpace(payload.SessionWebhook)
	agName := ag.Name
	wsDir := ag.WorkspaceDir
	chID := ch.ID
	senderNick := payload.SenderNick

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()

		clMgr := chatlog.NewManager(wsDir)
		_ = clMgr.Append(chatlog.Entry{
			Ts:          time.Now().UTC().Format(time.RFC3339),
			SessionID:   sessionID,
			ChannelID:   chID,
			ChannelType: "dingtalk",
			Role:        "user",
			Sender:      senderNick,
			Content:     text,
		})

		extraCtx := fmt.Sprintf("当前消息来自钉钉（发送人：%s，工号/ID：%s）。请用简洁、适合钉钉手机端阅读的 Markdown 格式回复。", senderNick, senderID)
		reply, err := h.executeTurn(ctx, agentID, text, sessionID, extraCtx)
		if err != nil {
			log.Printf("[dingtalk] agent=%s turn error: %v", agentID, err)
			reply = "处理请求时遇到异常：" + err.Error()
		}
		if reply == "" {
			reply = "（已完成处理，无文字输出）"
		}
		_ = clMgr.Append(chatlog.Entry{
			Ts:          time.Now().UTC().Format(time.RFC3339),
			SessionID:   sessionID,
			ChannelID:   chID,
			ChannelType: "dingtalk",
			Role:        "assistant",
			Content:     reply,
		})
		if webhook != "" {
			if err := channel.SendDingTalkReply(ctx, webhook, agName, reply, h.dingtalkClient); err != nil {
				log.Printf("[dingtalk] reply failed agent=%s: %v", agentID, err)
			}
		}
	}()
}

// WeComVerify GET /wecom/callback/:agentId/:channelId
// Handles WeCom's callback URL ownership verification challenge (`echostr`).
func (h *enterpriseChannelHandler) WeComVerify(c *gin.Context) {
	agentID := c.Param("agentId")
	channelID := c.Param("channelId")

	ag, ch := h.findAgentChannel(agentID, channelID, "wecom")
	if ag == nil || ch == nil {
		c.String(http.StatusNotFound, "wecom channel not found")
		return
	}

	msgSig := c.Query("msg_signature")
	timestamp := c.Query("timestamp")
	nonce := c.Query("nonce")
	echostr := c.Query("echostr")

	if !channel.VerifyWeComSignature(ch.Config["token"], timestamp, nonce, echostr, msgSig) {
		c.String(http.StatusUnauthorized, "invalid signature")
		return
	}
	plain, err := channel.DecryptWeComMessage(ch.Config["encodingAESKey"], ch.Config["corpId"], echostr)
	if err != nil {
		c.String(http.StatusBadRequest, "decrypt echostr failed: "+err.Error())
		return
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", plain)
}

// WeComCallback POST /wecom/callback/:agentId/:channelId
// Receives encrypted WeCom XML messages, responds "success" immediately (<5s SLA),
// executes the agent turn asynchronously, and pushes the reply back via WeCom API.
func (h *enterpriseChannelHandler) WeComCallback(c *gin.Context) {
	agentID := c.Param("agentId")
	channelID := c.Param("channelId")

	ag, ch := h.findAgentChannel(agentID, channelID, "wecom")
	if ag == nil || ch == nil {
		c.String(http.StatusNotFound, "wecom channel not found")
		return
	}
	if !ch.Enabled {
		c.String(http.StatusForbidden, "wecom channel disabled")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, 2*1024*1024))
	if err != nil {
		c.String(http.StatusBadRequest, "read body failed")
		return
	}
	var env channel.WeComEncryptedEnvelope
	if err := xml.Unmarshal(rawBody, &env); err != nil || strings.TrimSpace(env.Encrypt) == "" {
		c.String(http.StatusBadRequest, "invalid wecom xml envelope")
		return
	}

	msgSig := c.Query("msg_signature")
	timestamp := c.Query("timestamp")
	nonce := c.Query("nonce")
	if !channel.VerifyWeComSignature(ch.Config["token"], timestamp, nonce, env.Encrypt, msgSig) {
		c.String(http.StatusUnauthorized, "invalid signature")
		return
	}

	plain, err := channel.DecryptWeComMessage(ch.Config["encodingAESKey"], ch.Config["corpId"], env.Encrypt)
	if err != nil {
		c.String(http.StatusBadRequest, "decrypt message failed: "+err.Error())
		return
	}
	msg, err := channel.ParseWeComXML(plain)
	if err != nil {
		c.String(http.StatusBadRequest, "parse xml failed")
		return
	}

	// Acknowledge WeCom immediately (WeCom retries if response takes >5s).
	c.String(http.StatusOK, "success")

	if msg.MsgType != "text" {
		return
	}
	text := strings.TrimSpace(msg.Content)
	if text == "" {
		return
	}

	senderID := strings.TrimSpace(msg.FromUserName)
	corpID := ch.Config["corpId"]
	corpSecret := ch.Config["corpSecret"]
	wecomAgentID := ch.Config["agentId"]
	wsDir := ag.WorkspaceDir
	chID := ch.ID
	wcClient := h.wecomClient
	if wcClient == nil {
		wcClient = &channel.WeComClient{}
	}

	if !isAllowedEnterpriseSender(ch.Config["allowedFrom"], senderID) {
		ps := channel.NewPendingStoreStr(pendingDir(ag), ch.ID)
		ps.Add(senderID, senderID)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = wcClient.SendTextMessage(ctx, corpID, corpSecret, wecomAgentID, senderID, "您尚未在白名单中，已向管理员提交访问申请，通过后即可使用。")
		}()
		return
	}

	sessionID := sanitizeChannelSessionID("wecom", senderID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()

		clMgr := chatlog.NewManager(wsDir)
		_ = clMgr.Append(chatlog.Entry{
			Ts:          time.Now().UTC().Format(time.RFC3339),
			SessionID:   sessionID,
			ChannelID:   chID,
			ChannelType: "wecom",
			Role:        "user",
			Sender:      senderID,
			Content:     text,
		})

		extraCtx := fmt.Sprintf("当前消息来自企业微信（员工账号：%s）。请使用清晰简洁的中文回复，避免过长的复杂排版。", senderID)
		reply, err := h.executeTurn(ctx, agentID, text, sessionID, extraCtx)
		if err != nil {
			log.Printf("[wecom] agent=%s turn error: %v", agentID, err)
			reply = "处理请求时遇到异常：" + err.Error()
		}
		if reply == "" {
			reply = "（已完成处理）"
		}
		_ = clMgr.Append(chatlog.Entry{
			Ts:          time.Now().UTC().Format(time.RFC3339),
			SessionID:   sessionID,
			ChannelID:   chID,
			ChannelType: "wecom",
			Role:        "assistant",
			Content:     reply,
		})
		if err := wcClient.SendTextMessage(ctx, corpID, corpSecret, wecomAgentID, senderID, reply); err != nil {
			log.Printf("[wecom] reply failed agent=%s user=%s: %v", agentID, senderID, err)
		}
	}()
}

// Overview GET /api/channels/overview
// Returns an org-wide directory of all per-agent channels with masked secrets,
// copyable callback URLs, and counts grouped by enterprise messaging platform.
func (h *enterpriseChannelHandler) Overview(c *gin.Context) {
	baseURL := ""
	if h.cfg != nil {
		baseURL = strings.TrimRight(h.cfg.Gateway.BaseURL(), "/")
	}
	if baseURL == "" {
		baseURL = requestOrigin(c.Request)
	}

	type ChannelOverviewItem struct {
		AgentID     string            `json:"agentId"`
		AgentName   string            `json:"agentName"`
		AvatarColor string            `json:"avatarColor,omitempty"`
		ChannelID   string            `json:"channelId"`
		Name        string            `json:"name"`
		Type        string            `json:"type"`
		Enabled     bool              `json:"enabled"`
		Status      string            `json:"status"`
		CallbackURL string            `json:"callbackUrl,omitempty"`
		Config      map[string]string `json:"config"`
	}

	counts := map[string]int{
		"wecom":    0,
		"dingtalk": 0,
		"feishu":   0,
		"web":      0,
		"telegram": 0,
	}
	items := []ChannelOverviewItem{}

	for _, ag := range h.manager.List() {
		if ag.System {
			continue
		}
		for _, ch := range ag.Channels {
			maskedCfg := make(map[string]string, len(ch.Config))
			for k, v := range ch.Config {
				lk := strings.ToLower(k)
				if strings.Contains(lk, "token") || strings.Contains(lk, "key") || strings.Contains(lk, "secret") || strings.Contains(lk, "aes") {
					maskedCfg[k] = maskKey(v)
				} else {
					maskedCfg[k] = v
				}
			}
			cbURL := ""
			switch ch.Type {
			case "wecom":
				cbURL = fmt.Sprintf("%s/wecom/callback/%s/%s", baseURL, ag.ID, ch.ID)
			case "dingtalk":
				cbURL = fmt.Sprintf("%s/dingtalk/callback/%s/%s", baseURL, ag.ID, ch.ID)
			case "web":
				if slug := strings.TrimSpace(ch.Config["slug"]); slug != "" {
					cbURL = fmt.Sprintf("%s/chat/%s", baseURL, slug)
				}
			}
			counts[ch.Type]++
			items = append(items, ChannelOverviewItem{
				AgentID:     ag.ID,
				AgentName:   ag.Name,
				AvatarColor: ag.AvatarColor,
				ChannelID:   ch.ID,
				Name:        ch.Name,
				Type:        ch.Type,
				Enabled:     ch.Enabled,
				Status:      ch.Status,
				CallbackURL: cbURL,
				Config:      maskedCfg,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"baseUrl":  baseURL,
		"counts":   counts,
		"channels": items,
	})
}
