package config

import (
	"fmt"
	"strconv"
	"strings"

	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/version"
)

// RedactedKeyPlaceholder is returned by SerializeSettingsDict in place of stored API keys and PINs.
const RedactedKeyPlaceholder = "***REDACTED***"

// ClearKeySentinel instructs ApplySettingsUpdate to explicitly delete an existing stored secret.
const ClearKeySentinel = "__CLEAR__"

// IsRedactedPlaceholder reports whether val is a redacted placeholder marker rather than a real secret.
func IsRedactedPlaceholder(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	return trimmed == RedactedKeyPlaceholder ||
		trimmed == "REDACTED" ||
		trimmed == "[REDACTED]" ||
		strings.HasPrefix(trimmed, "***") ||
		strings.HasPrefix(trimmed, "•••")
}

func redactSecret(val string) string {
	if strings.TrimSpace(val) == "" {
		return ""
	}
	return RedactedKeyPlaceholder
}

func keyHint(val string) string {
	trimmed := strings.TrimSpace(val)
	if len(trimmed) < 12 {
		return ""
	}
	return "…" + trimmed[len(trimmed)-4:]
}

// SerializeSettingsDict returns the settings payload for GET /api/studio/settings.
// All API keys and mobile_pin are redacted; clients receive has_<provider>_key booleans
// and optional safe last-4 hints for long keys.
func SerializeSettingsDict(s *Settings) map[string]any {
	if s == nil {
		s = LoadConfig()
	}
	mergedKeys := make(map[string]string, len(s.APIKeys))
	for k, v := range s.APIKeys {
		mergedKeys[k] = v
	}
	savedKeys, _ := loadSavedKeys(DefaultKeysPath)
	for k, v := range savedKeys {
		if existing, ok := mergedKeys[k]; !ok || existing == "" {
			mergedKeys[k] = v
		}
	}

	redactedKeys := make(map[string]string, len(mergedKeys))
	hints := make(map[string]string)
	for k, v := range mergedKeys {
		if strings.TrimSpace(v) != "" {
			redactedKeys[k] = RedactedKeyPlaceholder
			if h := keyHint(v); h != "" {
				hints[k] = h
			}
		}
	}

	ollamaKey := mergedKeys["ollama-api"]
	if ollamaKey == "" {
		ollamaKey = mergedKeys["ollama"]
	}

	googleKey := mergedKeys["google"]
	if googleKey == "" {
		googleKey = mergedKeys["gemini"]
	}

	fallbackChain := s.FallbackChain
	if fallbackChain == nil {
		fallbackChain = []string{}
	}

	starredModels := s.StarredModels
	if starredModels == nil {
		starredModels = []string{}
	}

	ignorePatterns := s.IgnorePatterns
	if ignorePatterns == nil {
		ignorePatterns = []string{}
	}

	autoCompactOverrides := make(map[string]int, len(s.AutoCompactOverrides))
	for k, v := range s.AutoCompactOverrides {
		if v > 0 {
			autoCompactOverrides[strings.ToLower(strings.TrimSpace(k))] = v
		}
	}

	return map[string]any{
		// Model & Provider
		"default_model":       s.Model,
		"model":               s.Model,
		"provider":            s.Provider,
		"ollama_base_url":     s.OllamaBaseURL,
		"ollama_api_base_url": s.OllamaAPIBaseURL,
		"lmstudio_base_url":   s.LMStudioBaseURL,
		"llamacpp_base_url":   s.LlamaCppBaseURL,
		"kimi_base_url":       s.KimiBaseURL,
		"qwen_base_url":       s.QwenBaseURL,
		"deepseek_base_url":   s.DeepSeekBaseURL,
		"zai_base_url":        s.ZaiBaseURL,
		"minimax_base_url":    s.MiniMaxBaseURL,

		// Redacted API Keys + presence booleans
		"api_keys":            redactedKeys,
		"api_key_hints":       hints,
		"ollama_api_key":      redactSecret(ollamaKey),
		"has_ollama_key":      ollamaKey != "",
		"openai_api_key":      redactSecret(mergedKeys["openai"]),
		"has_openai_key":      strings.TrimSpace(mergedKeys["openai"]) != "",
		"anthropic_api_key":   redactSecret(mergedKeys["anthropic"]),
		"has_anthropic_key":   strings.TrimSpace(mergedKeys["anthropic"]) != "",
		"google_api_key":      redactSecret(googleKey),
		"has_google_key":      strings.TrimSpace(googleKey) != "",
		"groq_api_key":        redactSecret(mergedKeys["groq"]),
		"has_groq_key":        strings.TrimSpace(mergedKeys["groq"]) != "",
		"mistral_api_key":     redactSecret(mergedKeys["mistral"]),
		"has_mistral_key":     strings.TrimSpace(mergedKeys["mistral"]) != "",
		"xai_api_key":         redactSecret(mergedKeys["xai"]),
		"has_xai_key":         strings.TrimSpace(mergedKeys["xai"]) != "",
		"openrouter_api_key":  redactSecret(mergedKeys["openrouter"]),
		"has_openrouter_key":  strings.TrimSpace(mergedKeys["openrouter"]) != "",
		"cerebras_api_key":    redactSecret(mergedKeys["cerebras"]),
		"has_cerebras_key":    strings.TrimSpace(mergedKeys["cerebras"]) != "",
		"kimi_api_key":        redactSecret(mergedKeys["kimi"]),
		"has_kimi_key":        strings.TrimSpace(mergedKeys["kimi"]) != "",
		"qwen_api_key":        redactSecret(mergedKeys["qwen"]),
		"has_qwen_key":        strings.TrimSpace(mergedKeys["qwen"]) != "",
		"deepseek_api_key":    redactSecret(mergedKeys["deepseek"]),
		"has_deepseek_key":    strings.TrimSpace(mergedKeys["deepseek"]) != "",
		"zai_api_key":         redactSecret(mergedKeys["zai"]),
		"has_zai_key":         strings.TrimSpace(mergedKeys["zai"]) != "",
		"minimax_api_key":     redactSecret(mergedKeys["minimax"]),
		"has_minimax_key":     strings.TrimSpace(mergedKeys["minimax"]) != "",

		// Behavior & Execution
		"max_iterations":            s.MaxIterations,
		"subagent_max_turns":        s.SubagentMaxTurns,
		"subagent_model":            s.SubagentModel,
		"ask_before_subagent_spawn": s.AskBeforeSubagentSpawn,
		"command_timeout":           s.CommandTimeout,
		"llm_timeout":               s.LLMTimeout,
		"planning_mode":             s.PlanningMode,
		"reasoning_effort":          s.ReasoningEffort,
		"confirm_commands":          s.ConfirmCommands,
		"strict_workspace_sandbox":  s.StrictWorkspaceSandbox,
		"enable_compaction":         s.EnableCompaction,
		"enable_stuck_detection":    s.EnableStuckDetection,
		"context_window_override":   s.ContextWindowOverride,
		"auto_compact_tokens":       s.AutoCompactTokens,
		"auto_compact_overrides":    autoCompactOverrides,
		"ignore_patterns":           ignorePatterns,

		// Display, Theme & Mobile / Network Security
		"verbosity":               s.Verbosity,
		"language":                s.Language,
		"accent_color":            s.AccentColor,
		"show_diffs":              s.ShowDiffs,
		"show_cost":               s.ShowCost,
		"show_stats":              s.ShowStats,
		"enable_completion_sound": s.EnableCompletionSound,
		"mobile_enabled":          s.MobileEnabled,
		"allow_network_access":    s.AllowNetworkAccess,
		"enable_pin_auth":         s.EnablePinAuth,
		"network_port":            s.NetworkPort,
		"mobile_port":             s.MobilePort,
		"mobile_pin":              redactSecret(s.MobilePin),
		"has_mobile_pin":          strings.TrimSpace(s.MobilePin) != "",
		"network_auth_warning":    s.NetworkAuthWarning(),

		// Budget, Free Mode & RAG
		"max_cost_per_session":   s.MaxCostPerSession,
		"max_tokens_per_message": s.MaxTokensPerMessage,
		"free_mode_enabled":      s.FreeModeEnabled,
		"fallback_chain":         fallbackChain,
		"starred_models":         starredModels,
		"enable_rag":             s.EnableRAG,

		// Frontier & Worktree v2.1.0
		"shadow_worktree_mode": s.ShadowWorktreeMode,
		"smart_model_routing":  s.SmartModelRouting,

		// Auto-Updater
		"auto_update_enabled": s.AutoUpdateEnabled,
		"update_server_url": func() string {
			if s.UpdateServerURL != "" {
				return s.UpdateServerURL
			}
			return "https://unjess.si/releases/version.json"
		}(),
		"current_version": version.Current,
	}
}

// Helper conversion functions for loose types from JSON input.
func parseString(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	return strings.TrimSpace(fmt.Sprint(v)), true
}

func parseInt(v any) (int, bool) {
	switch val := v.(type) {
	case int:
		return val, true
	case int64:
		return int(val), true
	case float64:
		return int(val), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func parseFloat64(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, true
	case int:
		return float64(val), true
	case int64:
		return float64(val), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
			return f, true
		}
	}
	return 0.0, false
}

func parseBool(v any) (bool, bool) {
	switch val := v.(type) {
	case bool:
		return val, true
	case string:
		trimmed := strings.ToLower(strings.TrimSpace(val))
		if trimmed == "true" || trimmed == "1" || trimmed == "yes" {
			return true, true
		} else if trimmed == "false" || trimmed == "0" || trimmed == "no" {
			return false, true
		}
	case int, int64, float64:
		n, _ := parseInt(v)
		return n != 0, true
	}
	return false, false
}

// applySecretUpdate updates or preserves a provider key without letting empty strings
// or redacted placeholders overwrite existing secrets unintentionally.
func applySecretUpdate(keys map[string]string, prov string, rawVal any) {
	if rawVal == nil {
		return
	}
	valStr := strings.TrimSpace(fmt.Sprint(rawVal))
	if valStr == "" || IsRedactedPlaceholder(valStr) {
		return
	}
	if valStr == ClearKeySentinel {
		delete(keys, prov)
		if prov == "google" {
			delete(keys, "gemini")
		}
		if prov == "ollama-api" {
			delete(keys, "ollama")
		}
		return
	}
	keys[prov] = valStr
	if prov == "google" {
		keys["gemini"] = valStr
	}
	if prov == "ollama-api" {
		keys["ollama"] = valStr
	}
}

// ApplySettingsUpdate updates settings from a JSON body (e.g. POST/PUT /api/studio/settings),
// preserves existing secrets when clients echo redacted placeholders or empty values,
// and persists config.yaml and keys.yaml atomically.
func ApplySettingsUpdate(s *Settings, body map[string]any) error {
	if s == nil {
		s = LoadConfig()
	}
	if s.APIKeys == nil {
		s.APIKeys = make(map[string]string)
	}
	// Ensure existing keys on disk are loaded into s.APIKeys before applying partial updates
	// so keys.yaml is never wiped unintentionally.
	savedKeys, savedPool := loadSavedKeys(DefaultKeysPath)
	for k, v := range savedKeys {
		if _, exists := s.APIKeys[k]; !exists || s.APIKeys[k] == "" {
			s.APIKeys[k] = v
		}
	}
	if s.APIKeyPool == nil {
		s.APIKeyPool = make(map[string][]string)
	}
	for k, v := range savedPool {
		if _, exists := s.APIKeyPool[k]; !exists || len(s.APIKeyPool[k]) == 0 {
			s.APIKeyPool[k] = v
		}
	}

	// Explicit key deletions (e.g. {"clear_api_keys": ["openai"]})
	if val, ok := body["clear_api_keys"]; ok && val != nil {
		var toClear []string
		switch v := val.(type) {
		case []string:
			toClear = v
		case []any:
			for _, item := range v {
				if item != nil {
					toClear = append(toClear, fmt.Sprint(item))
				}
			}
		case string:
			toClear = strings.Split(v, ",")
		}
		for _, prov := range toClear {
			p := strings.ToLower(strings.TrimSpace(prov))
			if p == "" {
				continue
			}
			delete(s.APIKeys, p)
			if p == "google" {
				delete(s.APIKeys, "gemini")
			}
			if p == "ollama" || p == "ollama-api" {
				delete(s.APIKeys, "ollama")
				delete(s.APIKeys, "ollama-api")
			}
		}
	}

	// Model & Provider
	if val, ok := body["default_model"]; ok && val != nil {
		s.Model = strings.TrimSpace(fmt.Sprint(val))
	} else if val, ok := body["model"]; ok && val != nil {
		s.Model = strings.TrimSpace(fmt.Sprint(val))
	}

	if val, ok := body["provider"]; ok && val != nil {
		s.Provider = strings.TrimSpace(fmt.Sprint(val))
	}

	// Base URLs
	urlFields := map[string]*string{
		"ollama_base_url":     &s.OllamaBaseURL,
		"ollama_api_base_url": &s.OllamaAPIBaseURL,
		"lmstudio_base_url":   &s.LMStudioBaseURL,
		"llamacpp_base_url":   &s.LlamaCppBaseURL,
		"kimi_base_url":       &s.KimiBaseURL,
		"qwen_base_url":       &s.QwenBaseURL,
		"deepseek_base_url":   &s.DeepSeekBaseURL,
		"zai_base_url":        &s.ZaiBaseURL,
		"minimax_base_url":    &s.MiniMaxBaseURL,
	}
	for field, target := range urlFields {
		if val, ok := body[field]; ok && val != nil {
			*target = strings.TrimSpace(fmt.Sprint(val))
		}
	}

	// API Keys map (preserve existing key on empty or redacted placeholder)
	if val, ok := body["api_keys"]; ok {
		if keyMap, ok := val.(map[string]any); ok {
			for k, v := range keyMap {
				applySecretUpdate(s.APIKeys, k, v)
			}
		} else if keyMapStr, ok := val.(map[string]string); ok {
			for k, v := range keyMapStr {
				applySecretUpdate(s.APIKeys, k, v)
			}
		}
	}

	// Ollama API key convenience
	if val, ok := body["ollama_api_key"]; ok {
		applySecretUpdate(s.APIKeys, "ollama-api", val)
	}

	// Cloud Provider Keys convenience mapping
	keyMapping := map[string]string{
		"openai_api_key":     "openai",
		"anthropic_api_key":  "anthropic",
		"google_api_key":     "google",
		"groq_api_key":       "groq",
		"mistral_api_key":    "mistral",
		"xai_api_key":        "xai",
		"openrouter_api_key": "openrouter",
		"cerebras_api_key":   "cerebras",
		"kimi_api_key":       "kimi",
		"qwen_api_key":       "qwen",
		"deepseek_api_key":   "deepseek",
		"zai_api_key":        "zai",
		"minimax_api_key":    "minimax",
	}
	for bodyKey, prov := range keyMapping {
		if val, ok := body[bodyKey]; ok {
			applySecretUpdate(s.APIKeys, prov, val)
		}
	}

	// Behavior & Execution
	if val, ok := body["max_iterations"]; ok {
		if n, ok := parseInt(val); ok {
			s.MaxIterations = n
		}
	}
	if val, ok := body["subagent_max_turns"]; ok {
		if n, ok := parseInt(val); ok {
			s.SubagentMaxTurns = n
		}
	}
	if val, ok := body["subagent_model"]; ok && val != nil {
		s.SubagentModel = strings.TrimSpace(fmt.Sprint(val))
	}
	if val, ok := body["ask_before_subagent_spawn"]; ok {
		if b, ok := parseBool(val); ok {
			s.AskBeforeSubagentSpawn = b
		}
	}
	if val, ok := body["command_timeout"]; ok {
		if n, ok := parseInt(val); ok {
			s.CommandTimeout = n
		}
	}
	if val, ok := body["llm_timeout"]; ok {
		if f, ok := parseFloat64(val); ok {
			s.LLMTimeout = f
		}
	}
	if val, ok := body["planning_mode"]; ok && val != nil {
		pm := strings.ToLower(strings.TrimSpace(fmt.Sprint(val)))
		if pm == "auto" || pm == "on" || pm == "off" {
			s.PlanningMode = pm
		}
	}
	if val, ok := body["reasoning_effort"]; ok && val != nil {
		eff := fmt.Sprint(val)
		if modelreg.IsValidEffort(eff) {
			s.ReasoningEffort = modelreg.NormalizeEffort(eff)
		}
	}
	if val, ok := body["confirm_commands"]; ok {
		if b, ok := parseBool(val); ok {
			s.ConfirmCommands = b
		}
	}
	if val, ok := body["strict_workspace_sandbox"]; ok {
		if b, ok := parseBool(val); ok {
			s.StrictWorkspaceSandbox = b
		}
	}
	if val, ok := body["enable_compaction"]; ok {
		if b, ok := parseBool(val); ok {
			s.EnableCompaction = b
		}
	}
	if val, ok := body["enable_completion_sound"]; ok {
		if b, ok := parseBool(val); ok {
			s.EnableCompletionSound = b
		}
	}
	if val, ok := body["enable_stuck_detection"]; ok {
		if b, ok := parseBool(val); ok {
			s.EnableStuckDetection = b
		}
	}
	if val, ok := body["context_window_override"]; ok {
		if n, ok := parseInt(val); ok {
			s.ContextWindowOverride = n
		}
	}
	if val, ok := body["auto_compact_tokens"]; ok {
		switch v := val.(type) {
		case string:
			if n, err := modelreg.ParseTokenBudget(v, 0); err == nil {
				s.AutoCompactTokens = n
			}
		default:
			if n, ok := parseInt(val); ok {
				if n < 0 {
					n = 0
				}
				s.AutoCompactTokens = n
			}
		}
	}
	if val, ok := body["auto_compact_overrides"]; ok && val != nil {
		if s.AutoCompactOverrides == nil {
			s.AutoCompactOverrides = make(map[string]int)
		}
		switch m := val.(type) {
		case map[string]int:
			cleaned := make(map[string]int, len(m))
			for k, v := range m {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk != "" && v >= 8000 {
					cleaned[lk] = v
				}
			}
			s.AutoCompactOverrides = cleaned
		case map[string]any:
			cleaned := make(map[string]int, len(m))
			for k, rawV := range m {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "" {
					continue
				}
				if strV, ok := rawV.(string); ok {
					if n, err := modelreg.ParseTokenBudget(strV, 0); err == nil && n >= 8000 {
						cleaned[lk] = n
					}
				} else if n, ok := parseInt(rawV); ok && n >= 8000 {
					cleaned[lk] = n
				}
			}
			s.AutoCompactOverrides = cleaned
		}
	}
	if val, ok := body["ignore_patterns"]; ok && val != nil {
		switch v := val.(type) {
		case string:
			lines := strings.Split(v, "\n")
			var pats []string
			for _, line := range lines {
				trimmed := strings.TrimSpace(line)
				if trimmed != "" {
					pats = append(pats, trimmed)
				}
			}
			s.IgnorePatterns = pats
		case []string:
			s.IgnorePatterns = v
		case []any:
			var pats []string
			for _, item := range v {
				if item != nil {
					trimmed := strings.TrimSpace(fmt.Sprint(item))
					if trimmed != "" {
						pats = append(pats, trimmed)
					}
				}
			}
			s.IgnorePatterns = pats
		}
	}

	// Display, Theme & Mobile
	if val, ok := body["verbosity"]; ok && val != nil {
		s.Verbosity = strings.TrimSpace(fmt.Sprint(val))
	}
	if val, ok := body["language"]; ok && val != nil {
		lang := strings.TrimSpace(fmt.Sprint(val))
		if lang == "en" || lang == "sl" {
			s.Language = lang
		}
	}
	if val, ok := body["accent_color"]; ok && val != nil {
		col := strings.TrimSpace(fmt.Sprint(val))
		if col != "" {
			s.AccentColor = col
		}
	}
	if val, ok := body["show_diffs"]; ok {
		if b, ok := parseBool(val); ok {
			s.ShowDiffs = b
		}
	}
	if val, ok := body["show_cost"]; ok {
		if b, ok := parseBool(val); ok {
			s.ShowCost = b
		}
	}
	if val, ok := body["show_stats"]; ok {
		if b, ok := parseBool(val); ok {
			s.ShowStats = b
		}
	}
	_, hasExplicitEnablePin := body["enable_pin_auth"]
	if val, ok := body["mobile_enabled"]; ok {
		if b, ok := parseBool(val); ok {
			s.MobileEnabled = b
			s.AllowNetworkAccess = b
			if b && !hasExplicitEnablePin {
				s.EnablePinAuth = true
			}
		}
	}
	if val, ok := body["allow_network_access"]; ok {
		if b, ok := parseBool(val); ok {
			s.AllowNetworkAccess = b
			if b && !hasExplicitEnablePin {
				s.EnablePinAuth = true
			}
		}
	}
	if val, ok := body["mobile_port"]; ok {
		if n, ok := parseInt(val); ok {
			s.MobilePort = n
			s.NetworkPort = n
		}
	}
	if val, ok := body["network_port"]; ok {
		if n, ok := parseInt(val); ok {
			s.NetworkPort = n
		}
	}
	if val, ok := body["mobile_pin"]; ok && val != nil {
		pinVal := strings.TrimSpace(fmt.Sprint(val))
		if IsRedactedPlaceholder(pinVal) {
			// Preserve existing stored PIN on redacted echo.
		} else if pinVal == ClearKeySentinel {
			s.MobilePin = ""
		} else {
			s.MobilePin = pinVal
		}
		if !hasExplicitEnablePin && !IsRedactedPlaceholder(pinVal) {
			s.EnablePinAuth = s.MobilePin != ""
		}
	}
	if hasExplicitEnablePin {
		if b, ok := parseBool(body["enable_pin_auth"]); ok {
			s.EnablePinAuth = b
		}
	}

	// Budget, Free Mode & RAG
	if val, ok := body["max_cost_per_session"]; ok {
		if f, ok := parseFloat64(val); ok {
			s.MaxCostPerSession = f
		}
	}
	if val, ok := body["max_tokens_per_message"]; ok {
		if n, ok := parseInt(val); ok {
			s.MaxTokensPerMessage = n
		}
	}
	if val, ok := body["free_mode_enabled"]; ok {
		if b, ok := parseBool(val); ok {
			s.FreeModeEnabled = b
		}
	}
	if val, ok := body["fallback_chain"]; ok && val != nil {
		switch v := val.(type) {
		case string:
			items := strings.Split(v, ",")
			var clean []string
			for _, it := range items {
				trimmed := strings.TrimSpace(it)
				if trimmed != "" {
					clean = append(clean, trimmed)
				}
			}
			s.FallbackChain = clean
		case []string:
			s.FallbackChain = v
		case []any:
			var clean []string
			for _, it := range v {
				if it != nil {
					trimmed := strings.TrimSpace(fmt.Sprint(it))
					if trimmed != "" {
						clean = append(clean, trimmed)
					}
				}
			}
			s.FallbackChain = clean
		}
	}
	if val, ok := body["starred_models"]; ok && val != nil {
		dedup := func(raw []string) []string {
			seen := make(map[string]bool, len(raw))
			clean := make([]string, 0, len(raw))
			for _, it := range raw {
				trimmed := strings.TrimSpace(it)
				if trimmed != "" && !seen[trimmed] {
					seen[trimmed] = true
					clean = append(clean, trimmed)
				}
			}
			return clean
		}
		switch v := val.(type) {
		case string:
			if strings.TrimSpace(v) == "" {
				s.StarredModels = []string{}
			} else {
				s.StarredModels = dedup(strings.Split(v, ","))
			}
		case []string:
			s.StarredModels = dedup(v)
		case []any:
			raw := make([]string, 0, len(v))
			for _, it := range v {
				if it != nil {
					raw = append(raw, fmt.Sprint(it))
				}
			}
			s.StarredModels = dedup(raw)
		}
	}
	if val, ok := body["enable_rag"]; ok {
		if b, ok := parseBool(val); ok {
			s.EnableRAG = b
		}
	}

	// Auto-Updater
	if val, ok := body["auto_update_enabled"]; ok {
		if b, ok := parseBool(val); ok {
			s.AutoUpdateEnabled = b
		}
	}
	if val, ok := body["update_server_url"]; ok && val != nil {
		s.UpdateServerURL = strings.TrimSpace(fmt.Sprint(val))
	}

	// Frontier & Worktree v2.1.0
	if val, ok := body["shadow_worktree_mode"]; ok {
		if b, ok := parseBool(val); ok {
			s.ShadowWorktreeMode = b
		}
	}
	if val, ok := body["smart_model_routing"]; ok {
		if b, ok := parseBool(val); ok {
			s.SmartModelRouting = b
		}
	}

	// Persist keys BEFORE config so clearing the very last key is not resurrected by SaveConfigToPath's empty-map safety reload.
	if err := SaveKeys(s.APIKeys, s.APIKeyPool, DefaultKeysPath); err != nil {
		return err
	}
	if err := SaveConfig(s); err != nil {
		return err
	}

	return nil
}
