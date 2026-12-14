package agent

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"unjess-daemon/internal/config"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/tools"
)

func TestParsePromptSlashModifiers(t *testing.T) {
	req := ChatTurnRequest{Prompt: "/duel audit auth"}
	duel, freehand, plan, caveman, ponytail := parsePromptSlashModifiers(&req, req.Prompt)
	if !duel || freehand || plan || caveman || ponytail {
		t.Fatalf("unexpected flags for /duel: duel=%v freehand=%v plan=%v caveman=%v ponytail=%v", duel, freehand, plan, caveman, ponytail)
	}
	if req.Prompt != "audit auth" {
		t.Fatalf("expected trimmed duel prompt, got %q", req.Prompt)
	}

	req2 := ChatTurnRequest{Prompt: "/freehand"}
	duel, freehand, plan, caveman, ponytail = parsePromptSlashModifiers(&req2, req2.Prompt)
	if !freehand || duel || plan {
		t.Fatalf("unexpected flags for /freehand")
	}

	req3 := ChatTurnRequest{Prompt: "/plan design api"}
	_, _, plan, _, _ = parsePromptSlashModifiers(&req3, req3.Prompt)
	if !plan || req3.Prompt != "design api" {
		t.Fatalf("expected plan=true and prompt='design api', got plan=%v prompt=%q", plan, req3.Prompt)
	}

	req4 := ChatTurnRequest{Prompt: "/caveman fix bug"}
	_, _, _, caveman, _ = parsePromptSlashModifiers(&req4, req4.Prompt)
	if !caveman || !req4.CavemanMode || req4.Prompt != "fix bug" {
		t.Fatalf("expected caveman mode enabled with trimmed prompt, got %+v", req4)
	}

	req5 := ChatTurnRequest{Prompt: "/ponytail simplify"}
	_, _, _, _, ponytail = parsePromptSlashModifiers(&req5, req5.Prompt)
	if !ponytail || !req5.PonytailMode || req5.Prompt != "simplify" {
		t.Fatalf("expected ponytail mode enabled with trimmed prompt, got %+v", req5)
	}
}

func TestBuildDisabledToolsMap(t *testing.T) {
	req := ChatTurnRequest{
		Tools: map[string]bool{
			"filesystem": false,
			"terminal":   false,
			"browser":    false,
			"git":        false,
		},
	}
	dis := buildDisabledToolsMap(req, false)
	for _, toolName := range []string{"write_file", "edit_file", "run_command", "web_search", "read_url", "browser_use", "git_status", "git_diff"} {
		if !dis[toolName] {
			t.Errorf("expected %s to be disabled when isSupervised=false", toolName)
		}
	}

	disSup := buildDisabledToolsMap(req, true)
	if disSup["run_command"] {
		t.Errorf("expected run_command to remain enabled in supervised mode")
	}
}

func TestResolveTurnMode(t *testing.T) {
	t.Setenv("UNJESS_STATE_PATH", filepath.Join(t.TempDir(), "state.json"))
	settings := config.NewDefaultSettings()
	hm := NewHarnessManager(settings)

	mode, isChat, isFreehand, isSup := resolveTurnMode(hm, ChatTurnRequest{AgentMode: "chat"}, "hi", false, false, false)
	if mode != "Chat" || !isChat || isFreehand || isSup {
		t.Fatalf("expected Chat mode, got mode=%s chat=%v freehand=%v sup=%v", mode, isChat, isFreehand, isSup)
	}

	mode, _, isFreehand, _ = resolveTurnMode(hm, ChatTurnRequest{}, "/freehand run tests", false, true, false)
	if mode != "Freehand" || !isFreehand {
		t.Fatalf("expected Freehand mode, got mode=%s freehand=%v", mode, isFreehand)
	}

	mode, _, _, _ = resolveTurnMode(hm, ChatTurnRequest{}, "/plan build x", true, false, false)
	if mode != "Plan" {
		t.Fatalf("expected Plan mode, got %s", mode)
	}

	mode, _, _, isSup = resolveTurnMode(hm, ChatTurnRequest{AgentMode: "supervised"}, "check", false, false, false)
	if mode != "Supervised" || !isSup {
		t.Fatalf("expected Supervised mode, got mode=%s sup=%v", mode, isSup)
	}
}

func TestIsScratchWritePath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"scratch/repro.py", true},
		{".tmp/debug.go", true},
		{"sub/tmp/out.txt", true},
		{"daemon/internal/agent/turn.go", false},
		{"src/main.rs", false},
	}
	for _, tc := range cases {
		got := isScratchWritePath(map[string]any{"path": tc.path})
		if got != tc.want {
			t.Errorf("isScratchWritePath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestStripLeakedToolCallTags(t *testing.T) {
	var mu sync.RWMutex
	live := &LiveTurn{Text: "Checking file...\n<tool_call>{\"name\":\"read_file\"}"}
	res := &llm.ChatResult{Content: "Checking file...\n<|tool_call|>read_file"}
	commentary := ""
	stripLeakedToolCallTags(live, &mu, res, &commentary)
	if live.Text != "Checking file..." {
		t.Fatalf("expected live.Text stripped, got %q", live.Text)
	}
	if res.Content != "Checking file..." || commentary != "Checking file..." {
		t.Fatalf("expected res.Content & commentary stripped, got %q / %q", res.Content, commentary)
	}
}

func TestAnalyzePreExitTestState(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module demo\ngo 1.22\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "main_test.go"), []byte("package demo\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Failing test command detected
	failed, out, unverified := analyzePreExitTestState(ws, []tools.ToolCallRecord{
		{Name: "edit_file", Arguments: map[string]any{"path": "main.go"}},
		{Name: "run_command", Arguments: map[string]any{"command": "go test ./..."}, Status: "error", Result: "FAIL: TestX"},
	}, map[string]bool{})
	if !failed || out == "" || unverified {
		t.Fatalf("expected failed=true, got failed=%v unverified=%v", failed, unverified)
	}

	// 2. Unverified code edit after passing test
	failed, _, unverified = analyzePreExitTestState(ws, []tools.ToolCallRecord{
		{Name: "run_command", Arguments: map[string]any{"command": "go test ./..."}, Status: "ok", Result: "PASS"},
		{Name: "edit_file", Arguments: map[string]any{"path": "main.go"}},
	}, map[string]bool{})
	if failed || !unverified {
		t.Fatalf("expected unverified=true, got failed=%v unverified=%v", failed, unverified)
	}

	// 3. Passing test after final edit
	failed, _, unverified = analyzePreExitTestState(ws, []tools.ToolCallRecord{
		{Name: "edit_file", Arguments: map[string]any{"path": "main.go"}},
		{Name: "run_command", Arguments: map[string]any{"command": "go test ./..."}, Status: "ok", Result: "PASS"},
	}, map[string]bool{})
	if failed || unverified {
		t.Fatalf("expected clean state, got failed=%v unverified=%v", failed, unverified)
	}
}
