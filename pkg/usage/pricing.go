// pkg/usage/pricing.go — per-model cost estimation (USD per 1M tokens).
// Delegates to the unified 2026 model catalog in pkg/llm.
package usage

import "github.com/Zyling-ai/zyhive/pkg/llm"

// EstimateCost returns estimated cost in USD for the given token counts.
func EstimateCost(model string, inputTokens, outputTokens int) float64 {
	return llm.EstimateUsageCost(model, llm.Usage{
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	})
}

// EstimateCostWithCache returns estimated cost in USD accounting for prompt
// cache read/write discounts.
func EstimateCostWithCache(model string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int) float64 {
	return llm.EstimateUsageCost(model, llm.Usage{
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		CacheReadTokens:  cacheReadTokens,
		CacheWriteTokens: cacheWriteTokens,
	})
}
