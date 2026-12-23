package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	contextExceededRegex = regexp.MustCompile(`(?:n_prompt_tokens["']?\s*:\s*(\d+)|request\s*\((\d+)\s*tokens\)\s*exceeds)`)
	ollamaNumCtxParamRe  = regexp.MustCompile(`(?m)^\s*PARAMETER\s+num_ctx\s+(\d+)\s*$`)

	ollamaShowCacheMu sync.RWMutex
	ollamaShowCache   = make(map[string]ollamaShowCacheEntry)
)

const (
	ollamaShowCacheTTL         = 5 * time.Minute
	ollamaShowNegativeCacheTTL = 60 * time.Second
	defaultOllamaKeepAlive     = "15m"
)

// OllamaModelShow holds metadata discovered from POST /api/show.
type OllamaModelShow struct {
	ContextLength   int       `json:"context_length,omitempty"`
	DefaultNumCtx   int       `json:"default_num_ctx,omitempty"`
	ThinkingValues  []string  `json:"thinking_values,omitempty"`
	ThinkingBool    bool      `json:"thinking_bool,omitempty"`
	ThinkingDefault string    `json:"thinking_default,omitempty"`
	Capabilities    []string  `json:"capabilities,omitempty"`
	FetchedAt       time.Time `json:"fetched_at"`
}

type ollamaShowCacheEntry struct {
	info      *OllamaModelShow
	expiresAt time.Time
}

func extractExceededContextTokens(errText string) int {
	matches := contextExceededRegex.FindStringSubmatch(errText)
	if len(matches) > 1 {
		for i := 1; i < len(matches); i++ {
			if matches[i] != "" {
				if n, err := strconv.Atoi(matches[i]); err == nil && n > 0 {
					return n
				}
			}
		}
	}
	return 0
}

// FetchModelShow performs a cached POST /api/show lookup for context_length and thinking.values.
func FetchModelShow(ctx context.Context, baseURL, apiKey, model string) (*OllamaModelShow, error) {
	normBase := normalizeOllamaBaseURL(baseURL)
	if normBase == "" || strings.TrimSpace(model) == "" {
		return nil, nil
	}
	cacheKey := normBase + "::" + strings.TrimSpace(model)

	now := time.Now()
	ollamaShowCacheMu.RLock()
	if entry, ok := ollamaShowCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		ollamaShowCacheMu.RUnlock()
		return entry.info, nil
	}
	ollamaShowCacheMu.RUnlock()

	reqBody, err := json.Marshal(map[string]any{"model": model})
	if err != nil {
		return nil, err
	}
	showCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(showCtx, "POST", normBase+"/api/show", bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Unjess-Daemon/1.0")
	if apiKey != "" && apiKey != "ollama" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		ollamaShowCacheMu.Lock()
		ollamaShowCache[cacheKey] = ollamaShowCacheEntry{info: nil, expiresAt: now.Add(ollamaShowNegativeCacheTTL)}
		ollamaShowCacheMu.Unlock()
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		ollamaShowCacheMu.Lock()
		ollamaShowCache[cacheKey] = ollamaShowCacheEntry{info: nil, expiresAt: now.Add(ollamaShowNegativeCacheTTL)}
		ollamaShowCacheMu.Unlock()
		return nil, fmt.Errorf("ollama /api/show returned %d", resp.StatusCode)
	}

	var raw struct {
		ModelInfo    map[string]any `json:"model_info"`
		Parameters   string         `json:"parameters"`
		Capabilities []string       `json:"capabilities"`
		Thinking     *struct {
			Values  []any  `json:"values"`
			Default string `json:"default"`
		} `json:"thinking"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}

	info := &OllamaModelShow{
		Capabilities: raw.Capabilities,
		FetchedAt:    now,
	}

	for k, v := range raw.ModelInfo {
		if strings.HasSuffix(strings.ToLower(k), ".context_length") {
			if f, ok := v.(float64); ok && int(f) > info.ContextLength {
				info.ContextLength = int(f)
			}
		}
	}
	if m := ollamaNumCtxParamRe.FindStringSubmatch(raw.Parameters); len(m) == 2 {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil && n > 0 {
			info.DefaultNumCtx = n
		}
	}
	if raw.Thinking != nil {
		info.ThinkingDefault = strings.ToLower(strings.TrimSpace(raw.Thinking.Default))
		hasBool := false
		for _, val := range raw.Thinking.Values {
			switch tv := val.(type) {
			case string:
				s := strings.ToLower(strings.TrimSpace(tv))
				if s != "" {
					info.ThinkingValues = append(info.ThinkingValues, s)
				}
			case bool:
				hasBool = true
			}
		}
		if hasBool && len(info.ThinkingValues) == 0 {
			info.ThinkingBool = true
		}
	}

	ollamaShowCacheMu.Lock()
	ollamaShowCache[cacheKey] = ollamaShowCacheEntry{info: info, expiresAt: now.Add(ollamaShowCacheTTL)}
	ollamaShowCacheMu.Unlock()
	return info, nil
}

// resolveOllamaThinkValue maps a canonical effort tier to Ollama's "think" JSON value
// (bool or model-advertised string tier), respecting /api/show thinking.values when known.
// Returns (value, shouldSet).
func resolveOllamaThinkValue(effort string, show *OllamaModelShow) (any, bool) {
	norm := NormalizeEffort(effort)
	if norm == "auto" {
		return nil, false
	}
	if norm == "none" {
		return false, true
	}

	if show != nil && show.ThinkingBool && len(show.ThinkingValues) == 0 {
		return true, true
	}

	// Preserve "medium" — do NOT flatten to "high"!
	candidate := norm
	switch candidate {
	case "minimal":
		candidate = "low"
	case "xhigh":
		candidate = "max"
	}

	if show == nil || len(show.ThinkingValues) == 0 {
		return candidate, true
	}

	has := func(t string) bool {
		for _, v := range show.ThinkingValues {
			if v == t {
				return true
			}
		}
		return false
	}
	if has(candidate) {
		return candidate, true
	}
	fallbacks := map[string][]string{
		"max":    {"xhigh", "high", "medium", "low"},
		"high":   {"medium", "max", "low"},
		"medium": {"high", "low"},
		"low":    {"medium", "high"},
	}
	for _, fb := range fallbacks[candidate] {
		if has(fb) {
			return fb, true
		}
	}
	return true, true
}

func prepareOllamaMessages(opts ChatOptions) []map[string]any {
	var prepared []map[string]any

	if opts.SystemPrompt != "" {
		prepared = append(prepared, map[string]any{
			"role":    "system",
			"content": opts.SystemPrompt,
		})
	}

	for _, msg := range opts.Messages {
		entry := map[string]any{
			"role":    msg.Role,
			"content": msg.Content,
		}

		if msg.Role == "assistant" && msg.Thinking != "" {
			entry["thinking"] = msg.Thinking
		}

		if msg.Role == "tool" {
			if msg.ToolName != "" {
				entry["tool_name"] = msg.ToolName
			}
			if msg.ToolCallID != "" {
				entry["tool_call_id"] = msg.ToolCallID
			}
		}

		if len(msg.Images) > 0 {
			var images []string
			for _, img := range msg.Images {
				if img.Data != "" {
					images = append(images, img.Data)
				}
			}
			if len(images) > 0 {
				entry["images"] = images
			}
		}

		if len(msg.ToolCalls) > 0 {
			var tcs []map[string]any
			for _, tc := range msg.ToolCalls {
				tcs = append(tcs, map[string]any{
					"id":   tc.ID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": tc.Arguments,
					},
				})
			}
			entry["tool_calls"] = tcs
		}

		prepared = append(prepared, entry)
	}

	return prepared
}

func prepareOllamaTools(tools []map[string]any) []any {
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

func normalizeOllamaBaseURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u != "" && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "https://" + u
	}
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, "/api/chat")
	u = strings.TrimSuffix(u, "/v1")
	u = strings.TrimSuffix(u, "/api")
	return u
}

func isLoopbackOllamaURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return strings.Contains(low, "localhost") || strings.Contains(low, "127.0.0.1") || strings.Contains(low, "[::1]")
}

func streamOllama(ctx context.Context, opts ChatOptions, cb StreamCallbacks) (*ChatResult, error) {
	baseURL := opts.OllamaBaseURL
	var apiKey string

	if opts.Provider == "ollama-api" {
		apiKey = getAPIKey(opts, "ollama-api", "OLLAMA_API_KEY")
		baseURL = opts.OllamaAPIBaseURL
		if baseURL == "" {
			baseURL = getBaseURL(opts, "ollama-api", "https://ollama.com")
		}
		if strings.TrimSpace(apiKey) == "" || apiKey == "ollama" {
			localCandidate := opts.OllamaBaseURL
			if localCandidate == "" {
				localCandidate = getBaseURL(opts, "ollama", "http://localhost:11434")
			}
			if strings.Contains(strings.ToLower(baseURL), "ollama.com") {
				baseURL = localCandidate
				apiKey = ""
			}
		}
	} else {
		if baseURL == "" {
			baseURL = getBaseURL(opts, "ollama", "http://localhost:11434")
		}
		if !isLoopbackOllamaURL(baseURL) {
			apiKey = getAPIKey(opts, "ollama", "OLLAMA_API_KEY")
		}
	}

	baseURL = normalizeOllamaBaseURL(baseURL)
	chatEndpoint := baseURL + "/api/chat"

	preparedMessages := prepareOllamaMessages(opts)
	preparedTools := prepareOllamaTools(opts.Tools)

	isCloudModel := opts.Provider == "ollama-api" || strings.HasSuffix(strings.ToLower(strings.TrimSpace(opts.Model)), ":cloud")

	// Best-effort cached /api/show lookup for real context_length and thinking.values.
	var showInfo *OllamaModelShow
	if info, err := FetchModelShow(ctx, baseURL, apiKey, opts.Model); err == nil {
		showInfo = info
	}

	// Respect discovered context_length (e.g. deepseek-v4.1-flash:1214 or large-context local models)
	// instead of blindly clamping to 65536.
	ctxCap := 65536
	if showInfo != nil && showInfo.ContextLength > 0 {
		ctxCap = showInfo.ContextLength
	}
	numCtx := computeOllamaNumCtxWithCap(opts, ctxCap)

	buildPayload := func(currentCtx int) map[string]any {
		optionsMap := map[string]any{}
		if isCloudModel {
			if opts.ContextWindowOverride > 0 {
				optionsMap["num_ctx"] = opts.ContextWindowOverride
			}
		} else {
			optionsMap["num_ctx"] = currentCtx
		}
		if opts.MaxTokens > 0 {
			optionsMap["num_predict"] = opts.MaxTokens
		}

		payload := map[string]any{
			"model":    opts.Model,
			"messages": preparedMessages,
			"stream":   true,
		}
		if thinkVal, ok := resolveOllamaThinkValue(opts.ReasoningEffort, showInfo); ok {
			payload["think"] = thinkVal
		}
		if keepAlive := strings.TrimSpace(opts.KeepAlive); keepAlive != "" {
			payload["keep_alive"] = keepAlive
		} else if !isCloudModel {
			payload["keep_alive"] = defaultOllamaKeepAlive
		}
		if len(optionsMap) > 0 {
			payload["options"] = optionsMap
		}
		if len(preparedTools) > 0 {
			payload["tools"] = preparedTools
		}
		return payload
	}

	sendReq := func(currentCtx int) (*http.Response, []byte, error) {
		bodyBytes, err := json.Marshal(buildPayload(currentCtx))
		if err != nil {
			return nil, nil, fmt.Errorf("failed to marshal ollama payload: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, "POST", chatEndpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create ollama request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Unjess-Daemon/1.0")
		if apiKey != "" && apiKey != "ollama" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if opts.Provider != "ollama-api" && strings.HasSuffix(strings.ToLower(strings.TrimSpace(opts.Model)), ":cloud") {
				cloudKey := getAPIKey(opts, "ollama-api", "OLLAMA_API_KEY")
				if cloudKey != "" && cloudKey != "ollama" {
					cloudBase := opts.OllamaAPIBaseURL
					if cloudBase == "" {
						cloudBase = getBaseURL(opts, "ollama-api", "https://ollama.com")
					}
					cloudBase = normalizeOllamaBaseURL(cloudBase)
					if cloudBase != "" && cloudBase != baseURL {
						if cloudReq, rErr := http.NewRequestWithContext(ctx, "POST", cloudBase+"/api/chat", bytes.NewReader(bodyBytes)); rErr == nil {
							cloudReq.Header.Set("Content-Type", "application/json")
							cloudReq.Header.Set("User-Agent", "Unjess-Daemon/1.0")
							cloudReq.Header.Set("Authorization", "Bearer "+cloudKey)
							if cloudResp, cErr := http.DefaultClient.Do(cloudReq); cErr == nil {
								baseURL = cloudBase
								chatEndpoint = cloudBase + "/api/chat"
								apiKey = cloudKey
								if cloudResp.StatusCode != http.StatusOK {
									errBytes, _ := io.ReadAll(cloudResp.Body)
									_ = cloudResp.Body.Close()
									return cloudResp, errBytes, nil
								}
								return cloudResp, nil, nil
							}
						}
					}
				}
			}
			return nil, nil, fmt.Errorf("cannot connect to Ollama at %s: %w", baseURL, err)
		}
		if resp.StatusCode != http.StatusOK {
			errBytes, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized && strings.Contains(strings.ToLower(baseURL), "ollama.com") {
				localBase := opts.OllamaBaseURL
				if localBase == "" {
					localBase = getBaseURL(opts, "ollama", "http://localhost:11434")
				}
				localBase = normalizeOllamaBaseURL(localBase)
				if localBase != "" && localBase != baseURL {
					if localReq, lErr := http.NewRequestWithContext(ctx, "POST", localBase+"/api/chat", bytes.NewReader(bodyBytes)); lErr == nil {
						localReq.Header.Set("Content-Type", "application/json")
						localReq.Header.Set("User-Agent", "Unjess-Daemon/1.0")
						if localResp, doErr := http.DefaultClient.Do(localReq); doErr == nil {
							if localResp.StatusCode == http.StatusOK {
								baseURL = localBase
								chatEndpoint = localBase + "/api/chat"
								apiKey = ""
								return localResp, nil, nil
							}
							_ = localResp.Body.Close()
						}
					}
				}
			}
			return resp, errBytes, nil
		}
		return resp, nil, nil
	}

	resp, bodyBytes, err := sendReq(numCtx)
	if err != nil {
		return nil, err
	}

	// Auto-fallback when model does not support vision/multimodal image input
	if resp != nil && resp.StatusCode == http.StatusBadRequest {
		errText := string(bodyBytes)
		lowerErr := strings.ToLower(errText)
		if strings.Contains(lowerErr, "image") || strings.Contains(lowerErr, "vision") || strings.Contains(lowerErr, "multimodal") {
			hasImages := false
			for i := range preparedMessages {
				if _, ok := preparedMessages[i]["images"]; ok {
					delete(preparedMessages[i], "images")
					hasImages = true
					if c, ok := preparedMessages[i]["content"].(string); ok {
						preparedMessages[i]["content"] = c + "\n[Note: Active model does not support raw image input; rely on the structured DOM/text output above.]"
					} else {
						preparedMessages[i]["content"] = "[Note: Active model does not support raw image input; rely on the structured DOM/text output above.]"
					}
				}
			}
			if hasImages {
				resp, bodyBytes, err = sendReq(numCtx)
				if err != nil {
					return nil, err
				}
			}
		}
	}

	// Auto-recovery if request exceeds Ollama context size
	if resp != nil && resp.StatusCode == http.StatusBadRequest {
		errText := string(bodyBytes)
		if strings.Contains(errText, "exceed_context_size_error") ||
			strings.Contains(errText, "exceeds the available context size") ||
			strings.Contains(errText, "exceeds available context size") {
			nPrompt := extractExceededContextTokens(errText)
			newCtx := numCtx * 2
			if nPrompt > 0 {
				newCtx = nPrompt + 4096
			}
			newCtx = nextPowerOf2(newCtx)
			if newCtx < 16384 {
				newCtx = 16384
			}
			if newCtx > ctxCap {
				newCtx = ctxCap
			}

			resp, bodyBytes, err = sendReq(newCtx)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, &APIError{
				Provider:   opts.Provider,
				Model:      opts.Model,
				StatusCode: resp.StatusCode,
				Body:       errText,
			}
		}
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{
			Provider:   opts.Provider,
			Model:      opts.Model,
			StatusCode: resp.StatusCode,
			Body:       string(bodyBytes),
		}
	}
	defer resp.Body.Close()

	parser := NewThinkStreamParser(cb)
	result := &ChatResult{}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	type ollamaToolCallRaw struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"function"`
	}

	type ollamaChunk struct {
		Model      string `json:"model"`
		CreatedAt  string `json:"created_at"`
		Done       bool   `json:"done"`
		DoneReason string `json:"done_reason"`
		Message    struct {
			Role      string              `json:"role"`
			Content   string              `json:"content"`
			Thinking  string              `json:"thinking"`
			ToolCalls []ollamaToolCallRaw `json:"tool_calls"`
		} `json:"message"`
		PromptEvalCount       int   `json:"prompt_eval_count"`
		PromptEvalCachedCount int   `json:"prompt_eval_cached_count"`
		PromptEvalDuration    int64 `json:"prompt_eval_duration"`
		EvalCount             int   `json:"eval_count"`
		EvalDuration          int64 `json:"eval_duration"`
	}

	callSeq := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var chunk ollamaChunk
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			continue
		}

		if chunk.Message.Thinking != "" {
			parser.FeedThinking(chunk.Message.Thinking)
		}
		if chunk.Message.Content != "" {
			parser.FeedContent(chunk.Message.Content)
		}

		if len(chunk.Message.ToolCalls) > 0 {
			for _, tcRaw := range chunk.Message.ToolCalls {
				args := make(map[string]any)
				rawArgs := bytes.TrimSpace(tcRaw.Function.Arguments)
				if len(rawArgs) > 0 {
					if err := json.Unmarshal(rawArgs, &args); err != nil {
						var strArgs string
						if errStr := json.Unmarshal(rawArgs, &strArgs); errStr == nil {
							if errMap := json.Unmarshal([]byte(strArgs), &args); errMap != nil {
								args = map[string]any{"_raw": strArgs}
							}
						} else {
							args = map[string]any{"_raw": string(rawArgs)}
						}
					}
				}

				tcID := tcRaw.ID
				if tcID == "" {
					callSeq++
					tcID = fmt.Sprintf("call_%d_%d", time.Now().UnixNano()%1000000, callSeq)
				}

				result.ToolCalls = append(result.ToolCalls, ToolCall{
					ID:        tcID,
					Name:      tcRaw.Function.Name,
					Arguments: args,
				})
			}
		}

		if chunk.Done {
			result.InputTokens = chunk.PromptEvalCount
			result.OutputTokens = chunk.EvalCount
			if chunk.PromptEvalCachedCount > 0 {
				result.CacheReadTokens = chunk.PromptEvalCachedCount
			}
			result.PromptEvalDurationNs = chunk.PromptEvalDuration
			result.EvalDurationNs = chunk.EvalDuration
			if chunk.DoneReason != "" {
				result.StopReason = chunk.DoneReason
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return nil, fmt.Errorf("error reading ollama stream: %w", err)
	}

	content, thinking := parser.Result()
	result.Content = content
	result.Thinking = thinking

	return result, nil
}
