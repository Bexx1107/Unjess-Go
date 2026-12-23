package config

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"

	"unjess-daemon/internal/modelreg"
)

// ProviderOrder defines the deterministic display order of cloud providers.
var ProviderOrder = []string{
	"google",
	"openai",
	"anthropic",
	"deepseek",
	"xai",
	"qwen",
	"zai",
	"minimax",
	"kimi",
	"mistral",
	"groq",
	"cerebras",
	"openrouter",
	"ollama-api",
}

// KeyEnvMap maps provider identifiers to potential key names and environment variables.
var KeyEnvMap = map[string][]string{
	"google":     {"google", "GOOGLE_API_KEY", "GEMINI_API_KEY"},
	"anthropic":  {"anthropic", "ANTHROPIC_API_KEY"},
	"openai":     {"openai", "OPENAI_API_KEY"},
	"deepseek":   {"deepseek", "DEEPSEEK_API_KEY"},
	"zai":        {"zai", "zhipu", "ZAI_API_KEY", "ZHIPU_API_KEY"},
	"minimax":    {"minimax", "MINIMAX_API_KEY"},
	"groq":       {"groq", "GROQ_API_KEY"},
	"mistral":    {"mistral", "MISTRAL_API_KEY"},
	"xai":        {"xai", "XAI_API_KEY"},
	"openrouter": {"openrouter", "OPENROUTER_API_KEY"},
	"cerebras":   {"cerebras", "CEREBRAS_API_KEY"},
	"kimi":       {"kimi", "moonshot", "MOONSHOT_API_KEY", "KIMI_API_KEY"},
	"qwen":       {"qwen", "dashscope", "DASHSCOPE_API_KEY", "QWEN_API_KEY"},
	"ollama-api": {"ollama-api", "ollama", "OLLAMA_API_KEY"},
}

// CloudProviderModels is derived directly from modelreg so there is a single source of truth
// for fallback models when live API discovery is unreachable.
var CloudProviderModels = buildCloudProviderModels()

func modelSpecToMap(spec modelreg.ModelSpec) map[string]any {
	return map[string]any{
		"id":                          spec.ID,
		"name":                        spec.Name,
		"provider":                    spec.ProviderLabel,
		"provider_id":                 spec.ProviderID,
		"desc":                        spec.Desc,
		"has_tools":                   spec.HasTools,
		"has_thinking":                spec.HasThinking,
		"supports_effort":             spec.SupportsEffort,
		"max_completion_tokens_param": spec.MaxCompletionTokensParam,
		"is_cloud":                    spec.IsCloud,
		"context_window":              spec.ContextWindow,
		"max_input_tokens":            spec.MaxInputTokens,
		"max_output_tokens":           spec.MaxOutputTokens,
		"auto_compact_tokens":         spec.AutoCompactTokens,
		"stage1_prune_chars":          spec.Stage1PruneChars,
		"stage2_prune_chars":          spec.Stage2PruneChars,
		"base_overhead_tokens":        spec.BaseOverheadTokens,
		"chars_per_token":             spec.CharsPerToken,
		"wire_mode":                   string(spec.WireMode),
		"effort":                      spec.Effort,
		"pricing":                     spec.Pricing,
		"priority":                    spec.Priority,
	}
}

func buildCloudProviderModels() map[string][]map[string]any {
	out := make(map[string][]map[string]any, len(ProviderOrder))
	for _, prov := range ProviderOrder {
		specs := modelreg.CatalogForProvider(prov)
		entries := make([]map[string]any, 0, len(specs))
		for _, spec := range specs {
			entries = append(entries, modelSpecToMap(spec))
		}
		out[prov] = entries
	}
	return out
}

// enrichModelMap applies canonical modelreg metadata (context window, pricing, effort, wire mode)
// onto a discovered model entry without overwriting runtime display fields (name, desc, size, etc.).
func enrichModelMap(entry map[string]any, providerID, modelID string, ov modelreg.Overrides) modelreg.ModelSpec {
	spec := modelreg.LookupWithOverrides(providerID, modelID, ov)
	entry["has_tools"] = spec.HasTools
	entry["has_thinking"] = spec.HasThinking
	entry["supports_effort"] = spec.SupportsEffort
	entry["max_completion_tokens_param"] = spec.MaxCompletionTokensParam
	entry["context_window"] = spec.ContextWindow
	entry["max_input_tokens"] = spec.MaxInputTokens
	entry["max_output_tokens"] = spec.MaxOutputTokens
	entry["auto_compact_tokens"] = spec.AutoCompactTokens
	entry["stage1_prune_chars"] = spec.Stage1PruneChars
	entry["stage2_prune_chars"] = spec.Stage2PruneChars
	entry["base_overhead_tokens"] = spec.BaseOverheadTokens
	entry["chars_per_token"] = spec.CharsPerToken
	entry["wire_mode"] = string(spec.WireMode)
	entry["effort"] = spec.Effort
	entry["pricing"] = spec.Pricing
	entry["priority"] = spec.Priority
	if _, ok := entry["provider_id"]; !ok {
		entry["provider_id"] = spec.ProviderID
	}
	return spec
}

// LookupModelSpec resolves canonical model metadata honoring Settings.ContextWindowOverride
// and any matching CustomProvider.ContextSize.
func LookupModelSpec(s *Settings, provider, model string) modelreg.ModelSpec {
	var ov modelreg.Overrides
	if s != nil && s.ContextWindowOverride > 0 {
		ov.ContextWindowOverride = s.ContextWindowOverride
	}
	for _, cp := range LoadCustomProviders() {
		if strings.EqualFold(cp.ID, provider) && cp.ContextSize > 0 {
			ov.CustomContextSize = cp.ContextSize
			break
		}
		for _, m := range cp.Models {
			if strings.EqualFold(m, model) && cp.ContextSize > 0 && (provider == "" || strings.EqualFold(cp.ID, provider)) {
				ov.CustomContextSize = cp.ContextSize
				break
			}
		}
	}
	return modelreg.LookupWithOverrides(provider, model, ov)
}

// probeLlamaCppProps fetches active runtime n_ctx from llama-server GET /props if available.
func probeLlamaCppProps(client *http.Client, llamaBase string) int {
	propsURL := strings.TrimSuffix(strings.TrimRight(llamaBase, "/"), "/v1") + "/props"
	req, err := http.NewRequest("GET", propsURL, nil)
	if err != nil {
		return 0
	}
	resp, err := client.Do(req)
	if err != nil || resp == nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			_ = resp.Body.Close()
		}
		return 0
	}
	defer resp.Body.Close()
	var props struct {
		DefaultGenerationSettings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		NCtx int `json:"n_ctx"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&props); err != nil {
		return 0
	}
	if props.DefaultGenerationSettings.NCtx > 0 {
		return props.DefaultGenerationSettings.NCtx
	}
	return props.NCtx
}

// DiscoverModels fetches models dynamically from Ollama, llama.cpp, LM Studio, configured cloud providers,
// and custom providers, enriching every entry with canonical modelreg metadata.
func DiscoverModels(s *Settings, overrideOllamaURL string, overrideOllamaKey string) map[string]any {
	if s == nil {
		s = LoadConfig()
	}

	customEndpoint := strings.TrimSpace(overrideOllamaURL)
	if customEndpoint == "" {
		if s.OllamaBaseURL != "" {
			customEndpoint = s.OllamaBaseURL
		} else if env := os.Getenv("OLLAMA_HOST"); env != "" {
			customEndpoint = env
		} else {
			customEndpoint = "http://localhost:11434"
		}
	}

	apiKey := strings.TrimSpace(overrideOllamaKey)
	if apiKey == "" && s.APIKeys != nil {
		apiKey = s.APIKeys["ollama-api"]
		if apiKey == "" {
			apiKey = s.APIKeys["ollama"]
		}
	}
	if apiKey == "" {
		apiKey = os.Getenv("OLLAMA_API_KEY")
	}

	cleanURL := strings.TrimRight(customEndpoint, "/")
	if cleanURL != "" && !strings.HasPrefix(cleanURL, "http://") && !strings.HasPrefix(cleanURL, "https://") {
		cleanURL = "http://" + cleanURL
	}
	cleanURL = strings.TrimSuffix(cleanURL, "/v1")
	cleanURL = strings.TrimSuffix(cleanURL, "/api/tags")
	cleanURL = strings.TrimSuffix(cleanURL, "/api")

	tagsURL := cleanURL + "/api/tags"
	v1ModelsURL := cleanURL + "/v1/models"

	parsedModels := make([]map[string]any, 0)
	ollamaOnline := false
	errorMsg := ""

	client := &http.Client{
		Timeout: 3 * time.Second,
	}

	isDirectOllamaCom := strings.Contains(strings.ToLower(cleanURL), "ollama.com")
	req, err := http.NewRequest("GET", tagsURL, nil)
	if err == nil {
		if isDirectOllamaCom && apiKey != "" && apiKey != "ollama" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		resp, reqErr := client.Do(req)
		if reqErr == nil && resp != nil && resp.StatusCode == 200 {
			defer resp.Body.Close()
			var data struct {
				Models []struct {
					Name       string `json:"name"`
					Model      string `json:"model"`
					Size       int64  `json:"size"`
					RemoteHost string `json:"remote_host"`
					Details    struct {
						ParentModel       string `json:"parent_model"`
						Format            string `json:"format"`
						Family            string `json:"family"`
						ParameterSize     string `json:"parameter_size"`
						QuantizationLevel string `json:"quantization_level"`
					} `json:"details"`
					Capabilities []string `json:"capabilities"`
				} `json:"models"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&data); err == nil {
				ollamaOnline = true
				for _, m := range data.Models {
					name := m.Name
					if name == "" {
						name = m.Model
					}
					if name == "" {
						continue
					}
					isLocalCloud := !isDirectOllamaCom && (strings.Contains(strings.ToLower(name), ":cloud") || m.RemoteHost != "")
					isCloud := isDirectOllamaCom || isLocalCloud
					paramSize := m.Details.ParameterSize
					capabilities := m.Capabilities
					if capabilities == nil {
						capabilities = []string{}
					}

					parts := strings.Split(name, ":")
					baseName := parts[0]
					tagPart := ""
					if len(parts) > 1 {
						tagPart = parts[1]
					}

					words := strings.Fields(strings.ReplaceAll(baseName, "-", " "))
					for i, w := range words {
						if len(w) > 0 {
							words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
						}
					}
					cleanName := strings.Join(words, " ")
					if tagPart != "" && tagPart != "latest" && tagPart != "cloud" {
						cleanName = fmt.Sprintf("%s (%s)", cleanName, tagPart)
					} else if paramSize != "" {
						cleanName = fmt.Sprintf("%s (%s)", cleanName, paramSize)
					}

					ov := modelreg.Overrides{
						IsCloud: &isCloud,
					}
					if len(capabilities) > 0 {
						hasToolsCap := false
						hasThinkCap := false
						for _, capStr := range capabilities {
							if capStr == "tools" {
								hasToolsCap = true
							}
							if capStr == "thinking" {
								hasThinkCap = true
							}
						}
						// Respect actual capabilities reported by Ollama (do not force toolsFound || true).
						ov.RuntimeHasTools = &hasToolsCap
						if hasThinkCap {
							ov.RuntimeHasThinking = &hasThinkCap
						}
					}

					desc := "Local model (" + paramSize + ")"
					if paramSize == "" {
						desc = "Local model (GGUF)"
					}
					providerName := "Ollama"
					providerID := "ollama"
					if isDirectOllamaCom {
						providerName = "Ollama API"
						providerID = "ollama-api"
						desc = "Ollama API model (ollama.com)"
					} else if isLocalCloud {
						providerName = "Ollama Cloud (Local)"
						providerID = "ollama"
						desc = "Cloud model via local Ollama daemon"
					}

					entry := map[string]any{
						"id":             name,
						"name":           cleanName,
						"raw_name":       name,
						"provider":       providerName,
						"provider_id":    providerID,
						"is_cloud":       isCloud,
						"size":           m.Size,
						"parameter_size": paramSize,
						"quantization":   m.Details.QuantizationLevel,
						"family":         m.Details.Family,
						"capabilities":   capabilities,
						"remote_host":    m.RemoteHost,
						"desc":           desc,
					}
					enrichModelMap(entry, providerID, name, ov)
					parsedModels = append(parsedModels, entry)
				}
			}
		} else {
			if resp != nil {
				_ = resp.Body.Close()
			}
			if reqErr != nil {
				errorMsg = reqErr.Error()
			}
			// Fallback: try /v1/models
			v1Req, v1Err := http.NewRequest("GET", v1ModelsURL, nil)
			if v1Err == nil {
				if apiKey != "" && apiKey != "ollama" {
					v1Req.Header.Set("Authorization", "Bearer "+apiKey)
				}
				v1Resp, v1DoErr := client.Do(v1Req)
				if v1DoErr == nil && v1Resp != nil && v1Resp.StatusCode == 200 {
					defer v1Resp.Body.Close()
					var v1Data struct {
						Data []struct {
							ID string `json:"id"`
						} `json:"data"`
					}
					if err := json.NewDecoder(v1Resp.Body).Decode(&v1Data); err == nil {
						ollamaOnline = true
						errorMsg = ""
						for _, item := range v1Data.Data {
							if item.ID != "" {
								isCloud := isDirectOllamaCom || modelreg.IsCloudModelID(item.ID)
								provID := "ollama"
								provLabel := "Ollama"
								if isDirectOllamaCom {
									provID = "ollama-api"
									provLabel = "Ollama API"
								}
								entry := map[string]any{
									"id":             item.ID,
									"name":           item.ID,
									"raw_name":       item.ID,
									"provider":       provLabel,
									"provider_id":    provID,
									"is_cloud":       isCloud,
									"size":           int64(0),
									"parameter_size": "",
									"quantization":   "",
									"family":         "",
									"capabilities":   []string{"tools"},
									"remote_host":    "",
									"desc":           "Local server model",
								}
								enrichModelMap(entry, provID, item.ID, modelreg.Overrides{IsCloud: &isCloud})
								parsedModels = append(parsedModels, entry)
							}
						}
					}
				} else if v1Resp != nil {
					_ = v1Resp.Body.Close()
				}
			}
		}
	}

	// Probe llama.cpp endpoint if configured or accessible
	probeClient := &http.Client{
		Timeout: 1500 * time.Millisecond,
	}

	llamaBase := strings.TrimRight(s.LlamaCppBaseURL, "/")
	if llamaBase == "" {
		llamaBase = "http://localhost:8080"
	}
	if !strings.HasPrefix(llamaBase, "http://") && !strings.HasPrefix(llamaBase, "https://") {
		llamaBase = "http://" + llamaBase
	}
	llamaModelsURL := llamaBase
	if !strings.HasSuffix(llamaModelsURL, "/v1") {
		llamaModelsURL += "/v1"
	}
	llamaModelsURL += "/models"

	llamaOnline := false
	lmStudioOnline := false

	if lReq, lErr := http.NewRequest("GET", llamaModelsURL, nil); lErr == nil {
		if lResp, lDoErr := probeClient.Do(lReq); lDoErr == nil && lResp != nil && lResp.StatusCode == 200 {
			defer lResp.Body.Close()
			var lData struct {
				Data []struct {
					ID   string `json:"id"`
					Meta struct {
						Size    int64 `json:"size"`
						NParams int64 `json:"n_params"`
						NCtx    int64 `json:"n_ctx_train"`
					} `json:"meta"`
				} `json:"data"`
			}
			if err := json.NewDecoder(lResp.Body).Decode(&lData); err == nil && len(lData.Data) > 0 {
				llamaOnline = true
				propsNCtx := probeLlamaCppProps(probeClient, llamaBase)
				for _, item := range lData.Data {
					if item.ID != "" {
						cleanName := filepath.Base(item.ID)
						cleanName = strings.TrimSuffix(cleanName, ".gguf")
						cleanName = strings.TrimSuffix(cleanName, ".GGUF")
						desc := "Local llama-server GGUF model"
						if item.Meta.NParams > 0 {
							desc = fmt.Sprintf("Local llama.cpp (%.1fB params)", float64(item.Meta.NParams)/1e9)
						}
						lowerID := strings.ToLower(item.ID)
						isCvetka := strings.Contains(lowerID, "cvetka")
						caps := []string{"tools"}
						if isCvetka {
							caps = []string{"completion", "vision"}
						}
						// Honor runtime active n_ctx (/props) or trained context meta.n_ctx_train (never drop it!).
						runtimeCtx := propsNCtx
						if runtimeCtx <= 0 && item.Meta.NCtx > 0 {
							runtimeCtx = int(item.Meta.NCtx)
						}
						isCloudFalse := false
						ov := modelreg.Overrides{
							RuntimeContextLength: runtimeCtx,
							IsCloud:              &isCloudFalse,
						}
						if isCvetka {
							toolsFalse := false
							ov.RuntimeHasTools = &toolsFalse
						}
						entry := map[string]any{
							"id":             item.ID,
							"name":           cleanName,
							"raw_name":       item.ID,
							"provider":       "llama.cpp",
							"provider_id":    "llamacpp",
							"is_cloud":       false,
							"size":           item.Meta.Size,
							"parameter_size": "",
							"quantization":   "",
							"family":         "llama.cpp",
							"capabilities":   caps,
							"n_ctx_train":    item.Meta.NCtx,
							"remote_host":    "",
							"desc":           desc,
						}
						enrichModelMap(entry, "llamacpp", item.ID, ov)
						parsedModels = append(parsedModels, entry)
					}
				}
			}
		} else if lResp != nil {
			_ = lResp.Body.Close()
		}
	}

	// Probe LM Studio endpoint (prefer native /api/v1/models for max_context_length, fallback to /v1/models).
	lmBase := strings.TrimRight(s.LMStudioBaseURL, "/")
	if lmBase == "" {
		lmBase = "http://localhost:1234"
	}
	if !strings.HasPrefix(lmBase, "http://") && !strings.HasPrefix(lmBase, "https://") {
		lmBase = "http://" + lmBase
	}
	lmCleanBase := strings.TrimSuffix(lmBase, "/v1")

	if lmReq, lmErr := http.NewRequest("GET", lmCleanBase+"/api/v1/models", nil); lmErr == nil {
		if lmResp, lmDoErr := probeClient.Do(lmReq); lmDoErr == nil && lmResp != nil && lmResp.StatusCode == 200 {
			defer lmResp.Body.Close()
			var lmV1Data struct {
				Models []struct {
					Key              string `json:"key"`
					ID               string `json:"id"`
					DisplayName      string `json:"display_name"`
					MaxContextLength int    `json:"max_context_length"`
					ContextLength    int    `json:"context_length"`
				} `json:"models"`
			}
			if err := json.NewDecoder(lmResp.Body).Decode(&lmV1Data); err == nil && len(lmV1Data.Models) > 0 {
				lmStudioOnline = true
				for _, item := range lmV1Data.Models {
					id := item.ID
					if id == "" {
						id = item.Key
					}
					if id == "" {
						continue
					}
					cleanName := item.DisplayName
					if cleanName == "" {
						cleanName = filepath.Base(id)
					}
					runtimeCtx := item.MaxContextLength
					if runtimeCtx <= 0 {
						runtimeCtx = item.ContextLength
					}
					isCloudFalse := false
					entry := map[string]any{
						"id":             id,
						"name":           cleanName,
						"raw_name":       id,
						"provider":       "LM Studio",
						"provider_id":    "lmstudio",
						"is_cloud":       false,
						"size":           int64(0),
						"parameter_size": "",
						"quantization":   "",
						"family":         "lmstudio",
						"capabilities":   []string{"tools"},
						"remote_host":    "",
						"desc":           "Local LM Studio model",
					}
					enrichModelMap(entry, "lmstudio", id, modelreg.Overrides{
						RuntimeContextLength: runtimeCtx,
						IsCloud:              &isCloudFalse,
					})
					parsedModels = append(parsedModels, entry)
				}
			}
		} else if lmResp != nil {
			_ = lmResp.Body.Close()
		}
	}

	if !lmStudioOnline {
		lmModelsURL := lmCleanBase + "/v1/models"
		if lmReq, lmErr := http.NewRequest("GET", lmModelsURL, nil); lmErr == nil {
			if lmResp, lmDoErr := probeClient.Do(lmReq); lmDoErr == nil && lmResp != nil && lmResp.StatusCode == 200 {
				defer lmResp.Body.Close()
				var lmData struct {
					Data []struct {
						ID               string `json:"id"`
						MaxContextLength int    `json:"max_context_length"`
						ContextLength    int    `json:"context_length"`
					} `json:"data"`
				}
				if err := json.NewDecoder(lmResp.Body).Decode(&lmData); err == nil && len(lmData.Data) > 0 {
					lmStudioOnline = true
					for _, item := range lmData.Data {
						if item.ID != "" {
							cleanName := filepath.Base(item.ID)
							runtimeCtx := item.MaxContextLength
							if runtimeCtx <= 0 {
								runtimeCtx = item.ContextLength
							}
							isCloudFalse := false
							entry := map[string]any{
								"id":             item.ID,
								"name":           cleanName,
								"raw_name":       item.ID,
								"provider":       "LM Studio",
								"provider_id":    "lmstudio",
								"is_cloud":       false,
								"size":           int64(0),
								"parameter_size": "",
								"quantization":   "",
								"family":         "lmstudio",
								"capabilities":   []string{"tools"},
								"remote_host":    "",
								"desc":           "Local LM Studio model",
							}
							enrichModelMap(entry, "lmstudio", item.ID, modelreg.Overrides{
								RuntimeContextLength: runtimeCtx,
								IsCloud:              &isCloudFalse,
							})
							parsedModels = append(parsedModels, entry)
						}
					}
				}
			} else if lmResp != nil {
				_ = lmResp.Body.Close()
			}
		}
	}

	// Add models for configured cloud providers
	configuredProviders := make([]string, 0)
	if ollamaOnline {
		configuredProviders = append(configuredProviders, "ollama")
	}
	if llamaOnline {
		configuredProviders = append(configuredProviders, "llamacpp")
	}
	if lmStudioOnline {
		configuredProviders = append(configuredProviders, "lmstudio")
	}

	allKeys := make(map[string]string)
	if s.APIKeys != nil {
		for k, v := range s.APIKeys {
			allKeys[k] = v
		}
	}
	if overrideKey := strings.TrimSpace(overrideOllamaKey); overrideKey != "" && overrideKey != "ollama" {
		allKeys["ollama-api"] = overrideKey
	}

	for _, prov := range ProviderOrder {
		aliases := KeyEnvMap[prov]
		hasKey := false
		for _, alias := range aliases {
			val := strings.TrimSpace(allKeys[alias])
			if val == "" {
				val = strings.TrimSpace(os.Getenv(alias))
			}
			if val != "" && val != "ollama" {
				hasKey = true
				break
			}
		}
		if hasKey {
			configuredProviders = append(configuredProviders, prov)
		}
	}

	// Fetch live models concurrently from configured cloud APIs
	var wg sync.WaitGroup
	var mu sync.Mutex
	liveModelsByProvider := make(map[string][]map[string]any)

	baseURLs := map[string]string{
		"kimi":       s.KimiBaseURL,
		"qwen":       s.QwenBaseURL,
		"deepseek":   s.DeepSeekBaseURL,
		"zai":        s.ZaiBaseURL,
		"minimax":    s.MiniMaxBaseURL,
		"ollama-api": s.OllamaAPIBaseURL,
	}

	for _, prov := range configuredProviders {
		if prov == "ollama" || prov == "llamacpp" || prov == "lmstudio" {
			continue
		}
		key := resolveProviderKey(prov, allKeys)
		if key == "" {
			continue
		}
		wg.Add(1)
		go func(p string, k string) {
			defer wg.Done()
			fetched := fetchLiveCloudModels(p, k, baseURLs)
			if len(fetched) > 0 {
				mu.Lock()
				liveModelsByProvider[p] = fetched
				mu.Unlock()
			}
		}(prov, key)
	}
	wg.Wait()

	// Append models (preferring live discovered models from API, falling back to canonical modelreg defaults)
	for _, prov := range configuredProviders {
		if prov == "ollama" || prov == "llamacpp" || prov == "lmstudio" {
			continue
		}
		modelsToUse := liveModelsByProvider[prov]
		if len(modelsToUse) == 0 {
			modelsToUse = CloudProviderModels[prov]
		}
		for _, modelInfo := range modelsToUse {
			mID, _ := modelInfo["id"].(string)
			if mID == "" {
				continue
			}
			candProv, _ := modelInfo["provider_id"].(string)
			if candProv == "" {
				candProv = prov
			}
			exists := false
			for _, existing := range parsedModels {
				exProv, _ := existing["provider_id"].(string)
				if existing["id"] == mID && strings.EqualFold(exProv, candProv) {
					exists = true
					break
				}
			}
			if !exists {
				copyModel := make(map[string]any, len(modelInfo))
				for k, v := range modelInfo {
					copyModel[k] = v
				}
				if _, hasPID := copyModel["provider_id"]; !hasPID {
					copyModel["provider_id"] = prov
				}
				parsedModels = append(parsedModels, copyModel)
			}
		}
	}

	// Append models from user-defined Custom Providers (~/.unjess/custom_providers.json)
	for _, cp := range LoadCustomProviders() {
		configuredProviders = append(configuredProviders, cp.ID)
		for _, mID := range cp.Models {
			exists := false
			for _, existing := range parsedModels {
				exProv, _ := existing["provider_id"].(string)
				if existing["id"] == mID && strings.EqualFold(exProv, cp.ID) {
					exists = true
					break
				}
			}
			if !exists {
				ov := modelreg.Overrides{}
				if cp.ContextSize > 0 {
					ov.CustomContextSize = cp.ContextSize
				}
				entry := map[string]any{
					"id":          mID,
					"name":        fmt.Sprintf("%s (%s)", mID, cp.Name),
					"raw_name":    mID,
					"provider":    cp.Name,
					"provider_id": cp.ID,
					"desc":        fmt.Sprintf("Custom provider %s (%s)", cp.Name, cp.BaseURL),
					"is_cloud":    true,
				}
				enrichModelMap(entry, cp.ID, mID, ov)
				parsedModels = append(parsedModels, entry)
			}
		}
	}

	// Strictly preserve the user's saved model preference if configured.
	savedDefault := s.Model
	defaultModel := ""
	if savedDefault != "" {
		defaultModel = savedDefault
	}
	if defaultModel == "" && len(parsedModels) > 0 {
		if idStr, ok := parsedModels[0]["id"].(string); ok {
			defaultModel = idStr
		}
	}

	status := "offline"
	if ollamaOnline || len(configuredProviders) > 0 {
		status = "online"
	}

	retErr := ""
	if !ollamaOnline {
		retErr = errorMsg
	}

	ollamaAPIOnline := len(liveModelsByProvider["ollama-api"]) > 0

	return map[string]any{
		"status":               status,
		"ollama_online":        ollamaOnline,
		"ollama_api_online":    ollamaAPIOnline,
		"endpoint":             cleanURL,
		"models":               parsedModels,
		"default_model":        defaultModel,
		"configured_providers": configuredProviders,
		"defaults":             modelreg.DefaultsPayload(),
		"effort_tiers":         modelreg.CanonicalEffortTiers,
		"providers":            ProviderOrder,
		"error":                retErr,
	}
}

// GetNetworkInfo detects the LAN IP and generates a QR code for mobile companion connection.
func GetNetworkInfo(s *Settings, port int) map[string]any {
	if s == nil {
		s = LoadConfig()
	}
	if port <= 0 {
		port = s.MobilePort
	}
	if port <= 0 {
		port = 8080
	}

	lanIP := "127.0.0.1"
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err == nil {
		if localAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			lanIP = localAddr.IP.String()
		}
		_ = conn.Close()
	}

	if lanIP == "127.0.0.1" {
		if hostname, err := os.Hostname(); err == nil {
			if addrs, err := net.LookupHost(hostname); err == nil {
				for _, addr := range addrs {
					ip := net.ParseIP(addr)
					if ip != nil && ip.To4() != nil && !ip.IsLoopback() {
						lanIP = addr
						break
					}
				}
			}
		}
	}

	companionURL := fmt.Sprintf("http://%s:%d", lanIP, port)

	qrDataURL := ""
	pngBytes, err := qrcode.Encode(companionURL, qrcode.Medium, 200)
	if err == nil {
		qrDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	}

	return map[string]any{
		"status":         "ok",
		"lan_ip":         lanIP,
		"port":           port,
		"mobile_port":    s.MobilePort,
		"companion_url":  companionURL,
		"qr_data_url":    qrDataURL,
		"mobile_enabled": s.MobileEnabled,
		"pin":            s.MobilePin,
	}
}
