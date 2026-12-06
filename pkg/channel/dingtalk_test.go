package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestDingTalkSignatureVerification(t *testing.T) {
	now := time.UnixMilli(1765000000000)
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	secret := "dingtalk-enterprise-secret-123456"
	sig := ComputeDingTalkSign(ts, secret)

	if err := VerifyDingTalkSignature(ts, sig, secret, now); err != nil {
		t.Fatalf("expected valid signature, got %v", err)
	}
	if err := VerifyDingTalkSignature(ts, sig+"bad", secret, now); err == nil {
		t.Fatal("expected mismatch error for tampered signature")
	}
	oldTS := strconv.FormatInt(now.Add(-2*time.Hour).UnixMilli(), 10)
	oldSig := ComputeDingTalkSign(oldTS, secret)
	if err := VerifyDingTalkSignature(oldTS, oldSig, secret, now); err == nil {
		t.Fatal("expected replay window rejection for 2h old timestamp")
	}
}

func TestDingTalkWebhookValidationAndReply(t *testing.T) {
	if err := ValidateDingTalkWebhookURL("https://oapi.dingtalk.com/robot/sendBySession?session=abc"); err != nil {
		t.Fatalf("expected valid dingtalk host, got %v", err)
	}
	if err := ValidateDingTalkWebhookURL("http://oapi.dingtalk.com/robot/sendBySession"); err == nil {
		t.Fatal("expected http scheme to be rejected")
	}
	if err := ValidateDingTalkWebhookURL("https://evil.example.com/steal"); err == nil {
		t.Fatal("expected non-dingtalk host to be rejected")
	}

	var gotTitle, gotText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MsgType  string `json:"msgtype"`
			Markdown struct {
				Title string `json:"title"`
				Text  string `json:"text"`
			} `json:"markdown"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		gotTitle = body.Markdown.Title
		gotText = body.Markdown.Text
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	if err := SendDingTalkReply(context.Background(), srv.URL, "财务助理", "本月报销汇总已完成", srv.Client()); err != nil {
		t.Fatalf("SendDingTalkReply failed: %v", err)
	}
	if gotTitle != "财务助理" || gotText != "本月报销汇总已完成" {
		t.Fatalf("unexpected reply payload: title=%q text=%q", gotTitle, gotText)
	}
}
