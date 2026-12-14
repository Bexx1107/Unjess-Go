package config

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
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
	"OLLAMA_API_KEY":     "ollama-api",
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

// SaveKeys persists API keys and key pool to keys.yaml (0600 permissions).
func SaveKeys(apiKeys map[string]string, apiKeyPool map[string][]string, path string) error {
	if path == "" {
		path = DefaultKeysPath
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	toSave := make(map[string]any)
	for k, v := range apiKeys {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			toSave[k] = trimmed
		}
	}

	if apiKeyPool != nil {
		poolClean := make(map[string][]string)
		for k, vList := range apiKeyPool {
			var cleanList []string
			for _, item := range vList {
				trimmed := strings.TrimSpace(item)
				if trimmed != "" {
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
			_ = os.WriteFile(path, []byte(""), 0600)
		}
		return nil
	}

	data, err := yaml.Marshal(toSave)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	_ = os.Chmod(path, 0600)
	return nil
}

// LoadConfig loads ~/.unjess/config.yaml, merges ~/.unjess/keys.yaml, and overlays environment variables.
func LoadConfig() *Settings {
	return LoadConfigFromPath(DefaultConfigPath, DefaultKeysPath)
}

// LoadConfigFromPath loads configuration from specific config and keys paths.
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
			"google":     "gemini-2.5-flash",
			"openai":     "gpt-4o-mini",
			"anthropic":  "claude-3-5-sonnet-latest",
			"groq":       "llama-3.3-70b-versatile",
			"mistral":    "codestral-latest",
			"xai":        "grok-2-1212",
			"openrouter": "openrouter/free",
			"cerebras":   "zai-glm-4.7",
			"ollama":     "qwen2.5-coder:7b",
			"ollama-api": "llama3.3",
			"llamacpp":   "llamacpp",
		}
		if def, ok := defaults[s.Provider]; ok {
			s.Model = def
		}
	}
	if s.Model == "" {
		s.Model = "qwen2.5-coder:7b"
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

// SaveConfigToPath persists Settings to specific config and keys paths.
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

	dir := filepath.Dir(configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	clone := *s
	clone.Workspace = ""
	clone.APIKeys = nil
	clone.APIKeyPool = nil

	data, err := yaml.Marshal(&clone)
	if err != nil {
		return err
	}

	if err := os.WriteFile(configPath, data, 0644); err != nil {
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
