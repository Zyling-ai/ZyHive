package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWeComCryptoRoundTripAndSignature(t *testing.T) {
	// 43-character Base64 key (32 bytes decoded when '=' appended).
	aesKey := "jWmYm7qr5nMoAUwZRjGtBxmz3KA1tkAj3ykkR6q2B2C"
	corpID := "ww1234567890abcdef"
	token := "zyhive-wecom-token"

	xmlMsg := `<xml><ToUserName><![CDATA[ww1234567890abcdef]]></ToUserName><FromUserName><![CDATA[zhangsan]]></FromUserName><CreateTime>1765000000</CreateTime><MsgType><![CDATA[text]]></MsgType><Content><![CDATA[请帮我查一下Q4报销制度]]></Content><MsgId>123456</MsgId><AgentID>1000002</AgentID></xml>`
	enc, err := EncryptWeComMessage(aesKey, corpID, []byte(xmlMsg))
	if err != nil {
		t.Fatalf("EncryptWeComMessage: %v", err)
	}

	sig := ComputeWeComSignature(token, "1765000000", "nonce123", enc)
	if !VerifyWeComSignature(token, "1765000000", "nonce123", enc, sig) {
		t.Fatal("expected valid WeCom signature")
	}
	if VerifyWeComSignature(token, "1765000000", "nonce123", enc, "deadbeef") {
		t.Fatal("expected invalid signature rejection")
	}

	dec, err := DecryptWeComMessage(aesKey, corpID, enc)
	if err != nil {
		t.Fatalf("DecryptWeComMessage: %v", err)
	}
	if string(dec) != xmlMsg {
		t.Fatalf("decrypted xml mismatch:\ngot:  %s\nwant: %s", string(dec), xmlMsg)
	}

	// Wrong corpID must be rejected.
	if _, err := DecryptWeComMessage(aesKey, "ww_wrong_corp", enc); err == nil {
		t.Fatal("expected corpID mismatch error")
	}

	parsed, err := ParseWeComXML(dec)
	if err != nil {
		t.Fatalf("ParseWeComXML: %v", err)
	}
	if parsed.FromUserName != "zhangsan" || parsed.Content != "请帮我查一下Q4报销制度" {
		t.Fatalf("unexpected parsed XML: %+v", parsed)
	}
}

func TestWeComClientSendTextMessage(t *testing.T) {
	var sentTo, sentContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/cgi-bin/gettoken"):
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok","access_token":"tok-abc"}`))
		case strings.HasPrefix(r.URL.Path, "/cgi-bin/message/send"):
			if r.URL.Query().Get("access_token") != "tok-abc" {
				http.Error(w, "bad token", 401)
				return
			}
			var body struct {
				ToUser string `json:"touser"`
				Text   struct {
					Content string `json:"content"`
				} `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			sentTo = body.ToUser
			sentContent = body.Text.Content
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &WeComClient{APIBase: srv.URL, HTTPClient: srv.Client()}
	if err := client.SendTextMessage(context.Background(), "ww123", "sec456", "1000002", "zhangsan", "报销流程已发给您"); err != nil {
		t.Fatalf("SendTextMessage: %v", err)
	}
	if sentTo != "zhangsan" || sentContent != "报销流程已发给您" {
		t.Fatalf("unexpected sent message: to=%q content=%q", sentTo, sentContent)
	}
}
