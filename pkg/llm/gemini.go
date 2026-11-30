// pkg/llm/gemini.go — Native Google Gemini GenerateContent SSE streaming client.
//
// Supports:
//   - Gemini 2.5 / 3 / 4 models via v1beta/models/{model}:streamGenerateContent?alt=sse
//   - System instructions (systemInstruction)
//   - Multi-turn text, base64 inlineData images, functionCall & functionResponse
//   - Native Thinking / Thought streaming (part.thought -> EventThinkingDelta)
//   - thinkingConfig derived from ChatRequest.ReasoningEffort / ThinkingBudget
//   - Full usageMetadata (prompt, candidates, cachedContent, thoughts tokens)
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

const geminiDefaultBase = "https://generativelanguage.googleapis.com/v1beta"

// GeminiClient implements Client for the native Google Gemini API.
type GeminiClient struct {
	httpClient *http.Client
	clientErr  error
	baseURL    string
}

// NewGeminiClient constructs a native Google Gemini streaming client.
func NewGeminiClient(baseURL string) *GeminiClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = geminiDefaultBase
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(baseURL, "/v1beta") && !strings.HasSuffix(baseURL, "/v1") {
		baseURL += "/v1beta"
	}
	client, err := NewProviderHTTPClient("gemini", baseURL, 0)
	return &GeminiClient{
		httpClient: client,
		clientErr:  err,
		baseURL:    baseURL,
	}
}

func (c *GeminiClient) Stream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error) {
	if c.clientErr != nil {
		return nil, fmt.Errorf("invalid gemini endpoint: %w", c.clientErr)
	}
	if c.httpClient == nil {
		return nil, fmt.Errorf("gemini HTTP client unavailable")
	}
	model := normaliseGeminiModel(req.Model)
	body, err := buildGeminiRequest(req)
	if err != nil {
		return nil, fmt.Errorf("build gemini request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", c.baseURL, model)
	makeReq := func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		// Pass API key via header instead of query string so secrets never appear in URLs/logs.
		httpReq.Header.Set("x-goog-api-key", req.APIKey)
		return httpReq, nil
	}

	resp, err := doWithRetry(ctx, c.httpClient, makeReq)
	if err != nil {
		return nil, fmt.Errorf("gemini http request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("gemini api error: status %d: %s", resp.StatusCode, string(errBody))
	}

	events := make(chan StreamEvent, 32)
	go func() {
		defer close(events)
		defer resp.Body.Close()
		keepCtx, keepCancel := context.WithCancel(ctx)
		defer keepCancel()
		kr := newKeepaliveReader(resp.Body, streamKeepaliveTimeout, keepCancel)
		defer kr.Stop()
		parseGeminiSSE(keepCtx, kr, events)
	}()
	return events, nil
}

func normaliseGeminiModel(model string) string {
	m := strings.TrimSpace(model)
	m = strings.TrimPrefix(m, "gemini/")
	m = strings.TrimPrefix(m, "google/")
	m = strings.TrimPrefix(m, "models/")
	return m
}

func buildGeminiRequest(req *ChatRequest) ([]byte, error) {
	payload := map[string]any{}

	if sys := strings.TrimSpace(req.EffectiveSystem()); sys != "" {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": sys}},
		}
	}

	// Build a lookup from tool_use_id -> tool_name so tool_result messages can
	// populate Gemini's required functionResponse.name field.
	toolIDToName := make(map[string]string)
	for _, m := range req.Messages {
		if m.Role != "assistant" || len(m.Content) == 0 || m.Content[0] != '[' {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(m.Content, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "tool_use" && b.ID != "" && b.Name != "" {
					toolIDToName[b.ID] = b.Name
				}
			}
		}
	}

	contents := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parts := convertMessageToGeminiParts(m.Content, toolIDToName)
		if len(parts) == 0 {
			continue
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": parts,
		})
	}
	payload["contents"] = contents

	if len(req.Tools) > 0 {
		decls := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			decl := map[string]any{
				"name":        t.Name,
				"description": t.Description,
			}
			if cleaned := cleanSchemaForGemini(t.InputSchema); cleaned != nil {
				decl["parameters"] = cleaned
			}
			decls = append(decls, decl)
		}
		payload["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}

	genCfg := map[string]any{}
	if req.MaxTokens > 0 {
		genCfg["maxOutputTokens"] = req.MaxTokens
	}
	if tc := buildGeminiThinkingConfig(req); tc != nil {
		genCfg["thinkingConfig"] = tc
	}
	if len(genCfg) > 0 {
		payload["generationConfig"] = genCfg
	}

	return json.Marshal(payload)
}

func buildGeminiThinkingConfig(req *ChatRequest) map[string]any {
	caps := LookupModel(req.Model)
	if !caps.SupportsThinking && req.ThinkingBudget == 0 && req.ReasoningEffort == "" {
		return nil
	}
	if req.ThinkingBudget > 0 {
		return map[string]any{
			"includeThoughts": true,
			"thinkingBudget":  req.ThinkingBudget,
		}
	}
	switch strings.ToLower(strings.TrimSpace(req.ReasoningEffort)) {
	case "none":
		return map[string]any{"thinkingBudget": 0}
	case "low":
		return map[string]any{"includeThoughts": true, "thinkingBudget": 1024}
	case "medium":
		return map[string]any{"includeThoughts": true, "thinkingBudget": 4096}
	case "high":
		return map[string]any{"includeThoughts": true, "thinkingBudget": 16384}
	default:
		if caps.SupportsThinking {
			return map[string]any{"includeThoughts": true}
		}
		return nil
	}
}

func convertMessageToGeminiParts(raw json.RawMessage, toolIDToName map[string]string) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return []map[string]any{{"text": s}}
		}
		return nil
	}
	if raw[0] != '[' {
		return []map[string]any{{"text": string(raw)}}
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
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return []map[string]any{{"text": string(raw)}}
	}

	parts := make([]map[string]any, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, map[string]any{"text": b.Text})
			}
		case "image":
			if b.Source != nil && b.Source.Type == "base64" && b.Source.Data != "" {
				mt := b.Source.MediaType
				if mt == "" {
					mt = "image/png"
				}
				parts = append(parts, map[string]any{
					"inlineData": map[string]any{
						"mimeType": mt,
						"data":     b.Source.Data,
					},
				})
			}
		case "tool_use":
			args := map[string]any{}
			if len(b.Input) > 0 {
				_ = json.Unmarshal(b.Input, &args)
			}
			parts = append(parts, map[string]any{
				"functionCall": map[string]any{
					"name": b.Name,
					"args": args,
				},
			})
		case "tool_result":
			name := toolIDToName[b.ToolUseID]
			if name == "" {
				name = "tool"
			}
			var resultText string
			if len(b.Content) > 0 && b.Content[0] == '"' {
				_ = json.Unmarshal(b.Content, &resultText)
			} else {
				resultText = string(b.Content)
			}
			parts = append(parts, map[string]any{
				"functionResponse": map[string]any{
					"name": name,
					"response": map[string]any{
						"result": resultText,
					},
				},
			})
		}
	}
	return parts
}

// cleanSchemaForGemini strips JSON Schema keywords that Gemini's OpenAPI subset
// rejects (such as $schema and additionalProperties).
func cleanSchemaForGemini(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var obj any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	return stripUnsupportedGeminiSchemaKeys(obj)
}

func stripUnsupportedGeminiSchemaKeys(v any) any {
	switch node := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, val := range node {
			switch k {
			case "$schema", "additionalProperties", "default", "$id", "$defs", "definitions":
				continue
			default:
				out[k] = stripUnsupportedGeminiSchemaKeys(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(node))
		for i, elem := range node {
			out[i] = stripUnsupportedGeminiSchemaKeys(elem)
		}
		return out
	default:
		return v
	}
}

func parseGeminiSSE(ctx context.Context, body io.Reader, out chan<- StreamEvent) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 512*1024), 512*1024)

	var (
		callSeq       int
		lastUsage     *Usage
		finishReason  string
		hadToolCalls  bool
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
		data := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		if data == "" || data == "[DONE]" {
			continue
		}

		var chunk struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text         string `json:"text"`
						Thought      bool   `json:"thought"`
						FunctionCall *struct {
							Name string          `json:"name"`
							Args json.RawMessage `json:"args"`
						} `json:"functionCall"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
			UsageMetadata *struct {
				PromptTokenCount        int `json:"promptTokenCount"`
				CandidatesTokenCount    int `json:"candidatesTokenCount"`
				CachedContentTokenCount int `json:"cachedContentTokenCount"`
				ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
			} `json:"usageMetadata"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			out <- StreamEvent{Type: EventError, Err: fmt.Errorf("gemini: %s", chunk.Error.Message)}
			return
		}

		if chunk.UsageMetadata != nil {
			u := chunk.UsageMetadata
			uncachedPrompt := u.PromptTokenCount - u.CachedContentTokenCount
			if uncachedPrompt < 0 {
				uncachedPrompt = u.PromptTokenCount
			}
			lastUsage = &Usage{
				InputTokens:     uncachedPrompt,
				OutputTokens:    u.CandidatesTokenCount + u.ThoughtsTokenCount,
				CacheReadTokens: u.CachedContentTokenCount,
				ReasoningTokens: u.ThoughtsTokenCount,
			}
		}

		for _, cand := range chunk.Candidates {
			for _, part := range cand.Content.Parts {
				if part.FunctionCall != nil {
					callSeq++
					hadToolCalls = true
					args := part.FunctionCall.Args
					if len(args) == 0 {
						args = json.RawMessage(`{}`)
					}
					out <- StreamEvent{
						Type: EventToolCall,
						ToolCall: &ToolCall{
							ID:    fmt.Sprintf("gemini-call-%d", callSeq),
							Name:  part.FunctionCall.Name,
							Input: args,
						},
					}
					continue
				}
				if part.Text != "" {
					if part.Thought {
						out <- StreamEvent{Type: EventThinkingDelta, Text: part.Text}
					} else {
						out <- StreamEvent{Type: EventTextDelta, Text: part.Text}
					}
				}
			}
			if cand.FinishReason != "" {
				finishReason = cand.FinishReason
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		out <- StreamEvent{Type: EventError, Err: err}
		return
	}
	if lastUsage != nil && (lastUsage.InputTokens+lastUsage.OutputTokens+lastUsage.CacheReadTokens) > 0 {
		out <- StreamEvent{Type: EventUsage, Usage: lastUsage}
	}

	stop := "end_turn"
	switch strings.ToUpper(finishReason) {
	case "MAX_TOKENS":
		stop = "max_tokens"
	default:
		if hadToolCalls {
			stop = "tool_use"
		}
	}
	out <- StreamEvent{Type: EventStop, StopReason: stop}
}
