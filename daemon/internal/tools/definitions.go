package tools

import (
	"sort"
	"strings"
	"unjess-daemon/internal/frontier"
)

func sortToolDefinitionsByName(defs []map[string]any) {
	sort.Slice(defs, func(i, j int) bool {
		ni, _ := defs[i]["name"].(string)
		if ni == "" {
			if fn, ok := defs[i]["function"].(map[string]any); ok {
				ni, _ = fn["name"].(string)
			}
		}
		nj, _ := defs[j]["name"].(string)
		if nj == "" {
			if fn, ok := defs[j]["function"].(map[string]any); ok {
				nj, _ = fn["name"].(string)
			}
		}
		return ni < nj
	})
}

func customToolNameSet() map[string]bool {
	customs := frontier.CustomToolDefinitions()
	if len(customs) == 0 {
		return nil
	}
	set := make(map[string]bool, len(customs))
	for _, ct := range customs {
		n, _ := ct["name"].(string)
		if n == "" {
			if fn, ok := ct["function"].(map[string]any); ok {
				n, _ = fn["name"].(string)
			}
		}
		if n != "" {
			set[n] = true
		}
	}
	return set
}

// CoreToolDefinitions returns deterministically ordered JSON Schema definitions for all core and custom tools.
func CoreToolDefinitions() []map[string]any {
	defs := make([]map[string]any, 0, 44)
	defs = append(defs, coreFilesystemAndExecToolDefinitions()...)
	defs = append(defs, coreAgentAndWebToolDefinitions()...)
	defs = append(defs, coreCodeIntelToolDefinitions()...)
	defs = append(defs, coreFrontierAndSecurityToolDefinitions()...)
	defs = append(defs, coreManagementToolDefinitions()...)

	customs := frontier.CustomToolDefinitions()
	if len(customs) > 0 {
		defs = append(defs, customs...)
	}
	sortToolDefinitionsByName(defs)
	return defs
}

// coreListedToolNames defines the lean default "listed" tool surface (Claude Code enginePlacement="listed" parity).
// Keeping the active tool surface compact (~12 core tools) prevents schema token bloat and tool-selection confusion on Flash models.
var coreListedToolNames = map[string]bool{
	"read_file":        true,
	"write_file":       true,
	"edit_file":        true,
	"list_dir":         true,
	"grep_search":      true,
	"find_by_name":     true,
	"run_command":      true,
	"git_status":       true,
	"git_diff":         true,
	"todo_write":       true,
	"invoke_subagent":  true,
	"tool_search":      true,
	"render_ui_widget": true,
}

// ListedToolDefinitions returns the lean, deterministically ordered active tool definitions for a turn,
// dynamically including deferred tools only when relevant to turnMode, prompt keywords, attached images, or explicitly unlocked via tool_search.
func ListedToolDefinitions(turnMode string, prompt string, hasImages bool, unlocked map[string]bool) []map[string]any {
	allDefs := CoreToolDefinitions()
	lowerPrompt := strings.ToLower(prompt)
	modeLower := strings.ToLower(strings.TrimSpace(turnMode))

	if modeLower == "chat" {
		chatAllow := map[string]bool{
			"web_search":       true,
			"read_url":         true,
			"browser_use":      true,
			"view_image":       true,
			"memory_save":      true,
			"memory_recall":    true,
			"render_ui_widget": true,
		}
		listed := make([]map[string]any, 0, len(chatAllow))
		for _, d := range allDefs {
			name, _ := d["name"].(string)
			if chatAllow[name] {
				listed = append(listed, d)
			}
		}
		sortToolDefinitionsByName(listed)
		return listed
	}

	allow := make(map[string]bool, len(coreListedToolNames)+8)
	for k, v := range coreListedToolNames {
		allow[k] = v
	}
	for k, v := range unlocked {
		if v {
			allow[k] = true
		}
	}

	if modeLower == "plan" || modeLower == "coding" || modeLower == "autonomous" || modeLower == "" {
		allow["propose_plan"] = true
		allow["ask_question"] = true
		allow["browser_use"] = true
	}
	if modeLower == "duel" || strings.Contains(lowerPrompt, "security") || strings.Contains(lowerPrompt, "vulnerab") ||
		strings.Contains(lowerPrompt, "pentest") || strings.Contains(lowerPrompt, "exploit") || strings.Contains(lowerPrompt, "fuzz") ||
		strings.Contains(lowerPrompt, "taint") || strings.Contains(lowerPrompt, "owasp") {
		allow["sec_attack_surface"] = true
		allow["sec_taint_scan"] = true
		allow["sec_smart_fuzz"] = true
		allow["sec_supply_chain_audit"] = true
		allow["run_security_duel"] = true
	}
	if hasImages || strings.Contains(lowerPrompt, ".png") || strings.Contains(lowerPrompt, ".jpg") ||
		strings.Contains(lowerPrompt, ".jpeg") || strings.Contains(lowerPrompt, ".webp") ||
		strings.Contains(lowerPrompt, "screenshot") || strings.Contains(lowerPrompt, "image") ||
		strings.Contains(lowerPrompt, "visual") {
		allow["view_image"] = true
		allow["visual_qa_screenshot"] = true
	}
	if strings.Contains(lowerPrompt, "http://") || strings.Contains(lowerPrompt, "https://") ||
		strings.Contains(lowerPrompt, "browser") || strings.Contains(lowerPrompt, "web search") ||
		strings.Contains(lowerPrompt, "search the web") || strings.Contains(lowerPrompt, "website") {
		allow["web_search"] = true
		allow["read_url"] = true
		allow["browser_use"] = true
	}
	if strings.Contains(lowerPrompt, "background") || strings.Contains(lowerPrompt, "daemon") || strings.Contains(lowerPrompt, "async task") {
		allow["start_task"] = true
		allow["poll_task"] = true
		allow["cancel_task"] = true
	}
	if strings.Contains(lowerPrompt, "memory") || strings.Contains(lowerPrompt, "remember") || strings.Contains(lowerPrompt, "recall") {
		allow["memory_save"] = true
		allow["memory_recall"] = true
		allow["memory_delete"] = true
	}
	if strings.Contains(lowerPrompt, "mcp") || strings.Contains(lowerPrompt, "provider") ||
		strings.Contains(lowerPrompt, "skill") || strings.Contains(lowerPrompt, "unjess") ||
		strings.Contains(lowerPrompt, "synthesize") || strings.Contains(lowerPrompt, "custom tool") {
		allow["manage_unjess"] = true
		allow["mcp_status"] = true
		allow["mcp_search"] = true
		allow["mcp_call"] = true
		allow["synthesize_tool"] = true
	}
	if strings.Contains(lowerPrompt, "ast_") || strings.Contains(lowerPrompt, "callers") || strings.Contains(lowerPrompt, "speculative") {
		allow["ast_outline"] = true
		allow["ast_find_callers"] = true
		allow["ast_edit_symbol"] = true
		allow["ast_rename_symbol"] = true
		allow["speculative_execute"] = true
	}

	customs := customToolNameSet()
	listed := make([]map[string]any, 0, len(allow))
	for _, d := range allDefs {
		name, _ := d["name"].(string)
		if allow[name] || customs[name] {
			listed = append(listed, d)
		}
	}
	sortToolDefinitionsByName(listed)
	return listed
}

// SubagentToolDefinitions returns deterministically ordered JSON Schema definitions for tools available to subagents (excluding invoke_subagent, ask_question, propose_plan, speculative_execute).
func SubagentToolDefinitions() []map[string]any {
	defs := CoreToolDefinitions()
	subDefs := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		if name != "invoke_subagent" && name != "ask_question" && name != "propose_plan" && name != "speculative_execute" {
			subDefs = append(subDefs, d)
		}
	}
	sortToolDefinitionsByName(subDefs)
	return subDefs
}

// ReadOnlySubagentToolDefinitions returns deterministically ordered JSON Schema definitions for tools available to read-only research subagents
// (filtering out write/execution tools, mcp_call, and synthesized tools).
func ReadOnlySubagentToolDefinitions() []map[string]any {
	defs := CoreToolDefinitions()
	customs := customToolNameSet()
	subDefs := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		if name != "invoke_subagent" && name != "ask_question" && name != "propose_plan" &&
			name != "write_file" && name != "edit_file" && name != "run_command" &&
			name != "ast_edit_symbol" && name != "ast_rename_symbol" && name != "synthesize_tool" &&
			name != "debug_trace" && name != "sec_smart_fuzz" && name != "run_security_duel" &&
			name != "speculative_execute" && name != "browser_use" && name != "manage_unjess" &&
			name != "mcp_call" && !customs[name] {
			subDefs = append(subDefs, d)
		}
	}
	sortToolDefinitionsByName(subDefs)
	return subDefs
}

func isCustomToolName(name string) bool {
	return customToolNameSet()[name]
}
