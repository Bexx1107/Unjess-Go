package modelreg

import (
	"math"
	"testing"
	"time"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestOpenAIGPT63AstraSpecAndPricingCliff(t *testing.T) {
	spec := Lookup("openai", "gpt-6.3-astra")
	if spec.ContextWindow != 1_050_000 {
		t.Fatalf("expected context 1050000, got %d", spec.ContextWindow)
	}
	if spec.MaxInputTokens != 922_000 {
		t.Fatalf("expected max input 922000, got %d", spec.MaxInputTokens)
	}
	if spec.MaxOutputTokens != 128_000 {
		t.Fatalf("expected max output 128000, got %d", spec.MaxOutputTokens)
	}
	if spec.AutoCompactTokens != 220_000 {
		t.Fatalf("expected auto-compact 220000 (below 272K cliff), got %d", spec.AutoCompactTokens)
	}
	if spec.WireMode != WireModeResponses {
		t.Fatalf("expected wire mode responses, got %q", spec.WireMode)
	}
	if !spec.MaxCompletionTokensParam {
		t.Fatalf("expected max_completion_tokens_param true for gpt-6.3-astra")
	}
	if spec.Effort.SupportsNone {
		t.Fatalf("expected gpt-6.3-astra not to support none effort")
	}
	if spec.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("expected cache read mult 0.05, got %v", spec.Pricing.CacheReadMult)
	}
	if spec.Pricing.CacheWrite30mMult != 1.25 || spec.Pricing.CacheWrite12hMult != 2.50 {
		t.Fatalf("expected 30m/12h write mult 1.25/2.50, got %v/%v", spec.Pricing.CacheWrite30mMult, spec.Pricing.CacheWrite12hMult)
	}

	// Short tier (exactly 272,000 input tokens): $8/$40
	short := CalcCostAt("openai", "gpt-6.3-astra", 272_000, 100_000, 200_000, 0, time.Now())
	if short.LongTierApplied {
		t.Fatalf("expected short tier at 272000 input tokens")
	}
	if short.InputRatePer1M != 8.00 || short.OutputRatePer1M != 40.00 {
		t.Fatalf("expected $8/$40 short rate, got $%v/$%v", short.InputRatePer1M, short.OutputRatePer1M)
	}
	// uncached = 72K * $8/1M = 0.576; cached = 200K * $0.40/1M = 0.08; out = 100K * $40/1M = 4.00 => 4.656
	if !almostEqual(short.CostUSD, 4.656, 1e-6) {
		t.Fatalf("expected short cost 4.656, got %.6f", short.CostUSD)
	}

	// Long tier (272,001 input tokens): $16/$60 across ALL tokens
	long := CalcCostAt("openai", "gpt-6.3-astra", 272_001, 100_000, 0, 0, time.Now())
	if !long.LongTierApplied {
		t.Fatalf("expected long tier at 272001 input tokens")
	}
	if long.InputRatePer1M != 16.00 || long.OutputRatePer1M != 60.00 {
		t.Fatalf("expected $16/$60 long rate, got $%v/$%v", long.InputRatePer1M, long.OutputRatePer1M)
	}
}

func TestAnthropicDec2026LineupAndCompat(t *testing.T) {
	opus := Lookup("anthropic", "claude-opus-5-6")
	if opus.ContextWindow != 1_000_000 || opus.MaxOutputTokens != 128_000 || opus.AutoCompactTokens != 360_000 {
		t.Fatalf("unexpected opus-5-6 limits: %+v", opus)
	}
	if opus.Pricing.InputPer1M != 4.00 || opus.Pricing.OutputPer1M != 20.00 || opus.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("unexpected opus-5-6 pricing: %+v", opus.Pricing)
	}
	if opus.WireMode != WireModeAnthropicMessages || opus.Effort.WireMode != EffortWireAnthropicAdaptive {
		t.Fatalf("unexpected opus-5-6 wire mode: %s / %s", opus.WireMode, opus.Effort.WireMode)
	}

	sonnet := Lookup("anthropic", "claude-sonnet-5-6")
	if sonnet.Pricing.InputPer1M != 2.00 || sonnet.Pricing.OutputPer1M != 10.00 || sonnet.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("unexpected sonnet-5-6 pricing: %+v", sonnet.Pricing)
	}

	fable := Lookup("anthropic", "claude-fable-5-2")
	if fable.Pricing.InputPer1M != 8.00 || fable.Pricing.OutputPer1M != 40.00 || fable.Pricing.CacheReadMult != 0.025 {
		t.Fatalf("unexpected fable-5-2 pricing: %+v", fable.Pricing)
	}

	haiku := Lookup("anthropic", "claude-haiku-5-5")
	if haiku.ContextWindow != 1_000_000 || haiku.MaxOutputTokens != 128_000 || haiku.AutoCompactTokens != 360_000 {
		t.Fatalf("unexpected haiku-5-5 limits: %+v", haiku)
	}
	hShort := CalcCostAt("anthropic", "claude-haiku-5-5", 100_000, 10_000, 0, 0, time.Now())
	hLong := CalcCostAt("anthropic", "claude-haiku-5-5", 100_001, 10_000, 0, 0, time.Now())
	if hShort.InputRatePer1M != 0.10 || hLong.InputRatePer1M != 0.50 {
		t.Fatalf("expected haiku 5.5 100K threshold ($0.10 -> $0.50), got %v -> %v", hShort.InputRatePer1M, hLong.InputRatePer1M)
	}

	// Backward-compat: dotted version and bare claude-opus-5 must not fall back to $15/$75.
	opusDotted := Lookup("anthropic", "claude-opus-5.6-20261101")
	if opusDotted.Pricing.InputPer1M != 4.00 {
		t.Fatalf("expected dated dotted claude-opus-5.6 $4/1M, got %v", opusDotted.Pricing.InputPer1M)
	}
	opus5 := Lookup("anthropic", "claude-opus-5")
	if opus5.Pricing.InputPer1M != 4.00 || opus5.ContextWindow != 1_000_000 {
		t.Fatalf("expected claude-opus-5 $4/1M & 1M ctx, got %v / %d", opus5.Pricing.InputPer1M, opus5.ContextWindow)
	}
	sonnet46 := Lookup("anthropic", "claude-sonnet-4-6")
	if sonnet46.ContextWindow != 1_000_000 {
		t.Fatalf("expected claude-sonnet-4-6 1M ctx, got %d", sonnet46.ContextWindow)
	}
}

func TestGeminiDec2026PricingAndScheduledRateChange(t *testing.T) {
	carbon := Lookup("google", "gemini-4-carbon")
	if carbon.Pricing.InputPer1M != 4.00 || carbon.Pricing.OutputPer1M != 20.00 || carbon.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("unexpected gemini-4-carbon pricing: %+v", carbon.Pricing)
	}
	if carbon.AutoCompactTokens != 350_000 {
		t.Fatalf("expected auto-compact 350000, got %d", carbon.AutoCompactTokens)
	}

	neon := Lookup("google", "gemini-4-neon")
	if neon.Pricing.InputPer1M != 3.00 || neon.Pricing.OutputPer1M != 15.00 || neon.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("unexpected gemini-4-neon pricing: %+v", neon.Pricing)
	}

	hydrogen := Lookup("google", "gemini-4-hydrogen")
	if hydrogen.Pricing.InputPer1M != 1.50 || hydrogen.Pricing.OutputPer1M != 7.50 || hydrogen.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("unexpected gemini-4-hydrogen pricing: %+v", hydrogen.Pricing)
	}

	// Scheduled rate doubling on 2027-01-01 for gemini-3.8-flash
	before := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	after := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	bCost := CalcCostAt("google", "gemini-3.8-flash", 1_000_000, 1_000_000, 0, 0, before)
	aCost := CalcCostAt("google", "gemini-3.8-flash", 1_000_000, 1_000_000, 0, 0, after)
	if bCost.InputRatePer1M != 0.75 || bCost.OutputRatePer1M != 3.75 {
		t.Fatalf("expected pre-2027 gemini-3.8-flash $0.75/$3.75, got $%v/$%v", bCost.InputRatePer1M, bCost.OutputRatePer1M)
	}
	if aCost.InputRatePer1M != 1.50 || aCost.OutputRatePer1M != 7.50 {
		t.Fatalf("expected 2027+ gemini-3.8-flash $1.50/$7.50, got $%v/$%v", aCost.InputRatePer1M, aCost.OutputRatePer1M)
	}

	// Legacy non-thinking Gemini 2.0 Flash must NOT report effort support.
	if SupportsEffort("google", "gemini-2.0-flash") {
		t.Fatalf("expected gemini-2.0-flash SupportsEffort=false")
	}

	// Preview models must get 1M context, not 32768.
	if ctx := ContextWindow("google", "antigravity-preview-latest", 0); ctx != 1_000_000 {
		t.Fatalf("expected antigravity-preview-latest 1M ctx, got %d", ctx)
	}
	if ctx := ContextWindow("google", "deep-research-max-preview-04-2026", 0); ctx != 1_000_000 {
		t.Fatalf("expected deep-research-max-preview-04-2026 1M ctx, got %d", ctx)
	}
}

func TestDeepSeekGrokQwenZaiMiniMaxAndLocalFree(t *testing.T) {
	ds := Lookup("deepseek", "deepseek-v4.1-flash:1214")
	if ds.ContextWindow != 1_000_000 || ds.AutoCompactTokens != 280_000 {
		t.Fatalf("unexpected deepseek-v4.1-flash:1214 limits: %+v", ds)
	}
	if ds.Pricing.InputPer1M != 0.30 || ds.Pricing.OutputPer1M != 1.20 || ds.Pricing.CacheReadMult != 0.02 {
		t.Fatalf("unexpected deepseek-v4.1-flash:1214 pricing: %+v", ds.Pricing)
	}
	// Cache hit cost check: 1M cached input tokens = $0.006
	dsCost := CalcCostAt("deepseek", "deepseek-v4.1-flash", 1_000_000, 0, 1_000_000, 0, time.Now())
	if !almostEqual(dsCost.CostUSD, 0.006, 1e-6) {
		t.Fatalf("expected deepseek cached 1M input cost 0.006, got %.6f", dsCost.CostUSD)
	}

	// Groq distill must be 128K (131072), NOT 262144.
	if ctx := ContextWindow("groq", "deepseek-r1-distill-llama-70b", 0); ctx != 131_072 {
		t.Fatalf("expected deepseek-r1-distill-llama-70b 131072 ctx, got %d", ctx)
	}

	// xAI Grok 4.7 uses Responses API and has 200K pricing cliff.
	grok := Lookup("xai", "grok-4.7")
	if grok.WireMode != WireModeResponses || grok.ContextWindow != 500_000 || grok.AutoCompactTokens != 180_000 {
		t.Fatalf("unexpected grok-4.7 spec: %+v", grok)
	}
	gShort := CalcCostAt("xai", "grok-4.7", 199_999, 0, 0, 0, time.Now())
	gLong := CalcCostAt("xai", "grok-4.7", 200_000, 0, 0, 0, time.Now())
	if gShort.InputRatePer1M != 2.00 || gLong.InputRatePer1M != 4.00 {
		t.Fatalf("expected grok-4.7 200K cliff ($2 -> $4), got %v -> %v", gShort.InputRatePer1M, gLong.InputRatePer1M)
	}
	if ctx := ContextWindow("xai", "grok-3-latest", 0); ctx != 131_072 {
		t.Fatalf("expected grok-3-latest 131072 ctx, got %d", ctx)
	}

	// Qwen 4 must support reasoning effort and 1M ctx.
	qwen4 := Lookup("qwen", "qwen4-max")
	if !qwen4.SupportsEffort || qwen4.ContextWindow != 1_000_000 || qwen4.Pricing.InputPer1M != 1.50 || qwen4.Pricing.OutputPer1M != 4.50 {
		t.Fatalf("unexpected qwen4-max spec: %+v", qwen4)
	}
	if !SupportsEffort("qwen", "qwen4-35b-a3b") {
		t.Fatalf("expected qwen4-35b-a3b SupportsEffort=true")
	}

	// Z.ai GLM 5.3 always-on thinking.
	glm := Lookup("zai", "glm-5.3")
	if glm.ContextWindow != 1_000_000 || !glm.Effort.AlwaysOnThinking || glm.Effort.SupportsNone {
		t.Fatalf("unexpected glm-5.3 spec: %+v", glm)
	}

	// MiniMax M4 1M ctx, $0.80/$3.10.
	mm := Lookup("minimax", "MiniMax-M4")
	if mm.ContextWindow != 1_000_000 || mm.Pricing.InputPer1M != 0.80 || mm.Pricing.OutputPer1M != 3.10 {
		t.Fatalf("unexpected MiniMax-M4 spec: %+v", mm)
	}

	// Local backends (ollama, llamacpp, lmstudio) MUST be billed $0!
	for _, prov := range []string{"ollama", "llamacpp", "lmstudio"} {
		cost, saved, inRate, outRate := CalcCost(prov, "some-local-gguf-model", 100_000, 20_000, 50_000, 0)
		if cost != 0 || saved != 0 || inRate != 0 || outRate != 0 {
			t.Fatalf("expected local %s billed $0, got cost=%v in=%v out=%v", prov, cost, inRate, outRate)
		}
	}

	// Hosted :cloud model via ollama daemon must NOT be free.
	cloudCost, _, cloudIn, _ := CalcCost("ollama", "deepseek-v4.1-flash:cloud", 1_000_000, 0, 0, 0)
	if cloudCost <= 0 || cloudIn != 0.30 {
		t.Fatalf("expected ollama :cloud deepseek-v4.1-flash billed $0.30/1M, got cost=%v in=%v", cloudCost, cloudIn)
	}
}

func TestNormalizeEffortPreservesXHigh(t *testing.T) {
	cases := map[string]string{
		"low":      "low",
		"min":      "low",
		"minimal":  "low",
		"med":      "medium",
		"balanced": "medium",
		"high":     "high",
		"xhigh":    "xhigh",
		"extra-high": "xhigh",
		"max":      "max",
		"maximum":  "max",
		"off":      "none",
		"disabled": "none",
		"none":     "none",
		"auto":     "auto",
		"":         "auto",
	}
	for in, want := range cases {
		if got := NormalizeEffort(in); got != want {
			t.Errorf("NormalizeEffort(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectProviderAndOpenRouterWrapper(t *testing.T) {
	cases := map[string]string{
		"deepseek-v4.1-flash": "deepseek",
		"glm-5.3":             "zai",
		"MiniMax-M4":          "minimax",
		"grok-4.7":            "xai",
		"qwen4-max":           "qwen",
		"mistral-large-4":     "mistral",
		"kimi-k3.1-pro":       "kimi",
		"hf.co/unsloth/foo":   "ollama",
		"gpt-6.3-astra":       "openai",
		"claude-opus-5-6":     "anthropic",
		"gemini-4-carbon":     "google",
		"openai/gpt-oss-120b": "groq",
		"deepseek-r1-distill-llama-70b": "groq",
	}
	for model, want := range cases {
		if got := DetectProvider(model, ""); got != want {
			t.Errorf("DetectProvider(%q) = %q, want %q", model, got, want)
		}
	}

	orGrok := Lookup("openrouter", "x-ai/grok-4.7")
	if orGrok.ProviderID != "openrouter" || orGrok.WireMode != WireModeChatCompletions || orGrok.ContextWindow != 500_000 || orGrok.Pricing.InputPer1M != 2.00 {
		t.Fatalf("unexpected openrouter x-ai/grok-4.7 spec: %+v", orGrok)
	}
}

func TestDynamicOverridesAndHooks(t *testing.T) {
	ClearOverrideHooks()
	defer ClearOverrideHooks()

	// Hook supplies Ollama /api/show context_length
	RegisterOverrideHook(func(provider, model string) (Overrides, bool) {
		if provider == "ollama" && model == "custom-local:8b" {
			think := true
			return Overrides{
				RuntimeContextLength: 131_072,
				RuntimeHasThinking:   &think,
				RuntimeEffortValues:  []string{"low", "medium", "high"},
			}, true
		}
		return Overrides{}, false
	})

	spec := Lookup("ollama", "custom-local:8b")
	if spec.ContextWindow != 131_072 || !spec.SupportsEffort || spec.Source != "runtime" {
		t.Fatalf("expected hook override applied, got %+v", spec)
	}

	// Explicit ContextWindowOverride beats CustomContextSize and RuntimeContextLength.
	ov := LookupWithOverrides("openai", "gpt-6.3-astra", Overrides{
		ContextWindowOverride: 500_000,
		CustomContextSize:     300_000,
		RuntimeContextLength:  200_000,
	})
	if ov.ContextWindow != 500_000 || ov.Source != "override" {
		t.Fatalf("expected ContextWindowOverride precedence (500000), got %d (%s)", ov.ContextWindow, ov.Source)
	}
	// Cliff-aware auto-compact stays at 220K even when override is 500K.
	if ov.AutoCompactTokens != 220_000 {
		t.Fatalf("expected cliff-aware auto-compact preserved at 220000, got %d", ov.AutoCompactTokens)
	}
}

func TestAllCatalogInvariants(t *testing.T) {
	all := All()
	if len(all) == 0 {
		t.Fatal("expected non-empty registry")
	}
	for _, s := range all {
		if s.ID == "" || s.ProviderID == "" {
			t.Errorf("spec missing ID or ProviderID: %+v", s)
		}
		if s.ContextWindow <= 0 {
			t.Errorf("%s/%s has invalid ContextWindow %d", s.ProviderID, s.ID, s.ContextWindow)
		}
		if s.MaxOutputTokens <= 0 {
			t.Errorf("%s/%s has invalid MaxOutputTokens %d", s.ProviderID, s.ID, s.MaxOutputTokens)
		}
		if s.AutoCompactTokens <= 0 || s.AutoCompactTokens > s.ContextWindow {
			t.Errorf("%s/%s has invalid AutoCompactTokens %d (ctx %d)", s.ProviderID, s.ID, s.AutoCompactTokens, s.ContextWindow)
		}
		if s.WireMode == "" {
			t.Errorf("%s/%s missing WireMode", s.ProviderID, s.ID)
		}
		if s.Priority <= 0 {
			t.Errorf("%s/%s missing Priority", s.ProviderID, s.ID)
		}
		if !s.Pricing.IsFreeLocal && (s.Pricing.InputPer1M <= 0 || s.Pricing.OutputPer1M <= 0) {
			t.Errorf("%s/%s has zero pricing while not free local", s.ProviderID, s.ID)
		}
	}
}

func TestParseTokenBudgetAndAutoCompactOverride(t *testing.T) {
	if v, err := ParseTokenBudget("default", 1_000_000); err != nil || v != 0 {
		t.Fatalf("expected default->0, got %d err=%v", v, err)
	}
	if v, err := ParseTokenBudget("400k", 1_000_000); err != nil || v != 400_000 {
		t.Fatalf("expected 400k->400000, got %d err=%v", v, err)
	}
	if v, err := ParseTokenBudget("1m", 1_000_000); err != nil || v != 1_000_000 {
		t.Fatalf("expected 1m->1000000, got %d err=%v", v, err)
	}
	if v, err := ParseTokenBudget("max", 1_000_000); err != nil || v != 950_000 {
		t.Fatalf("expected max->950000, got %d err=%v", v, err)
	}
	if _, err := ParseTokenBudget("2k", 1_000_000); err == nil {
		t.Fatalf("expected error for <8k threshold")
	}

	spec := LookupWithOverrides("anthropic", "claude-opus-5-6", Overrides{AutoCompactOverride: 400_000})
	if spec.AutoCompactTokens != 400_000 {
		t.Fatalf("expected AutoCompactTokens=400000, got %d", spec.AutoCompactTokens)
	}
	if spec.Stage1PruneChars <= 0 || spec.Stage2PruneChars <= spec.Stage1PruneChars {
		t.Fatalf("expected recomputed prune chars, got s1=%d s2=%d", spec.Stage1PruneChars, spec.Stage2PruneChars)
	}

	// Oversized override is clamped to 95% of context window
	clamped := LookupWithOverrides("anthropic", "claude-opus-5-6", Overrides{AutoCompactOverride: 2_000_000})
	if clamped.AutoCompactTokens != 950_000 {
		t.Fatalf("expected clamped AutoCompactTokens=950000, got %d", clamped.AutoCompactTokens)
	}
}
