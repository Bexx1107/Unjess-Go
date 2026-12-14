package config

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/skip2/go-qrcode"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ProviderOrder defines the deterministic display order of cloud providers.
var ProviderOrder = []string{
	"google",
	"openai",
	"anthropic",
	"groq",
	"mistral",
	"xai",
	"openrouter",
	"cerebras",
	"kimi",
	"qwen",
	"ollama-api",
}

// KeyEnvMap maps provider identifiers to potential key names and environment variables.
var KeyEnvMap = map[string][]string{
	"google":     {"google", "GOOGLE_API_KEY", "GEMINI_API_KEY"},
	"anthropic":  {"anthropic", "ANTHROPIC_API_KEY"},
	"openai":     {"openai", "OPENAI_API_KEY"},
	"groq":       {"groq", "GROQ_API_KEY"},
	"mistral":    {"mistral", "MISTRAL_API_KEY"},
	"xai":        {"xai", "XAI_API_KEY"},
	"openrouter": {"openrouter", "OPENROUTER_API_KEY"},
	"cerebras":   {"cerebras", "CEREBRAS_API_KEY"},
	"kimi":       {"kimi", "moonshot", "MOONSHOT_API_KEY", "KIMI_API_KEY"},
	"qwen":       {"qwen", "dashscope", "DASHSCOPE_API_KEY", "QWEN_API_KEY"},
	"ollama-api": {"ollama-api", "ollama", "OLLAMA_API_KEY"},
}

// CloudProviderModels contains December 2026 fallback models for each cloud provider when live API discovery is unreachable.
var CloudProviderModels = map[string][]map[string]any{
	"google": {
		{"id": "gemini-4-carbon", "name": "Gemini 4 Carbon", "provider": "Google", "desc": "Google DeepMind December 2026 flagship reasoning & coding model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-4-neon", "name": "Gemini 4 Neon", "provider": "Google", "desc": "Google DeepMind high-speed Gemini 4 model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-4-argon", "name": "Gemini 4 Argon", "provider": "Google", "desc": "Google DeepMind Gemini 4 Argon (routes to Gemini 4 Carbon)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-3.8-flash", "name": "Gemini 3.8 Flash", "provider": "Google", "desc": "Google DeepMind high-speed hybrid reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-3.7-flash", "name": "Gemini 3.7 Flash", "provider": "Google", "desc": "Google DeepMind multimodal coding & reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-3.6-flash", "name": "Gemini 3.6 Flash", "provider": "Google", "desc": "Google DeepMind fast agentic coding model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-3.5-flash", "name": "Gemini 3.5 Flash", "provider": "Google", "desc": "Google DeepMind balanced Flash model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-3.1-pro-preview", "name": "Gemini 3.1 Pro Preview", "provider": "Google", "desc": "Google DeepMind Gemini 3.1 Pro frontier model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "antigravity-preview-latest", "name": "Antigravity Preview Latest", "provider": "Google", "desc": "Google DeepMind agentic coding preview", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "deep-research-max-preview-04-2026", "name": "Deep Research Max (04-2026)", "provider": "Google", "desc": "Google DeepMind deep research & synthesis model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-2.5-pro", "name": "Gemini 2.5 Pro", "provider": "Google", "desc": "Google DeepMind Pro reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gemini-2.5-flash", "name": "Gemini 2.5 Flash", "provider": "Google", "desc": "Google DeepMind hybrid reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"anthropic": {
		{"id": "claude-opus-5-5", "name": "Claude Opus 5.5", "provider": "Anthropic", "desc": "Anthropic October 2026 frontier reasoning & architecture flagship", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-sonnet-5-5", "name": "Claude Sonnet 5.5", "provider": "Anthropic", "desc": "Anthropic October 2026 coding & agentic flagship", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-fable-5-1", "name": "Claude Fable 5.1", "provider": "Anthropic", "desc": "Anthropic Fable 5.1 adaptive reasoning & synthesis model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-haiku-5-5", "name": "Claude Haiku 5.5", "provider": "Anthropic", "desc": "Anthropic high-speed adaptive reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-opus-5", "name": "Claude Opus 5", "provider": "Anthropic", "desc": "Anthropic Claude 5 deep reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-sonnet-5", "name": "Claude Sonnet 5", "provider": "Anthropic", "desc": "Anthropic Claude 5 coding & agentic model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-fable-5", "name": "Claude Fable 5", "provider": "Anthropic", "desc": "Anthropic Claude Fable 5 model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-opus-4-8", "name": "Claude Opus 4.8", "provider": "Anthropic", "desc": "Anthropic Opus 4.8 model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "claude-sonnet-4-6", "name": "Claude Sonnet 4.6", "provider": "Anthropic", "desc": "Anthropic Sonnet 4.6 model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"openai": {
		{"id": "gpt-6.3-astra", "name": "GPT-6.3 Astra", "provider": "OpenAI", "desc": "OpenAI December 2026 frontier reasoning & coding flagship (~1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gpt-6-astra", "name": "GPT-6 Astra", "provider": "OpenAI", "desc": "OpenAI frontier reasoning & coding flagship", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gpt-6-sol", "name": "GPT-6 Sol", "provider": "OpenAI", "desc": "OpenAI high-speed frontier reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "gpt-6-luna", "name": "GPT-6 Luna", "provider": "OpenAI", "desc": "OpenAI lightweight agentic reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "o4-mini", "name": "o4-mini", "provider": "OpenAI", "desc": "OpenAI fast STEM & code reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"groq": {
		{"id": "llama-3.3-70b-versatile", "name": "Llama 3.3 70B", "provider": "Groq", "desc": "Ultra-fast LPU inference", "has_tools": true, "has_thinking": false, "supports_effort": false, "is_cloud": true},
		{"id": "qwen-qwq-32b", "name": "Qwen QwQ 32B", "provider": "Groq", "desc": "High-speed reasoning on Groq LPU", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "deepseek-r1-distill-llama-70b", "name": "DeepSeek R1 Distill 70B", "provider": "Groq", "desc": "Reasoning model on Groq LPU", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"mistral": {
		{"id": "mistral-large-4", "name": "Mistral Large 4", "provider": "Mistral", "desc": "Mistral flagship multimodal reasoning (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "mistral-large-latest", "name": "Mistral Large", "provider": "Mistral", "desc": "Mistral flagship reasoning", "has_tools": true, "has_thinking": false, "supports_effort": false, "is_cloud": true},
		{"id": "codestral-latest", "name": "Codestral", "provider": "Mistral", "desc": "Mistral code generation specialist", "has_tools": true, "has_thinking": false, "supports_effort": false, "is_cloud": true},
		{"id": "mistral-medium-latest", "name": "Mistral Medium", "provider": "Mistral", "desc": "Balanced multimodal reasoning", "has_tools": true, "has_thinking": false, "supports_effort": false, "is_cloud": true},
	},
	"xai": {
		{"id": "grok-4.7", "name": "Grok 4.7", "provider": "xAI", "desc": "xAI December 2026 flagship reasoning & coding model (500k context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "grok-4.3", "name": "Grok 4.3", "provider": "xAI", "desc": "xAI long-context reasoning model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "grok-4-latest", "name": "Grok 4", "provider": "xAI", "desc": "xAI frontier reasoning & coding flagship", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "grok-3-latest", "name": "Grok 3", "provider": "xAI", "desc": "xAI flagship reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"openrouter": {
		{"id": "openrouter/auto", "name": "OpenRouter Auto", "provider": "OpenRouter", "desc": "Auto-routed optimal frontier model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "anthropic/claude-opus-5-5", "name": "Claude Opus 5.5 (OpenRouter)", "provider": "OpenRouter", "desc": "Via OpenRouter API (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "anthropic/claude-sonnet-5-5", "name": "Claude Sonnet 5.5 (OpenRouter)", "provider": "OpenRouter", "desc": "Via OpenRouter API (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "google/gemini-4-carbon", "name": "Gemini 4 Carbon (OpenRouter)", "provider": "OpenRouter", "desc": "Via OpenRouter API (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "openai/gpt-6.3-astra", "name": "GPT-6.3 Astra (OpenRouter)", "provider": "OpenRouter", "desc": "Via OpenRouter API (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "deepseek/deepseek-v4-pro", "name": "DeepSeek V4 Pro (OpenRouter)", "provider": "OpenRouter", "desc": "Open-weights reasoning (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"cerebras": {
		{"id": "llama-3.3-70b", "name": "Llama 3.3 70B (Cerebras)", "provider": "Cerebras", "desc": "Cerebras CS-3 wafer-scale inference", "has_tools": true, "has_thinking": false, "supports_effort": false, "is_cloud": true},
		{"id": "qwen-3-32b", "name": "Qwen 3 32B (Cerebras)", "provider": "Cerebras", "desc": "Wafer-scale ultra-fast coding & reasoning", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"kimi": {
		{"id": "kimi-k3.1-pro", "name": "Kimi K3.1 Pro", "provider": "Kimi", "desc": "Moonshot AI December 2026 flagship reasoning & coding model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "kimi-k3.1-pro-highspeed", "name": "Kimi K3.1 Pro Highspeed", "provider": "Kimi", "desc": "Moonshot AI ultra-fast K3.1 Pro (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "kimi-k3", "name": "Kimi K3", "provider": "Kimi", "desc": "Moonshot AI flagship reasoning & coding model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "kimi-k2.7-code", "name": "Kimi K2.7 Code", "provider": "Kimi", "desc": "Moonshot AI specialized agentic coding model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "kimi-k2.7-code-highspeed", "name": "Kimi K2.7 Code Highspeed", "provider": "Kimi", "desc": "Moonshot AI ultra-fast coding model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "kimi-k2.6", "name": "Kimi K2.6", "provider": "Kimi", "desc": "Moonshot AI multimodal reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"qwen": {
		{"id": "qwen4-max", "name": "Qwen 4 Max", "provider": "Qwen", "desc": "Alibaba QwenCloud December 2026 flagship reasoning model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "qwen4-35b-a3b", "name": "Qwen 4 35B-A3B", "provider": "Qwen", "desc": "Alibaba QwenCloud MoE open-weights model (1M context)", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "qwen3.8-max", "name": "Qwen 3.8 Max", "provider": "Qwen", "desc": "Alibaba QwenCloud flagship reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "qwen3.8-2.4t-a95b", "name": "Qwen 3.8 2.4T-A95B", "provider": "Qwen", "desc": "Alibaba QwenCloud ultra-scale 2.4T MoE flagship", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "qwen3.8-flash", "name": "Qwen 3.8 Flash", "provider": "Qwen", "desc": "Alibaba QwenCloud high-speed hybrid reasoning model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash", "provider": "Qwen", "desc": "DeepSeek V4.1 Flash on QwenCloud DashScope", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "deepseek-v4-pro", "name": "DeepSeek V4 Pro", "provider": "Qwen", "desc": "DeepSeek V4 Pro frontier reasoning on QwenCloud", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "glm-5.3-prime", "name": "GLM 5.3 Prime", "provider": "Qwen", "desc": "Zhipu GLM 5.3 Prime on QwenCloud DashScope", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "glm-5.3", "name": "GLM 5.3", "provider": "Qwen", "desc": "Zhipu GLM 5.3 on QwenCloud DashScope", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "qwen3.7-max", "name": "Qwen 3.7 Max", "provider": "Qwen", "desc": "Alibaba Qwen 3.7 Max model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
	"ollama-api": {
		{"id": "deepseek-v4-pro:cloud", "name": "DeepSeek V4 Pro (Ollama API)", "provider": "Ollama API", "provider_id": "ollama-api", "desc": "Hosted Ollama API model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "deepseek-v4.1-flash:cloud", "name": "DeepSeek V4.1 Flash (Ollama API)", "provider": "Ollama API", "provider_id": "ollama-api", "desc": "Hosted Ollama API model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "kimi-k3:cloud", "name": "Kimi K3 (Ollama API)", "provider": "Ollama API", "provider_id": "ollama-api", "desc": "Hosted Ollama API model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "glm-5.3:cloud", "name": "GLM 5.3 (Ollama API)", "provider": "Ollama API", "provider_id": "ollama-api", "desc": "Hosted Ollama API model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
		{"id": "mistral-large-4:cloud", "name": "Mistral Large 4 (Ollama API)", "provider": "Ollama API", "provider_id": "ollama-api", "desc": "Hosted Ollama API model", "has_tools": true, "has_thinking": true, "supports_effort": true, "is_cloud": true},
	},
}

// DiscoverModels fetches models dynamically from Ollama and appends cloud models for configured providers.
// Replicates _make_studio_get_models_handler from src/unjess/api/routes.py.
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
		if reqErr == nil && resp.StatusCode == 200 {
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

					hasTools := true
					if !isCloud {
						toolsFound := false
						for _, cap := range capabilities {
							if cap == "tools" {
								toolsFound = true
								break
							}
						}
						hasTools = toolsFound || true
					}

					hasThinking := false
					lowerName := strings.ToLower(name)
					for _, k := range []string{"deepseek", "kimi", "glm", "qwq", "r1"} {
						if strings.Contains(lowerName, k) {
							hasThinking = true
							break
						}
					}
					if !hasThinking {
						for _, cap := range capabilities {
							if cap == "thinking" {
								hasThinking = true
								break
							}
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

					parsedModels = append(parsedModels, map[string]any{
						"id":              name,
						"name":            cleanName,
						"raw_name":        name,
						"provider":        providerName,
						"provider_id":     providerID,
						"is_cloud":        isCloud,
						"size":            m.Size,
						"parameter_size":  paramSize,
						"quantization":    m.Details.QuantizationLevel,
						"family":          m.Details.Family,
						"capabilities":    capabilities,
						"has_tools":       hasTools,
						"has_thinking":    hasThinking,
						"supports_effort": hasThinking || isCloud,
						"remote_host":     m.RemoteHost,
						"desc":            desc,
					})
				}
			}
		} else {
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
				if v1DoErr == nil && v1Resp.StatusCode == 200 {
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
								parsedModels = append(parsedModels, map[string]any{
									"id":             item.ID,
									"name":           item.ID,
									"raw_name":       item.ID,
									"provider":       "Ollama",
									"is_cloud":       false,
									"size":           int64(0),
									"parameter_size": "",
									"quantization":   "",
									"family":         "",
									"capabilities":   []string{"tools"},
									"has_tools":      true,
									"has_thinking":   false,
									"remote_host":    "",
									"desc":           "Local server model",
								})
							}
						}
					}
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
		if lResp, lDoErr := probeClient.Do(lReq); lDoErr == nil && lResp.StatusCode == 200 {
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
						hasThinking := strings.Contains(lowerID, "r1") || strings.Contains(lowerID, "think") || strings.Contains(lowerID, "qwq") || strings.Contains(lowerID, "reason")
						caps := []string{"tools"}
						if isCvetka {
							caps = []string{"completion", "vision"}
						}
						parsedModels = append(parsedModels, map[string]any{
							"id":              item.ID,
							"name":            cleanName,
							"raw_name":        item.ID,
							"provider":        "llama.cpp",
							"provider_id":     "llamacpp",
							"is_cloud":        false,
							"size":            item.Meta.Size,
							"parameter_size":  "",
							"quantization":    "",
							"family":          "llama.cpp",
							"capabilities":    caps,
							"has_tools":       !isCvetka,
							"has_thinking":    hasThinking,
							"supports_effort": false,
							"remote_host":     "",
							"desc":            desc,
						})
					}
				}
			}
		}
	}

	// Probe LM Studio endpoint if configured or accessible
	lmBase := strings.TrimRight(s.LMStudioBaseURL, "/")
	if lmBase == "" {
		lmBase = "http://localhost:1234"
	}
	if !strings.HasPrefix(lmBase, "http://") && !strings.HasPrefix(lmBase, "https://") {
		lmBase = "http://" + lmBase
	}
	lmModelsURL := lmBase
	if !strings.HasSuffix(lmModelsURL, "/v1") {
		lmModelsURL += "/v1"
	}
	lmModelsURL += "/models"

	if lmReq, lmErr := http.NewRequest("GET", lmModelsURL, nil); lmErr == nil {
		if lmResp, lmDoErr := probeClient.Do(lmReq); lmDoErr == nil && lmResp.StatusCode == 200 {
			defer lmResp.Body.Close()
			var lmData struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			if err := json.NewDecoder(lmResp.Body).Decode(&lmData); err == nil && len(lmData.Data) > 0 {
				lmStudioOnline = true
				for _, item := range lmData.Data {
					if item.ID != "" {
						cleanName := filepath.Base(item.ID)
						parsedModels = append(parsedModels, map[string]any{
							"id":              item.ID,
							"name":            cleanName,
							"raw_name":        item.ID,
							"provider":        "LM Studio",
							"provider_id":     "lmstudio",
							"is_cloud":        false,
							"size":            int64(0),
							"parameter_size":  "",
							"quantization":    "",
							"family":          "lmstudio",
							"capabilities":    []string{"tools"},
							"has_tools":       true,
							"has_thinking":    false,
							"supports_effort": false,
							"remote_host":     "",
							"desc":            "Local LM Studio model",
						})
					}
				}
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

	// Fetch live models concurrently from configured cloud APIs (Gemini, OpenAI, Groq, Anthropic, etc.)
	var wg sync.WaitGroup
	var mu sync.Mutex
	liveModelsByProvider := make(map[string][]map[string]any)

	baseURLs := map[string]string{
		"kimi":       s.KimiBaseURL,
		"qwen":       s.QwenBaseURL,
		"ollama-api": s.OllamaAPIBaseURL,
	}

	for _, prov := range configuredProviders {
		if prov == "ollama" {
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

	// Append models (preferring live discovered models from API, falling back to modern defaults)
	for _, prov := range configuredProviders {
		if prov == "ollama" {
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
			candProv, _ := modelInfo["provider"].(string)
			exists := false
			for _, existing := range parsedModels {
				exProv, _ := existing["provider"].(string)
				if existing["id"] == mID && strings.EqualFold(exProv, candProv) {
					exists = true
					break
				}
			}
			if !exists {
				copyModel := make(map[string]any)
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
				if existing["id"] == mID {
					exists = true
					break
				}
			}
			if !exists {
				lowM := strings.ToLower(mID)
				hasThinking := strings.Contains(lowM, "reason") || strings.Contains(lowM, "r1") || strings.Contains(lowM, "thinking") || strings.Contains(lowM, "qwq")
				parsedModels = append(parsedModels, map[string]any{
					"id":              mID,
					"name":            fmt.Sprintf("%s (%s)", mID, cp.Name),
					"raw_name":        mID,
					"provider":        cp.Name,
					"desc":            fmt.Sprintf("Custom provider %s (%s)", cp.Name, cp.BaseURL),
					"has_tools":       true,
					"has_thinking":    hasThinking,
					"supports_effort": hasThinking,
					"is_cloud":        true,
				})
			}
		}
	}

	// Default model selection:
	// Strictly preserve the user's saved model preference if configured!
	savedDefault := s.Model
	defaultModel := ""
	if savedDefault != "" {
		for _, m := range parsedModels {
			if m["id"] == savedDefault {
				defaultModel = savedDefault
				break
			}
		}
		if defaultModel == "" {
			// User has a specific model saved in config.yaml / localStorage; preserve it!
			defaultModel = savedDefault
		}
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
		"error":                retErr,
	}
}

// GetNetworkInfo detects the LAN IP and generates a QR code for mobile companion connection.
// Replicates _make_network_info_handler in src/unjess/api/routes.py.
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
