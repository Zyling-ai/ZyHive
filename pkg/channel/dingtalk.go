// Package channel — DingTalk (钉钉) Outgoing Robot callback & reply support.
//
// Security model:
//   - Every inbound POST carries `timestamp` (unix ms) and `sign` headers:
//     sign = Base64(HMAC-SHA256(appSecret, timestamp + "\n" + appSecret))
//   - Replay protection rejects timestamps older or newer than 1 hour.
//   - Replies are posted back to DingTalk's `sessionWebhook`, strictly restricted
//     to HTTPS hosts under `dingtalk.com` to prevent SSRF via spoofed payloads.
package channel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DingTalkCallbackPayload is the JSON body sent by DingTalk Enterprise Internal /
// Outgoing Robots to the configured callback URL.
type DingTalkCallbackPayload struct {
	MsgID                     string `json:"msgId"`
	MsgType                   string `json:"msgtype"`
	ConversationID            string `json:"conversationId"`
	ConversationType          string `json:"conversationType"` // "1" = DM, "2" = group
	ConversationTitle         string `json:"conversationTitle"`
	SenderID                  string `json:"senderId"`
	SenderStaffID             string `json:"senderStaffId"`
	SenderNick                string `json:"senderNick"`
	ChatbotCorpID             string `json:"chatbotCorpId"`
	SessionWebhook            string `json:"sessionWebhook"`
	SessionWebhookExpiredTime int64  `json:"sessionWebhookExpiredTime"`
	Text                      struct {
		Content string `json:"content"`
	} `json:"text"`
}

// ComputeDingTalkSign returns the canonical Base64 HMAC-SHA256 signature for a
// DingTalk callback request.
func ComputeDingTalkSign(timestampMs, appSecret string) string {
	stringToSign := timestampMs + "\n" + appSecret
	mac := hmac.New(sha256.New, []byte(appSecret))
	_, _ = mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyDingTalkSignature validates the DingTalk `timestamp` and `sign` headers
// with constant-time comparison and a ±1 hour replay protection window.
func VerifyDingTalkSignature(timestampMs, sign, appSecret string, now time.Time) error {
	appSecret = strings.TrimSpace(appSecret)
	if appSecret == "" {
		return errors.New("dingtalk appSecret is not configured")
	}
	timestampMs = strings.TrimSpace(timestampMs)
	sign = strings.TrimSpace(sign)
	if timestampMs == "" || sign == "" {
		return errors.New("missing dingtalk timestamp or sign header")
	}
	ts, err := strconv.ParseInt(timestampMs, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid dingtalk timestamp: %w", err)
	}
	diffMs := math.Abs(float64(now.UnixMilli() - ts))
	if diffMs > float64(time.Hour.Milliseconds()) {
		return errors.New("dingtalk callback timestamp outside 1h replay window")
	}
	expected := ComputeDingTalkSign(timestampMs, appSecret)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(sign)) != 1 {
		return errors.New("dingtalk signature mismatch")
	}
	return nil
}

// ValidateDingTalkWebhookURL ensures a sessionWebhook belongs to DingTalk's
// official HTTPS endpoints before any outbound reply is sent.
func ValidateDingTalkWebhookURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid sessionWebhook URL: %w", err)
	}
	if parsed.Scheme != "https" {
		return errors.New("dingtalk sessionWebhook must use https")
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "oapi.dingtalk.com" && !strings.HasSuffix(host, ".dingtalk.com") {
		return fmt.Errorf("disallowed dingtalk webhook host %q", host)
	}
	return nil
}

// SendDingTalkReply posts a markdown reply to DingTalk's sessionWebhook.
// When client is nil, a default 15s HTTP client is used and the webhook host is
// strictly validated against *.dingtalk.com.
func SendDingTalkReply(ctx context.Context, sessionWebhook, title, markdownText string, client *http.Client) error {
	if client == nil {
		if err := ValidateDingTalkWebhookURL(sessionWebhook); err != nil {
			return err
		}
		client = &http.Client{Timeout: 15 * time.Second}
	}
	if strings.TrimSpace(title) == "" {
		title = "ZyHive 回复"
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  markdownText,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sessionWebhook, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("dingtalk sessionWebhook HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var dtResp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &dtResp); err == nil && dtResp.ErrCode != 0 {
		return fmt.Errorf("dingtalk error %d: %s", dtResp.ErrCode, dtResp.ErrMsg)
	}
	return nil
}

// ValidateDingTalkConfig validates required DingTalk channel configuration fields.
func ValidateDingTalkConfig(cfg map[string]string) error {
	secret := strings.TrimSpace(cfg["appSecret"])
	if secret == "" {
		return errors.New("请填写钉钉机器人 AppSecret（用于回调签名校验）")
	}
	if len(secret) < 8 {
		return errors.New("钉钉 AppSecret 长度过短，请检查是否复制完整")
	}
	return nil
}
