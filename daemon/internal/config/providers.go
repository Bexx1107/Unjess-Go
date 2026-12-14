package config

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CustomProvider defines a user-added OpenAI-compatible AI provider stored in ~/.unjess/custom_providers.json.
type CustomProvider struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	BaseURL     string   `json:"base_url"`
	APIKey      string   `json:"api_key,omitempty"`
	Models      []string `json:"models"`
	ContextSize int      `json:"context_size,omitempty"`
}

func customProvidersPath() string {
	return filepath.Join(DefaultConfigDir, "custom_providers.json")
}

// LoadCustomProviders reads user-defined custom AI providers from ~/.unjess/custom_providers.json.
func LoadCustomProviders() []CustomProvider {
	data, err := os.ReadFile(customProvidersPath())
	if err != nil || len(data) == 0 {
		return nil
	}
	var list []CustomProvider
	if err := json.Unmarshal(data, &list); err != nil {
		return nil
	}
	savedKeys, _ := loadSavedKeys(DefaultKeysPath)
	for i := range list {
		if list[i].APIKey == "" && savedKeys != nil {
			if k := savedKeys[list[i].ID]; k != "" {
				list[i].APIKey = k
			}
		}
	}
	return list
}

// SaveCustomProvider adds or updates a custom AI provider in ~/.unjess/custom_providers.json and syncs its API key to keys.yaml.
func SaveCustomProvider(cp CustomProvider) (CustomProvider, error) {
	cp.ID = strings.ToLower(strings.TrimSpace(cp.ID))
	if cp.ID == "" {
		return cp, fmt.Errorf("provider id is required")
	}
	if strings.TrimSpace(cp.Name) == "" {
		cp.Name = strings.ToUpper(cp.ID[:1]) + cp.ID[1:]
	}
	cp.BaseURL = strings.TrimRight(strings.TrimSpace(cp.BaseURL), "/")
	if cp.BaseURL == "" {
		return cp, fmt.Errorf("base_url is required (e.g. https://api.deepseek.com/v1)")
	}

	var cleanModels []string
	seen := make(map[string]bool)
	for _, m := range cp.Models {
		trimmed := strings.TrimSpace(m)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			cleanModels = append(cleanModels, trimmed)
		}
	}
	cp.Models = cleanModels

	if strings.TrimSpace(cp.APIKey) != "" {
		s := LoadConfig()
		if s.APIKeys == nil {
			s.APIKeys = make(map[string]string)
		}
		s.APIKeys[cp.ID] = strings.TrimSpace(cp.APIKey)
		_ = SaveKeys(s.APIKeys, s.APIKeyPool, DefaultKeysPath)
	}

	existing := LoadCustomProviders()
	updated := false
	for i, item := range existing {
		if strings.EqualFold(item.ID, cp.ID) {
			if cp.APIKey == "" {
				cp.APIKey = item.APIKey
			}
			if len(cp.Models) == 0 {
				cp.Models = item.Models
			}
			existing[i] = cp
			updated = true
			break
		}
	}
	if !updated {
		existing = append(existing, cp)
	}

	// Store metadata in custom_providers.json (keeping APIKey in keys.yaml as well)
	if err := os.MkdirAll(DefaultConfigDir, 0755); err != nil {
		return cp, err
	}
	b, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return cp, err
	}
	if err := os.WriteFile(customProvidersPath(), b, 0600); err != nil {
		return cp, err
	}
	return cp, nil
}

// DeleteCustomProvider removes a custom AI provider by ID from ~/.unjess/custom_providers.json.
func DeleteCustomProvider(id string) (bool, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return false, fmt.Errorf("provider id is required")
	}
	existing := LoadCustomProviders()
	var filtered []CustomProvider
	removed := false
	for _, item := range existing {
		if strings.EqualFold(item.ID, id) {
			removed = true
			continue
		}
		filtered = append(filtered, item)
	}
	if !removed {
		return false, nil
	}
	b, err := json.MarshalIndent(filtered, "", "  ")
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(customProvidersPath(), b, 0600)
}

// resolveProviderKey retrieves the API key for a provider from allKeys or environment variables.
func resolveProviderKey(prov string, allKeys map[string]string) string {
	if aliases, ok := KeyEnvMap[prov]; ok {
		for _, alias := range aliases {
			if v := strings.TrimSpace(allKeys[alias]); v != "" {
				return v
			}
			if v := strings.TrimSpace(allKeys[strings.ToLower(alias)]); v != "" {
				return v
			}
			if v := strings.TrimSpace(os.Getenv(alias)); v != "" {
				return v
			}
		}
	}
	if v := strings.TrimSpace(allKeys[prov]); v != "" {
		return v
	}
	return ""
}

// geminiModelPriority assigns a sort priority to Google Gemini models so newest October 2026 models appear first.
func geminiModelPriority(id string) int {
	low := strings.ToLower(id)
	switch {
	case strings.HasPrefix(low, "gemini-4"):
		return 100
	case strings.HasPrefix(low, "gemini-3.8"):
		return 95
	case strings.HasPrefix(low, "gemini-3.7"):
		return 90
	case strings.HasPrefix(low, "gemini-3.6"):
		return 85
	case strings.HasPrefix(low, "gemini-3.5"):
		return 80
	case strings.HasPrefix(low, "gemini-3.1-pro"):
		return 78
	case strings.HasPrefix(low, "gemini-3"):
		return 75
	case low == "gemini-pro-latest" || low == "gemini-flash-latest":
		return 70
	case strings.HasPrefix(low, "gemma-4"):
		return 65
	case strings.HasPrefix(low, "gemini-2.5-pro"):
		return 60
	case strings.HasPrefix(low, "gemini-2.5-flash") && !strings.Contains(low, "lite") && !strings.Contains(low, "preview"):
		return 58
	case strings.HasPrefix(low, "gemini-2.5"):
		return 50
	case strings.HasPrefix(low, "gemini-2.0"):
		return 40
	case strings.HasPrefix(low, "gemma-3"):
		return 30
	default:
		return 20
	}
}

// fetchLiveCloudModels calls the provider's official models API to discover active models in real time.
func fetchLiveCloudModels(prov string, apiKey string, baseURLs map[string]string) []map[string]any {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" || apiKey == "ollama" {
		return nil
	}

	client := &http.Client{Timeout: 4 * time.Second}
	var results []map[string]any

	switch prov {
	case "google":
		reqURL := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models?key=%s", apiKey)
		req, err := http.NewRequest("GET", reqURL, nil)
		if err != nil {
			return nil
		}
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			return nil
		}
		defer resp.Body.Close()

		var gData struct {
			Models []struct {
				Name                       string   `json:"name"`
				DisplayName                string   `json:"displayName"`
				Description                string   `json:"description"`
				SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&gData); err == nil && len(gData.Models) > 0 {
			for _, m := range gData.Models {
				hasGenerate := false
				for _, method := range m.SupportedGenerationMethods {
					if method == "generateContent" {
						hasGenerate = true
						break
					}
				}
				if !hasGenerate {
					continue
				}
				cleanID := strings.TrimPrefix(m.Name, "models/")
				lowID := strings.ToLower(cleanID)
				// Filter out non-chat / specialized media / TTS / image / embedding endpoints
				if strings.Contains(lowID, "embed") ||
					strings.Contains(lowID, "aqa") ||
					strings.Contains(lowID, "-tts") ||
					strings.Contains(lowID, "-image") ||
					strings.Contains(lowID, "imagen") ||
					strings.Contains(lowID, "veo") ||
					strings.Contains(lowID, "lyria") ||
					strings.Contains(lowID, "nano-banana") ||
					strings.Contains(lowID, "transcribe") ||
					strings.Contains(lowID, "robotics") ||
					strings.Contains(lowID, "computer-use") {
					continue
				}
				name := m.DisplayName
				if name == "" {
					name = cleanID
				}
				hasThinking := strings.Contains(lowID, "gemini-4") ||
					strings.Contains(lowID, "gemini-3") ||
					strings.Contains(lowID, "2.5") ||
					strings.Contains(lowID, "antigravity") ||
					strings.Contains(lowID, "deep-research") ||
					strings.Contains(lowID, "thinking") ||
					strings.Contains(lowID, "pro")
				results = append(results, map[string]any{
					"id":              cleanID,
					"name":            name,
					"raw_name":        cleanID,
					"provider":        "Google",
					"desc":            m.Description,
					"has_tools":       true,
					"has_thinking":    hasThinking,
					"supports_effort": hasThinking,
					"is_cloud":        true,
				})
			}
			sort.SliceStable(results, func(i, j int) bool {
				idI, _ := results[i]["id"].(string)
				idJ, _ := results[j]["id"].(string)
				pI := geminiModelPriority(idI)
				pJ := geminiModelPriority(idJ)
				if pI != pJ {
					return pI > pJ
				}
				return idI < idJ
			})
		}

	case "openai", "groq", "mistral", "openrouter", "xai", "cerebras", "kimi", "qwen":
		var endpoint string
		providerLabel := strings.ToUpper(prov[:1]) + prov[1:]
		switch prov {
		case "openai":
			endpoint = "https://api.openai.com/v1/models"
			providerLabel = "OpenAI"
		case "groq":
			endpoint = "https://api.groq.com/openai/v1/models"
			providerLabel = "Groq"
		case "mistral":
			endpoint = "https://api.mistral.ai/v1/models"
			providerLabel = "Mistral"
		case "openrouter":
			endpoint = "https://openrouter.ai/api/v1/models"
			providerLabel = "OpenRouter"
		case "xai":
			endpoint = "https://api.x.ai/v1/models"
			providerLabel = "xAI"
		case "cerebras":
			endpoint = "https://api.cerebras.ai/v1/models"
			providerLabel = "Cerebras"
		case "kimi":
			endpoint = "https://api.moonshot.ai/v1/models"
			if b, ok := baseURLs["kimi"]; ok && b != "" {
				endpoint = strings.TrimRight(b, "/") + "/models"
			}
			providerLabel = "Kimi"
		case "qwen":
			endpoint = "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/models"
			if b, ok := baseURLs["qwen"]; ok && b != "" {
				endpoint = strings.TrimRight(b, "/") + "/models"
			}
			providerLabel = "Qwen"
		}

		doModelsReq := func(ep string) (*http.Response, error) {
			r, rErr := http.NewRequest("GET", ep, nil)
			if rErr != nil {
				return nil, rErr
			}
			r.Header.Set("Authorization", "Bearer "+apiKey)
			return client.Do(r)
		}

		resp, err := doModelsReq(endpoint)
		if err == nil && resp.StatusCode == http.StatusUnauthorized && (prov == "kimi" || prov == "qwen") {
			_ = resp.Body.Close()
			altEp := ""
			if prov == "kimi" {
				if strings.Contains(endpoint, "api.moonshot.ai") {
					altEp = "https://api.moonshot.cn/v1/models"
				} else {
					altEp = "https://api.moonshot.ai/v1/models"
				}
			} else if prov == "qwen" {
				if strings.Contains(endpoint, "dashscope-intl.aliyuncs.com") {
					altEp = "https://dashscope.aliyuncs.com/compatible-mode/v1/models"
				} else {
					altEp = "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/models"
				}
			}
			if altEp != "" {
				resp, err = doModelsReq(altEp)
			}
		}
		if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
			if resp != nil {
				_ = resp.Body.Close()
			}
			return nil
		}
		defer resp.Body.Close()

		var oData struct {
			Data []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&oData); err == nil && len(oData.Data) > 0 {
			for _, item := range oData.Data {
				id := item.ID
				if id == "" {
					continue
				}
				low := strings.ToLower(id)
				if strings.Contains(low, "whisper") || strings.Contains(low, "embedding") ||
					strings.Contains(low, "moderation") || strings.Contains(low, "tts") ||
					strings.Contains(low, "dall-e") || strings.Contains(low, "babbage") ||
					strings.Contains(low, "davinci") || strings.Contains(low, "qwen-image") ||
					strings.Contains(low, "qwen-audio") || strings.Contains(low, "-asr-") ||
					strings.Contains(low, "livetranslate") || strings.Contains(low, "-s2s-") ||
					strings.Contains(low, "-realtime") || strings.HasPrefix(low, "wan2") ||
					strings.Contains(low, "-ocr-") || strings.Contains(low, "z-image") ||
					strings.Contains(low, "pre-mock") || strings.Contains(low, "tingwu") ||
					strings.Contains(low, "ccai-pro") || strings.HasPrefix(low, "qwen-mt-") {
					continue
				}
				if prov == "qwen" && (strings.HasPrefix(low, "kimi/") || strings.HasPrefix(id, "ZHIPU/")) {
					continue
				}
				name := item.Name
				if name == "" {
					name = id
				}
				hasThinking := strings.Contains(low, "o1") || strings.Contains(low, "o3") ||
					strings.Contains(low, "o4") || strings.Contains(low, "gpt-6") || strings.Contains(low, "gpt-5") ||
					strings.Contains(low, "r1") || strings.Contains(low, "reason") ||
					strings.Contains(low, "thinking") || strings.Contains(low, "k3") ||
					strings.Contains(low, "k2") || strings.Contains(low, "qwen3") ||
					strings.Contains(low, "qwq") || strings.Contains(low, "deepseek-v4") ||
					strings.Contains(low, "glm-5") || strings.Contains(low, "qwen-max") ||
					strings.Contains(low, "qwen-plus") || strings.Contains(low, "grok-3") ||
					strings.Contains(low, "grok-4")
				results = append(results, map[string]any{
					"id":              id,
					"name":            name,
					"raw_name":        id,
					"provider":        providerLabel,
					"desc":            fmt.Sprintf("%s Cloud model (%s)", providerLabel, id),
					"has_tools":       true,
					"has_thinking":    hasThinking,
					"supports_effort": hasThinking,
					"is_cloud":        true,
				})
			}
			if prov == "qwen" || prov == "kimi" {
				sort.SliceStable(results, func(i, j int) bool {
					idI, _ := results[i]["id"].(string)
					idJ, _ := results[j]["id"].(string)
					pI := qwenKimiModelPriority(idI)
					pJ := qwenKimiModelPriority(idJ)
					if pI != pJ {
						return pI > pJ
					}
					return idI < idJ
				})
			}
		}

	case "anthropic":
		req, err := http.NewRequest("GET", "https://api.anthropic.com/v1/models", nil)
		if err != nil {
			return nil
		}
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			return nil
		}
		defer resp.Body.Close()

		var aData struct {
			Data []struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&aData); err == nil && len(aData.Data) > 0 {
			for _, item := range aData.Data {
				if item.ID == "" {
					continue
				}
				name := item.DisplayName
				if name == "" {
					name = item.ID
				}
				lowID := strings.ToLower(item.ID)
				hasThinking := strings.Contains(lowID, "3-7") ||
					strings.Contains(lowID, "-4") ||
					strings.Contains(lowID, "-5") ||
					strings.Contains(lowID, "fable") ||
					strings.Contains(lowID, "thinking")
				results = append(results, map[string]any{
					"id":              item.ID,
					"name":            name,
					"raw_name":        item.ID,
					"provider":        "Anthropic",
					"desc":            fmt.Sprintf("Anthropic model (%s)", item.ID),
					"has_tools":       true,
					"has_thinking":    hasThinking,
					"supports_effort": hasThinking,
					"is_cloud":        true,
				})
			}
			sort.SliceStable(results, func(i, j int) bool {
				idI, _ := results[i]["id"].(string)
				idJ, _ := results[j]["id"].(string)
				pI := anthropicModelPriority(idI)
				pJ := anthropicModelPriority(idJ)
				if pI != pJ {
					return pI > pJ
				}
				return idI < idJ
			})
		}

	case "ollama-api":
		apiBase := strings.TrimSpace(baseURLs["ollama-api"])
		if apiBase == "" {
			apiBase = "https://ollama.com"
		}
		if !strings.HasPrefix(apiBase, "http://") && !strings.HasPrefix(apiBase, "https://") {
			apiBase = "https://" + apiBase
		}
		apiBase = strings.TrimRight(apiBase, "/")
		apiBase = strings.TrimSuffix(apiBase, "/api/chat")
		apiBase = strings.TrimSuffix(apiBase, "/api/tags")
		apiBase = strings.TrimSuffix(apiBase, "/v1")
		apiBase = strings.TrimSuffix(apiBase, "/api")

		req, err := http.NewRequest("GET", apiBase+"/api/tags", nil)
		if err != nil {
			return nil
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			return nil
		}
		defer resp.Body.Close()

		var oData struct {
			Models []struct {
				Name    string `json:"name"`
				Model   string `json:"model"`
				Details struct {
					Family        string `json:"family"`
					ParameterSize string `json:"parameter_size"`
				} `json:"details"`
			} `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&oData); err == nil && len(oData.Models) > 0 {
			for _, m := range oData.Models {
				id := strings.TrimSpace(m.Name)
				if id == "" {
					id = strings.TrimSpace(m.Model)
				}
				if id == "" {
					continue
				}
				lowID := strings.ToLower(id)
				hasThinking := strings.Contains(lowID, "deepseek") ||
					strings.Contains(lowID, "kimi") ||
					strings.Contains(lowID, "glm") ||
					strings.Contains(lowID, "qwq") ||
					strings.Contains(lowID, "r1") ||
					strings.Contains(lowID, "gpt-oss")
				results = append(results, map[string]any{
					"id":              id,
					"name":            id + " (Ollama API)",
					"raw_name":        id,
					"provider":        "Ollama API",
					"provider_id":     "ollama-api",
					"desc":            fmt.Sprintf("Ollama API model (%s)", apiBase),
					"has_tools":       true,
					"has_thinking":    hasThinking,
					"supports_effort": true,
					"is_cloud":        true,
				})
			}
		}
	}

	return results
}

func anthropicModelPriority(id string) int {
	low := strings.ToLower(id)
	switch {
	case low == "claude-opus-5-5":
		return 100
	case low == "claude-sonnet-5-5":
		return 98
	case low == "claude-fable-5-1":
		return 96
	case low == "claude-haiku-5-5":
		return 94
	case low == "claude-opus-5":
		return 90
	case low == "claude-sonnet-5":
		return 88
	case low == "claude-fable-5":
		return 86
	case strings.Contains(low, "4-8"):
		return 80
	case strings.Contains(low, "4-7"):
		return 78
	case strings.Contains(low, "4-6"):
		return 76
	case strings.Contains(low, "4-5"):
		return 70
	default:
		return 50
	}
}

func qwenKimiModelPriority(id string) int {
	low := strings.ToLower(id)
	switch {
	case low == "kimi-k3":
		return 100
	case low == "kimi-k2.7-code":
		return 98
	case low == "kimi-k2.7-code-highspeed":
		return 96
	case low == "kimi-k2.6":
		return 92
	case low == "qwen3.8-max":
		return 100
	case low == "qwen3.8-2.4t-a95b":
		return 98
	case low == "qwen3.8-flash":
		return 96
	case low == "qwen3.8-omni-flash":
		return 95
	case low == "deepseek-v4-pro":
		return 94
	case low == "deepseek-v4.1-flash":
		return 93
	case low == "glm-5.3-prime":
		return 92
	case low == "glm-5.3":
		return 91
	case strings.HasPrefix(low, "qwen3.8"):
		return 88
	case strings.HasPrefix(low, "deepseek-v4"):
		return 85
	case strings.HasPrefix(low, "qwen3.7-max"):
		return 82
	case strings.HasPrefix(low, "qwen3.7"):
		return 80
	case strings.HasPrefix(low, "glm-5"):
		return 78
	case strings.HasPrefix(low, "qwen3.6"):
		return 74
	case strings.HasPrefix(low, "qwen3.5"):
		return 70
	case strings.HasPrefix(low, "qwen3"):
		return 65
	default:
		return 40
	}
}
