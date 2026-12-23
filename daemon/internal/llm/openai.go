package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

func getOpenAIBaseURL(opts ChatOptions, provider string) string {
	switch provider {
	case "openai":
		return getBaseURL(opts, provider, "https://api.openai.com/v1")
	case "groq":
		return getBaseURL(opts, provider, "https://api.groq.com/openai/v1")
	case "openrouter":
		return getBaseURL(opts, provider, "https://openrouter.ai/api/v1")
	case "mistral":
		return getBaseURL(opts, provider, "https://api.mistral.ai/v1")
	case "xai":
		return getBaseURL(opts, provider, "https://api.x.ai/v1")
	case "cerebras":
		return getBaseURL(opts, provider, "https://api.cerebras.ai/v1")
	case "kimi":
		return getBaseURL(opts, provider, "https://api.moonshot.ai/v1")
	case "qwen":
		return getBaseURL(opts, provider, "https://dashscope-intl.aliyuncs.com/compatible-mode/v1")
	case "deepseek":
		return getBaseURL(opts, provider, "https://api.deepseek.com/v1")
	case "zai":
		return getBaseURL(opts, provider, "https://api.z.ai/api/paas/v4")
	case "minimax":
		return getBaseURL(opts, provider, "https://api.minimax.io/v1")
	case "lmstudio":
		u := getBaseURL(opts, provider, "http://localhost:1234/v1")
		if !strings.HasSuffix(u, "/v1") {
			u = u + "/v1"
		}
		return u
	case "llamacpp":
		u := getBaseURL(opts, provider, "http://localhost:8080/v1")
		if !strings.HasSuffix(u, "/v1") {
			u = u + "/v1"
		}
		return u
	default:
		return getBaseURL(opts, provider, "https://api.openai.com/v1")
	}
}

func getOpenAIAPIKey(opts ChatOptions, provider string) string {
	switch provider {
	case "openai":
		return getAPIKey(opts, provider, "OPENAI_API_KEY")
	case "groq":
		return getAPIKey(opts, provider, "GROQ_API_KEY")
	case "openrouter":
		return getAPIKey(opts, provider, "OPENROUTER_API_KEY")
	case "mistral":
		return getAPIKey(opts, provider, "MISTRAL_API_KEY")
	case "xai":
		return getAPIKey(opts, provider, "XAI_API_KEY")
	case "cerebras":
		return getAPIKey(opts, provider, "CEREBRAS_API_KEY")
	case "kimi":
		return getAPIKey(opts, provider, "moonshot", "MOONSHOT_API_KEY", "KIMI_API_KEY")
	case "qwen":
		return getAPIKey(opts, provider, "dashscope", "DASHSCOPE_API_KEY", "QWEN_API_KEY")
	case "deepseek":
		return getAPIKey(opts, provider, "DEEPSEEK_API_KEY")
	case "zai":
		return getAPIKey(opts, provider, "ZAI_API_KEY", "ZHIPU_API_KEY", "BIGMODEL_API_KEY")
	case "minimax":
		return getAPIKey(opts, provider, "MINIMAX_API_KEY")
	default:
		envKey := strings.ToUpper(strings.ReplaceAll(provider, "-", "_")) + "_API_KEY"
		return getAPIKey(opts, provider, envKey)
	}
}

// needsReasoningContentReplay reports whether assistant turns should replay reasoning_content
// across tool-call / multi-turn requests (DeepSeek, Qwen, Kimi, Z.ai — NOT native OpenAI).
func needsReasoningContentReplay(provider, model string) bool {
	prov := strings.ToLower(strings.TrimSpace(provider))
	low := strings.ToLower(strings.TrimSpace(model))
	if prov == "openai" {
		return false
	}
	if prov == "deepseek" || prov == "qwen" || prov == "kimi" || prov == "zai" {
		return true
	}
	return strings.Contains(low, "deepseek") ||
		strings.Contains(low, "kimi") ||
		strings.Contains(low, "glm-5") ||
		strings.Contains(low, "qwen3") ||
		strings.Contains(low, "qwen4") ||
		strings.Contains(low, "qwq")
}

func usesMaxCompletionTokens(provider, model string) bool {
	low := strings.ToLower(strings.TrimSpace(model))
	if provider == "openrouter" || provider == "llamacpp" || provider == "lmstudio" {
		return false
	}
	isNewOpenAIModel := strings.HasPrefix(low, "o1") ||
		strings.HasPrefix(low, "o3") ||
		strings.HasPrefix(low, "o4") ||
		strings.HasPrefix(low, "gpt-5") ||
		strings.HasPrefix(low, "gpt-6")
	return isNewOpenAIModel && (provider == "openai" || !strings.Contains(low, "/"))
}

func prepareOpenAIMessages(opts ChatOptions) []map[string]any {
	var prepared []map[string]any
	noNativeTools := len(opts.Tools) == 0
	replayReasoning := needsReasoningContentReplay(opts.Provider, opts.Model)
	isOpenRouter := opts.Provider == "openrouter"
	effort := NormalizeEffort(opts.ReasoningEffort)
	thinkingActive := effort != "none" && SupportsReasoningEffort(opts.Model, opts.Provider)

	if opts.SystemPrompt != "" {
		prepared = append(prepared, map[string]any{
			"role":    "system",
			"content": opts.SystemPrompt,
		})
	}

	for _, msg := range opts.Messages {
		switch msg.Role {
		case "assistant":
			content := msg.Content
			if noNativeTools && strings.TrimSpace(content) == "" && len(msg.ToolCalls) > 0 {
				var parts []string
				for _, tc := range msg.ToolCalls {
					b, _ := json.Marshal(map[string]any{
						"name":      tc.Name,
						"arguments": tc.Arguments,
					})
					parts = append(parts, "<tool_call>"+string(b)+"</tool_call>")
				}
				content = strings.Join(parts, "\n")
			}
			entry := map[string]any{
				"role":    "assistant",
				"content": content,
			}
			if !noNativeTools {
				// Replay reasoning_content for DeepSeek, Qwen, Kimi, and Z.ai (never for native OpenAI).
				if replayReasoning && (len(msg.ToolCalls) > 0 || (thinkingActive && (opts.Provider == "deepseek" || opts.Provider == "zai"))) {
					if msg.Thinking != "" {
						entry["reasoning_content"] = msg.Thinking
					} else if thinkingActive || len(msg.ToolCalls) > 0 {
						entry["reasoning_content"] = "Analyzing context and invoking tool."
					}
				}
				// Replay OpenRouter reasoning_details verbatim across turns when captured.
				if isOpenRouter && len(msg.ReasoningDetails) > 0 {
					entry["reasoning_details"] = msg.ReasoningDetails
				}
				if len(msg.ToolCalls) > 0 {
					var tcs []map[string]any
					for _, tc := range msg.ToolCalls {
						args := tc.Arguments
						if args == nil {
							args = map[string]any{}
						}
						argBytes, _ := json.Marshal(args)
						tcs = append(tcs, map[string]any{
							"id":   tc.ID,
							"type": "function",
							"function": map[string]any{
								"name":      tc.Name,
								"arguments": string(argBytes),
							},
						})
					}
					entry["tool_calls"] = tcs
				}
			}
			prepared = append(prepared, entry)

		case "tool":
			if noNativeTools {
				toolLabel := msg.ToolName
				if toolLabel == "" {
					toolLabel = "tool"
				}
				prepared = append(prepared, map[string]any{
					"role":    "user",
					"content": fmt.Sprintf("[Tool Result: %s]\n%s\n\nUse the tool result above to answer the user directly. If you need details from a specific URL listed above, invoke <tool_call>{\"name\": \"read_url\", \"arguments\": {\"url\": \"...\"}}</tool_call>.", toolLabel, msg.Content),
				})
			} else {
				prepared = append(prepared, map[string]any{
					"role":         "tool",
					"tool_call_id": msg.ToolCallID,
					"content":      msg.Content,
				})
			}

		default: // "user"
			if len(msg.Images) > 0 {
				var parts []map[string]any
				if msg.Content != "" {
					parts = append(parts, map[string]any{
						"type": "text",
						"text": msg.Content,
					})
				}
				for _, img := range msg.Images {
					mime := img.MimeType
					if mime == "" {
						mime = "image/png"
					}
					parts = append(parts, map[string]any{
						"type": "image_url",
						"image_url": map[string]any{
							"url": fmt.Sprintf("data:%s;base64,%s", mime, img.Data),
						},
					})
				}
				prepared = append(prepared, map[string]any{
					"role":    "user",
					"content": parts,
				})
			} else {
				prepared = append(prepared, map[string]any{
					"role":    "user",
					"content": msg.Content,
				})
			}
		}
	}

	return prepared
}

func prepareOpenAITools(tools []map[string]any) []any {
	var prepared []any
	for _, tool := range tools {
		if fn, hasFn := tool["function"]; hasFn {
			prepared = append(prepared, map[string]any{
				"type":     "function",
				"function": fn,
			})
		} else {
			name, _ := tool["name"].(string)
			desc, _ := tool["description"].(string)
			params := tool["parameters"]
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			prepared = append(prepared, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        name,
					"description": desc,
					"parameters":  params,
				},
			})
		}
	}
	return prepared
}

func regionalFallbackEndpoints(provider, activeEndpoint string) []string {
	switch provider {
	case "kimi":
		if strings.Contains(activeEndpoint, "api.moonshot.ai") {
			return []string{"https://api.moonshot.cn/v1/chat/completions"}
		}
		if strings.Contains(activeEndpoint, "api.moonshot.cn") {
			return []string{"https://api.moonshot.ai/v1/chat/completions"}
		}
	case "qwen":
		if strings.Contains(activeEndpoint, "dashscope-intl.aliyuncs.com") {
			return []string{
				"https://dashscope-us.aliyuncs.com/compatible-mode/v1/chat/completions",
				"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
			}
		}
		if strings.Contains(activeEndpoint, "dashscope-us.aliyuncs.com") {
			return []string{
				"https://dashscope-intl.aliyuncs.com/compatible-mode/v1/chat/completions",
				"https://dashscope.aliyuncs.com/compatible-mode/v1/chat/completions",
			}
		}
		if strings.Contains(activeEndpoint, "dashscope.aliyuncs.com") {
			return []string{
				"https://dashscope-intl.aliyuncs.com/compatible-mode/v1/chat/completions",
				"https://dashscope-us.aliyuncs.com/compatible-mode/v1/chat/completions",
			}
		}
	case "zai":
		if strings.Contains(activeEndpoint, "api.z.ai") {
			return []string{"https://open.bigmodel.cn/api/paas/v4/chat/completions"}
		}
		if strings.Contains(activeEndpoint, "open.bigmodel.cn") {
			return []string{"https://api.z.ai/api/paas/v4/chat/completions"}
		}
	}
	return nil
}

func applyReasoningFields(p map[string]any, opts ChatOptions, effortOverride string) {
	effort := ResolveProviderEffort(effortOverride, opts.Model, opts.Provider)
	lowModel := strings.ToLower(opts.Model)

	switch opts.Provider {
	case "llamacpp", "lmstudio":
		p["chat_template_kwargs"] = map[string]any{
			"enable_thinking": effort != "none",
		}
		return

	case "openrouter":
		if effort == "auto" {
			return
		}
		p["reasoning"] = map[string]any{
			"effort": effort,
		}
		return

	case "qwen":
		if effort == "none" {
			p["enable_thinking"] = false
			return
		}
		p["enable_thinking"] = true
		if strings.Contains(lowModel, "qwen4") {
			if effort != "auto" {
				p["reasoning_effort"] = effort
			}
			return
		}
		switch effort {
		case "minimal", "low":
			p["thinking_budget"] = 2048
		case "medium":
			p["thinking_budget"] = 8192
		case "high", "auto":
			p["thinking_budget"] = 16384
		case "xhigh":
			p["thinking_budget"] = 24576
		case "max":
			p["thinking_budget"] = 32768
		}
		return

	case "zai":
		// GLM-5.3 / GLM-5.4 force reasoning always-on (thinking: disabled returns HTTP 400).
		if effort == "none" && !strings.Contains(lowModel, "glm-5.3") && !strings.Contains(lowModel, "glm-5.4") {
			p["thinking"] = map[string]any{"type": "disabled"}
			return
		}
		p["thinking"] = map[string]any{"type": "enabled"}
		if effort != "auto" && effort != "none" {
			p["reasoning_effort"] = effort
		}
		return

	case "deepseek":
		if effort == "none" {
			p["thinking"] = map[string]any{"type": "disabled"}
			return
		}
		p["thinking"] = map[string]any{"type": "enabled"}
		if effort != "auto" {
			p["reasoning_effort"] = effort
		}
		return

	default:
		if effort != "none" && effort != "auto" {
			p["reasoning_effort"] = effort
		}
	}
}

func streamOpenAICompat(ctx context.Context, opts ChatOptions, cb StreamCallbacks) (*ChatResult, error) {
	baseURL := getOpenAIBaseURL(opts, opts.Provider)
	apiKey := getOpenAIAPIKey(opts, opts.Provider)
	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"

	preparedMessages := prepareOpenAIMessages(opts)
	preparedTools := prepareOpenAITools(opts.Tools)

	basePayload := map[string]any{
		"model":    opts.Model,
		"messages": preparedMessages,
		"stream":   true,
	}
	if len(preparedTools) > 0 {
		basePayload["tools"] = preparedTools
	}
	if tc := strings.TrimSpace(opts.ToolChoice); tc != "" {
		switch strings.ToLower(tc) {
		case "none", "auto", "required":
			basePayload["tool_choice"] = strings.ToLower(tc)
		default:
			basePayload["tool_choice"] = map[string]any{
				"type": "function",
				"function": map[string]any{
					"name": tc,
				},
			}
		}
	}

	if opts.Provider == "llamacpp" {
		basePayload["cache_prompt"] = true
		basePayload["stop"] = []string{"\nuser\n", "\nmodel\n", "\nsystem\n", "⸢/TURN⸥", "⸢TURN⸥", "<end_of_turn>"}
		basePayload["temperature"] = 0.2
	} else if opts.Provider == "lmstudio" {
		basePayload["temperature"] = 0.2
	}

	if opts.PromptCacheKey != "" {
		switch opts.Provider {
		case "openai", "mistral", "xai":
			basePayload["prompt_cache_key"] = opts.PromptCacheKey
		}
	}

	if opts.MaxTokens > 0 {
		if usesMaxCompletionTokens(opts.Provider, opts.Model) {
			basePayload["max_completion_tokens"] = opts.MaxTokens
		} else {
			basePayload["max_tokens"] = opts.MaxTokens
		}
	}

	supportsEffort := SupportsReasoningEffort(opts.Model, opts.Provider)
	effortOpt := opts.ReasoningEffort

	buildPayload := func(includeUsage bool, effortOverride string) ([]byte, error) {
		p := make(map[string]any, len(basePayload)+4)
		for k, v := range basePayload {
			p[k] = v
		}
		if includeUsage {
			p["stream_options"] = map[string]any{
				"include_usage": true,
			}
		}
		if supportsEffort || opts.Provider == "llamacpp" || opts.Provider == "lmstudio" {
			applyReasoningFields(p, opts, effortOverride)
		}
		return json.Marshal(p)
	}

	doReq := func(ep string, includeUsage bool, effortOverride string) (*http.Response, error) {
		bodyBytes, err := buildPayload(includeUsage, effortOverride)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal openai payload: %w", err)
		}
		r, reqErr := http.NewRequestWithContext(ctx, "POST", ep, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return nil, fmt.Errorf("failed to create openai request: %w", reqErr)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("User-Agent", "Unjess-Daemon/1.0")
		if apiKey != "" {
			r.Header.Set("Authorization", "Bearer "+apiKey)
		}
		if opts.Provider == "xai" && opts.PromptCacheKey != "" {
			r.Header.Set("x-grok-conv-id", opts.PromptCacheKey)
		}
		if opts.Provider == "openrouter" {
			referer := strings.TrimSpace(opts.OpenAIReferer)
			if referer == "" {
				referer = "https://unjess.dev"
			}
			title := strings.TrimSpace(opts.OpenAITitle)
			if title == "" {
				title = "Unjess"
			}
			r.Header.Set("HTTP-Referer", referer)
			r.Header.Set("X-OpenRouter-Title", title)
		}
		return http.DefaultClient.Do(r)
	}

	includeUsage := true
	activeEndpoint := endpoint
	resp, err := doReq(activeEndpoint, includeUsage, effortOpt)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to %s at %s: %w", opts.Provider, activeEndpoint, err)
	}

	// Automatic regional endpoint fallback for Kimi, Qwen (intl/us/cn), and Z.ai on 401
	if resp.StatusCode == http.StatusUnauthorized {
		for _, altEndpoint := range regionalFallbackEndpoints(opts.Provider, activeEndpoint) {
			altResp, altErr := doReq(altEndpoint, includeUsage, effortOpt)
			if altErr != nil {
				continue
			}
			if altResp.StatusCode == http.StatusOK || altResp.StatusCode == http.StatusBadRequest {
				_ = resp.Body.Close()
				resp = altResp
				activeEndpoint = altEndpoint
				break
			}
			_ = altResp.Body.Close()
		}
	}

	// Narrow, explicit optional-field adjustments ONLY — never silently strip tools or reasoning_effort.
	if resp.StatusCode == http.StatusBadRequest {
		errBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		errText := string(errBytes)
		errLower := strings.ToLower(errText)

		retried := false
		if includeUsage && (strings.Contains(errLower, "stream_options") || strings.Contains(errLower, "include_usage")) {
			includeUsage = false
			resp, err = doReq(activeEndpoint, includeUsage, effortOpt)
			if err != nil {
				return nil, fmt.Errorf("cannot connect to %s at %s: %w", opts.Provider, activeEndpoint, err)
			}
			retried = true
		} else if supportsEffort && ResolveProviderEffort(effortOpt, opts.Model, opts.Provider) == "max" &&
			strings.Contains(errLower, "reasoning_effort") && strings.Contains(errLower, "max") {
			effortOpt = "xhigh"
			resp, err = doReq(activeEndpoint, includeUsage, effortOpt)
			if err != nil {
				return nil, fmt.Errorf("cannot connect to %s at %s: %w", opts.Provider, activeEndpoint, err)
			}
			retried = true
		}
		if !retried {
			return nil, &APIError{
				Provider:   opts.Provider,
				Model:      opts.Model,
				StatusCode: http.StatusBadRequest,
				Body:       errText,
			}
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBytes, _ := io.ReadAll(resp.Body)
		return nil, &APIError{
			Provider:   opts.Provider,
			Model:      opts.Model,
			StatusCode: resp.StatusCode,
			Body:       string(errBytes),
		}
	}

	parser := NewThinkStreamParser(cb)
	result := &ChatResult{}

	type toolCallDeltaBuilder struct {
		id   string
		name string
		args strings.Builder
	}
	toolCallsByIndex := make(map[int]*toolCallDeltaBuilder)
	var reasoningDetails []json.RawMessage

	type openAIStreamChunk struct {
		Choices []struct {
			Index int `json:"index"`
			Delta struct {
				Role             string            `json:"role"`
				Content          string            `json:"content"`
				ReasoningContent string            `json:"reasoning_content"`
				Reasoning        string            `json:"reasoning"`
				ReasoningDetails []json.RawMessage `json:"reasoning_details"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens             int `json:"prompt_tokens"`
			CompletionTokens         int `json:"completion_tokens"`
			PromptCacheHitTokens     int `json:"prompt_cache_hit_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			PromptTokensDetails      *struct {
				CachedTokens     int `json:"cached_tokens"`
				CacheWriteTokens int `json:"cache_write_tokens"`
			} `json:"prompt_tokens_details"`
			CompletionTokensDetails *struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
		Error *struct {
			Code    any    `json:"code"`
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}

	scanner := bufio.NewScanner(resp.Body)
	buf := make([]byte, 1024*1024)
	scanner.Buffer(buf, 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "[DONE]" {
			break
		}

		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
			continue
		}

		if chunk.Error != nil && chunk.Error.Message != "" {
			return nil, fmt.Errorf("%s stream error (%v): %s", opts.Provider, chunk.Error.Code, chunk.Error.Message)
		}

		if chunk.Usage != nil {
			result.InputTokens = chunk.Usage.PromptTokens
			result.OutputTokens = chunk.Usage.CompletionTokens
			cachedRead := 0
			if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptTokensDetails.CachedTokens > 0 {
				cachedRead = chunk.Usage.PromptTokensDetails.CachedTokens
			} else if chunk.Usage.PromptCacheHitTokens > 0 {
				cachedRead = chunk.Usage.PromptCacheHitTokens
			} else if chunk.Usage.CacheReadInputTokens > 0 {
				cachedRead = chunk.Usage.CacheReadInputTokens
			}
			if cachedRead > 0 {
				result.CacheReadTokens = cachedRead
			}
			if chunk.Usage.CacheCreationInputTokens > 0 {
				result.CacheWriteTokens = chunk.Usage.CacheCreationInputTokens
			} else if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptTokensDetails.CacheWriteTokens > 0 {
				result.CacheWriteTokens = chunk.Usage.PromptTokensDetails.CacheWriteTokens
			}
			if chunk.Usage.CompletionTokensDetails != nil && chunk.Usage.CompletionTokensDetails.ReasoningTokens > 0 {
				result.ReasoningTokens = chunk.Usage.CompletionTokensDetails.ReasoningTokens
			}
		}

		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				result.StopReason = choice.FinishReason
			}
			delta := choice.Delta

			if len(delta.ReasoningDetails) > 0 {
				reasoningDetails = append(reasoningDetails, delta.ReasoningDetails...)
			}

			reasoning := delta.ReasoningContent
			if reasoning == "" {
				reasoning = delta.Reasoning
			}
			if reasoning != "" {
				parser.FeedThinking(reasoning)
			}

			if delta.Content != "" {
				parser.FeedContent(delta.Content)
			}

			for _, tcDelta := range delta.ToolCalls {
				idx := tcDelta.Index
				b, exists := toolCallsByIndex[idx]
				if !exists {
					b = &toolCallDeltaBuilder{}
					toolCallsByIndex[idx] = b
				}
				if tcDelta.ID != "" {
					b.id = tcDelta.ID
				}
				if tcDelta.Function.Name != "" {
					b.name = tcDelta.Function.Name
					if cb.OnToolStream != nil {
						cb.OnToolStream(b.name, b.args.Len(), "")
					}
				}
				if tcDelta.Function.Arguments != "" {
					b.args.WriteString(tcDelta.Function.Arguments)
					if cb.OnToolStream != nil {
						raw := b.args.String()
						preview := raw
						if len(preview) > 600 {
							preview = preview[:240] + "\n...\n" + preview[len(preview)-320:]
						}
						cb.OnToolStream(b.name, len(raw), preview)
					}
				}
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return nil, fmt.Errorf("error reading %s stream: %w", opts.Provider, err)
	}

	if len(reasoningDetails) > 0 {
		if b, err := json.Marshal(reasoningDetails); err == nil {
			result.ReasoningDetails = json.RawMessage(b)
		}
	}

	if len(toolCallsByIndex) > 0 {
		var indices []int
		for idx := range toolCallsByIndex {
			indices = append(indices, idx)
		}
		sort.Ints(indices)

		for _, idx := range indices {
			b := toolCallsByIndex[idx]
			tcID := b.id
			if tcID == "" {
				tcID = fmt.Sprintf("call_%d_%d", time.Now().UnixNano()%1000000, idx+1)
			}

			args := make(map[string]any)
			rawArgs := strings.TrimSpace(b.args.String())
			if rawArgs != "" {
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					args = map[string]any{"_raw": rawArgs}
				}
			}

			result.ToolCalls = append(result.ToolCalls, ToolCall{
				ID:        tcID,
				Name:      b.name,
				Arguments: args,
			})
		}
	}

	content, thinking := parser.Result()
	result.Content = content
	result.Thinking = thinking

	return result, nil
}
