// Package channel — WeCom (企业微信 / Work WeChat) official callback crypto & message API.
//
// Pure-Go implementation (zero external SDK dependencies, CGO_ENABLED=0 safe):
//   - Callback signature verification: SHA-1(sort(token, timestamp, nonce, encrypt))
//   - AES-256-CBC decryption with 32-byte PKCS#7 padding & CorpID suffix validation
//   - Official access_token retrieval & application message push via qyapi.weixin.qq.com
package channel

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const defaultWeComAPIBase = "https://qyapi.weixin.qq.com"

// WeComEncryptedEnvelope is the outer XML sent by WeCom to the callback URL.
type WeComEncryptedEnvelope struct {
	XMLName    xml.Name `xml:"xml"`
	ToUserName string   `xml:"ToUserName"`
	AgentID    string   `xml:"AgentID"`
	Encrypt    string   `xml:"Encrypt"`
}

// WeComIncomingMsg represents the decrypted XML message from a WeCom user.
type WeComIncomingMsg struct {
	XMLName      xml.Name `xml:"xml"`
	ToUserName   string   `xml:"ToUserName"`
	FromUserName string   `xml:"FromUserName"`
	CreateTime   int64    `xml:"CreateTime"`
	MsgType      string   `xml:"MsgType"`
	Content      string   `xml:"Content"`
	MsgID        string   `xml:"MsgId"`
	AgentID      int64    `xml:"AgentID"`
}

// ComputeWeComSignature computes the official WeCom callback SHA-1 signature.
func ComputeWeComSignature(token, timestamp, nonce, encrypt string) string {
	parts := []string{token, timestamp, nonce, encrypt}
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:])
}

// VerifyWeComSignature validates `msg_signature` in constant time.
func VerifyWeComSignature(token, timestamp, nonce, encrypt, wantSig string) bool {
	if strings.TrimSpace(token) == "" || strings.TrimSpace(wantSig) == "" {
		return false
	}
	got := ComputeWeComSignature(token, timestamp, nonce, encrypt)
	return subtle.ConstantTimeCompare([]byte(got), []byte(strings.ToLower(strings.TrimSpace(wantSig)))) == 1
}

func decodeWeComAESKey(encodingAESKey string) ([]byte, error) {
	k := strings.TrimSpace(encodingAESKey)
	if len(k) != 43 {
		return nil, fmt.Errorf("invalid encodingAESKey length: got %d, want 43", len(k))
	}
	key, err := base64.StdEncoding.DecodeString(k + "=")
	if err != nil {
		return nil, fmt.Errorf("decode encodingAESKey: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("decoded AES key length %d != 32", len(key))
	}
	return key, nil
}

// DecryptWeComMessage decrypts a Base64 WeCom `echostr` or XML `<Encrypt>` payload.
// Format after AES-256-CBC decrypt & PKCS#7 unpad:
//
//	[16-byte random] [4-byte big-endian msgLen] [msg bytes] [corpID bytes]
func DecryptWeComMessage(encodingAESKey, expectedCorpID, cipherBase64 string) ([]byte, error) {
	key, err := decodeWeComAESKey(encodingAESKey)
	if err != nil {
		return nil, err
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cipherBase64))
	if err != nil {
		return nil, fmt.Errorf("base64 decode ciphertext: %w", err)
	}
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("invalid ciphertext block alignment")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, key[:aes.BlockSize]).CryptBlocks(plain, ciphertext)

	// WeCom uses PKCS#7 padding with 32-byte block size (pad value 1..32).
	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > 32 || pad > len(plain) {
		return nil, errors.New("invalid PKCS#7 padding")
	}
	for i := len(plain) - pad; i < len(plain); i++ {
		if int(plain[i]) != pad {
			return nil, errors.New("corrupted PKCS#7 padding")
		}
	}
	unpadded := plain[:len(plain)-pad]
	if len(unpadded) < 20 {
		return nil, errors.New("decrypted payload too short")
	}
	msgLen := int(binary.BigEndian.Uint32(unpadded[16:20]))
	if msgLen < 0 || 20+msgLen > len(unpadded) {
		return nil, errors.New("invalid message length in decrypted payload")
	}
	msg := append([]byte(nil), unpadded[20:20+msgLen]...)
	receivedCorpID := string(unpadded[20+msgLen:])
	if expectedCorpID != "" && receivedCorpID != expectedCorpID {
		return nil, fmt.Errorf("corpID mismatch: got %q, want %q", receivedCorpID, expectedCorpID)
	}
	return msg, nil
}

// EncryptWeComMessage encrypts plaintext using the official WeCom envelope format.
func EncryptWeComMessage(encodingAESKey, corpID string, plaintext []byte) (string, error) {
	key, err := decodeWeComAESKey(encodingAESKey)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	randPrefix := make([]byte, 16)
	if _, err := rand.Read(randPrefix); err != nil {
		return "", err
	}
	buf.Write(randPrefix)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(plaintext)))
	buf.Write(lenBuf[:])
	buf.Write(plaintext)
	buf.WriteString(corpID)

	const blockSize = 32
	pad := blockSize - (buf.Len() % blockSize)
	if pad == 0 {
		pad = blockSize
	}
	buf.Write(bytes.Repeat([]byte{byte(pad)}, pad))

	raw := buf.Bytes()
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(raw))
	cipher.NewCBCEncrypter(block, key[:aes.BlockSize]).CryptBlocks(out, raw)
	return base64.StdEncoding.EncodeToString(out), nil
}

// ParseWeComXML parses the decrypted WeCom incoming message XML.
func ParseWeComXML(data []byte) (*WeComIncomingMsg, error) {
	var msg WeComIncomingMsg
	if err := xml.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("parse wecom xml: %w", err)
	}
	return &msg, nil
}

// WeComClient calls the WeCom Open API (gettoken & message/send).
type WeComClient struct {
	APIBase    string
	HTTPClient *http.Client
}

func (c *WeComClient) baseURL() string {
	if c != nil && strings.TrimSpace(c.APIBase) != "" {
		return strings.TrimRight(c.APIBase, "/")
	}
	return defaultWeComAPIBase
}

func (c *WeComClient) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// GetAccessToken fetches an enterprise application access_token from WeCom.
func (c *WeComClient) GetAccessToken(ctx context.Context, corpID, corpSecret string) (string, error) {
	corpID = strings.TrimSpace(corpID)
	corpSecret = strings.TrimSpace(corpSecret)
	if corpID == "" || corpSecret == "" {
		return "", errors.New("请填写企业微信 CorpID 与应用 Secret")
	}
	endpoint := fmt.Sprintf("%s/cgi-bin/gettoken?corpid=%s&corpsecret=%s",
		c.baseURL(), url.QueryEscape(corpID), url.QueryEscape(corpSecret))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var res struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return "", fmt.Errorf("parse wecom token response: %w", err)
	}
	if res.ErrCode != 0 || res.AccessToken == "" {
		return "", fmt.Errorf("企业微信鉴权失败 (%d): %s", res.ErrCode, res.ErrMsg)
	}
	return res.AccessToken, nil
}

// SendTextMessage delivers a text (or markdown) message to a WeCom user via an
// enterprise self-built application.
func (c *WeComClient) SendTextMessage(ctx context.Context, corpID, corpSecret, agentIDStr, toUser, content string) error {
	agentID, err := strconv.Atoi(strings.TrimSpace(agentIDStr))
	if err != nil || agentID <= 0 {
		return fmt.Errorf("invalid wecom agentId %q", agentIDStr)
	}
	token, err := c.GetAccessToken(ctx, corpID, corpSecret)
	if err != nil {
		return err
	}
	// WeCom text messages max out around 2048 bytes per chunk; split safely if long.
	chunks := splitWeComChunks(content, 1800)
	for _, chunk := range chunks {
		payload := map[string]any{
			"touser":  toUser,
			"msgtype": "text",
			"agentid": agentID,
			"text":    map[string]string{"content": chunk},
		}
		raw, _ := json.Marshal(payload)
		endpoint := fmt.Sprintf("%s/cgi-bin/message/send?access_token=%s", c.baseURL(), url.QueryEscape(token))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		var res struct {
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		}
		if err := json.Unmarshal(body, &res); err == nil && res.ErrCode != 0 {
			return fmt.Errorf("企业微信发送失败 (%d): %s", res.ErrCode, res.ErrMsg)
		}
	}
	return nil
}

// TestWeComCredentials checks CorpID + CorpSecret (+ optional encodingAESKey length).
func TestWeComCredentials(ctx context.Context, cfg map[string]string) error {
	if aesKey := strings.TrimSpace(cfg["encodingAESKey"]); aesKey != "" {
		if _, err := decodeWeComAESKey(aesKey); err != nil {
			return fmt.Errorf("EncodingAESKey 格式错误: %w", err)
		}
	}
	client := &WeComClient{}
	_, err := client.GetAccessToken(ctx, cfg["corpId"], cfg["corpSecret"])
	return err
}

func splitWeComChunks(s string, maxBytes int) []string {
	if len(s) <= maxBytes {
		return []string{s}
	}
	var out []string
	var cur strings.Builder
	for _, r := range s {
		if cur.Len()+len(string(r)) > maxBytes && cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
