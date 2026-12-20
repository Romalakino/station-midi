package llm

import (
	"log/slog"
	"sync/atomic"
	"time"
)

// Process-wide LLM counters for diagnostics. They never include prompts,
// answers, credentials or request payloads.
type metricsState struct {
	requests       atomic.Int64
	errors         atomic.Int64
	promptTokens   atomic.Int64
	completionTok  atomic.Int64
	cacheHitTokens atomic.Int64
	cacheMissTok   atomic.Int64
	totalTokens    atomic.Int64
	totalElapsedMS atomic.Int64
	lastElapsedMS  atomic.Int64
	lastPrompt     atomic.Int64
	lastCompletion atomic.Int64
	lastCacheHit   atomic.Int64
	lastCacheMiss  atomic.Int64
}

var metrics metricsState

type usage struct {
	PromptTokens          int64 `json:"prompt_tokens"`
	CompletionTokens      int64 `json:"completion_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
	PromptCacheHitTokens  int64 `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens int64 `json:"prompt_cache_miss_tokens"`
}

func recordLLMResult(elapsed time.Duration, u usage, failed bool) {
	ms := elapsed.Milliseconds()
	metrics.requests.Add(1)
	if failed {
		metrics.errors.Add(1)
	}
	metrics.totalElapsedMS.Add(ms)
	metrics.lastElapsedMS.Store(ms)
	if u.PromptTokens > 0 {
		metrics.promptTokens.Add(u.PromptTokens)
		metrics.completionTok.Add(u.CompletionTokens)
		metrics.totalTokens.Add(u.TotalTokens)
		metrics.cacheHitTokens.Add(u.PromptCacheHitTokens)
		metrics.cacheMissTok.Add(u.PromptCacheMissTokens)
		metrics.lastPrompt.Store(u.PromptTokens)
		metrics.lastCompletion.Store(u.CompletionTokens)
		metrics.lastCacheHit.Store(u.PromptCacheHitTokens)
		metrics.lastCacheMiss.Store(u.PromptCacheMissTokens)
	}
	slog.Info("llm_metrics", "elapsed_ms", ms, "ok", !failed,
		"prompt_tokens", u.PromptTokens, "completion_tokens", u.CompletionTokens,
		"cache_hit_tokens", u.PromptCacheHitTokens, "cache_miss_tokens", u.PromptCacheMissTokens)
}

// MetricsSnapshot returns cumulative token and latency counters for the panel.
func MetricsSnapshot() map[string]any {
	requests := metrics.requests.Load()
	var avg int64
	if requests > 0 {
		avg = metrics.totalElapsedMS.Load() / requests
	}
	return map[string]any{
		"requests":          requests,
		"errors":            metrics.errors.Load(),
		"prompt_tokens":     metrics.promptTokens.Load(),
		"completion_tokens": metrics.completionTok.Load(),
		"total_tokens":      metrics.totalTokens.Load(),
		"cache_hit_tokens":  metrics.cacheHitTokens.Load(),
		"cache_miss_tokens": metrics.cacheMissTok.Load(),
		"avg_elapsed_ms":    avg,
		"last": map[string]any{
			"elapsed_ms":        metrics.lastElapsedMS.Load(),
			"prompt_tokens":     metrics.lastPrompt.Load(),
			"completion_tokens": metrics.lastCompletion.Load(),
			"cache_hit_tokens":  metrics.lastCacheHit.Load(),
			"cache_miss_tokens": metrics.lastCacheMiss.Load(),
		},
	}
}
