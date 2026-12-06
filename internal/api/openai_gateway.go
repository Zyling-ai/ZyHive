// internal/api/openai_gateway.go — OpenAI-Compatible Enterprise Gateway.
//
// Lets traditional enterprise systems (ERP, OA, CRM, BI, low-code platforms like
// 宜搭 / 简道云, Dify, n8n, or internal Java/Python services) call any ZyHive
// digital employee using standard OpenAI SDKs:
//
//	GET  /v1/models
//	POST /v1/chat/completions   (supports stream: false & stream: true)
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Zyling-ai/zyhive/pkg/agent"
	"github.com/Zyling-ai/zyhive/pkg/runner"
	"github.com/gin-gonic/gin"
)

type openAIGatewayHandler struct {
	manager  *agent.Manager
	pool     *agent.Pool
	streamFn func(ctx context.Context, agentID, prompt, sessionID string) (<-chan runner.RunEvent, error)
}

// ListModels GET /v1/models
func (h *openAIGatewayHandler) ListModels(c *gin.Context) {
	now := time.Now().Unix()
	var data []map[string]any
	for _, ag := range h.manager.List() {
		if ag.System {
			continue
		}
		data = append(data, map[string]any{
			"id":          "zyhive/" + ag.ID,
			"object":      "model",
			"created":     now,
			"owned_by":    "zyhive",
			"name":        ag.Name,
			"description": ag.Description,
		})
	}
	if data == nil {
		data = []map[string]any{}
	}
	c.JSON(http.StatusOK, gin.H{
		"object": "list",
		"data":   data,
	})
}

type openAIMsg struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type openAIChatReq struct {
	Model    string      `json:"model"`
	Messages []openAIMsg `json:"messages"`
	Stream   bool        `json:"stream"`
	User     string      `json:"user"`
}

func extractOpenAIContent(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			if p.Type == "text" && p.Text != "" {
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString(p.Text)
			}
		}
		return sb.String()
	}
	return ""
}

func (h *openAIGatewayHandler) resolveTargetAgent(modelField string) (*agent.Agent, error) {
	id := strings.TrimSpace(modelField)
	id = strings.TrimPrefix(id, "zyhive/")
	if id != "" {
		if ag, ok := h.manager.Get(id); ok && !ag.System {
			return ag, nil
		}
		return nil, fmt.Errorf("未找到对应的数字员工 %q，请先调用 GET /v1/models 查看可用列表", modelField)
	}
	// Fallback to first non-system agent when model is omitted.
	for _, ag := range h.manager.List() {
		if !ag.System {
			return ag, nil
		}
	}
	return nil, fmt.Errorf("当前尚无可用数字员工，请先在控制台创建成员")
}

func (h *openAIGatewayHandler) runStream(ctx context.Context, agentID, prompt, sessionID string) (<-chan runner.RunEvent, error) {
	if h.streamFn != nil {
		return h.streamFn(ctx, agentID, prompt, sessionID)
	}
	if h.pool == nil {
		return nil, fmt.Errorf("agent pool unavailable")
	}
	return h.pool.RunStream(ctx, agentID, prompt, sessionID)
}

// ChatCompletions POST /v1/chat/completions
func (h *openAIGatewayHandler) ChatCompletions(c *gin.Context) {
	var req openAIChatReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"message": "invalid request body: " + err.Error(), "type": "invalid_request_error"},
		})
		return
	}
	if len(req.Messages) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"message": "messages array cannot be empty", "type": "invalid_request_error"},
		})
		return
	}

	ag, err := h.resolveTargetAgent(req.Model)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{"message": err.Error(), "type": "invalid_request_error"},
		})
		return
	}

	// Build prompt from OpenAI messages array.
	var systemNotes []string
	var transcript []string
	lastUser := ""
	for _, m := range req.Messages {
		text := strings.TrimSpace(extractOpenAIContent(m.Content))
		if text == "" {
			continue
		}
		switch strings.ToLower(m.Role) {
		case "system", "developer":
			systemNotes = append(systemNotes, text)
		case "user":
			lastUser = text
			transcript = append(transcript, "用户: "+text)
		case "assistant":
			transcript = append(transcript, "助手: "+text)
		}
	}
	if lastUser == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": gin.H{"message": "at least one user message is required", "type": "invalid_request_error"},
		})
		return
	}

	prompt := lastUser
	sessionID := ""
	if user := strings.TrimSpace(req.User); user != "" {
		sessionID = sanitizeChannelSessionID("gw-"+ag.ID, user)
		if len(systemNotes) > 0 {
			prompt = "[调用方补充指令]\n" + strings.Join(systemNotes, "\n") + "\n\n" + lastUser
		}
	} else {
		// Stateless call: fold earlier messages + system notes into prompt so context isn't lost.
		var sb strings.Builder
		if len(systemNotes) > 0 {
			sb.WriteString("[调用方系统指令]\n")
			sb.WriteString(strings.Join(systemNotes, "\n"))
			sb.WriteString("\n\n")
		}
		if len(transcript) > 1 {
			sb.WriteString("[前序对话]\n")
			sb.WriteString(strings.Join(transcript[:len(transcript)-1], "\n"))
			sb.WriteString("\n\n[当前问题]\n")
		}
		sb.WriteString(lastUser)
		prompt = sb.String()
	}

	events, err := h.runStream(c.Request.Context(), ag.ID, prompt, sessionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{"message": err.Error(), "type": "server_error"},
		})
		return
	}

	cmplID := fmt.Sprintf("chatcmpl-zy-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	modelOut := "zyhive/" + ag.ID

	if req.Stream {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)

		writeChunk := func(payload any) {
			b, _ := json.Marshal(payload)
			_, _ = fmt.Fprintf(c.Writer, "data: %s\n\n", b)
			c.Writer.Flush()
		}
		writeStop := func() {
			writeChunk(map[string]any{
				"id":      cmplID,
				"object":  "chat.completion.chunk",
				"created": created,
				"model":   modelOut,
				"choices": []map[string]any{
					{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"},
				},
			})
			_, _ = fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
			c.Writer.Flush()
		}

		firstSent := false
		for {
			select {
			case <-c.Request.Context().Done():
				return
			case ev, ok := <-events:
				if !ok {
					writeStop()
					return
				}
				switch ev.Type {
				case "text_delta":
					delta := map[string]any{"content": ev.Text}
					if !firstSent {
						delta["role"] = "assistant"
						firstSent = true
					}
					writeChunk(map[string]any{
						"id":      cmplID,
						"object":  "chat.completion.chunk",
						"created": created,
						"model":   modelOut,
						"choices": []map[string]any{
							{"index": 0, "delta": delta, "finish_reason": nil},
						},
					})
				case "error":
					writeChunk(map[string]any{
						"error": map[string]any{"message": fmt.Sprintf("%v", ev.Error), "type": "server_error"},
					})
					_, _ = fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
					c.Writer.Flush()
					return
				case "done", "cancelled":
					writeStop()
					return
				}
			}
		}
	}

	// Non-streaming JSON response.
	var fullText strings.Builder
	var inTok, outTok int
	for ev := range events {
		switch ev.Type {
		case "text_delta":
			fullText.WriteString(ev.Text)
		case "usage", "done":
			if ev.InputTokens > 0 {
				inTok = ev.InputTokens
			}
			if ev.OutputTokens > 0 {
				outTok = ev.OutputTokens
			}
		case "error":
			if ev.Error != nil {
				c.JSON(http.StatusBadGateway, gin.H{
					"error": gin.H{"message": ev.Error.Error(), "type": "server_error"},
				})
				return
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"id":      cmplID,
		"object":  "chat.completion",
		"created": created,
		"model":   modelOut,
		"choices": []gin.H{
			{
				"index": 0,
				"message": gin.H{
					"role":    "assistant",
					"content": fullText.String(),
				},
				"finish_reason": "stop",
			},
		},
		"usage": gin.H{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
			"total_tokens":      inTok + outTok,
		},
	})
}
