package frontier

import "fmt"

// CompactOldToolOutput compacts lengthy tool outputs into head + tail summaries.
func CompactOldToolOutput(toolName string, content string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 1200
	}
	if len(content) <= maxLen {
		return content
	}

	headLen := 500
	tailLen := 300
	if len(content) <= headLen+tailLen {
		return content
	}

	head := content[:headLen]
	tail := content[len(content)-tailLen:]

	return fmt.Sprintf("[Compacted earlier %s output (%d chars):\n%s\n... [pruned to save context window] ...\n%s]",
		toolName, len(content), head, tail)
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
			totalChars += len(content)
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
			if len(content) > maxToolOutputChars {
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
