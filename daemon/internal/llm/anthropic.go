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
)

const (
	// AnthropicAPIVersion is the Dec 2026 Anthropic Messages API version.
	// Breaking changes vs 2023-06-01: temperature/top_p/top_k removed.
	AnthropicAPIVersion = "2026-10-21"

	// AnthropicBetaCompact enables on-demand signed compaction blocks.
	AnthropicBetaCompact = "compact-2026-09-04"
	// AnthropicBetaCompactAuto enables threshold auto-compaction.
	AnthropicBetaCompactAuto = "compact-2026-01-12"
	// AnthropicBetaContextManagement enables server-side context editing.
	AnthropicBetaContextManagement = "context-management-2025-06-27"
)

// BuildAnthropicBetaHeader builds the comma-separated anthropic-beta header
// strictly for opt-in features (empty string by default).
func BuildAnthropicBetaHeader(opts ChatOptions) string {
	var betas []string
	seen := make(map[string]bool)
	add := func(b string) {
		if b != "" && !seen[b] {
			seen[b] = true
			betas = append(betas, b)
		}
	}
	if opts.ServerCompaction {
		if opts.CompactThreshold > 0 {
			add(AnthropicBetaCompactAuto)
		} else {
			add(AnthropicBetaCompact)
		}
	}
	if opts.UseContextEditing {
		add(AnthropicBetaContextManagement)
	}
	return strings.Join(betas, ",")
}

func anthropicCacheControl(ttl string) map[string]any {
	cc := map[string]any{"type": "ephemeral"}
	if strings.EqualFold(strings.TrimSpace(ttl), "1h") {
		cc["ttl"] = "1h"
	}
	return cc
}

func isAnthropicReplayablePart(part map[string]any) bool {
	typ, _ := part["type"].(string)
	switch typ {
	case "thinking":
		sig, _ := part["signature"].(string)
		return sig != ""
	case "redacted_thinking":
		data, _ := part["data"].(string)
		return data != ""
	case "compaction":
		_, hasContent := part["content"]
		_, hasEnc := part["encrypted_content"]
		return hasContent || hasEnc
	default:
		return false
	}
}

func prepareAnthropicMessages(messages []Message) []map[string]any {
	var converted []map[string]any

	for _, msg := range messages {
		switch msg.Role {
		case "assistant":
			var blocks []any
			// Replay signed thinking, redacted_thinking, and compaction blocks faithfully first.
			for _, part := range msg.RawParts {
				if isAnthropicReplayablePart(part) {
					cloned := make(map[string]any, len(part))
					for k, v := range part {
						cloned[k] = v
					}
					blocks = append(blocks, cloned)
				}
			}
			if msg.Content != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": msg.Content,
				})
			}
			for _, tc := range msg.ToolCalls {
				inputArgs := tc.Arguments
				if inputArgs == nil {
					inputArgs = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": inputArgs,
				})
			}
			if len(blocks) == 0 {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": "...",
				})
			}
			converted = append(converted, map[string]any{
				"role":    "assistant",
				"content": blocks,
			})

		case "tool":
			trBlock := map[string]any{
				"type":        "tool_result",
				"tool_use_id": msg.ToolCallID,
				"content":     msg.Content,
			}
			if len(converted) > 0 && converted[len(converted)-1]["role"] == "user" {
				if existingBlocks, ok := converted[len(converted)-1]["content"].([]any); ok {
					converted[len(converted)-1]["content"] = append(existingBlocks, trBlock)
					continue
				}
			}
			converted = append(converted, map[string]any{
				"role":    "user",
				"content": []any{trBlock},
			})

		default: // "user"
			var blocks []any
			for _, img := range msg.Images {
				mime := img.MimeType
				if mime == "" {
					mime = "image/png"
				}
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type":       "base64",
						"media_type": mime,
						"data":       img.Data,
					},
				})
			}
			if msg.Content != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": msg.Content,
				})
			}
			if len(blocks) == 0 {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": "...",
				})
			}
			converted = append(converted, map[string]any{
				"role":    "user",
				"content": blocks,
			})
		}
	}

	var merged []map[string]any
	for _, item := range converted {
		if len(merged) == 0 {
			merged = append(merged, item)
			continue
		}
		last := merged[len(merged)-1]
		if last["role"] == item["role"] {
			var lastBlocks []any
			if lb, ok := last["content"].([]any); ok {
				lastBlocks = lb
			} else if s, ok := last["content"].(string); ok {
				lastBlocks = []any{map[string]any{"type": "text", "text": s}}
			}
			var itemBlocks []any
			if ib, ok := item["content"].([]any); ok {
				itemBlocks = ib
			} else if s, ok := item["content"].(string); ok {
				itemBlocks = []any{map[string]any{"type": "text", "text": s}}
			}
			last["content"] = append(lastBlocks, itemBlocks...)
		} else {
			merged = append(merged, item)
		}
	}

	if len(merged) > 0 && merged[0]["role"] == "assistant" {
		merged = append([]map[string]any{{
			"role": "user",
			"content": []any{
				map[string]any{
					"type": "text",
					"text": "[Context from prior session]",
				},
			},
		}}, merged...)
	}

	attachBreakpoint := func(msg map[string]any) {
		switch content := msg["content"].(type) {
		case []any:
			if len(content) > 0 {
				if blk, ok := content[len(content)-1].(map[string]any); ok {
					blk["cache_control"] = map[string]any{"type": "ephemeral"}
				}
			}
		case string:
			if content != "" {
				msg["content"] = []any{
					map[string]any{
						"type":          "text",
						"text":          content,
						"cache_control": map[string]any{"type": "ephemeral"},
					},
				}
			}
		}
	}
	if len(merged) > 0 {
		attachBreakpoint(merged[len(merged)-1])
		if len(merged) >= 3 {
			attachBreakpoint(merged[len(merged)-3])
		}
	}

	return merged
}

func prepareAnthropicTools(tools []map[string]any, cacheTTL string) []any {
	var prepared []any
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		desc, _ := tool["description"].(string)
		params := tool["parameters"]
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		prepared = append(prepared, map[string]any{
			"name":         name,
			"description":  desc,
			"input_schema": params,
		})
	}
	if len(prepared) > 0 {
		if lastTool, ok := prepared[len(prepared)-1].(map[string]any); ok {
			lastTool["cache_control"] = anthropicCacheControl(cacheTTL)
		}
	}
	return prepared
}

func streamAnthropic(ctx context.Context, opts ChatOptions, cb StreamCallbacks) (*ChatResult, error) {
	baseURL := getBaseURL(opts, "anthropic", "https://api.anthropic.com/v1")
	apiKey := getAPIKey(opts, "anthropic", "ANTHROPIC_API_KEY")
	endpoint := strings.TrimRight(baseURL, "/") + "/messages"

	lowerModel := strings.ToLower(opts.Model)
	effort := ResolveProviderEffort(opts.ReasoningEffort, opts.Model, "anthropic")

	isAdaptiveModel := strings.Contains(lowerModel, "-5") ||
		strings.Contains(lowerModel, "fable") ||
		strings.Contains(lowerModel, "4-8") ||
		strings.Contains(lowerModel, "4-7") ||
		strings.Contains(lowerModel, "4-6")

	isBudgetThinkingModel := !isAdaptiveModel && (strings.Contains(lowerModel, "4-5") || strings.Contains(lowerModel, "3-7"))

	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		if (effort == "max" || effort == "xhigh") && isAdaptiveModel {
			maxTokens = 64000
		} else if effort == "high" || (effort == "auto" && (isAdaptiveModel || isBudgetThinkingModel)) {
			maxTokens = 32768
		} else {
			maxTokens = 16384
		}
	}

	betaHeader := BuildAnthropicBetaHeader(opts)

	sendAnthropicReq := func(tokens int, mode string, curEffort string, sysPrompt string) (*http.Response, error) {
		payload := map[string]any{
			"model":      opts.Model,
			"max_tokens": tokens,
			"stream":     true,
			"messages":   prepareAnthropicMessages(opts.Messages),
		}
		if sysPrompt != "" {
			payload["system"] = []map[string]any{
				{
					"type":          "text",
					"text":          sysPrompt,
					"cache_control": anthropicCacheControl(opts.CacheTTL),
				},
			}
		}
		if len(opts.Tools) > 0 {
			payload["tools"] = prepareAnthropicTools(opts.Tools, opts.CacheTTL)
		}
		if tc := strings.TrimSpace(opts.ToolChoice); tc != "" {
			switch strings.ToLower(tc) {
			case "none":
				payload["tool_choice"] = map[string]any{"type": "none"}
			case "auto":
				payload["tool_choice"] = map[string]any{"type": "auto"}
			case "required", "any":
				payload["tool_choice"] = map[string]any{"type": "any"}
			default:
				payload["tool_choice"] = map[string]any{"type": "tool", "name": tc}
			}
		}

		// Opt-in server-side compaction / context editing edits (default off).
		var cmEdits []map[string]any
		if opts.ServerCompaction && opts.CompactThreshold > 0 {
			cmEdits = append(cmEdits, map[string]any{
				"type": "compact_20260112",
				"trigger": map[string]any{
					"type":  "input_tokens",
					"value": opts.CompactThreshold,
				},
			})
		}
		if opts.UseContextEditing {
			cmEdits = append(cmEdits, map[string]any{
				"type": "clear_thinking_20251015",
			})
		}
		if len(cmEdits) > 0 {
			payload["context_management"] = map[string]any{
				"edits": cmEdits,
			}
		}

		// NOTE: Never send temperature/top_p/top_k on anthropic-version 2026-10-21 (HTTP 400 on Opus 4.7+/5.x).
		if mode == "adaptive_with_effort" && curEffort != "none" {
			payload["thinking"] = map[string]any{
				"type":    "adaptive",
				"display": "summarized",
			}
			effortVal := curEffort
			if effortVal == "auto" {
				effortVal = "high"
			}
			payload["output_config"] = map[string]any{
				"effort": effortVal,
			}
		} else if mode == "adaptive_only" && curEffort != "none" {
			payload["thinking"] = map[string]any{
				"type": "adaptive",
			}
		} else if mode == "budget" && curEffort != "none" {
			budget := 8192
			switch curEffort {
			case "low":
				budget = 2048
			case "medium":
				budget = 6144
			case "high":
				budget = 12288
			case "xhigh", "max":
				budget = 16384
			}
			if budget >= tokens {
				budget = tokens / 2
			}
			if budget >= 1024 {
				payload["thinking"] = map[string]any{
					"type":          "enabled",
					"budget_tokens": budget,
				}
			}
		}

		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal anthropic payload: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, fmt.Errorf("failed to create anthropic request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Unjess-Daemon/1.0")
		req.Header.Set("anthropic-version", AnthropicAPIVersion)
		if betaHeader != "" {
			req.Header.Set("anthropic-beta", betaHeader)
		}
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
		}

		return http.DefaultClient.Do(req)
	}

	initialMode := "plain"
	if effort != "none" {
		if isAdaptiveModel {
			initialMode = "adaptive_with_effort"
		} else if isBudgetThinkingModel {
			initialMode = "budget"
		}
	}

	readStream := func(tokens int, mode string, curEffort string, sysPrompt string) (*ChatResult, string, string, string, error) {
		resp, err := sendAnthropicReq(tokens, mode, curEffort, sysPrompt)
		if err != nil {
			return nil, "", "", "", fmt.Errorf("cannot connect to Anthropic at %s: %w", endpoint, err)
		}

		if resp.StatusCode == http.StatusBadRequest {
			errBytes, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			errText := string(errBytes)
			lowerErr := strings.ToLower(errText)
			retryTokens := tokens
			if opts.MaxTokens <= 0 && retryTokens > 32768 && strings.Contains(lowerErr, "max_tokens") {
				retryTokens = 32768
			} else if opts.MaxTokens <= 0 && retryTokens > 16384 && strings.Contains(lowerErr, "max_tokens") {
				retryTokens = 16384
			} else if opts.MaxTokens <= 0 && retryTokens > 8192 && strings.Contains(lowerErr, "max_tokens") {
				retryTokens = 8192
			}

			if mode == "adaptive_with_effort" && (strings.Contains(lowerErr, "effort") || strings.Contains(lowerErr, "display") || strings.Contains(lowerErr, "output_config") || strings.Contains(lowerErr, "max_tokens")) {
				resp, err = sendAnthropicReq(retryTokens, "adaptive_only", curEffort, sysPrompt)
				if err != nil {
					return nil, "", "", "", fmt.Errorf("cannot connect to Anthropic at %s: %w", endpoint, err)
				}
				if resp.StatusCode == http.StatusBadRequest {
					eb2, _ := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					return nil, "", "", "", &APIError{
						Provider:   "anthropic",
						Model:      opts.Model,
						StatusCode: http.StatusBadRequest,
						Body:       string(eb2),
					}
				}
			} else if retryTokens != tokens {
				resp, err = sendAnthropicReq(retryTokens, mode, curEffort, sysPrompt)
				if err != nil {
					return nil, "", "", "", fmt.Errorf("cannot connect to Anthropic at %s: %w", endpoint, err)
				}
			} else {
				return nil, "", "", "", &APIError{
					Provider:   "anthropic",
					Model:      opts.Model,
					StatusCode: http.StatusBadRequest,
					Body:       errText,
				}
			}
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			errBytes, _ := io.ReadAll(resp.Body)
			return nil, "", "", "", &APIError{
				Provider:   "anthropic",
				Model:      opts.Model,
				StatusCode: resp.StatusCode,
				Body:       string(errBytes),
			}
		}

		parser := NewThinkStreamParser(cb)
		result := &ChatResult{}

		type anthropicToolBuilder struct {
			id   string
			name string
			json strings.Builder
		}
		type anthropicThinkBuilder struct {
			text      strings.Builder
			signature strings.Builder
		}
		toolBlocksByIndex := make(map[int]*anthropicToolBuilder)
		thinkBlocksByIndex := make(map[int]*anthropicThinkBuilder)
		var rawReplayParts []map[string]any

		scanner := bufio.NewScanner(resp.Body)
		buf := make([]byte, 1024*1024)
		scanner.Buffer(buf, 10*1024*1024)

		currentEventType := ""
		stopReason := ""
		refusalExplanation := ""
		streamErrMsg := ""

		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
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
			if dataStr == "" {
				continue
			}

			var genericEvt struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal([]byte(dataStr), &genericEvt); err != nil {
				continue
			}

			evtType := genericEvt.Type
			if evtType == "" {
				evtType = currentEventType
			}

			switch evtType {
			case "message_start":
				var startEvt struct {
					Message struct {
						Usage struct {
							InputTokens              int `json:"input_tokens"`
							CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
							CacheReadInputTokens     int `json:"cache_read_input_tokens"`
							CacheCreation            *struct {
								Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
								Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
							} `json:"cache_creation"`
							Iterations []struct {
								InputTokens              int `json:"input_tokens"`
								OutputTokens             int `json:"output_tokens"`
								CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
								CacheReadInputTokens     int `json:"cache_read_input_tokens"`
							} `json:"iterations"`
						} `json:"usage"`
					} `json:"message"`
				}
				if err := json.Unmarshal([]byte(dataStr), &startEvt); err == nil {
					u := startEvt.Message.Usage
					result.CacheReadTokens = u.CacheReadInputTokens
					result.CacheWriteTokens = u.CacheCreationInputTokens
					result.InputTokens = u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
					if u.CacheCreation != nil {
						result.CacheWrite5mTokens = u.CacheCreation.Ephemeral5mInputTokens
						result.CacheWrite1hTokens = u.CacheCreation.Ephemeral1hInputTokens
					}
					if result.InputTokens == 0 && len(u.Iterations) > 0 {
						for _, it := range u.Iterations {
							result.InputTokens += it.InputTokens + it.CacheReadInputTokens + it.CacheCreationInputTokens
							result.CacheReadTokens += it.CacheReadInputTokens
							result.CacheWriteTokens += it.CacheCreationInputTokens
						}
					}
				}

			case "content_block_start":
				var blkStartEvt struct {
					Index        int             `json:"index"`
					ContentBlock json.RawMessage `json:"content_block"`
				}
				if err := json.Unmarshal([]byte(dataStr), &blkStartEvt); err == nil {
					var meta struct {
						Type      string `json:"type"`
						ID        string `json:"id"`
						Name      string `json:"name"`
						Thinking  string `json:"thinking"`
						Signature string `json:"signature"`
						Data      string `json:"data"`
					}
					if err := json.Unmarshal(blkStartEvt.ContentBlock, &meta); err == nil {
						switch meta.Type {
						case "tool_use":
							toolBlocksByIndex[blkStartEvt.Index] = &anthropicToolBuilder{
								id:   meta.ID,
								name: meta.Name,
							}
							if cb.OnToolStream != nil {
								cb.OnToolStream(meta.Name, 0, "")
							}
						case "thinking":
							tb := &anthropicThinkBuilder{}
							if meta.Thinking != "" {
								tb.text.WriteString(meta.Thinking)
							}
							if meta.Signature != "" {
								tb.signature.WriteString(meta.Signature)
							}
							thinkBlocksByIndex[blkStartEvt.Index] = tb
						case "redacted_thinking":
							if meta.Data != "" {
								rawReplayParts = append(rawReplayParts, map[string]any{
									"type": "redacted_thinking",
									"data": meta.Data,
								})
							}
						case "compaction":
							var rawMap map[string]any
							if err := json.Unmarshal(blkStartEvt.ContentBlock, &rawMap); err == nil && len(rawMap) > 0 {
								rawReplayParts = append(rawReplayParts, rawMap)
							}
						}
					}
				}

			case "content_block_delta":
				var deltaEvt struct {
					Index int `json:"index"`
					Delta struct {
						Type        string `json:"type"`
						Text        string `json:"text"`
						Thinking    string `json:"thinking"`
						Signature   string `json:"signature"`
						PartialJSON string `json:"partial_json"`
					} `json:"delta"`
				}
				if err := json.Unmarshal([]byte(dataStr), &deltaEvt); err == nil {
					switch deltaEvt.Delta.Type {
					case "text_delta":
						if deltaEvt.Delta.Text != "" {
							parser.FeedContent(deltaEvt.Delta.Text)
						}
					case "thinking_delta":
						if deltaEvt.Delta.Thinking != "" {
							parser.FeedThinking(deltaEvt.Delta.Thinking)
							if tb, ok := thinkBlocksByIndex[deltaEvt.Index]; ok {
								tb.text.WriteString(deltaEvt.Delta.Thinking)
							}
						}
					case "signature_delta":
						if deltaEvt.Delta.Signature != "" {
							tb, ok := thinkBlocksByIndex[deltaEvt.Index]
							if !ok {
								tb = &anthropicThinkBuilder{}
								thinkBlocksByIndex[deltaEvt.Index] = tb
							}
							tb.signature.WriteString(deltaEvt.Delta.Signature)
						}
					case "input_json_delta":
						if tb, ok := toolBlocksByIndex[deltaEvt.Index]; ok {
							tb.json.WriteString(deltaEvt.Delta.PartialJSON)
							if cb.OnToolStream != nil {
								raw := tb.json.String()
								preview := raw
								if len(preview) > 600 {
									preview = preview[:240] + "\n...\n" + preview[len(preview)-320:]
								}
								cb.OnToolStream(tb.name, len(raw), preview)
							}
						}
					}
				}

			case "content_block_stop":
				var stopEvt struct {
					Index int `json:"index"`
				}
				if err := json.Unmarshal([]byte(dataStr), &stopEvt); err == nil {
					if tb, ok := thinkBlocksByIndex[stopEvt.Index]; ok {
						if sig := tb.signature.String(); sig != "" {
							rawReplayParts = append(rawReplayParts, map[string]any{
								"type":      "thinking",
								"thinking":  tb.text.String(),
								"signature": sig,
							})
						}
						delete(thinkBlocksByIndex, stopEvt.Index)
					}
				}

			case "message_delta":
				var msgDeltaEvt struct {
					Delta struct {
						StopReason  string `json:"stop_reason"`
						StopDetails *struct {
							Type        string `json:"type"`
							Category    string `json:"category"`
							Explanation string `json:"explanation"`
						} `json:"stop_details"`
					} `json:"delta"`
					Usage struct {
						OutputTokens        int `json:"output_tokens"`
						OutputTokensDetails *struct {
							ThinkingTokens int `json:"thinking_tokens"`
						} `json:"output_tokens_details"`
					} `json:"usage"`
				}
				if err := json.Unmarshal([]byte(dataStr), &msgDeltaEvt); err == nil {
					if msgDeltaEvt.Usage.OutputTokens > 0 {
						result.OutputTokens = msgDeltaEvt.Usage.OutputTokens
					}
					if msgDeltaEvt.Usage.OutputTokensDetails != nil && msgDeltaEvt.Usage.OutputTokensDetails.ThinkingTokens > 0 {
						result.ReasoningTokens = msgDeltaEvt.Usage.OutputTokensDetails.ThinkingTokens
					}
					if msgDeltaEvt.Delta.StopReason != "" {
						stopReason = msgDeltaEvt.Delta.StopReason
					}
					if msgDeltaEvt.Delta.StopDetails != nil && msgDeltaEvt.Delta.StopDetails.Explanation != "" {
						refusalExplanation = fmt.Sprintf("[%s] %s", msgDeltaEvt.Delta.StopDetails.Category, msgDeltaEvt.Delta.StopDetails.Explanation)
					}
				}

			case "error":
				var errEvt struct {
					Error struct {
						Type    string `json:"type"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal([]byte(dataStr), &errEvt); err == nil && errEvt.Error.Message != "" {
					streamErrMsg = fmt.Sprintf("%s: %s", errEvt.Error.Type, errEvt.Error.Message)
				}

			case "message_stop":
				// Completed
			}
		}

		if err := scanner.Err(); err != nil && err != io.EOF {
			return nil, "", "", "", fmt.Errorf("error reading anthropic stream: %w", err)
		}

		// Flush any thinking blocks that didn't emit content_block_stop
		if len(thinkBlocksByIndex) > 0 {
			var tIndices []int
			for idx := range thinkBlocksByIndex {
				tIndices = append(tIndices, idx)
			}
			sort.Ints(tIndices)
			for _, idx := range tIndices {
				tb := thinkBlocksByIndex[idx]
				if sig := tb.signature.String(); sig != "" {
					rawReplayParts = append(rawReplayParts, map[string]any{
						"type":      "thinking",
						"thinking":  tb.text.String(),
						"signature": sig,
					})
				}
			}
		}
		if len(rawReplayParts) > 0 {
			result.RawParts = rawReplayParts
		}

		if len(toolBlocksByIndex) > 0 {
			var indices []int
			for idx := range toolBlocksByIndex {
				indices = append(indices, idx)
			}
			sort.Ints(indices)

			for _, idx := range indices {
				tb := toolBlocksByIndex[idx]
				args := make(map[string]any)
				rawJSON := strings.TrimSpace(tb.json.String())
				if rawJSON != "" {
					if err := json.Unmarshal([]byte(rawJSON), &args); err != nil {
						args = map[string]any{"_raw": rawJSON}
					}
				}
				result.ToolCalls = append(result.ToolCalls, ToolCall{
					ID:        tb.id,
					Name:      tb.name,
					Arguments: args,
				})
			}
		}

		content, thinking := parser.Result()
		result.Content = content
		result.Thinking = thinking
		result.StopReason = stopReason

		return result, stopReason, refusalExplanation, streamErrMsg, nil
	}

	result, stopReason, refusalExplanation, streamErrMsg, err := readStream(maxTokens, initialMode, effort, opts.SystemPrompt)
	if err != nil {
		return nil, err
	}

	if stopReason == "refusal" || (stopReason == "max_tokens" && strings.TrimSpace(result.Content) == "" && len(result.ToolCalls) == 0) {
		if stopReason == "refusal" && (initialMode == "adaptive_with_effort" || initialMode == "adaptive_only") {
			cleanPrompt := stripThinkInstructions(opts.SystemPrompt)
			result, stopReason, refusalExplanation, streamErrMsg, err = readStream(maxTokens, "plain", "none", cleanPrompt)
			if err != nil {
				return nil, err
			}
		} else if stopReason == "max_tokens" && strings.TrimSpace(result.Content) == "" && len(result.ToolCalls) == 0 && (effort == "max" || effort == "xhigh") {
			result, stopReason, refusalExplanation, streamErrMsg, err = readStream(maxTokens, initialMode, "high", opts.SystemPrompt)
			if err != nil {
				return nil, err
			}
		}
	}

	if stopReason == "refusal" && strings.TrimSpace(result.Content) == "" && len(result.ToolCalls) == 0 {
		return nil, fmt.Errorf("Anthropic API refusal (%s): %s", opts.Model, refusalExplanation)
	}
	if streamErrMsg != "" && strings.TrimSpace(result.Content) == "" && len(result.ToolCalls) == 0 {
		return nil, fmt.Errorf("Anthropic stream error (%s): %s", opts.Model, streamErrMsg)
	}

	return result, nil
}

func stripThinkInstructions(sysPrompt string) string {
	if !strings.Contains(sysPrompt, "<think>") && !strings.Contains(sysPrompt, "</think>") {
		return sysPrompt
	}
	var cleaned []string
	for _, line := range strings.Split(sysPrompt, "\n") {
		if strings.Contains(line, "<think>") || strings.Contains(line, "</think>") {
			continue
		}
		cleaned = append(cleaned, line)
	}
	return strings.Join(cleaned, "\n")
}
