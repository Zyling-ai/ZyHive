package llm

import "strings"

// ModelCapabilities describes context limits, feature flags, and USD per 1M
// token pricing for a model family. Pricing is estimated for operator visibility
// and budget guarding, not an authoritative provider invoice.
type ModelCapabilities struct {
	ContextWindow       int     `json:"contextWindow"`
	MaxOutputTokens     int     `json:"maxOutputTokens"`
	SupportsTools       bool    `json:"supportsTools"`
	SupportsVision      bool    `json:"supportsVision"`
	SupportsThinking    bool    `json:"supportsThinking"`
	SupportsPromptCache bool    `json:"supportsPromptCache"`
	InputPer1M          float64 `json:"inputPer1M"`
	OutputPer1M         float64 `json:"outputPer1M"`
	CacheReadPer1M      float64 `json:"cacheReadPer1M"`
	CacheWritePer1M     float64 `json:"cacheWritePer1M"`
}

// CompactionThreshold returns a conservative token threshold at which session
// compaction should trigger for this model (~65% of context window, bounded
// between 24k and 160k so single turns remain responsive over SSE proxies).
func (c ModelCapabilities) CompactionThreshold() int {
	if c.ContextWindow <= 0 {
		return 50_000
	}
	t := int(float64(c.ContextWindow) * 0.65)
	if t < 24_000 {
		return 24_000
	}
	if t > 160_000 {
		return 160_000
	}
	return t
}

// LookupModel returns normalized capabilities and 2026 pricing metadata for a
// model identifier (with or without "provider/" prefix).
func LookupModel(model string) ModelCapabilities {
	id := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(id, "/"); idx >= 0 {
		id = id[idx+1:]
	}

	switch {
	// ── Anthropic Claude 4.x & 3.x ───────────────────────────────────────
	case strings.Contains(id, "claude-opus-4-6"), strings.Contains(id, "claude-opus-4.6"),
		strings.Contains(id, "claude-opus-4-5"), strings.Contains(id, "claude-opus-4.5"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 32_000,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 5.0, OutputPer1M: 25.0, CacheReadPer1M: 0.50, CacheWritePer1M: 6.25,
		}
	case strings.Contains(id, "claude-opus-4"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 32_000,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 15.0, OutputPer1M: 75.0, CacheReadPer1M: 1.50, CacheWritePer1M: 18.75,
		}
	case strings.Contains(id, "claude-sonnet-4"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 64_000,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.30, CacheWritePer1M: 3.75,
		}
	case strings.Contains(id, "claude-haiku-4"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 16_000,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 1.0, OutputPer1M: 5.0, CacheReadPer1M: 0.10, CacheWritePer1M: 1.25,
		}
	case strings.Contains(id, "claude-3-7-sonnet"), strings.Contains(id, "claude-3-5-sonnet"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 8_192,
			SupportsTools: true, SupportsVision: true, SupportsThinking: strings.Contains(id, "3-7"), SupportsPromptCache: true,
			InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.30, CacheWritePer1M: 3.75,
		}
	case strings.Contains(id, "claude-3-5-haiku"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 8_192,
			SupportsTools: true, SupportsVision: true, SupportsPromptCache: true,
			InputPer1M: 0.80, OutputPer1M: 4.0, CacheReadPer1M: 0.08, CacheWritePer1M: 1.0,
		}

	// ── Google Gemini 2.5 / 3 / 4 ────────────────────────────────────────
	case strings.Contains(id, "gemini-3") && strings.Contains(id, "flash"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.50, OutputPer1M: 3.0, CacheReadPer1M: 0.05, CacheWritePer1M: 0.50,
		}
	case strings.Contains(id, "gemini-3"), strings.Contains(id, "gemini-4"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 2.0, OutputPer1M: 12.0, CacheReadPer1M: 0.20, CacheWritePer1M: 2.0,
		}
	case strings.Contains(id, "gemini-2.5-pro"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 1.25, OutputPer1M: 10.0, CacheReadPer1M: 0.125, CacheWritePer1M: 1.25,
		}
	case strings.Contains(id, "gemini-2.5-flash-lite"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.10, OutputPer1M: 0.40, CacheReadPer1M: 0.01, CacheWritePer1M: 0.10,
		}
	case strings.Contains(id, "gemini-2.5-flash"), strings.Contains(id, "gemini-2.0-flash"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			SupportsTools: true, SupportsVision: true, SupportsThinking: strings.Contains(id, "2.5"), SupportsPromptCache: true,
			InputPer1M: 0.30, OutputPer1M: 2.50, CacheReadPer1M: 0.03, CacheWritePer1M: 0.30,
		}

	// ── OpenAI GPT-5 / 4.1 / o4 / o3 / 4o ────────────────────────────────
	case strings.Contains(id, "gpt-5-nano"):
		return ModelCapabilities{
			ContextWindow: 400_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.05, OutputPer1M: 0.40, CacheReadPer1M: 0.005, CacheWritePer1M: 0.05,
		}
	case strings.Contains(id, "gpt-5-mini"):
		return ModelCapabilities{
			ContextWindow: 400_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.25, OutputPer1M: 2.0, CacheReadPer1M: 0.025, CacheWritePer1M: 0.25,
		}
	case strings.Contains(id, "gpt-5"):
		return ModelCapabilities{
			ContextWindow: 400_000, MaxOutputTokens: 65_536,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 1.25, OutputPer1M: 10.0, CacheReadPer1M: 0.125, CacheWritePer1M: 1.25,
		}
	case strings.Contains(id, "gpt-4.1-mini"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsVision: true, SupportsPromptCache: true,
			InputPer1M: 0.40, OutputPer1M: 1.60, CacheReadPer1M: 0.10, CacheWritePer1M: 0.40,
		}
	case strings.Contains(id, "gpt-4.1-nano"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsVision: true, SupportsPromptCache: true,
			InputPer1M: 0.10, OutputPer1M: 0.40, CacheReadPer1M: 0.025, CacheWritePer1M: 0.10,
		}
	case strings.Contains(id, "gpt-4.1"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsVision: true, SupportsPromptCache: true,
			InputPer1M: 2.0, OutputPer1M: 8.0, CacheReadPer1M: 0.50, CacheWritePer1M: 2.0,
		}
	case strings.Contains(id, "o4-mini"), strings.Contains(id, "o3-mini"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 100_000,
			SupportsTools: true, SupportsVision: strings.Contains(id, "o4"), SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 1.10, OutputPer1M: 4.40, CacheReadPer1M: 0.275, CacheWritePer1M: 1.10,
		}
	case strings.HasPrefix(id, "o3"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 100_000,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 2.0, OutputPer1M: 8.0, CacheReadPer1M: 0.50, CacheWritePer1M: 2.0,
		}
	case strings.Contains(id, "gpt-4o-mini"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 16_384,
			SupportsTools: true, SupportsVision: true, SupportsPromptCache: true,
			InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadPer1M: 0.075, CacheWritePer1M: 0.15,
		}
	case strings.Contains(id, "gpt-4o"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 16_384,
			SupportsTools: true, SupportsVision: true, SupportsPromptCache: true,
			InputPer1M: 2.50, OutputPer1M: 10.0, CacheReadPer1M: 1.25, CacheWritePer1M: 2.50,
		}

	// ── DeepSeek V3 / R1 / Reasoner ──────────────────────────────────────
	case strings.Contains(id, "deepseek-reasoner"), strings.Contains(id, "deepseek-r1"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.55, OutputPer1M: 2.19, CacheReadPer1M: 0.14, CacheWritePer1M: 0.55,
		}
	case strings.Contains(id, "deepseek-chat"), strings.Contains(id, "deepseek-v3"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 16_384,
			SupportsTools: true, SupportsPromptCache: true,
			InputPer1M: 0.27, OutputPer1M: 1.10, CacheReadPer1M: 0.07, CacheWritePer1M: 0.27,
		}

	// ── Qwen3 / QwQ / Qwen 2.5 ───────────────────────────────────────────
	case strings.Contains(id, "qwen3"), strings.Contains(id, "qwq"):
		return ModelCapabilities{
			ContextWindow: 256_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.40, OutputPer1M: 1.60, CacheReadPer1M: 0.08, CacheWritePer1M: 0.40,
		}
	case strings.Contains(id, "qwen-max"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 8_192,
			SupportsTools: true, SupportsPromptCache: true,
			InputPer1M: 1.60, OutputPer1M: 6.40, CacheReadPer1M: 0.32, CacheWritePer1M: 1.60,
		}
	case strings.Contains(id, "qwen-plus"), strings.Contains(id, "qwen-turbo"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 8_192,
			SupportsTools: true, SupportsPromptCache: true,
			InputPer1M: 0.20, OutputPer1M: 0.60, CacheReadPer1M: 0.04, CacheWritePer1M: 0.20,
		}

	// ── Moonshot / Kimi K2 ───────────────────────────────────────────────
	case strings.Contains(id, "kimi-k2"):
		return ModelCapabilities{
			ContextWindow: 256_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsThinking: strings.Contains(id, "thinking") || strings.Contains(id, "k2.5"), SupportsPromptCache: true,
			InputPer1M: 0.60, OutputPer1M: 2.50, CacheReadPer1M: 0.15, CacheWritePer1M: 0.60,
		}
	case strings.Contains(id, "moonshot-v1-128k"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 8_192,
			SupportsTools: true,
			InputPer1M: 0.80, OutputPer1M: 0.80,
		}

	// ── Zhipu GLM-4.5+ / GLM-4 ───────────────────────────────────────────
	case strings.Contains(id, "glm-4.7"), strings.Contains(id, "glm-4.6"), strings.Contains(id, "glm-4.5"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 16_384,
			SupportsTools: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.60, OutputPer1M: 2.20, CacheReadPer1M: 0.11, CacheWritePer1M: 0.60,
		}
	case strings.Contains(id, "glm-4"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 8_192,
			SupportsTools: true,
			InputPer1M: 0.10, OutputPer1M: 0.10,
		}

	// ── Volcengine Ark / Doubao (火山方舟 / 豆包) ─────────────────────────
	case strings.Contains(id, "doubao-seed"), strings.Contains(id, "doubao-1-5-thinking"):
		return ModelCapabilities{
			ContextWindow: 256_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsVision: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.12, OutputPer1M: 0.30, CacheReadPer1M: 0.03, CacheWritePer1M: 0.12,
		}
	case strings.Contains(id, "doubao"):
		return ModelCapabilities{
			ContextWindow: 128_000, MaxOutputTokens: 16_384,
			SupportsTools: true, SupportsVision: strings.Contains(id, "vision"), SupportsPromptCache: true,
			InputPer1M: 0.11, OutputPer1M: 0.28, CacheReadPer1M: 0.03, CacheWritePer1M: 0.11,
		}

	// ── MiniMax M1 / M2 ──────────────────────────────────────────────────
	case strings.Contains(id, "minimax-m2"), strings.Contains(id, "minimax-m1"):
		return ModelCapabilities{
			ContextWindow: 1_000_000, MaxOutputTokens: 32_768,
			SupportsTools: true, SupportsThinking: true, SupportsPromptCache: true,
			InputPer1M: 0.30, OutputPer1M: 1.20, CacheReadPer1M: 0.03, CacheWritePer1M: 0.30,
		}
	case strings.Contains(id, "minimax"), strings.Contains(id, "abab"):
		return ModelCapabilities{
			ContextWindow: 200_000, MaxOutputTokens: 8_192,
			SupportsTools: true,
			InputPer1M: 0.15, OutputPer1M: 0.60,
		}
	}

	// Safe generic fallback for custom / local models.
	return ModelCapabilities{
		ContextWindow:   128_000,
		MaxOutputTokens: 16_384,
		SupportsTools:   true,
		InputPer1M:      1.0,
		OutputPer1M:     2.0,
		CacheReadPer1M:  0.25,
		CacheWritePer1M: 1.0,
	}
}

// EstimateUsageCost calculates estimated USD cost taking prompt cache read and
// write discounts into account.
func EstimateUsageCost(model string, u Usage) float64 {
	caps := LookupModel(model)
	cacheReadPrice := caps.CacheReadPer1M
	if cacheReadPrice <= 0 {
		cacheReadPrice = caps.InputPer1M
	}
	cacheWritePrice := caps.CacheWritePer1M
	if cacheWritePrice <= 0 {
		cacheWritePrice = caps.InputPer1M
	}

	// For providers where InputTokens excludes cached tokens (Anthropic) vs
	// includes them (OpenAI/Gemini): callers pass non-cached input in
	// InputTokens OR raw prompt tokens. Guard against negative uncached count.
	uncachedInput := u.InputTokens
	if uncachedInput < 0 {
		uncachedInput = 0
	}
	return (float64(uncachedInput)*caps.InputPer1M +
		float64(u.OutputTokens)*caps.OutputPer1M +
		float64(u.CacheReadTokens)*cacheReadPrice +
		float64(u.CacheWriteTokens)*cacheWritePrice) / 1_000_000
}

// IsOpenAIReasoningModel reports whether an OpenAI model requires
// max_completion_tokens and supports reasoning_effort instead of legacy max_tokens.
func IsOpenAIReasoningModel(model string) bool {
	id := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(id, "/"); idx >= 0 {
		id = id[idx+1:]
	}
	return strings.HasPrefix(id, "o1") ||
		strings.HasPrefix(id, "o3") ||
		strings.HasPrefix(id, "o4") ||
		strings.HasPrefix(id, "gpt-5")
}
