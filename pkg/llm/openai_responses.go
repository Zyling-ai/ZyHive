// pkg/llm/openai_responses.go — OpenAI Responses API (/v1/responses) streaming client.
//
// Supports modern OpenAI GPT-5 / o3 / o4 / GPT-4.1 models via /v1/responses:
//   - instructions (system prompt)
//   - structured input items (text, images, function_call, function_call_output)
//   - function tools (strict-compatible schema)
//   - reasoning effort + auto reasoning summaries -> EventThinkingDelta
//   - full usage including cached_tokens & reasoning_tokens
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAIResponsesClient implements Client using OpenAI's /v1/responses API.
type OpenAIResponsesClient struct {
	httpClient *http.Client
	clientErr  error
	baseURL    string
}

// NewOpenAIResponsesClient creates an OpenAI Responses API client.
func NewOpenAIResponsesClient(baseURL string) *OpenAIResponsesClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = openAIDefaultBase
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	client, err := NewProviderHTTPClient("openai", baseURL, 0)
	return &OpenAIResponsesClient{
		httpClient: client,
		clientErr:  err,
		baseURL:    baseURL,
	}
}

func (c *OpenAIResponsesClient) Stream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error) {
	if c.clientErr != nil {
		return nil, fmt.Errorf("invalid openai endpoint: %w", c.clientErr)
	}
	if c.httpClient == nil {
		return nil, fmt.Errorf("openai HTTP client unavailable")
	}
	body, err := buildOpenAIResponsesRequest(req)
	if err != nil {
		return nil, fmt.Errorf("build responses request: %w", err)
	}

	endpoint := c.baseURL + "/responses"
	makeReq := func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+req.APIKey)
		return httpReq, nil
	}

	resp, err := doWithRetry(ctx, c.httpClient, makeReq)
	if err != nil {
		return nil, fmt.Errorf("openai responses http request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("openai responses api error: status %d: %s", resp.StatusCode, string(errBody))
	}

	events := make(chan StreamEvent, 32)
	go func() {
		defer close(events)
		defer resp.Body.Close()
		keepCtx, keepCancel := context.WithCancel(ctx)
		defer keepCancel()
		kr := newKeepaliveReader(resp.Body, streamKeepaliveTimeout, keepCancel)
		defer kr.Stop()
		parseOpenAIResponsesSSE(keepCtx, kr, events)
	}()
	return events, nil
}

func buildOpenAIResponsesRequest(req *ChatRequest) ([]byte, error) {
	model := req.Model
	if idx := strings.LastIndex(model, "/"); idx >= 0 {
		model = model[idx+1:]
	}

	inputItems := make([]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		inputItems = append(inputItems, convertMessageToResponsesItems(m)...)
	}

	payload := map[string]any{
		"model":  model,
		"input":  inputItems,
		"stream": true,
		"store":  false,
	}
	if sys := strings.TrimSpace(req.EffectiveSystem()); sys != "" {
		payload["instructions"] = sys
	}
	if req.MaxTokens > 0 {
		payload["max_output_tokens"] = req.MaxTokens
	}
	if effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort)); effort != "" && effort != "none" && IsOpenAIReasoningModel(model) {
		payload["reasoning"] = map[string]any{
			"effort":  effort,
			"summary": "auto",
		}
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.InputSchema,
			})
		}
		payload["tools"] = tools
	}

	return json.Marshal(payload)
}

func convertMessageToResponsesItems(m ChatMessage) []any {
	if len(m.Content) == 0 {
		return nil
	}
	if m.Content[0] == '"' {
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			return []any{map[string]any{
				"type":    "message",
				"role":    m.Role,
				"content": s,
			}}
		}
		return nil
	}
	if m.Content[0] != '[' {
		return []any{map[string]any{
			"type":    "message",
			"role":    m.Role,
			"content": string(m.Content),
		}}
	}

	var blocks []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		Content   json.RawMessage `json:"content"`
		Source    *struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"source"`
	}
	if err := json.Unmarshal(m.Content, &blocks); err != nil {
		return nil
	}

	var items []any
	var msgParts []map[string]any
	flushMsg := func() {
		if len(msgParts) == 0 {
			return
		}
		items = append(items, map[string]any{
			"type":    "message",
			"role":    m.Role,
			"content": msgParts,
		})
		msgParts = nil
	}

	textType := "input_text"
	if m.Role == "assistant" {
		textType = "output_text"
	}

	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				msgParts = append(msgParts, map[string]any{"type": textType, "text": b.Text})
			}
		case "image":
			if b.Source != nil && b.Source.Type == "base64" && b.Source.Data != "" {
				mt := b.Source.MediaType
				if mt == "" {
					mt = "image/png"
				}
				msgParts = append(msgParts, map[string]any{
					"type":      "input_image",
					"image_url": fmt.Sprintf("data:%s;base64,%s", mt, b.Source.Data),
				})
			}
		case "tool_use":
			flushMsg()
			args := "{}"
			if len(b.Input) > 0 {
				args = string(b.Input)
			}
			items = append(items, map[string]any{
				"type":      "function_call",
				"call_id":   b.ID,
				"name":      b.Name,
				"arguments": args,
			})
		case "tool_result":
			flushMsg()
			var output string
			if len(b.Content) > 0 && b.Content[0] == '"' {
				_ = json.Unmarshal(b.Content, &output)
			} else {
				output = string(b.Content)
			}
			items = append(items, map[string]any{
				"type":    "function_call_output",
				"call_id": b.ToolUseID,
				"output":  output,
			})
		}
	}
	flushMsg()
	return items
}

func parseOpenAIResponsesSSE(ctx context.Context, body io.Reader, out chan<- StreamEvent) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 512*1024), 512*1024)

	type pendingCall struct {
		callID string
		name   string
		args   strings.Builder
	}
	callsByItemID := map[string]*pendingCall{}
	emittedCalls := map[string]bool{}
	hadToolCalls := false

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
		}

		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		if data == "" || data == "[DONE]" {
			continue
		}

		var ev struct {
			Type   string `json:"type"`
			Delta  string `json:"delta"`
			ItemID string `json:"item_id"`
			Item   *struct {
				ID        string `json:"id"`
				Type      string `json:"type"`
				CallID    string `json:"call_id"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"item"`
			Response *struct {
				Status string `json:"status"`
				Usage  *struct {
					InputTokens        int `json:"input_tokens"`
					OutputTokens       int `json:"output_tokens"`
					InputTokensDetails *struct {
						CachedTokens int `json:"cached_tokens"`
					} `json:"input_tokens_details"`
					OutputTokensDetails *struct {
						ReasoningTokens int `json:"reasoning_tokens"`
					} `json:"output_tokens_details"`
				} `json:"usage"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"response"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}

		switch ev.Type {
		case "response.output_text.delta":
			if ev.Delta != "" {
				out <- StreamEvent{Type: EventTextDelta, Text: ev.Delta}
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if ev.Delta != "" {
				out <- StreamEvent{Type: EventThinkingDelta, Text: ev.Delta}
			}
		case "response.output_item.added":
			if ev.Item != nil && ev.Item.Type == "function_call" {
				callsByItemID[ev.Item.ID] = &pendingCall{
					callID: ev.Item.CallID,
					name:   ev.Item.Name,
				}
			}
		case "response.function_call_arguments.delta":
			if pc, ok := callsByItemID[ev.ItemID]; ok {
				pc.args.WriteString(ev.Delta)
				out <- StreamEvent{Type: EventToolDelta, ToolDelta: ev.Delta}
			}
		case "response.output_item.done":
			if ev.Item != nil && ev.Item.Type == "function_call" && !emittedCalls[ev.Item.ID] {
				emittedCalls[ev.Item.ID] = true
				hadToolCalls = true
				callID := ev.Item.CallID
				name := ev.Item.Name
				args := ev.Item.Arguments
				if pc, ok := callsByItemID[ev.Item.ID]; ok {
					if callID == "" {
						callID = pc.callID
					}
					if name == "" {
						name = pc.name
					}
					if args == "" {
						args = pc.args.String()
					}
				}
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				out <- StreamEvent{
					Type: EventToolCall,
					ToolCall: &ToolCall{
						ID:    callID,
						Name:  name,
						Input: json.RawMessage(args),
					},
				}
			}
		case "response.completed", "response.incomplete":
			if ev.Response != nil && ev.Response.Usage != nil {
				u := ev.Response.Usage
				cached := 0
				if u.InputTokensDetails != nil {
					cached = u.InputTokensDetails.CachedTokens
				}
				reasoning := 0
				if u.OutputTokensDetails != nil {
					reasoning = u.OutputTokensDetails.ReasoningTokens
				}
				uncachedIn := u.InputTokens - cached
				if uncachedIn < 0 {
					uncachedIn = u.InputTokens
				}
				out <- StreamEvent{
					Type: EventUsage,
					Usage: &Usage{
						InputTokens:     uncachedIn,
						OutputTokens:    u.OutputTokens,
						CacheReadTokens: cached,
						ReasoningTokens: reasoning,
					},
				}
			}
			stopReason := "end_turn"
			if ev.Type == "response.incomplete" {
				stopReason = "max_tokens"
			} else if hadToolCalls {
				stopReason = "tool_use"
			}
			out <- StreamEvent{Type: EventStop, StopReason: stopReason}
			return
		case "response.failed", "error":
			msg := "openai responses error"
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			} else if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
				msg = ev.Response.Error.Message
			}
			out <- StreamEvent{Type: EventError, Err: fmt.Errorf("openai responses: %s", msg)}
			return
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		out <- StreamEvent{Type: EventError, Err: err}
	}
}
