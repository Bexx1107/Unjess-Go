package config

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"unjess-daemon/internal/modelreg"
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

	cp.APIKey = strings.TrimSpace(cp.APIKey)
	if IsRedactedPlaceholder(cp.APIKey) {
		cp.APIKey = ""
	}
	if cp.APIKey != "" && cp.APIKey != ClearKeySentinel {
		s := LoadConfig()
		if s.APIKeys == nil {
			s.APIKeys = make(map[string]string)
		}
		s.APIKeys[cp.ID] = cp.APIKey
		_ = SaveKeys(s.APIKeys, s.APIKeyPool, DefaultKeysPath)
	}

	existing := LoadCustomProviders()
	updated := false
	for i, item := range existing {
		if strings.EqualFold(item.ID, cp.ID) {
			if cp.APIKey == ClearKeySentinel {
				cp.APIKey = ""
			} else if cp.APIKey == "" {
				cp.APIKey = item.APIKey
			}
			if len(cp.Models) == 0 {
				cp.Models = item.Models
			}
			if cp.ContextSize <= 0 {
				cp.ContextSize = item.ContextSize
			}
			existing[i] = cp
			updated = true
			break
		}
	}
	if !updated {
		if cp.APIKey == ClearKeySentinel {
			cp.APIKey = ""
		}
		existing = append(existing, cp)
	}

	b, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return cp, err
	}
	if err := writeFileAtomic(customProvidersPath(), b, 0600); err != nil {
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
	return true, writeFileAtomic(customProvidersPath(), b, 0600)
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
		baseURL := "https://generativelanguage.googleapis.com/v1beta/models"
		if b, ok := baseURLs["google"]; ok && strings.TrimSpace(b) != "" {
			baseURL = strings.TrimRight(strings.TrimSpace(b), "/")
		}
		pageToken := ""
		for page := 0; page < 5; page++ {
			reqURL := baseURL
			if pageToken != "" {
				sep := "?"
				if strings.Contains(reqURL, "?") {
					sep = "&"
				}
				reqURL += sep + "pageToken=" + url.QueryEscape(pageToken)
			}
			req, err := http.NewRequest("GET", reqURL, nil)
			if err != nil {
				return results
			}
			// Send Gemini API key strictly in header (never in URL query string).
			req.Header.Set("x-goog-api-key", apiKey)
			resp, err := client.Do(req)
			if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
				if resp != nil {
					_ = resp.Body.Close()
				}
				break
			}

			var gData struct {
				Models []struct {
					Name                       string   `json:"name"`
					DisplayName                string   `json:"displayName"`
					Description                string   `json:"description"`
					InputTokenLimit            int      `json:"inputTokenLimit"`
					OutputTokenLimit           int      `json:"outputTokenLimit"`
					SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
				} `json:"models"`
				NextPageToken string `json:"nextPageToken"`
			}
			decErr := json.NewDecoder(resp.Body).Decode(&gData)
			_ = resp.Body.Close()
			if decErr != nil {
				break
			}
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
				ov := modelreg.Overrides{
					RuntimeContextLength: m.InputTokenLimit,
					RuntimeMaxOutput:     m.OutputTokenLimit,
				}
				entry := map[string]any{
					"id":          cleanID,
					"name":        name,
					"raw_name":    cleanID,
					"provider":    "Google",
					"provider_id": "google",
					"desc":        m.Description,
					"is_cloud":    true,
				}
				enrichModelMap(entry, "google", cleanID, ov)
				results = append(results, entry)
			}
			if gData.NextPageToken == "" {
				break
			}
			pageToken = gData.NextPageToken
		}
		sortModelsByPriority(results, "google")

	case "openai", "groq", "mistral", "openrouter", "xai", "cerebras", "kimi", "qwen", "deepseek", "zai", "minimax":
		var endpoints []string
		providerLabel := modelreg.ProviderLabel(prov)
		switch prov {
		case "openai":
			endpoints = []string{"https://api.openai.com/v1/models"}
		case "groq":
			endpoints = []string{"https://api.groq.com/openai/v1/models"}
		case "mistral":
			endpoints = []string{"https://api.mistral.ai/v1/models"}
		case "openrouter":
			endpoints = []string{"https://openrouter.ai/api/v1/models"}
		case "xai":
			endpoints = []string{"https://api.x.ai/v1/models"}
		case "cerebras":
			endpoints = []string{"https://api.cerebras.ai/v1/models"}
		case "kimi":
			ep := "https://api.moonshot.ai/v1/models"
			if b, ok := baseURLs["kimi"]; ok && strings.TrimSpace(b) != "" {
				ep = strings.TrimRight(strings.TrimSpace(b), "/") + "/models"
			}
			endpoints = []string{ep}
			if strings.Contains(ep, "api.moonshot.ai") {
				endpoints = append(endpoints, "https://api.moonshot.cn/v1/models")
			} else if strings.Contains(ep, "api.moonshot.cn") {
				endpoints = append(endpoints, "https://api.moonshot.ai/v1/models")
			}
		case "qwen":
			ep := "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/models"
			if b, ok := baseURLs["qwen"]; ok && strings.TrimSpace(b) != "" {
				ep = strings.TrimRight(strings.TrimSpace(b), "/") + "/models"
			}
			endpoints = []string{ep}
			for _, alt := range []string{
				"https://dashscope.aliyuncs.com/compatible-mode/v1/models",
				"https://dashscope-us.aliyuncs.com/compatible-mode/v1/models",
			} {
				if alt != ep {
					endpoints = append(endpoints, alt)
				}
			}
		case "deepseek":
			ep := "https://api.deepseek.com/v1/models"
			if b, ok := baseURLs["deepseek"]; ok && strings.TrimSpace(b) != "" {
				ep = strings.TrimRight(strings.TrimSpace(b), "/") + "/models"
			}
			endpoints = []string{ep}
		case "zai":
			ep := "https://api.z.ai/api/paas/v4/models"
			if b, ok := baseURLs["zai"]; ok && strings.TrimSpace(b) != "" {
				ep = strings.TrimRight(strings.TrimSpace(b), "/") + "/models"
			}
			endpoints = []string{ep}
			if strings.Contains(ep, "api.z.ai") {
				endpoints = append(endpoints, "https://open.bigmodel.cn/api/paas/v4/models")
			}
		case "minimax":
			ep := "https://api.minimax.io/v1/models"
			if b, ok := baseURLs["minimax"]; ok && strings.TrimSpace(b) != "" {
				ep = strings.TrimRight(strings.TrimSpace(b), "/") + "/models"
			}
			endpoints = []string{ep}
			if strings.Contains(ep, "api.minimax.io") {
				endpoints = append(endpoints, "https://api-us.minimax.io/v1/models")
			}
		}

		var resp *http.Response
		var err error
		for i, ep := range endpoints {
			r, rErr := http.NewRequest("GET", ep, nil)
			if rErr != nil {
				err = rErr
				continue
			}
			r.Header.Set("Authorization", "Bearer "+apiKey)
			resp, err = client.Do(r)
			if err == nil && resp != nil && resp.StatusCode == http.StatusOK {
				break
			}
			retryable := resp != nil && resp.StatusCode == http.StatusUnauthorized && i+1 < len(endpoints)
			if resp != nil {
				_ = resp.Body.Close()
				resp = nil
			}
			if !retryable {
				break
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
				ID            string `json:"id"`
				Name          string `json:"name"`
				ContextLength int    `json:"context_length"`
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
				ov := modelreg.Overrides{
					RuntimeContextLength: item.ContextLength,
				}
				entry := map[string]any{
					"id":          id,
					"name":        name,
					"raw_name":    id,
					"provider":    providerLabel,
					"provider_id": prov,
					"desc":        fmt.Sprintf("%s Cloud model (%s)", providerLabel, id),
					"is_cloud":    true,
				}
				enrichModelMap(entry, prov, id, ov)
				results = append(results, entry)
			}
			sortModelsByPriority(results, prov)
		}

	case "anthropic":
		req, err := http.NewRequest("GET", "https://api.anthropic.com/v1/models", nil)
		if err != nil {
			return nil
		}
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", "2026-10-21")
		resp, err := client.Do(req)
		if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
			if resp != nil {
				_ = resp.Body.Close()
			}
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
				entry := map[string]any{
					"id":          item.ID,
					"name":        name,
					"raw_name":    item.ID,
					"provider":    "Anthropic",
					"provider_id": "anthropic",
					"desc":        fmt.Sprintf("Anthropic model (%s)", item.ID),
					"is_cloud":    true,
				}
				enrichModelMap(entry, "anthropic", item.ID, modelreg.Overrides{})
				results = append(results, entry)
			}
			sortModelsByPriority(results, "anthropic")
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
		if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
			if resp != nil {
				_ = resp.Body.Close()
			}
			return nil
		}
		defer resp.Body.Close()

		var oData struct {
			Models []struct {
				Name         string   `json:"name"`
				Model        string   `json:"model"`
				Capabilities []string `json:"capabilities"`
				Details      struct {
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
				cloudTrue := true
				ov := modelreg.Overrides{IsCloud: &cloudTrue}
				if len(m.Capabilities) > 0 {
					hasToolsCap := false
					hasThinkCap := false
					for _, c := range m.Capabilities {
						if c == "tools" {
							hasToolsCap = true
						}
						if c == "thinking" {
							hasThinkCap = true
						}
					}
					ov.RuntimeHasTools = &hasToolsCap
					if hasThinkCap {
						ov.RuntimeHasThinking = &hasThinkCap
					}
				}
				entry := map[string]any{
					"id":           id,
					"name":         id + " (Ollama API)",
					"raw_name":     id,
					"provider":     "Ollama API",
					"provider_id":  "ollama-api",
					"desc":         fmt.Sprintf("Ollama API model (%s)", apiBase),
					"capabilities": m.Capabilities,
					"is_cloud":     true,
				}
				enrichModelMap(entry, "ollama-api", id, ov)
				results = append(results, entry)
			}
			sortModelsByPriority(results, "ollama-api")
		}
	}

	return results
}

func sortModelsByPriority(models []map[string]any, prov string) {
	sort.SliceStable(models, func(i, j int) bool {
		idI, _ := models[i]["id"].(string)
		idJ, _ := models[j]["id"].(string)
		pI := modelreg.Priority(prov, idI)
		pJ := modelreg.Priority(prov, idJ)
		if pI != pJ {
			return pI > pJ
		}
		return idI < idJ
	})
}

func geminiModelPriority(id string) int {
	return modelreg.Priority("google", id)
}

func anthropicModelPriority(id string) int {
	return modelreg.Priority("anthropic", id)
}

func qwenKimiModelPriority(id string) int {
	return modelreg.Priority("", id)
}
