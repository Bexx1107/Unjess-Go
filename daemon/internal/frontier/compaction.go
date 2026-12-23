package frontier

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

var compactedToolLogCounter uint64

// compactionErrorMarkers detects critical failure lines when compacting old tool outputs.
var compactionErrorMarkers = []string{
	"FAILED",
	"FAIL:",
	"[FAIL]",
	"Error:",
	"ERROR:",
	"AssertionError",
	"Traceback (most recent call last):",
	"panic:",
	"fatal error:",
	"SyntaxError",
	"TypeError",
	"ValueError",
	"NameError",
	"AttributeError",
	"NullPointerException",
	"undefined reference",
	"Segmentation fault",
	"BUILD FAILED",
	"Compilation error",
	"error[E",
	"Exception in thread",
	"ModuleNotFoundError",
	"ImportError",
	"undefined symbol",
	"Expected:",
	"Received:",
}

// GetGlobalLogsDir returns the global Unjess logs directory (~/.unjess/logs),
// honoring UNJESS_LOGS_DIR when set (e.g. in tests).
func GetGlobalLogsDir() string {
	if override := strings.TrimSpace(os.Getenv("UNJESS_LOGS_DIR")); override != "" {
		return override
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".unjess", "logs")
	}
	return filepath.Join(os.TempDir(), "unjess_logs")
}

// SaveToolOutputLog persists uncompacted tool output to ~/.unjess/logs/ (mode 0600)
// and returns the absolute file path, or "" if saving fails.
func SaveToolOutputLog(toolName, content string) string {
	logsDir := GetGlobalLogsDir()
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		return ""
	}
	seq := atomic.AddUint64(&compactedToolLogCounter, 1)
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, strings.TrimSpace(toolName))
	if safeName == "" {
		safeName = "tool"
	}
	filename := fmt.Sprintf("tool_%s_%s_%d.log", safeName, time.Now().Format("20060102_150405"), seq)
	fullPath := filepath.Join(logsDir, filename)

	header := fmt.Sprintf("# Tool: %s\n# Saved at: %s\n# Original runes: %d, bytes: %d\n\n",
		toolName, time.Now().UTC().Format(time.RFC3339), utf8.RuneCountInString(content), len(content))
	if err := os.WriteFile(fullPath, []byte(header+content), 0600); err != nil {
		return ""
	}
	return fullPath
}

func truncateRunesHead(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes])
}

func truncateRunesTail(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-maxRunes:])
}

func extractMiddleErrorContext(middle string, maxRunes int) string {
	if maxRunes < 80 || strings.TrimSpace(middle) == "" {
		return ""
	}
	lines := strings.Split(middle, "\n")
	firstErrIdx := -1
	for i, line := range lines {
		upper := strings.ToUpper(line)
		for _, m := range compactionErrorMarkers {
			if strings.Contains(line, m) || strings.Contains(upper, strings.ToUpper(m)) {
				firstErrIdx = i
				break
			}
		}
		if firstErrIdx != -1 {
			break
		}
	}
	if firstErrIdx == -1 {
		return ""
	}
	start := firstErrIdx - 4
	if start < 0 {
		start = 0
	}
	end := firstErrIdx + 35
	if end > len(lines) {
		end = len(lines)
	}
	snippet := strings.Join(lines[start:end], "\n")
	return truncateRunesHead(snippet, maxRunes)
}

// CompactOldToolOutput compacts lengthy tool outputs into rune-safe summaries that honor maxLen,
// preserve error/stack-trace context from the omitted middle, and offload the full uncompacted
// output to ~/.unjess/logs/ with an exact re-read path.
func CompactOldToolOutput(toolName string, content string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 1200
	}
	origRunes := utf8.RuneCountInString(content)
	if origRunes <= maxLen {
		return content
	}

	// Avoid repeatedly offloading already-compacted outputs.
	logPath := ""
	if !strings.HasPrefix(content, "[Compacted earlier ") {
		logPath = SaveToolOutputLog(toolName, content)
	}

	header := fmt.Sprintf("[Compacted earlier %s output (%d chars):\n", toolName, origRunes)
	marker := "\n... [pruned to save context window] ...\n"
	footer := "]"
	if logPath != "" {
		footer = fmt.Sprintf("\n(Full output saved to %s — re-read with read_file or grep_search if needed)]", logPath)
	}

	overhead := utf8.RuneCountInString(header) + utf8.RuneCountInString(marker) + utf8.RuneCountInString(footer)
	bodyBudget := maxLen - overhead
	if bodyBudget < 80 {
		// Still keep a compact rune-safe head+tail even when maxLen is very small.
		if maxLen < 120 {
			return truncateRunesHead(content, maxLen)
		}
		shortHeader := fmt.Sprintf("[Compacted earlier %s output (%d chars):\n", toolName, origRunes)
		shortFooter := "]"
		if logPath != "" {
			shortFooter = fmt.Sprintf("\nFull: %s]", logPath)
		}
		rem := maxLen - utf8.RuneCountInString(shortHeader) - utf8.RuneCountInString(marker) - utf8.RuneCountInString(shortFooter)
		if rem < 40 {
			rem = 40
		}
		headLen := rem * 6 / 10
		tailLen := rem - headLen
		return shortHeader + truncateRunesHead(content, headLen) + marker + truncateRunesTail(content, tailLen) + shortFooter
	}

	runes := []rune(content)
	headLen := bodyBudget * 6 / 10
	tailLen := bodyBudget * 4 / 10
	if headLen+tailLen > origRunes {
		return content
	}

	middle := string(runes[headLen : origRunes-tailLen])
	errBudget := bodyBudget * 4 / 10
	errMarker := "\n... [error context preserved from middle] ...\n"
	errCtx := ""
	if errBudget >= 120 {
		errCtx = extractMiddleErrorContext(middle, errBudget-utf8.RuneCountInString(errMarker))
	}

	if errCtx != "" {
		// Rebalance bodyBudget across head (35%), error context (<=40%), and tail (25%).
		remAfterErr := bodyBudget - utf8.RuneCountInString(errMarker) - utf8.RuneCountInString(errCtx)
		if remAfterErr >= 40 {
			headLen = remAfterErr * 6 / 10
			tailLen = remAfterErr - headLen
			head := string(runes[:headLen])
			tail := string(runes[origRunes-tailLen:])
			return header + head + marker + errMarker + errCtx + marker + tail + footer
		}
	}

	head := string(runes[:headLen])
	tail := string(runes[origRunes-tailLen:])
	return header + head + marker + tail + footer
}

// PruneIntraTurnToolOutputs compacts older tool outputs across a conversation history.
func PruneIntraTurnToolOutputs(messagesTotalChars int, maxToolOutputChars int, keepRecentTools int, messages []map[string]any) []map[string]any {
	if len(messages) == 0 {
		return messages
	}
	if maxToolOutputChars <= 0 {
		maxToolOutputChars = 1200
	}
	if keepRecentTools < 0 {
		keepRecentTools = 2
	}

	totalChars := 0
	for _, msg := range messages {
		if content, ok := msg["content"].(string); ok {
			totalChars += utf8.RuneCountInString(content)
		}
	}
	if messagesTotalChars > 0 && totalChars <= messagesTotalChars {
		return messages
	}

	type toolRef struct {
		idx  int
		name string
	}
	var toolIndices []toolRef
	for i, msg := range messages {
		role, _ := msg["role"].(string)
		name, _ := msg["name"].(string)
		if name == "" {
			name, _ = msg["tool_name"].(string)
		}
		if role == "tool" || name != "" {
			if name == "" {
				name = "tool"
			}
			toolIndices = append(toolIndices, toolRef{idx: i, name: name})
		}
	}

	compactCount := len(toolIndices) - keepRecentTools
	if compactCount <= 0 {
		return messages
	}

	cloned := make([]map[string]any, len(messages))
	for i, msg := range messages {
		m := make(map[string]any, len(msg))
		for k, v := range msg {
			m[k] = v
		}
		cloned[i] = m
	}

	for k := 0; k < compactCount; k++ {
		idx := toolIndices[k].idx
		name := toolIndices[k].name
		if content, ok := cloned[idx]["content"].(string); ok {
			if utf8.RuneCountInString(content) > maxToolOutputChars {
				cloned[idx]["content"] = CompactOldToolOutput(name, content, maxToolOutputChars)
			}
		}
	}

	return cloned
}

// BuildRollingCompactionPrompt generates an executive summary prompt for /compact.
func BuildRollingCompactionPrompt(turnsSummary string) string {
	return "Summarize the key context, architectural decisions made, files inspected or modified, and current progress from these turns into a concise executive summary to free up the conversation context window while preserving critical technical details and pending goals:\n\n" + turnsSummary
}
