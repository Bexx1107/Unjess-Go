package llm

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ToolCall represents a tool/function call requested by the LLM.
type ToolCall struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Arguments        map[string]any `json:"arguments"`
	ThoughtSignature string         `json:"thought_signature,omitempty"`
}

// ImageAttachment represents an image attached to a message.
type ImageAttachment struct {
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mime_type"`
	Data     string `json:"data"` // raw base64
}

// VideoReference represents a video reference attached to a message (e.g. OpenAI Responses API input_video_reference).
type VideoReference struct {
	FileID   string `json:"file_id,omitempty"`
	URL      string `json:"url,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// Message represents a single chat turn.
type Message struct {
	Role               string            `json:"role"`
	Content            string            `json:"content"`
	Thinking           string            `json:"thinking,omitempty"`
	ThoughtSignature   string            `json:"thought_signature,omitempty"`
	EncryptedReasoning string            `json:"encrypted_reasoning,omitempty"`
	ReasoningDetails   json.RawMessage   `json:"reasoning_details,omitempty"`
	RawParts           []map[string]any  `json:"raw_parts,omitempty"`
	ToolCalls          []ToolCall        `json:"tool_calls,omitempty"`
	ToolCallID         string            `json:"tool_call_id,omitempty"`
	ToolName           string            `json:"tool_name,omitempty"`
	Images             []ImageAttachment `json:"images,omitempty"`
	VideoRefs          []VideoReference  `json:"video_refs,omitempty"`
	ResponseID         string            `json:"response_id,omitempty"`
}

// ChatOptions holds all parameters required to perform a chat completion.
type ChatOptions struct {
	Model                 string            `json:"model"`
	Provider              string            `json:"provider"`
	SystemPrompt          string            `json:"system_prompt"`
	Messages              []Message         `json:"messages"`
	Tools                 []map[string]any  `json:"tools,omitempty"`
	ToolChoice            string            `json:"tool_choice,omitempty"` // "", "auto", "none", "required", or specific tool name
	PromptCacheKey        string            `json:"prompt_cache_key,omitempty"`
	CacheTTL              string            `json:"cache_ttl,omitempty"` // e.g. "5m", "30m", "1h", "12h"
	TimeoutSec            float64           `json:"timeout_sec,omitempty"`
	ContextWindowOverride int               `json:"context_window_override,omitempty"`
	MaxTokens             int               `json:"max_tokens,omitempty"`
	ReasoningEffort       string            `json:"reasoning_effort,omitempty"` // "auto", "none", "minimal", "low", "medium", "high", "xhigh", "max"
	OllamaBaseURL         string            `json:"ollama_base_url,omitempty"`
	OllamaAPIBaseURL      string            `json:"ollama_api_base_url,omitempty"`
	KeepAlive             string            `json:"keep_alive,omitempty"` // Ollama keep_alive (default "15m" for local)
	PreviousResponseID    string            `json:"previous_response_id,omitempty"`
	Store                 bool              `json:"store,omitempty"`
	ServerCompaction      bool              `json:"server_compaction,omitempty"`
	CompactThreshold      int               `json:"compact_threshold,omitempty"`
	UseContextEditing     bool              `json:"use_context_editing,omitempty"`
	UseInteractionsAPI    bool              `json:"use_interactions_api,omitempty"`
	StrictTools           bool              `json:"strict_tools,omitempty"`
	OpenAIReferer         string            `json:"openai_referer,omitempty"`
	OpenAITitle           string            `json:"openai_title,omitempty"`
	APIKeys               map[string]string `json:"api_keys,omitempty"`
	BaseURLs              map[string]string `json:"base_urls,omitempty"`
}

// APIError is a structured HTTP error returned by LLM provider adapters.
type APIError struct {
	Provider   string
	Model      string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return e.Provider + " API error (" + intToStr(e.StatusCode) + "): " + e.Body
}

func intToStr(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// NormalizeEffort normalizes a user/API reasoning effort string into a canonical tier
// without lossy folding: "auto", "none", "minimal", "low", "medium", "high", "xhigh", or "max".
func NormalizeEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none", "off", "disabled", "false":
		return "none"
	case "minimal", "min":
		return "minimal"
	case "low":
		return "low"
	case "medium", "med", "balanced":
		return "medium"
	case "high":
		return "high"
	case "xhigh", "extra_high", "extra-high", "very_high":
		return "xhigh"
	case "max", "maximum":
		return "max"
	default:
		return "auto"
	}
}

// ResolveProviderEffort maps a canonical effort tier onto the nearest tier supported
// by the target provider and model without prematurely folding xhigh/max into high.
func ResolveProviderEffort(effort, model, provider string) string {
	norm := NormalizeEffort(effort)
	if norm == "auto" {
		return "auto"
	}
	low := strings.ToLower(strings.TrimSpace(model))
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = DetectProvider(model, "")
	}

	switch prov {
	case "openai":
		if strings.HasPrefix(low, "gpt-6") {
			// GPT-6 family supports low/medium/high/xhigh/max in Responses API; none is rejected (HTTP 400).
			switch norm {
			case "none":
				return "auto"
			case "minimal":
				return "low"
			default:
				return norm
			}
		}
		if norm == "minimal" {
			return "low"
		}
		return norm

	case "xai":
		// Grok 4.7 supports low/medium/high/xhigh.
		switch norm {
		case "minimal":
			return "low"
		case "max":
			return "xhigh"
		default:
			return norm
		}

	case "anthropic":
		// Adaptive models (4.6+/4.7+/4.8/5.x/fable) support low/medium/high/xhigh/max.
		if norm == "minimal" {
			return "low"
		}
		return norm

	case "google":
		// Gemini 3/4 support MINIMAL/LOW/MEDIUM/HIGH/XHIGH.
		if norm == "max" {
			if strings.Contains(low, "gemini-4") {
				return "xhigh"
			}
			return "high"
		}
		return norm

	case "qwen":
		// Qwen4 supports low/high/xhigh.
		if strings.Contains(low, "qwen4") {
			switch norm {
			case "minimal":
				return "low"
			case "medium":
				return "high"
			case "max":
				return "xhigh"
			default:
				return norm
			}
		}
		return norm

	case "kimi":
		// Kimi K3/K3.1 supports low/high/max.
		switch norm {
		case "minimal":
			return "low"
		case "medium", "xhigh":
			return "high"
		default:
			return norm
		}

	case "zai":
		// GLM-5.3 forces reasoning always-on and supports low/high/max.
		switch norm {
		case "none":
			if strings.Contains(low, "glm-5.3") || strings.Contains(low, "glm-5.4") {
				return "low"
			}
			return "none"
		case "minimal":
			return "low"
		case "medium", "xhigh":
			return "high"
		default:
			return norm
		}

	case "minimax":
		// MiniMax M4/M3 supports low/medium/high/max.
		switch norm {
		case "minimal":
			return "low"
		case "xhigh":
			return "max"
		default:
			return norm
		}

	case "mistral":
		// Mistral supports low/medium/high.
		switch norm {
		case "minimal":
			return "low"
		case "xhigh", "max":
			return "high"
		default:
			return norm
		}

	case "groq":
		// Groq gpt-oss supports none/low/medium/high.
		switch norm {
		case "minimal":
			return "low"
		case "xhigh", "max":
			return "high"
		default:
			return norm
		}

	case "cerebras":
		// Cerebras supports low/medium/high/max.
		switch norm {
		case "minimal":
			return "low"
		case "xhigh":
			return "max"
		default:
			return norm
		}

	case "openrouter":
		// OpenRouter unified reasoning object supports none/minimal/low/medium/high/xhigh/max.
		return norm

	case "deepseek":
		switch norm {
		case "minimal":
			return "low"
		case "xhigh":
			return "max"
		default:
			return norm
		}

	case "ollama", "ollama-api":
		if norm == "minimal" {
			return "low"
		}
		if norm == "xhigh" {
			return "max"
		}
		return norm

	default:
		return norm
	}
}

// SupportsReasoningEffort returns true if the given model/provider supports reasoning effort / thinking depth controls.
func SupportsReasoningEffort(model string, provider string) bool {
	low := strings.ToLower(strings.TrimSpace(model))
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = DetectProvider(model, "")
	}
	switch prov {
	case "anthropic":
		return strings.Contains(low, "-5") || strings.Contains(low, "-4") || strings.Contains(low, "3-7") || strings.Contains(low, "fable")
	case "google":
		if strings.Contains(low, "gemini-2.0") || strings.Contains(low, "gemini-1.") {
			return strings.Contains(low, "thinking")
		}
		return strings.Contains(low, "gemini-4") || strings.Contains(low, "gemini-3") || strings.Contains(low, "gemini-2.5") || strings.Contains(low, "antigravity") || strings.Contains(low, "deep-research") || strings.Contains(low, "thinking")
	case "qwen":
		return strings.Contains(low, "qwen4") || strings.Contains(low, "qwen3") || strings.Contains(low, "qwq") || strings.Contains(low, "qvq") || strings.Contains(low, "deepseek") || strings.Contains(low, "glm-5") || strings.Contains(low, "qwen-max") || strings.Contains(low, "qwen-plus")
	case "deepseek":
		return strings.Contains(low, "deepseek") || strings.Contains(low, "reasoner") || strings.Contains(low, "r1") || strings.Contains(low, "v4") || strings.Contains(low, "v3")
	case "zai":
		return strings.Contains(low, "glm-5") || strings.Contains(low, "glm-4.5") || strings.Contains(low, "glm-4.6") || strings.Contains(low, "glm-4.7") || strings.Contains(low, "glm-z1") || strings.Contains(low, "thinking") || strings.Contains(low, "reason")
	case "minimax":
		return strings.Contains(low, "minimax-m") || strings.Contains(low, "m4") || strings.Contains(low, "m3") || strings.Contains(low, "m2") || strings.Contains(low, "thinking") || strings.Contains(low, "reason")
	case "kimi":
		return strings.Contains(low, "kimi-k") || strings.Contains(low, "thinking")
	case "openai":
		return strings.HasPrefix(low, "gpt-5") || strings.HasPrefix(low, "gpt-6") || strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4")
	case "xai":
		return strings.Contains(low, "grok-3") || strings.Contains(low, "grok-4")
	case "groq":
		return strings.Contains(low, "gpt-oss") || strings.Contains(low, "qwen3") || strings.Contains(low, "qwen4") || strings.Contains(low, "deepseek") || strings.Contains(low, "qwq") || strings.Contains(low, "kimi") || strings.Contains(low, "thinking") || strings.Contains(low, "reason")
	case "mistral":
		return strings.Contains(low, "mistral-large-4") || strings.Contains(low, "mistral-large-latest") || strings.Contains(low, "mistral-small-4") || strings.Contains(low, "mistral-small-latest") || strings.Contains(low, "magistral") || strings.Contains(low, "thinking") || strings.Contains(low, "reason")
	case "cerebras":
		return strings.Contains(low, "gpt-oss") || strings.Contains(low, "qwen-3") || strings.Contains(low, "qwen3") || strings.Contains(low, "qwen4") || strings.Contains(low, "deepseek") || strings.Contains(low, "glm") || strings.Contains(low, "thinking") || strings.Contains(low, "reason")
	case "openrouter":
		inner := strings.TrimPrefix(low, "openrouter/")
		if idx := strings.Index(inner, "/"); idx != -1 {
			vendor := inner[:idx]
			innerModel := inner[idx+1:]
			if vendor == "z-ai" || vendor == "zhipu" {
				vendor = "zai"
			}
			if knownProviders[vendor] {
				if SupportsReasoningEffort(innerModel, vendor) {
					return true
				}
			}
		}
		return strings.Contains(inner, "gpt-5") || strings.Contains(inner, "gpt-6") || strings.Contains(inner, "gpt-oss") ||
			strings.Contains(inner, "o1") || strings.Contains(inner, "o3") || strings.Contains(inner, "o4") ||
			strings.Contains(inner, "claude-5") || strings.Contains(inner, "claude-4") || strings.Contains(inner, "claude-opus-5") || strings.Contains(inner, "claude-sonnet-5") || strings.Contains(inner, "fable") ||
			strings.Contains(inner, "gemini-4") || strings.Contains(inner, "gemini-3") || strings.Contains(inner, "gemini-2.5") ||
			strings.Contains(inner, "deepseek") || strings.Contains(inner, "qwen4") || strings.Contains(inner, "qwen3") || strings.Contains(inner, "qwq") ||
			strings.Contains(inner, "glm-5") || strings.Contains(inner, "kimi-k") || strings.Contains(inner, "grok-3") || strings.Contains(inner, "grok-4") ||
			strings.Contains(inner, "minimax-m") || strings.Contains(inner, "mistral-large-4") || strings.Contains(inner, "magistral") ||
			strings.Contains(inner, "reason") || strings.Contains(inner, "thinking")
	case "ollama", "ollama-api":
		return strings.Contains(low, "deepseek") || strings.Contains(low, "kimi") || strings.Contains(low, "glm") || strings.Contains(low, "qwen4") || strings.Contains(low, "qwen3") || strings.Contains(low, "qwq") || strings.Contains(low, "gemma-4") || strings.Contains(low, "gemma4") || strings.Contains(low, "cvetka") || strings.Contains(low, "nemotron") || strings.Contains(low, "gpt-oss") || strings.Contains(low, ":cloud") || strings.Contains(low, "thinking") || strings.Contains(low, "reason")
	case "llamacpp", "lmstudio":
		return strings.Contains(low, "gemma-4") || strings.Contains(low, "gemma4") || strings.Contains(low, "cvetka") || strings.Contains(low, "deepseek") || strings.Contains(low, "qwen4") || strings.Contains(low, "qwen3") || strings.Contains(low, "qwq") || strings.Contains(low, "glm") || strings.Contains(low, "kimi") || strings.Contains(low, "nemotron") || strings.Contains(low, "gpt-oss") || strings.Contains(low, "reason") || strings.Contains(low, "thinking")
	default:
		return strings.Contains(low, "deepseek") || strings.Contains(low, "gemma-4") || strings.Contains(low, "gemma4") || strings.Contains(low, "cvetka") || strings.Contains(low, "qwen4") || strings.Contains(low, "qwen3") || strings.Contains(low, "glm-5") || strings.Contains(low, "minimax-m") || strings.Contains(low, "kimi-k") || strings.Contains(low, "gpt-oss") || strings.Contains(low, "reason") || strings.Contains(low, "thinking") || strings.Contains(low, "qwq")
	}
}

// StreamCallbacks receives streaming chunks in real time.
type StreamCallbacks struct {
	OnText       func(chunk string)
	OnThinking   func(chunk string)
	OnToolStream func(toolName string, totalBytes int, preview string)
}

// ChatResult contains the accumulated response from the LLM.
type ChatResult struct {
	Content              string           `json:"content"`
	Thinking             string           `json:"thinking"`
	ThoughtSignature     string           `json:"thought_signature,omitempty"`
	EncryptedReasoning   string           `json:"encrypted_reasoning,omitempty"`
	ReasoningDetails     json.RawMessage  `json:"reasoning_details,omitempty"`
	ResponseID           string           `json:"response_id,omitempty"`
	RawParts             []map[string]any `json:"raw_parts,omitempty"`
	ToolCalls            []ToolCall       `json:"tool_calls"`
	StopReason           string           `json:"stop_reason,omitempty"`
	IncompleteReason     string           `json:"incomplete_reason,omitempty"`
	InputTokens          int              `json:"input_tokens"`
	OutputTokens         int              `json:"output_tokens"`
	ReasoningTokens      int              `json:"reasoning_tokens,omitempty"`
	CacheReadTokens      int              `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens     int              `json:"cache_write_tokens,omitempty"`
	CacheWrite5mTokens   int              `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens   int              `json:"cache_write_1h_tokens,omitempty"`
	CacheWrite30mTokens  int              `json:"cache_write_30m_tokens,omitempty"`
	CacheWrite12hTokens  int              `json:"cache_write_12h_tokens,omitempty"`
	PromptEvalDurationNs int64            `json:"prompt_eval_duration_ns,omitempty"`
	EvalDurationNs       int64            `json:"eval_duration_ns,omitempty"`
}

var knownProviders = map[string]bool{
	"ollama":     true,
	"ollama-api": true,
	"openai":     true,
	"anthropic":  true,
	"google":     true,
	"groq":       true,
	"mistral":    true,
	"xai":        true,
	"openrouter": true,
	"cerebras":   true,
	"kimi":       true,
	"qwen":       true,
	"deepseek":   true,
	"zai":        true,
	"minimax":    true,
	"lmstudio":   true,
	"llamacpp":   true,
}

type customProviderEntry struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	BaseURL string   `json:"base_url"`
	APIKey  string   `json:"api_key,omitempty"`
	Models  []string `json:"models"`
}

func loadCustomProvidersForLLM() []customProviderEntry {
	dir := os.Getenv("UNJESS_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".unjess")
	}
	data, err := os.ReadFile(filepath.Join(dir, "custom_providers.json"))
	if err != nil || len(data) == 0 {
		return nil
	}
	var list []customProviderEntry
	if err := json.Unmarshal(data, &list); err != nil {
		return nil
	}
	return list
}

// DetectProvider auto-detects the provider name from the model identifier.
func DetectProvider(model string, configuredProvider string) string {
	m := strings.TrimSpace(model)
	lower := strings.ToLower(m)
	customList := loadCustomProvidersForLLM()

	normConfigured := strings.ToLower(strings.TrimSpace(configuredProvider))
	switch normConfigured {
	case "llama.cpp":
		normConfigured = "llamacpp"
	case "lm studio":
		normConfigured = "lmstudio"
	case "ollama cloud (local)", "ollama (local)", "ollama local":
		normConfigured = "ollama"
	case "ollama api", "ollama cloud":
		normConfigured = "ollama-api"
	case "zhipu", "z.ai", "glm", "z-ai":
		normConfigured = "zai"
	case "deep-seek":
		normConfigured = "deepseek"
	case "mini-max":
		normConfigured = "minimax"
	}

	// 1. If model has explicit provider/model prefix (for known or custom providers), split and return provider.
	if idx := strings.Index(lower, "/"); idx != -1 {
		prefix := lower[:idx]
		if prefix == "zhipu" || prefix == "z-ai" || prefix == "z.ai" {
			return "zai"
		}
		if knownProviders[prefix] {
			return prefix
		}
		for _, cp := range customList {
			if strings.EqualFold(cp.ID, prefix) {
				return strings.ToLower(cp.ID)
			}
		}
	}

	for _, cp := range customList {
		for _, cm := range cp.Models {
			if strings.EqualFold(strings.TrimSpace(cm), m) {
				return strings.ToLower(cp.ID)
			}
		}
	}

	// 2. Identify local file paths, GGUF files, or local llama.cpp models like Cvetka
	isWindowsPath := len(m) >= 2 && ((m[0] >= 'a' && m[0] <= 'z') || (m[0] >= 'A' && m[0] <= 'Z')) && m[1] == ':'
	hasPathSep := strings.Contains(m, "\\") || strings.HasPrefix(m, "/") || strings.HasPrefix(m, "./") || strings.HasPrefix(m, "../")
	isGGUF := strings.HasSuffix(lower, ".gguf") || strings.Contains(lower, ".gguf") || strings.HasSuffix(lower, ".bin")
	isKnownLlamaCpp := strings.Contains(lower, "cvetka")

	if isWindowsPath || hasPathSep || isGGUF || isKnownLlamaCpp {
		if normConfigured == "lmstudio" {
			return "lmstudio"
		}
		return "llamacpp"
	}

	// 3. Retain explicit local server or Ollama Cloud API provider selections.
	if normConfigured == "llamacpp" || normConfigured == "lmstudio" || normConfigured == "ollama-api" {
		return normConfigured
	}

	// 4. If model ends with :cloud, use "ollama".
	if strings.HasSuffix(lower, ":cloud") {
		return "ollama"
	}

	// 5. If model contains : (e.g. ornith-1.5:9b, qwen2.5-coder:7b), return "ollama".
	if strings.Contains(lower, ":") && !strings.HasPrefix(lower, "http:") && !strings.HasPrefix(lower, "https:") && !isWindowsPath {
		return "ollama"
	}

	// 6. Cloud model prefix heuristics

	// Google Gemini / Gemma / Antigravity / Deep Research cloud models
	if strings.HasPrefix(lower, "gemini-") || strings.HasPrefix(lower, "gemma-") || strings.HasPrefix(lower, "antigravity-") || strings.HasPrefix(lower, "deep-research-") || strings.HasPrefix(lower, "learnlm-") {
		return "google"
	}

	// OpenAI GPT / o-series reasoning models
	if strings.HasPrefix(lower, "gpt-") || strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4") || strings.HasPrefix(lower, "chatgpt-") {
		return "openai"
	}

	// Anthropic Claude models
	if strings.HasPrefix(lower, "claude-") {
		return "anthropic"
	}

	// xAI Grok models
	if strings.HasPrefix(lower, "grok-") {
		return "xai"
	}

	// Mistral models (when not local Ollama tag with ':')
	if strings.HasPrefix(lower, "codestral-") || strings.HasPrefix(lower, "pixtral-") || strings.HasPrefix(lower, "ministral-") || strings.HasPrefix(lower, "mistral-") || strings.HasPrefix(lower, "magistral-") {
		return "mistral"
	}

	// Moonshot Kimi models (when not ':cloud')
	if strings.HasPrefix(lower, "kimi-") || strings.HasPrefix(lower, "moonshot-") {
		return "kimi"
	}

	// First-class DeepSeek models (stop hijacking deepseek-v4* to qwen)
	if strings.HasPrefix(lower, "deepseek-") {
		return "deepseek"
	}

	// First-class Z.ai / Zhipu GLM models (stop hijacking glm-5* to qwen)
	if strings.HasPrefix(lower, "glm-") {
		return "zai"
	}

	// First-class MiniMax models
	if strings.HasPrefix(lower, "minimax-") {
		return "minimax"
	}

	// Alibaba QwenCloud / DashScope models (when not local Ollama tag with ':')
	if strings.HasPrefix(lower, "qwen") || strings.HasPrefix(lower, "qwq") || strings.HasPrefix(lower, "qvq") {
		return "qwen"
	}

	// Otherwise return configuredProvider (default "ollama").
	if normConfigured != "" {
		return normConfigured
	}
	return "ollama"
}

// cleanModel strips provider prefixes (e.g. "openai/gpt-4o" -> "gpt-4o",
// but preserves model names for providers like openrouter: "openrouter/anthropic/claude" -> "anthropic/claude").
func cleanModel(model string, provider string) string {
	m := strings.TrimSpace(model)
	lower := strings.ToLower(m)
	if idx := strings.Index(lower, "/"); idx != -1 {
		prefix := lower[:idx]
		if prefix == "zhipu" || prefix == "z-ai" || prefix == "z.ai" {
			return m[idx+1:]
		}
		if prefix == strings.ToLower(provider) || knownProviders[prefix] {
			return m[idx+1:]
		}
		for _, cp := range loadCustomProvidersForLLM() {
			if strings.EqualFold(cp.ID, prefix) {
				return m[idx+1:]
			}
		}
	}
	return m
}

// ChatStream executes a streaming chat completion with the detected/specified LLM provider.
func ChatStream(ctx context.Context, opts ChatOptions, cb StreamCallbacks) (*ChatResult, error) {
	if opts.Provider == "" {
		opts.Provider = DetectProvider(opts.Model, "")
	}
	switch strings.ToLower(strings.TrimSpace(opts.Provider)) {
	case "zhipu", "z.ai", "glm", "z-ai":
		opts.Provider = "zai"
	case "deep-seek":
		opts.Provider = "deepseek"
	case "mini-max":
		opts.Provider = "minimax"
	}
	if opts.Provider == "kimi" {
		if getAPIKey(opts, "kimi", "moonshot", "MOONSHOT_API_KEY", "KIMI_API_KEY") == "" &&
			getAPIKey(opts, "qwen", "dashscope", "DASHSCOPE_API_KEY", "QWEN_API_KEY") != "" {
			opts.Provider = "qwen"
		}
	}
	opts.Model = cleanModel(opts.Model, opts.Provider)

	for _, cp := range loadCustomProvidersForLLM() {
		if strings.EqualFold(cp.ID, opts.Provider) {
			provID := strings.ToLower(cp.ID)
			opts.Provider = provID
			if opts.BaseURLs == nil {
				opts.BaseURLs = make(map[string]string)
			}
			if opts.BaseURLs[provID] == "" && cp.BaseURL != "" {
				opts.BaseURLs[provID] = cp.BaseURL
			}
			if opts.APIKeys == nil {
				opts.APIKeys = make(map[string]string)
			}
			if opts.APIKeys[provID] == "" && cp.APIKey != "" {
				opts.APIKeys[provID] = cp.APIKey
			}
			break
		}
	}

	timeout := 600 * time.Second
	if opts.TimeoutSec > 0 {
		timeout = time.Duration(opts.TimeoutSec * float64(time.Second))
		effort := NormalizeEffort(opts.ReasoningEffort)
		if (effort == "high" || effort == "xhigh" || effort == "max") && timeout < 600*time.Second && SupportsReasoningEffort(opts.Model, opts.Provider) {
			timeout = 600 * time.Second
		}
	}
	dispatchOnce := func(callCtx context.Context, callCb StreamCallbacks) (*ChatResult, error) {
		switch opts.Provider {
		case "ollama", "ollama-api":
			return streamOllama(callCtx, opts, callCb)
		case "anthropic":
			return streamAnthropic(callCtx, opts, callCb)
		case "google":
			if opts.UseInteractionsAPI {
				return CallGeminiInteraction(callCtx, opts)
			}
			return streamGemini(callCtx, opts, callCb)
		case "openai", "xai":
			if shouldUseResponsesAPI(opts) {
				return StreamOpenAIResponses(callCtx, opts, callCb)
			}
			return streamOpenAICompat(callCtx, opts, callCb)
		case "groq", "openrouter", "mistral", "cerebras", "kimi", "qwen", "deepseek", "zai", "minimax", "lmstudio", "llamacpp":
			return streamOpenAICompat(callCtx, opts, callCb)
		default:
			return streamOpenAICompat(callCtx, opts, callCb)
		}
	}

	const maxRetries = 3
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var textEmitted, thinkEmitted bool
		wrappedCb := StreamCallbacks{
			OnText: func(chunk string) {
				if chunk != "" {
					textEmitted = true
				}
				if cb.OnText != nil {
					cb.OnText(chunk)
				}
			},
			OnThinking: func(chunk string) {
				if chunk != "" {
					thinkEmitted = true
				}
				if cb.OnThinking != nil {
					cb.OnThinking(chunk)
				}
			},
			OnToolStream: cb.OnToolStream,
		}

		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		res, err := dispatchOnce(reqCtx, wrappedCb)
		cancel()
		if err == nil {
			return res, nil
		}
		lastErr = err
		if attempt < maxRetries && !textEmitted && !thinkEmitted && IsTransientLLMError(err) {
			backoff := time.Duration(1500*(1<<attempt)) * time.Millisecond
			select {
			case <-time.After(backoff):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		break
	}
	return nil, lastErr
}

// IsTransientLLMError returns true if err represents an HTTP 503 (High Demand / Overloaded /
// Service Unavailable), HTTP 429 (Rate Limit), or temporary upstream gateway error.
func IsTransientLLMError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "503") ||
		strings.Contains(low, "high demand") ||
		strings.Contains(low, "overloaded") ||
		strings.Contains(low, "service unavailable") ||
		strings.Contains(low, "\"unavailable\"") ||
		strings.Contains(low, "resource_exhausted") ||
		strings.Contains(low, "429") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(low, "502") ||
		strings.Contains(low, "504") ||
		strings.Contains(low, "529") ||
		strings.Contains(low, "connection reset")
}

// nextPowerOf2 computes the smallest power of 2 greater than or equal to n.
func nextPowerOf2(n int) int {
	if n <= 1 {
		return 1
	}
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// estimateTokens estimates total token count from system prompt, messages, and tools.
// Unwraps duplicated {"function": ...} tool envelopes so schemas are not double-counted.
func estimateTokens(opts ChatOptions) int {
	chars := len(opts.SystemPrompt)
	for _, msg := range opts.Messages {
		chars += len(msg.Content)
		chars += len(msg.Thinking)
		chars += len(msg.ToolName)
		chars += len(msg.ToolCallID)
		for _, tc := range msg.ToolCalls {
			chars += len(tc.Name)
			if len(tc.Arguments) > 0 {
				if b, err := json.Marshal(tc.Arguments); err == nil {
					chars += len(b)
				}
			}
		}
	}
	for _, tool := range opts.Tools {
		target := any(tool)
		if fn, hasFn := tool["function"]; hasFn {
			target = fn
		}
		if b, err := json.Marshal(target); err == nil {
			chars += len(b)
		}
	}
	return chars / 3
}

// computeOllamaNumCtx computes dynamic num_ctx with default cap 65536 when no model metadata is supplied.
func computeOllamaNumCtx(opts ChatOptions) int {
	return computeOllamaNumCtxWithCap(opts, 65536)
}

// computeOllamaNumCtxWithCap computes dynamic num_ctx capped at maxCtx (discovered from /api/show when available).
func computeOllamaNumCtxWithCap(opts ChatOptions, maxCtx int) int {
	if opts.ContextWindowOverride > 0 {
		return opts.ContextWindowOverride
	}
	if maxCtx <= 0 {
		maxCtx = 65536
	}
	estTokens := estimateTokens(opts)
	target := estTokens + 4096
	numCtx := nextPowerOf2(target)
	if numCtx < 16384 {
		numCtx = 16384
	}
	if numCtx > maxCtx {
		numCtx = maxCtx
	}
	return numCtx
}

// getAPIKey retrieves the API key for a provider from options or environment variables.
func getAPIKey(opts ChatOptions, provider string, envVars ...string) string {
	if opts.APIKeys != nil {
		if k, ok := opts.APIKeys[provider]; ok && strings.TrimSpace(k) != "" {
			return strings.TrimSpace(k)
		}
		if provider == "google" || provider == "gemini" {
			if k, ok := opts.APIKeys["google"]; ok && strings.TrimSpace(k) != "" {
				return strings.TrimSpace(k)
			}
			if k, ok := opts.APIKeys["gemini"]; ok && strings.TrimSpace(k) != "" {
				return strings.TrimSpace(k)
			}
		} else if provider == "ollama-api" || provider == "ollama" {
			if k, ok := opts.APIKeys["ollama-api"]; ok && strings.TrimSpace(k) != "" {
				return strings.TrimSpace(k)
			}
			if k, ok := opts.APIKeys["ollama"]; ok && strings.TrimSpace(k) != "" {
				return strings.TrimSpace(k)
			}
		} else if provider == "zai" {
			for _, alias := range []string{"zai", "zhipu", "z-ai", "bigmodel"} {
				if k, ok := opts.APIKeys[alias]; ok && strings.TrimSpace(k) != "" {
					return strings.TrimSpace(k)
				}
			}
		}
	}
	for _, env := range envVars {
		if val := strings.TrimSpace(os.Getenv(env)); val != "" {
			return val
		}
	}
	return ""
}

// getBaseURL retrieves the base URL for a provider from options or defaults.
func getBaseURL(opts ChatOptions, provider string, defaultURL string) string {
	if opts.BaseURLs != nil {
		if u, ok := opts.BaseURLs[provider]; ok && u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	return strings.TrimRight(defaultURL, "/")
}

// sanitizeSchema recursively strips unsupported keys for strict JSON Schema validators (e.g. Google Gemini).
func sanitizeSchema(val any) any {
	switch v := val.(type) {
	case map[string]any:
		cleaned := make(map[string]any, len(v))
		for k, item := range v {
			if k == "$schema" || k == "additionalProperties" || k == "$ref" || k == "definitions" || k == "$defs" {
				continue
			}
			cleaned[k] = sanitizeSchema(item)
		}
		return cleaned
	case []any:
		cleaned := make([]any, len(v))
		for i, item := range v {
			cleaned[i] = sanitizeSchema(item)
		}
		return cleaned
	default:
		return val
	}
}

const (
	openThinkTag  = "<think>"
	closeThinkTag = "</think>"
)

// ThinkStreamParser separates inline <think>...</think> blocks from content during streaming.
type ThinkStreamParser struct {
	cb       StreamCallbacks
	inThink  bool
	buf      string
	content  strings.Builder
	thinking strings.Builder
}

// NewThinkStreamParser creates a new ThinkStreamParser.
func NewThinkStreamParser(cb StreamCallbacks) *ThinkStreamParser {
	return &ThinkStreamParser{cb: cb}
}

// FeedThinking feeds explicitly separated thinking tokens.
func (p *ThinkStreamParser) FeedThinking(text string) {
	if text == "" {
		return
	}
	p.thinking.WriteString(text)
	if p.cb.OnThinking != nil {
		p.cb.OnThinking(text)
	}
}

// FeedContent feeds text content chunks, extracting any <think>...</think> (or Cvetka ⸢CHANNEL⸥thought...⸢/CHANNEL⸥) blocks in real time.
func (p *ThinkStreamParser) FeedContent(text string) {
	if text == "" {
		return
	}
	p.buf += text
	if strings.Contains(p.buf, "⸢CHANNEL⸥thought") {
		p.buf = strings.ReplaceAll(p.buf, "⸢CHANNEL⸥thought\n", openThinkTag)
		p.buf = strings.ReplaceAll(p.buf, "⸢CHANNEL⸥thought", openThinkTag)
	}
	if strings.Contains(p.buf, "⸢/CHANNEL⸥") {
		p.buf = strings.ReplaceAll(p.buf, "⸢/CHANNEL⸥", closeThinkTag)
	}

	for len(p.buf) > 0 {
		if !p.inThink {
			idx := strings.Index(p.buf, openThinkTag)
			if idx != -1 {
				if idx > 0 {
					chunk := p.buf[:idx]
					p.content.WriteString(chunk)
					if p.cb.OnText != nil {
						p.cb.OnText(chunk)
					}
				}
				p.inThink = true
				p.buf = p.buf[idx+len(openThinkTag):]
				continue
			}

			keep := 0
			for i := 1; i < len(openThinkTag) && i <= len(p.buf); i++ {
				suffix := p.buf[len(p.buf)-i:]
				if strings.HasPrefix(openThinkTag, suffix) {
					keep = i
				}
			}

			emitLen := len(p.buf) - keep
			if emitLen > 0 {
				chunk := p.buf[:emitLen]
				p.content.WriteString(chunk)
				if p.cb.OnText != nil {
					p.cb.OnText(chunk)
				}
				p.buf = p.buf[emitLen:]
			}
			break
		} else {
			idx := strings.Index(p.buf, closeThinkTag)
			if idx != -1 {
				if idx > 0 {
					chunk := p.buf[:idx]
					p.thinking.WriteString(chunk)
					if p.cb.OnThinking != nil {
						p.cb.OnThinking(chunk)
					}
				}
				p.inThink = false
				p.buf = p.buf[idx+len(closeThinkTag):]
				continue
			}

			keep := 0
			for i := 1; i < len(closeThinkTag) && i <= len(p.buf); i++ {
				suffix := p.buf[len(p.buf)-i:]
				if strings.HasPrefix(closeThinkTag, suffix) {
					keep = i
				}
			}

			emitLen := len(p.buf) - keep
			if emitLen > 0 {
				chunk := p.buf[:emitLen]
				p.thinking.WriteString(chunk)
				if p.cb.OnThinking != nil {
					p.cb.OnThinking(chunk)
				}
				p.buf = p.buf[emitLen:]
			}
			break
		}
	}
}

// Flush flushes any remaining buffered text.
func (p *ThinkStreamParser) Flush() {
	if len(p.buf) > 0 {
		if p.inThink {
			p.thinking.WriteString(p.buf)
			if p.cb.OnThinking != nil {
				p.cb.OnThinking(p.buf)
			}
		} else {
			p.content.WriteString(p.buf)
			if p.cb.OnText != nil {
				p.cb.OnText(p.buf)
			}
		}
		p.buf = ""
	}
}

// Result returns the finalized content and thinking text.
func (p *ThinkStreamParser) Result() (string, string) {
	p.Flush()
	return p.content.String(), p.thinking.String()
}
