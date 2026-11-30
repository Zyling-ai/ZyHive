package llm

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestBuildAnthropicRequest_PromptCachingAndThinking(t *testing.T) {
	req := &ChatRequest{
		Model:           "anthropic/claude-sonnet-4-6",
		SystemStable:    "STABLE_INSTRUCTIONS",
		SystemDynamic:   "Current date: 2026-12-01",
		CacheRetention:  "long",
		ReasoningEffort: "medium",
		MaxTokens:       4096, // intentionally lower than medium thinking budget (6144)
		Tools: []ToolDef{
			{Name: "read", Description: "read file", InputSchema: json.RawMessage(`{"type":"object"}`)},
			{Name: "exec", Description: "run shell", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
		Messages: []ChatMessage{
			{Role: "user", Content: json.RawMessage(`"turn 1"`)},
			{Role: "assistant", Content: json.RawMessage(`"reply 1"`)},
			{Role: "user", Content: json.RawMessage(`"turn 2"`)},
		},
	}

	raw, err := buildAnthropicRequest(req)
	if err != nil {
		t.Fatalf("buildAnthropicRequest: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}

	// Thinking enabled & max_tokens raised above budget_tokens
	thinking, ok := payload["thinking"].(map[string]any)
	if !ok || thinking["type"] != "enabled" || int(thinking["budget_tokens"].(float64)) != 6144 {
		t.Fatalf("unexpected thinking config: %+v", payload["thinking"])
	}
	if int(payload["max_tokens"].(float64)) <= 6144 {
		t.Fatalf("max_tokens=%v should exceed thinking budget 6144", payload["max_tokens"])
	}

	// System split: block 0 cached with 1h ttl, block 1 uncached
	sysBlocks, ok := payload["system"].([]any)
	if !ok || len(sysBlocks) != 2 {
		t.Fatalf("expected 2 system blocks, got %+v", payload["system"])
	}
	b0 := sysBlocks[0].(map[string]any)
	cc0, ok := b0["cache_control"].(map[string]any)
	if !ok || cc0["type"] != "ephemeral" || cc0["ttl"] != "1h" {
		t.Fatalf("expected 1h ephemeral cache_control on stable system block: %+v", b0)
	}
	b1 := sysBlocks[1].(map[string]any)
	if _, hasCC := b1["cache_control"]; hasCC {
		t.Fatalf("dynamic system block should not have cache_control: %+v", b1)
	}

	// Last tool gets cache_control
	toolsArr := payload["tools"].([]any)
	if _, hasCC := toolsArr[0].(map[string]any)["cache_control"]; hasCC {
		t.Fatalf("first tool should not have cache_control")
	}
	if _, hasCC := toolsArr[1].(map[string]any)["cache_control"]; !hasCC {
		t.Fatalf("last tool should have cache_control")
	}

	// Last user message block gets cache_control
	msgs := payload["messages"].([]any)
	lastUser := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if _, hasCC := lastUser["cache_control"]; !hasCC {
		t.Fatalf("expected cache_control on last user message block: %+v", lastUser)
	}
}

func TestParseAnthropicSSE_CacheTokenUsage(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"message_start","message":{"usage":{"input_tokens":120,"cache_creation_input_tokens":800,"cache_read_input_tokens":2400}}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hello"}}`,
		`data: {"type":"content_block_stop","index":1}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":45}}`,
		`data: {"type":"message_stop"}`,
	}, "\n")

	ch := make(chan StreamEvent, 16)
	parseAnthropicSSE(context.Background(), strings.NewReader(sse), ch)
	close(ch)

	var gotThinking, gotText string
	var gotIn, gotOut, gotCacheRead, gotCacheWrite int
	for ev := range ch {
		switch ev.Type {
		case EventThinkingDelta:
			gotThinking += ev.Text
		case EventTextDelta:
			gotText += ev.Text
		case EventUsage:
			gotIn += ev.Usage.InputTokens
			gotOut += ev.Usage.OutputTokens
			gotCacheRead += ev.Usage.CacheReadTokens
			gotCacheWrite += ev.Usage.CacheWriteTokens
		}
	}
	if gotThinking != "step 1" || gotText != "hello" {
		t.Fatalf("thinking=%q text=%q", gotThinking, gotText)
	}
	if gotIn != 120 || gotOut != 45 || gotCacheRead != 2400 || gotCacheWrite != 800 {
		t.Fatalf("usage in=%d out=%d cacheRead=%d cacheWrite=%d", gotIn, gotOut, gotCacheRead, gotCacheWrite)
	}
}

func TestGeminiBuildAndParseSSE(t *testing.T) {
	req := &ChatRequest{
		Model:           "gemini/gemini-2.5-pro",
		SystemStable:    "You are helpful.",
		ReasoningEffort: "high",
		Tools: []ToolDef{
			{
				Name:        "search",
				Description: "search web",
				InputSchema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"properties":{"q":{"type":"string"}}}`),
			},
		},
		Messages: []ChatMessage{
			{Role: "user", Content: json.RawMessage(`"find news"`)},
			{Role: "assistant", Content: json.RawMessage(`[{"type":"tool_use","id":"call-1","name":"search","input":{"q":"ai"}}]`)},
			{Role: "user", Content: json.RawMessage(`[{"type":"tool_result","tool_use_id":"call-1","content":"found 3 items"}]`)},
		},
	}

	raw, err := buildGeminiRequest(req)
	if err != nil {
		t.Fatalf("buildGeminiRequest: %v", err)
	}
	if strings.Contains(string(raw), "$schema") || strings.Contains(string(raw), "additionalProperties") {
		t.Fatalf("unsupported schema keys not stripped: %s", string(raw))
	}
	if !strings.Contains(string(raw), `"thinkingBudget":16384`) {
		t.Fatalf("expected high thinking budget in request: %s", string(raw))
	}

	sse := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"let me think","thought":true}]}}]}`,
		`data: {"candidates":[{"content":{"parts":[{"text":"Answer!"},{"functionCall":{"name":"search","args":{"q":"zyhive"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":500,"candidatesTokenCount":30,"cachedContentTokenCount":300,"thoughtsTokenCount":20}}`,
	}, "\n")

	ch := make(chan StreamEvent, 16)
	parseGeminiSSE(context.Background(), strings.NewReader(sse), ch)
	close(ch)

	var thinking, text string
	var toolCalls []ToolCall
	var usage *Usage
	var stop string
	for ev := range ch {
		switch ev.Type {
		case EventThinkingDelta:
			thinking += ev.Text
		case EventTextDelta:
			text += ev.Text
		case EventToolCall:
			toolCalls = append(toolCalls, *ev.ToolCall)
		case EventUsage:
			usage = ev.Usage
		case EventStop:
			stop = ev.StopReason
		}
	}
	if thinking != "let me think" || text != "Answer!" {
		t.Fatalf("thinking=%q text=%q", thinking, text)
	}
	if len(toolCalls) != 1 || toolCalls[0].Name != "search" || stop != "tool_use" {
		t.Fatalf("toolCalls=%+v stop=%q", toolCalls, stop)
	}
	if usage == nil || usage.InputTokens != 200 || usage.CacheReadTokens != 300 || usage.OutputTokens != 50 || usage.ReasoningTokens != 20 {
		t.Fatalf("unexpected gemini usage: %+v", usage)
	}
}

func TestOpenAIReasoningAndResponsesAPI(t *testing.T) {
	// 1. Chat Completions body for GPT-5 uses max_completion_tokens + developer role + reasoning_effort
	body, err := buildOpenAIRequestBody(&ChatRequest{
		Model:           "openai/gpt-5",
		SystemStable:    "Be concise.",
		MaxTokens:       2048,
		ReasoningEffort: "high",
		Messages:        []ChatMessage{{Role: "user", Content: json.RawMessage(`"hi"`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"max_completion_tokens":2048`) || strings.Contains(s, `"max_tokens"`) {
		t.Fatalf("expected max_completion_tokens for gpt-5, got %s", s)
	}
	if !strings.Contains(s, `"reasoning_effort":"high"`) || !strings.Contains(s, `"role":"developer"`) {
		t.Fatalf("expected reasoning_effort and developer role, got %s", s)
	}

	// 2. OpenAI-compat SSE parses reasoning_content + cached_tokens
	compatSSE := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning_content":"chain"}}]}`,
		`data: {"choices":[{"delta":{"content":"final"},"finish_reason":"stop"}]}`,
		`data: {"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":800},"completion_tokens_details":{"reasoning_tokens":30}}}`,
		`data: [DONE]`,
	}, "\n")
	ch := make(chan StreamEvent, 16)
	defaultParseOpenAISSE(context.Background(), strings.NewReader(compatSSE), ch)
	close(ch)

	var think, text string
	var u *Usage
	for ev := range ch {
		if ev.Type == EventThinkingDelta {
			think += ev.Text
		}
		if ev.Type == EventTextDelta {
			text += ev.Text
		}
		if ev.Type == EventUsage {
			u = ev.Usage
		}
	}
	if think != "chain" || text != "final" || u == nil || u.InputTokens != 200 || u.CacheReadTokens != 800 || u.ReasoningTokens != 30 {
		t.Fatalf("compat parse mismatch think=%q text=%q usage=%+v", think, text, u)
	}

	// 3. Responses API SSE
	respSSE := strings.Join([]string{
		`data: {"type":"response.reasoning_summary_text.delta","delta":"thinking..."}`,
		`data: {"type":"response.output_text.delta","delta":"hello world"}`,
		`data: {"type":"response.output_item.added","item":{"id":"item_1","type":"function_call","call_id":"fc_1","name":"read"}}`,
		`data: {"type":"response.function_call_arguments.delta","item_id":"item_1","delta":"{\"path\":\"a.md\"}"}`,
		`data: {"type":"response.output_item.done","item":{"id":"item_1","type":"function_call","call_id":"fc_1","name":"read","arguments":"{\"path\":\"a.md\"}"}}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":600,"output_tokens":40,"input_tokens_details":{"cached_tokens":400},"output_tokens_details":{"reasoning_tokens":15}}}}`,
	}, "\n")
	rch := make(chan StreamEvent, 16)
	parseOpenAIResponsesSSE(context.Background(), strings.NewReader(respSSE), rch)
	close(rch)

	var rThink, rText, rStop string
	var rCalls []ToolCall
	var rUsage *Usage
	for ev := range rch {
		switch ev.Type {
		case EventThinkingDelta:
			rThink += ev.Text
		case EventTextDelta:
			rText += ev.Text
		case EventToolCall:
			rCalls = append(rCalls, *ev.ToolCall)
		case EventUsage:
			rUsage = ev.Usage
		case EventStop:
			rStop = ev.StopReason
		}
	}
	if rThink != "thinking..." || rText != "hello world" || len(rCalls) != 1 || rCalls[0].ID != "fc_1" || rStop != "tool_use" {
		t.Fatalf("responses parse mismatch think=%q text=%q calls=%+v stop=%q", rThink, rText, rCalls, rStop)
	}
	if rUsage == nil || rUsage.InputTokens != 200 || rUsage.CacheReadTokens != 400 || rUsage.ReasoningTokens != 15 {
		t.Fatalf("unexpected responses usage: %+v", rUsage)
	}
}

func TestCatalogAndCacheDiscountPricing(t *testing.T) {
	caps := LookupModel("gemini/gemini-2.5-pro")
	if caps.ContextWindow != 1_000_000 || !caps.SupportsThinking || !caps.SupportsVision {
		t.Fatalf("unexpected gemini-2.5-pro caps: %+v", caps)
	}
	if caps.CompactionThreshold() != 160_000 {
		t.Fatalf("expected 160k compaction cap for 1M model, got %d", caps.CompactionThreshold())
	}

	// Claude Sonnet 4: $3/M uncached input, $0.30/M cache read, $15/M output
	cost := EstimateUsageCost("anthropic/claude-sonnet-4-6", Usage{
		InputTokens:     100_000, // $0.30
		CacheReadTokens: 900_000, // $0.27
		OutputTokens:    100_000, // $1.50
	})
	if math.Abs(cost-2.07) > 0.001 {
		t.Fatalf("cost=%.6f, want 2.07", cost)
	}
}
