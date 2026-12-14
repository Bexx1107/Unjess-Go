package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unjess-daemon/internal/tools"
)

// firstNonEmptyLine returns the first non-empty trimmed line from s.
func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		trimmed = strings.TrimLeft(trimmed, "#*-•> ")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// extractStreamingToolHint extracts a short target path or command hint from a partial JSON tool input stream.
func extractStreamingToolHint(rawJSON string) string {
	for _, key := range []string{`"path"`, `"file_path"`, `"target_file"`, `"command"`, `"query"`, `"url"`} {
		idx := strings.Index(rawJSON, key)
		if idx == -1 {
			continue
		}
		rest := rawJSON[idx+len(key):]
		colonIdx := strings.Index(rest, ":")
		if colonIdx == -1 {
			continue
		}
		rest = strings.TrimSpace(rest[colonIdx+1:])
		if !strings.HasPrefix(rest, `"`) {
			continue
		}
		rest = rest[1:]
		endQuote := strings.Index(rest, `"`)
		val := rest
		if endQuote != -1 {
			val = rest[:endQuote]
		}
		val = strings.TrimSpace(val)
		if val != "" {
			if key == `"path"` || key == `"file_path"` || key == `"target_file"` {
				return filepath.Base(val)
			}
			return truncateStr(val, 36)
		}
	}
	return ""
}

// isTransitionalNarration detects whether an assistant's response consists of intermediate commentary
// or future-planned action narration without actually calling any tools.
func isTransitionalNarration(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)

	// If it asks a question to the user, it is not an uncalled action
	if strings.HasSuffix(trimmed, "?") || strings.Contains(lower, "could you clarify") || strings.Contains(lower, "please provide") {
		return false
	}

	// If it explicitly states the task is complete, it is not transitional
	completionMarkers := []string{
		"task is complete", "task is completed", "all requirements have been met",
		"i have completed", "here is the final", "completed the task", "all tests pass",
		"finished the implementation", "work is complete", "successfully completed",
	}
	for _, marker := range completionMarkers {
		if strings.Contains(lower, marker) {
			return false
		}
	}

	// Check for common transitional narration cues
	transitionalPrefixes := []string{
		"i will now", "i'll now", "now i will", "now let's", "let me now",
		"let's first", "first, let's", "first let me", "next, i will", "next, let's",
		"i am going to", "let me check", "let's check", "let me inspect", "let's inspect",
		"i will inspect", "let me examine", "let's examine", "i will run", "let's run",
		"now we need to", "let's verify", "let me verify", "let me see", "now the styles for",
		"let's test", "let me test", "i will test",
	}
	for _, cue := range transitionalPrefixes {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func isVerifiableSourceCodeFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case ".go", ".py", ".rs", ".ts", ".tsx", ".js", ".jsx", ".c", ".cpp", ".cc", ".h", ".hpp", ".cs", ".java", ".rb", ".php":
		return true
	default:
		return false
	}
}

func workspaceHasTestSuite(wsPath string) bool {
	for _, rel := range []string{"tests", "test", "go.mod", "Cargo.toml", "package.json", "pytest.ini", "pyproject.toml"} {
		if _, err := os.Stat(filepath.Join(wsPath, rel)); err == nil {
			return true
		}
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Stat("/tests"); err == nil {
			return true
		}
	}
	return false
}

// isTransparentBookkeepingTool returns true for status/bookkeeping tools (such as todo_write)
// that must remain transparent to repeat-tool loop detection so a pattern like
// grep -> todo_write -> grep -> todo_write -> grep is caught as 3 consecutive identical greps.
func isTransparentBookkeepingTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "todo_write", "todowrite", "todo_read", "mcp_status", "tool_search", "poll_task":
		return true
	default:
		return false
	}
}

func normalizeValueForCanonicalKey(v any) any {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, inner := range val {
			out[strings.TrimSpace(k)] = normalizeValueForCanonicalKey(inner)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, inner := range val {
			out[i] = normalizeValueForCanonicalKey(inner)
		}
		return out
	default:
		return v
	}
}

// canonicalizeToolCallKey produces a deterministic key-sorted JSON signature for a tool call
// with trimmed string arguments (dsh-loop-repeat-tool-guard parity).
func canonicalizeToolCallKey(name string, args map[string]any) string {
	cleanName := strings.ToLower(strings.TrimSpace(name))
	if len(args) == 0 {
		return cleanName + ":{}"
	}
	norm := normalizeValueForCanonicalKey(args)
	b, err := json.Marshal(norm)
	if err != nil {
		return cleanName + ":" + fmt.Sprint(args)
	}
	return cleanName + ":" + string(b)
}

// updateRepeatToolState updates the consecutive identical tool call counter while treating
// bookkeeping tools (like todo_write) as transparent.
func updateRepeatToolState(name string, args map[string]any, lastKey *string, sameCount *int) (int, bool) {
	if isTransparentBookkeepingTool(name) {
		return *sameCount, false
	}
	key := canonicalizeToolCallKey(name, args)
	if key == *lastKey {
		*sameCount++
	} else {
		*lastKey = key
		*sameCount = 1
	}
	return *sameCount, true
}

// formatRepeatToolReminder returns an escalating [3, 5, 8] loop-recovery reminder when a tool call
// is repeated with identical canonical arguments or when consecutive failures occur.
func formatRepeatToolReminder(toolName string, sameToolCount int, failStreak int) string {
	if isTransparentBookkeepingTool(toolName) && failStreak < 3 {
		return ""
	}
	if sameToolCount >= 8 {
		return fmt.Sprintf("\n\n<mentor_analysis>\n[PentAGI Execution Monitor — CRITICAL Loop Escalation (Repeated Identical Call #%d)]\n- Observation: You have executed `%s` with the exact same arguments %d times (including across any intermediate todo_write updates).\n- Mandatory Action: STOP calling `%s` with these arguments immediately. You are in a hard repetition loop. Either modify the target code/parameters, switch to a completely different tool, or synthesize your current results and finish the turn.\n</mentor_analysis>", sameToolCount, toolName, sameToolCount, toolName)
	}
	if sameToolCount >= 5 {
		return fmt.Sprintf("\n\n<mentor_analysis>\n[PentAGI Execution Monitor — High-Severity Loop Warning (Repeated Identical Call #%d)]\n- Observation: You have repeated `%s` with identical arguments %d times without changing state.\n- Strategic Guidance: Repeating this call again will not produce a different outcome. Inspect the previous output carefully and change your approach or parameters now.\n</mentor_analysis>", sameToolCount, toolName, sameToolCount)
	}
	if sameToolCount >= 3 || failStreak >= 3 {
		return "\n\n<mentor_analysis>\n[PentAGI Execution Monitor — Loop / Stuck Pattern Detected]\n- Observation: You have repeated the same tool call or encountered consecutive tool failures without advancing toward the objective.\n- Strategic Guidance: Do NOT repeat the exact same command or search. Analyze why the previous attempt failed, pivot to a different tool or attack/coding vector, or synthesize your findings and conclude if the task is complete.\n</mentor_analysis>"
	}
	return ""
}

// detectLeftoverScratchFiles checks if any temporary debug/repro files created during
// the turn still exist on disk so pre-exit verification can prompt cleanup.
func detectLeftoverScratchFiles(wsPath string, touched []tools.FileTouch) []string {
	var leftovers []string
	seen := make(map[string]bool)
	scratchPatterns := []string{
		"test_debug", "debug_", "repro_", "reproduce_", "scratch_", "tmp_", "temp_test",
	}
	for _, ft := range touched {
		if ft.Action != "created" || ft.IsDir {
			continue
		}
		rel := filepath.ToSlash(strings.TrimSpace(ft.Path))
		if seen[rel] {
			continue
		}
		baseLower := strings.ToLower(filepath.Base(rel))
		isScratchName := false
		for _, pat := range scratchPatterns {
			if strings.HasPrefix(baseLower, pat) {
				isScratchName = true
				break
			}
		}
		if !isScratchName {
			continue
		}
		fullPath := ft.Path
		if !filepath.IsAbs(fullPath) {
			fullPath = filepath.Join(wsPath, ft.Path)
		}
		if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
			seen[rel] = true
			leftovers = append(leftovers, rel)
		}
	}
	return leftovers
}
