package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/channel"
	"github.com/Zyling-ai/zyhive/pkg/config"
	"github.com/gin-gonic/gin"
)

func TestEnterpriseChannels_DingTalkEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)

	agMgr := agent.NewManager(t.TempDir())
	if _, err := agMgr.CreateWithOpts(agent.CreateOpts{ID: "sales", Name: "销售助理"}); err != nil {
		t.Fatal(err)
	}
	secret := "dingtalk-secret-998877"
	if err := agMgr.UpdateChannels("sales", []config.ChannelEntry{
		{
			ID:      "dt-1",
			Name:    "钉钉销售群机器人",
			Type:    "dingtalk",
			Enabled: true,
			Config: map[string]string{
				"appSecret":   secret,
				"allowedFrom": "staff001",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	replyCh := make(chan string, 1)
	dtMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Markdown struct {
				Text string `json:"text"`
			} `json:"markdown"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		replyCh <- body.Markdown.Text
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer dtMock.Close()

	now := time.UnixMilli(1765000000000)
	h := &enterpriseChannelHandler{
		manager:        agMgr,
		dingtalkClient: dtMock.Client(),
		nowFn:          func() time.Time { return now },
		runFn: func(_ context.Context, agentID, message, sessionID, _ string) (string, error) {
			return fmt.Sprintf("[%s/%s] 收到：%s", agentID, sessionID, message), nil
		},
	}
	r := gin.New()
	r.POST("/dingtalk/callback/:agentId/:channelId", h.DingTalkCallback)

	// 1. Invalid signature must be rejected with 401.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/dingtalk/callback/sales/dt-1", strings.NewReader(`{}`))
	req.Header.Set("timestamp", strconv.FormatInt(now.UnixMilli(), 10))
	req.Header.Set("sign", "invalid-sig")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad signature, got %d", w.Code)
	}

	// 2. Valid signed request from allowed staffId triggers async turn & reply.
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	sig := channel.ComputeDingTalkSign(ts, secret)
	payload := map[string]any{
		"msgtype":        "text",
		"conversationId": "cid_group_88",
		"senderStaffId":  "staff001",
		"senderNick":     "王经理",
		"sessionWebhook": dtMock.URL,
		"text":           map[string]string{"content": "查一下华东大区 Q4 报价"},
	}
	raw, _ := json.Marshal(payload)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/dingtalk/callback/sales/dt-1", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("timestamp", ts)
	req.Header.Set("sign", sig)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid DingTalk callback, got %d: %s", w.Code, w.Body.String())
	}

	select {
	case got := <-replyCh:
		if !strings.Contains(got, "查一下华东大区 Q4 报价") || !strings.Contains(got, "dingtalk-cid_group_88") {
			t.Fatalf("unexpected DingTalk reply: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for DingTalk async reply")
	}
}

func TestEnterpriseChannels_WeComVerifyAndMessageAndOverview(t *testing.T) {
	gin.SetMode(gin.TestMode)

	aesKey := "jWmYm7qr5nMoAUwZRjGtBxmz3KA1tkAj3ykkR6q2B2C"
	corpID := "ww9988776655443322"
	token := "zyhive-wecom-tok"

	agMgr := agent.NewManager(t.TempDir())
	if _, err := agMgr.CreateWithOpts(agent.CreateOpts{ID: "hr", Name: "人力行政专员"}); err != nil {
		t.Fatal(err)
	}
	if err := agMgr.UpdateChannels("hr", []config.ChannelEntry{
		{
			ID:      "wc-1",
			Name:    "企微行政应用",
			Type:    "wecom",
			Enabled: true,
			Config: map[string]string{
				"corpId":         corpID,
				"corpSecret":     "corp-secret-xyz",
				"agentId":        "1000005",
				"token":          token,
				"encodingAESKey": aesKey,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	sentCh := make(chan string, 1)
	wecomMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cgi-bin/gettoken") {
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok","access_token":"wc-tok"}`))
			return
		}
		var body struct {
			ToUser string `json:"touser"`
			Text   struct {
				Content string `json:"content"`
			} `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sentCh <- body.ToUser + ":" + body.Text.Content
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer wecomMock.Close()

	cfg := &config.Config{}
	cfg.Gateway.PublicURL = "https://ai.corp.example.cn"
	h := &enterpriseChannelHandler{
		cfg:         cfg,
		manager:     agMgr,
		wecomClient: &channel.WeComClient{APIBase: wecomMock.URL, HTTPClient: wecomMock.Client()},
		runFn: func(_ context.Context, _, message, _, _ string) (string, error) {
			return "年假规则：" + message, nil
		},
	}

	r := gin.New()
	r.GET("/wecom/callback/:agentId/:channelId", h.WeComVerify)
	r.POST("/wecom/callback/:agentId/:channelId", h.WeComCallback)
	r.GET("/api/channels/overview", h.Overview)

	// 1. GET echostr verification
	encEcho, err := channel.EncryptWeComMessage(aesKey, corpID, []byte("hello-wecom-verify"))
	if err != nil {
		t.Fatal(err)
	}
	sig := channel.ComputeWeComSignature(token, "1765000001", "n1", encEcho)
	verifyURL := fmt.Sprintf("/wecom/callback/hr/wc-1?msg_signature=%s&timestamp=1765000001&nonce=n1&echostr=%s",
		url.QueryEscape(sig), url.QueryEscape(encEcho))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, verifyURL, nil))
	if w.Code != http.StatusOK || w.Body.String() != "hello-wecom-verify" {
		t.Fatalf("WeComVerify failed: status=%d body=%q", w.Code, w.Body.String())
	}

	// 2. POST encrypted XML message
	xmlMsg := `<xml><ToUserName><![CDATA[` + corpID + `]]></ToUserName><FromUserName><![CDATA[lisi]]></FromUserName><CreateTime>1765000002</CreateTime><MsgType><![CDATA[text]]></MsgType><Content><![CDATA[年假怎么申请]]></Content><MsgId>99</MsgId><AgentID>1000005</AgentID></xml>`
	encMsg, err := channel.EncryptWeComMessage(aesKey, corpID, []byte(xmlMsg))
	if err != nil {
		t.Fatal(err)
	}
	sig2 := channel.ComputeWeComSignature(token, "1765000002", "n2", encMsg)
	envXML := `<xml><ToUserName><![CDATA[` + corpID + `]]></ToUserName><AgentID><![CDATA[1000005]]></AgentID><Encrypt><![CDATA[` + encMsg + `]]></Encrypt></xml>`
	postURL := fmt.Sprintf("/wecom/callback/hr/wc-1?msg_signature=%s&timestamp=1765000002&nonce=n2", url.QueryEscape(sig2))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, postURL, strings.NewReader(envXML)))
	if w.Code != http.StatusOK || w.Body.String() != "success" {
		t.Fatalf("WeComCallback failed: status=%d body=%q", w.Code, w.Body.String())
	}

	select {
	case got := <-sentCh:
		if got != "lisi:年假规则：年假怎么申请" {
			t.Fatalf("unexpected WeCom outbound message: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for WeCom outbound message")
	}

	// 3. GET /api/channels/overview masks secrets and provides callbackUrl
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/channels/overview", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("Overview status=%d body=%s", w.Code, w.Body.String())
	}
	bodyStr := w.Body.String()
	if strings.Contains(bodyStr, "corp-secret-xyz") || strings.Contains(bodyStr, aesKey) {
		t.Fatalf("Overview leaked secret material: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "https://ai.corp.example.cn/wecom/callback/hr/wc-1") {
		t.Fatalf("Overview missing expected WeCom callback URL: %s", bodyStr)
	}
}
