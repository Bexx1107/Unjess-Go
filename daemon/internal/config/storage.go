package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"unjess-daemon/internal/modelreg"
)

// envKeyMap maps environment variable names to internal provider identifiers.
var envKeyMap = map[string]string{
	"OPENAI_API_KEY":     "openai",
	"ANTHROPIC_API_KEY":  "anthropic",
	"GOOGLE_API_KEY":     "google",
	"GEMINI_API_KEY":     "google",
	"GROQ_API_KEY":       "groq",
	"MISTRAL_API_KEY":    "mistral",
	"XAI_API_KEY":        "xai",
	"OPENROUTER_API_KEY": "openrouter",
	"CEREBRAS_API_KEY":   "cerebras",
	"MOONSHOT_API_KEY":   "kimi",
	"KIMI_API_KEY":       "kimi",
	"DASHSCOPE_API_KEY":  "qwen",
	"QWEN_API_KEY":       "qwen",
	"DEEPSEEK_API_KEY":   "deepseek",
	"ZAI_API_KEY":        "zai",
	"ZHIPU_API_KEY":      "zai",
	"MINIMAX_API_KEY":    "minimax",
	"OLLAMA_API_KEY":     "ollama-api",
}

// writeFileAtomic writes data to a temp file in the target directory, syncs it,
// sets permissions, and atomically renames it into place.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("atomic rename %s -> %s: %w", tmpPath, path, err)
	}
	cleanup = false
	_ = os.Chmod(path, perm)
	return nil
}

// loadEnvKeys merges API keys from environment variables into settings.
func loadEnvKeys(s *Settings) {
	if s.APIKeys == nil {
		s.APIKeys = make(map[string]string)
	}
	for envVar, providerName := range envKeyMap {
		val := os.Getenv(envVar)
		if val != "" {
			if curr, exists := s.APIKeys[providerName]; !exists || curr == "" {
				s.APIKeys[providerName] = val
			}
		}
	}

	// Backward compatibility: if ollama key was saved previously under 'ollama'
	if s.APIKeys["ollama-api"] == "" {
		legacyKey := s.APIKeys["ollama"]
		if legacyKey != "" && legacyKey != "ollama" {
			s.APIKeys["ollama-api"] = legacyKey
		}
	}
}

// loadSavedKeys reads ~/.unjess/keys.yaml and returns active keys and key pools.
func loadSavedKeys(keysPath string) (map[string]string, map[string][]string) {
	keys := make(map[string]string)
	pool := make(map[string][]string)
	if keysPath == "" {
		keysPath = DefaultKeysPath
	}
	data, err := os.ReadFile(keysPath)
	if err != nil {
		return keys, pool
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil || raw == nil {
		return keys, pool
	}

	if poolRaw, ok := raw["key_pool"].(map[string]any); ok {
		for k, v := range poolRaw {
			if list, ok := v.([]any); ok {
				var strList []string
				for _, item := range list {
					if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
						strList = append(strList, strings.TrimSpace(s))
					}
				}
				if len(strList) > 0 {
					pool[k] = strList
				}
			}
		}
	}

	for k, v := range raw {
		if k == "key_pool" {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			keys[k] = strings.TrimSpace(s)
		}
	}
	return keys, pool
}

// SaveKeys persists API keys and key pool to keys.yaml atomically (0600 permissions).
func SaveKeys(apiKeys map[string]string, apiKeyPool map[string][]string, path string) error {
	if path == "" {
		path = DefaultKeysPath
	}

	toSave := make(map[string]any)
	for k, v := range apiKeys {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" && !IsRedactedPlaceholder(trimmed) && trimmed != ClearKeySentinel {
			toSave[k] = trimmed
		}
	}

	if apiKeyPool != nil {
		poolClean := make(map[string][]string)
		for k, vList := range apiKeyPool {
			var cleanList []string
			for _, item := range vList {
				trimmed := strings.TrimSpace(item)
				if trimmed != "" && !IsRedactedPlaceholder(trimmed) && trimmed != ClearKeySentinel {
					cleanList = append(cleanList, trimmed)
				}
			}
			if len(cleanList) > 0 {
				poolClean[k] = cleanList
			}
		}
		if len(poolClean) > 0 {
			toSave["key_pool"] = poolClean
		}
	}

	if len(toSave) == 0 {
		if _, err := os.Stat(path); err == nil {
			return writeFileAtomic(path, []byte(""), 0600)
		}
		return nil
	}

	data, err := yaml.Marshal(toSave)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data, 0600)
}

// LoadConfig loads ~/.unjess/config.yaml, merges ~/.unjess/keys.yaml, and overlays environment variables.
func LoadConfig() *Settings {
	return LoadConfigFromPath(DefaultConfigPath, DefaultKeysPath)
}

// LoadConfigFromPath loads configuration from specific config and keys paths.
// Existing explicit user values in config.yaml (including allow_network_access / enable_pin_auth)
// are preserved cleanly.
func LoadConfigFromPath(configPath, keysPath string) *Settings {
	s := NewDefaultSettings()
	if configPath == "" {
		configPath = DefaultConfigPath
	}
	if keysPath == "" {
		keysPath = DefaultKeysPath
	}

	if data, err := os.ReadFile(configPath); err == nil {
		_ = yaml.Unmarshal(data, s)
	}

	// Ensure newly added base URL defaults are populated for older configs.
	if s.DeepSeekBaseURL == "" {
		s.DeepSeekBaseURL = "https://api.deepseek.com/v1"
	}
	if s.ZaiBaseURL == "" {
		s.ZaiBaseURL = "https://api.z.ai/api/paas/v4"
	}
	if s.MiniMaxBaseURL == "" {
		s.MiniMaxBaseURL = "https://api.minimax.io/v1"
	}

	// Merge saved keys from keys.yaml
	savedKeys, savedPool := loadSavedKeys(keysPath)
	for provider, key := range savedKeys {
		if _, exists := s.APIKeys[provider]; !exists || s.APIKeys[provider] == "" {
			s.APIKeys[provider] = key
		}
	}
	for provider, poolList := range savedPool {
		if _, exists := s.APIKeyPool[provider]; !exists || len(s.APIKeyPool[provider]) == 0 {
			s.APIKeyPool[provider] = poolList
		}
	}

	// Overlay environment variables
	loadEnvKeys(s)

	// Resolve default model if empty
	if s.Model == "" && s.Provider != "" {
		defaults := map[string]string{
			"google":     "gemini-4-hydrogen",
			"openai":     "gpt-6.3-astra",
			"anthropic":  "claude-sonnet-5-6",
			"deepseek":   "deepseek-v4.1-flash",
			"zai":        "glm-5.3",
			"minimax":    "MiniMax-M4",
			"groq":       "openai/gpt-oss-120b",
			"mistral":    "mistral-large-4",
			"xai":        "grok-4.7",
			"openrouter": "openrouter/auto",
			"cerebras":   "gpt-oss-120b",
			"kimi":       "kimi-k3.1-pro",
			"qwen":       "qwen4-max",
			"ollama":     modelreg.DefaultModel,
			"ollama-api": "deepseek-v4.1-flash:cloud",
			"llamacpp":   "llamacpp",
		}
		if def, ok := defaults[s.Provider]; ok {
			s.Model = def
		}
	}
	if s.Model == "" {
		s.Model = modelreg.DefaultModel
	}
	if s.Provider == "" {
		s.Provider = "ollama"
	}

	return s
}

// SaveConfig persists the current Settings to ~/.unjess/config.yaml and saves API keys to ~/.unjess/keys.yaml.
func SaveConfig(s *Settings) error {
	return SaveConfigToPath(s, DefaultConfigPath, DefaultKeysPath)
}

// SaveConfigToPath persists Settings atomically to specific config and keys paths.
// Workspace, APIKeys, and APIKeyPool are stripped from config.yaml.
func SaveConfigToPath(s *Settings, configPath, keysPath string) error {
	if s == nil {
		s = NewDefaultSettings()
	}
	if configPath == "" {
		configPath = DefaultConfigPath
	}
	if keysPath == "" {
		keysPath = DefaultKeysPath
	}

	clone := *s
	clone.Workspace = ""
	clone.APIKeys = nil
	clone.APIKeyPool = nil

	data, err := yaml.Marshal(&clone)
	if err != nil {
		return err
	}

	if err := writeFileAtomic(configPath, data, 0600); err != nil {
		return err
	}

	if len(s.APIKeys) == 0 && len(s.APIKeyPool) == 0 {
		// Never wipe existing saved keys on disk when SaveConfig is called with an uninitialized/empty APIKeys map
		savedKeys, savedPool := loadSavedKeys(keysPath)
		if len(savedKeys) > 0 {
			if s.APIKeys == nil {
				s.APIKeys = make(map[string]string)
			}
			for k, v := range savedKeys {
				s.APIKeys[k] = v
			}
		}
		if len(savedPool) > 0 {
			if s.APIKeyPool == nil {
				s.APIKeyPool = make(map[string][]string)
			}
			for k, v := range savedPool {
				s.APIKeyPool[k] = v
			}
		}
	}

	if len(s.APIKeys) > 0 || len(s.APIKeyPool) > 0 {
		if err := SaveKeys(s.APIKeys, s.APIKeyPool, keysPath); err != nil {
			return err
		}
	}
	return nil
}
