package config

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unjess-daemon/internal/version"
)

func TestDefaultSettings(t *testing.T) {
	s := NewDefaultSettings()
	if s.Provider != "ollama" {
		t.Errorf("expected provider 'ollama', got '%s'", s.Provider)
	}
	if s.Model != "qwen2.5-coder:7b" {
		t.Errorf("expected model 'qwen2.5-coder:7b', got '%s'", s.Model)
	}
	if s.OllamaBaseURL != "http://localhost:11434" {
		t.Errorf("expected ollama_base_url 'http://localhost:11434', got '%s'", s.OllamaBaseURL)
	}
	if s.DeepSeekBaseURL != "https://api.deepseek.com/v1" {
		t.Errorf("expected deepseek_base_url default, got '%s'", s.DeepSeekBaseURL)
	}
	if s.ZaiBaseURL != "https://api.z.ai/api/paas/v4" {
		t.Errorf("expected zai_base_url default, got '%s'", s.ZaiBaseURL)
	}
	if s.MiniMaxBaseURL != "https://api.minimax.io/v1" {
		t.Errorf("expected minimax_base_url default, got '%s'", s.MiniMaxBaseURL)
	}
	// Safe network defaults for new installs
	if s.MobileEnabled != false {
		t.Errorf("expected mobile_enabled false by default, got %v", s.MobileEnabled)
	}
	if s.AllowNetworkAccess != false {
		t.Errorf("expected allow_network_access false by default, got %v", s.AllowNetworkAccess)
	}
	if s.EnablePinAuth != true {
		t.Errorf("expected enable_pin_auth true by default, got %v", s.EnablePinAuth)
	}
	if s.NetworkAuthWarning() != "" {
		t.Errorf("expected no network warning on safe defaults, got %q", s.NetworkAuthWarning())
	}
	s.AllowNetworkAccess = true
	if s.NetworkAuthWarning() == "" {
		t.Errorf("expected network auth warning when allow_network_access=true with empty PIN")
	}
	s.MobilePin = "4829"
	if s.NetworkAuthWarning() != "" {
		t.Errorf("expected no warning when PIN is set and enabled, got %q", s.NetworkAuthWarning())
	}
	if s.MaxIterations != 200 {
		t.Errorf("expected max_iterations 200, got %d", s.MaxIterations)
	}
	if s.SubagentMaxTurns != 300 {
		t.Errorf("expected subagent_max_turns 300, got %d", s.SubagentMaxTurns)
	}
	if s.ConfirmCommands != false {
		t.Errorf("expected confirm_commands false, got %v", s.ConfirmCommands)
	}
	if s.StrictWorkspaceSandbox != false {
		t.Errorf("expected strict_workspace_sandbox false by default, got %v", s.StrictWorkspaceSandbox)
	}
	if s.CommandTimeout != 1200 {
		t.Errorf("expected command_timeout 1200, got %d", s.CommandTimeout)
	}
	if s.LLMTimeout != 300.0 {
		t.Errorf("expected llm_timeout 300.0, got %f", s.LLMTimeout)
	}
	if s.AccentColor != "#7dd3fc" {
		t.Errorf("expected accent_color '#7dd3fc', got '%s'", s.AccentColor)
	}
	if s.AutoUpdateEnabled != true {
		t.Errorf("expected auto_update_enabled true, got %v", s.AutoUpdateEnabled)
	}
	if s.UpdateServerURL != "https://unjess.si/releases/version.json" {
		t.Errorf("expected update_server_url 'https://unjess.si/releases/version.json', got '%s'", s.UpdateServerURL)
	}
	if len(s.IgnorePatterns) == 0 {
		t.Errorf("expected default ignore patterns, got empty")
	}
}

func TestSaveAndLoadConfigAndPreserveExplicitNetworkConfig(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yaml")
	keysPath := filepath.Join(tmpDir, "keys.yaml")

	s := NewDefaultSettings()
	s.Model = "deepseek-coder:6.7b"
	s.Provider = "ollama"
	s.APIKeys["openai"] = "sk-test-123"
	s.APIKeys["anthropic"] = "sk-ant-456"
	s.Workspace = "/some/temp/workspace"
	s.MaxIterations = 42
	// Explicit legacy user opt-in must round-trip cleanly.
	s.AllowNetworkAccess = true
	s.MobileEnabled = true
	s.EnablePinAuth = false

	if err := SaveConfigToPath(s, configPath, keysPath); err != nil {
		t.Fatalf("SaveConfigToPath failed: %v", err)
	}

	// Verify config.yaml does NOT contain api_keys or workspace
	cfgBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config.yaml: %v", err)
	}
	cfgContent := string(cfgBytes)
	if strings.Contains(cfgContent, "api_keys:") {
		t.Errorf("config.yaml should not contain api_keys, found in:\n%s", cfgContent)
	}
	if strings.Contains(cfgContent, "workspace:") {
		t.Errorf("config.yaml should not contain workspace, found in:\n%s", cfgContent)
	}

	// Verify no stray temp files left behind by atomic write
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 2 {
		t.Errorf("expected exactly 2 files (config.yaml + keys.yaml), got %d", len(entries))
	}

	// Verify keys.yaml contains the API keys
	keysBytes, err := os.ReadFile(keysPath)
	if err != nil {
		t.Fatalf("failed to read keys.yaml: %v", err)
	}
	keysContent := string(keysBytes)
	if !strings.Contains(keysContent, "openai: sk-test-123") {
		t.Errorf("keys.yaml missing openai key:\n%s", keysContent)
	}

	// Load back
	loaded := LoadConfigFromPath(configPath, keysPath)
	if loaded.Model != "deepseek-coder:6.7b" {
		t.Errorf("expected model 'deepseek-coder:6.7b', got '%s'", loaded.Model)
	}
	if loaded.MaxIterations != 42 {
		t.Errorf("expected max_iterations 42, got %d", loaded.MaxIterations)
	}
	if !loaded.AllowNetworkAccess || !loaded.MobileEnabled || loaded.EnablePinAuth {
		t.Errorf("expected explicit network config preserved, got allow=%v mobile=%v pinAuth=%v", loaded.AllowNetworkAccess, loaded.MobileEnabled, loaded.EnablePinAuth)
	}
	if loaded.NetworkAuthWarning() == "" {
		t.Errorf("expected NetworkAuthWarning for explicit LAN + no PIN")
	}
	if loaded.APIKeys["openai"] != "sk-test-123" {
		t.Errorf("expected openai key 'sk-test-123', got '%s'", loaded.APIKeys["openai"])
	}
	if loaded.APIKeys["anthropic"] != "sk-ant-456" {
		t.Errorf("expected anthropic key 'sk-ant-456', got '%s'", loaded.APIKeys["anthropic"])
	}
}

func TestSerializeSettingsDictRedactsSecrets(t *testing.T) {
	s := NewDefaultSettings()
	s.Model = "claude-sonnet-5-6"
	s.Provider = "anthropic"
	s.APIKeys["anthropic"] = "sk-ant-secret-9999"
	s.APIKeys["ollama-api"] = "ollama-key-xyz1234"
	s.APIKeys["deepseek"] = "ds-secret-abcd"
	s.APIKeys["zai"] = "zai-secret-efgh"
	s.APIKeys["minimax"] = "mm-secret-ijkl"
	s.MobilePin = "9876"

	dict := SerializeSettingsDict(s)

	requiredKeys := []string{
		"default_model", "model", "provider", "ollama_base_url", "ollama_api_base_url",
		"lmstudio_base_url", "llamacpp_base_url", "kimi_base_url", "qwen_base_url",
		"deepseek_base_url", "zai_base_url", "minimax_base_url",
		"api_keys", "api_key_hints", "ollama_api_key", "has_ollama_key", "openai_api_key", "has_openai_key",
		"anthropic_api_key", "has_anthropic_key", "google_api_key", "has_google_key",
		"groq_api_key", "mistral_api_key", "xai_api_key", "openrouter_api_key",
		"cerebras_api_key", "kimi_api_key", "qwen_api_key",
		"deepseek_api_key", "has_deepseek_key", "zai_api_key", "has_zai_key",
		"minimax_api_key", "has_minimax_key",
		"max_iterations", "subagent_max_turns", "command_timeout", "llm_timeout", "planning_mode",
		"confirm_commands", "strict_workspace_sandbox", "enable_compaction", "enable_stuck_detection",
		"context_window_override", "ignore_patterns", "verbosity", "language",
		"accent_color", "show_diffs", "show_cost", "show_stats",
		"mobile_enabled", "allow_network_access", "enable_pin_auth", "network_port",
		"mobile_port", "mobile_pin", "has_mobile_pin", "network_auth_warning",
		"max_cost_per_session", "max_tokens_per_message", "free_mode_enabled", "fallback_chain", "enable_rag",
		"shadow_worktree_mode", "smart_model_routing",
		"auto_update_enabled", "update_server_url", "current_version",
	}

	for _, k := range requiredKeys {
		if _, ok := dict[k]; !ok {
			t.Errorf("SerializeSettingsDict missing key: %s", k)
		}
	}

	if dict["auto_update_enabled"] != true {
		t.Errorf("expected auto_update_enabled true, got %v", dict["auto_update_enabled"])
	}
	if dict["current_version"] != version.Current {
		t.Errorf("expected current_version %q, got %v", version.Current, dict["current_version"])
	}

	// Verify NO plaintext secrets are leaked.
	if dict["anthropic_api_key"] != RedactedKeyPlaceholder {
		t.Errorf("expected redacted anthropic_api_key, got %q", dict["anthropic_api_key"])
	}
	if dict["has_anthropic_key"] != true {
		t.Errorf("expected has_anthropic_key true, got %v", dict["has_anthropic_key"])
	}
	if dict["ollama_api_key"] != RedactedKeyPlaceholder || dict["has_ollama_key"] != true {
		t.Errorf("expected redacted ollama_api_key + has_ollama_key=true, got %v/%v", dict["ollama_api_key"], dict["has_ollama_key"])
	}
	if dict["deepseek_api_key"] != RedactedKeyPlaceholder || dict["has_deepseek_key"] != true {
		t.Errorf("expected redacted deepseek_api_key, got %v", dict["deepseek_api_key"])
	}
	if dict["zai_api_key"] != RedactedKeyPlaceholder || dict["has_zai_key"] != true {
		t.Errorf("expected redacted zai_api_key, got %v", dict["zai_api_key"])
	}
	if dict["minimax_api_key"] != RedactedKeyPlaceholder || dict["has_minimax_key"] != true {
		t.Errorf("expected redacted minimax_api_key, got %v", dict["minimax_api_key"])
	}
	if dict["mobile_pin"] != RedactedKeyPlaceholder || dict["has_mobile_pin"] != true {
		t.Errorf("expected redacted mobile_pin + has_mobile_pin=true, got %v/%v", dict["mobile_pin"], dict["has_mobile_pin"])
	}
	if dict["has_openai_key"] != false || dict["openai_api_key"] != "" {
		t.Errorf("expected unset openai key to be empty + false, got %v/%v", dict["openai_api_key"], dict["has_openai_key"])
	}
	apiKeysMap := dict["api_keys"].(map[string]string)
	for prov, v := range apiKeysMap {
		if v != RedactedKeyPlaceholder {
			t.Errorf("api_keys[%q] leaked non-redacted value %q", prov, v)
		}
	}
	hints := dict["api_key_hints"].(map[string]string)
	if hints["anthropic"] != "…9999" {
		t.Errorf("expected hint '…9999' for anthropic, got %q", hints["anthropic"])
	}
}

func TestApplySettingsUpdatePreservesRedactedAndEmptyKeys(t *testing.T) {
	tmpDir := t.TempDir()
	origConfigPath := DefaultConfigPath
	origKeysPath := DefaultKeysPath
	origMCPPath := DefaultMCPPath
	defer func() {
		DefaultConfigPath = origConfigPath
		DefaultKeysPath = origKeysPath
		DefaultMCPPath = origMCPPath
	}()

	DefaultConfigPath = filepath.Join(tmpDir, "config.yaml")
	DefaultKeysPath = filepath.Join(tmpDir, "keys.yaml")
	DefaultMCPPath = filepath.Join(tmpDir, "mcp.json")

	s := NewDefaultSettings()

	// Step 1: initial save with real keys & PIN & effort alias
	body := map[string]any{
		"default_model":            "gpt-6.3-astra",
		"provider":                 "openai",
		"openai_api_key":           "sk-new-openai-real",
		"deepseek_api_key":         "ds-real-key",
		"zai_api_key":              "zai-real-key",
		"minimax_api_key":          "mm-real-key",
		"mobile_pin":               "4321",
		"reasoning_effort":         "xhigh",
		"max_iterations":           150,
		"planning_mode":            "on",
		"show_diffs":               false,
		"accent_color":             "#10b981",
		"fallback_chain":           "openai/gpt-6.3-astra,groq/openai/gpt-oss-120b",
		"starred_models":           []any{"floyo::claude-sonnet-5-6", "deepseek::deepseek-v4.1-flash", "floyo::claude-sonnet-5-6"},
		"ignore_patterns":          ".git\nnode_modules\ncustom_dir",
		"auto_update_enabled":      false,
		"update_server_url":        "https://custom.example.com/version.json",
		"shadow_worktree_mode":     true,
		"smart_model_routing":      true,
		"strict_workspace_sandbox": true,
	}

	if err := ApplySettingsUpdate(s, body); err != nil {
		t.Fatalf("ApplySettingsUpdate failed: %v", err)
	}
	if s.ReasoningEffort != "xhigh" {
		t.Fatalf("expected reasoning_effort 'xhigh', got %q", s.ReasoningEffort)
	}

	// Step 2: client echoes redacted placeholders and empty strings -> existing keys & PIN MUST be preserved!
	echoBody := map[string]any{
		"openai_api_key":   RedactedKeyPlaceholder,
		"deepseek_api_key": "",
		"zai_api_key":      "***REDACTED***",
		"minimax_api_key":  "",
		"api_keys": map[string]any{
			"openai":   RedactedKeyPlaceholder,
			"deepseek": "",
		},
		"mobile_pin":       RedactedKeyPlaceholder,
		"reasoning_effort": "med",
	}
	if err := ApplySettingsUpdate(s, echoBody); err != nil {
		t.Fatalf("ApplySettingsUpdate echo failed: %v", err)
	}
	if s.APIKeys["openai"] != "sk-new-openai-real" {
		t.Errorf("openai key overwritten/dropped: %q", s.APIKeys["openai"])
	}
	if s.APIKeys["deepseek"] != "ds-real-key" {
		t.Errorf("deepseek key overwritten/dropped: %q", s.APIKeys["deepseek"])
	}
	if s.APIKeys["zai"] != "zai-real-key" {
		t.Errorf("zai key overwritten/dropped: %q", s.APIKeys["zai"])
	}
	if s.APIKeys["minimax"] != "mm-real-key" {
		t.Errorf("minimax key overwritten/dropped: %q", s.APIKeys["minimax"])
	}
	if s.MobilePin != "4321" {
		t.Errorf("mobile_pin overwritten/dropped: %q", s.MobilePin)
	}
	if s.ReasoningEffort != "medium" {
		t.Errorf("expected effort alias 'med' normalized to 'medium', got %q", s.ReasoningEffort)
	}

	// Step 3: explicit deletion via ClearKeySentinel and clear_api_keys
	if err := ApplySettingsUpdate(s, map[string]any{
		"openai_api_key": ClearKeySentinel,
		"clear_api_keys": []string{"zai"},
	}); err != nil {
		t.Fatalf("ApplySettingsUpdate clear failed: %v", err)
	}
	reloaded := LoadConfig()
	if reloaded.APIKeys["openai"] != "" || reloaded.APIKeys["zai"] != "" {
		t.Errorf("expected openai and zai cleared on disk, got openai=%q zai=%q", reloaded.APIKeys["openai"], reloaded.APIKeys["zai"])
	}
	if reloaded.APIKeys["deepseek"] != "ds-real-key" || reloaded.APIKeys["minimax"] != "mm-real-key" {
		t.Errorf("expected deepseek and minimax preserved, got %+v", reloaded.APIKeys)
	}
	if !reloaded.StrictWorkspaceSandbox {
		t.Errorf("expected reloaded strict_workspace_sandbox true, got false")
	}
	if len(reloaded.StarredModels) != 2 || reloaded.StarredModels[0] != "floyo::claude-sonnet-5-6" {
		t.Errorf("expected deduplicated starred_models persisted, got %v", reloaded.StarredModels)
	}
	if len(reloaded.FallbackChain) != 2 || reloaded.FallbackChain[0] != "openai/gpt-6.3-astra" {
		t.Errorf("expected fallback chain parsed, got %v", reloaded.FallbackChain)
	}
	if len(reloaded.IgnorePatterns) != 3 || reloaded.IgnorePatterns[2] != "custom_dir" {
		t.Errorf("expected ignore patterns parsed, got %v", reloaded.IgnorePatterns)
	}

	// Step 4: clearing the VERY LAST stored API keys must NOT resurrect them via SaveConfigToPath's empty-map safety reload.
	if err := ApplySettingsUpdate(s, map[string]any{
		"clear_api_keys": []string{"deepseek", "minimax"},
	}); err != nil {
		t.Fatalf("ApplySettingsUpdate clear last keys failed: %v", err)
	}
	reloadedEmpty := LoadConfig()
	if len(reloadedEmpty.APIKeys) != 0 {
		t.Errorf("expected all API keys cleared on disk without resurrection, got %+v", reloadedEmpty.APIKeys)
	}
}

func TestGeminiLiveDiscoveryUsesHeaderNotQueryParam(t *testing.T) {
	var seenQuery string
	var seenHeader string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.RawQuery
		seenHeader = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.RawQuery, "pageToken=p2") {
			_, _ = w.Write([]byte(`{
				"models": [
					{"name":"models/gemini-4-hydrogen","displayName":"Gemini 4 Hydrogen","supportedGenerationMethods":["generateContent"]}
				]
			}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"models": [
				{"name":"models/gemini-4-carbon","displayName":"Gemini 4 Carbon","supportedGenerationMethods":["generateContent"]}
			],
			"nextPageToken":"p2"
		}`))
	}))
	defer ts.Close()

	models := fetchLiveCloudModels("google", "AIza-super-secret", map[string]string{"google": ts.URL})
	if strings.Contains(seenQuery, "key=") || strings.Contains(seenQuery, "AIza-super-secret") {
		t.Fatalf("Gemini API key leaked in URL query string: %q", seenQuery)
	}
	if seenHeader != "AIza-super-secret" {
		t.Fatalf("expected x-goog-api-key header, got %q", seenHeader)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 paginated Gemini models, got %d", len(models))
	}
	if models[0]["id"] != "gemini-4-carbon" || models[1]["id"] != "gemini-4-hydrogen" {
		t.Fatalf("unexpected priority sort order: %v, %v", models[0]["id"], models[1]["id"])
	}
}

func TestDiscoverModelsWithMockOllamaLlamaCppLMStudioAndCustom(t *testing.T) {
	origDir := DefaultConfigDir
	origCfg := DefaultConfigPath
	origKeys := DefaultKeysPath
	tmpDir := t.TempDir()
	DefaultConfigDir = tmpDir
	DefaultConfigPath = filepath.Join(tmpDir, "config.yaml")
	DefaultKeysPath = filepath.Join(tmpDir, "keys.yaml")
	defer func() {
		DefaultConfigDir = origDir
		DefaultConfigPath = origCfg
		DefaultKeysPath = origKeys
	}()

	// Mock Ollama
	ollamaTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"models": [
					{
						"name": "qwen2.5-coder:7b",
						"model": "qwen2.5-coder:7b",
						"size": 4700000000,
						"details": {
							"family": "qwen2",
							"parameter_size": "7.6B",
							"quantization_level": "Q4_K_M"
						},
						"capabilities": ["completion"]
					},
					{
						"name": "deepseek-v4.1-flash:cloud",
						"model": "deepseek-v4.1-flash:cloud",
						"remote_host": "https://ollama.com:443",
						"size": 0
					}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollamaTS.Close()

	// Mock llama.cpp with n_ctx_train (no /props -> uses n_ctx_train!)
	llamaTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": [
					{"id": "nemotron-3-30b.gguf", "meta": {"size": 1000, "n_params": 30000000000, "n_ctx_train": 131072}}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer llamaTS.Close()

	// Mock LM Studio native /api/v1/models with max_context_length
	lmTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"models": [
					{"id": "qwen3-coder-30b", "display_name": "Qwen3 Coder 30B", "max_context_length": 262144}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer lmTS.Close()

	// Save custom provider with ContextSize
	if _, err := SaveCustomProvider(CustomProvider{
		ID:          "myproxy",
		Name:        "MyProxy",
		BaseURL:     "http://127.0.0.1:9999/v1",
		APIKey:      "proxy-key",
		Models:      []string{"custom-model-xl"},
		ContextSize: 512_000,
	}); err != nil {
		t.Fatalf("SaveCustomProvider failed: %v", err)
	}
	// Redacted echo must not overwrite custom provider key
	if _, err := SaveCustomProvider(CustomProvider{
		ID:      "myproxy",
		BaseURL: "http://127.0.0.1:9999/v1",
		APIKey:  RedactedKeyPlaceholder,
	}); err != nil {
		t.Fatalf("SaveCustomProvider redacted echo failed: %v", err)
	}
	cps := LoadCustomProviders()
	if len(cps) != 1 || cps[0].APIKey != "proxy-key" {
		t.Fatalf("expected custom provider API key preserved, got %+v", cps)
	}

	s := NewDefaultSettings()
	s.LlamaCppBaseURL = llamaTS.URL
	s.LMStudioBaseURL = lmTS.URL
	s.APIKeys["openai"] = "sk-test"
	s.APIKeys["deepseek"] = "ds-test"
	s.APIKeys["zai"] = "zai-test"
	s.APIKeys["minimax"] = "mm-test"

	res := DiscoverModels(s, ollamaTS.URL, "")
	if res["status"] != "online" {
		t.Errorf("expected status online, got %v", res["status"])
	}
	if res["ollama_online"] != true {
		t.Errorf("expected ollama_online true, got %v", res["ollama_online"])
	}
	if _, ok := res["defaults"].(map[string]any); !ok {
		t.Errorf("expected defaults payload in DiscoverModels response")
	}

	models, ok := res["models"].([]map[string]any)
	if !ok || len(models) == 0 {
		t.Fatalf("expected models list, got %v", res["models"])
	}

	var foundOllama, foundLocalCloud, foundOpenAI, foundLlama, foundLM, foundCustom, foundDeepSeek, foundZai, foundMiniMax bool
	for _, m := range models {
		switch m["id"] {
		case "qwen2.5-coder:7b":
			foundOllama = true
			// Respect actual capabilities: ["completion"] has NO "tools"!
			if m["has_tools"] != false {
				t.Errorf("expected ollama qwen2.5-coder:7b has_tools=false when capabilities omits tools, got %v", m["has_tools"])
			}
			if m["provider"] != "Ollama" || m["provider_id"] != "ollama" {
				t.Errorf("expected local model provider=Ollama/ollama, got %v/%v", m["provider"], m["provider_id"])
			}
		case "deepseek-v4.1-flash:cloud":
			if m["provider"] == "Ollama Cloud (Local)" {
				foundLocalCloud = true
				if m["provider_id"] != "ollama" {
					t.Errorf("expected local Ollama :cloud model provider_id='ollama', got %v", m["provider_id"])
				}
			}
		case "gpt-6.3-astra":
			if m["provider_id"] == "openai" {
				foundOpenAI = true
				if m["context_window"] != 1_050_000 || m["auto_compact_tokens"] != 220_000 {
					t.Errorf("unexpected gpt-6.3-astra metadata: ctx=%v compact=%v", m["context_window"], m["auto_compact_tokens"])
				}
			}
		case "nemotron-3-30b.gguf":
			foundLlama = true
			if m["context_window"] != 131072 {
				t.Errorf("expected llama.cpp n_ctx_train 131072 preserved, got %v", m["context_window"])
			}
			if m["supports_effort"] != true {
				t.Errorf("expected nemotron supports_effort=true from modelreg")
			}
		case "qwen3-coder-30b":
			foundLM = true
			if m["context_window"] != 262144 {
				t.Errorf("expected LM Studio max_context_length 262144 preserved, got %v", m["context_window"])
			}
		case "custom-model-xl":
			foundCustom = true
			if m["context_window"] != 512_000 || m["provider_id"] != "myproxy" {
				t.Errorf("expected CustomProvider.ContextSize 512000 honored, got ctx=%v pid=%v", m["context_window"], m["provider_id"])
			}
		case "deepseek-v4.1-flash":
			if m["provider_id"] == "deepseek" {
				foundDeepSeek = true
			}
		case "glm-5.3":
			if m["provider_id"] == "zai" {
				foundZai = true
			}
		case "MiniMax-M4":
			if m["provider_id"] == "minimax" {
				foundMiniMax = true
			}
		}
	}

	if !foundOllama || !foundLocalCloud || !foundOpenAI || !foundLlama || !foundLM || !foundCustom || !foundDeepSeek || !foundZai || !foundMiniMax {
		t.Errorf("missing expected models: ollama=%v cloud=%v openai=%v llama=%v lm=%v custom=%v ds=%v zai=%v mm=%v",
			foundOllama, foundLocalCloud, foundOpenAI, foundLlama, foundLM, foundCustom, foundDeepSeek, foundZai, foundMiniMax)
	}
}

func TestDiscoverModelsWithOllamaCloud(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" && r.Header.Get("Authorization") == "Bearer test-ollama-cloud-key" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"models": [
					{"name": "deepseek-v4.1-flash", "model": "deepseek-v4.1-flash"},
					{"name": "glm-5.3-flash", "model": "glm-5.3-flash"}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	s := NewDefaultSettings()
	s.OllamaBaseURL = "http://127.0.0.1:59998"
	s.OllamaAPIBaseURL = ts.URL

	res := DiscoverModels(s, "", "test-ollama-cloud-key")
	if res["ollama_api_online"] != true {
		t.Fatalf("expected ollama_api_online true, got %v", res["ollama_api_online"])
	}
	models, _ := res["models"].([]map[string]any)
	foundCloud := false
	for _, m := range models {
		if m["id"] == "deepseek-v4.1-flash" && m["provider"] == "Ollama API" {
			foundCloud = true
			break
		}
	}
	if !foundCloud {
		t.Errorf("expected deepseek-v4.1-flash with provider Ollama API in models list")
	}
}

func TestGetNetworkInfo(t *testing.T) {
	s := NewDefaultSettings()
	s.MobilePort = 8080
	s.MobilePin = "1234"

	info := GetNetworkInfo(s, 8080)
	if info["status"] != "ok" {
		t.Errorf("expected status 'ok', got %v", info["status"])
	}
	if info["port"] != 8080 {
		t.Errorf("expected port 8080, got %v", info["port"])
	}
	if info["pin"] != "1234" {
		t.Errorf("expected pin '1234', got %v", info["pin"])
	}
	qrURL, ok := info["qr_data_url"].(string)
	if !ok || !strings.HasPrefix(qrURL, "data:image/png;base64,") {
		t.Errorf("expected valid base64 PNG QR code data URL, got: %v", info["qr_data_url"])
	}
	companionURL, ok := info["companion_url"].(string)
	if !ok || !strings.HasPrefix(companionURL, "http://") {
		t.Errorf("expected valid companion_url, got: %v", info["companion_url"])
	}
}

func TestAutoCompactSettingsPrecedenceAndRoundTrip(t *testing.T) {
	s := NewDefaultSettings()
	if got := s.EffectiveAutoCompactOverride("claude-opus-5-6"); got != 0 {
		t.Fatalf("expected 0 default override, got %d", got)
	}

	ApplySettingsUpdate(s, map[string]any{
		"auto_compact_tokens": "400k",
		"auto_compact_overrides": map[string]any{
			"Claude-Opus-5-6": 600000,
			"invalid-low":     100,
		},
	})

	if got := s.EffectiveAutoCompactOverride("claude-opus-5-6"); got != 600000 {
		t.Fatalf("expected per-model override 600000, got %d", got)
	}
	if got := s.EffectiveAutoCompactOverride("gpt-6.3-astra"); got != 400000 {
		t.Fatalf("expected global override 400000, got %d", got)
	}

	ser := SerializeSettingsDict(s)
	if ser["auto_compact_tokens"] != 400000 {
		t.Fatalf("expected serialized auto_compact_tokens=400000, got %v", ser["auto_compact_tokens"])
	}
	ovMap, ok := ser["auto_compact_overrides"].(map[string]int)
	if !ok || ovMap["claude-opus-5-6"] != 600000 || ovMap["invalid-low"] != 0 {
		t.Fatalf("unexpected serialized auto_compact_overrides: %+v", ser["auto_compact_overrides"])
	}
}
