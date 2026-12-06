// Package llm provides provider-agnostic LLM streaming clients, capability
// metadata, prompt caching, reasoning/thinking support, and retry/throttling.
package llm

import (
	"context"
	"encoding/json"
	"strings"
)

// ---- Request types --------------------------------------------------------

// ChatRequest is the provider-agnostic request format.
type ChatRequest struct {
	Model     string        `json:"model"`
	System    string        `json:"system,omitempty"`
	Messages  []ChatMessage `json:"messages"`
	Tools     []ToolDef     `json:"tools,omitempty"`
	MaxTokens int           `json:"max_tokens,omitempty"`
	APIKey    string        `json:"-"`

	// Structured system prompt split for optimal prefix/prompt caching.
	// Providers with explicit cache breakpoints (e.g. Anthropic) place a cache
	// boundary at the end of SystemStable and leave SystemDynamic uncached.
	// Providers without explicit breakpoints concatenate SystemStable + SystemDynamic.
	SystemStable  string `json:"-"`
	SystemDynamic string `json:"-"`

	// Prompt caching retention hint: "" (default "short") | "none" | "short" | "long"
	CacheRetention string `json:"-"`

	// Reasoning / extended thinking controls (provider-normalized):
	// "" (provider default) | "none" | "low" | "medium" | "high"
	ReasoningEffort string `json:"-"`
	// Optional explicit thinking token budget (used by Anthropic / Gemini).
	ThinkingBudget int `json:"-"`

	// Extra beta headers (Anthropic)
	BetaHeaders []string `json:"-"`
}

// EffectiveSystem returns the complete system prompt string by combining
// SystemStable and SystemDynamic when present, falling back to System.
func (r *ChatRequest) EffectiveSystem() string {
	if r.SystemStable != "" || r.SystemDynamic != "" {
		if r.SystemStable == "" {
			return r.SystemDynamic
		}
		if r.SystemDynamic == "" {
			return r.SystemStable
		}
		return r.SystemStable + "\n\n" + r.SystemDynamic
	}
	return r.System
}

// ChatMessage is one turn in the conversation history.
type ChatMessage struct {
	Role    string          `json:"role"` // "user" | "assistant"
	Content json.RawMessage `json:"content"`
}

// ToolDef describes a tool the model can invoke.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// ToolCall is a single tool invocation returned by the model.
type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// ToolResult is the output of executing a tool.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error"`
}

// ---- Response / stream types ----------------------------------------------

// StreamEventType discriminates streaming events.
type StreamEventType string

const (
	EventStart         StreamEventType = "start"
	EventTextDelta     StreamEventType = "text_delta"
	EventThinkingDelta StreamEventType = "thinking_delta"
	EventToolCall      StreamEventType = "tool_call"
	EventToolDelta     StreamEventType = "tool_delta"
	EventUsage         StreamEventType = "usage"
	EventStop          StreamEventType = "stop"
	EventError         StreamEventType = "error"
)

// StreamEvent is one item emitted by the streaming LLM response.
type StreamEvent struct {
	Type StreamEventType `json:"type"`
	// text_delta / thinking_delta
	Text string `json:"text,omitempty"`
	// tool_call (complete) / tool_delta (partial input JSON)
	ToolCall  *ToolCall `json:"tool_call,omitempty"`
	ToolDelta string    `json:"tool_delta,omitempty"`
	// usage
	Usage *Usage `json:"usage,omitempty"`
	// stop
	StopReason string `json:"stop_reason,omitempty"`
	// error
	Err error `json:"-"`
}

// Usage holds token counts for a single API call.
type Usage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int `json:"reasoning_tokens,omitempty"`
}

// ---- Client interface -----------------------------------------------------

// Client is the provider-agnostic LLM streaming interface.
type Client interface {
	// Stream sends a request and returns a channel of events.
	// The channel is closed when the response is complete or an error occurs.
	Stream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error)
}

// NewClient returns the dedicated streaming client for the named provider.
// Empty baseURL uses each provider's official default endpoint.
func NewClient(provider, baseURL string) Client {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		return NewAnthropicClient(baseURL)
	case "openai":
		return NewOpenAIClient(baseURL)
	case "openai-responses":
		return NewOpenAIResponsesClient(baseURL)
	case "gemini", "google":
		return NewGeminiClient(baseURL)
	case "deepseek":
		return NewDeepSeekClient(baseURL)
	case "moonshot", "kimi":
		return NewMoonshotClient(baseURL)
	case "zhipu", "glm":
		return NewZhipuClient(baseURL)
	case "minimax":
		return NewMinimaxClient(baseURL)
	case "qwen", "dashscope":
		return NewQwenClient(baseURL)
	case "doubao", "ark", "volcengine":
		return NewDoubaoClient(baseURL)
	case "siliconflow":
		return NewSiliconFlowClient(baseURL)
	case "openrouter":
		return NewOpenRouterClient(baseURL)
	case "ollama":
		return NewOllamaClient(baseURL)
	default:
		return NewCustomClient(baseURL)
	}
}
