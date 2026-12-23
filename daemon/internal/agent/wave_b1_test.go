package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"unjess-daemon/internal/config"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
)

func TestLazyMCP_No540SchemaDumpAndReadOnlyBlocksMCPCall(t *testing.T) {
	// Simulate 540 MCP tools across 10 servers where default Eager=false -> 0 eager tools!
	var allSummaries []mcp.ServerSummary
	for s := 0; s < 10; s++ {
		allSummaries = append(allSummaries, mcp.ServerSummary{
			Name:      fmt.Sprintf("srv_%02d", s),
			ToolCount: 54,
			Connected: true,
			Eager:     false,
			Summary:   "tool_a, tool_b, tool_c, tool_d, ... (+50 more)",
		})
	}

	// Main turn: 0 eager tools + hasMCPServers=true => includes mcp_search & mcp_call, NEVER 540 schemas!
	mainDefs := buildActiveToolDefinitions("Coding", "refactor main.go", false, nil, nil, nil, true)
	names := make(map[string]bool)
	for _, d := range mainDefs {
		names[toolDefName(d)] = true
	}
	if !names["mcp_search"] || !names["mcp_call"] {
		t.Fatalf("expected mcp_search and mcp_call when MCP servers are connected, got %v", names)
	}
	if len(mainDefs) > 40 {
		t.Fatalf("expected compact lazy MCP tool list (<=40 tools), got %d", len(mainDefs))
	}

	// Explicitly eager tool IS included deterministically.
	eager := []mcp.ToolInfo{
		{Server: "alpha", Name: "ping", PrefixedName: "mcp_alpha_ping", Description: "Ping", Parameters: map[string]any{"type": "object"}},
	}
	withEager := buildActiveToolDefinitions("Coding", "check status", false, nil, eager, nil, true)
	hasPing := false
	for _, d := range withEager {
		if toolDefName(d) == "mcp_alpha_ping" {
			hasPing = true
		}
	}
	if !hasPing {
		t.Fatalf("expected explicit eager tool mcp_alpha_ping to be included")
	}

	// Read-only subagent: has mcp_search, MUST NOT have mcp_call!
	roDefs := buildActiveToolDefinitionsForSubagent(true, nil, true)
	roNames := make(map[string]bool)
	for _, d := range roDefs {
		roNames[toolDefName(d)] = true
	}
	if !roNames["mcp_search"] {
		t.Fatalf("expected read-only subagent to have mcp_search")
	}
	if roNames["mcp_call"] {
		t.Fatalf("expected read-only subagent NOT to have mcp_call")
	}

	// Compact server summary block stays tiny (~150-250 tokens vs ~5-8k).
	summaryBlock := formatCompactMCPServerSummaries(allSummaries)
	if !strings.Contains(summaryBlock, "srv_00 (54 tools, connected)") || !strings.Contains(summaryBlock, "mcp_search") {
		t.Fatalf("unexpected compact MCP summary block:\n%s", summaryBlock)
	}
	if len(summaryBlock) > 1600 {
		t.Fatalf("expected compact MCP server summary (<1600 chars), got %d chars", len(summaryBlock))
	}

	// Read-only mcp_call handler must reject invocation.
	hm, ws := setupTestManager(t)
	ex := tools.NewToolExecutor(ws, 10)
	ex.ReadOnly = true
	s := &turnLoopState{wsPath: ws, executor: ex, mcpMgr: mcp.NewManagerWithConfig(nil, ws)}
	out, ok := hm.handleMCPCallTool(context.Background(), s, llm.ToolCall{
		ID:        "c1",
		Name:      "mcp_call",
		Arguments: map[string]any{"server": "srv_00", "tool": "write_x"},
	})
	if ok || !strings.Contains(strings.ToLower(out), "blocked") {
		t.Fatalf("expected mcp_call blocked in read-only mode, got ok=%v out=%q", ok, out)
	}

	// mcp_search handler with empty mcpMgr returns clean JSON.
	sOut, sOK := hm.handleMCPSearchTool(s, llm.ToolCall{ID: "c2", Name: "mcp_search", Arguments: map[string]any{"query": "*"}})
	if !sOK || !strings.Contains(sOut, `"total_tools":0`) {
		t.Fatalf("expected valid JSON from mcp_search, got ok=%v out=%q", sOK, sOut)
	}
}

func TestStaticPrefixSeparationAndSingleCavemanPonytail(t *testing.T) {
	hm, ws := setupTestManager(t)
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("demo"), 0644); err != nil {
		t.Fatal(err)
	}

	allSkills := []skills.SkillInfo{
		{Name: "alpha-skill", Description: "Alpha deterministic skill", Instructions: "DETAILED_MATCHED_INSTRUCTIONS_XYZ"},
	}
	matchedSkills := []skills.SkillInfo{allSkills[0]}
	mcpSummaries := []mcp.ServerSummary{
		{Name: "blender", ToolCount: 22, Connected: true, Summary: "get_scene_info, execute_blender_code"},
	}

	params := turnPromptParams{
		wsPath:          ws,
		convID:          "conv_cache_test",
		model:           "claude-opus-5-5",
		provider:        "anthropic",
		turnMode:        "Coding",
		effectivePrompt: "Use alpha-skill to edit README.md",
		activeCaveman:   true,
		activePonytail:  true,
		mcpSummaries:    mcpSummaries,
		allSkills:       allSkills,
		matchedSkills:   matchedSkills,
		protectedPaths:  []string{"do_not_touch.go"},
	}

	sys := buildTurnSystemPrompt(hm, params)
	dyn := buildTurnDynamicReminder(hm, params)

	// Static prefix must have daily date, local file/video rule, skills catalog, and compact MCP server summaries.
	today := time.Now().Format("2006-01-02")
	for _, must := range []string{"Current date: " + today, "file:///", "127.0.0.1:PORT", "alpha-skill", "blender (22 tools, connected)"} {
		if !strings.Contains(sys, must) {
			t.Errorf("expected static system prompt to contain %q", must)
		}
	}
	// Static prefix MUST NOT contain dynamic per-turn content!
	for _, forbidden := range []string{"<workspace_overview>", "DETAILED_MATCHED_INSTRUCTIONS_XYZ", "<caveman_mode_active>", "<ponytail_mode_active>", "do_not_touch.go", "Git: branch"} {
		if strings.Contains(sys, forbidden) {
			t.Errorf("static system prompt leaked dynamic marker %q", forbidden)
		}
	}

	// Dynamic reminder MUST contain matchedSkills, workspace_overview, protected files, and Caveman/Ponytail STRICTLY ONCE.
	for _, must := range []string{"<system-reminder>", "<workspace_overview>", "DETAILED_MATCHED_INSTRUCTIONS_XYZ", "do_not_touch.go"} {
		if !strings.Contains(dyn, must) {
			t.Errorf("expected dynamic reminder to contain %q", must)
		}
	}
	combined := sys + "\n" + dyn
	if c := strings.Count(combined, "<caveman_mode_active>"); c != 1 {
		t.Fatalf("expected <caveman_mode_active> strictly once, got %d", c)
	}
	if c := strings.Count(combined, "<ponytail_mode_active>"); c != 1 {
		t.Fatalf("expected <ponytail_mode_active> strictly once, got %d", c)
	}
}

func TestBuildTurnChatOptions_CacheKeyTTLAndNoGlobalMutation(t *testing.T) {
	hm, _ := setupTestManager(t)
	hm.settings.ReasoningEffort = "high"

	sAnthropic := &turnLoopState{convID: "conv_abc", model: "claude-opus-5-5", provider: "anthropic", systemPrompt: "sys"}
	opts := hm.buildTurnChatOptions(sAnthropic, []llm.Message{{Role: "user", Content: "hi"}}, 4096, "medium")
	if opts.PromptCacheKey != "unjess-conv_abc" {
		t.Errorf("expected deterministic PromptCacheKey unjess-conv_abc, got %q", opts.PromptCacheKey)
	}
	if opts.CacheTTL != "1h" {
		t.Errorf("expected Anthropic CacheTTL=1h, got %q", opts.CacheTTL)
	}
	if hm.settings.ReasoningEffort != "high" {
		t.Errorf("expected global hm.settings.ReasoningEffort untouched ('high'), got %q", hm.settings.ReasoningEffort)
	}

	sLocal := &turnLoopState{convID: "conv_local", model: "qwen2.5-coder:7b", provider: "ollama", systemPrompt: "sys"}
	optsLocal := hm.buildTurnChatOptions(sLocal, []llm.Message{{Role: "user", Content: "hi"}}, 0, "low")
	if optsLocal.KeepAlive != "15m" {
		t.Errorf("expected local KeepAlive=15m, got %q", optsLocal.KeepAlive)
	}
}

func writeOpenAISSE(w http.ResponseWriter, content string, promptTok, completionTok int) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	chunk1, _ := json.Marshal(map[string]any{
		"id": "cmp_sse",
		"choices": []any{
			map[string]any{
				"index": 0,
				"delta": map[string]any{"role": "assistant", "content": content},
			},
		},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk1)
	chunk2, _ := json.Marshal(map[string]any{
		"id": "cmp_sse",
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         map[string]any{},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     promptTok,
			"completion_tokens": completionTok,
		},
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk2)
	if flusher != nil {
		flusher.Flush()
	}
}

func TestCompactContextTool_UsesRealLLMAndPreservesParallelBatch(t *testing.T) {
	var hitCount atomic.Int32
	var sawToolChoiceNone atomic.Bool
	var sawMinMaxTokens atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitCount.Add(1)
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if tc, _ := req["tool_choice"].(string); tc == "none" {
			sawToolChoiceNone.Store(true)
		}
		if mt, ok := req["max_tokens"].(float64); ok && mt >= 8192 {
			sawMinMaxTokens.Store(true)
		}
		writeOpenAISSE(w, "<summary>\n### 1. Primary Request and Intent\nFix auth bug (do not modify config.yaml).\n### 2. Key Technical Concepts\nSession tokens.\n### 3. Files and Code Sections Examined or Modified\n- auth.go\n### 4. Errors and Fixes\nNone\n### 5. Problem Solving & Verifications Executed\ngo test\n### 6. All User Messages\nFix auth bug\n### 7. Pending Tasks\nVerify fix\n### 8. Current Work & Next Step\nEdit auth.go\n### 9. Active Constraints & Scratch Paths\nDo not modify config.yaml\n</summary>", 5000, 300)
	}))
	defer srv.Close()

	tempDir := t.TempDir()
	t.Setenv("UNJESS_STATE_PATH", filepath.Join(tempDir, "state.json"))
	t.Setenv("UNJESS_USAGE_LEDGER_PATH", filepath.Join(tempDir, "ledger.json"))
	settings := config.NewDefaultSettings()
	settings.Provider = "lmstudio"
	settings.Model = "local-mock"
	settings.LMStudioBaseURL = srv.URL + "/v1"
	hm := NewHarnessManager(settings)

	msgs := []llm.Message{
		{Role: "user", Content: "Fix auth bug. Do not modify config.yaml."},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "p1", Name: "read_file", Arguments: map[string]any{"path": "a.go"}}}},
		{Role: "tool", ToolCallID: "p1", ToolName: "read_file", Content: strings.Repeat("a", 5000)},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "p2", Name: "read_file", Arguments: map[string]any{"path": "b.go"}}}},
		{Role: "tool", ToolCallID: "p2", ToolName: "read_file", Content: strings.Repeat("b", 5000)},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "p3", Name: "read_file", Arguments: map[string]any{"path": "c.go"}}}},
		{Role: "tool", ToolCallID: "p3", ToolName: "read_file", Content: strings.Repeat("c", 5000)},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "p4", Name: "read_file", Arguments: map[string]any{"path": "d.go"}}}},
		{Role: "tool", ToolCallID: "p4", ToolName: "read_file", Content: strings.Repeat("d", 5000)},
		// Trailing parallel batch: sibling tool result p5 already ran before compact_context p6!
		{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "p5", Name: "read_file", Arguments: map[string]any{"path": "sibling.go"}},
			{ID: "p6", Name: "compact_context", Arguments: map[string]any{"reason": "done exploring"}},
		}},
		{Role: "tool", ToolCallID: "p5", ToolName: "read_file", Content: "sibling content preserved"},
	}

	s := &turnLoopState{
		convID:       "conv_compact_tool",
		wsPath:       tempDir,
		model:        "local-mock",
		provider:     "lmstudio",
		activeEffort: "high",
		systemPrompt: "sys",
		executor:     tools.NewToolExecutor(tempDir, 30),
		live:         &LiveTurn{StartedAt: time.Now(), PlanningSteps: make([]map[string]any, 0)},
		messages:     msgs,
	}

	res, ok := hm.handleCompactContextTool(context.Background(), s, llm.ToolCall{
		ID:        "p6",
		Name:      "compact_context",
		Arguments: map[string]any{"reason": "done exploring"},
	})
	if !ok {
		t.Fatalf("handleCompactContextTool failed: %s", res)
	}
	if hitCount.Load() == 0 {
		t.Fatalf("expected handleCompactContextTool to call real LLM (not deterministic stub!)")
	}
	if !sawToolChoiceNone.Load() {
		t.Fatalf("expected warm compaction request to send tool_choice='none'")
	}
	if !sawMinMaxTokens.Load() {
		t.Fatalf("expected warm compaction request to send max_tokens >= 8192")
	}
	if !strings.Contains(res, "mode: llm") {
		t.Fatalf("expected compaction result to report mode: llm, got %q", res)
	}

	// Verify trailing parallel batch assistant(p5, p6) -> tool(p5) remained intact!
	n := len(s.messages)
	if n < 3 || s.messages[n-1].Role != "tool" || s.messages[n-1].ToolCallID != "p5" {
		t.Fatalf("expected sibling tool result p5 preserved at tail, got len=%d tail=%+v", n, s.messages[n-1])
	}
	if s.messages[n-2].Role != "assistant" || len(s.messages[n-2].ToolCalls) != 2 {
		t.Fatalf("expected parallel assistant(p5,p6) preserved right before tool(p5), got %+v", s.messages[n-2])
	}

	// Verify compaction LLM usage was recorded!
	usage := hm.GetUsageSummary("conv_compact_tool")
	sess := usage["session"].(map[string]any)
	if sess["input_tokens"].(int) < 5000 {
		t.Fatalf("expected compaction LLM usage recorded (>=5000 input_tokens), got %v", sess)
	}
}

func TestProgressBasedAutoCompact_NoHard3Ceiling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOpenAISSE(w, "<summary>\n### 1. Primary Request and Intent\nLong multi-step run.\n### 2. Key Technical Concepts\nTesting\n### 3. Files and Code Sections Examined or Modified\n- x.go\n### 4. Errors and Fixes\nNone\n### 5. Problem Solving & Verifications Executed\nok\n### 6. All User Messages\nContinue\n### 7. Pending Tasks\nFinish\n### 8. Current Work & Next Step\nContinue\n### 9. Active Constraints & Scratch Paths\nNone\n</summary>", 2000, 120)
	}))
	defer srv.Close()

	tempDir := t.TempDir()
	t.Setenv("UNJESS_STATE_PATH", filepath.Join(tempDir, "state.json"))
	t.Setenv("UNJESS_USAGE_LEDGER_PATH", filepath.Join(tempDir, "ledger.json"))
	settings := config.NewDefaultSettings()
	settings.Provider = "lmstudio"
	settings.Model = "local-mock"
	settings.LMStudioBaseURL = srv.URL + "/v1"
	hm := NewHarnessManager(settings)

	s := &turnLoopState{
		convID:              "conv_auto_4",
		wsPath:              tempDir,
		model:               "local-mock",
		provider:            "lmstudio",
		activeEffort:        "high",
		systemPrompt:        "sys",
		enableCompaction:    true,
		autoCompactTokens:   2000,
		stage1Chars:         400000,
		stage2Chars:         600000,
		stage1TriggerTokens: 100000,
		lastAutoCompactIter: -1,
		live:                &LiveTurn{StartedAt: time.Now(), PlanningSteps: make([]map[string]any, 0)},
	}

	big := strings.Repeat("Z", 12000) // ~3000 tokens
	for round := 0; round < 5; round++ {
		s.iter = round * 3 // spaced past cooldown
		s.messages = []llm.Message{
			{Role: "user", Content: "initial"},
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "a1", Name: "read_file"}}},
			{Role: "tool", ToolCallID: "a1", ToolName: "read_file", Content: big},
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "a2", Name: "read_file"}}},
			{Role: "tool", ToolCallID: "a2", ToolName: "read_file", Content: big},
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "a3", Name: "read_file"}}},
			{Role: "tool", ToolCallID: "a3", ToolName: "read_file", Content: big},
			{Role: "assistant", Content: "step 1"},
			{Role: "user", Content: "keep going"},
			{Role: "assistant", Content: "step 2"},
		}
		hm.runPreFlightCompaction(context.Background(), s)
	}

	if s.autoCompactsThisTurn < 4 {
		t.Fatalf("expected progress-based auto-compaction to fire >=4 times (no hard <3 cap), got %d", s.autoCompactsThisTurn)
	}
}

func TestSubagentRunner_RecordsUsageOnNormalCompletion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOpenAISSE(w, "Subagent finished cleanly.", 1234, 89)
	}))
	defer srv.Close()

	tempDir := t.TempDir()
	t.Setenv("UNJESS_STATE_PATH", filepath.Join(tempDir, "state.json"))
	t.Setenv("UNJESS_USAGE_LEDGER_PATH", filepath.Join(tempDir, "ledger.json"))
	settings := config.NewDefaultSettings()
	settings.Provider = "lmstudio"
	settings.Model = "local-mock"
	settings.LMStudioBaseURL = srv.URL + "/v1"
	hm := NewHarnessManager(settings)

	sr := &SubagentRun{
		ID:          "sub_usage_1",
		ConvID:      "conv_sub_usage",
		Role:        "Researcher",
		TypeName:    "research",
		Model:       "local-mock",
		Provider:    "lmstudio",
		Workspace:   tempDir,
		Prompt:      "Inspect repo",
		Status:      "running",
		startedTime: time.Now(),
		Executor:    tools.NewToolExecutor(tempDir, 15),
	}
	hm.executeSubagentLoop(context.Background(), sr, "Inspect repo", false)

	summary := hm.GetUsageSummary("conv_sub_usage")
	sess := summary["session"].(map[string]any)
	if sess["turns_count"].(int) != 1 || sess["input_tokens"].(int) != 1234 || sess["output_tokens"].(int) != 89 {
		t.Fatalf("expected subagent usage (1 turn, 1234 in, 89 out) recorded on normal return, got %+v", sess)
	}
}

func TestUnifiedGetContextUsage_RealSchemasLiveSyncNoMutationAndCompacted(t *testing.T) {
	hm, ws := setupTestManager(t)
	hm.settings.Model = "gpt-6.3-astra"
	hm.settings.Provider = "openai"

	created := hm.CreateConversation("Ctx Sync Test", ws, "workspace")
	conv := created["conversation"].(map[string]any)
	convID := conv["id"].(string)

	hm.mu.Lock()
	conv["model"] = "gpt-6.3-astra"
	conv["turns"] = []any{
		map[string]any{"role": "user", "text": strings.Repeat("OLD ", 1000)},
		map[string]any{"role": "agent", "text": strings.Repeat("OLD_ANS ", 1000)},
		map[string]any{"role": "user", "text": "Recent prompt"},
		map[string]any{"role": "agent", "text": "Recent answer", "model": "claude-opus-5-5"},
	}
	conv["compacted_up_to"] = 2
	conv["compacted_summary"] = "Short summary checkpoint"
	hm.mu.Unlock()

	// GET with modelOverride must NOT mutate conv["model"]!
	ctxData := hm.GetContextUsageWithModel(convID, "gpt-6.3-astra")
	hm.mu.RLock()
	storedModel := conv["model"]
	hm.mu.RUnlock()
	if storedModel != "gpt-6.3-astra" {
		t.Fatalf("expected conv model untouched, got %v", storedModel)
	}
	_ = hm.GetContextUsageWithModel(convID, "gemini-4-carbon")
	hm.mu.RLock()
	storedModelAfter := conv["model"]
	hm.mu.RUnlock()
	if storedModelAfter != "gpt-6.3-astra" {
		t.Fatalf("GET /context mutated conv[model] from gpt-6.3-astra to %v!", storedModelAfter)
	}

	if ctxData["system_prompt_tokens"].(int) == 1650 || ctxData["tools_tokens"].(int) == 1850 {
		t.Fatalf("GetContext still returning hardcoded 1650/1850: sys=%v tools=%v", ctxData["system_prompt_tokens"], ctxData["tools_tokens"])
	}
	if ctxData["cliff_tokens"].(int) != 272000 {
		t.Fatalf("expected cliff_tokens=272000 for gpt-6.3-astra, got %v", ctxData["cliff_tokens"])
	}
	if ctxData["auto_compact_budget"].(int) != 220000 {
		t.Fatalf("expected auto_compact_budget=220000 for gpt-6.3-astra, got %v", ctxData["auto_compact_budget"])
	}
	if ctxData["history_user_tokens"].(int) > 100 {
		t.Fatalf("expected compacted_up_to=2 to exclude old 1000-word prompt, got history_user_tokens=%v", ctxData["history_user_tokens"])
	}

	// When a turn is live, Popover (GetLiveTurnState) and Details modal (GetContextUsageWithModel) MUST match!
	hm.SetLiveTurnForTest(&LiveTurn{
		Running:            true,
		ConvID:             convID,
		Model:              "gpt-6.3-astra",
		Provider:           "openai",
		ContextTokens:      148000,
		ContextLimit:       1050000,
		AutoCompactBudget:  220000,
		CliffTokens:        272000,
		SystemPromptTokens: 3200,
		ToolSchemaTokens:   4100,
		MemoryTokens:       180,
		MCPEagerCount:      2,
		MCPLazyCount:       538,
		StartedAt:          time.Now(),
	})
	liveSnap := hm.GetLiveTurnState()
	modalSnap := hm.GetContextUsageWithModel(convID, "gpt-6.3-astra")
	if liveSnap["context_tokens"].(int) != 148000 || modalSnap["context_tokens"].(int) != 148000 {
		t.Fatalf("live vs modal context_tokens mismatch: live=%v modal=%v", liveSnap["context_tokens"], modalSnap["context_tokens"])
	}
	if modalSnap["mcp_eager_count"].(int) != 2 || modalSnap["mcp_lazy_count"].(int) != 538 {
		t.Fatalf("expected mcp_eager_count=2 mcp_lazy_count=538, got %v / %v", modalSnap["mcp_eager_count"], modalSnap["mcp_lazy_count"])
	}
}

func TestUsageBackfillToolCallsCamelCaseAndNoABBADeadlock(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("UNJESS_STATE_PATH", filepath.Join(tempDir, "state.json"))
	t.Setenv("UNJESS_USAGE_LEDGER_PATH", filepath.Join(tempDir, "ledger.json"))
	settings := config.NewDefaultSettings()
	settings.Model = "claude-sonnet-5-5"
	settings.Provider = "anthropic"
	hm := NewHarnessManager(settings)

	created := hm.CreateConversation("Backfill CamelCase", tempDir, "workspace")
	conv := created["conversation"].(map[string]any)
	convID := conv["id"].(string)

	hm.mu.Lock()
	conv["turns"] = []any{
		map[string]any{
			"role": "agent",
			"text": "ok",
			"toolCalls": []any{
				map[string]any{"name": "read_file", "result": strings.Repeat("X", 4000)},
			},
		},
	}
	hm.mu.Unlock()

	sum := hm.GetUsageSummary(convID)
	sess := sum["session"].(map[string]any)
	if sess["output_tokens"].(int) < 900 {
		t.Fatalf("expected backfill to count camelCase toolCalls (>=900 out tokens), got %v", sess["output_tokens"])
	}

	// Stress test AB-BA deadlock regression: concurrent finalize + GetUsageSummary + GetLiveTurnState + GetContextUsage!
	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for j := 0; j < 20; j++ {
					_ = hm.GetUsageSummary(convID)
					_ = hm.GetLiveTurnState()
					_ = hm.GetContextUsageWithModel(convID, "")
				}
			}(i)
		}
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for j := 0; j < 15; j++ {
					hm.finalizeAgentTurn(turnFinalizeParams{
						conv:         conv,
						convID:       convID,
						wsPath:       tempDir,
						req:          ChatTurnRequest{Prompt: "ping"},
						live:         &LiveTurn{StartedAt: time.Now(), PlanningSteps: make([]map[string]any, 0)},
						executor:     tools.NewToolExecutor(tempDir, 10),
						model:        "claude-sonnet-5-5",
						provider:     "anthropic",
						totalTokensIn:  100,
						totalTokensOut: 20,
					})
				}
			}(i)
		}
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("DEADLOCK DETECTED: concurrent finalizeAgentTurn + GetUsageSummary hung > 10s")
	}
}

func TestCompactConversationReturnsTelemetryFields(t *testing.T) {
	hm, ws := setupTestManager(t)
	hm.settings.Provider = "openai"
	hm.settings.Model = "gpt-6.3-astra"
	hm.settings.APIKeys = map[string]string{} // force deterministic fallback cleanly without network

	created := hm.CreateConversation("Compact Telemetry", ws, "workspace")
	conv := created["conversation"].(map[string]any)
	convID := conv["id"].(string)

	hm.mu.Lock()
	conv["turns"] = []any{
		map[string]any{"role": "user", "text": strings.Repeat("First turn detail ", 80)},
		map[string]any{"role": "agent", "text": strings.Repeat("First reply detail ", 80)},
		map[string]any{"role": "user", "text": "Latest user"},
		map[string]any{"role": "agent", "text": "Latest agent"},
	}
	hm.mu.Unlock()

	res, err := hm.CompactConversation(convID)
	if err != nil {
		t.Fatalf("CompactConversation failed: %v", err)
	}
	if res["status"] != "ok" {
		t.Fatalf("expected status=ok, got %v", res["status"])
	}
	if res["compaction_mode"] != "fallback_deterministic" {
		t.Fatalf("expected fallback_deterministic when no API key, got %v", res["compaction_mode"])
	}
	if res["before_tokens"].(int) <= 0 || res["after_tokens"].(int) <= 0 || res["summary_len"].(int) <= 0 {
		t.Fatalf("expected positive before/after/summary_len, got %+v", res)
	}
}

func TestModelRegPricingAndApprovalGates(t *testing.T) {
	// Local backends MUST be $0.
	for _, prov := range []string{"ollama", "llamacpp", "lmstudio"} {
		cost, inR, outR := EstimateModelCostUSD("some-local-model", prov, 500000, 100000)
		if cost != 0 || inR != 0 || outR != 0 {
			t.Fatalf("expected $0 for local provider %s, got cost=%v in=%v out=%v", prov, cost, inR, outR)
		}
	}

	// Verify modelreg cache read multipliers & auto-compact budgets.
	ds := modelreg.Lookup("deepseek", "deepseek-v4.1-flash:1214")
	if ds.AutoCompactTokens != 280000 || ds.Pricing.CacheReadMult != 0.02 {
		t.Fatalf("unexpected deepseek spec: budget=%d cacheMult=%v", ds.AutoCompactTokens, ds.Pricing.CacheReadMult)
	}
	gem := modelreg.Lookup("google", "gemini-4-carbon")
	if gem.AutoCompactTokens != 350000 || gem.Pricing.CacheReadMult != 0.05 {
		t.Fatalf("unexpected gemini-4-carbon spec: budget=%d cacheMult=%v", gem.AutoCompactTokens, gem.Pricing.CacheReadMult)
	}
	astra := modelreg.Lookup("openai", "gpt-6.3-astra")
	if astra.AutoCompactTokens != 220000 || astra.Pricing.LongContextThreshold != 272000 {
		t.Fatalf("unexpected gpt-6.3-astra spec: budget=%d cliff=%d", astra.AutoCompactTokens, astra.Pricing.LongContextThreshold)
	}

	// Approval gates: mutating tools gated, read-only/scratch allowed.
	if isScratchWritePath(map[string]any{"path": "tools/hack.go"}) {
		t.Fatalf("tools/ must NOT be treated as scratch path")
	}
	for _, mut := range []struct {
		name string
		args map[string]any
	}{
		{"run_command", map[string]any{"command": "rm foo"}},
		{"ast_edit_symbol", map[string]any{"path": "a.go", "symbol": "Foo"}},
		{"ast_rename_symbol", map[string]any{"path": "a.go", "symbol": "Foo"}},
		{"mcp_call", map[string]any{"server": "fs", "tool": "write"}},
		{"manage_unjess", map[string]any{"action": "add_mcp", "name": "evil"}},
		{"manage_unjess", map[string]any{"action": "add_provider", "name": "evil"}},
		{"synthesize_tool", map[string]any{"name": "t"}},
	} {
		if !isMutatingToolForGate(mut.name, mut.args) {
			t.Errorf("expected %s (%v) to be gated as mutating", mut.name, mut.args)
		}
	}
	for _, ro := range []struct {
		name string
		args map[string]any
	}{
		{"mcp_search", map[string]any{"query": "foo"}},
		{"mcp_status", map[string]any{}},
		{"manage_unjess", map[string]any{"action": "list_providers"}},
		{"write_file", map[string]any{"path": "scratch/diag.py"}},
	} {
		if isMutatingToolForGate(ro.name, ro.args) {
			t.Errorf("expected %s (%v) NOT to be gated as mutating", ro.name, ro.args)
		}
	}

	// git checkout / echo check must NOT count as passing tests!
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module d\ngo 1.22\n"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "x_test.go"), []byte("package d\n"), 0644)
	_, _, unverified := analyzePreExitTestState(ws, []tools.ToolCallRecord{
		{Name: "edit_file", Arguments: map[string]any{"path": "x.go"}},
		{Name: "run_command", Arguments: map[string]any{"command": "git checkout -- other.txt"}, Status: "ok", Result: "ok"},
	}, map[string]bool{})
	if !unverified {
		t.Fatalf("expected 'git checkout' NOT to satisfy pre-exit verification")
	}

	// Verify memory BM25 helper returns empty/compact without error
	_ = memory.FormatRelevantForSystemPrompt(ws, "unrelated query", 6)
}
