package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func isGeminiRawPart(part map[string]any) bool {
	if _, hasType := part["type"]; hasType {
		return false
	}
	for _, k := range []string{"text", "thought", "functionCall", "inlineData", "functionResponse"} {
		if _, ok := part[k]; ok {
			return true
		}
	}
	return false
}

func prepareGeminiContents(messages []Message) []map[string]any {
	var contents []map[string]any

	for _, msg := range messages {
		switch msg.Role {
		case "assistant":
			var geminiRaw []map[string]any
			for _, p := range msg.RawParts {
				if isGeminiRawPart(p) {
					geminiRaw = append(geminiRaw, p)
				}
			}
			if len(geminiRaw) > 0 {
				contents = append(contents, map[string]any{
					"role":  "model",
					"parts": geminiRaw,
				})
				continue
			}

			var parts []map[string]any
			if msg.Thinking != "" {
				thoughtPart := map[string]any{
					"thought": true,
					"text":    msg.Thinking,
				}
				if msg.ThoughtSignature != "" && len(msg.ToolCalls) == 0 {
					thoughtPart["thoughtSignature"] = msg.ThoughtSignature
				}
				parts = append(parts, thoughtPart)
			}
			if msg.Content != "" {
				parts = append(parts, map[string]any{"text": msg.Content})
			}
			for i, tc := range msg.ToolCalls {
				args := tc.Arguments
				if args == nil {
					args = map[string]any{}
				}
				fc := map[string]any{
					"name": tc.Name,
					"args": args,
				}
				if tc.ID != "" {
					fc["id"] = tc.ID
				}
				fcPart := map[string]any{
					"functionCall": fc,
				}
				sig := tc.ThoughtSignature
				if sig == "" && i == 0 {
					sig = msg.ThoughtSignature
				}
				if sig == "" && i == 0 {
					// Official Google Gemini API sentinel fallback for missing thought_signature
					sig = "skip_thought_signature_validator"
				}
				if sig != "" {
					fcPart["thoughtSignature"] = sig
				}
				parts = append(parts, fcPart)
			}
			if len(parts) > 0 {
				contents = append(contents, map[string]any{
					"role":  "model",
					"parts": parts,
				})
			}

		case "tool":
			toolName := msg.ToolName
			if toolName == "" {
				toolName = "tool"
			}
			fr := map[string]any{
				"name": toolName,
				"response": map[string]any{
					"result": msg.Content,
				},
			}
			if msg.ToolCallID != "" {
				fr["id"] = msg.ToolCallID
			}
			frPart := map[string]any{
				"functionResponse": fr,
			}
			if len(contents) > 0 && contents[len(contents)-1]["role"] == "user" {
				if existingParts, ok := contents[len(contents)-1]["parts"].([]map[string]any); ok && len(existingParts) > 0 {
					if _, isFR := existingParts[0]["functionResponse"]; isFR {
						contents[len(contents)-1]["parts"] = append(existingParts, frPart)
						continue
					}
				}
			}
			contents = append(contents, map[string]any{
				"role":  "user",
				"parts": []map[string]any{frPart},
			})

		default: // "user"
			var parts []map[string]any
			for _, img := range msg.Images {
				mime := img.MimeType
				if mime == "" {
					mime = "image/png"
				}
				parts = append(parts, map[string]any{
					"inlineData": map[string]any{
						"mimeType": mime,
						"data":     img.Data,
					},
				})
			}
			if msg.Content != "" {
				parts = append(parts, map[string]any{"text": msg.Content})
			}
			if len(parts) > 0 {
				contents = append(contents, map[string]any{
					"role":  "user",
					"parts": parts,
				})
			}
		}
	}

	var mergedContents []map[string]any
	for _, c := range contents {
		if len(mergedContents) == 0 {
			mergedContents = append(mergedContents, c)
			continue
		}
		last := mergedContents[len(mergedContents)-1]
		if last["role"] == c["role"] {
			var lastParts []map[string]any
			if lp, ok := last["parts"].([]map[string]any); ok {
				lastParts = lp
			} else if lpRaw, ok := last["parts"].([]any); ok {
				for _, p := range lpRaw {
					if pm, ok := p.(map[string]any); ok {
						lastParts = append(lastParts, pm)
					}
				}
			}
			var cParts []map[string]any
			if cp, ok := c["parts"].([]map[string]any); ok {
				cParts = cp
			} else if cpRaw, ok := c["parts"].([]any); ok {
				for _, p := range cpRaw {
					if pm, ok := p.(map[string]any); ok {
						cParts = append(cParts, pm)
					}
				}
			}
			last["parts"] = append(lastParts, cParts...)
		} else {
			mergedContents = append(mergedContents, c)
		}
	}

	if len(mergedContents) > 0 && mergedContents[0]["role"] == "model" {
		mergedContents = append([]map[string]any{{
			"role": "user",
			"parts": []map[string]any{
				{"text": "[Context from prior session]"},
			},
		}}, mergedContents...)
	}

	return mergedContents
}

func prepareGeminiTools(tools []map[string]any) []any {
	var decls []map[string]any
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		desc, _ := tool["description"].(string)
		params := tool["parameters"]
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		cleanParams := sanitizeSchema(params)
		decls = append(decls, map[string]any{
			"name":        name,
			"description": desc,
			"parameters":  cleanParams,
		})
	}

	return []any{
		map[string]any{
			"functionDeclarations": decls,
		},
	}
}

func normalizeGeminiFinishReason(reason string) string {
	switch strings.ToUpper(strings.TrimSpace(reason)) {
	case "":
		return ""
	case "MAX_TOKENS":
		return "max_tokens"
	case "STOP":
		return "stop"
	default:
		return reason
	}
}

func streamGemini(ctx context.Context, opts ChatOptions, cb StreamCallbacks) (*ChatResult, error) {
	baseURL := getBaseURL(opts, "google", "https://generativelanguage.googleapis.com/v1beta")
	apiKey := getAPIKey(opts, "google", "GEMINI_API_KEY", "GOOGLE_API_KEY")

	// Auth via x-goog-api-key header (never ?key= URL query param).
	endpoint := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", strings.TrimRight(baseURL, "/"), opts.Model)

	payload := map[string]any{
		"contents": prepareGeminiContents(opts.Messages),
	}
	if opts.SystemPrompt != "" {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{
				{"text": opts.SystemPrompt},
			},
		}
	}
	if len(opts.Tools) > 0 {
		payload["tools"] = prepareGeminiTools(opts.Tools)
	}
	if tc := strings.TrimSpace(opts.ToolChoice); tc != "" {
		var mode string
		var allowed []string
		switch strings.ToLower(tc) {
		case "none":
			mode = "NONE"
		case "auto":
			mode = "AUTO"
		case "required", "any":
			mode = "ANY"
		default:
			mode = "ANY"
			allowed = []string{tc}
		}
		fcCfg := map[string]any{"mode": mode}
		if len(allowed) > 0 {
			fcCfg["allowedFunctionNames"] = allowed
		}
		payload["toolConfig"] = map[string]any{
			"functionCallingConfig": fcCfg,
		}
	}

	genCfg := map[string]any{}
	if opts.MaxTokens > 0 {
		maxOut := opts.MaxTokens
		if maxOut > 65536 {
			maxOut = 65536
		}
		genCfg["maxOutputTokens"] = maxOut
	}

	lowerModel := strings.ToLower(opts.Model)
	effort := ResolveProviderEffort(opts.ReasoningEffort, opts.Model, "google")
	supportsThinking := SupportsReasoningEffort(opts.Model, "google")
	supportsThinkingLevel := strings.Contains(lowerModel, "gemini-4") ||
		strings.Contains(lowerModel, "gemini-3") ||
		strings.Contains(lowerModel, "antigravity") ||
		strings.Contains(lowerModel, "deep-research")

	sendGeminiReq := func(mode string) (*http.Response, error) {
		reqPayload := make(map[string]any, len(payload)+1)
		for k, v := range payload {
			reqPayload[k] = v
		}
		cfgCopy := make(map[string]any, len(genCfg)+1)
		for k, v := range genCfg {
			cfgCopy[k] = v
		}
		if mode == "with_level" {
			tc := map[string]any{
				"includeThoughts": effort != "none",
			}
			switch effort {
			case "none", "minimal":
				tc["thinkingLevel"] = "MINIMAL"
			case "low":
				tc["thinkingLevel"] = "LOW"
			case "medium":
				tc["thinkingLevel"] = "MEDIUM"
			case "xhigh", "max":
				if strings.Contains(lowerModel, "gemini-4") {
					tc["thinkingLevel"] = "XHIGH"
				} else {
					tc["thinkingLevel"] = "HIGH"
				}
			default: // "high", "auto"
				tc["thinkingLevel"] = "HIGH"
			}
			cfgCopy["thinkingConfig"] = tc
		} else if mode == "thoughts_only" && effort != "none" {
			cfgCopy["thinkingConfig"] = map[string]any{
				"includeThoughts": true,
			}
		}
		if len(cfgCopy) > 0 {
			reqPayload["generationConfig"] = cfgCopy
		}

		bodyBytes, err := json.Marshal(reqPayload)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal gemini payload: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, fmt.Errorf("failed to create gemini request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Unjess-Daemon/1.0")
		if apiKey != "" {
			req.Header.Set("x-goog-api-key", apiKey)
		}
		return http.DefaultClient.Do(req)
	}

	initialMode := "plain"
	if supportsThinking {
		if supportsThinkingLevel {
			initialMode = "with_level"
		} else if effort != "none" {
			initialMode = "thoughts_only"
		}
	}

	// Single request here; transient 429/502/503/504 backoff retries live strictly in ChatStream (no double retry stack).
	resp, err := sendGeminiReq(initialMode)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to Gemini at %s: %w", endpoint, err)
	}
	if resp.StatusCode == http.StatusBadRequest && initialMode != "plain" {
		errBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		errText := string(errBytes)
		errLower := strings.ToLower(errText)
		if strings.Contains(errLower, "thinking") {
			nextMode := "plain"
			if initialMode == "with_level" && effort != "none" {
				nextMode = "thoughts_only"
			}
			resp, err = sendGeminiReq(nextMode)
			if err != nil {
				return nil, fmt.Errorf("cannot connect to Gemini at %s: %w", endpoint, err)
			}
		} else {
			return nil, &APIError{
				Provider:   "google",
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
			Provider:   "google",
			Model:      opts.Model,
			StatusCode: resp.StatusCode,
			Body:       string(errBytes),
		}
	}

	parser := NewThinkStreamParser(cb)
	result := &ChatResult{}

	type geminiChunk struct {
		Candidates []struct {
			FinishReason string `json:"finishReason"`
			Content      struct {
				Parts []json.RawMessage `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		PromptFeedback *struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		UsageMetadata *struct {
			PromptTokenCount        int `json:"promptTokenCount"`
			CandidatesTokenCount    int `json:"candidatesTokenCount"`
			ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
			CachedContentTokenCount int `json:"cachedContentTokenCount"`
		} `json:"usageMetadata"`
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	callSeq := 0
	latestThoughtSig := ""

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "" || dataStr == "[DONE]" {
			continue
		}

		var chunk geminiChunk
		if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
			continue
		}

		if chunk.PromptFeedback != nil && chunk.PromptFeedback.BlockReason != "" {
			result.StopReason = "blocked:" + chunk.PromptFeedback.BlockReason
		}

		if chunk.UsageMetadata != nil {
			result.InputTokens = chunk.UsageMetadata.PromptTokenCount
			result.OutputTokens = chunk.UsageMetadata.CandidatesTokenCount + chunk.UsageMetadata.ThoughtsTokenCount
			if chunk.UsageMetadata.CachedContentTokenCount > 0 {
				result.CacheReadTokens = chunk.UsageMetadata.CachedContentTokenCount
			}
		}

		for _, cand := range chunk.Candidates {
			if cand.FinishReason != "" {
				result.StopReason = normalizeGeminiFinishReason(cand.FinishReason)
			}
			for _, rawPartBytes := range cand.Content.Parts {
				// Preserve exact raw part for faithful multi-turn replay.
				var rawPartMap map[string]any
				if err := json.Unmarshal(rawPartBytes, &rawPartMap); err == nil && len(rawPartMap) > 0 {
					result.RawParts = append(result.RawParts, rawPartMap)
				}

				var part struct {
					Text             string `json:"text"`
					Thought          bool   `json:"thought"`
					ThoughtSignature string `json:"thoughtSignature"`
					ThoughtSigSnake  string `json:"thought_signature"`
					FunctionCall     *struct {
						ID   string         `json:"id,omitempty"`
						Name string         `json:"name"`
						Args map[string]any `json:"args"`
					} `json:"functionCall"`
				}
				if err := json.Unmarshal(rawPartBytes, &part); err != nil {
					continue
				}

				sig := part.ThoughtSignature
				if sig == "" {
					sig = part.ThoughtSigSnake
				}
				if sig != "" {
					result.ThoughtSignature = sig
					// Only track thought-part signatures as turn-level fallback; NEVER copy
					// a sibling functionCall's signature onto ToolCalls[0].
					if part.FunctionCall == nil {
						latestThoughtSig = sig
					}
				}

				if part.Thought {
					parser.FeedThinking(part.Text)
				} else if part.Text != "" {
					parser.FeedContent(part.Text)
				}

				if part.FunctionCall != nil {
					callSeq++
					tcID := part.FunctionCall.ID
					if tcID == "" {
						tcID = fmt.Sprintf("call_%s_%d_%d", part.FunctionCall.Name, time.Now().UnixNano()%1000000, callSeq)
					}
					args := part.FunctionCall.Args
					if args == nil {
						args = map[string]any{}
					}
					// Strictly associate signature with this specific functionCall part.
					result.ToolCalls = append(result.ToolCalls, ToolCall{
						ID:               tcID,
						Name:             part.FunctionCall.Name,
						Arguments:        args,
						ThoughtSignature: sig,
					})
					if cb.OnToolStream != nil {
						rawBytes, _ := json.Marshal(args)
						preview := string(rawBytes)
						if len(preview) > 600 {
							preview = preview[:240] + "\n...\n" + preview[len(preview)-320:]
						}
						cb.OnToolStream(part.FunctionCall.Name, len(rawBytes), preview)
					}
				}
			}
		}
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return nil, fmt.Errorf("error reading gemini stream: %w", err)
	}

	content, thinking := parser.Result()
	result.Content = content
	result.Thinking = thinking

	// Only attach a turn-level thought-part signature to ToolCalls[0] when no call carried its own.
	if len(result.ToolCalls) > 0 && result.ToolCalls[0].ThoughtSignature == "" && latestThoughtSig != "" {
		result.ToolCalls[0].ThoughtSignature = latestThoughtSig
	}

	return result, nil
}

// CallGeminiInteraction calls the opt-in stateful POST /v1beta/interactions endpoint.
// It uses the x-goog-api-key header (never ?key= query params) and returns a standard ChatResult.
func CallGeminiInteraction(ctx context.Context, opts ChatOptions) (*ChatResult, error) {
	baseURL := getBaseURL(opts, "google", "https://generativelanguage.googleapis.com/v1beta")
	apiKey := getAPIKey(opts, "google", "GEMINI_API_KEY", "GOOGLE_API_KEY")
	endpoint := strings.TrimRight(baseURL, "/") + "/interactions"

	var inputItems []map[string]any
	for _, msg := range opts.Messages {
		switch msg.Role {
		case "tool":
			inputItems = append(inputItems, map[string]any{
				"type":    "function_result",
				"call_id": msg.ToolCallID,
				"name":    msg.ToolName,
				"result":  msg.Content,
			})
		case "assistant":
			if msg.Content != "" {
				inputItems = append(inputItems, map[string]any{
					"type": "text",
					"role": "model",
					"text": msg.Content,
				})
			}
		default:
			if msg.Content != "" {
				inputItems = append(inputItems, map[string]any{
					"type": "text",
					"role": "user",
					"text": msg.Content,
				})
			}
		}
	}

	payload := map[string]any{
		"model": opts.Model,
		"input": inputItems,
		"store": opts.Store,
	}
	if opts.SystemPrompt != "" {
		payload["system_instruction"] = opts.SystemPrompt
	}
	if opts.PreviousResponseID != "" {
		payload["previous_interaction_id"] = opts.PreviousResponseID
	}
	if len(opts.Tools) > 0 {
		payload["tools"] = prepareGeminiTools(opts.Tools)
	}
	genCfg := map[string]any{}
	if opts.MaxTokens > 0 {
		genCfg["max_output_tokens"] = opts.MaxTokens
	}
	if len(genCfg) > 0 {
		payload["generation_config"] = genCfg
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal gemini interaction payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create gemini interaction request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Unjess-Daemon/1.0")
	if apiKey != "" {
		req.Header.Set("x-goog-api-key", apiKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to Gemini interactions API at %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{
			Provider:   "google",
			Model:      opts.Model,
			StatusCode: resp.StatusCode,
			Body:       string(respBytes),
		}
	}

	var parsed struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		FinishReason string `json:"finish_reason"`
		Outputs      []struct {
			Type             string         `json:"type"`
			Text             string         `json:"text"`
			ID               string         `json:"id"`
			Name             string         `json:"name"`
			Arguments        map[string]any `json:"arguments"`
			ThoughtSignature string         `json:"thought_signature"`
		} `json:"outputs"`
		Usage *struct {
			TotalInputTokens       int `json:"total_input_tokens"`
			TotalOutputTokens      int `json:"total_output_tokens"`
			TotalThoughtTokens     int `json:"total_thought_tokens"`
			TotalCachedInputTokens int `json:"total_cached_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse gemini interaction response: %w", err)
	}

	res := &ChatResult{
		ResponseID: parsed.ID,
		StopReason: normalizeGeminiFinishReason(parsed.FinishReason),
	}
	if res.StopReason == "" && parsed.Status != "" {
		res.StopReason = parsed.Status
	}
	var textBuf, thinkBuf strings.Builder
	for _, out := range parsed.Outputs {
		switch out.Type {
		case "text":
			textBuf.WriteString(out.Text)
		case "thought":
			thinkBuf.WriteString(out.Text)
			if out.ThoughtSignature != "" {
				res.ThoughtSignature = out.ThoughtSignature
			}
		case "function_call":
			args := out.Arguments
			if args == nil {
				args = map[string]any{}
			}
			res.ToolCalls = append(res.ToolCalls, ToolCall{
				ID:               out.ID,
				Name:             out.Name,
				Arguments:        args,
				ThoughtSignature: out.ThoughtSignature,
			})
		}
	}
	res.Content = textBuf.String()
	res.Thinking = thinkBuf.String()
	if parsed.Usage != nil {
		res.InputTokens = parsed.Usage.TotalInputTokens
		res.OutputTokens = parsed.Usage.TotalOutputTokens + parsed.Usage.TotalThoughtTokens
		res.ReasoningTokens = parsed.Usage.TotalThoughtTokens
		res.CacheReadTokens = parsed.Usage.TotalCachedInputTokens
	}
	return res, nil
}
