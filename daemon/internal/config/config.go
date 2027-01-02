package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"

	"unjess-daemon/internal/modelreg"
)

// Default paths and values
var (
	DefaultConfigDir   string
	DefaultConfigPath  string
	DefaultKeysPath    string
	DefaultMCPPath     string
	DefaultIgnoreRules = []string{
		".git", "__pycache__", "node_modules", ".venv", "venv",
		".mypy_cache", ".pytest_cache", ".ruff_cache", "dist", "build",
		"*.pyc", "*.pyo", ".DS_Store", "Thumbs.db",
	}
)

func init() {
	if envDir := strings.TrimSpace(os.Getenv("UNJESS_CONFIG_DIR")); envDir != "" {
		DefaultConfigDir = envDir
	} else if isRunningUnderGoTest() {
		if tmpDir, err := os.MkdirTemp("", "unjess_test_cfg_*"); err == nil {
			DefaultConfigDir = tmpDir
		} else {
			DefaultConfigDir = filepath.Join(os.TempDir(), "unjess_test_cfg")
		}
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			home = "."
		}
		DefaultConfigDir = filepath.Join(home, ".unjess")
	}
	DefaultConfigPath = filepath.Join(DefaultConfigDir, "config.yaml")
	DefaultKeysPath = filepath.Join(DefaultConfigDir, "keys.yaml")
	DefaultMCPPath = filepath.Join(DefaultConfigDir, "mcp.json")
}

func isRunningUnderGoTest() bool {
	if flag.Lookup("test.v") != nil || flag.Lookup("test.run") != nil {
		return true
	}
	if len(os.Args) > 0 {
		arg0 := strings.ToLower(filepath.Base(os.Args[0]))
		if strings.HasSuffix(arg0, ".test") || strings.HasSuffix(arg0, ".test.exe") || strings.Contains(arg0, "_test") {
			return true
		}
	}
	return false
}

// Settings holds all runtime configuration for Unjess, maintaining compatibility
// with src/unjess/config.py and src/unjess/api/routes.py.
type Settings struct {
	// Model / Provider
	Provider string `yaml:"provider" json:"provider"`
	Model    string `yaml:"model" json:"model"`

	// API Keys (saved in keys.yaml, not config.yaml)
	APIKeys    map[string]string   `yaml:"api_keys,omitempty" json:"api_keys"`
	APIKeyPool map[string][]string `yaml:"api_key_pool,omitempty" json:"api_key_pool,omitempty"`

	// Base URLs for LLM backends
	OllamaBaseURL    string `yaml:"ollama_base_url" json:"ollama_base_url"`
	OllamaAPIBaseURL string `yaml:"ollama_api_base_url" json:"ollama_api_base_url"`
	LlamaCppBaseURL  string `yaml:"llamacpp_base_url" json:"llamacpp_base_url"`
	LMStudioBaseURL  string `yaml:"lmstudio_base_url" json:"lmstudio_base_url"`
	KimiBaseURL      string `yaml:"kimi_base_url" json:"kimi_base_url"`
	QwenBaseURL      string `yaml:"qwen_base_url" json:"qwen_base_url"`
	DeepSeekBaseURL  string `yaml:"deepseek_base_url,omitempty" json:"deepseek_base_url,omitempty"`
	ZaiBaseURL       string `yaml:"zai_base_url,omitempty" json:"zai_base_url,omitempty"`
	MiniMaxBaseURL   string `yaml:"minimax_base_url,omitempty" json:"minimax_base_url,omitempty"`

	// Workspace
	Workspace string `yaml:"workspace,omitempty" json:"workspace"`

	// Fallback Chain & Starred Models
	FallbackChain []string `yaml:"fallback_chain" json:"fallback_chain"`
	StarredModels []string `yaml:"starred_models,omitempty" json:"starred_models"`

	// Mobile Companion & Security
	MobilePin          string `yaml:"mobile_pin" json:"mobile_pin"`
	EnablePinAuth      bool   `yaml:"enable_pin_auth" json:"enable_pin_auth"`
	AllowNetworkAccess bool   `yaml:"allow_network_access" json:"allow_network_access"`
	NetworkPort        int    `yaml:"network_port" json:"network_port"`
	MobileEnabled      bool   `yaml:"mobile_enabled" json:"mobile_enabled"`
	MobilePort         int    `yaml:"mobile_port" json:"mobile_port"`

	// Behavior & Execution
	MaxIterations          int     `yaml:"max_iterations" json:"max_iterations"`
	SubagentMaxTurns       int     `yaml:"subagent_max_turns" json:"subagent_max_turns"`
	SubagentModel          string  `yaml:"subagent_model" json:"subagent_model"`
	AskBeforeSubagentSpawn bool    `yaml:"ask_before_subagent_spawn" json:"ask_before_subagent_spawn"`
	ConfirmCommands        bool    `yaml:"confirm_commands" json:"confirm_commands"`
	StrictWorkspaceSandbox bool    `yaml:"strict_workspace_sandbox" json:"strict_workspace_sandbox"`
	CommandTimeout         int     `yaml:"command_timeout" json:"command_timeout"`
	LLMTimeout             float64 `yaml:"llm_timeout" json:"llm_timeout"`
	EnableStuckDetection   bool    `yaml:"enable_stuck_detection" json:"enable_stuck_detection"`

	// Display & Theme
	Verbosity   string `yaml:"verbosity" json:"verbosity"`
	ShowDiffs   bool   `yaml:"show_diffs" json:"show_diffs"`
	ShowCost    bool   `yaml:"show_cost" json:"show_cost"`
	ShowStats   bool   `yaml:"show_stats" json:"show_stats"`
	AccentColor string `yaml:"accent_color" json:"accent_color"`

	// Budget & Free Mode
	MaxCostPerSession   float64 `yaml:"max_cost_per_session" json:"max_cost_per_session"`
	MaxTokensPerMessage int     `yaml:"max_tokens_per_message" json:"max_tokens_per_message"`
	FreeModeEnabled     bool    `yaml:"free_mode_enabled" json:"free_mode_enabled"`

	// Planning Mode & Context
	PlanningMode          string         `yaml:"planning_mode" json:"planning_mode"`
	ReasoningEffort       string         `yaml:"reasoning_effort" json:"reasoning_effort"`
	EnableCompaction      bool           `yaml:"enable_compaction" json:"enable_compaction"`
	ContextWindowOverride int            `yaml:"context_window_override" json:"context_window_override"`
	AutoCompactTokens     int            `yaml:"auto_compact_tokens,omitempty" json:"auto_compact_tokens"`
	AutoCompactOverrides  map[string]int `yaml:"auto_compact_overrides,omitempty" json:"auto_compact_overrides,omitempty"`

	// RAG / Embeddings
	EnableRAG bool `yaml:"enable_rag" json:"enable_rag"`

	// Localization
	Language string `yaml:"language" json:"language"`

	// Virtual / Studio Sandbox Mode
	VirtualMode bool `yaml:"virtual_mode" json:"virtual_mode"`

	// Display, Theme & Notifications
	EnableCompletionSound bool `yaml:"enable_completion_sound" json:"enable_completion_sound"`

	// Frontier & Worktree v2.1.0
	ShadowWorktreeMode bool `yaml:"shadow_worktree_mode" json:"shadow_worktree_mode"`
	SmartModelRouting  bool `yaml:"smart_model_routing" json:"smart_model_routing"`

	// Auto-Updater
	AutoUpdateEnabled bool   `yaml:"auto_update_enabled" json:"auto_update_enabled"`
	UpdateServerURL   string `yaml:"update_server_url" json:"update_server_url"`

	// Ignore Patterns
	IgnorePatterns []string `yaml:"ignore_patterns" json:"ignore_patterns"`
}

// NewDefaultSettings returns a Settings instance populated with secure defaults for new installs.
func NewDefaultSettings() *Settings {
	ignorePatterns := make([]string, len(DefaultIgnoreRules))
	copy(ignorePatterns, DefaultIgnoreRules)

	return &Settings{
		Provider:               "ollama",
		Model:                  modelreg.DefaultModel,
		APIKeys:                make(map[string]string),
		APIKeyPool:             make(map[string][]string),
		OllamaBaseURL:          "http://localhost:11434",
		OllamaAPIBaseURL:       "https://ollama.com",
		LlamaCppBaseURL:        "http://localhost:8080",
		LMStudioBaseURL:        "http://localhost:1234",
		KimiBaseURL:            "https://api.moonshot.ai/v1",
		QwenBaseURL:            "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
		DeepSeekBaseURL:        "https://api.deepseek.com/v1",
		ZaiBaseURL:             "https://api.z.ai/api/paas/v4",
		MiniMaxBaseURL:         "https://api.minimax.io/v1",
		Workspace:              ".",
		FallbackChain:          []string{},
		StarredModels:          []string{},
		MobilePin:              "",
		EnablePinAuth:          true,
		AllowNetworkAccess:     false,
		NetworkPort:            8080,
		MobileEnabled:          false,
		MobilePort:             8080,
		MaxIterations:          200,
		SubagentMaxTurns:       300,
		SubagentModel:          "inherit",
		AskBeforeSubagentSpawn: false,
		ConfirmCommands:        false,
		StrictWorkspaceSandbox: false,
		CommandTimeout:         1200,
		LLMTimeout:             300.0,
		EnableStuckDetection:   true,
		Verbosity:              "normal",
		ShowDiffs:              true,
		ShowCost:               true,
		ShowStats:              true,
		EnableCompletionSound:  true,
		AccentColor:            "#7dd3fc",
		MaxCostPerSession:      0.0,
		MaxTokensPerMessage:    0,
		FreeModeEnabled:        false,
		PlanningMode:           "auto",
		ReasoningEffort:        modelreg.DefaultReasoningEffort,
		EnableCompaction:       true,
		ContextWindowOverride:  0,
		AutoCompactTokens:      0,
		AutoCompactOverrides:   make(map[string]int),
		EnableRAG:              false,
		Language:               "en",
		VirtualMode:            false,
		ShadowWorktreeMode:     false,
		SmartModelRouting:      false,
		AutoUpdateEnabled:      true,
		UpdateServerURL:        "https://unjess.si/releases/version.json",
		IgnorePatterns:         ignorePatterns,
	}
}

// EffectiveAutoCompactOverride returns the user's configured auto-compact threshold
// for model (per-model override first, then global AutoCompactTokens, else 0 for default).
func (s *Settings) EffectiveAutoCompactOverride(model string) int {
	if s == nil {
		return 0
	}
	key := strings.ToLower(strings.TrimSpace(model))
	if key != "" && len(s.AutoCompactOverrides) > 0 {
		if v, ok := s.AutoCompactOverrides[key]; ok && v > 0 {
			return v
		}
	}
	if s.AutoCompactTokens > 0 {
		return s.AutoCompactTokens
	}
	return 0
}

// NetworkAuthWarning returns a human-readable security warning if LAN/network access
// is enabled without PIN authentication configured, or "" if safe.
func (s *Settings) NetworkAuthWarning() string {
	if s == nil {
		return ""
	}
	if !s.AllowNetworkAccess && !s.MobileEnabled {
		return ""
	}
	if !s.EnablePinAuth || strings.TrimSpace(s.MobilePin) == "" {
		return "Network access is enabled without PIN authentication. Set a mobile PIN and enable PIN auth before exposing Unjess on a LAN (0.0.0.0)."
	}
	return ""
}
