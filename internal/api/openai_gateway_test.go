package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/runner"
	"github.com/gin-gonic/gin"
)

func TestOpenAIGateway_ListModelsAndCompletions(t *testing.T) {
	gin.SetMode(gin.TestMode)

	agMgr := agent.NewManager(t.TempDir())
	if _, err := agMgr.CreateWithOpts(agent.CreateOpts{ID: "finance", Name: "财务内控专员", Description: "负责报销与税务审查"}); err != nil {
		t.Fatal(err)
	}

	var gotAgent, gotPrompt, gotSession string
	h := &openAIGatewayHandler{
		manager: agMgr,
		streamFn: func(_ context.Context, agentID, prompt, sessionID string) (<-chan runner.RunEvent, error) {
			gotAgent = agentID
			gotPrompt = prompt
			gotSession = sessionID
			ch := make(chan runner.RunEvent, 4)
			ch <- runner.RunEvent{Type: "text_delta", Text: "发票审核通过，"}
			ch <- runner.RunEvent{Type: "text_delta", Text: "建议归档。"}
			ch <- runner.RunEvent{Type: "done", InputTokens: 120, OutputTokens: 35}
			close(ch)
			return ch, nil
		},
	}

	r := gin.New()
	r.GET("/v1/models", h.ListModels)
	r.POST("/v1/chat/completions", h.ChatCompletions)

	// 1. GET /v1/models
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"zyhive/finance"`) {
		t.Fatalf("GET /v1/models status=%d body=%s", w.Code, w.Body.String())
	}

	// 2. Non-stream completion
	body := `{"model":"zyhive/finance","user":"erp-u100","messages":[{"role":"user","content":"审核这张差旅报销单"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Model != "zyhive/finance" || len(resp.Choices) != 1 || resp.Choices[0].Message.Content != "发票审核通过，建议归档。" || resp.Usage.TotalTokens != 155 {
		t.Fatalf("unexpected completion response: %+v", resp)
	}
	if gotAgent != "finance" || gotSession != "gw-finance-erp-u100" || gotPrompt != "审核这张差旅报销单" {
		t.Fatalf("unexpected call args: agent=%q session=%q prompt=%q", gotAgent, gotSession, gotPrompt)
	}

	// 3. Streaming SSE completion
	streamBody := `{"model":"zyhive/finance","stream":true,"messages":[{"role":"user","content":"流式输出测试"}]}`
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(streamBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("stream status=%d body=%s", w.Code, w.Body.String())
	}
	out := w.Body.String()
	if !strings.Contains(out, `"chat.completion.chunk"`) || !strings.Contains(out, "发票审核通过") || !strings.Contains(out, "data: [DONE]") {
		t.Fatalf("unexpected stream SSE output:\n%s", out)
	}
}
