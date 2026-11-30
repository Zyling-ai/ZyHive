// Anthropic LLM client — streams messages via the Anthropic Messages API.
// Reference: pi-ai/dist/providers/anthropic.js (streamAnthropic function)
//
// Key implementation notes from the reference:
//  - Uses @anthropic-ai/sdk under the hood; we replicate the HTTP layer directly.
//  - Supports prompt caching via cache_control blocks (ephemeral, 5m or 1h TTL).
//  - Tool names are normalised to Claude Code canonical casing (see claudeCodeTools list).
//  - SSE events to handle: content_block_start, content_block_delta, message_delta, message_stop.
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

const anthropicAPIBaseDefault = "https://api.anthropic.com/v1"
const anthropicVersion = "2023-06-01"

// AnthropicClient implements Client for the Anthropic Messages API.
type AnthropicClient struct {
	httpClient *http.Client
	baseURL    string // 自定义转发地址，空则用官方默认
}

// NewAnthropicClient creates a new Anthropic streaming client.
// baseURL 为空时使用官方地址 https://api.anthropic.com/v1
// 支持自定义转发地址（国内用户可配置代理，解决 403 地区限制问题）
func NewAnthropicClient(baseURL string) *AnthropicClient {
	if baseURL == "" {
		baseURL = anthropicAPIBaseDefault
	}
	baseURL = strings.TrimRight(baseURL, "/")
	// 兼容用户填 https://api.anthropic.com（缺少 /v1）的情况
	if !strings.HasSuffix(baseURL, "/v1") && !strings.Contains(baseURL, "/v1/") {
		baseURL = baseURL + "/v1"
	}
	return &AnthropicClient{httpClient: newStreamingHTTPClient(), baseURL: baseURL}
}

// Stream sends a streaming Messages API request and emits events.
// Reference: anthropic.js → streamAnthropic → client.messages.stream()
// 使用带超时/重试的 HTTP client；流式读取增加 keepalive 心跳检测。
func (c *AnthropicClient) Stream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error) {
	body, err := buildAnthropicRequest(req)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}

	makeReq := func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, "POST",
			c.baseURL+"/messages", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("x-api-key", req.APIKey)
		httpReq.Header.Set("anthropic-version", anthropicVersion)
		httpReq.Header.Set("anthropic-beta", "extended-cache-ttl-2025-04-11")
		for _, h := range req.BetaHeaders {
			existing := httpReq.Header.Get("anthropic-beta")
			httpReq.Header.Set("anthropic-beta", existing+","+h)
		}
		return httpReq, nil
	}

	resp, err := doWithRetry(ctx, c.httpClient, makeReq)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	if resp.StatusCode != 200 {
		defer resp.Body.Close()
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("anthropic api error: status %d: %s", resp.StatusCode, string(errBody))
	}

	events := make(chan StreamEvent, 32)
	go func() {
		defer close(events)
		defer resp.Body.Close()
		// 用 keepaliveReader 包装 body：超过 streamKeepaliveTimeout 无数据则取消 context
		keepCtx, keepCancel := context.WithCancel(ctx)
		defer keepCancel()
		kr := newKeepaliveReader(resp.Body, streamKeepaliveTimeout, keepCancel)
		defer kr.Stop()
		parseAnthropicSSE(keepCtx, kr, events)
	}()

	return events, nil
}

// buildAnthropicRequest converts our generic ChatRequest to Anthropic JSON.
// sanitizeContentBlocks walks a JSON content array and replaces any
// text blocks with empty "text" field with a single space, preventing
// the Anthropic "text content blocks must be non-empty" 400 error.
func sanitizeContentBlocks(raw json.RawMessage) json.RawMessage {
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return raw
	}
	changed := false
	for i, b := range blocks {
		var probe struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(b, &probe); err != nil {
			continue
		}
		if probe.Type == "text" && strings.TrimSpace(probe.Text) == "" {
			// Replace the whole block with a minimal valid non-whitespace one
			if nb, err := json.Marshal(map[string]any{"type": "text", "text": "."}); err == nil {
				blocks[i] = nb
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(blocks)
	if err != nil {
		return raw
	}
	return out
}

func buildAnthropicRequest(req *ChatRequest) ([]byte, error) {
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = 16000
	}

	// Normalise message content: Anthropic requires content to be a non-empty list
	// with no empty text blocks ("text content blocks must be non-empty").
	// Handled cases:
	//   null / empty bytes  → [{"type":"text","text":" "}]
	//   "" (JSON string)    → [{"type":"text","text":"<value or space>"}]
	//   "[]" (empty array)  → [{"type":"text","text":" "}]
	//   array with "" text  → replace "" with " " in each text block
	messages := make([]ChatMessage, len(req.Messages))
	for i, m := range req.Messages {
		messages[i] = m
		content := m.Content
		if len(content) == 0 {
			messages[i].Content = []byte(`[{"type":"text","text":"."}]`)
			continue
		}
		switch content[0] {
		case '"':
			// JSON string — unwrap and wrap in block array
			var s string
			if err := json.Unmarshal(content, &s); err == nil {
				if strings.TrimSpace(s) == "" {
					s = "." // prevent whitespace-only text block
				}
				block := []map[string]any{{"type": "text", "text": s}}
				if b, err := json.Marshal(block); err == nil {
					messages[i].Content = b
				}
			}
		case 'n': // null
			messages[i].Content = []byte(`[{"type":"text","text":"."}]`)
		case '[':
			if string(content) == "[]" {
				// Empty array — replace with minimal text block
				messages[i].Content = []byte(`[{"type":"text","text":"."}]`)
			} else {
				// Non-empty array: sanitise any empty text blocks in-place
				messages[i].Content = sanitizeContentBlocks(content)
			}
		}
		// '{' (bare object) and other cases: leave as-is
	}

	payload := map[string]any{
		"model":      normaliseAnthropicModel(req.Model),
		"max_tokens": maxTokens,
		"stream":     true,
		"messages":   messages,
	}

	enableCache := !strings.EqualFold(strings.TrimSpace(req.CacheRetention), "none")
	cacheControl := func() map[string]any {
		cc := map[string]any{"type": "ephemeral"}
		if strings.EqualFold(strings.TrimSpace(req.CacheRetention), "long") {
			cc["ttl"] = "1h"
		}
		return cc
	}

	// Structured system prompt with explicit prompt caching breakpoint on the stable prefix.
	var sysBlocks []map[string]any
	if req.SystemStable != "" || req.SystemDynamic != "" {
		if strings.TrimSpace(req.SystemStable) != "" {
			blk := map[string]any{"type": "text", "text": req.SystemStable}
			if enableCache {
				blk["cache_control"] = cacheControl()
			}
			sysBlocks = append(sysBlocks, blk)
		}
		if strings.TrimSpace(req.SystemDynamic) != "" {
			sysBlocks = append(sysBlocks, map[string]any{"type": "text", "text": req.SystemDynamic})
		}
	} else if strings.TrimSpace(req.System) != "" {
		blk := map[string]any{"type": "text", "text": req.System}
		if enableCache {
			blk["cache_control"] = cacheControl()
		}
		sysBlocks = append(sysBlocks, blk)
	}
	if len(sysBlocks) > 0 {
		payload["system"] = sysBlocks
	}

	// Mark the last tool definition with cache_control so tool schemas are cached across turns.
	if len(req.Tools) > 0 {
		if enableCache {
			toolsPayload := make([]map[string]any, len(req.Tools))
			for i, t := range req.Tools {
				entry := map[string]any{
					"name":         t.Name,
					"description":  t.Description,
					"input_schema": t.InputSchema,
				}
				if i == len(req.Tools)-1 {
					entry["cache_control"] = cacheControl()
				}
				toolsPayload[i] = entry
			}
			payload["tools"] = toolsPayload
		} else {
			payload["tools"] = req.Tools
		}
	}

	// Mark the final content block of the last user message for multi-turn KV cache hits.
	if enableCache && len(messages) >= 2 {
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].Role == "user" {
				messages[i].Content = attachCacheControlToLastBlock(messages[i].Content, cacheControl())
				break
			}
		}
	}

	// Extended thinking support when requested via ThinkingBudget or ReasoningEffort.
	if budget := anthropicThinkingBudget(req); budget > 0 {
		if maxTokens <= budget {
			maxTokens = budget + 4096
			payload["max_tokens"] = maxTokens
		}
		payload["thinking"] = map[string]any{
			"type":          "enabled",
			"budget_tokens": budget,
		}
	}

	return json.Marshal(payload)
}

func anthropicThinkingBudget(req *ChatRequest) int {
	if req.ThinkingBudget > 0 {
		if req.ThinkingBudget < 1024 {
			return 1024
		}
		return req.ThinkingBudget
	}
	switch strings.ToLower(strings.TrimSpace(req.ReasoningEffort)) {
	case "low":
		return 2048
	case "medium":
		return 6144
	case "high":
		return 16384
	default:
		return 0
	}
}

func attachCacheControlToLastBlock(raw json.RawMessage, cc map[string]any) json.RawMessage {
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) == 0 {
		return raw
	}
	blocks[len(blocks)-1]["cache_control"] = cc
	out, err := json.Marshal(blocks)
	if err != nil {
		return raw
	}
	return out
}

// normaliseAnthropicModel strips the "anthropic/" provider prefix.
func normaliseAnthropicModel(model string) string {
	return strings.TrimPrefix(model, "anthropic/")
}

// parseAnthropicSSE reads the SSE stream and sends events to the channel.
// Reference: anthropic.js → anthropicStream event handlers
//
// SSE event flow:
//   message_start           → (ignore, metadata)
//   content_block_start     → text block or tool_use block begins
//   content_block_delta     → text_delta or input_json_delta
//   content_block_stop      → block complete
//   message_delta           → stop_reason + usage
//   message_stop            → stream end
func parseAnthropicSSE(ctx context.Context, body io.Reader, events chan<- StreamEvent) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 512*1024), 512*1024)

	var (
		currentBlockType string // "text" | "tool_use"
		currentToolID    string
		currentToolName  string
		toolInputBuf     strings.Builder
	)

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
		data := line[6:]
		if data == "[DONE]" {
			return
		}

		var event struct {
			Type  string          `json:"type"`
			Index int             `json:"index"`
			Delta json.RawMessage `json:"delta"`
			Usage json.RawMessage `json:"usage"`
			// message_start → contains input & prompt cache token counts
			Message struct {
				Usage struct {
					InputTokens              int `json:"input_tokens"`
					CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
					CacheReadInputTokens     int `json:"cache_read_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			// content_block_start
			ContentBlock struct {
				Type  string `json:"type"`
				ID    string `json:"id"`
				Name  string `json:"name"`
			} `json:"content_block"`
			// error event
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}

		switch event.Type {
		case "message_start":
			// Emit input + prompt cache token counts from message_start
			u := event.Message.Usage
			if u.InputTokens > 0 || u.CacheReadInputTokens > 0 || u.CacheCreationInputTokens > 0 {
				events <- StreamEvent{
					Type: EventUsage,
					Usage: &Usage{
						InputTokens:      u.InputTokens,
						CacheReadTokens:  u.CacheReadInputTokens,
						CacheWriteTokens: u.CacheCreationInputTokens,
					},
				}
			}

		case "content_block_start":
			currentBlockType = event.ContentBlock.Type
			if currentBlockType == "tool_use" {
				currentToolID = event.ContentBlock.ID
				currentToolName = event.ContentBlock.Name
				toolInputBuf.Reset()
			}

		case "content_block_delta":
			var delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
			}
			if err := json.Unmarshal(event.Delta, &delta); err != nil {
				continue
			}
			switch delta.Type {
			case "text_delta":
				events <- StreamEvent{Type: EventTextDelta, Text: delta.Text}
			case "thinking_delta":
				events <- StreamEvent{Type: EventThinkingDelta, Text: delta.Thinking}
			case "input_json_delta":
				toolInputBuf.WriteString(delta.PartialJSON)
				events <- StreamEvent{Type: EventToolDelta, ToolDelta: delta.PartialJSON}
			}

		case "content_block_stop":
			if currentBlockType == "tool_use" {
				input := toolInputBuf.String()
				if input == "" {
					input = "{}" // ensure valid JSON — empty RawMessage causes marshal failures
				}
				events <- StreamEvent{
					Type: EventToolCall,
					ToolCall: &ToolCall{
						ID:    currentToolID,
						Name:  currentToolName,
						Input: json.RawMessage(input),
					},
				}
			}
			currentBlockType = ""

		case "message_delta":
			// Anthropic 的 message_delta 结构:
			//   { "type":"message_delta",
			//     "delta":{"stop_reason":"end_turn", "stop_sequence":null, ...},
			//     "usage":{"input_tokens":9, "output_tokens":4, ...} }
			// 注意: output_tokens 在顶层 usage 里, 不在 delta 里.
			// 之前误从 event.Delta 解析 usage 一直拿不到数据 → 所有对话 output=0.
			var delta struct {
				StopReason string `json:"stop_reason"`
			}
			if err := json.Unmarshal(event.Delta, &delta); err == nil {
				// stop_reason 正确获取
			}
			// 从顶层 usage 字段解析 output_tokens
			if len(event.Usage) > 0 {
				var u struct {
					OutputTokens int `json:"output_tokens"`
				}
				if err := json.Unmarshal(event.Usage, &u); err == nil && u.OutputTokens > 0 {
					events <- StreamEvent{Type: EventUsage, Usage: &Usage{OutputTokens: u.OutputTokens}}
				}
			}
			events <- StreamEvent{Type: EventStop, StopReason: delta.StopReason}

		case "message_stop":
			return

		case "error":
			msg := event.Error.Message
			if msg == "" {
				msg = event.Error.Type
			}
			if msg == "" {
				msg = "unknown Anthropic error"
			}
			events <- StreamEvent{Type: EventError, Err: fmt.Errorf("anthropic: %s", msg)}
			return
		}
	}
}
