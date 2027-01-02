// Package modelreg is the single canonical source of truth for model metadata,
// context windows, auto-compaction budgets, pricing, prompt-cache multipliers,
// reasoning effort tiers, and API wire modes across the Unjess daemon, CLI, and Web UI.
//
// Zero internal imports: config, llm, agent, frontier, and cli can all depend on modelreg
// without import cycles.
package modelreg

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Shared defaults referenced by Go backend, CLI, and Web UI.
const (
	DefaultContextLimit       = 32768
	DefaultMaxOutputTokens    = 8192
	DefaultBaseOverheadTokens = 4780
	DefaultCharsPerToken      = 4.0
	DefaultReasoningEffort    = "high"
	DefaultModel              = "qwen2.5-coder:7b"
)

// CanonicalEffortTiers lists all supported canonical reasoning effort values in display order.
var CanonicalEffortTiers = []string{"auto", "low", "medium", "high", "xhigh", "max", "none"}

// WireMode identifies the primary HTTP API wire protocol used for a model/provider.
type WireMode string

const (
	WireModeResponses          WireMode = "responses"
	WireModeChatCompletions    WireMode = "chat_completions"
	WireModeAnthropicMessages  WireMode = "anthropic_messages"
	WireModeGeminiInteractions WireMode = "gemini_interactions"
	WireModeOllamaChat         WireMode = "ollama_chat"
)

// EffortWireMode identifies the JSON payload format for reasoning/thinking controls.
type EffortWireMode string

const (
	EffortWireNone               EffortWireMode = "none"
	EffortWireOpenAIEffort       EffortWireMode = "openai_effort"
	EffortWireAnthropicAdaptive  EffortWireMode = "anthropic_adaptive"
	EffortWireAnthropicBudget    EffortWireMode = "anthropic_budget"
	EffortWireQwenBudget         EffortWireMode = "qwen_budget"
	EffortWireGeminiLevel        EffortWireMode = "gemini_level"
	EffortWireGeminiBudget       EffortWireMode = "gemini_budget"
	EffortWireOllamaThink        EffortWireMode = "ollama_think"
	EffortWireChatTemplateKwargs EffortWireMode = "chat_template_kwargs"
	EffortWireDeepSeekThinking   EffortWireMode = "deepseek_thinking"
	EffortWireZaiThinking        EffortWireMode = "zai_thinking"
)

// RateChange represents a scheduled future pricing change (e.g., Gemini 3.8 Flash on 2027-01-01).
type RateChange struct {
	EffectiveFrom string  `json:"effective_from"` // YYYY-MM-DD (UTC)
	InputPer1M    float64 `json:"input_per_1m"`
	OutputPer1M   float64 `json:"output_per_1m"`
	CacheReadMult float64 `json:"cache_read_mult"`
}

// Pricing defines per-1M-token USD pricing and prompt-caching multipliers.
type Pricing struct {
	InputPer1M           float64     `json:"input_per_1m"`
	OutputPer1M          float64     `json:"output_per_1m"`
	LongContextThreshold int         `json:"long_context_threshold,omitempty"` // Input token threshold triggering long-context rates (e.g. 272000 for OpenAI GPT-6)
	LongInputPer1M       float64     `json:"long_input_per_1m,omitempty"`
	LongOutputPer1M      float64     `json:"long_output_per_1m,omitempty"`
	CacheReadMult        float64     `json:"cache_read_mult"`
	LongCacheReadMult    float64     `json:"long_cache_read_mult,omitempty"`
	CacheWriteMult       float64     `json:"cache_write_mult"`               // Default write multiplier (e.g. 1.25 for 5m/30m, 1.00 when implicit)
	CacheWrite30mMult    float64     `json:"cache_write_30m_mult,omitempty"` // OpenAI 30m cache write (1.25x)
	CacheWrite12hMult    float64     `json:"cache_write_12h_mult,omitempty"` // OpenAI 12h cache write (2.50x)
	CacheWrite1hMult     float64     `json:"cache_write_1h_mult,omitempty"`  // Anthropic 1h cache write (2.00x)
	IsFreeLocal          bool        `json:"is_free_local,omitempty"`
	Verified             bool        `json:"verified"`
	PricingNote          string      `json:"pricing_note,omitempty"`
	ScheduledChange      *RateChange `json:"scheduled_change,omitempty"`
}

// EffortSpec describes reasoning effort controls and token budgets for a model.
type EffortSpec struct {
	Supported        []string       `json:"supported,omitempty"`
	Default          string         `json:"default,omitempty"`
	WireMode         EffortWireMode `json:"wire_mode"`
	Budgets          map[string]int `json:"budgets,omitempty"`
	AlwaysOnThinking bool           `json:"always_on_thinking,omitempty"`
	SupportsNone     bool           `json:"supports_none"`
}

// ModelSpec is the canonical metadata record for a model.
type ModelSpec struct {
	ID                       string     `json:"id"`
	Name                     string     `json:"name"`
	ProviderID               string     `json:"provider_id"`
	ProviderLabel            string     `json:"provider"`
	Desc                     string     `json:"desc,omitempty"`
	ContextWindow            int        `json:"context_window"`
	MaxInputTokens           int        `json:"max_input_tokens,omitempty"`
	MaxOutputTokens          int        `json:"max_output_tokens"`
	AutoCompactTokens        int        `json:"auto_compact_tokens"`
	Stage1PruneChars         int        `json:"stage1_prune_chars"`
	Stage2PruneChars         int        `json:"stage2_prune_chars"`
	BaseOverheadTokens       int        `json:"base_overhead_tokens"`
	CharsPerToken            float64    `json:"chars_per_token"`
	HasTools                 bool       `json:"has_tools"`
	HasThinking              bool       `json:"has_thinking"`
	SupportsEffort           bool       `json:"supports_effort"`
	MaxCompletionTokensParam bool       `json:"max_completion_tokens_param,omitempty"`
	IsCloud                  bool       `json:"is_cloud"`
	WireMode                 WireMode   `json:"wire_mode"`
	Effort                   EffortSpec `json:"effort"`
	Pricing                  Pricing    `json:"pricing"`
	Priority                 int        `json:"priority"`
	InCatalog                bool       `json:"in_catalog,omitempty"`
	Source                   string     `json:"source,omitempty"` // "registry" | "runtime" | "override" | "fallback"
}

// Overrides carries caller-supplied runtime metadata or user settings that override static defaults.
// Precedence: ContextWindowOverride > CustomContextSize > RuntimeContextLength > static registry.
type Overrides struct {
	ContextWindowOverride int
	AutoCompactOverride   int
	CustomContextSize     int
	RuntimeContextLength  int
	RuntimeMaxOutput      int
	RuntimeHasTools       *bool
	RuntimeHasThinking    *bool
	RuntimeEffortValues   []string
	IsCloud               *bool
}

// OverrideHook allows dynamic metadata sources (such as Ollama /api/show caches or custom providers)
// to supply Overrides for a (provider, model) pair without import cycles.
type OverrideHook func(provider, model string) (Overrides, bool)

var (
	hooksMu       sync.RWMutex
	overrideHooks []OverrideHook
)

// RegisterOverrideHook registers a dynamic override hook consulted by Lookup.
func RegisterOverrideHook(fn OverrideHook) {
	if fn == nil {
		return
	}
	hooksMu.Lock()
	overrideHooks = append(overrideHooks, fn)
	hooksMu.Unlock()
}

// ClearOverrideHooks removes all registered dynamic override hooks (primarily for tests).
func ClearOverrideHooks() {
	hooksMu.Lock()
	overrideHooks = nil
	hooksMu.Unlock()
}

// NormalizeEffort normalizes a user or API reasoning effort string into a canonical tier:
// "auto", "low", "medium", "high", "xhigh", "max", or "none".
// Preserves "xhigh" as distinct from "max".
func NormalizeEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low", "minimal", "min":
		return "low"
	case "medium", "med", "balanced":
		return "medium"
	case "high":
		return "high"
	case "xhigh", "extra_high", "extra-high", "x-high":
		return "xhigh"
	case "max", "maximum":
		return "max"
	case "none", "off", "disabled", "false":
		return "none"
	default:
		return "auto"
	}
}

// IsValidEffort reports whether effort (after normalization) matches a known tier or alias.
func IsValidEffort(effort string) bool {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "auto", "low", "minimal", "min", "medium", "med", "balanced", "high", "xhigh", "extra_high", "extra-high", "x-high", "max", "maximum", "none", "off", "disabled", "false":
		return true
	default:
		return false
	}
}

// IsLocalProvider reports whether providerID represents a local inference backend.
func IsLocalProvider(providerID string) bool {
	switch strings.ToLower(strings.TrimSpace(providerID)) {
	case "ollama", "llamacpp", "lmstudio":
		return true
	default:
		return false
	}
}

// IsCloudModelID reports whether modelID indicates a hosted cloud model (e.g. Ollama :cloud suffix).
func IsCloudModelID(modelID string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(modelID)), ":cloud")
}

// ProviderLabel returns the display label for a canonical provider ID.
func ProviderLabel(providerID string) string {
	switch strings.ToLower(strings.TrimSpace(providerID)) {
	case "google":
		return "Google"
	case "openai":
		return "OpenAI"
	case "anthropic":
		return "Anthropic"
	case "deepseek":
		return "DeepSeek"
	case "xai":
		return "xAI"
	case "qwen":
		return "Qwen"
	case "zai":
		return "Z.ai"
	case "minimax":
		return "MiniMax"
	case "kimi":
		return "Kimi"
	case "mistral":
		return "Mistral"
	case "groq":
		return "Groq"
	case "cerebras":
		return "Cerebras"
	case "openrouter":
		return "OpenRouter"
	case "ollama-api":
		return "Ollama API"
	case "ollama":
		return "Ollama"
	case "llamacpp":
		return "llama.cpp"
	case "lmstudio":
		return "LM Studio"
	default:
		p := strings.TrimSpace(providerID)
		if p == "" {
			return "Unknown"
		}
		return strings.ToUpper(p[:1]) + p[1:]
	}
}

// ProviderWireMode returns the primary API wire mode for a provider ID.
func ProviderWireMode(providerID string) WireMode {
	switch strings.ToLower(strings.TrimSpace(providerID)) {
	case "openai", "xai":
		return WireModeResponses
	case "anthropic":
		return WireModeAnthropicMessages
	case "google":
		return WireModeGeminiInteractions
	case "ollama", "ollama-api":
		return WireModeOllamaChat
	default:
		return WireModeChatCompletions
	}
}

// DetectProvider infers the canonical provider ID for a model ID when configuredProvider is empty.
func DetectProvider(model, configuredProvider string) string {
	prov := strings.ToLower(strings.TrimSpace(configuredProvider))
	if prov == "gemini" {
		return "google"
	}
	if prov == "dashscope" {
		return "qwen"
	}
	if prov == "moonshot" {
		return "kimi"
	}
	if prov == "zhipu" {
		return "zai"
	}
	if prov != "" && prov != "auto" {
		return prov
	}

	low := strings.ToLower(strings.TrimSpace(model))
	if low == "" {
		return "ollama"
	}
	if strings.HasSuffix(low, ":cloud") {
		return "ollama"
	}
	if strings.HasPrefix(low, "hf.co/") {
		return "ollama"
	}
	if strings.HasPrefix(low, "openrouter/") {
		return "openrouter"
	}
	if strings.HasPrefix(low, "openai/gpt-oss") {
		return "groq"
	}
	if strings.HasPrefix(low, "qwen/qwen3.8-") {
		return "groq"
	}
	if strings.Contains(low, "/") && !strings.HasPrefix(low, "models/") {
		return "openrouter"
	}

	switch {
	case strings.HasPrefix(low, "gemini") || strings.HasPrefix(low, "models/gemini") || strings.HasPrefix(low, "antigravity-") || strings.HasPrefix(low, "deep-research-"):
		return "google"
	case strings.HasPrefix(low, "claude"):
		return "anthropic"
	case strings.HasPrefix(low, "gpt-oss"):
		return "cerebras"
	case strings.HasPrefix(low, "gpt-") || strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4"):
		return "openai"
	case strings.HasPrefix(low, "grok-"):
		return "xai"
	case strings.HasPrefix(low, "deepseek-"):
		if strings.Contains(low, "distill") {
			return "groq"
		}
		if strings.Contains(low, ":") {
			return "ollama"
		}
		return "deepseek"
	case strings.HasPrefix(low, "kimi-") || strings.HasPrefix(low, "moonshot-"):
		return "kimi"
	case strings.HasPrefix(low, "glm-"):
		return "zai"
	case strings.HasPrefix(low, "minimax-"):
		return "minimax"
	case strings.HasPrefix(low, "mistral-") || strings.HasPrefix(low, "codestral-") || strings.HasPrefix(low, "ministral-"):
		return "mistral"
	case strings.HasPrefix(low, "qwen4") || strings.HasPrefix(low, "qwen3.8") || strings.HasPrefix(low, "qwen3.7") || strings.HasPrefix(low, "qwen-max") || strings.HasPrefix(low, "qwen-plus"):
		return "qwen"
	case strings.HasPrefix(low, "qwen-qwq") || strings.HasPrefix(low, "llama-3.3-70b-versatile"):
		return "groq"
	case strings.HasPrefix(low, "qwen-3.8-27b") || strings.HasPrefix(low, "qwen-3-32b") || low == "llama-3.3-70b":
		return "cerebras"
	default:
		return "ollama"
	}
}

func cloneSpec(s ModelSpec) ModelSpec {
	out := s
	if s.Effort.Supported != nil {
		out.Effort.Supported = make([]string, len(s.Effort.Supported))
		copy(out.Effort.Supported, s.Effort.Supported)
	}
	if s.Effort.Budgets != nil {
		out.Effort.Budgets = make(map[string]int, len(s.Effort.Budgets))
		for k, v := range s.Effort.Budgets {
			out.Effort.Budgets[k] = v
		}
	}
	if s.Pricing.ScheduledChange != nil {
		rc := *s.Pricing.ScheduledChange
		out.Pricing.ScheduledChange = &rc
	}
	return out
}

func computePruneChars(autoCompact int) (stage1, stage2 int) {
	if autoCompact <= 0 {
		autoCompact = defaultAutoCompact(DefaultContextLimit)
	}
	// Stage 1 begins around ~55% of auto-compact char budget; Stage 2 around ~80%.
	budgetChars := int(float64(autoCompact) * DefaultCharsPerToken)
	stage1 = int(float64(budgetChars) * 0.55)
	stage2 = int(float64(budgetChars) * 0.80)
	if stage1 < 16000 {
		stage1 = 16000
	}
	if stage2 < 24000 {
		stage2 = 24000
	}
	return stage1, stage2
}

func finalizeSpec(s ModelSpec) ModelSpec {
	if s.ContextWindow <= 0 {
		s.ContextWindow = DefaultContextLimit
	}
	if s.MaxOutputTokens <= 0 {
		s.MaxOutputTokens = DefaultMaxOutputTokens
	}
	if s.MaxInputTokens <= 0 {
		s.MaxInputTokens = s.ContextWindow
	}
	if s.AutoCompactTokens <= 0 {
		s.AutoCompactTokens = defaultAutoCompact(s.ContextWindow)
	}
	if s.Stage1PruneChars <= 0 || s.Stage2PruneChars <= 0 {
		s1, s2 := computePruneChars(s.AutoCompactTokens)
		if s.Stage1PruneChars <= 0 {
			s.Stage1PruneChars = s1
		}
		if s.Stage2PruneChars <= 0 {
			s.Stage2PruneChars = s2
		}
	}
	if s.BaseOverheadTokens <= 0 {
		s.BaseOverheadTokens = DefaultBaseOverheadTokens
	}
	if s.CharsPerToken <= 0 {
		s.CharsPerToken = DefaultCharsPerToken
	}
	if s.ProviderLabel == "" {
		s.ProviderLabel = ProviderLabel(s.ProviderID)
	}
	if s.WireMode == "" {
		s.WireMode = ProviderWireMode(s.ProviderID)
	}
	if s.Effort.WireMode == "" {
		s.Effort.WireMode = EffortWireNone
	}
	if s.Source == "" {
		s.Source = "registry"
	}
	return s
}

func defaultAutoCompact(ctx int) int {
	if ctx <= 0 {
		ctx = DefaultContextLimit
	}
	budget := int(float64(ctx) * 0.65)
	if ctx >= 24000 && budget < 16000 {
		budget = 16000
	}
	if budget > 350000 {
		budget = 350000
	}
	return budget
}

// ParseTokenBudget parses human-friendly token thresholds such as "400k", "1m",
// "250000", "max", or "default"/"0". Returns 0 for "default"/"auto"/"reset"/"0".
func ParseTokenBudget(raw string, contextWindow int) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "_", "")
	s = strings.TrimSuffix(s, "tokens")
	s = strings.TrimSpace(s)

	switch s {
	case "", "0", "default", "auto", "reset", "none", "off":
		return 0, nil
	case "max", "full":
		if contextWindow <= 0 {
			contextWindow = 1_000_000
		}
		budget := int(math.Round(float64(contextWindow) * 0.95))
		if budget < 8_000 {
			budget = contextWindow
		}
		return budget, nil
	}

	mult := 1.0
	numPart := s
	if strings.HasSuffix(s, "m") {
		mult = 1_000_000.0
		numPart = strings.TrimSpace(strings.TrimSuffix(s, "m"))
	} else if strings.HasSuffix(s, "k") {
		mult = 1_000.0
		numPart = strings.TrimSpace(strings.TrimSuffix(s, "k"))
	}

	val, err := strconv.ParseFloat(numPart, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, fmt.Errorf("invalid token threshold %q (examples: 400k, 1m, 250000, max, default)", raw)
	}
	parsed := int(math.Round(val * mult))
	if parsed == 0 {
		return 0, nil
	}
	if parsed < 8_000 {
		return 0, fmt.Errorf("auto-compact threshold must be at least 8k tokens (or 'default')")
	}
	return parsed, nil
}

// canonicalSpecs holds the authoritative December 2026 model catalog.
// Order within each provider reflects display priority (highest priority first).
var canonicalSpecs = buildCanonicalSpecs()

func buildCanonicalSpecs() []ModelSpec {
	openAIEffort := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "xhigh", "max"},
		Default:      "medium",
		WireMode:     EffortWireOpenAIEffort,
		SupportsNone: false,
	}
	openAIEffortAlwaysOn := openAIEffort
	openAIEffortAlwaysOn.AlwaysOnThinking = true

	anthropicAdaptive := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "xhigh", "max", "none"},
		Default:      "high",
		WireMode:     EffortWireAnthropicAdaptive,
		SupportsNone: true,
	}
	anthropicBudget := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "max", "none"},
		Default:      "high",
		WireMode:     EffortWireAnthropicBudget,
		Budgets:      map[string]int{"low": 2048, "medium": 8192, "high": 16384, "max": 32768},
		SupportsNone: true,
	}
	geminiLevel := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "xhigh", "none"},
		Default:      "high",
		WireMode:     EffortWireGeminiLevel,
		SupportsNone: true,
	}
	geminiBudget := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "max", "none"},
		Default:      "high",
		WireMode:     EffortWireGeminiBudget,
		Budgets:      map[string]int{"low": 2048, "medium": 8192, "high": 16384, "max": 24576},
		SupportsNone: true,
	}
	qwenEffort := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "xhigh", "max", "none"},
		Default:      "high",
		WireMode:     EffortWireQwenBudget,
		Budgets:      map[string]int{"low": 2048, "medium": 8192, "high": 16384, "xhigh": 24576, "max": 32768},
		SupportsNone: true,
	}
	deepseekEffort := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "max", "none"},
		Default:      "high",
		WireMode:     EffortWireDeepSeekThinking,
		SupportsNone: true,
	}
	zaiAlwaysOn := EffortSpec{
		Supported:        []string{"auto", "low", "high", "max"},
		Default:          "high",
		WireMode:         EffortWireZaiThinking,
		AlwaysOnThinking: true,
		SupportsNone:     false,
	}
	kimiAlwaysOn := EffortSpec{
		Supported:        []string{"auto", "low", "high", "max"},
		Default:          "high",
		WireMode:         EffortWireOpenAIEffort,
		AlwaysOnThinking: true,
		SupportsNone:     false,
	}
	xaiEffort := EffortSpec{
		Supported:    []string{"auto", "low", "medium", "high", "xhigh"},
		Default:      "high",
		WireMode:     EffortWireOpenAIEffort,
		SupportsNone: false,
	}
	noEffort := EffortSpec{
		WireMode:     EffortWireNone,
		SupportsNone: false,
	}

	raw := []ModelSpec{
		// ===== Google Gemini =====
		{
			ID: "gemini-4-carbon", Name: "Gemini 4 Carbon", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind December 2026 flagship reasoning & coding model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, Verified: true, PricingNote: "Global rate; 95% implicit cache read discount (min 4096 tokens); intro pricing ended Nov 30, 2026"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "gemini-4-neon", Name: "Gemini 4 Neon", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind high-speed Gemini 4 model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 3.00, OutputPer1M: 15.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, Verified: true, PricingNote: "Global rate ($3.30/$16.50 non-global); $0.15/1M cache read"},
			Priority: 98, InCatalog: true,
		},
		{
			ID: "gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind efficient Gemini 4 model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 1.50, OutputPer1M: 7.50, CacheReadMult: 0.05, CacheWriteMult: 1.25, Verified: true, PricingNote: "Global rate; $0.075/1M cache read"},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "gemini-4-argon", Name: "Gemini 4 Argon", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind Gemini 4 Argon (routes to Gemini 4 Carbon)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, Verified: true, PricingNote: "Routes to Gemini 4 Carbon pricing"},
			Priority: 94, InCatalog: true,
		},
		{
			ID: "gemini-3.8-flash", Name: "Gemini 3.8 Flash", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind high-speed hybrid reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{
				InputPer1M: 0.75, OutputPer1M: 3.75, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: true,
				PricingNote: "$0.75/$3.75 ($0.075 cache read) through Dec 31, 2026; doubles to $1.50/$7.50 ($0.15 cache read) on Jan 1, 2027",
				ScheduledChange: &RateChange{
					EffectiveFrom: "2027-01-01",
					InputPer1M:    1.50,
					OutputPer1M:   7.50,
					CacheReadMult: 0.10,
				},
			},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "gemini-3.7-flash", Name: "Gemini 3.7 Flash", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind multimodal coding & reasoning model",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go fallback rate"},
			Priority: 88, InCatalog: true,
		},
		{
			ID: "gemini-3.6-flash", Name: "Gemini 3.6 Flash", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind fast agentic coding model",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go fallback rate"},
			Priority: 84, InCatalog: true,
		},
		{
			ID: "gemini-3.5-flash", Name: "Gemini 3.5 Flash", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind balanced Flash model",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go fallback rate"},
			Priority: 80, InCatalog: true,
		},
		{
			ID: "gemini-3.1-pro-preview", Name: "Gemini 3.1 Pro Preview", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind Gemini 3.1 Pro frontier model",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 1.25, OutputPer1M: 10.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go fallback rate"},
			Priority: 78, InCatalog: true,
		},
		{
			ID: "antigravity-preview-latest", Name: "Antigravity Preview Latest", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind agentic coding preview (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.05, CacheWriteMult: 1.00, Verified: false, PricingNote: "Default fallback rate; unverified preview pricing"},
			Priority: 76, InCatalog: true,
		},
		{
			ID: "deep-research-max-preview-04-2026", Name: "Deep Research Max (04-2026)", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind deep research & synthesis model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.05, CacheWriteMult: 1.00, Verified: false, PricingNote: "Default fallback rate; unverified preview pricing"},
			Priority: 74, InCatalog: true,
		},
		{
			ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind Pro reasoning model",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiBudget,
			Pricing: Pricing{InputPer1M: 1.25, OutputPer1M: 10.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go rate"},
			Priority: 60, InCatalog: true,
		},
		{
			ID: "gemini-2.5-flash", Name: "Gemini 2.5 Flash", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind hybrid reasoning model",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: geminiBudget,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go rate"},
			Priority: 58, InCatalog: true,
		},
		{
			ID: "gemini-2.0-flash", Name: "Gemini 2.0 Flash", ProviderID: "google", ProviderLabel: "Google",
			Desc: "Google DeepMind legacy non-thinking Flash model",
			ContextWindow: 1_000_000, MaxOutputTokens: 8_192, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeGeminiInteractions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 40, InCatalog: false,
		},

		// ===== OpenAI (Responses API; 272K long-context pricing cliff) =====
		{
			ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI December 2026 frontier reasoning & coding flagship (1.05M ctx / 922K in / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffortAlwaysOn,
			Pricing: Pricing{
				InputPer1M: 8.00, OutputPer1M: 40.00,
				LongContextThreshold: 272_000, LongInputPer1M: 16.00, LongOutputPer1M: 60.00,
				CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite30mMult: 1.25, CacheWrite12hMult: 2.50,
				Verified: true, PricingNote: "Short <=272K ($8/$40); Long >272K ($16/$60); auto-compact at 220K to stay below cliff; none effort returns HTTP 400",
			},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "gpt-6.2-sol", Name: "GPT-6.2 Sol", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI workhorse coding & agent model (1.05M ctx / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffortAlwaysOn,
			Pricing: Pricing{
				InputPer1M: 2.00, OutputPer1M: 10.00,
				LongContextThreshold: 272_000, LongInputPer1M: 4.00, LongOutputPer1M: 15.00,
				CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite30mMult: 1.25, CacheWrite12hMult: 2.50,
				Verified: true, PricingNote: "Short <=272K ($2/$10); Long >272K ($4/$15); auto-compact at 220K",
			},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "gpt-6.1-terra", Name: "GPT-6.1 Terra", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI visual & computer-use reasoning model (1.05M ctx / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{
				InputPer1M: 1.00, OutputPer1M: 5.00,
				LongContextThreshold: 272_000, LongInputPer1M: 2.00, LongOutputPer1M: 7.50,
				CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite30mMult: 1.25, CacheWrite12hMult: 2.50,
				Verified: true, PricingNote: "Short <=272K ($1/$5); Long >272K ($2/$7.50); auto-compact at 220K",
			},
			Priority: 94, InCatalog: true,
		},
		{
			ID: "gpt-6-astra", Name: "GPT-6 Astra", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI original GPT-6 Astra flagship (1.05M ctx / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffortAlwaysOn,
			Pricing: Pricing{
				InputPer1M: 10.00, OutputPer1M: 50.00, CacheReadMult: 0.10, CacheWriteMult: 1.00,
				Verified: true, PricingNote: "Original gpt-6-astra ($10/$50, 0.10x cached read)",
			},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "gpt-6-sol", Name: "GPT-6 Sol", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI GPT-6 Sol reasoning model (1.05M ctx / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffortAlwaysOn,
			Pricing: Pricing{
				InputPer1M: 2.00, OutputPer1M: 10.00,
				LongContextThreshold: 272_000, LongInputPer1M: 4.00, LongOutputPer1M: 15.00,
				CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite30mMult: 1.25, CacheWrite12hMult: 2.50,
				Verified: true, PricingNote: "Matches gpt-6.2-sol short/long pricing per audit_openai.md",
			},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "gpt-6-luna", Name: "GPT-6 Luna", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI high-volume lightweight agentic reasoning model (1.05M ctx / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "medium",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{
				InputPer1M: 0.10, OutputPer1M: 0.50,
				LongContextThreshold: 272_000, LongInputPer1M: 0.20, LongOutputPer1M: 0.75,
				CacheReadMult: 0.10, CacheWriteMult: 1.25, CacheWrite30mMult: 1.25, CacheWrite12hMult: 2.50,
				Verified: true, PricingNote: "Short <=272K ($0.10/$0.50); Long >272K ($0.20/$0.75)",
			},
			Priority: 88, InCatalog: true,
		},
		{
			ID: "gpt-5.6-sol", Name: "GPT-5.6 Sol", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI transitional GPT-5.6 Sol model (1.05M ctx)",
			ContextWindow: 1_050_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Approx ~$4-5/$20 per audit_openai.md"},
			Priority: 74, InCatalog: false,
		},
		{
			ID: "gpt-5.6-terra", Name: "GPT-5.6 Terra", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI transitional GPT-5.6 Terra model (1.05M ctx)",
			ContextWindow: 1_050_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 2.00, OutputPer1M: 12.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 72, InCatalog: false,
		},
		{
			ID: "gpt-5.6-luna", Name: "GPT-5.6 Luna", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI transitional GPT-5.6 Luna model (1.05M ctx)",
			ContextWindow: 1_050_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 0.20, OutputPer1M: 1.20, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 70, InCatalog: false,
		},
		{
			ID: "gpt-5.6-cyber", Name: "GPT-5.6 Cyber", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI specialized GPT-5.6 Cyber model (1.05M ctx)",
			ContextWindow: 1_050_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 12.50, OutputPer1M: 75.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 68, InCatalog: false,
		},
		{
			ID: "gpt-5.5", Name: "GPT-5.5", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI GPT-5.5 model (400K ctx / 128K out)",
			ContextWindow: 400_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 5.00, OutputPer1M: 30.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: true},
			Priority: 64, InCatalog: false,
		},
		{
			ID: "gpt-5.4", Name: "GPT-5.4", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI GPT-5.4 model (400K ctx / 128K out)",
			ContextWindow: 400_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 2.50, OutputPer1M: 15.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: true},
			Priority: 62, InCatalog: false,
		},
		{
			ID: "gpt-5", Name: "GPT-5", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI GPT-5 base model (400K ctx / 128K out)",
			ContextWindow: 400_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 1.25, OutputPer1M: 10.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: true},
			Priority: 60, InCatalog: false,
		},
		{
			ID: "o3", Name: "o3", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI o3 reasoning model (legacy)",
			ContextWindow: 200_000, MaxOutputTokens: 100_000, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 2.00, OutputPer1M: 8.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Historical range $2-10/$8-40"},
			Priority: 42, InCatalog: false,
		},
		{
			ID: "o4-mini", Name: "o4-mini", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI fast STEM & code reasoning model (legacy)",
			ContextWindow: 200_000, MaxOutputTokens: 100_000, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: openAIEffort,
			Pricing: Pricing{InputPer1M: 1.10, OutputPer1M: 4.40, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Historical pricing; check deprecations"},
			Priority: 40, InCatalog: true,
		},
		{
			ID: "gpt-4o", Name: "GPT-4o", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI GPT-4o (legacy)",
			ContextWindow: 128_000, MaxOutputTokens: 16_384, AutoCompactTokens: 83_200,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 2.50, OutputPer1M: 10.00, CacheReadMult: 0.50, CacheWriteMult: 1.00, Verified: false},
			Priority: 30, InCatalog: false,
		},
		{
			ID: "gpt-4o-mini", Name: "GPT-4o Mini", ProviderID: "openai", ProviderLabel: "OpenAI",
			Desc: "OpenAI GPT-4o Mini (legacy)",
			ContextWindow: 128_000, MaxOutputTokens: 16_384, AutoCompactTokens: 83_200,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.50, CacheWriteMult: 1.00, Verified: false},
			Priority: 28, InCatalog: false,
		},

		// ===== Anthropic (Messages API; 1M ctx GA on 4.6+/5.x, 128K out, auto-compact 360K) =====
		{
			ID: "claude-opus-5-6", Name: "Claude Opus 5.6", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic flagship reasoning & architecture model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true, PricingNote: "$0.20/1M cache read; 1.25x 5m / 2.0x 1h write"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "claude-sonnet-5-6", Name: "Claude Sonnet 5.6", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic flagship coding & agentic model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 2.00, OutputPer1M: 10.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true, PricingNote: "$0.10/1M cache read; 1.25x 5m / 2.0x 1h write"},
			Priority: 98, InCatalog: true,
		},
		{
			ID: "claude-fable-5-2", Name: "Claude Fable 5.2", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Fable 5.2 adaptive reasoning & synthesis flagship (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 8.00, OutputPer1M: 40.00, CacheReadMult: 0.025, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true, PricingNote: "$0.20/1M cache read (0.025x); 1.25x 5m / 2.0x 1h write"},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "claude-haiku-5-5", Name: "Claude Haiku 5.5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic high-speed adaptive reasoning model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{
				InputPer1M: 0.10, OutputPer1M: 0.50,
				LongContextThreshold: 100_000, LongInputPer1M: 0.50, LongOutputPer1M: 2.50,
				CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00,
				Verified: true, PricingNote: "<=100K ($0.10/$0.50); >100K ($0.50/$2.50)",
			},
			Priority: 94, InCatalog: true,
		},
		{
			ID: "claude-opus-5-5", Name: "Claude Opus 5.5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic October 2026 Opus 5.5 model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic October 2026 Sonnet 5.5 model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 2.00, OutputPer1M: 10.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "claude-fable-5-1", Name: "Claude Fable 5.1", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Fable 5.1 adaptive reasoning model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 8.00, OutputPer1M: 40.00, CacheReadMult: 0.025, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false, PricingNote: "Matches Fable 5.2 pricing"},
			Priority: 88, InCatalog: true,
		},
		{
			ID: "claude-opus-5", Name: "Claude Opus 5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Claude 5 deep reasoning model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false, PricingNote: "Matches Claude 5 Opus tier (fixes legacy $15/$75)"},
			Priority: 86, InCatalog: true,
		},
		{
			ID: "claude-sonnet-5", Name: "Claude Sonnet 5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Claude 5 coding & agentic model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 2.00, OutputPer1M: 10.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false},
			Priority: 84, InCatalog: true,
		},
		{
			ID: "claude-fable-5", Name: "Claude Fable 5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Claude Fable 5 model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 8.00, OutputPer1M: 40.00, CacheReadMult: 0.025, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false},
			Priority: 82, InCatalog: true,
		},
		{
			ID: "claude-opus-4-8", Name: "Claude Opus 4.8", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Opus 4.8 model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 15.00, OutputPer1M: 75.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false},
			Priority: 80, InCatalog: true,
		},
		{
			ID: "claude-opus-4-7", Name: "Claude Opus 4.7", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Opus 4.7 model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 15.00, OutputPer1M: 75.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false},
			Priority: 78, InCatalog: false,
		},
		{
			ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Sonnet 4.6 model (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 3.00, OutputPer1M: 15.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: false},
			Priority: 76, InCatalog: true,
		},
		{
			ID: "claude-opus-4-5", Name: "Claude Opus 4.5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Opus 4.5 legacy budget-thinking model",
			ContextWindow: 200_000, MaxOutputTokens: 64_000, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicBudget,
			Pricing: Pricing{InputPer1M: 15.00, OutputPer1M: 75.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, Verified: false},
			Priority: 70, InCatalog: false,
		},
		{
			ID: "claude-sonnet-4-5", Name: "Claude Sonnet 4.5", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic Sonnet 4.5 legacy budget-thinking model",
			ContextWindow: 200_000, MaxOutputTokens: 64_000, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicBudget,
			Pricing: Pricing{InputPer1M: 3.00, OutputPer1M: 15.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, Verified: false},
			Priority: 68, InCatalog: false,
		},
		{
			ID: "claude-3-7-sonnet", Name: "Claude 3.7 Sonnet", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic legacy budget-thinking model",
			ContextWindow: 200_000, MaxOutputTokens: 64_000, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: anthropicBudget,
			Pricing: Pricing{InputPer1M: 3.00, OutputPer1M: 15.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, Verified: false},
			Priority: 50, InCatalog: false,
		},
		{
			ID: "claude-3-5-sonnet", Name: "Claude 3.5 Sonnet", ProviderID: "anthropic", ProviderLabel: "Anthropic",
			Desc: "Anthropic legacy non-thinking model",
			ContextWindow: 200_000, MaxOutputTokens: 8_192, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeAnthropicMessages, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 3.00, OutputPer1M: 15.00, CacheReadMult: 0.10, CacheWriteMult: 1.25, Verified: false},
			Priority: 40, InCatalog: false,
		},

		// ===== DeepSeek (flat base rates + 0.02x cache hit multiplier; UTC peak conflict noted) =====
		{
			ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", ProviderID: "deepseek", ProviderLabel: "DeepSeek",
			Desc: "DeepSeek V4.1 Flash (1214) MoE reasoning model (1M context / 384K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 384_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: deepseekEffort,
			Pricing: Pricing{
				InputPer1M: 0.30, OutputPer1M: 1.20, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true,
				PricingNote: "Flat base rates ($0.30/$1.20, 0.02x cache hit = $0.006/1M). Off-peak is 50% ($0.15/$0.60, $0.003 hit); peak UTC windows conflict between api-docs.deepseek.com (01-04 & 06-10 UTC) and Ollama Cloud (12-18 UTC), so flat base rates are used.",
			},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "deepseek-v4.1-flash:1214", Name: "DeepSeek V4.1 Flash (1214)", ProviderID: "deepseek", ProviderLabel: "DeepSeek",
			Desc: "DeepSeek V4.1 Flash December 14 snapshot (1M context / 384K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 384_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: deepseekEffort,
			Pricing: Pricing{
				InputPer1M: 0.30, OutputPer1M: 1.20, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true,
				PricingNote: "Flat base rates + 0.02x cache hit multiplier; see deepseek-v4.1-flash note on peak UTC conflict.",
			},
			Priority: 98, InCatalog: true,
		},
		{
			ID: "deepseek-flash", Name: "DeepSeek Flash", ProviderID: "deepseek", ProviderLabel: "DeepSeek",
			Desc: "Official DeepSeek API alias served by DeepSeek-V4.1-Flash (1M context / 384K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 384_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: deepseekEffort,
			Pricing: Pricing{
				InputPer1M: 0.30, OutputPer1M: 1.20, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true,
				PricingNote: "Flat base rates + 0.02x cache hit multiplier; off-peak $0.15/$0.60.",
			},
			Priority: 97, InCatalog: true,
		},
		{
			ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro", ProviderID: "deepseek", ProviderLabel: "DeepSeek",
			Desc: "DeepSeek V4 Pro frontier reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: deepseekEffort,
			Pricing: Pricing{
				InputPer1M: 1.32, OutputPer1M: 3.96, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true,
				PricingNote: "Flat base rates ($1.32/$3.96; off-peak $0.66/$1.98). Flat 0.02x cache hit multiplier per policy (audited API hit $0.044/1M ~0.033x).",
			},
			Priority: 96, InCatalog: true,
		},

		// ===== xAI (Grok; Responses API for encrypted reasoning) =====
		{
			ID: "grok-4.7", Name: "Grok 4.7", ProviderID: "xai", ProviderLabel: "xAI",
			Desc: "xAI December 2026 flagship reasoning & coding model (500K context)",
			ContextWindow: 500_000, MaxOutputTokens: 65_536, AutoCompactTokens: 180_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: xaiEffort,
			Pricing: Pricing{
				InputPer1M: 2.00, OutputPer1M: 6.00,
				LongContextThreshold: 199_999, LongInputPer1M: 4.00, LongOutputPer1M: 13.20,
				CacheReadMult: 0.25, LongCacheReadMult: 0.275, CacheWriteMult: 1.00,
				Verified: true, PricingNote: "<200K ($2/$6, $0.50 cached); >=200K ($4/$13.20, ~$1.10 cached); auto-compact at 180K to stay below cliff",
			},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "grok-4.3", Name: "Grok 4.3", ProviderID: "xai", ProviderLabel: "xAI",
			Desc: "xAI long-context reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 250_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: xaiEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.25, CacheWriteMult: 1.00, Verified: false, PricingNote: "Default fallback rate; unverified separate grok-4.3 pricing"},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "grok-4.20", Name: "Grok 4.20", ProviderID: "xai", ProviderLabel: "xAI",
			Desc: "xAI long-context reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 250_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: xaiEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.25, CacheWriteMult: 1.00, Verified: false},
			Priority: 88, InCatalog: false,
		},
		{
			ID: "grok-4-latest", Name: "Grok 4", ProviderID: "xai", ProviderLabel: "xAI",
			Desc: "xAI Grok 4 reasoning & coding model",
			ContextWindow: 262_144, MaxOutputTokens: 65_536, AutoCompactTokens: 170_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeResponses, Effort: xaiEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.25, CacheWriteMult: 1.00, Verified: false},
			Priority: 80, InCatalog: true,
		},
		{
			ID: "grok-3-latest", Name: "Grok 3", ProviderID: "xai", ProviderLabel: "xAI",
			Desc: "xAI Grok 3 reasoning model",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: xaiEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.25, CacheWriteMult: 1.00, Verified: false},
			Priority: 60, InCatalog: true,
		},

		// ===== Qwen / DashScope =====
		{
			ID: "qwen4-max", Name: "Qwen 4 Max", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba QwenCloud December 2026 flagship reasoning model (1M context / 262K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 262_144, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 1.50, OutputPer1M: 4.50, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: true, PricingNote: "Flat intl/SG rate ($1.50/$4.50)"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "qwen4-35b-a3b", Name: "Qwen 4 35B-A3B", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba QwenCloud MoE open-weights model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Default fallback rate"},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "qwen3.8-max", Name: "Qwen 3.8 Max", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba QwenCloud flagship reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 1.60, OutputPer1M: 6.40, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go rate"},
			Priority: 94, InCatalog: true,
		},
		{
			ID: "qwen3.8-2.4t-a95b", Name: "Qwen 3.8 2.4T-A95B", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba QwenCloud ultra-scale 2.4T MoE flagship (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "qwen3.8-flash", Name: "Qwen 3.8 Flash", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba QwenCloud high-speed hybrid reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go rate"},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "qwen3.8-omni-flash", Name: "Qwen 3.8 Omni Flash", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba QwenCloud multimodal high-speed model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 0.15, OutputPer1M: 0.60, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 88, InCatalog: false,
		},
		{
			ID: "qwen3.7-max", Name: "Qwen 3.7 Max", ProviderID: "qwen", ProviderLabel: "Qwen",
			Desc: "Alibaba Qwen 3.7 Max model",
			ContextWindow: 262_144, MaxOutputTokens: 65_536, AutoCompactTokens: 170_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: qwenEffort,
			Pricing: Pricing{InputPer1M: 1.60, OutputPer1M: 6.40, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 82, InCatalog: true,
		},

		// ===== Z.ai / Zhipu (GLM-5.x; always-on reasoning) =====
		{
			ID: "glm-5.4", Name: "GLM 5.4", ProviderID: "zai", ProviderLabel: "Z.ai",
			Desc: "Z.ai GLM 5.4 flagship always-on reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: zaiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.40, OutputPer1M: 4.40, CacheReadMult: 0.26 / 1.40, CacheWriteMult: 1.00, Verified: true, PricingNote: "~$1.40/$4.40, ~$0.26 cached read; reasoning always-on (disabled returns HTTP 400)"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "glm-5.3-prime", Name: "GLM 5.3 Prime", ProviderID: "zai", ProviderLabel: "Z.ai",
			Desc: "Z.ai GLM 5.3 Prime always-on reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: zaiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.40, OutputPer1M: 4.40, CacheReadMult: 0.26 / 1.40, CacheWriteMult: 1.00, Verified: false, PricingNote: "Inherits glm-5.3 approx pricing; reasoning always-on"},
			Priority: 98, InCatalog: true,
		},
		{
			ID: "glm-5.3", Name: "GLM 5.3", ProviderID: "zai", ProviderLabel: "Z.ai",
			Desc: "Z.ai GLM 5.3 always-on reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: zaiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.40, OutputPer1M: 4.40, CacheReadMult: 0.26 / 1.40, CacheWriteMult: 1.00, Verified: true, PricingNote: "~$1.40/$4.40, ~$0.26 cached read; thinking disabled returns HTTP 400"},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "glm-5.3-flashx", Name: "GLM 5.3 FlashX", ProviderID: "zai", ProviderLabel: "Z.ai",
			Desc: "Z.ai GLM 5.3 FlashX high-speed reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: zaiAlwaysOn,
			Pricing: Pricing{InputPer1M: 0.37, OutputPer1M: 1.25, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Upper bound of audited ~$0.04-$0.37 / $0.18-$1.25 flash/flashx range"},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "glm-5.3-flash", Name: "GLM 5.3 Flash", ProviderID: "zai", ProviderLabel: "Z.ai",
			Desc: "Z.ai GLM 5.3 Flash fast reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: zaiAlwaysOn,
			Pricing: Pricing{InputPer1M: 0.04, OutputPer1M: 0.18, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Lower bound of audited ~$0.04-$0.37 / $0.18-$1.25 flash/flashx range"},
			Priority: 88, InCatalog: true,
		},

		// ===== MiniMax (1M context, 262K max output on M4) =====
		{
			ID: "MiniMax-M4", Name: "MiniMax M4", ProviderID: "minimax", ProviderLabel: "MiniMax",
			Desc: "MiniMax M4 flagship reasoning model (1M context / 262K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 262_144, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 0.80, OutputPer1M: 3.10, CacheReadMult: 0.05 / 0.80, CacheWriteMult: 1.00, Verified: true, PricingNote: "Global rate ($0.80/$3.10, $0.05 cached read)"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "MiniMax-M4-Highspeed", Name: "MiniMax M4 Highspeed", ProviderID: "minimax", ProviderLabel: "MiniMax",
			Desc: "MiniMax M4 Highspeed model (1M context / 262K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 262_144, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.60, OutputPer1M: 6.20, CacheReadMult: 0.05 / 0.80, CacheWriteMult: 1.00, Verified: true},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "MiniMax-M3.1-Flash", Name: "MiniMax M3.1 Flash", ProviderID: "minimax", ProviderLabel: "MiniMax",
			Desc: "MiniMax M3.1 Flash model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 131_072, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "MiniMax-M3", Name: "MiniMax M3", ProviderID: "minimax", ProviderLabel: "MiniMax",
			Desc: "MiniMax M3 model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 131_072, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 86, InCatalog: true,
		},

		// ===== Moonshot / Kimi (always-on reasoning on K3.1) =====
		{
			ID: "kimi-k3.1-pro", Name: "Kimi K3.1 Pro", ProviderID: "kimi", ProviderLabel: "Kimi",
			Desc: "Moonshot AI December 2026 flagship reasoning & coding model (1M context)",
			ContextWindow: 1_048_576, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: kimiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "Legacy usage.go rate"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "kimi-k3.1-pro-highspeed", Name: "Kimi K3.1 Pro Highspeed", ProviderID: "kimi", ProviderLabel: "Kimi",
			Desc: "Moonshot AI ultra-fast K3.1 Pro (1M context)",
			ContextWindow: 1_048_576, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: kimiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 98, InCatalog: true,
		},
		{
			ID: "kimi-k3", Name: "Kimi K3", ProviderID: "kimi", ProviderLabel: "Kimi",
			Desc: "Moonshot AI flagship reasoning & coding model (1M context)",
			ContextWindow: 1_048_576, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: kimiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "kimi-k2.7-code", Name: "Kimi K2.7 Code", ProviderID: "kimi", ProviderLabel: "Kimi",
			Desc: "Moonshot AI specialized agentic coding model",
			ContextWindow: 262_144, MaxOutputTokens: 65_536, AutoCompactTokens: 170_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: kimiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "kimi-k2.7-code-highspeed", Name: "Kimi K2.7 Code Highspeed", ProviderID: "kimi", ProviderLabel: "Kimi",
			Desc: "Moonshot AI ultra-fast coding model",
			ContextWindow: 262_144, MaxOutputTokens: 65_536, AutoCompactTokens: 170_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: kimiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "kimi-k2.6", Name: "Kimi K2.6", ProviderID: "kimi", ProviderLabel: "Kimi",
			Desc: "Moonshot AI multimodal reasoning model",
			ContextWindow: 262_144, MaxOutputTokens: 65_536, AutoCompactTokens: 170_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: kimiAlwaysOn,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 86, InCatalog: true,
		},

		// ===== Mistral (10% cached read via prompt_cache_key) =====
		{
			ID: "mistral-large-4", Name: "Mistral Large 4", ProviderID: "mistral", ProviderLabel: "Mistral",
			Desc: "Mistral flagship multimodal reasoning (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false, PricingNote: "10% cached read via prompt_cache_key"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "mistral-large-latest", Name: "Mistral Large", ProviderID: "mistral", ProviderLabel: "Mistral",
			Desc: "Mistral flagship reasoning model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "mistral-small-latest", Name: "Mistral Small 4", ProviderID: "mistral", ProviderLabel: "Mistral",
			Desc: "Mistral Small 4 fast multimodal model (256K context)",
			ContextWindow: 262_144, MaxOutputTokens: 32_768, AutoCompactTokens: 170_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 85, InCatalog: true,
		},
		{
			ID: "codestral-latest", Name: "Codestral", ProviderID: "mistral", ProviderLabel: "Mistral",
			Desc: "Mistral code generation specialist (256K context)",
			ContextWindow: 256_000, MaxOutputTokens: 32_768, AutoCompactTokens: 166_400,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 80, InCatalog: true,
		},
		{
			ID: "mistral-medium-latest", Name: "Mistral Medium", ProviderID: "mistral", ProviderLabel: "Mistral",
			Desc: "Balanced multimodal reasoning",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 75, InCatalog: true,
		},

		// ===== Groq (50% auto prompt caching on gpt-oss) =====
		{
			ID: "openai/gpt-oss-120b", Name: "GPT-OSS 120B (Groq)", ProviderID: "groq", ProviderLabel: "Groq",
			Desc: "Groq flagship open-weights reasoning model (128K context / 65K out)",
			ContextWindow: 128_000, MaxOutputTokens: 65_536, AutoCompactTokens: 83_200,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "none"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: true,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.50, CacheWriteMult: 1.00, Verified: false, PricingNote: "Auto prompt caching 50% off (2h TTL)"},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "openai/gpt-oss-20b", Name: "GPT-OSS 20B (Groq)", ProviderID: "groq", ProviderLabel: "Groq",
			Desc: "Groq fast open-weights reasoning model (128K context / 65K out)",
			ContextWindow: 128_000, MaxOutputTokens: 65_536, AutoCompactTokens: 83_200,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "none"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: true,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.50, CacheWriteMult: 1.00, Verified: false},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "qwen/qwen3.8-27b", Name: "Qwen 3.8 27B (Groq)", ProviderID: "groq", ProviderLabel: "Groq",
			Desc: "Qwen 3.8 27B on Groq LPU",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "none"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: true,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "llama-3.3-70b-versatile", Name: "Llama 3.3 70B", ProviderID: "groq", ProviderLabel: "Groq",
			Desc: "Ultra-fast LPU inference (128K context)",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 80, InCatalog: true,
		},
		{
			ID: "qwen-qwq-32b", Name: "Qwen QwQ 32B", ProviderID: "groq", ProviderLabel: "Groq",
			Desc: "High-speed reasoning on Groq LPU",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 76, InCatalog: true,
		},
		{
			ID: "deepseek-r1-distill-llama-70b", Name: "DeepSeek R1 Distill 70B", ProviderID: "groq", ProviderLabel: "Groq",
			Desc: "Reasoning model on Groq LPU (128K context)",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 72, InCatalog: true,
		},

		// ===== Cerebras =====
		{
			ID: "gpt-oss-120b", Name: "GPT-OSS 120B (Cerebras)", ProviderID: "cerebras", ProviderLabel: "Cerebras",
			Desc: "Cerebras CS-3 wafer-scale reasoning flagship (131K context)",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "qwen-3.8-27b", Name: "Qwen 3.8 27B (Cerebras)", ProviderID: "cerebras", ProviderLabel: "Cerebras",
			Desc: "Cerebras wafer-scale Qwen 3.8 27B",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 95, InCatalog: true,
		},
		{
			ID: "qwen-3-32b", Name: "Qwen 3 32B (Cerebras)", ProviderID: "cerebras", ProviderLabel: "Cerebras",
			Desc: "Wafer-scale ultra-fast coding & reasoning",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 80, InCatalog: true,
		},
		{
			ID: "llama-3.3-70b", Name: "Llama 3.3 70B (Cerebras)", ProviderID: "cerebras", ProviderLabel: "Cerebras",
			Desc: "Cerebras CS-3 wafer-scale inference",
			ContextWindow: 131_072, MaxOutputTokens: 32_768, AutoCompactTokens: 85_000,
			HasTools: true, HasThinking: false, SupportsEffort: false, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: noEffort,
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 75, InCatalog: true,
		},

		// ===== OpenRouter =====
		{
			ID: "openrouter/auto", Name: "OpenRouter Auto", ProviderID: "openrouter", ProviderLabel: "OpenRouter",
			Desc: "Auto-routed optimal frontier model",
			ContextWindow: 200_000, MaxOutputTokens: 32_768, AutoCompactTokens: 130_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "xhigh", "max", "none"},
				Default:      "high",
				WireMode:     EffortWireOpenAIEffort,
				SupportsNone: true,
			},
			Pricing: Pricing{InputPer1M: 1.00, OutputPer1M: 3.00, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "anthropic/claude-opus-5-6", Name: "Claude Opus 5.6 (OpenRouter)", ProviderID: "openrouter", ProviderLabel: "OpenRouter",
			Desc: "Via OpenRouter API (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true},
			Priority: 98, InCatalog: true,
		},
		{
			ID: "anthropic/claude-sonnet-5-6", Name: "Claude Sonnet 5.6 (OpenRouter)", ProviderID: "openrouter", ProviderLabel: "OpenRouter",
			Desc: "Via OpenRouter API (1M context / 128K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 360_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: anthropicAdaptive,
			Pricing: Pricing{InputPer1M: 2.00, OutputPer1M: 10.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite1hMult: 2.00, Verified: true},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "openai/gpt-6.3-astra", Name: "GPT-6.3 Astra (OpenRouter)", ProviderID: "openrouter", ProviderLabel: "OpenRouter",
			Desc: "Via OpenRouter API (1.05M context / 128K out)",
			ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, AutoCompactTokens: 220_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, MaxCompletionTokensParam: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: openAIEffortAlwaysOn,
			Pricing: Pricing{
				InputPer1M: 8.00, OutputPer1M: 40.00,
				LongContextThreshold: 272_000, LongInputPer1M: 16.00, LongOutputPer1M: 60.00,
				CacheReadMult: 0.05, CacheWriteMult: 1.25, CacheWrite30mMult: 1.25, CacheWrite12hMult: 2.50,
				Verified: true,
			},
			Priority: 94, InCatalog: true,
		},
		{
			ID: "google/gemini-4-carbon", Name: "Gemini 4 Carbon (OpenRouter)", ProviderID: "openrouter", ProviderLabel: "OpenRouter",
			Desc: "Via OpenRouter API (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 350_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: geminiLevel,
			Pricing: Pricing{InputPer1M: 4.00, OutputPer1M: 20.00, CacheReadMult: 0.05, CacheWriteMult: 1.25, Verified: true},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "deepseek/deepseek-v4-pro", Name: "DeepSeek V4 Pro (OpenRouter)", ProviderID: "openrouter", ProviderLabel: "OpenRouter",
			Desc: "Open-weights reasoning via OpenRouter (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeChatCompletions, Effort: deepseekEffort,
			Pricing: Pricing{InputPer1M: 1.32, OutputPer1M: 3.96, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true},
			Priority: 90, InCatalog: true,
		},

		// ===== Ollama API (hosted cloud models on ollama.com) =====
		{
			ID: "deepseek-v4.1-flash:cloud", Name: "DeepSeek V4.1 Flash (Ollama API)", ProviderID: "ollama-api", ProviderLabel: "Ollama API",
			Desc: "Hosted Ollama API model (1M context / 384K out)",
			ContextWindow: 1_000_000, MaxOutputTokens: 384_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeOllamaChat,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max", "none"},
				Default:      "high",
				WireMode:     EffortWireOllamaThink,
				SupportsNone: true,
			},
			Pricing: Pricing{
				InputPer1M: 0.30, OutputPer1M: 1.20, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true,
				PricingNote: "Flat base rates + 0.02x cache hit; UTC peak window conflict documented.",
			},
			Priority: 100, InCatalog: true,
		},
		{
			ID: "deepseek-v4-pro:cloud", Name: "DeepSeek V4 Pro (Ollama API)", ProviderID: "ollama-api", ProviderLabel: "Ollama API",
			Desc: "Hosted Ollama API model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 128_000, AutoCompactTokens: 280_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeOllamaChat,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high", "max", "none"},
				Default:      "high",
				WireMode:     EffortWireOllamaThink,
				SupportsNone: true,
			},
			Pricing: Pricing{InputPer1M: 1.32, OutputPer1M: 3.96, CacheReadMult: 0.02, CacheWriteMult: 1.00, Verified: true},
			Priority: 96, InCatalog: true,
		},
		{
			ID: "kimi-k3:cloud", Name: "Kimi K3 (Ollama API)", ProviderID: "ollama-api", ProviderLabel: "Ollama API",
			Desc: "Hosted Ollama API model (1M context)",
			ContextWindow: 1_048_576, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeOllamaChat,
			Effort: EffortSpec{
				Supported:        []string{"auto", "low", "high", "max"},
				Default:          "high",
				WireMode:         EffortWireOllamaThink,
				AlwaysOnThinking: true,
				SupportsNone:     false,
			},
			Pricing: Pricing{InputPer1M: 0.40, OutputPer1M: 1.20, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 92, InCatalog: true,
		},
		{
			ID: "glm-5.3:cloud", Name: "GLM 5.3 (Ollama API)", ProviderID: "ollama-api", ProviderLabel: "Ollama API",
			Desc: "Hosted Ollama API model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeOllamaChat,
			Effort: EffortSpec{
				Supported:        []string{"auto", "low", "high", "max"},
				Default:          "high",
				WireMode:         EffortWireOllamaThink,
				AlwaysOnThinking: true,
				SupportsNone:     false,
			},
			Pricing: Pricing{InputPer1M: 1.40, OutputPer1M: 4.40, CacheReadMult: 0.26 / 1.40, CacheWriteMult: 1.00, Verified: false},
			Priority: 90, InCatalog: true,
		},
		{
			ID: "mistral-large-4:cloud", Name: "Mistral Large 4 (Ollama API)", ProviderID: "ollama-api", ProviderLabel: "Ollama API",
			Desc: "Hosted Ollama API model (1M context)",
			ContextWindow: 1_000_000, MaxOutputTokens: 65_536, AutoCompactTokens: 300_000,
			HasTools: true, HasThinking: true, SupportsEffort: true, IsCloud: true,
			WireMode: WireModeOllamaChat,
			Effort: EffortSpec{
				Supported:    []string{"auto", "low", "medium", "high"},
				Default:      "high",
				WireMode:     EffortWireOllamaThink,
				SupportsNone: false,
			},
			Pricing: Pricing{InputPer1M: 0.40, OutputPer1M: 1.20, CacheReadMult: 0.10, CacheWriteMult: 1.00, Verified: false},
			Priority: 88, InCatalog: true,
		},
	}

	out := make([]ModelSpec, len(raw))
	for i, s := range raw {
		out[i] = finalizeSpec(s)
	}
	return out
}

// All returns a deep copy of all canonical ModelSpec entries in the registry.
func All() []ModelSpec {
	out := make([]ModelSpec, len(canonicalSpecs))
	for i, s := range canonicalSpecs {
		out[i] = cloneSpec(s)
	}
	return out
}

// CatalogForProvider returns the catalog-visible ModelSpec entries for a given provider ID.
func CatalogForProvider(providerID string) []ModelSpec {
	prov := strings.ToLower(strings.TrimSpace(providerID))
	var out []ModelSpec
	for _, s := range canonicalSpecs {
		if s.InCatalog && strings.EqualFold(s.ProviderID, prov) {
			out = append(out, cloneSpec(s))
		}
	}
	return out
}

// Priority returns the sort priority of a model ID (higher appears earlier in pickers).
func Priority(provider, model string) int {
	spec := lookupStatic(provider, model)
	if spec.Priority > 0 {
		return spec.Priority
	}
	low := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(low, "gemini-4"):
		return 94
	case strings.HasPrefix(low, "gemini-3.8"):
		return 92
	case strings.HasPrefix(low, "gemini-3"):
		return 75
	case strings.HasPrefix(low, "gemini-2.5"):
		return 55
	case strings.HasPrefix(low, "claude-opus-5-6") || strings.HasPrefix(low, "claude-opus-5.6"):
		return 100
	case strings.HasPrefix(low, "claude-sonnet-5-6") || strings.HasPrefix(low, "claude-sonnet-5.6"):
		return 98
	case strings.HasPrefix(low, "claude-fable-5-2") || strings.HasPrefix(low, "claude-fable-5.2"):
		return 96
	case strings.HasPrefix(low, "claude-haiku-5-5") || strings.HasPrefix(low, "claude-haiku-5.5"):
		return 94
	case strings.HasPrefix(low, "gpt-6.3"):
		return 100
	case strings.HasPrefix(low, "gpt-6.2"):
		return 96
	case strings.HasPrefix(low, "gpt-6.1"):
		return 94
	case strings.HasPrefix(low, "gpt-6"):
		return 88
	case strings.HasPrefix(low, "qwen4"):
		return 95
	case strings.HasPrefix(low, "qwen3.8"):
		return 88
	case strings.HasPrefix(low, "qwen3.7"):
		return 80
	case strings.HasPrefix(low, "qwen3"):
		return 65
	case strings.HasPrefix(low, "kimi-k3.1"):
		return 98
	case strings.HasPrefix(low, "kimi-k3"):
		return 95
	case strings.HasPrefix(low, "deepseek-v4.1"):
		return 98
	case strings.HasPrefix(low, "deepseek-v4"):
		return 94
	case strings.HasPrefix(low, "glm-5.4"):
		return 99
	case strings.HasPrefix(low, "glm-5.3"):
		return 96
	case strings.HasPrefix(low, "glm-5"):
		return 78
	case strings.HasPrefix(low, "minimax-m4"):
		return 98
	case strings.HasPrefix(low, "minimax-m3"):
		return 88
	case strings.HasPrefix(low, "grok-4.7"):
		return 100
	case strings.HasPrefix(low, "grok-4"):
		return 82
	case strings.HasPrefix(low, "mistral-large-4"):
		return 100
	default:
		return 40
	}
}

// normalizeModelKey converts dotted/dashed Anthropic minor version forms (5.6 vs 5-6) and trims noise.
func normalizeModelKey(model string) string {
	low := strings.ToLower(strings.TrimSpace(model))
	low = strings.TrimPrefix(low, "models/")
	return low
}

func dotToDashClaude(s string) string {
	if !strings.Contains(s, "claude") {
		return s
	}
	return strings.ReplaceAll(s, ".", "-")
}

// Lookup resolves the canonical ModelSpec for (provider, model), applying any registered dynamic override hooks.
func Lookup(provider, model string) ModelSpec {
	var merged Overrides
	hooksMu.RLock()
	hooks := append([]OverrideHook(nil), overrideHooks...)
	hooksMu.RUnlock()

	for _, fn := range hooks {
		ov, ok := fn(provider, model)
		if !ok {
			continue
		}
		if merged.ContextWindowOverride <= 0 && ov.ContextWindowOverride > 0 {
			merged.ContextWindowOverride = ov.ContextWindowOverride
		}
		if merged.CustomContextSize <= 0 && ov.CustomContextSize > 0 {
			merged.CustomContextSize = ov.CustomContextSize
		}
		if merged.RuntimeContextLength <= 0 && ov.RuntimeContextLength > 0 {
			merged.RuntimeContextLength = ov.RuntimeContextLength
		}
		if merged.RuntimeMaxOutput <= 0 && ov.RuntimeMaxOutput > 0 {
			merged.RuntimeMaxOutput = ov.RuntimeMaxOutput
		}
		if merged.RuntimeHasTools == nil && ov.RuntimeHasTools != nil {
			b := *ov.RuntimeHasTools
			merged.RuntimeHasTools = &b
		}
		if merged.RuntimeHasThinking == nil && ov.RuntimeHasThinking != nil {
			b := *ov.RuntimeHasThinking
			merged.RuntimeHasThinking = &b
		}
		if len(merged.RuntimeEffortValues) == 0 && len(ov.RuntimeEffortValues) > 0 {
			merged.RuntimeEffortValues = append([]string(nil), ov.RuntimeEffortValues...)
		}
		if merged.IsCloud == nil && ov.IsCloud != nil {
			b := *ov.IsCloud
			merged.IsCloud = &b
		}
	}

	return LookupWithOverrides(provider, model, merged)
}

// LookupWithOverrides resolves the canonical ModelSpec and applies explicit runtime/user overrides.
func LookupWithOverrides(provider, model string, ov Overrides) ModelSpec {
	spec := lookupStatic(provider, model)

	// Re-apply explicit provider identity for local servers / wrappers.
	rawProv := strings.ToLower(strings.TrimSpace(provider))
	if rawProv != "" && rawProv != "auto" {
		spec.ProviderID = canonicalProviderID(rawProv)
		spec.ProviderLabel = ProviderLabel(spec.ProviderID)
	}
	if model != "" && spec.ID != model {
		spec.ID = model
	}

	isCloudModel := spec.IsCloud || IsCloudModelID(model) || spec.ProviderID == "ollama-api"
	if ov.IsCloud != nil {
		isCloudModel = *ov.IsCloud
	}
	spec.IsCloud = isCloudModel

	// Local models (ollama/llamacpp/lmstudio without :cloud) are always billed $0.
	if IsLocalProvider(spec.ProviderID) && !isCloudModel {
		spec.Pricing = Pricing{
			IsFreeLocal: true,
			Verified:    true,
			PricingNote: "Local inference ($0)",
		}
		if spec.ProviderID == "ollama" {
			spec.WireMode = WireModeOllamaChat
			if spec.HasThinking || spec.SupportsEffort {
				spec.Effort.WireMode = EffortWireOllamaThink
			}
		} else {
			spec.WireMode = WireModeChatCompletions
			if spec.HasThinking || spec.SupportsEffort {
				spec.Effort.WireMode = EffortWireChatTemplateKwargs
			}
		}
	}

	if ov.RuntimeHasTools != nil {
		spec.HasTools = *ov.RuntimeHasTools
	}
	if ov.RuntimeHasThinking != nil {
		spec.HasThinking = *ov.RuntimeHasThinking
		if !*ov.RuntimeHasThinking && len(ov.RuntimeEffortValues) == 0 {
			spec.SupportsEffort = false
			spec.Effort.Supported = nil
			spec.Effort.WireMode = EffortWireNone
		} else if *ov.RuntimeHasThinking {
			spec.SupportsEffort = true
			if spec.Effort.WireMode == EffortWireNone {
				if spec.ProviderID == "ollama" || spec.ProviderID == "ollama-api" {
					spec.Effort.WireMode = EffortWireOllamaThink
				} else if IsLocalProvider(spec.ProviderID) {
					spec.Effort.WireMode = EffortWireChatTemplateKwargs
				} else {
					spec.Effort.WireMode = EffortWireOpenAIEffort
				}
			}
			if len(spec.Effort.Supported) == 0 {
				spec.Effort.Supported = []string{"auto", "low", "medium", "high", "none"}
				spec.Effort.SupportsNone = true
			}
		}
	}
	if len(ov.RuntimeEffortValues) > 0 {
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort.Supported = append([]string(nil), ov.RuntimeEffortValues...)
		spec.Effort.SupportsNone = false
		for _, v := range ov.RuntimeEffortValues {
			if NormalizeEffort(v) == "none" {
				spec.Effort.SupportsNone = true
				break
			}
		}
		spec.Source = "runtime"
	}

	if ov.RuntimeMaxOutput > 0 {
		spec.MaxOutputTokens = ov.RuntimeMaxOutput
	}

	// Context window precedence:
	// 1) ContextWindowOverride (user global setting)
	// 2) CustomContextSize (CustomProvider.ContextSize)
	// 3) RuntimeContextLength (Ollama /api/show, llama.cpp meta.n_ctx_train, LM Studio max_context_length)
	// 4) Static canonical registry
	explicitCtx := 0
	src := ""
	switch {
	case ov.ContextWindowOverride > 0:
		explicitCtx = ov.ContextWindowOverride
		src = "override"
	case ov.CustomContextSize > 0:
		explicitCtx = ov.CustomContextSize
		src = "override"
	case ov.RuntimeContextLength > 0:
		explicitCtx = ov.RuntimeContextLength
		src = "runtime"
	}
	if explicitCtx > 0 {
		origCompact := spec.AutoCompactTokens
		spec.ContextWindow = explicitCtx
		if spec.MaxInputTokens > explicitCtx || spec.MaxInputTokens <= 0 {
			spec.MaxInputTokens = explicitCtx
		}
		// Keep cliff-aware auto-compact budget if it is already below the overridden window;
		// otherwise scale down cleanly to 65% of the overridden context window.
		scaled := defaultAutoCompact(explicitCtx)
		if origCompact > 0 && scaled > origCompact && spec.Pricing.LongContextThreshold > 0 {
			spec.AutoCompactTokens = origCompact
		} else {
			spec.AutoCompactTokens = scaled
		}
		spec.Stage1PruneChars, spec.Stage2PruneChars = computePruneChars(spec.AutoCompactTokens)
		spec.Source = src
	}

	if ov.AutoCompactOverride > 0 {
		maxCtx := spec.ContextWindow
		if spec.MaxInputTokens > 0 && spec.MaxInputTokens < maxCtx {
			maxCtx = spec.MaxInputTokens
		}
		if maxCtx <= 0 {
			maxCtx = DefaultContextLimit
		}
		maxSafe := int(float64(maxCtx) * 0.95)
		if maxSafe < 8_000 {
			maxSafe = maxCtx
		}
		clamped := ov.AutoCompactOverride
		if clamped < 8_000 {
			clamped = 8_000
		}
		if clamped > maxSafe {
			clamped = maxSafe
		}
		spec.AutoCompactTokens = clamped
		spec.Stage1PruneChars, spec.Stage2PruneChars = computePruneChars(spec.AutoCompactTokens)
	}

	return finalizeSpec(spec)
}

func canonicalProviderID(prov string) string {
	switch strings.ToLower(strings.TrimSpace(prov)) {
	case "gemini":
		return "google"
	case "dashscope":
		return "qwen"
	case "moonshot":
		return "kimi"
	case "zhipu":
		return "zai"
	default:
		return strings.ToLower(strings.TrimSpace(prov))
	}
}

func lookupStatic(provider, model string) ModelSpec {
	prov := canonicalProviderID(provider)
	if prov == "" || prov == "auto" {
		prov = DetectProvider(model, "")
	}
	low := normalizeModelKey(model)
	lowDash := dotToDashClaude(low)

	// 1. Exact match on (provider, id)
	for _, s := range canonicalSpecs {
		if strings.EqualFold(s.ProviderID, prov) {
			sid := normalizeModelKey(s.ID)
			if sid == low || dotToDashClaude(sid) == lowDash {
				return cloneSpec(s)
			}
		}
	}

	// 2. OpenRouter / vendor-prefixed wrapper resolution (e.g. "anthropic/claude-opus-5-6")
	if strings.Contains(low, "/") && !strings.HasPrefix(low, "hf.co/") {
		parts := strings.SplitN(low, "/", 2)
		if len(parts) == 2 && parts[1] != "" {
			innerProv := canonicalProviderID(parts[0])
			if innerProv == "x-ai" {
				innerProv = "xai"
			}
			inner := lookupStatic(innerProv, parts[1])
			if inner.Source != "fallback" {
				inner.ID = model
				if prov == "openrouter" {
					inner.ProviderID = "openrouter"
					inner.ProviderLabel = "OpenRouter"
					inner.WireMode = WireModeChatCompletions
				}
				return inner
			}
		}
	}

	// 3. Exact match across providers (handles :cloud stripped, ollama-api, custom wrappers, etc.)
	stripped := strings.TrimSuffix(low, ":cloud")
	strippedDash := dotToDashClaude(stripped)
	for _, s := range canonicalSpecs {
		sid := strings.TrimSuffix(normalizeModelKey(s.ID), ":cloud")
		if sid == stripped || dotToDashClaude(sid) == strippedDash {
			out := cloneSpec(s)
			out.ID = model
			if prov != "" {
				out.ProviderID = prov
				out.ProviderLabel = ProviderLabel(prov)
			}
			if IsCloudModelID(model) {
				out.IsCloud = true
			}
			return out
		}
	}

	// 4. Dated snapshot / prefix match (longest canonical ID wins)
	var best *ModelSpec
	bestLen := 0
	for i := range canonicalSpecs {
		s := &canonicalSpecs[i]
		sid := strings.TrimSuffix(normalizeModelKey(s.ID), ":cloud")
		sidDash := dotToDashClaude(sid)
		if len(sid) < 4 {
			continue
		}
		if (strings.HasPrefix(stripped, sid) || strings.HasPrefix(strippedDash, sidDash)) && len(sid) > bestLen {
			// Ensure boundary so "gpt-5" doesn't collide unexpectedly with non-delimiter suffixes
			matchKey := stripped
			prefix := sid
			if !strings.HasPrefix(stripped, sid) {
				matchKey = strippedDash
				prefix = sidDash
			}
			if len(matchKey) == len(prefix) || isTokenBoundary(matchKey[len(prefix)]) {
				// Prefer matching provider on tie
				if len(sid) > bestLen || (best != nil && strings.EqualFold(s.ProviderID, prov)) {
					best = s
					bestLen = len(sid)
				}
			}
		}
	}
	if best != nil {
		out := cloneSpec(*best)
		out.ID = model
		if prov != "" && prov != "auto" {
			out.ProviderID = prov
			out.ProviderLabel = ProviderLabel(prov)
			if prov == "openrouter" {
				out.WireMode = WireModeChatCompletions
			}
		}
		if IsCloudModelID(model) {
			out.IsCloud = true
		}
		return out
	}

	// 5. Family heuristic fallback (ordered specific -> general)
	return finalizeSpec(fallbackSpec(prov, model, strippedDash))
}

func isTokenBoundary(b byte) bool {
	return b == '-' || b == '_' || b == ':' || b == '.' || b == '@' || b == '/'
}

func fallbackSpec(prov, model, low string) ModelSpec {
	isCloud := IsCloudModelID(model) || (!IsLocalProvider(prov) && prov != "")
	isLocalFree := IsLocalProvider(prov) && !isCloud

	spec := ModelSpec{
		ID:                 model,
		Name:               model,
		ProviderID:         prov,
		ProviderLabel:      ProviderLabel(prov),
		ContextWindow:      DefaultContextLimit,
		MaxOutputTokens:    DefaultMaxOutputTokens,
		BaseOverheadTokens: DefaultBaseOverheadTokens,
		CharsPerToken:      DefaultCharsPerToken,
		HasTools:           true,
		IsCloud:            isCloud,
		WireMode:           ProviderWireMode(prov),
		Effort:             EffortSpec{WireMode: EffortWireNone},
		Pricing: Pricing{
			InputPer1M:     1.00,
			OutputPer1M:    3.00,
			CacheReadMult:  0.10,
			CacheWriteMult: 1.00,
			IsFreeLocal:    isLocalFree,
			Verified:       false,
		},
		Source: "fallback",
	}
	if isLocalFree {
		spec.Pricing.InputPer1M = 0
		spec.Pricing.OutputPer1M = 0
		spec.Pricing.CacheReadMult = 0
		spec.Pricing.CacheWriteMult = 0
	}

	switch {
	case strings.Contains(low, "gpt-6") || strings.Contains(low, "astra"):
		spec.ContextWindow = 1_050_000
		spec.MaxInputTokens = 922_000
		spec.MaxOutputTokens = 128_000
		spec.AutoCompactTokens = 220_000
		spec.MaxCompletionTokensParam = true
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh", "max"}, Default: "medium", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.05
			spec.Pricing.LongContextThreshold = 272_000
		}
	case strings.Contains(low, "gpt-5.6"):
		spec.ContextWindow = 1_050_000
		spec.MaxOutputTokens = 128_000
		spec.AutoCompactTokens = 220_000
		spec.MaxCompletionTokensParam = true
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh", "max"}, Default: "medium", WireMode: EffortWireOpenAIEffort}
	case strings.Contains(low, "gpt-5"):
		spec.ContextWindow = 400_000
		spec.MaxOutputTokens = 128_000
		spec.AutoCompactTokens = 220_000
		spec.MaxCompletionTokensParam = true
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh", "max"}, Default: "medium", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.InputPer1M = 1.25
			spec.Pricing.OutputPer1M = 10.00
		}
	case strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4"):
		spec.ContextWindow = 200_000
		spec.MaxOutputTokens = 100_000
		spec.MaxCompletionTokensParam = true
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "max"}, Default: "medium", WireMode: EffortWireOpenAIEffort}
	case strings.Contains(low, "claude-opus-5") || strings.Contains(low, "claude-sonnet-5") || strings.Contains(low, "claude-fable-5") || strings.Contains(low, "claude-haiku-5") ||
		strings.Contains(low, "claude-opus-4-8") || strings.Contains(low, "claude-opus-4-7") || strings.Contains(low, "claude-sonnet-4-6"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 128_000
		spec.AutoCompactTokens = 360_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh", "max", "none"}, Default: "high", WireMode: EffortWireAnthropicAdaptive, SupportsNone: true}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.05
			spec.Pricing.CacheWriteMult = 1.25
			spec.Pricing.CacheWrite1hMult = 2.00
			switch {
			case strings.Contains(low, "fable"):
				spec.Pricing.InputPer1M = 8.00
				spec.Pricing.OutputPer1M = 40.00
				spec.Pricing.CacheReadMult = 0.025
			case strings.Contains(low, "opus-5"):
				spec.Pricing.InputPer1M = 4.00
				spec.Pricing.OutputPer1M = 20.00
			case strings.Contains(low, "sonnet-5"):
				spec.Pricing.InputPer1M = 2.00
				spec.Pricing.OutputPer1M = 10.00
			case strings.Contains(low, "haiku-5"):
				spec.Pricing.InputPer1M = 0.10
				spec.Pricing.OutputPer1M = 0.50
			}
		}
	case strings.Contains(low, "claude"):
		spec.ContextWindow = 200_000
		spec.MaxOutputTokens = 64_000
		if strings.Contains(low, "-4") || strings.Contains(low, "3-7") {
			spec.HasThinking = true
			spec.SupportsEffort = true
			spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "max", "none"}, Default: "high", WireMode: EffortWireAnthropicBudget, Budgets: map[string]int{"low": 2048, "medium": 8192, "high": 16384, "max": 32768}, SupportsNone: true}
		}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
			spec.Pricing.CacheWriteMult = 1.25
			switch {
			case strings.Contains(low, "opus"):
				spec.Pricing.InputPer1M = 15.00
				spec.Pricing.OutputPer1M = 75.00
			case strings.Contains(low, "sonnet"):
				spec.Pricing.InputPer1M = 3.00
				spec.Pricing.OutputPer1M = 15.00
			case strings.Contains(low, "haiku"):
				spec.Pricing.InputPer1M = 0.80
				spec.Pricing.OutputPer1M = 4.00
			}
		}
	case strings.Contains(low, "gemini-4"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 65_536
		spec.AutoCompactTokens = 350_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh", "none"}, Default: "high", WireMode: EffortWireGeminiLevel, SupportsNone: true}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.05
			spec.Pricing.CacheWriteMult = 1.25
			spec.Pricing.InputPer1M = 4.00
			spec.Pricing.OutputPer1M = 20.00
		}
	case strings.Contains(low, "gemini-3") || strings.Contains(low, "antigravity") || strings.Contains(low, "deep-research"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 65_536
		spec.AutoCompactTokens = 350_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh", "none"}, Default: "high", WireMode: EffortWireGeminiLevel, SupportsNone: true}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
		}
	case strings.Contains(low, "gemini-2.5"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 65_536
		spec.AutoCompactTokens = 350_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "max", "none"}, Default: "high", WireMode: EffortWireGeminiBudget, SupportsNone: true}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
		}
	case strings.Contains(low, "gemini"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 8_192
		spec.AutoCompactTokens = 350_000
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
		}
	case strings.Contains(low, "deepseek-r1-distill"):
		spec.ContextWindow = 131_072
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireOpenAIEffort)
	case strings.Contains(low, "deepseek-v4") || strings.Contains(low, "deepseek-flash") || strings.Contains(low, "dsflash"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 384_000
		spec.AutoCompactTokens = 280_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireDeepSeekThinking)
		if !isLocalFree {
			spec.Pricing.InputPer1M = 0.30
			spec.Pricing.OutputPer1M = 1.20
			spec.Pricing.CacheReadMult = 0.02
		}
	case strings.Contains(low, "deepseek"):
		spec.ContextWindow = 131_072
		spec.HasThinking = strings.Contains(low, "r1") || strings.Contains(low, "reason") || strings.Contains(low, "think")
		spec.SupportsEffort = spec.HasThinking
		if spec.HasThinking {
			spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireDeepSeekThinking)
		}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.02
		}
	case strings.Contains(low, "qwen4"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 262_144
		spec.AutoCompactTokens = 300_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireQwenBudget)
	case strings.Contains(low, "qwen3.8"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 65_536
		spec.AutoCompactTokens = 300_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireQwenBudget)
	case strings.Contains(low, "qwen3") || strings.Contains(low, "qwq") || strings.Contains(low, "qvq"):
		if isCloud {
			spec.ContextWindow = 262_144
		} else {
			spec.ContextWindow = 131_072
		}
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireQwenBudget)
	case strings.Contains(low, "qwen"):
		spec.ContextWindow = 32_768
		if isCloud {
			spec.ContextWindow = 131_072
		}
	case strings.Contains(low, "glm-5.3") || strings.Contains(low, "glm-5.4"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 65_536
		spec.AutoCompactTokens = 300_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireZaiThinking)
		spec.Effort.AlwaysOnThinking = true
		spec.Effort.SupportsNone = false
		if !isLocalFree {
			spec.Pricing.InputPer1M = 1.40
			spec.Pricing.OutputPer1M = 4.40
			spec.Pricing.CacheReadMult = 0.26 / 1.40
		}
	case strings.Contains(low, "glm-5"):
		spec.ContextWindow = 262_144
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireZaiThinking)
	case strings.Contains(low, "kimi-k3"):
		spec.ContextWindow = 1_048_576
		spec.MaxOutputTokens = 65_536
		spec.AutoCompactTokens = 300_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireOpenAIEffort)
		spec.Effort.AlwaysOnThinking = true
		spec.Effort.SupportsNone = false
	case strings.Contains(low, "kimi"):
		spec.ContextWindow = 262_144
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireOpenAIEffort)
	case strings.Contains(low, "minimax-m4") || strings.Contains(low, "minimax-m3") || strings.Contains(low, "minimax-m2.7"):
		spec.ContextWindow = 1_000_000
		spec.MaxOutputTokens = 262_144
		spec.AutoCompactTokens = 300_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireOpenAIEffort)
	case strings.Contains(low, "grok-4.7") || strings.Contains(low, "grok-4.5"):
		spec.ContextWindow = 500_000
		spec.AutoCompactTokens = 180_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh"}, Default: "high", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.25
		}
	case strings.Contains(low, "grok-4.3") || strings.Contains(low, "grok-4.20"):
		spec.ContextWindow = 1_000_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh"}, Default: "high", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.25
		}
	case strings.Contains(low, "grok-4"):
		spec.ContextWindow = 262_144
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high", "xhigh"}, Default: "high", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.25
		}
	case strings.Contains(low, "grok-3"):
		spec.ContextWindow = 131_072
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high"}, Default: "high", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.25
		}
	case strings.Contains(low, "mistral-large-4") || strings.Contains(low, "mistral-large"):
		spec.ContextWindow = 1_000_000
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high"}, Default: "high", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
		}
	case strings.Contains(low, "mistral-small") || strings.Contains(low, "ministral"):
		spec.ContextWindow = 262_144
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = EffortSpec{Supported: []string{"auto", "low", "medium", "high"}, Default: "high", WireMode: EffortWireOpenAIEffort}
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
		}
	case strings.Contains(low, "codestral"):
		spec.ContextWindow = 256_000
		if !isLocalFree {
			spec.Pricing.CacheReadMult = 0.10
		}
	case strings.Contains(low, "gpt-oss"):
		spec.ContextWindow = 128_000
		spec.MaxOutputTokens = 65_536
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireOpenAIEffort)
		if !isLocalFree && prov == "groq" {
			spec.Pricing.CacheReadMult = 0.50
		}
	case strings.Contains(low, "nemotron") || strings.Contains(low, "ornith") || strings.Contains(low, "lfm3") || strings.Contains(low, "gemma-4") || strings.Contains(low, "gemma4"):
		spec.ContextWindow = 131_072
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireChatTemplateKwargs)
	case strings.Contains(low, "cvetka"):
		spec.ContextWindow = 131_072
		spec.HasTools = false
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireChatTemplateKwargs)
	case strings.Contains(low, "reason") || strings.Contains(low, "thinking") || strings.Contains(low, "-r1"):
		spec.HasThinking = true
		spec.SupportsEffort = true
		spec.Effort = localOrEffortWire(prov, isLocalFree, EffortWireOpenAIEffort)
	case IsCloudModelID(model):
		spec.ContextWindow = 262_144
		spec.Pricing.InputPer1M = 0.40
		spec.Pricing.OutputPer1M = 1.20
	}

	return spec
}

func localOrEffortWire(prov string, isLocalFree bool, cloudWire EffortWireMode) EffortSpec {
	wire := cloudWire
	supported := []string{"auto", "low", "medium", "high", "max", "none"}
	if isLocalFree {
		if prov == "ollama" {
			wire = EffortWireOllamaThink
		} else {
			wire = EffortWireChatTemplateKwargs
		}
	} else if prov == "ollama-api" {
		wire = EffortWireOllamaThink
	}
	return EffortSpec{
		Supported:    supported,
		Default:      "high",
		WireMode:     wire,
		SupportsNone: true,
	}
}

// ContextWindow returns the resolved context window limit in tokens for (provider, model), honoring override when > 0.
func ContextWindow(provider, model string, override int) int {
	if override > 0 {
		return override
	}
	return Lookup(provider, model).ContextWindow
}

// AutoCompactBudget returns the safe auto-compaction token budget for (provider, model), honoring override when > 0.
func AutoCompactBudget(provider, model string, override int) int {
	if override > 0 {
		return LookupWithOverrides(provider, model, Overrides{ContextWindowOverride: override}).AutoCompactTokens
	}
	return Lookup(provider, model).AutoCompactTokens
}

// SupportsEffort reports whether the model supports reasoning effort / thinking depth controls.
func SupportsEffort(provider, model string) bool {
	return Lookup(provider, model).SupportsEffort
}

// EffectivePricing resolves any scheduled rate change effective at time now (UTC).
func (p Pricing) EffectivePricing(now time.Time) Pricing {
	out := p
	if p.ScheduledChange != nil && p.ScheduledChange.EffectiveFrom != "" {
		if t, err := time.Parse("2006-01-02", p.ScheduledChange.EffectiveFrom); err == nil {
			if !now.UTC().Before(t) {
				out.InputPer1M = p.ScheduledChange.InputPer1M
				out.OutputPer1M = p.ScheduledChange.OutputPer1M
				if p.ScheduledChange.CacheReadMult > 0 {
					out.CacheReadMult = p.ScheduledChange.CacheReadMult
				}
			}
		}
	}
	return out
}

// CalcCostBreakdown holds detailed cost calculation outputs in USD.
type CalcCostBreakdown struct {
	CostUSD         float64 `json:"cost_usd"`
	BaseCostUSD     float64 `json:"base_cost_usd"`
	SavedUSD        float64 `json:"saved_usd"`
	InputRatePer1M  float64 `json:"input_rate_per_1m"`
	OutputRatePer1M float64 `json:"output_rate_per_1m"`
	CacheReadMult   float64 `json:"cache_read_mult"`
	LongTierApplied bool    `json:"long_tier_applied"`
}

// CalcCost computes the estimated USD cost (including prompt-cache discounts and long-context pricing cliffs) at time.Now().
// inputTokens is total prompt tokens (including cacheReadTokens and cacheWriteTokens).
func CalcCost(provider, model string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int) (costUSD, savedUSD, inputRatePer1M, outputRatePer1M float64) {
	bd := CalcCostAt(provider, model, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens, time.Now())
	return bd.CostUSD, bd.SavedUSD, bd.InputRatePer1M, bd.OutputRatePer1M
}

// CalcCostAt is the deterministic variant of CalcCost evaluated at timestamp now (for scheduled rate changes and tests).
func CalcCostAt(provider, model string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int, now time.Time) CalcCostBreakdown {
	spec := Lookup(provider, model)
	p := spec.Pricing.EffectivePricing(now)
	if p.IsFreeLocal {
		return CalcCostBreakdown{}
	}

	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	if cacheReadTokens < 0 {
		cacheReadTokens = 0
	}
	if cacheWriteTokens < 0 {
		cacheWriteTokens = 0
	}

	inRate := p.InputPer1M
	outRate := p.OutputPer1M
	readMult := p.CacheReadMult
	if readMult <= 0 {
		readMult = 0.10
	}
	writeMult := p.CacheWriteMult
	if writeMult <= 0 {
		writeMult = 1.00
	}

	longTier := false
	if p.LongContextThreshold > 0 && inputTokens > p.LongContextThreshold {
		longTier = true
		if p.LongInputPer1M > 0 {
			inRate = p.LongInputPer1M
		}
		if p.LongOutputPer1M > 0 {
			outRate = p.LongOutputPer1M
		}
		if p.LongCacheReadMult > 0 {
			readMult = p.LongCacheReadMult
		}
	}

	baseCost := (float64(inputTokens)/1_000_000.0)*inRate + (float64(outputTokens)/1_000_000.0)*outRate
	if cacheReadTokens == 0 && cacheWriteTokens == 0 {
		return CalcCostBreakdown{
			CostUSD:         baseCost,
			BaseCostUSD:     baseCost,
			InputRatePer1M:  inRate,
			OutputRatePer1M: outRate,
			CacheReadMult:   readMult,
			LongTierApplied: longTier,
		}
	}

	uncachedIn := inputTokens - cacheReadTokens - cacheWriteTokens
	if uncachedIn < 0 {
		uncachedIn = 0
	}
	actualIn := (float64(uncachedIn)/1_000_000.0)*inRate +
		(float64(cacheReadTokens)/1_000_000.0)*(inRate*readMult) +
		(float64(cacheWriteTokens)/1_000_000.0)*(inRate*writeMult)
	outCost := (float64(outputTokens) / 1_000_000.0) * outRate
	costUSD := actualIn + outCost
	savedUSD := math.Max(0, baseCost-costUSD)

	return CalcCostBreakdown{
		CostUSD:         costUSD,
		BaseCostUSD:     baseCost,
		SavedUSD:        savedUSD,
		InputRatePer1M:  inRate,
		OutputRatePer1M: outRate,
		CacheReadMult:   readMult,
		LongTierApplied: longTier,
	}
}

// DefaultsPayload returns the shared metadata defaults dictionary for API responses (/api/studio/models).
func DefaultsPayload() map[string]any {
	return map[string]any{
		"model":                DefaultModel,
		"effort":               DefaultReasoningEffort,
		"context_limit":        DefaultContextLimit,
		"max_output_tokens":    DefaultMaxOutputTokens,
		"base_overhead_tokens": DefaultBaseOverheadTokens,
		"chars_per_token":      DefaultCharsPerToken,
	}
}
