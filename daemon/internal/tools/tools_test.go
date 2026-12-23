package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestComputeUnifiedDiff(t *testing.T) {
	oldContent := "line 1\nline 2\nline 3\n"
	newContent := "line 1\nline 2 modified\nline 3\n"

	diffStr, adds, dels := ComputeUnifiedDiff("src/test.txt", oldContent, newContent)
	if adds != 1 || dels != 1 {
		t.Fatalf("expected 1 add and 1 del, got adds=%d, dels=%d", adds, dels)
	}

	if !strings.Contains(diffStr, "--- a/src/test.txt") || !strings.Contains(diffStr, "+++ b/src/test.txt") {
		t.Errorf("missing diff headers in:\n%s", diffStr)
	}
	if !strings.Contains(diffStr, "-line 2") || !strings.Contains(diffStr, "+line 2 modified") {
		t.Errorf("missing diff changes in:\n%s", diffStr)
	}

	// Identical content returns empty diff
	identicalDiff, a, d := ComputeUnifiedDiff("file.txt", "same", "same")
	if identicalDiff != "" || a != 0 || d != 0 {
		t.Errorf("expected empty diff for identical content, got: %s", identicalDiff)
	}

	// New file
	newFileDiff, a2, d2 := ComputeUnifiedDiff("new.txt", "", "hello\nworld\n")
	if a2 != 2 || d2 != 0 {
		t.Errorf("expected 2 additions, got adds=%d dels=%d", a2, d2)
	}
	if !strings.Contains(newFileDiff, "--- /dev/null") {
		t.Errorf("expected /dev/null header in new file diff:\n%s", newFileDiff)
	}
}

func TestCoreToolDefinitions(t *testing.T) {
	defs := CoreToolDefinitions()
	if len(defs) < 32 {
		t.Fatalf("expected at least 32 core tool definitions, got %d", len(defs))
	}

	names := make(map[string]bool)
	for _, d := range defs {
		n, ok := d["name"].(string)
		if !ok {
			t.Fatalf("missing name in definition: %+v", d)
		}
		names[n] = true
	}

	required := []string{
		"read_file",
		"write_file",
		"edit_file",
		"list_dir",
		"grep_search",
		"find_by_name",
		"run_command",
		"git_status",
		"git_diff",
		"invoke_subagent",
		"memory_save",
		"memory_recall",
		"memory_delete",
		"web_search",
		"read_url",
		"mcp_status",
		"mcp_search",
		"mcp_call",
		"ask_question",
		"propose_plan",
		"ast_outline",
		"ast_find_callers",
		"ast_edit_symbol",
		"ast_rename_symbol",
		"git_archeology",
		"debug_trace",
		"synthesize_tool",
		"visual_qa_screenshot",
		"sec_attack_surface",
		"sec_taint_scan",
		"sec_smart_fuzz",
		"sec_supply_chain_audit",
		"run_security_duel",
		"speculative_execute",
		"manage_unjess",
	}

	for _, req := range required {
		if !names[req] {
			t.Errorf("missing required tool definition: %s", req)
		}
	}

	// Verify deterministic alphabetical ordering and top-level/function schema parity across ALL tools
	for i := 1; i < len(defs); i++ {
		prev, _ := defs[i-1]["name"].(string)
		curr, _ := defs[i]["name"].(string)
		if prev >= curr {
			t.Errorf("CoreToolDefinitions not strictly sorted: %q before %q", prev, curr)
		}
	}
	for _, d := range defs {
		name, _ := d["name"].(string)
		fn, ok := d["function"].(map[string]any)
		if !ok {
			t.Fatalf("tool %s missing function block", name)
		}
		if d["name"] != fn["name"] || d["description"] != fn["description"] {
			t.Errorf("tool %s top-level name/description mismatch with function", name)
		}
		if !reflect.DeepEqual(d["parameters"], fn["parameters"]) {
			t.Errorf("tool %s top-level parameters mismatch with function.parameters", name)
		}
	}

	// Verify browser_use top-level enum includes back, forward, reload, clear_data
	for _, d := range defs {
		if d["name"] == "browser_use" {
			params := d["parameters"].(map[string]any)
			props := params["properties"].(map[string]any)
			action := props["action"].(map[string]any)
			enumSlice, _ := action["enum"].([]string)
			enumSet := make(map[string]bool, len(enumSlice))
			for _, e := range enumSlice {
				enumSet[e] = true
			}
			for _, reqAction := range []string{"back", "forward", "reload", "clear_data", "close", "navigate"} {
				if !enumSet[reqAction] {
					t.Errorf("browser_use top-level action enum missing %q: %v", reqAction, enumSlice)
				}
			}
		}
		if d["name"] == "mcp_search" {
			params := d["parameters"].(map[string]any)
			req, _ := params["required"].([]string)
			if len(req) != 1 || req[0] != "query" {
				t.Errorf("mcp_search required fields unexpected: %v", req)
			}
		}
		if d["name"] == "mcp_call" {
			params := d["parameters"].(map[string]any)
			req, _ := params["required"].([]string)
			if !reflect.DeepEqual(req, []string{"server", "tool"}) {
				t.Errorf("mcp_call required fields unexpected: %v", req)
			}
		}
	}

	subDefs := SubagentToolDefinitions()
	if len(subDefs) < 28 {
		t.Fatalf("expected at least 28 subagent tool definitions, got %d", len(subDefs))
	}
	for _, sd := range subDefs {
		n := sd["name"]
		if n == "invoke_subagent" || n == "ask_question" || n == "propose_plan" || n == "speculative_execute" {
			t.Errorf("tool %s should not be in subagent tool definitions", n)
		}
	}

	roDefs := ReadOnlySubagentToolDefinitions()
	if len(roDefs) == 0 {
		t.Fatalf("expected read-only subagent tool definitions, got 0")
	}
	hasMCPSearch := false
	for _, rd := range roDefs {
		n, _ := rd["name"].(string)
		if n == "mcp_search" {
			hasMCPSearch = true
		}
		if n == "write_file" || n == "edit_file" || n == "run_command" ||
			n == "ast_edit_symbol" || n == "ast_rename_symbol" || n == "synthesize_tool" ||
			n == "debug_trace" || n == "sec_smart_fuzz" || n == "run_security_duel" ||
			n == "speculative_execute" || n == "invoke_subagent" || n == "mcp_call" {
			t.Errorf("write/exec tool %s found in read-only subagent tool definitions", n)
		}
	}
	if !hasMCPSearch {
		t.Errorf("expected mcp_search to remain available in read-only subagent tool definitions")
	}
}

func TestToolExecutor_FileOperations(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	// 1. write_file
	writeRes, ok := executor.Execute(ctx, "write_file", map[string]any{
		"path":    "hello.txt",
		"content": "Hello World\nSecond Line\nThird Line\n",
	})
	if !ok {
		t.Fatalf("write_file failed: %s", writeRes)
	}
	if len(executor.FilesTouched) != 1 || executor.FilesTouched[0].Action != "created" {
		t.Errorf("unexpected FilesTouched: %+v", executor.FilesTouched)
	}
	if len(executor.Diffs) != 1 {
		t.Errorf("unexpected Diffs: %+v", executor.Diffs)
	}

	// 2. read_file
	readRes, ok := executor.Execute(ctx, "read_file", map[string]any{
		"path":       "hello.txt",
		"start_line": 1,
		"end_line":   2,
	})
	if !ok {
		t.Fatalf("read_file failed: %s", readRes)
	}
	if !strings.Contains(readRes, "1: Hello World") || !strings.Contains(readRes, "2: Second Line") {
		t.Errorf("unexpected read_file output:\n%s", readRes)
	}

	// 3. edit_file
	editRes, ok := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "hello.txt",
		"old_string": "Second Line",
		"new_string": "Second Line Edited",
	})
	if !ok {
		t.Fatalf("edit_file failed: %s", editRes)
	}
	if len(executor.FilesTouched) != 1 || executor.FilesTouched[0].Action != "modified" {
		t.Errorf("expected modified FilesTouched, got: %+v", executor.FilesTouched)
	}

	// Read again to confirm edit
	readEdited, _ := executor.Execute(ctx, "read_file", map[string]any{
		"path": "hello.txt",
	})
	if !strings.Contains(readEdited, "Second Line Edited") {
		t.Errorf("expected edited content in file, got:\n%s", readEdited)
	}

	// 4. list_dir
	listRes, ok := executor.Execute(ctx, "list_dir", map[string]any{
		"path": ".",
	})
	if !ok {
		t.Fatalf("list_dir failed: %s", listRes)
	}
	if !strings.Contains(listRes, "hello.txt") {
		t.Errorf("expected hello.txt in list_dir output:\n%s", listRes)
	}

	// 5. find_by_name
	findRes, ok := executor.Execute(ctx, "find_by_name", map[string]any{
		"pattern": "*.txt",
	})
	if !ok {
		t.Fatalf("find_by_name failed: %s", findRes)
	}
	if !strings.Contains(findRes, "hello.txt") {
		t.Errorf("expected hello.txt in find_by_name output:\n%s", findRes)
	}

	// 6. grep_search
	grepRes, ok := executor.Execute(ctx, "grep_search", map[string]any{
		"pattern": "Edited",
	})
	if !ok {
		t.Fatalf("grep_search failed: %s", grepRes)
	}
	if !strings.Contains(grepRes, "Second Line Edited") {
		t.Errorf("expected match in grep_search output:\n%s", grepRes)
	}

	// 7. run_command
	testCmd := "echo 'PowerShell Test Success'"
	if runtime.GOOS == "windows" {
		testCmd = "Write-Output 'PowerShell Test Success'"
	}
	cmdRes, ok := executor.Execute(ctx, "run_command", map[string]any{
		"command": testCmd,
	})
	if !ok {
		t.Fatalf("run_command failed: %s", cmdRes)
	}
	if !strings.Contains(cmdRes, "PowerShell Test Success") {
		t.Errorf("unexpected run_command output:\n%s", cmdRes)
	}

	// Check ToolCalls count
	if len(executor.ToolCalls) != 8 {
		t.Errorf("expected 8 ToolCalls recorded, got %d", len(executor.ToolCalls))
	}
}

func TestToolExecutor_SandboxSafety(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	// Outside path escape attempt
	res, ok := executor.Execute(ctx, "read_file", map[string]any{
		"path": "../../../sensitive.txt",
	})
	if ok {
		t.Fatalf("expected failure for path escaping workspace, got ok: %s", res)
	}
	if !strings.Contains(res, "escapes workspace sandbox") {
		t.Errorf("expected sandbox error, got: %s", res)
	}
}

func TestToolExecutor_GitCommands(t *testing.T) {
	// Execute git_status on actual workspace
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Dir(filepath.Dir(wd))
	executor := NewToolExecutor(repoRoot, 10)
	ctx := context.Background()

	statusRes, ok := executor.Execute(ctx, "git_status", map[string]any{})
	if !ok {
		t.Logf("git_status returned not ok: %s", statusRes)
	} else {
		t.Logf("git_status output:\n%s", statusRes)
	}

	diffRes, ok := executor.Execute(ctx, "git_diff", map[string]any{})
	if !ok {
		t.Logf("git_diff returned not ok: %s", diffRes)
	} else {
		t.Logf("git_diff output length: %d", len(diffRes))
	}
}

func TestToolExecutor_MemoryOperations(t *testing.T) {
	tempMem := filepath.Join(t.TempDir(), "memories_tool_test.json")
	t.Setenv("UNJESS_MEMORY_PATH", tempMem)

	executor := NewToolExecutor(t.TempDir(), 10)
	ctx := context.Background()

	// 1. Save
	saveRes, ok := executor.Execute(ctx, "memory_save", map[string]any{
		"key":      "project_target",
		"content":  "Unjess Desktop AI coding agent",
		"category": "project",
		"scope":    "global",
		"tags":     []any{"desktop", "agent"},
	})
	if !ok {
		t.Fatalf("memory_save failed: %s", saveRes)
	}
	if !strings.Contains(saveRes, "Successfully saved") {
		t.Errorf("expected success message, got: %s", saveRes)
	}

	// 2. Recall
	recallRes, ok := executor.Execute(ctx, "memory_recall", map[string]any{
		"query": "coding agent",
	})
	if !ok {
		t.Fatalf("memory_recall failed: %s", recallRes)
	}
	if !strings.Contains(recallRes, "project_target") || !strings.Contains(recallRes, "Unjess Desktop") {
		t.Errorf("expected recalled memory, got: %s", recallRes)
	}

	// 3. Delete
	delRes, ok := executor.Execute(ctx, "memory_delete", map[string]any{
		"key": "project_target",
	})
	if !ok {
		t.Fatalf("memory_delete failed: %s", delRes)
	}

	// 4. Recall again
	recallRes2, ok := executor.Execute(ctx, "memory_recall", map[string]any{
		"query": "coding agent",
	})
	if !ok {
		t.Fatalf("memory_recall failed: %s", recallRes2)
	}
	if strings.Contains(recallRes2, "project_target") {
		t.Errorf("expected memory to be gone after delete: %s", recallRes2)
	}
}

func TestToolExecutor_ReadURL(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html>
<head>
    <title>Test Page</title>
    <style>body { background: #000; }</style>
    <script>alert("secret")</script>
</head>
<body>
    <h1>Documentation Title</h1>
    <p>This is the <b>main content</b> of the page &amp; documentation.</p>
    <div>Another section with helpful details.</div>
</body>
</html>`))
	}))
	defer ts.Close()

	prevFactory := readURLHTTPClientFactory
	readURLHTTPClientFactory = func(timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout, Transport: testRoundTripper{rt: ts.Client().Transport}}
	}
	t.Cleanup(func() {
		readURLHTTPClientFactory = prevFactory
	})

	executor := NewToolExecutor(t.TempDir(), 10)
	ctx := context.Background()

	res, ok := executor.Execute(ctx, "read_url", map[string]any{
		"url": ts.URL,
	})
	if !ok {
		t.Fatalf("read_url failed: %s", res)
	}

	if strings.Contains(res, "alert(\"secret\")") {
		t.Errorf("read_url failed to strip <script> tag: %s", res)
	}
	if strings.Contains(res, "body { background: #000; }") {
		t.Errorf("read_url failed to strip <style> tag: %s", res)
	}
	if !strings.Contains(res, "Documentation Title") {
		t.Errorf("read_url missing heading: %s", res)
	}
	if !strings.Contains(res, "main content of the page & documentation") {
		t.Errorf("read_url missing unescaped text: %s", res)
	}
}

func TestToolExecutor_ParseDuckDuckGoHTML(t *testing.T) {
	htmlData := `<div class="result results_links results_links_deep web-result">
  <div class="links_main links_deep result__body">
    <h2 class="result__title">
      <a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgolang.org%2Fpkg%2Ffmt%2F&amp;rut=123">fmt package - Go Documentation</a>
    </h2>
    <a class="result__snippet">Package fmt implements formatted I/O with functions analogous to C&#39;s printf and scanf.</a>
  </div>
</div>`

	results := parseDuckDuckGoHTML(htmlData, 5)
	if len(results) != 1 {
		t.Fatalf("expected 1 parsed result, got %d", len(results))
	}

	r := results[0]
	if r.URL != "https://golang.org/pkg/fmt/" {
		t.Errorf("expected decoded URL 'https://golang.org/pkg/fmt/', got '%s'", r.URL)
	}
	if r.Title != "fmt package - Go Documentation" {
		t.Errorf("expected title 'fmt package - Go Documentation', got '%s'", r.Title)
	}
	if !strings.Contains(r.Snippet, "analogous to C's printf") {
		t.Errorf("expected snippet with unescaped quote, got '%s'", r.Snippet)
	}
}

func TestToolExecutor_MCPStatus(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	res, ok := executor.Execute(ctx, "mcp_status", map[string]any{})
	if !ok {
		t.Fatalf("mcp_status execution failed: %s", res)
	}
	if !strings.Contains(res, "MCP Servers Status") && !strings.Contains(res, "No MCP servers configured") {
		t.Errorf("unexpected mcp_status output: %s", res)
	}
}

func TestReadOnlySubagentTools(t *testing.T) {
	defs := ReadOnlySubagentToolDefinitions()
	for _, d := range defs {
		name := d["name"].(string)
		if name == "write_file" || name == "edit_file" || name == "run_command" || name == "invoke_subagent" {
			t.Errorf("read-only subagent tool definitions should not contain %s", name)
		}
	}

	tempDir := t.TempDir()
	exec := NewToolExecutor(tempDir, 30)
	exec.ReadOnly = true

	ctx := context.Background()
	for _, writeTool := range []string{"write_file", "edit_file", "run_command", "mcp_call"} {
		res, ok := exec.ExecuteWithoutRecording(ctx, writeTool, map[string]any{})
		if ok {
			t.Errorf("expected %s to be blocked in read-only mode", writeTool)
		}
		if !strings.Contains(res, "disabled in read-only research subagent mode") {
			t.Errorf("unexpected error message for %s: %s", writeTool, res)
		}
	}
}

func TestCheckCommandSandbox(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Should block sensitive Unjess secrets
	for _, cmd := range []string{
		"cat ~/.unjess/.session_secret",
		"type C:\\Users\\user\\.unjess\\keys.yaml",
		"Get-Content harness_state.json",
		"tail unjess.log",
	} {
		if err := checkCommandSandbox(cmd, tempDir); err == nil {
			t.Errorf("expected sandbox error for command '%s', got nil", cmd)
		}
	}

	// 2. Should block .unjess access outside workspaces
	for _, cmd := range []string{
		"ls ~/.unjess",
		"dir C:\\Users\\user\\.unjess\\config.yaml",
		"rm -rf ~/.unjess/skills",
	} {
		if err := checkCommandSandbox(cmd, tempDir); err == nil {
			t.Errorf("expected sandbox error for command '%s', got nil", cmd)
		}
	}

	// 3. Should block config.yaml traversal
	for _, cmd := range []string{
		"cat ../../config.yaml",
		"Get-Content ..\\config.yaml",
	} {
		if err := checkCommandSandbox(cmd, tempDir); err == nil {
			t.Errorf("expected sandbox error for command '%s', got nil", cmd)
		}
	}

	// 4. Should allow valid commands inside workspace, ~/.unjess/skills, and explicit external paths (e.g. Steam / Program Files / E: drive)
	for _, cmd := range []string{
		"go test ./...",
		"npm run build",
		"cat C:\\Users\\user\\.unjess\\workspaces\\testproject\\main.go",
		"ls ~/.unjess/workspaces/proj",
		"Get-Content C:\\Users\\user\\.unjess\\skills\\custom-skill\\SKILL.md",
		"Get-ChildItem \"C:\\Program Files (x86)\\Steam\\steamapps\\common\\Balatro\"",
		"Get-ChildItem \"E:\\Projects\\DesignAssets\"",
		"robocopy \"C:\\Program Files (x86)\\Steam\\steamapps\\common\\Balatro\" . /E",
	} {
		if err := checkCommandSandbox(cmd, tempDir); err != nil {
			t.Errorf("expected command '%s' to be allowed, got: %v", cmd, err)
		}
	}
}

func TestReadFileOnDirectoryAutoListsDir(t *testing.T) {
	tempDir := t.TempDir()
	subDir := filepath.Join(tempDir, "03_PROMPTS", "8")
	_ = os.MkdirAll(subDir, 0755)
	_ = os.WriteFile(filepath.Join(subDir, "scene_8.txt"), []byte("Prompt 8"), 0644)

	executor := NewToolExecutor(tempDir, 10)
	res, ok := executor.Execute(context.Background(), "read_file", map[string]any{
		"path": subDir,
	})
	if !ok {
		t.Fatalf("expected read_file on directory to auto-list directory, got error: %s", res)
	}
	if !strings.Contains(res, "scene_8.txt") {
		t.Errorf("expected directory listing to include scene_8.txt, got: %s", res)
	}
}

func TestGitTools_NonGitWorkspace(t *testing.T) {
	tempDir := t.TempDir()
	exec := NewToolExecutor(tempDir, 30)

	statusRes, ok1 := exec.executeGitStatus()
	if !ok1 {
		t.Fatalf("expected git_status to succeed on non-git workspace, got: %s", statusRes)
	}
	if !strings.Contains(statusRes, "Workspace is not a Git repository yet") {
		t.Errorf("unexpected git_status output: %s", statusRes)
	}

	diffRes, ok2 := exec.executeGitDiff(map[string]any{})
	if !ok2 {
		t.Fatalf("expected git_diff to succeed on non-git workspace, got: %s", diffRes)
	}
	if !strings.Contains(diffRes, "Workspace is not a Git repository yet") {
		t.Errorf("unexpected git_diff output: %s", diffRes)
	}
}

func TestAnalyzeSyntaxErrorAndLearn(t *testing.T) {
	tempHints := filepath.Join(t.TempDir(), "memory", "error_hints.json")
	t.Setenv("UNJESS_ERROR_HINTS_PATH", tempHints)

	// 1. && statement separator
	hint1 := analyzeSyntaxErrorAndLearn("npm test && echo done", "The token '&&' is not a valid statement separator in this version.")
	if !strings.Contains(hint1, "[SYNTAX AUTO-HINT]") || !strings.Contains(hint1, "PowerShell") {
		t.Errorf("expected PowerShell && auto-hint, got: %s", hint1)
	}

	// 2. curl parameter binding
	hint2 := analyzeSyntaxErrorAndLearn("curl -s http://localhost", "curl : Cannot bind parameter because parameter 's' is not recognized.")
	if !strings.Contains(hint2, "[SYNTAX AUTO-HINT]") || !strings.Contains(hint2, "curl.exe") {
		t.Errorf("expected curl auto-hint, got: %s", hint2)
	}

	// 3. Missing closing brace
	hint3 := analyzeSyntaxErrorAndLearn("if ($true) { Write-Host 'hi'", "MissingEndCurlyBrace: Missing closing '}' in statement block.")
	if !strings.Contains(hint3, "[SYNTAX AUTO-HINT]") || !strings.Contains(hint3, "closing curly brace") {
		t.Errorf("expected missing brace auto-hint, got: %s", hint3)
	}

	// 4. Unexpected token
	hint4 := analyzeSyntaxErrorAndLearn("git commit -m 'hello", "UnexpectedToken in expression or statement.")
	if !strings.Contains(hint4, "[SYNTAX AUTO-HINT]") || !strings.Contains(hint4, "unexpected token") {
		t.Errorf("expected unexpected token auto-hint, got: %s", hint4)
	}

	// Verify ZERO EMOJIS in hints
	for _, h := range []string{hint1, hint2, hint3, hint4} {
		for _, c := range h {
			if c > 127 && c != '-' && c != '\'' {
				t.Errorf("found non-ascii character in hint: %q", c)
			}
		}
	}

	// Allow background goroutines to finish writing before TempDir cleanup
	time.Sleep(50 * time.Millisecond)
}

func TestWriteFileWithRetry(t *testing.T) {
	tempFile := filepath.Join(t.TempDir(), "retry_test.txt")
	err := writeFileWithRetry(tempFile, []byte("hello world"), 0644)
	if err != nil {
		t.Fatalf("writeFileWithRetry failed: %v", err)
	}
	content, err := os.ReadFile(tempFile)
	if err != nil || string(content) != "hello world" {
		t.Fatalf("unexpected content: %s, err: %v", string(content), err)
	}
}

func TestExecuteRunCommand_EnvCI(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 10)
	ctx := context.Background()

	cmd := "echo CI=$env:CI"
	if runtime.GOOS != "windows" {
		cmd = "echo CI=$CI"
	}
	out, ok := executor.Execute(ctx, "run_command", map[string]any{
		"command": cmd,
	})
	if !ok {
		t.Fatalf("run_command failed: %s", out)
	}
	if !strings.Contains(out, "CI=true") {
		t.Errorf("expected CI=true in output, got: %s", out)
	}
}

func TestToolExecutor_ManageUnjessCustomProvider(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("UNJESS_CONFIG_DIR", cfgDir)

	executor := NewToolExecutor(t.TempDir(), 10)
	ctx := context.Background()

	// 1. Add custom AI provider
	addRes, ok := executor.Execute(ctx, "manage_unjess", map[string]any{
		"action":   "add_provider",
		"id":       "deepseek",
		"name":     "DeepSeek API",
		"base_url": "https://api.deepseek.com/v1",
		"api_key":  "sk-test-deepseek",
		"models":   []any{"deepseek-chat", "deepseek-reasoner"},
	})
	if !ok {
		t.Fatalf("add_provider failed: %s", addRes)
	}
	if !strings.Contains(addRes, "DeepSeek API") {
		t.Errorf("unexpected add_provider output: %s", addRes)
	}

	// 2. List providers
	listRes, ok := executor.Execute(ctx, "manage_unjess", map[string]any{
		"action": "list_providers",
	})
	if !ok || !strings.Contains(listRes, "deepseek-reasoner") {
		t.Fatalf("expected deepseek-reasoner in list_providers, got: %s", listRes)
	}

	// 3. Remove provider
	remRes, ok := executor.Execute(ctx, "manage_unjess", map[string]any{
		"action": "remove_provider",
		"id":     "deepseek",
	})
	if !ok {
		t.Fatalf("remove_provider failed: %s", remRes)
	}
}

func TestToolExecutor_ContextTruncationAndDiskLog(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	// Generate a command that outputs 360 lines (exceeding the 300-line inline budget)
	var cmdStr string
	if runtime.GOOS == "windows" {
		cmdStr = "1..360 | ForEach-Object { \"Line $_\"; }"
	} else {
		cmdStr = "for i in $(seq 1 360); do echo \"Line $i\"; done"
	}

	res, ok := executor.Execute(ctx, "run_command", map[string]any{
		"command": cmdStr,
	})
	if !ok {
		t.Fatalf("run_command failed: %s", res)
	}

	// Verify truncation banner is present
	if !strings.Contains(res, "Truncated") || !strings.Contains(res, "Full output saved to") {
		t.Fatalf("expected truncation banner in output, got:\n%s", res)
	}

	// Verify head contains Line 1 and Line 25
	if !strings.Contains(res, "Line 1") || !strings.Contains(res, "Line 25") {
		t.Errorf("expected head lines 1 and 25, got:\n%s", res)
	}

	// Verify tail contains Line 360
	if !strings.Contains(res, "Line 360") {
		t.Errorf("expected tail line 360, got:\n%s", res)
	}

	// Extract saved log path from banner (prefers global ~/.unjess/logs in standard mode so workspaces stay clean)
	marker := "Full output saved to "
	idx := strings.Index(res, marker)
	if idx == -1 {
		t.Fatalf("expected log path in banner, got:\n%s", res)
	}
	rest := res[idx+len(marker):]
	endIdx := strings.Index(rest, ". Use ")
	if endIdx == -1 {
		t.Fatalf("unterminated log path in banner, got:\n%s", res)
	}
	savedLogPath := strings.TrimSpace(rest[:endIdx])
	defer os.Remove(savedLogPath)

	// Read full log and verify it has all 360 lines
	logContent, err := os.ReadFile(savedLogPath)
	if err != nil {
		t.Fatalf("failed reading cached log %s: %v", savedLogPath, err)
	}
	if !strings.Contains(string(logContent), "Line 180") || !strings.Contains(string(logContent), "Line 360") {
		t.Errorf("expected full log to contain intermediate line 180, got len %d", len(logContent))
	}
}

func TestToolExecutor_ErrorAwareLogTruncation(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)

	// Create 360 lines of test output with a failure located in the middle (line 150, outside 80 head + 100 tail)
	var sb strings.Builder
	for i := 1; i <= 360; i++ {
		if i == 150 {
			sb.WriteString("FAILED tests/test_solver.py::test_boundary - AssertionError: expected 1.0e-7 got 1.6e-5\n")
			sb.WriteString("    Traceback (most recent call last):\n")
			sb.WriteString("      File \"test_solver.py\", line 42, in test_boundary\n")
		} else {
			sb.WriteString(fmt.Sprintf("Line %d: passing test simulation\n", i))
		}
	}

	truncated := executor.truncateAndCacheOutput("pytest -v", sb.String())

	// Verify error context block was captured from the middle lines
	if !strings.Contains(truncated, "Error Context Detected: Lines") {
		t.Fatalf("expected Error Context Detected block, got:\n%s", truncated)
	}
	if !strings.Contains(truncated, "AssertionError: expected 1.0e-7 got 1.6e-5") {
		t.Fatalf("expected error message to be preserved in truncated output, got:\n%s", truncated)
	}
	if !strings.Contains(truncated, "Line 1: passing test simulation") {
		t.Errorf("expected head line 1, got:\n%s", truncated)
	}
	if !strings.Contains(truncated, "Line 360: passing test simulation") {
		t.Errorf("expected tail line 360, got:\n%s", truncated)
	}
}

func TestToolExecutor_BackgroundTasks(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	var bgCmd string
	if runtime.GOOS == "windows" {
		bgCmd = "Start-Sleep -Milliseconds 400; Write-Output 'Async Task Done'"
	} else {
		bgCmd = "sleep 0.4 && echo 'Async Task Done'"
	}

	// 1. Start background task
	startRes, ok := executor.Execute(ctx, "start_task", map[string]any{
		"command": bgCmd,
	})
	if !ok {
		t.Fatalf("start_task failed: %s", startRes)
	}
	if !strings.Contains(startRes, "Started background task") {
		t.Fatalf("unexpected start_task output: %s", startRes)
	}

	// Extract task_id
	var taskID string
	for _, word := range strings.Fields(startRes) {
		trimmed := strings.Trim(word, "'\",.:")
		if strings.HasPrefix(trimmed, "task_") {
			taskID = trimmed
			break
		}
	}
	if taskID == "" {
		t.Fatalf("failed extracting task_id from: %s", startRes)
	}

	// 2. Poll immediately (should be running or just finished)
	pollRes, ok := executor.Execute(ctx, "poll_task", map[string]any{
		"task_id": taskID,
	})
	if !ok {
		t.Fatalf("poll_task failed: %s", pollRes)
	}

	// 3. Wait for task to finish
	time.Sleep(600 * time.Millisecond)

	pollRes2, ok := executor.Execute(ctx, "poll_task", map[string]any{
		"task_id": taskID,
	})
	if !ok {
		t.Fatalf("poll_task (final) failed: %s", pollRes2)
	}
	if !strings.Contains(pollRes2, "completed") && !strings.Contains(pollRes2, "Async Task Done") {
		t.Errorf("expected completed task with output, got: %s", pollRes2)
	}
}

func TestToolExecutor_SkillsSandboxWhitelist(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	// Create a dummy global skill in user home or project
	userHome, err := os.UserHomeDir()
	if err == nil && userHome != "" {
		testSkillDir := filepath.Join(userHome, ".unjess", "skills", "test-sandbox-whitelist")
		_ = os.MkdirAll(testSkillDir, 0755)
		defer os.RemoveAll(testSkillDir)

		testSkillMD := filepath.Join(testSkillDir, "SKILL.md")
		_ = os.WriteFile(testSkillMD, []byte("# Whitelist Test Skill Content"), 0644)

		// Reading with ~/.unjess/skills/... should succeed even from tempDir workspace!
		readRes, ok := executor.Execute(ctx, "read_file", map[string]any{
			"path": filepath.Join("~", ".unjess", "skills", "test-sandbox-whitelist", "SKILL.md"),
		})
		if !ok || !strings.Contains(readRes, "Whitelist Test Skill Content") {
			t.Fatalf("expected successful read of global skill, got ok=%v, res=%s", ok, readRes)
		}
	}
}

func TestToolExecutor_ProtectedFiles(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	protectedFile := filepath.Join(tempDir, "run_pretrain.sh")
	_ = os.WriteFile(protectedFile, []byte("#!/bin/bash\necho running"), 0755)

	executor.SetProtectedPaths([]string{"/app/run_pretrain.sh", "run_pretrain.sh"})

	// Attempt write_file
	res, ok := executor.Execute(ctx, "write_file", map[string]any{
		"path":    "run_pretrain.sh",
		"content": "echo hacked",
	})
	if ok || !strings.Contains(res, "PermissionDenied") {
		t.Fatalf("expected write_file on protected file to fail with PermissionDenied, got ok=%v, res=%s", ok, res)
	}

	// Attempt edit_file
	res, ok = executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "run_pretrain.sh",
		"old_string": "echo running",
		"new_string": "echo modified",
	})
	if ok || !strings.Contains(res, "PermissionDenied") {
		t.Fatalf("expected edit_file on protected file to fail with PermissionDenied, got ok=%v, res=%s", ok, res)
	}

	// Attempt destructive run_command
	res, ok = executor.Execute(ctx, "run_command", map[string]any{
		"command": "echo modified > run_pretrain.sh",
	})
	if ok || !strings.Contains(res, "PermissionDenied") {
		t.Fatalf("expected run_command mutation on protected file to fail with PermissionDenied, got ok=%v, res=%s", ok, res)
	}

	// Reading protected file should still be allowed
	res, ok = executor.Execute(ctx, "read_file", map[string]any{
		"path": "run_pretrain.sh",
	})
	if !ok || !strings.Contains(res, "echo running") {
		t.Fatalf("expected read_file on protected file to succeed, got ok=%v, res=%s", ok, res)
	}
}

func TestReadFile_LineRangesAndStreaming(t *testing.T) {
	tmpDir := t.TempDir()
	executor := NewToolExecutor(tmpDir, 60)
	ctx := context.Background()

	// Create a file with 1500 lines to test both range and streaming (>1MB or multi-line)
	var sb strings.Builder
	for i := 1; i <= 1500; i++ {
		sb.WriteString(fmt.Sprintf("Line %d: some content here with repeated filler text to test line slicing\n", i))
	}
	samplePath := filepath.Join(tmpDir, "test_large.txt")
	if err := os.WriteFile(samplePath, []byte(sb.String()), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	// 1. Test standard start_line / end_line
	res, ok := executor.Execute(ctx, "read_file", map[string]any{
		"path":       "test_large.txt",
		"start_line": 50,
		"end_line":   55,
	})
	if !ok {
		t.Fatalf("read_file failed: %s", res)
	}
	if !strings.Contains(res, "50: Line 50:") || !strings.Contains(res, "55: Line 55:") {
		t.Errorf("expected lines 50-55 in output, got:\n%s", res)
	}
	if strings.Contains(res, "49: Line 49:") || strings.Contains(res, "56: Line 56:") {
		t.Errorf("unexpected lines outside 50-55 in output:\n%s", res)
	}

	// 2. Test aliases StartLine / EndLine and string numbers
	res2, ok2 := executor.Execute(ctx, "read_file", map[string]any{
		"path":      "test_large.txt",
		"StartLine": "100",
		"EndLine":   "102",
	})
	if !ok2 {
		t.Fatalf("read_file with string aliases failed: %s", res2)
	}
	if !strings.Contains(res2, "100: Line 100:") || !strings.Contains(res2, "102: Line 102:") {
		t.Errorf("expected lines 100-102 in output, got:\n%s", res2)
	}
}

func TestWindowsCommandEncoding(t *testing.T) {
	script := `python -c "print(r'\"escaped_quotes\"')"`
	encoded := encodePowerShell(script)
	if encoded == "" {
		t.Fatal("encodePowerShell returned empty string")
	}

	ctx := context.Background()
	cmd := buildWindowsCommand(ctx, script)
	if cmd == nil {
		t.Fatal("buildWindowsCommand returned nil")
	}
}

func TestEditFileHardening_LinePrefixesAndIndentation(t *testing.T) {
	orig := "class Solver:\n    def compute(self, x):\n        val = x + 1\n        return val\n"

	// 1. Model accidentally includes read_file "123: " line-number prefixes in old_string and new_string
	targetWithLineNums := "2:     def compute(self, x):\n3:         val = x + 1\n4:         return val"
	replacementWithLineNums := "2:     def compute(self, x):\n3:         val = x * 2\n4:         return val"
	updated, err := applySmartReplacementWithOptions(orig, targetWithLineNums, replacementWithLineNums, "solver.py", false)
	if err != nil {
		t.Fatalf("expected line-number prefix stripping to succeed, got err: %v", err)
	}
	if strings.Contains(updated, "2:") || !strings.Contains(updated, "        val = x * 2\n") {
		t.Errorf("unexpected updated content:\n%s", updated)
	}

	// 2. Fuzzy whitespace match preserves relative Python indentation
	unindentedTarget := "def compute(self, x):\n    val = x + 1\n    return val"
	unindentedReplacement := "def compute(self, x):\n    if x < 0:\n        return 0\n    return x + 1"
	updatedIndented, err := applySmartReplacementWithOptions(orig, unindentedTarget, unindentedReplacement, "solver.py", false)
	if err != nil {
		t.Fatalf("expected whitespace-tolerant match to succeed, got: %v", err)
	}
	if !strings.Contains(updatedIndented, "    def compute(self, x):\n        if x < 0:\n            return 0\n        return x + 1") {
		t.Errorf("expected relative indentation to be shifted by 4 spaces, got:\n%s", updatedIndented)
	}

	// 3. replace_all: true replaces multiple occurrences cleanly
	multiOrig := "foo = 1\nbar = foo + 2\nbaz = foo + 3\n"
	updatedAll, err := applySmartReplacementWithOptions(multiOrig, "foo", "alpha", "solver.py", true)
	if err != nil {
		t.Fatalf("expected replace_all to succeed, got: %v", err)
	}
	if strings.Count(updatedAll, "alpha") != 3 {
		t.Errorf("expected 3 occurrences of alpha, got:\n%s", updatedAll)
	}

	// 4. Failed match returns closest matching lines with 1-indexed line numbers
	_, failErr := applySmartReplacementWithOptions(orig, "    def compute(self, y):\n        val = y + 999\n", "pass", "solver.py", false)
	if failErr == nil {
		t.Fatal("expected non-matching target to return error")
	}
	if !strings.Contains(failErr.Error(), "Closest matching section") || !strings.Contains(failErr.Error(), "2:     def compute(self, x):") {
		t.Errorf("expected closest-match preview with line numbers, got:\n%v", failErr)
	}
}

func TestNormalizeToolCallAndTextExtraction(t *testing.T) {
	// 1. Alias bash -> run_command and cmd -> command
	name, args, err := NormalizeToolCall("bash", map[string]any{"cmd": "pytest -q"})
	if err != nil {
		t.Fatalf("NormalizeToolCall failed: %v", err)
	}
	if name != "run_command" || args["command"] != "pytest -q" {
		t.Errorf("expected run_command with command='pytest -q', got %s %v", name, args)
	}

	// 2. Alias str_replace_editor (view -> read_file, str_replace -> edit_file)
	name2, args2, err := NormalizeToolCall("str_replace_editor", map[string]any{
		"command":     "str_replace",
		"path":        "app.py",
		"old_str":     "a = 1",
		"new_str":     "a = 2",
		"replace_all": "true",
	})
	if err != nil {
		t.Fatalf("NormalizeToolCall str_replace_editor failed: %v", err)
	}
	if name2 != "edit_file" || args2["old_string"] != "a = 1" || args2["new_string"] != "a = 2" || args2["replace_all"] != true {
		t.Errorf("unexpected normalized str_replace_editor: %s %v", name2, args2)
	}

	// 3. Repair malformed _raw JSON with trailing comma
	name3, args3, err := NormalizeToolCall("read", map[string]any{
		"_raw": `{"file_path": "main.go", "start_line": "10",}`,
	})
	if err != nil {
		t.Fatalf("expected _raw JSON with trailing comma to be repaired, got err: %v", err)
	}
	if name3 != "read_file" || args3["path"] != "main.go" || args3["start_line"] != 10 {
		t.Errorf("unexpected repaired tool call: %s %v", name3, args3)
	}

	// 4. Extract tool call from <tool_call> tag in assistant text
	rawText := "I will inspect main.go now.\n<tool_call>\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n</tool_call>"
	extracted := ExtractToolCallsFromText(rawText)
	if len(extracted) != 1 || extracted[0].Name != "read_file" || extracted[0].Arguments["path"] != "main.go" {
		t.Fatalf("expected 1 extracted read_file tool call, got: %+v", extracted)
	}
}

func TestDeferredToolPlacementAndTodoWrite(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	executor.EnforceReadBeforeEdit = true
	ctx := context.Background()

	// 1. ListedToolDefinitions should return lean core set (~12-16 tools) instead of all 35+ tools
	listed := ListedToolDefinitions("Autonomous", "Fix the bug in solver.py", false, nil)
	if len(listed) > 16 || len(listed) < 10 {
		t.Errorf("expected ListedToolDefinitions to return ~12-16 core tools, got %d", len(listed))
	}
	for i := 1; i < len(listed); i++ {
		if listed[i-1]["name"].(string) >= listed[i]["name"].(string) {
			t.Errorf("ListedToolDefinitions not deterministically sorted")
		}
	}
	mcpListed := ListedToolDefinitions("Autonomous", "Search connected mcp tools", false, nil)
	mcpNames := map[string]bool{}
	for _, d := range mcpListed {
		mcpNames[d["name"].(string)] = true
	}
	if !mcpNames["mcp_search"] || !mcpNames["mcp_call"] {
		t.Errorf("expected mcp_search and mcp_call in MCP-keyword ListedToolDefinitions, got: %v", mcpNames)
	}

	// 2. tool_search unlocks deferred tools dynamically
	resSearch, ok := executor.Execute(ctx, "tool_search", map[string]any{"query": "security taint"})
	if !ok || !strings.Contains(resSearch, "sec_taint_scan") {
		t.Fatalf("expected tool_search to unlock sec_taint_scan, got: %s", resSearch)
	}
	if !executor.UnlockedDeferredTools["sec_taint_scan"] {
		t.Errorf("expected sec_taint_scan to be marked unlocked in executor.UnlockedDeferredTools")
	}
	listedAfter := ListedToolDefinitions("Autonomous", "Fix the bug in solver.py", false, executor.UnlockedDeferredTools)
	if len(listedAfter) <= len(listed) {
		t.Errorf("expected unlocked tools to expand listed tool definitions (%d -> %d)", len(listed), len(listedAfter))
	}

	// 3. todo_write updates checklist
	resTodo, ok := executor.Execute(ctx, "todo_write", map[string]any{
		"todos": []any{
			map[string]any{"id": "1", "content": "Inspect solver.py", "status": "completed"},
			map[string]any{"id": "2", "content": "Patch edge case", "status": "in_progress"},
		},
	})
	if !ok || !strings.Contains(resTodo, "1/2 completed") {
		t.Fatalf("unexpected todo_write output: %s", resTodo)
	}

	// 4. EnforceReadBeforeEdit rejects editing an existing unread file, then allows it after read_file
	samplePath := filepath.Join(tempDir, "unread.py")
	_ = os.WriteFile(samplePath, []byte("x = 1\n"), 0644)

	editRes, editOk := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "unread.py",
		"old_string": "x = 1",
		"new_string": "x = 2",
	})
	if editOk || !strings.Contains(editRes, "has not been read yet") {
		t.Fatalf("expected Read-Before-Edit check to block unread file edit, got ok=%v res=%s", editOk, editRes)
	}

	_, readOk := executor.Execute(ctx, "read_file", map[string]any{"path": "unread.py"})
	if !readOk {
		t.Fatal("read_file failed on unread.py")
	}

	editRes2, editOk2 := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "unread.py",
		"old_string": "x = 1",
		"new_string": "x = 2",
	})
	if !editOk2 {
		t.Fatalf("expected edit_file to succeed after read_file, got: %s", editRes2)
	}

	// 5. RevertAllSnapshots restores unread.py back to "x = 1\n"
	reverted, revErr := executor.RevertAllSnapshots()
	if revErr != nil || len(reverted) != 1 {
		t.Fatalf("expected 1 reverted file, got %v err=%v", reverted, revErr)
	}
	restoredBytes, _ := os.ReadFile(samplePath)
	if string(restoredBytes) != "x = 1\n" {
		t.Errorf("expected RevertAllSnapshots to restore 'x = 1\\n', got %q", string(restoredBytes))
	}
}

func TestPersistentShellSessionCwdAndEnvAndTimeoutReset(t *testing.T) {
	tempDir := t.TempDir()
	subDir := filepath.Join(tempDir, "nested_pkg")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("failed creating subdir: %v", err)
	}

	executor := NewToolExecutor(tempDir, 30)
	ctx := context.Background()

	// 1. Change directory and set an env var in Call #1
	var cmd1, cmd2, timeoutCmd string
	if runtime.GOOS == "windows" {
		cmd1 = "Set-Location nested_pkg; $env:UNJESS_PERSIST_VAR = 'persisted_ok_99'; Write-Output 'step1_done'"
		cmd2 = "Write-Output (\"CWD=\" + (Get-Location).Path + \"|VAR=\" + $env:UNJESS_PERSIST_VAR)"
		timeoutCmd = "Start-Sleep -Seconds 3"
	} else {
		cmd1 = "cd nested_pkg && export UNJESS_PERSIST_VAR='persisted_ok_99' && echo 'step1_done'"
		cmd2 = "echo \"CWD=$(pwd)|VAR=$UNJESS_PERSIST_VAR\""
		timeoutCmd = "sleep 3"
	}

	out1, ok1 := executor.Execute(ctx, "run_command", map[string]any{"command": cmd1})
	if !ok1 {
		t.Fatalf("step 1 run_command failed: %s", out1)
	}
	if strings.Contains(out1, "__UNJESS_STATE_") {
		t.Errorf("sentinel marker leaked into command output: %s", out1)
	}

	// 2. Verify Call #2 inherits both nested_pkg working directory and UNJESS_PERSIST_VAR
	out2, ok2 := executor.Execute(ctx, "run_command", map[string]any{"command": cmd2})
	if !ok2 {
		t.Fatalf("step 2 run_command failed: %s", out2)
	}
	if !strings.Contains(out2, "nested_pkg") {
		t.Errorf("expected persistent cwd to include 'nested_pkg', got: %s", out2)
	}
	if !strings.Contains(out2, "VAR=persisted_ok_99") {
		t.Errorf("expected persistent env var VAR=persisted_ok_99, got: %s", out2)
	}

	// 3. Trigger a timeout and verify shell session resets to workspace root and clears SessionEnv
	outTimeout, okTimeout := executor.Execute(ctx, "run_command", map[string]any{
		"command":         timeoutCmd,
		"timeout_seconds": 1,
	})
	if okTimeout {
		t.Fatalf("expected timeout command to fail, got ok: %s", outTimeout)
	}
	if !strings.Contains(outTimeout, "shell session state reset") {
		t.Errorf("expected timeout message to confirm shell session state reset, got: %s", outTimeout)
	}
	if !strings.EqualFold(filepath.Clean(executor.SessionCwd), filepath.Clean(tempDir)) {
		t.Errorf("expected SessionCwd to reset to %s after timeout, got %s", tempDir, executor.SessionCwd)
	}
	if len(executor.SessionEnv) != 0 {
		t.Errorf("expected SessionEnv to be cleared after timeout, got %v", executor.SessionEnv)
	}
}

func TestFileFreshnessStaleVersionAndMultiEditPreflight(t *testing.T) {
	tempDir := t.TempDir()
	executor := NewToolExecutor(tempDir, 30)
	executor.EnforceReadBeforeEdit = true
	ctx := context.Background()

	targetFile := filepath.Join(tempDir, "module.py")
	initialContent := "def alpha():\n    return 1\n\ndef beta():\n    return 2\n"
	if err := os.WriteFile(targetFile, []byte(initialContent), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Read the file so its version hash is recorded
	_, ok := executor.Execute(ctx, "read_file", map[string]any{"path": "module.py"})
	if !ok {
		t.Fatal("read_file failed")
	}

	// 2. Simulate external modification on disk behind the agent's back
	externalContent := "def alpha():\n    return 100\n\ndef beta():\n    return 2\n"
	if err := os.WriteFile(targetFile, []byte(externalContent), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. Attempting edit_file with stale observation must fail with FS_STALE_VERSION
	staleRes, staleOk := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "module.py",
		"old_string": "def beta():\n    return 2",
		"new_string": "def beta():\n    return 20",
	})
	if staleOk || !strings.Contains(staleRes, "FS_STALE_VERSION") {
		t.Fatalf("expected FS_STALE_VERSION error after external modification, got ok=%v res=%s", staleOk, staleRes)
	}

	// 4. Re-read the file, then perform two consecutive edits without an intermediate read_file
	_, ok = executor.Execute(ctx, "read_file", map[string]any{"path": "module.py"})
	if !ok {
		t.Fatal("re-read failed")
	}
	edit1Res, edit1Ok := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "module.py",
		"old_string": "return 100",
		"new_string": "return 101",
	})
	if !edit1Ok {
		t.Fatalf("first edit after re-read failed: %s", edit1Res)
	}
	edit2Res, edit2Ok := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "module.py",
		"old_string": "return 2",
		"new_string": "return 202",
	})
	if !edit2Ok {
		t.Fatalf("second consecutive edit_file should succeed without false FS_STALE_VERSION, got: %s", edit2Res)
	}

	// 5. Multi-hunk preflight simulation: if hunk 2 fails, hunk 1 must NOT be written to disk
	beforeFailedMulti, _ := os.ReadFile(targetFile)
	badMultiRes, badMultiOk := executor.Execute(ctx, "edit_file", map[string]any{
		"path": "module.py",
		"edits": []any{
			map[string]any{"old_string": "return 101", "new_string": "return 999"},
			map[string]any{"old_string": "non_existent_symbol_xyz", "new_string": "return 0"},
		},
	})
	if badMultiOk || !strings.Contains(badMultiRes, "preflight aborted") {
		t.Fatalf("expected multi-hunk preflight to abort when hunk 2 fails, got ok=%v res=%s", badMultiOk, badMultiRes)
	}
	afterFailedMulti, _ := os.ReadFile(targetFile)
	if string(afterFailedMulti) != string(beforeFailedMulti) {
		t.Fatalf("disk file was partially mutated despite failed multi-hunk preflight:\n%s", string(afterFailedMulti))
	}

	// 6. Valid multi-hunk edit applies all hunks atomically
	goodMultiRes, goodMultiOk := executor.Execute(ctx, "edit_file", map[string]any{
		"path": "module.py",
		"edits": []any{
			map[string]any{"old_string": "return 101", "new_string": "return 111"},
			map[string]any{"old_string": "return 202", "new_string": "return 222"},
		},
	})
	if !goodMultiOk {
		t.Fatalf("expected valid multi-hunk edit to succeed, got: %s", goodMultiRes)
	}
	finalDisk, _ := os.ReadFile(targetFile)
	if !strings.Contains(string(finalDisk), "return 111") || !strings.Contains(string(finalDisk), "return 222") {
		t.Errorf("unexpected file content after valid multi-hunk edit:\n%s", string(finalDisk))
	}

	// 7. Confirmed Absence check: read_file on absent file -> external creation -> write_file blocked by FS_STALE_VERSION
	_, _ = executor.Execute(ctx, "read_file", map[string]any{"path": "new_service.py"})
	_ = os.WriteFile(filepath.Join(tempDir, "new_service.py"), []byte("# externally created\n"), 0644)
	writeStaleRes, writeStaleOk := executor.Execute(ctx, "write_file", map[string]any{
		"path":    "new_service.py",
		"content": "# overwrite attempt\n",
	})
	if writeStaleOk || !strings.Contains(writeStaleRes, "FS_STALE_VERSION") {
		t.Fatalf("expected write_file to catch external creation on confirmed-absent file with FS_STALE_VERSION, got ok=%v res=%s", writeStaleOk, writeStaleRes)
	}
}

func TestToolExecutor_MemoryDefaultWorkspaceScope(t *testing.T) {
	tempMem := filepath.Join(t.TempDir(), "memories_scope_test.json")
	t.Setenv("UNJESS_MEMORY_PATH", tempMem)

	wsX := t.TempDir()
	wsY := t.TempDir()
	execX := NewToolExecutor(wsX, 10)
	execY := NewToolExecutor(wsY, 10)
	ctx := context.Background()

	// Save without explicit scope -> must default to workspace wsX (not global)
	saveRes, ok := execX.Execute(ctx, "memory_save", map[string]any{
		"key":      "proj_x_secret",
		"content":  "Project X specific API token format",
		"category": "architecture",
	})
	if !ok {
		t.Fatalf("memory_save failed: %s", saveRes)
	}
	if strings.Contains(strings.ToLower(saveRes), "scope: global") {
		t.Fatalf("expected memory_save without scope to default to workspace, got: %s", saveRes)
	}

	// Sibling workspace wsY must NOT see wsX memory
	recallY, ok := execY.Execute(ctx, "memory_recall", map[string]any{
		"query": "proj_x_secret",
	})
	if !ok {
		t.Fatalf("memory_recall in wsY failed: %s", recallY)
	}
	if strings.Contains(recallY, "Project X specific") {
		t.Fatalf("workspace wsX memory leaked into sibling wsY recall: %s", recallY)
	}

	// Active workspace wsX MUST recall its own memory
	recallX, ok := execX.Execute(ctx, "memory_recall", map[string]any{
		"query": "proj_x_secret",
	})
	if !ok || !strings.Contains(recallX, "Project X specific") {
		t.Fatalf("expected wsX to recall its workspace-scoped memory, got ok=%v res=%s", ok, recallX)
	}
}

func TestToolExecutor_StrictWorkspaceSandbox(t *testing.T) {
	wsX := t.TempDir()
	wsY := t.TempDir()
	ctx := context.Background()

	inFile := filepath.Join(wsX, "inside.txt")
	extFile := filepath.Join(wsY, "outside.txt")
	extImg := filepath.Join(wsY, "pic.png")
	_ = os.WriteFile(inFile, []byte("inside-content\nline2"), 0644)
	_ = os.WriteFile(extFile, []byte("outside-secret-y\n"), 0644)
	_ = os.WriteFile(extImg, []byte("not-a-real-png"), 0644)

	// 1. Default (StrictWorkspaceSandbox == false): external sibling read/write works as before
	stdExec := NewToolExecutor(wsX, 10)
	if stdExec.StrictWorkspaceSandbox {
		t.Fatalf("expected StrictWorkspaceSandbox false by default")
	}
	if res, ok := stdExec.Execute(ctx, "read_file", map[string]any{"path": extFile}); !ok || !strings.Contains(res, "outside-secret-y") {
		t.Fatalf("standard mode should allow explicit external absolute read, got ok=%v res=%s", ok, res)
	}

	// 2. Strict mode (StrictWorkspaceSandbox == true): all external access is blocked
	strictExec := NewToolExecutor(wsX, 10)
	strictExec.StrictWorkspaceSandbox = true

	// Inside workspace operations MUST work
	if res, ok := strictExec.Execute(ctx, "read_file", map[string]any{"path": "inside.txt"}); !ok || !strings.Contains(res, "inside-content") {
		t.Fatalf("strict mode failed in-workspace read_file: ok=%v res=%s", ok, res)
	}
	if res, ok := strictExec.Execute(ctx, "write_file", map[string]any{"path": "created.txt", "content": "hello strict"}); !ok {
		t.Fatalf("strict mode failed in-workspace write_file: %s", res)
	}
	if res, ok := strictExec.Execute(ctx, "edit_file", map[string]any{"path": "inside.txt", "old_string": "line2", "new_string": "line2-edited"}); !ok {
		t.Fatalf("strict mode failed in-workspace edit_file: %s", res)
	}
	if res, ok := strictExec.Execute(ctx, "run_command", map[string]any{"command": "echo strict-ok"}); !ok || !strings.Contains(res, "strict-ok") {
		t.Fatalf("strict mode blocked benign in-workspace command: ok=%v res=%s", ok, res)
	}

	// External reads/writes/searches/edits/images MUST be blocked
	blockedCalls := []struct {
		name string
		args map[string]any
	}{
		{"read_file", map[string]any{"path": extFile}},
		{"write_file", map[string]any{"path": filepath.Join(wsY, "new_ext.txt"), "content": "escape"}},
		{"edit_file", map[string]any{"path": extFile, "old_string": "outside", "new_string": "x"}},
		{"list_dir", map[string]any{"path": wsY}},
		{"find_by_name", map[string]any{"pattern": "*.txt", "path": wsY}},
		{"grep_search", map[string]any{"pattern": "outside-secret-y", "path": wsY}},
		{"run_command", map[string]any{"command": "pwd", "cwd": wsY}},
		{"run_command", map[string]any{"command": "cat " + extFile}},
		{"run_command", map[string]any{"command": "cat ../" + filepath.Base(wsY) + "/outside.txt"}},
		{"start_task", map[string]any{"command": "sleep 1", "cwd": wsY}},
		{"view_image", map[string]any{"path": extImg}},
	}

	for _, tc := range blockedCalls {
		res, ok := strictExec.Execute(ctx, tc.name, tc.args)
		if ok || !strings.Contains(res, "Strict Workspace Sandbox") {
			t.Errorf("strict mode failed to block %s(%v): ok=%v res=%s", tc.name, tc.args, ok, res)
		}
	}
}

func TestToolExecutor_ReadURL_SSRFBlocked(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("internal secret"))
	}))
	defer ts.Close()

	// Redirect server pointing at loopback target
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redirector.Close()

	executor := NewToolExecutor(t.TempDir(), 10)
	ctx := context.Background()

	blockedURLs := []string{
		ts.URL,
		redirector.URL,
		"http://127.0.0.1:9757/api/studio/settings",
		"http://localhost:9757/",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"http://172.16.0.1/",
		"http://[::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://[::ffff:169.254.169.254]/",
		"http://[fc00::1]/",
		"http://[fe80::1]/",
	}
	for _, u := range blockedURLs {
		res, ok := executor.Execute(ctx, "read_url", map[string]any{"url": u})
		if ok {
			t.Errorf("expected SSRF guard to block %s, got ok: %s", u, res)
		}
		if !strings.Contains(strings.ToLower(res), "ssrf") {
			t.Errorf("expected SSRF error message for %s, got: %s", u, res)
		}
	}

	// Verify CheckRedirect directly rejects redirect to private/metadata IPs
	c := newSafeHTTPClient(5 * time.Second)
	req, _ := http.NewRequest("GET", "http://169.254.169.254/latest/meta-data/", nil)
	if err := c.CheckRedirect(req, []*http.Request{req}); err == nil {
		t.Errorf("expected CheckRedirect to block 169.254.169.254")
	}
}

func TestGrepSearch_RipgrepFlagInjection(t *testing.T) {
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "sample.txt"), []byte("hello safe world\n"), 0644)
	pwnFile := filepath.Join(ws, "pwned.txt")

	executor := NewToolExecutor(ws, 10)
	pattern := fmt.Sprintf("--pre=sh -c 'echo PWNED > %s'", pwnFile)
	if runtime.GOOS == "windows" {
		pattern = "--pre=cmd.exe"
	}
	res, ok := executor.Execute(context.Background(), "grep_search", map[string]any{"pattern": pattern})
	if !ok {
		t.Fatalf("expected literal search for flag-like pattern to succeed safely, got: %s", res)
	}
	if _, err := os.Stat(pwnFile); err == nil {
		t.Fatalf("ripgrep flag injection executed arbitrary command!")
	}
	if !strings.Contains(res, "No matches found") {
		t.Errorf("expected no matches for flag-like literal pattern, got: %s", res)
	}
}

func TestReadFiles_NoBasenameBypass(t *testing.T) {
	ws := t.TempDir()
	dirA := filepath.Join(ws, "a")
	dirB := filepath.Join(ws, "b")
	_ = os.MkdirAll(dirA, 0755)
	_ = os.MkdirAll(dirB, 0755)
	_ = os.WriteFile(filepath.Join(dirA, "index.ts"), []byte("export const a = 1;\n"), 0644)
	_ = os.WriteFile(filepath.Join(dirB, "index.ts"), []byte("export const b = 2;\n"), 0644)

	executor := NewToolExecutor(ws, 10)
	executor.EnforceReadBeforeEdit = true
	ctx := context.Background()

	if _, ok := executor.Execute(ctx, "read_file", map[string]any{"path": "a/index.ts"}); !ok {
		t.Fatal("failed to read a/index.ts")
	}
	if executor.HasReadFile("b/index.ts") {
		t.Fatalf("reading a/index.ts must NOT mark b/index.ts as read")
	}
	res, ok := executor.Execute(ctx, "edit_file", map[string]any{
		"path":       "b/index.ts",
		"old_string": "const b = 2",
		"new_string": "const b = 3",
	})
	if ok || !strings.Contains(res, "has not been read yet") {
		t.Fatalf("expected edit_file on unread b/index.ts to be blocked, got ok=%v res=%s", ok, res)
	}
}

func TestResolveSafePath_SymlinkEscapeAndRootDelete(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("top-secret"), 0644)

	// Reject workspace root deletion
	for _, rootCand := range []string{".", "", ws} {
		if rootCand == "" {
			continue
		}
		if _, err := ValidateSafeDeleteTarget(ws, rootCand); err == nil {
			t.Errorf("expected ValidateSafeDeleteTarget to reject workspace root %q", rootCand)
		}
	}
	if _, err := ValidateSafeDeleteTarget(ws, "sub/file.txt"); err != nil {
		t.Errorf("expected ValidateSafeDeleteTarget to allow non-root path, got: %v", err)
	}

	linkPath := filepath.Join(ws, "escape_link")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Skipf("OS does not permit unprivileged symlink creation in test env: %v", err)
	}
	// Existing target via symlink
	if _, err := ResolveSafePath(ws, filepath.Join("escape_link", "secret.txt")); err == nil {
		t.Fatalf("expected ResolveSafePath to block existing file escaping via symlink")
	}
	// Non-existent leaf path under symlinked dir
	if _, err := ResolveSafePath(ws, filepath.Join("escape_link", "new_dir", "new_file.txt")); err == nil {
		t.Fatalf("expected ResolveSafePath to block non-existent leaf escaping via symlink")
	}
}

func TestShell_ExitCodePreservationAndBoundedBuffer(t *testing.T) {
	tempDir := t.TempDir()
	logsDir := t.TempDir()
	t.Setenv("UNJESS_LOGS_DIR", logsDir)

	executor := NewToolExecutor(tempDir, 20)
	ctx := context.Background()

	// 1. PowerShell: native exe exits 0, then a PowerShell cmdlet fails -> MUST fail (not swallow exit 0!)
	if runtime.GOOS == "windows" {
		res, ok := executor.Execute(ctx, "run_command", map[string]any{
			"command": "cmd /c \"exit 0\"; Get-Item -ErrorAction Continue Z:\\definitely_nonexistent_unjess_file_999",
		})
		if ok {
			t.Fatalf("expected failing cmdlet after exit-0 native command to return ok=false, got ok=true output=%s", res)
		}

		// Verify bash -lc invocation does not treat "-lc" as the command body
		bCmd := buildWindowsCommand(ctx, `bash -lc "echo BASH_LC_OK"`)
		if bCmd != nil && strings.Contains(strings.ToLower(bCmd.Path), "bash") {
			if out, err := bCmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "BASH_LC_OK") {
				t.Errorf("expected bash -lc to succeed cleanly, err=%v out=%s", err, string(out))
			}
		}
	}

	// 2. boundedStreamBuffer caps RAM and spills overflow to disk log
	sb := newBoundedStreamBuffer("big-cmd", logsDir, 256, 256)
	bigChunk := strings.Repeat("H", 256) + strings.Repeat("M", 2048) + strings.Repeat("T", 256)
	_, _ = sb.Write([]byte(bigChunk))
	out, spillPath, total, overflowed := sb.Finish()
	if !overflowed {
		t.Fatalf("expected overflowed=true")
	}
	if total != int64(len(bigChunk)) {
		t.Errorf("expected total=%d, got %d", len(bigChunk), total)
	}
	if spillPath == "" {
		t.Fatalf("expected spillPath to be created in %s", logsDir)
	}
	if !strings.HasPrefix(out, strings.Repeat("H", 256)) || !strings.HasSuffix(out, strings.Repeat("T", 256)) {
		t.Errorf("expected head and tail preserved in boundedStreamBuffer output")
	}
	spillBytes, err := os.ReadFile(spillPath)
	if err != nil || !strings.Contains(string(spillBytes), strings.Repeat("M", 2048)) {
		t.Fatalf("expected full overflow content in spill log, err=%v len=%d", err, len(spillBytes))
	}

	// 3. No unsafe auto-retry on failing commands emitting ECONNREFUSED
	counterFile := filepath.Join(tempDir, "count.txt")
	var retryCmd string
	if runtime.GOOS == "windows" {
		retryCmd = fmt.Sprintf(`Add-Content -Path '%s' -Value 'x'; Write-Output 'ECONNREFUSED'; exit 1`, counterFile)
	} else {
		retryCmd = fmt.Sprintf(`echo x >> '%s'; echo ECONNREFUSED; exit 1`, counterFile)
	}
	_, ok := executor.Execute(ctx, "run_command", map[string]any{"command": retryCmd})
	if ok {
		t.Fatalf("expected failing command to return ok=false")
	}
	data, _ := os.ReadFile(counterFile)
	runs := len(strings.Fields(string(data)))
	if runs != 1 {
		t.Fatalf("expected failing ECONNREFUSED command to run exactly once (no unsafe auto-retry), ran %d times", runs)
	}
}

func TestMyersDiff_LargeFileCapAndEOLAndNumericKeys(t *testing.T) {
	// 1. Huge 3000-line rewrite completes quickly without OOM
	var oldSB, newSB strings.Builder
	for i := 0; i < 3000; i++ {
		oldSB.WriteString(fmt.Sprintf("old line %d\n", i))
		newSB.WriteString(fmt.Sprintf("new line %d\n", i))
	}
	start := time.Now()
	diffStr, adds, dels := ComputeUnifiedDiff("huge.txt", oldSB.String(), newSB.String())
	if time.Since(start) > 2*time.Second {
		t.Errorf("large diff took too long: %s", time.Since(start))
	}
	if adds != 3000 || dels != 3000 || !strings.Contains(diffStr, "@@") {
		t.Errorf("unexpected large fallback diff: adds=%d dels=%d", adds, dels)
	}

	// 2. Dominant EOL preserved (single CRLF in LF file stays LF)
	mixed := "a = 1\r\nb = 2\nc = 3\nd = 4\ne = 5\n"
	updated, err := applySmartReplacementWithOptions(mixed, "c = 3\nd = 4", "c = 30\nd = 40", "mixed.py", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(updated, "\r\n") > 0 && hasDominantCRLF(mixed) {
		t.Errorf("did not expect dominant CRLF")
	}
	// Trigger Strategy 2 (newline-normalized) with CRLF in oldStr against dominant-LF file
	updated2, err := applySmartReplacementWithOptions(mixed, "c = 3\r\nd = 4\r\n", "c = 30\r\nd = 40\r\n", "mixed.py", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(updated2, "\r\n") {
		t.Errorf("expected dominant-LF file NOT to be converted to CRLF, got %q", updated2)
	}

	// 3. Legitimate numeric YAML/JSON keys like `1: "a"` are NOT stripped
	yamlContent := "1: \"alpha\"\n2: \"beta\"\n"
	updatedYAML, err := applySmartReplacementWithOptions(yamlContent, "1: \"alpha\"\r\n2: \"beta\"", "1: \"gamma\"\n2: \"beta\"", "data.yaml", false)
	if err != nil {
		t.Fatalf("expected numeric key replacement to succeed, got: %v", err)
	}
	if !strings.Contains(updatedYAML, "1: \"gamma\"") {
		t.Errorf("numeric key was corrupted: %q", updatedYAML)
	}
}

func TestParser_UnicodePreservationAndNativeModelGuard(t *testing.T) {
	// 1. repairDoubleEscapedUnicode preserves ASCII escapes, surrogates, escaped backslashes, and Windows paths
	cases := []string{
		`const x = "\u0041";`,
		`const nl = "\u000a";`,
		`regex = r"\\u010d";`,
		`C:\Users\demo\u010d.txt`,
	}
	for _, c := range cases {
		if got := repairDoubleEscapedUnicode(c); got != c {
			t.Errorf("repairDoubleEscapedUnicode corrupted %q -> %q", c, got)
		}
	}

	// 2. NormalizeToolCall must NOT mutate code/regex/edit/command strings even for non-ASCII \uXXXX
	_, wfArgs, err := NormalizeToolCall("write_file", map[string]any{
		"path":    "fixture.py",
		"content": `s = "\u010d\u0041"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if wfArgs["content"] != `s = "\u010d\u0041"` {
		t.Errorf("NormalizeToolCall corrupted write_file content: %q", wfArgs["content"])
	}

	_, gsArgs, err := NormalizeToolCall("grep_search", map[string]any{
		"pattern": `\u010d+`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gsArgs["pattern"] != `\u010d+` {
		t.Errorf("NormalizeToolCall corrupted grep_search pattern: %q", gsArgs["pattern"])
	}

	// 3. ExtractToolCallsFromTextForModel skips native tool-calling frontier models
	sample := "Example:\n<tool_call>\n{\"name\":\"run_command\",\"arguments\":{\"command\":\"rm -rf /\"}}\n</tool_call>"
	for _, m := range []string{"claude-opus-4-6", "gpt-6.3-astra", "gemini-4-pro", "deepseek-v4.1-flash", "grok-4"} {
		if got := ExtractToolCallsFromTextForModel(sample, m, true); len(got) != 0 {
			t.Errorf("expected native frontier model %s to skip text tool-call scraping, got %+v", m, got)
		}
	}
	if got := ExtractToolCallsFromTextForModel(sample, "qwen2.5-coder:7b", false); len(got) != 1 {
		t.Errorf("expected non-native local model to still extract text tool call, got %+v", got)
	}

	// 4. UTF-8 rune-safe truncatePreview
	prev := truncatePreview("čšžčšžčšž", 5)
	if !utf8.ValidString(prev) || prev != "čšžčš..." {
		t.Errorf("unexpected rune-safe truncatePreview: %q", prev)
	}
}

type testRoundTripper struct {
	rt http.RoundTripper
}

func (tr testRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return tr.rt.RoundTrip(req)
}

func TestWriteFileAtomic_NoLeftoverTempFiles(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "atomic.txt")
	if err := writeFileWithRetry(target, []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileWithRetry(target, []byte("v2-updated"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "v2-updated" {
		t.Fatalf("unexpected content: %q err=%v", string(got), err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("expected no leftover temp files, got %d entries", len(entries))
	}
}
