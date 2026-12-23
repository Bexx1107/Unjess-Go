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

// shouldUseResponsesAPI returns true when talking to native OpenAI or native xAI endpoints
// with frontier reasoning models that require POST /v1/responses.
// Legacy OpenAI models (e.g. gpt-4o) and third-party OpenAI-compatible proxies stay on /chat/completions.
func shouldUseResponsesAPI(opts ChatOptions) bool {
	prov := strings.ToLower(strings.TrimSpace(opts.Provider))
	if prov != "openai" && prov != "xai" {
		return false
	}
	baseURL := getOpenAIBaseURL(opts, prov)
	if !isNativeResponsesHost(prov, baseURL) {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(opts.Model))
	if prov == "openai" {
		return strings.HasPrefix(low, "gpt-6") ||
			strings.HasPrefix(low, "gpt-5") ||
			strings.HasPrefix(low, "o3") ||
			strings.HasPrefix(low, "o4")
	}
	// xAI native /v1/responses for Grok 4.x (required for encrypted multi-turn reasoning)
	return strings.HasPrefix(low, "grok-4")
}

func isNativeResponsesHost(provider, baseURL string) bool {
	low := strings.ToLower(strings.TrimSpace(baseURL))
	if low == "" {
		return provider == "openai" || provider == "xai"
	}
	if provider == "openai" && strings.Contains(low, "api.openai.com") {
		return true
	}
	if provider == "xai" && (strings.Contains(low, "api.x.ai") || strings.Contains(low, "api.grok.com")) {
		return true
	}
	// Allow loopback hosts (e.g. httptest.NewServer) for native openai/xai endpoints.
	return strings.Contains(low, "127.0.0.1") || strings.Contains(low, "localhost") || strings.Contains(low, "[::1]")
}

func isResponsesReasoningItem(part map[string]any) bool {
	typ, _ := part["type"].(string)
	if typ == "reasoning" {
		_, hasEnc := part["encrypted_content"]
		_, hasSum := part["summary"]
		return hasEnc || hasSum
	}
	if typ == "compaction" {
		_, hasEnc := part["encrypted_content"]
		return hasEnc
	}
	return false
}

func prepareResponsesInput(messages []Message) []any {
	var input []any

	for _, msg := range messages {
		switch msg.Role {
		case "assistant":
			replayedReasoning := false
			for _, part := range msg.RawParts {
				if isResponsesReasoningItem(part) {
					cloned := make(map[string]any, len(part))
					for k, v := range part {
						cloned[k] = v
					}
					input = append(input, cloned)
					if typ, _ := part["type"].(string); typ == "reasoning" {
						replayedReasoning = true
					}
				}
			}
			if !replayedReasoning && msg.EncryptedReasoning != "" {
				input = append(input, map[string]any{
					"type":              "reasoning",
					"encrypted_content": msg.EncryptedReasoning,
					"summary":           []any{},
				})
			}

			if msg.Content != "" {
				input = append(input, map[string]any{
					"type": "message",
					"role": "assistant",
					"content": []map[string]any{
						{
							"type": "output_text",
							"text": msg.Content,
						},
					},
				})
			}

			for _, tc := range msg.ToolCalls {
				args := tc.Arguments
				if args == nil {
					args = map[string]any{}
				}
				argBytes, _ := json.Marshal(args)
				callID := tc.ID
				if callID == "" {
					callID = fmt.Sprintf("call_%s_%d", tc.Name, time.Now().UnixNano()%1000000)
				}
				input = append(input, map[string]any{
					"type":      "function_call",
					"call_id":   callID,
					"name":      tc.Name,
					"arguments": string(argBytes),
				})
			}

		case "tool":
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": msg.ToolCallID,
				"output":  msg.Content,
			})

		default: // "user"
			if len(msg.Images) == 0 && len(msg.VideoRefs) == 0 {
				input = append(input, map[string]any{
					"role":    "user",
					"content": msg.Content,
				})
				continue
			}
			var parts []map[string]any
			if msg.Content != "" {
				parts = append(parts, map[string]any{
					"type": "input_text",
					"text": msg.Content,
				})
			}
			for _, img := range msg.Images {
				mime := img.MimeType
				if mime == "" {
					mime = "image/png"
				}
				parts = append(parts, map[string]any{
					"type":      "input_image",
					"image_url": fmt.Sprintf("data:%s;base64,%s", mime, img.Data),
				})
			}
			for _, vr := range msg.VideoRefs {
				vp := map[string]any{
					"type": "input_video_reference",
				}
				if vr.FileID != "" {
					vp["file_id"] = vr.FileID
				}
				if vr.URL != "" {
					vp["video_url"] = vr.URL
				}
				if vr.MimeType != "" {
					vp["mime_type"] = vr.MimeType
				}
				if vr.Detail != "" {
					vp["detail"] = vr.Detail
				}
				parts = append(parts, vp)
			}
			input = append(input, map[string]any{
				"role":    "user",
				"content": parts,
			})
		}
	}

	return input
}

func prepareResponsesTools(tools []map[string]any, strictDefault bool) []any {
	var prepared []any
	for _, tool := range tools {
		// Pass through native hosted server tools (video_read, clock, web_search, file_search, mcp)
		if tType, ok := tool["type"].(string); ok && tType != "" && tType != "function" {
			prepared = append(prepared, tool)
			continue
		}

		var name, desc string
		var params any
		strict := strictDefault

		if fn, hasFn := tool["function"].(map[string]any); hasFn {
			name, _ = fn["name"].(string)
			desc, _ = fn["description"].(string)
			params = fn["parameters"]
			if s, ok := fn["strict"].(bool); ok {
				strict = s
			}
		} else {
			name, _ = tool["name"].(string)
			desc, _ = tool["description"].(string)
			params = tool["parameters"]
			if s, ok := tool["strict"].(bool); ok {
				strict = s
			}
		}
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		entry := map[string]any{
			"type":        "function",
			"name":        name,
			"description": desc,
			"parameters":  params,
		}
		if strict {
			entry["strict"] = true
		}
		prepared = append(prepared, entry)
	}
	return prepared
}

func buildResponsesPayload(opts ChatOptions, stream bool) map[string]any {
	payload := map[string]any{
		"model":  opts.Model,
		"stream": stream,
		"store":  opts.Store,
		"input":  prepareResponsesInput(opts.Messages),
	}

	if opts.SystemPrompt != "" {
		payload["instructions"] = opts.SystemPrompt
	}

	if opts.PreviousResponseID != "" {
		payload["previous_response_id"] = opts.PreviousResponseID
	}

	if len(opts.Tools) > 0 {
		payload["tools"] = prepareResponsesTools(opts.Tools, opts.StrictTools)
	}

	if tc := strings.TrimSpace(opts.ToolChoice); tc != "" {
		switch strings.ToLower(tc) {
		case "none", "auto", "required":
			payload["tool_choice"] = strings.ToLower(tc)
		default:
			payload["tool_choice"] = map[string]any{
				"type": "function",
				"name": tc,
			}
		}
	}

	if opts.MaxTokens > 0 {
		payload["max_output_tokens"] = opts.MaxTokens
	}

	if opts.PromptCacheKey != "" {
		payload["prompt_cache_key"] = opts.PromptCacheKey
	}

	// GPT-5.6+ / GPT-6 use prompt_cache_options (replaces deprecated prompt_cache_retention).
	if opts.Provider == "openai" {
		lowModel := strings.ToLower(opts.Model)
		if opts.CacheTTL != "" || strings.HasPrefix(lowModel, "gpt-6") || strings.HasPrefix(lowModel, "gpt-5.6") {
			ttl := "30m"
			switch strings.ToLower(strings.TrimSpace(opts.CacheTTL)) {
			case "12h":
				ttl = "12h"
			case "30m", "":
				ttl = "30m"
			}
			payload["prompt_cache_options"] = map[string]any{
				"mode": "implicit",
				"ttl":  ttl,
			}
		}
	}

	if SupportsReasoningEffort(opts.Model, opts.Provider) {
		resolvedEffort := ResolveProviderEffort(opts.ReasoningEffort, opts.Model, opts.Provider)
		reasoningObj := map[string]any{
			"summary": "auto",
		}
		if resolvedEffort != "auto" {
			reasoningObj["effort"] = resolvedEffort
		}
		payload["reasoning"] = reasoningObj
		payload["include"] = []string{"reasoning.encrypted_content"}
	}

	if opts.ServerCompaction && opts.CompactThreshold > 0 {
		payload["context_management"] = []map[string]any{
			{
				"type":              "compaction",
				"compact_threshold": opts.CompactThreshold,
			},
		}
	}

	return payload
}

type responsesUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	InputTokensDetails *struct {
		CachedTokens            int `json:"cached_tokens"`
		CacheWriteTokens        int `json:"cache_write_tokens"`
		CacheWriteTokensDetails *struct {
			TTL30mTokens int `json:"ttl_30m_tokens"`
			TTL12hTokens int `json:"ttl_12h_tokens"`
		} `json:"cache_write_tokens_details"`
	} `json:"input_tokens_details"`
	OutputTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

func applyResponsesUsage(result *ChatResult, u *responsesUsage) {
	if u == nil {
		return
	}
	if u.InputTokens > 0 {
		result.InputTokens = u.InputTokens
	}
	if u.OutputTokens > 0 {
		result.OutputTokens = u.OutputTokens
	}
	if u.InputTokensDetails != nil {
		if u.InputTokensDetails.CachedTokens > 0 {
			result.CacheReadTokens = u.InputTokensDetails.CachedTokens
		}
		if u.InputTokensDetails.CacheWriteTokens > 0 {
			result.CacheWriteTokens = u.InputTokensDetails.CacheWriteTokens
		}
		if u.InputTokensDetails.CacheWriteTokensDetails != nil {
			result.CacheWrite30mTokens = u.InputTokensDetails.CacheWriteTokensDetails.TTL30mTokens
			result.CacheWrite12hTokens = u.InputTokensDetails.CacheWriteTokensDetails.TTL12hTokens
			if result.CacheWriteTokens == 0 {
				result.CacheWriteTokens = result.CacheWrite30mTokens + result.CacheWrite12hTokens
			}
		}
	}
	if u.OutputTokensDetails != nil && u.OutputTokensDetails.ReasoningTokens > 0 {
		result.ReasoningTokens = u.OutputTokensDetails.ReasoningTokens
	}
}

func recordResponsesOpaqueItem(result *ChatResult, seen map[string]bool, rawItem map[string]any) {
	if !isResponsesReasoningItem(rawItem) {
		return
	}
	enc, _ := rawItem["encrypted_content"].(string)
	id, _ := rawItem["id"].(string)
	key := id
	if key == "" && enc != "" {
		key = "enc:" + enc
	}
	if key != "" {
		if seen[key] {
			return
		}
		seen[key] = true
	}
	cloned := make(map[string]any, len(rawItem))
	for k, v := range rawItem {
		cloned[k] = v
	}
	result.RawParts = append(result.RawParts, cloned)
	if typ, _ := rawItem["type"].(string); typ == "reasoning" && enc != "" {
		result.EncryptedReasoning = enc
	}
}

func setResponsesHeaders(req *http.Request, opts ChatOptions, apiKey string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Unjess-Daemon/1.0")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if opts.Provider == "xai" && opts.PromptCacheKey != "" {
		req.Header.Set("x-grok-conv-id", opts.PromptCacheKey)
	}
}

// StreamOpenAIResponses executes a streaming POST /v1/responses request against OpenAI or xAI.
func StreamOpenAIResponses(ctx context.Context, opts ChatOptions, cb StreamCallbacks) (*ChatResult, error) {
	if opts.Provider == "" {
		opts.Provider = DetectProvider(opts.Model, "")
	}
	baseURL := getOpenAIBaseURL(opts, opts.Provider)
	apiKey := getOpenAIAPIKey(opts, opts.Provider)
	endpoint := strings.TrimRight(baseURL, "/") + "/responses"

	bodyBytes, err := json.Marshal(buildResponsesPayload(opts, true))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal responses payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create responses request: %w", err)
	}
	setResponsesHeaders(req, opts, apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to %s responses API at %s: %w", opts.Provider, endpoint, err)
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
	seenOpaque := make(map[string]bool)

	type fnCallBuilder struct {
		order  int
		itemID string
		callID string
		name   string
		args   strings.Builder
	}
	buildersByKey := make(map[string]*fnCallBuilder)
	nextOrder := 0
	getBuilder := func(itemID string, outputIdx int) *fnCallBuilder {
		key := itemID
		if key == "" {
			key = fmt.Sprintf("idx:%d", outputIdx)
		}
		b, ok := buildersByKey[key]
		if !ok {
			nextOrder++
			b = &fnCallBuilder{order: nextOrder, itemID: itemID}
			buildersByKey[key] = b
		}
		return b
	}

	type sseEnvelope struct {
		Type        string          `json:"type"`
		Delta       string          `json:"delta"`
		ItemID      string          `json:"item_id"`
		OutputIndex int             `json:"output_index"`
		Arguments   string          `json:"arguments"`
		Item        json.RawMessage `json:"item"`
		Code        string          `json:"code"`
		Message     string          `json:"message"`
		Error       *struct {
			Code    any    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Response *struct {
			ID                string            `json:"id"`
			Status            string            `json:"status"`
			Output            []json.RawMessage `json:"output"`
			Usage             *responsesUsage   `json:"usage"`
			IncompleteDetails *struct {
				Reason string `json:"reason"`
			} `json:"incomplete_details"`
			Error *struct {
				Code    any    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"response"`
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	currentEventType := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			currentEventType = ""
			continue
		}
		if strings.HasPrefix(line, "event:") {
			currentEventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "" || dataStr == "[DONE]" {
			if dataStr == "[DONE]" {
				break
			}
			continue
		}

		var env sseEnvelope
		if err := json.Unmarshal([]byte(dataStr), &env); err != nil {
			continue
		}
		evtType := env.Type
		if evtType == "" {
			evtType = currentEventType
		}

		switch evtType {
		case "response.created", "response.in_progress":
			if env.Response != nil && env.Response.ID != "" {
				result.ResponseID = env.Response.ID
			}

		case "response.reasoning_summary_text.delta":
			if env.Delta != "" {
				parser.FeedThinking(env.Delta)
			}

		case "response.output_text.delta":
			if env.Delta != "" {
				parser.FeedContent(env.Delta)
			}

		case "response.output_item.added":
			if len(env.Item) > 0 {
				var item struct {
					ID     string `json:"id"`
					Type   string `json:"type"`
					CallID string `json:"call_id"`
					Name   string `json:"name"`
				}
				if err := json.Unmarshal(env.Item, &item); err == nil && item.Type == "function_call" {
					b := getBuilder(item.ID, env.OutputIndex)
					if item.CallID != "" {
						b.callID = item.CallID
					}
					if item.Name != "" {
						b.name = item.Name
						if cb.OnToolStream != nil {
							cb.OnToolStream(b.name, b.args.Len(), "")
						}
					}
				}
			}

		case "response.function_call_arguments.delta":
			b := getBuilder(env.ItemID, env.OutputIndex)
			if env.Delta != "" {
				b.args.WriteString(env.Delta)
				if cb.OnToolStream != nil {
					raw := b.args.String()
					preview := raw
					if len(preview) > 600 {
						preview = preview[:240] + "\n...\n" + preview[len(preview)-320:]
					}
					cb.OnToolStream(b.name, len(raw), preview)
				}
			}

		case "response.function_call_arguments.done":
			b := getBuilder(env.ItemID, env.OutputIndex)
			if env.Arguments != "" {
				b.args.Reset()
				b.args.WriteString(env.Arguments)
			}

		case "response.output_item.done":
			if len(env.Item) > 0 {
				var rawItem map[string]any
				if err := json.Unmarshal(env.Item, &rawItem); err == nil {
					typ, _ := rawItem["type"].(string)
					switch typ {
					case "reasoning", "compaction":
						recordResponsesOpaqueItem(result, seenOpaque, rawItem)
					case "function_call":
						id, _ := rawItem["id"].(string)
						b := getBuilder(id, env.OutputIndex)
						if callID, ok := rawItem["call_id"].(string); ok && callID != "" {
							b.callID = callID
						}
						if name, ok := rawItem["name"].(string); ok && name != "" {
							b.name = name
						}
						if argsStr, ok := rawItem["arguments"].(string); ok && argsStr != "" {
							b.args.Reset()
							b.args.WriteString(argsStr)
						}
					}
				}
			}

		case "response.completed":
			if env.Response != nil {
				if env.Response.ID != "" {
					result.ResponseID = env.Response.ID
				}
				applyResponsesUsage(result, env.Response.Usage)
				for idx, raw := range env.Response.Output {
					var rawItem map[string]any
					if err := json.Unmarshal(raw, &rawItem); err != nil {
						continue
					}
					typ, _ := rawItem["type"].(string)
					switch typ {
					case "reasoning", "compaction":
						recordResponsesOpaqueItem(result, seenOpaque, rawItem)
					case "function_call":
						id, _ := rawItem["id"].(string)
						b := getBuilder(id, idx)
						if callID, ok := rawItem["call_id"].(string); ok && callID != "" && b.callID == "" {
							b.callID = callID
						}
						if name, ok := rawItem["name"].(string); ok && name != "" && b.name == "" {
							b.name = name
						}
						if argsStr, ok := rawItem["arguments"].(string); ok && argsStr != "" && b.args.Len() == 0 {
							b.args.WriteString(argsStr)
						}
					}
				}
			}

		case "response.incomplete":
			if env.Response != nil {
				if env.Response.ID != "" {
					result.ResponseID = env.Response.ID
				}
				applyResponsesUsage(result, env.Response.Usage)
				for _, raw := range env.Response.Output {
					var rawItem map[string]any
					if err := json.Unmarshal(raw, &rawItem); err == nil {
						recordResponsesOpaqueItem(result, seenOpaque, rawItem)
					}
				}
				reason := ""
				if env.Response.IncompleteDetails != nil {
					reason = env.Response.IncompleteDetails.Reason
				}
				result.IncompleteReason = reason
				if reason == "max_output_tokens" {
					result.StopReason = "max_tokens"
				} else if reason != "" {
					result.StopReason = reason
				} else {
					result.StopReason = "incomplete"
				}
			}

		case "response.failed":
			msg := "response failed"
			if env.Response != nil && env.Response.Error != nil && env.Response.Error.Message != "" {
				msg = fmt.Sprintf("%v: %s", env.Response.Error.Code, env.Response.Error.Message)
			} else if env.Error != nil && env.Error.Message != "" {
				msg = fmt.Sprintf("%v: %s", env.Error.Code, env.Error.Message)
			}
			return nil, fmt.Errorf("%s responses API failed: %s", opts.Provider, msg)

		case "error":
			msg := env.Message
			code := env.Code
			if msg == "" && env.Error != nil {
				msg = env.Error.Message
				code = fmt.Sprintf("%v", env.Error.Code)
			}
			if msg != "" {
				return nil, fmt.Errorf("%s responses stream error (%s): %s", opts.Provider, code, msg)
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return nil, fmt.Errorf("error reading %s responses stream: %w", opts.Provider, err)
	}

	// Finalize tool calls in deterministic order
	if len(buildersByKey) > 0 {
		var list []*fnCallBuilder
		for _, b := range buildersByKey {
			list = append(list, b)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].order < list[j].order })
		for idx, b := range list {
			tcID := b.callID
			if tcID == "" {
				tcID = b.itemID
			}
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

	if result.StopReason == "" {
		if len(result.ToolCalls) > 0 {
			result.StopReason = "tool_calls"
		} else {
			result.StopReason = "stop"
		}
	}

	return result, nil
}

// CallOpenAIResponses executes a non-streaming POST /v1/responses request.
func CallOpenAIResponses(ctx context.Context, opts ChatOptions) (*ChatResult, error) {
	if opts.Provider == "" {
		opts.Provider = DetectProvider(opts.Model, "")
	}
	baseURL := getOpenAIBaseURL(opts, opts.Provider)
	apiKey := getOpenAIAPIKey(opts, opts.Provider)
	endpoint := strings.TrimRight(baseURL, "/") + "/responses"

	bodyBytes, err := json.Marshal(buildResponsesPayload(opts, false))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal responses payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create responses request: %w", err)
	}
	setResponsesHeaders(req, opts, apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to %s responses API at %s: %w", opts.Provider, endpoint, err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{
			Provider:   opts.Provider,
			Model:      opts.Model,
			StatusCode: resp.StatusCode,
			Body:       string(respBytes),
		}
	}

	var parsed struct {
		ID                string            `json:"id"`
		Status            string            `json:"status"`
		Output            []json.RawMessage `json:"output"`
		Usage             *responsesUsage   `json:"usage"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error *struct {
			Code    any    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse %s responses JSON: %w", opts.Provider, err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, fmt.Errorf("%s responses error (%v): %s", opts.Provider, parsed.Error.Code, parsed.Error.Message)
	}

	result := &ChatResult{ResponseID: parsed.ID}
	applyResponsesUsage(result, parsed.Usage)
	seenOpaque := make(map[string]bool)
	var textBuf, thinkBuf strings.Builder

	for _, raw := range parsed.Output {
		var rawItem map[string]any
		if err := json.Unmarshal(raw, &rawItem); err != nil {
			continue
		}
		typ, _ := rawItem["type"].(string)
		switch typ {
		case "reasoning", "compaction":
			recordResponsesOpaqueItem(result, seenOpaque, rawItem)
			if sumRaw, ok := rawItem["summary"].([]any); ok {
				for _, s := range sumRaw {
					if sm, ok := s.(map[string]any); ok {
						if txt, ok := sm["text"].(string); ok && txt != "" {
							thinkBuf.WriteString(txt)
						}
					}
				}
			}
		case "message":
			if contentRaw, ok := rawItem["content"].([]any); ok {
				for _, c := range contentRaw {
					if cm, ok := c.(map[string]any); ok {
						if cType, _ := cm["type"].(string); cType == "output_text" || cType == "text" {
							if txt, ok := cm["text"].(string); ok {
								textBuf.WriteString(txt)
							}
						}
					}
				}
			}
		case "function_call":
			callID, _ := rawItem["call_id"].(string)
			if callID == "" {
				callID, _ = rawItem["id"].(string)
			}
			name, _ := rawItem["name"].(string)
			args := make(map[string]any)
			if argsStr, ok := rawItem["arguments"].(string); ok && strings.TrimSpace(argsStr) != "" {
				if err := json.Unmarshal([]byte(argsStr), &args); err != nil {
					args = map[string]any{"_raw": argsStr}
				}
			}
			result.ToolCalls = append(result.ToolCalls, ToolCall{
				ID:        callID,
				Name:      name,
				Arguments: args,
			})
		}
	}

	result.Content = textBuf.String()
	result.Thinking = thinkBuf.String()
	if parsed.Status == "incomplete" {
		reason := ""
		if parsed.IncompleteDetails != nil {
			reason = parsed.IncompleteDetails.Reason
		}
		result.IncompleteReason = reason
		if reason == "max_output_tokens" {
			result.StopReason = "max_tokens"
		} else if reason != "" {
			result.StopReason = reason
		} else {
			result.StopReason = "incomplete"
		}
	} else if len(result.ToolCalls) > 0 {
		result.StopReason = "tool_calls"
	} else {
		result.StopReason = "stop"
	}

	return result, nil
}

// CompactResponsesResult holds the output of POST /v1/responses/compact.
type CompactResponsesResult struct {
	ID           string           `json:"id,omitempty"`
	Output       []map[string]any `json:"output"`
	InputTokens  int              `json:"input_tokens,omitempty"`
	OutputTokens int              `json:"output_tokens,omitempty"`
}

// CompactResponses calls POST /v1/responses/compact to obtain an opaque compacted
// window that preserves encrypted reasoning and prefix cache continuity.
func CompactResponses(ctx context.Context, opts ChatOptions) (*CompactResponsesResult, error) {
	if opts.Provider == "" {
		opts.Provider = DetectProvider(opts.Model, "")
	}
	baseURL := getOpenAIBaseURL(opts, opts.Provider)
	apiKey := getOpenAIAPIKey(opts, opts.Provider)
	endpoint := strings.TrimRight(baseURL, "/") + "/responses/compact"

	payload := map[string]any{
		"model": opts.Model,
		"input": prepareResponsesInput(opts.Messages),
	}
	if opts.SystemPrompt != "" {
		payload["instructions"] = opts.SystemPrompt
	}
	if opts.PreviousResponseID != "" {
		payload["previous_response_id"] = opts.PreviousResponseID
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal compact payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create compact request: %w", err)
	}
	setResponsesHeaders(req, opts, apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to %s compact API at %s: %w", opts.Provider, endpoint, err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{
			Provider:   opts.Provider,
			Model:      opts.Model,
			StatusCode: resp.StatusCode,
			Body:       string(respBytes),
		}
	}

	var raw struct {
		ID     string           `json:"id"`
		Output []map[string]any `json:"output"`
		Usage  *responsesUsage  `json:"usage"`
	}
	if err := json.Unmarshal(respBytes, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse compact response: %w", err)
	}
	res := &CompactResponsesResult{
		ID:     raw.ID,
		Output: raw.Output,
	}
	if raw.Usage != nil {
		res.InputTokens = raw.Usage.InputTokens
		res.OutputTokens = raw.Usage.OutputTokens
	}
	return res, nil
}
