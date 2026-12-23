package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDetectProviderDec2026(t *testing.T) {
	tests := []struct {
		model    string
		config   string
		expected string
	}{
		{"deepseek-v4-pro", "", "deepseek"},
		{"deepseek-v4.1-flash", "", "deepseek"},
		{"deepseek-flash", "", "deepseek"},
		{"deepseek-reasoner", "", "deepseek"},
		{"glm-5.3", "", "zai"},
		{"glm-5.4", "", "zai"},
		{"glm-5.3-flash", "", "zai"},
		{"zhipu/glm-5.3", "", "zai"},
		{"z-ai/glm-5.3", "", "zai"},
		{"MiniMax-M4", "", "minimax"},
		{"minimax-m3.1-flash", "", "minimax"},
		{"qwen4-max", "", "qwen"},
		{"qwen/deepseek-v4-pro", "", "qwen"},
		{"deepseek-v4.1-flash:cloud", "", "ollama"},
		{"deepseek-v4.1-flash:cloud", "ollama-api", "ollama-api"},
		{"magistral-medium-latest", "", "mistral"},
		{"gpt-6.3-astra", "", "openai"},
		{"grok-4.7", "", "xai"},
	}

	for _, tc := range tests {
		if got := DetectProvider(tc.model, tc.config); got != tc.expected {
			t.Errorf("DetectProvider(%q, %q) = %q; want %q", tc.model, tc.config, got, tc.expected)
		}
	}
}

func TestNormalizeAndResolveEffort(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"none", "none"},
		{"off", "none"},
		{"disabled", "none"},
		{"minimal", "minimal"},
		{"min", "minimal"},
		{"low", "low"},
		{"medium", "medium"},
		{"med", "medium"},
		{"balanced", "medium"},
		{"high", "high"},
		{"xhigh", "xhigh"},
		{"extra_high", "xhigh"},
		{"extra-high", "xhigh"},
		{"max", "max"},
		{"maximum", "max"},
		{"", "auto"},
		{"auto", "auto"},
	}
	for _, tc := range cases {
		if got := NormalizeEffort(tc.in); got != tc.want {
			t.Errorf("NormalizeEffort(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}

	// Verify distinct xhigh/max preservation per provider
	if got := ResolveProviderEffort("xhigh", "gpt-6.3-astra", "openai"); got != "xhigh" {
		t.Errorf("expected xhigh for gpt-6.3-astra, got %q", got)
	}
	if got := ResolveProviderEffort("max", "gpt-6.3-astra", "openai"); got != "max" {
		t.Errorf("expected max for gpt-6.3-astra, got %q", got)
	}
	if got := ResolveProviderEffort("none", "gpt-6.3-astra", "openai"); got != "auto" {
		t.Errorf("expected none->auto for gpt-6.3-astra (none returns 400), got %q", got)
	}
	if got := ResolveProviderEffort("max", "grok-4.7", "xai"); got != "xhigh" {
		t.Errorf("expected max->xhigh for grok-4.7, got %q", got)
	}
	if got := ResolveProviderEffort("xhigh", "claude-opus-5-6", "anthropic"); got != "xhigh" {
		t.Errorf("expected xhigh for claude-opus-5-6, got %q", got)
	}
	if got := ResolveProviderEffort("xhigh", "qwen4-max", "qwen"); got != "xhigh" {
		t.Errorf("expected xhigh for qwen4-max, got %q", got)
	}
	if got := ResolveProviderEffort("max", "gemini-4-neon", "google"); got != "xhigh" {
		t.Errorf("expected max->xhigh for gemini-4-neon, got %q", got)
	}
	if got := ResolveProviderEffort("none", "glm-5.3", "zai"); got != "low" {
		t.Errorf("expected none->low for glm-5.3 (always-on reasoning), got %q", got)
	}
}

func TestSupportsReasoningEffortDec2026(t *testing.T) {
	yes := []struct{ model, provider string }{
		{"qwen4-max", "qwen"},
		{"qwen4-35b-a3b", "qwen"},
		{"openai/gpt-oss-120b", "groq"},
		{"qwen/qwen3.8-27b", "groq"},
		{"mistral-large-4", "mistral"},
		{"mistral-small-latest", "mistral"},
		{"gpt-oss-120b", "cerebras"},
		{"anthropic/claude-opus-5-6", "openrouter"},
		{"openai/gpt-6.3-astra", "openrouter"},
		{"google/gemini-4-carbon", "openrouter"},
		{"deepseek-v4-pro", "deepseek"},
		{"deepseek-flash", "deepseek"},
		{"glm-5.3", "zai"},
		{"MiniMax-M4", "minimax"},
		{"gpt-6.3-astra", "openai"},
		{"grok-4.7", "xai"},
		{"claude-opus-5-6", "anthropic"},
		{"gemini-4-neon", "google"},
		{"deepseek-v4.1-flash:cloud", "ollama"},
		{"qwen4-max:latest", "ollama"},
	}
	for _, tc := range yes {
		if !SupportsReasoningEffort(tc.model, tc.provider) {
			t.Errorf("expected SupportsReasoningEffort(%q, %q) == true", tc.model, tc.provider)
		}
	}

	no := []struct{ model, provider string }{
		{"gemini-2.0-flash", "google"},
		{"gemini-1.5-pro", "google"},
		{"gpt-4o", "openai"},
		{"llama-3.3-70b-versatile", "groq"},
	}
	for _, tc := range no {
		if SupportsReasoningEffort(tc.model, tc.provider) {
			t.Errorf("expected SupportsReasoningEffort(%q, %q) == false", tc.model, tc.provider)
		}
	}
}

func TestOpenAIResponsesStreamingAndReplay(t *testing.T) {
	var capturedBody map[string]any
	var capturedPath string
	var capturedGrokHeader string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedGrokHeader = r.Header.Get("x-grok-conv-id")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		events := []string{
			"event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_123\"}}",
			"event: response.reasoning_summary_text.delta\ndata: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"Thinking step 1. \"}",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Checking file.\"}",
			"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"id\":\"fc_1\",\"type\":\"function_call\",\"call_id\":\"call_42\",\"name\":\"read_file\"}}",
			"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"fc_1\",\"output_index\":1,\"delta\":\"{\\\"path\\\":\\\"a.go\\\"}\"}",
			"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"id\":\"rs_1\",\"type\":\"reasoning\",\"summary\":[{\"type\":\"summary_text\",\"text\":\"Thinking step 1. \"}],\"encrypted_content\":\"enc_abc_xyz\"}}",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_123\",\"status\":\"completed\",\"usage\":{\"input_tokens\":100,\"output_tokens\":40,\"input_tokens_details\":{\"cached_tokens\":60,\"cache_write_tokens\":20,\"cache_write_tokens_details\":{\"ttl_30m_tokens\":15,\"ttl_12h_tokens\":5}},\"output_tokens_details\":{\"reasoning_tokens\":18}}}}",
		}
		for _, e := range events {
			fmt.Fprintf(w, "%s\n\n", e)
			flusher.Flush()
		}
	}))
	defer ts.Close()

	res, err := ChatStream(context.Background(), ChatOptions{
		Model:           "gpt-6.3-astra",
		Provider:        "openai",
		SystemPrompt:    "Be concise.",
		BaseURLs:        map[string]string{"openai": ts.URL},
		APIKeys:         map[string]string{"openai": "sk-test"},
		ReasoningEffort: "xhigh",
		PromptCacheKey:  "conv-77",
		CacheTTL:        "12h",
		MaxTokens:       2048,
		ToolChoice:      "none",
		Messages: []Message{
			{
				Role: "assistant",
				RawParts: []map[string]any{
					{"id": "rs_prev", "type": "reasoning", "encrypted_content": "enc_prev", "summary": []any{}},
				},
			},
			{
				Role:      "user",
				Content:   "Inspect video and file",
				VideoRefs: []VideoReference{{FileID: "file_vid_1"}},
			},
		},
		Tools: []map[string]any{
			{"name": "read_file", "description": "Read a file", "parameters": map[string]any{"type": "object"}},
		},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("OpenAI Responses ChatStream failed: %v", err)
	}

	if capturedPath != "/responses" {
		t.Fatalf("expected /responses, got %s", capturedPath)
	}
	if capturedGrokHeader != "" {
		t.Errorf("did not expect x-grok-conv-id on openai, got %q", capturedGrokHeader)
	}
	if capturedBody["instructions"] != "Be concise." {
		t.Errorf("expected instructions set, got %v", capturedBody["instructions"])
	}
	if capturedBody["max_output_tokens"] != float64(2048) {
		t.Errorf("expected max_output_tokens=2048, got %v", capturedBody["max_output_tokens"])
	}
	if _, hasOldRetention := capturedBody["prompt_cache_retention"]; hasOldRetention {
		t.Errorf("must NOT send deprecated prompt_cache_retention")
	}
	pco, ok := capturedBody["prompt_cache_options"].(map[string]any)
	if !ok || pco["ttl"] != "12h" || pco["mode"] != "implicit" {
		t.Errorf("unexpected prompt_cache_options: %+v", capturedBody["prompt_cache_options"])
	}
	if capturedBody["prompt_cache_key"] != "conv-77" {
		t.Errorf("expected prompt_cache_key conv-77, got %v", capturedBody["prompt_cache_key"])
	}
	if capturedBody["tool_choice"] != "none" {
		t.Errorf("expected tool_choice=none, got %v", capturedBody["tool_choice"])
	}
	reasoningMap, ok := capturedBody["reasoning"].(map[string]any)
	if !ok || reasoningMap["effort"] != "xhigh" || reasoningMap["summary"] != "auto" {
		t.Errorf("unexpected reasoning obj: %+v", capturedBody["reasoning"])
	}
	// Verify replayed encrypted reasoning and input_video_reference
	inputSlice, _ := capturedBody["input"].([]any)
	foundEnc := false
	foundVid := false
	for _, it := range inputSlice {
		m, _ := it.(map[string]any)
		if m["type"] == "reasoning" && m["encrypted_content"] == "enc_prev" {
			foundEnc = true
		}
		if contentArr, ok := m["content"].([]any); ok {
			for _, cp := range contentArr {
				cm, _ := cp.(map[string]any)
				if cm["type"] == "input_video_reference" && cm["file_id"] == "file_vid_1" {
					foundVid = true
				}
			}
		}
	}
	if !foundEnc {
		t.Errorf("expected replayed encrypted_content item in input: %+v", inputSlice)
	}
	if !foundVid {
		t.Errorf("expected input_video_reference in input: %+v", inputSlice)
	}

	if res.ResponseID != "resp_123" || res.EncryptedReasoning != "enc_abc_xyz" {
		t.Errorf("unexpected metadata: id=%q enc=%q", res.ResponseID, res.EncryptedReasoning)
	}
	if res.Content != "Checking file." || res.Thinking != "Thinking step 1. " {
		t.Errorf("unexpected content/thinking: %q / %q", res.Content, res.Thinking)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_42" || res.ToolCalls[0].Arguments["path"] != "a.go" {
		t.Errorf("unexpected tool calls: %+v", res.ToolCalls)
	}
	if res.InputTokens != 100 || res.OutputTokens != 40 || res.CacheReadTokens != 60 || res.CacheWriteTokens != 20 || res.CacheWrite30mTokens != 15 || res.CacheWrite12hTokens != 5 || res.ReasoningTokens != 18 {
		t.Errorf("unexpected usage: %+v", res)
	}
}

func TestOpenAIResponsesIncompleteAndXAIHeaderAndCompact(t *testing.T) {
	var seenPath string
	var seenGrokConv string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenGrokConv = r.Header.Get("x-grok-conv-id")
		switch r.URL.Path {
		case "/responses":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: response.incomplete\ndata: {\"type\":\"response.incomplete\",\"response\":{\"id\":\"resp_inc\",\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"usage\":{\"input_tokens\":10,\"output_tokens\":50}}}\n\n")
		case "/responses/compact":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cmp_1","output":[{"type":"compaction","encrypted_content":"cmp_enc_1"}],"usage":{"input_tokens":500,"output_tokens":50}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	res, err := ChatStream(context.Background(), ChatOptions{
		Model:           "grok-4.7",
		Provider:        "xai",
		BaseURLs:        map[string]string{"xai": ts.URL},
		PromptCacheKey:  "grok-conv-99",
		ReasoningEffort: "max",
		Messages:        []Message{{Role: "user", Content: "hi"}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("xAI Responses failed: %v", err)
	}
	if seenPath != "/responses" || seenGrokConv != "grok-conv-99" {
		t.Errorf("expected /responses with x-grok-conv-id=grok-conv-99, got path=%q hdr=%q", seenPath, seenGrokConv)
	}
	if res.StopReason != "max_tokens" || res.IncompleteReason != "max_output_tokens" {
		t.Errorf("expected max_tokens / max_output_tokens, got %q / %q", res.StopReason, res.IncompleteReason)
	}

	cmp, err := CompactResponses(context.Background(), ChatOptions{
		Model:    "gpt-6.3-astra",
		Provider: "openai",
		BaseURLs: map[string]string{"openai": ts.URL},
		Messages: []Message{{Role: "user", Content: "very long history"}},
	})
	if err != nil {
		t.Fatalf("CompactResponses failed: %v", err)
	}
	if seenPath != "/responses/compact" || cmp.ID != "cmp_1" || len(cmp.Output) != 1 || cmp.InputTokens != 500 {
		t.Errorf("unexpected compact result: path=%q cmp=%+v", seenPath, cmp)
	}
}

func TestOpenAICompatNoSilentToolStripAndFields(t *testing.T) {
	var attempts atomic.Int32
	var capturedBody map[string]any
	var capturedReferer, capturedTitle string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		capturedReferer = r.Header.Get("HTTP-Referer")
		capturedTitle = r.Header.Get("X-OpenRouter-Title")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"bad tool parameter schema"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer ts.Close()

	// 1. Must NOT silently strip tools or retry on generic HTTP 400 tool error on /chat/completions.
	_, err := streamOpenAICompat(context.Background(), ChatOptions{
		Model:    "gpt-6-proxy",
		Provider: "openai",
		BaseURLs: map[string]string{"openai": ts.URL},
		MaxTokens: 512,
		Tools:     []map[string]any{{"name": "run_cmd", "parameters": map[string]any{"type": "object"}}},
		Messages:  []Message{{Role: "user", Content: "hi"}},
	}, StreamCallbacks{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected structured APIError(400), got %v", err)
	}
	if attempts.Load() != 1 {
		t.Errorf("expected NO silent tool-stripping retry, got %d attempts", attempts.Load())
	}
	if capturedBody["max_completion_tokens"] != float64(512) {
		t.Errorf("expected max_completion_tokens=512 on gpt-6, got %v", capturedBody["max_completion_tokens"])
	}
	if _, hasOld := capturedBody["max_tokens"]; hasOld {
		t.Errorf("must NOT send deprecated max_tokens on gpt-6")
	}

	// 2. Test include_usage + reasoning_content replay on DeepSeek + prompt_cache_key on Mistral + OpenRouter headers/reasoning_details
	attempts.Store(0)
	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedReferer = r.Header.Get("HTTP-Referer")
		capturedTitle = r.Header.Get("X-OpenRouter-Title")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_details\":[{\"type\":\"reasoning.text\",\"text\":\"r1\"}],\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: {\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":10,\"prompt_cache_hit_tokens\":12,\"completion_tokens_details\":{\"reasoning_tokens\":4}}}\n\ndata: [DONE]\n\n")
	}))
	defer ts2.Close()

	// DeepSeek: include_usage + reasoning_content replay
	dsRes, err := ChatStream(context.Background(), ChatOptions{
		Model:           "deepseek-v4-pro",
		Provider:        "deepseek",
		BaseURLs:        map[string]string{"deepseek": ts2.URL},
		ReasoningEffort: "high",
		Tools:           []map[string]any{{"name": "t1", "parameters": map[string]any{"type": "object"}}},
		Messages: []Message{
			{Role: "user", Content: "q"},
			{Role: "assistant", Thinking: "prev thought", ToolCalls: []ToolCall{{ID: "c1", Name: "t1", Arguments: map[string]any{}}}},
			{Role: "tool", ToolCallID: "c1", Content: "ok"},
		},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("DeepSeek stream failed: %v", err)
	}
	if so, _ := capturedBody["stream_options"].(map[string]any); so["include_usage"] != true {
		t.Errorf("expected stream_options.include_usage=true on deepseek, got %v", capturedBody["stream_options"])
	}
	msgs, _ := capturedBody["messages"].([]any)
	asst, _ := msgs[1].(map[string]any)
	if asst["reasoning_content"] != "prev thought" {
		t.Errorf("expected reasoning_content replayed on deepseek, got %v", asst["reasoning_content"])
	}
	if dsRes.CacheReadTokens != 12 || dsRes.ReasoningTokens != 4 {
		t.Errorf("unexpected deepseek usage: %+v", dsRes)
	}

	// OpenAI legacy /chat/completions must NOT inject reasoning_content
	_, err = streamOpenAICompat(context.Background(), ChatOptions{
		Model:    "gpt-4o",
		Provider: "openai",
		BaseURLs: map[string]string{"openai": ts2.URL},
		Tools:    []map[string]any{{"name": "t1", "parameters": map[string]any{"type": "object"}}},
		Messages: []Message{
			{Role: "user", Content: "q"},
			{Role: "assistant", Thinking: "should not inject", ToolCalls: []ToolCall{{ID: "c1", Name: "t1", Arguments: map[string]any{}}}},
			{Role: "tool", ToolCallID: "c1", Content: "ok"},
		},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("OpenAI compat stream failed: %v", err)
	}
	oaiMsgs, _ := capturedBody["messages"].([]any)
	oaiAsst, _ := oaiMsgs[1].(map[string]any)
	if _, hasRC := oaiAsst["reasoning_content"]; hasRC {
		t.Errorf("must NOT inject reasoning_content on native openai /chat/completions")
	}

	// Z.ai GLM-5.3 must NOT send thinking:disabled even when effort=none
	_, err = ChatStream(context.Background(), ChatOptions{
		Model:           "glm-5.3",
		Provider:        "zai",
		BaseURLs:        map[string]string{"zai": ts2.URL},
		ReasoningEffort: "none",
		Messages:        []Message{{Role: "user", Content: "q"}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Z.ai stream failed: %v", err)
	}
	if th, _ := capturedBody["thinking"].(map[string]any); th["type"] != "enabled" {
		t.Errorf("expected thinking.type=enabled for glm-5.3 even on none, got %v", capturedBody["thinking"])
	}

	// Qwen4 sends enable_thinking + reasoning_effort=xhigh
	_, err = ChatStream(context.Background(), ChatOptions{
		Model:           "qwen4-max",
		Provider:        "qwen",
		BaseURLs:        map[string]string{"qwen": ts2.URL},
		ReasoningEffort: "xhigh",
		Messages:        []Message{{Role: "user", Content: "q"}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Qwen4 stream failed: %v", err)
	}
	if capturedBody["enable_thinking"] != true || capturedBody["reasoning_effort"] != "xhigh" {
		t.Errorf("expected enable_thinking=true and reasoning_effort=xhigh for qwen4-max, got %+v", capturedBody)
	}

	// Mistral: prompt_cache_key + include_usage + tool_choice=none
	_, err = ChatStream(context.Background(), ChatOptions{
		Model:          "mistral-large-4",
		Provider:       "mistral",
		BaseURLs:       map[string]string{"mistral": ts2.URL},
		PromptCacheKey: "mistral-key-1",
		ToolChoice:     "none",
		Messages:       []Message{{Role: "user", Content: "q"}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Mistral stream failed: %v", err)
	}
	if capturedBody["prompt_cache_key"] != "mistral-key-1" || capturedBody["tool_choice"] != "none" {
		t.Errorf("expected prompt_cache_key and tool_choice=none on mistral, got %+v", capturedBody)
	}

	// OpenRouter: headers + reasoning object + reasoning_details replay
	orRes, err := ChatStream(context.Background(), ChatOptions{
		Model:           "anthropic/claude-opus-5-6",
		Provider:        "openrouter",
		BaseURLs:        map[string]string{"openrouter": ts2.URL},
		ReasoningEffort: "xhigh",
		Tools:           []map[string]any{{"name": "t1", "parameters": map[string]any{"type": "object"}}},
		Messages: []Message{
			{Role: "user", Content: "q"},
			{Role: "assistant", Content: "a", ReasoningDetails: json.RawMessage(`[{"type":"reasoning.text","text":"old"}]`)},
		},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("OpenRouter stream failed: %v", err)
	}
	if capturedReferer == "" || capturedTitle == "" {
		t.Errorf("expected HTTP-Referer and X-OpenRouter-Title headers, got %q / %q", capturedReferer, capturedTitle)
	}
	if rObj, _ := capturedBody["reasoning"].(map[string]any); rObj["effort"] != "xhigh" {
		t.Errorf("expected OpenRouter reasoning.effort=xhigh, got %v", capturedBody["reasoning"])
	}
	if !strings.Contains(string(orRes.ReasoningDetails), "reasoning.text") {
		t.Errorf("expected reasoning_details captured, got %s", string(orRes.ReasoningDetails))
	}
	orMsgs, _ := capturedBody["messages"].([]any)
	orAsst, _ := orMsgs[1].(map[string]any)
	if orAsst["reasoning_details"] == nil {
		t.Errorf("expected reasoning_details replayed on OpenRouter assistant turn")
	}
}

func TestAnthropicDec2026HeadersAdaptiveStopReasonAndReplay(t *testing.T) {
	var capturedVersion, capturedBeta string
	var capturedBody map[string]any

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedVersion = r.Header.Get("anthropic-version")
		capturedBeta = r.Header.Get("anthropic-beta")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)

		w.Header().Set("Content-Type", "text/event-stream")
		chunks := []string{
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"cache_read_input_tokens\":5,\"cache_creation_input_tokens\":20,\"cache_creation\":{\"ephemeral_5m_input_tokens\":8,\"ephemeral_1h_input_tokens\":12}}}}",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"Step A\"}}",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sig_xyz\"}}",
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"Done\"}}",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":100,\"output_tokens_details\":{\"thinking_tokens\":60}}}",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}",
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "%s\n\n", c)
		}
	}))
	defer ts.Close()

	res, err := ChatStream(context.Background(), ChatOptions{
		Model:             "claude-opus-5-6",
		Provider:          "anthropic",
		SystemPrompt:      "Static system",
		BaseURLs:          map[string]string{"anthropic": ts.URL},
		ReasoningEffort:   "xhigh",
		CacheTTL:          "1h",
		ToolChoice:        "none",
		ServerCompaction:  true,
		UseContextEditing: true,
		Tools:             []map[string]any{{"name": "t1", "parameters": map[string]any{"type": "object"}}},
		Messages: []Message{
			{Role: "user", Content: "hi"},
			{
				Role:    "assistant",
				Content: "prev",
				RawParts: []map[string]any{
					{"type": "thinking", "thinking": "old thought", "signature": "old_sig"},
				},
			},
			{Role: "user", Content: "next"},
		},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Anthropic stream failed: %v", err)
	}

	if capturedVersion != "2026-10-21" {
		t.Errorf("expected anthropic-version 2026-10-21, got %q", capturedVersion)
	}
	if !strings.Contains(capturedBeta, AnthropicBetaCompact) || !strings.Contains(capturedBeta, AnthropicBetaContextManagement) {
		t.Errorf("expected opt-in beta headers, got %q", capturedBeta)
	}
	for _, forbidden := range []string{"temperature", "top_p", "top_k"} {
		if _, exists := capturedBody[forbidden]; exists {
			t.Errorf("must NOT send %s on anthropic-version 2026-10-21", forbidden)
		}
	}
	if th, _ := capturedBody["thinking"].(map[string]any); th["type"] != "adaptive" || th["display"] != "summarized" {
		t.Errorf("expected adaptive summarized thinking, got %v", capturedBody["thinking"])
	}
	if oc, _ := capturedBody["output_config"].(map[string]any); oc["effort"] != "xhigh" {
		t.Errorf("expected output_config.effort=xhigh, got %v", capturedBody["output_config"])
	}
	if tc, _ := capturedBody["tool_choice"].(map[string]any); tc["type"] != "none" {
		t.Errorf("expected tool_choice={type:none}, got %v", capturedBody["tool_choice"])
	}
	// Verify ttl: 1h on system cache_control
	sysSlice, _ := capturedBody["system"].([]any)
	sysBlk, _ := sysSlice[0].(map[string]any)
	cc, _ := sysBlk["cache_control"].(map[string]any)
	if cc["ttl"] != "1h" {
		t.Errorf("expected cache_control ttl=1h on system, got %v", cc)
	}
	// Verify signed thinking block replayed
	msgs, _ := capturedBody["messages"].([]any)
	asstMsg, _ := msgs[1].(map[string]any)
	asstBlocks, _ := asstMsg["content"].([]any)
	firstBlk, _ := asstBlocks[0].(map[string]any)
	if firstBlk["type"] != "thinking" || firstBlk["signature"] != "old_sig" {
		t.Errorf("expected replayed signed thinking block, got %v", firstBlk)
	}

	if res.StopReason != "max_tokens" {
		t.Errorf("expected StopReason=max_tokens, got %q", res.StopReason)
	}
	if res.CacheWrite5mTokens != 8 || res.CacheWrite1hTokens != 12 || res.ReasoningTokens != 60 {
		t.Errorf("unexpected extended usage: %+v", res)
	}
	if len(res.RawParts) != 1 || res.RawParts[0]["signature"] != "sig_xyz" {
		t.Errorf("expected captured signed thinking in RawParts, got %+v", res.RawParts)
	}
}

func TestGeminiHeaderFinishReasonParallelSigAndInteractions(t *testing.T) {
	var seenQuery, seenAPIKey, seenPath string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery
		seenAPIKey = r.Header.Get("x-goog-api-key")
		switch {
		case strings.HasSuffix(r.URL.Path, ":streamGenerateContent"):
			w.Header().Set("Content-Type", "text/event-stream")
			chunks := []string{
				`data: {"candidates":[{"content":{"parts":[{"functionCall":{"id":"c1","name":"tool_a","args":{"a":1}}},{"functionCall":{"id":"c2","name":"tool_b","args":{"b":2}},"thoughtSignature":"sig_call_2"}]},"finishReason":"MAX_TOKENS"}]}`,
			}
			for _, c := range chunks {
				fmt.Fprintf(w, "%s\n\n", c)
			}
		case r.URL.Path == "/interactions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"int_99","finish_reason":"STOP","outputs":[{"type":"text","text":"From interactions"}],"usage":{"total_input_tokens":15,"total_output_tokens":10,"total_thought_tokens":5,"total_cached_input_tokens":8}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	res, err := ChatStream(context.Background(), ChatOptions{
		Model:           "gemini-4-neon",
		Provider:        "google",
		BaseURLs:        map[string]string{"google": ts.URL},
		APIKeys:         map[string]string{"google": "gem-secret"},
		ReasoningEffort: "xhigh",
		Messages:        []Message{{Role: "user", Content: "hi"}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Gemini stream failed: %v", err)
	}
	if strings.Contains(seenQuery, "key=") {
		t.Errorf("must NOT pass API key in URL query string: %q", seenQuery)
	}
	if seenAPIKey != "gem-secret" {
		t.Errorf("expected x-goog-api-key header gem-secret, got %q", seenAPIKey)
	}
	if res.StopReason != "max_tokens" {
		t.Errorf("expected StopReason=max_tokens, got %q", res.StopReason)
	}
	if len(res.RawParts) != 2 {
		t.Errorf("expected 2 RawParts captured, got %d", len(res.RawParts))
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(res.ToolCalls))
	}
	// Critical parallel ThoughtSignature isolation: call 2's signature MUST NOT overwrite call 1!
	if res.ToolCalls[0].ThoughtSignature != "" {
		t.Errorf("ToolCalls[0].ThoughtSignature was corrupted by ToolCalls[1]: %q", res.ToolCalls[0].ThoughtSignature)
	}
	if res.ToolCalls[1].ThoughtSignature != "sig_call_2" {
		t.Errorf("expected ToolCalls[1].ThoughtSignature=sig_call_2, got %q", res.ToolCalls[1].ThoughtSignature)
	}

	// Opt-in Interactions API
	intRes, err := CallGeminiInteraction(context.Background(), ChatOptions{
		Model:    "gemini-4-neon",
		Provider: "google",
		BaseURLs: map[string]string{"google": ts.URL},
		APIKeys:  map[string]string{"google": "gem-secret"},
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("CallGeminiInteraction failed: %v", err)
	}
	if seenPath != "/interactions" || intRes.ResponseID != "int_99" || intRes.Content != "From interactions" || intRes.CacheReadTokens != 8 {
		t.Errorf("unexpected interaction result: path=%q res=%+v", seenPath, intRes)
	}
}

func TestOllamaThinkKeyMediumCachedTokensShowAndKeepAlive(t *testing.T) {
	var showCalls atomic.Int32
	var capturedPayload map[string]any

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			showCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model_info":{"deepseek2.context_length":262144},"thinking":{"values":["low","medium","high","max"],"default":"medium"}}`))
		case "/api/chat":
			_ = json.NewDecoder(r.Body).Decode(&capturedPayload)
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"ok"},"done":true,"prompt_eval_count":1000,"prompt_eval_cached_count":850,"eval_count":20}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// Huge prompt (~100k tokens) on non-:cloud deepseek-v4.1-flash:1214 should scale past 65536 using /api/show context_length!
	hugeMsg := strings.Repeat("a", 300000)
	res, err := ChatStream(context.Background(), ChatOptions{
		Model:           "deepseek-v4.1-flash:1214",
		Provider:        "ollama",
		OllamaBaseURL:   ts.URL,
		ReasoningEffort: "medium",
		Messages:        []Message{{Role: "user", Content: hugeMsg}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Ollama ChatStream failed: %v", err)
	}

	if _, hasOldKey := capturedPayload["thinking"]; hasOldKey {
		t.Errorf("must NOT send wrong key 'thinking'; must send 'think'")
	}
	if capturedPayload["think"] != "medium" {
		t.Errorf("expected think='medium' preserved, got %v", capturedPayload["think"])
	}
	if capturedPayload["keep_alive"] != "15m" {
		t.Errorf("expected default keep_alive='15m', got %v", capturedPayload["keep_alive"])
	}
	optsMap, _ := capturedPayload["options"].(map[string]any)
	numCtx, _ := optsMap["num_ctx"].(float64)
	if numCtx <= 65536 {
		t.Errorf("expected non-:cloud model with /api/show 262144 to exceed 65536 num_ctx clamp, got %v", numCtx)
	}
	if res.CacheReadTokens != 850 {
		t.Errorf("expected prompt_eval_cached_count=850 mapped to CacheReadTokens, got %d", res.CacheReadTokens)
	}

	// Second call must hit /api/show cache (no extra /api/show HTTP request).
	_, err = ChatStream(context.Background(), ChatOptions{
		Model:           "deepseek-v4.1-flash:1214",
		Provider:        "ollama",
		OllamaBaseURL:   ts.URL,
		ReasoningEffort: "none",
		Messages:        []Message{{Role: "user", Content: "hi"}},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("Ollama second ChatStream failed: %v", err)
	}
	if capturedPayload["think"] != false {
		t.Errorf("expected explicit boolean think=false for none, got %v", capturedPayload["think"])
	}
	if showCalls.Load() != 1 {
		t.Errorf("expected /api/show cached (1 call), got %d calls", showCalls.Load())
	}
}
