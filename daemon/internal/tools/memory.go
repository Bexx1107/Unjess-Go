package tools

import (
	"fmt"
	"strings"
	"unjess-daemon/internal/memory"
)

// executeMemorySave saves or updates a cross-session memory in ~/.unjess/memory/memories.json.
func (t *ToolExecutor) executeMemorySave(args map[string]any) (string, bool) {
	key := getString(args, "key", "name")
	if strings.TrimSpace(key) == "" {
		return "Error: key is required", false
	}
	content := getString(args, "content", "value")
	if strings.TrimSpace(content) == "" {
		return "Error: content is required", false
	}
	category := getString(args, "category", "type")
	scope := getString(args, "scope")

	ws := strings.TrimSpace(t.WorkspacePath)
	if strings.EqualFold(strings.TrimSpace(scope), "global") || ws == "" {
		ws = "global"
	}

	var tags []string
	if rawTags, ok := args["tags"].([]any); ok {
		for _, rt := range rawTags {
			if s := strings.TrimSpace(fmt.Sprint(rt)); s != "" {
				tags = append(tags, s)
			}
		}
	} else if rawTagsStr, ok := args["tags"].([]string); ok {
		tags = rawTagsStr
	}

	entry, err := memory.SaveMemory(key, category, content, ws, tags)
	if err != nil {
		return fmt.Sprintf("Error saving memory: %v", err), false
	}

	return fmt.Sprintf("Successfully saved cross-session memory [%s] '%s' (scope: %s, ID: %s): %s", entry.Category, entry.Key, entry.Workspace, entry.ID, entry.Content), true
}

// executeMemoryRecall searches and recalls persistent memories across all sessions.
func (t *ToolExecutor) executeMemoryRecall(args map[string]any) (string, bool) {
	query := getString(args, "query", "q")
	category := getString(args, "category", "type")

	entries := memory.SearchMemories(query, category, t.WorkspacePath)
	if len(entries) == 0 {
		if query != "" {
			return fmt.Sprintf("No memories found matching query '%s'.", query), true
		}
		return "No persistent memories found in ~/.unjess/memory/memories.json.", true
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("### Recalled Memories (%d found)\n", len(entries)))
	for _, e := range entries {
		wsScope := e.Workspace
		if wsScope == "" {
			wsScope = "global"
		}
		tagsStr := ""
		if len(e.Tags) > 0 {
			tagsStr = fmt.Sprintf(" [tags: %s]", strings.Join(e.Tags, ", "))
		}
		sb.WriteString(fmt.Sprintf("- **[%s] %s** (scope: %s%s, id: `%s`):\n  %s\n", e.Category, e.Key, wsScope, tagsStr, e.ID, e.Content))
	}

	return strings.TrimSpace(sb.String()), true
}

// executeMemoryDelete deletes a persistent memory entry by key or ID.
func (t *ToolExecutor) executeMemoryDelete(args map[string]any) (string, bool) {
	key := getString(args, "key", "id", "name")
	if strings.TrimSpace(key) == "" {
		return "Error: key or id is required", false
	}

	deleted, err := memory.DeleteMemory(key)
	if err != nil {
		return fmt.Sprintf("Error deleting memory: %v", err), false
	}
	if !deleted {
		return fmt.Sprintf("No memory entry found with key or ID: '%s'", key), false
	}

	return fmt.Sprintf("Successfully deleted memory entry: '%s'", key), true
}
