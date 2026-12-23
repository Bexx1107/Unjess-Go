package tools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// toolAliasMap maps common tool names from DeepSeek/OpenAI/Claude training corpora to Unjess canonical tool names.
var toolAliasMap = map[string]string{
	"bash":                        "run_command",
	"shell":                       "run_command",
	"sh":                          "run_command",
	"powershell":                  "run_command",
	"terminal":                    "run_command",
	"exec":                        "run_command",
	"execute":                     "run_command",
	"execute_command":             "run_command",
	"cmd":                         "run_command",
	"run_bash":                    "run_command",
	"read":                        "read_file",
	"file_read":                   "read_file",
	"view":                        "read_file",
	"cat":                         "read_file",
	"open_file":                   "read_file",
	"write":                       "write_file",
	"file_write":                  "write_file",
	"create_file":                 "write_file",
	"save_file":                   "write_file",
	"edit":                        "edit_file",
	"file_edit":                   "edit_file",
	"str_replace":                 "edit_file",
	"str_replace_based_edit_tool": "edit_file",
	"replace_in_file":             "edit_file",
	"patch_file":                  "edit_file",
	"multiedit":                   "edit_file",
	"multi_edit":                  "edit_file",
	"grep":                        "grep_search",
	"search":                      "grep_search",
	"ripgrep":                     "grep_search",
	"rg":                          "grep_search",
	"code_search":                 "grep_search",
	"glob":                        "find_by_name",
	"find":                        "find_by_name",
	"find_files":                  "find_by_name",
	"file_search":                 "find_by_name",
	"ls":                          "list_dir",
	"dir":                         "list_dir",
	"list_files":                  "list_dir",
	"list_directory":              "list_dir",
	"todowrite":                   "todo_write",
	"todo_read":                   "todo_write",
	"todos":                       "todo_write",
	"task_list":                   "todo_write",
	"task":                        "invoke_subagent",
	"agent":                       "invoke_subagent",
	"subagent":                    "invoke_subagent",
	"spawn_subagent":              "invoke_subagent",
	"toolsearch":                  "tool_search",
}

var (
	doubleEscapedUnicodeRe = regexp.MustCompile(`\\u([0-9a-fA-F]{4})`)
	windowsPathGuardRe     = regexp.MustCompile(`(?:^|[^A-Za-z])[A-Za-z]:[\\/]|(?:^|[\s"'=])\\\\[^\s\\/]+[\\/]`)
)

// codeBearingTools lists tools whose string arguments commonly contain intentional
// \uXXXX escape sequences (source code, regexes, shell commands, test fixtures, HTML/JS).
var codeBearingTools = map[string]bool{
	"write_file":        true,
	"edit_file":         true,
	"run_command":       true,
	"start_task":        true,
	"grep_search":       true,
	"ast_edit_symbol":   true,
	"ast_rename_symbol": true,
	"synthesize_tool":   true,
	"debug_trace":       true,
	"browser_use":       true,
	"render_ui_widget":  true,
	"mcp_call":          true,
}

var codeBearingArgKeys = map[string]bool{
	"content":      true,
	"code":         true,
	"new_code":     true,
	"file_text":    true,
	"old_string":   true,
	"old_str":      true,
	"oldText":      true,
	"old_text":     true,
	"new_string":   true,
	"new_str":      true,
	"newText":      true,
	"new_text":     true,
	"target":       true,
	"replacement":  true,
	"old_content":  true,
	"new_content":  true,
	"search":       true,
	"find":         true,
	"replace":      true,
	"command":      true,
	"cmd":          true,
	"pattern":      true,
	"query":        true,
	"script":       true,
	"html":         true,
	"edits":        true,
	"instructions": true,
	"arguments":    true,
}

// repairDoubleEscapedUnicode converts accidental "\\uXXXX" non-ASCII prose sequences
// emitted by legacy/flash models into Unicode runes, while NEVER corrupting valid ASCII
// escape literals (\u0000-\u009F), surrogates, Windows paths, or quoted/regex literals (\\uXXXX).
func repairDoubleEscapedUnicode(s string) string {
	return repairDoubleEscapedUnicodeSafe(s)
}

func repairDoubleEscapedUnicodeSafe(s string) string {
	if !strings.Contains(s, `\u`) || windowsPathGuardRe.MatchString(s) {
		return s
	}
	locs := doubleEscapedUnicodeRe.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	last := 0
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		hexStr := s[loc[2]:loc[3]]
		// Count consecutive preceding backslashes; even count (0, 2, ...) means an unescaped `\uXXXX`
		// sequence, whereas odd count (e.g. `\\u010d`) is an already-escaped literal backslash + uXXXX.
		bs := 0
		for i := start - 1; i >= 0 && s[i] == '\\'; i-- {
			bs++
		}
		sb.WriteString(s[last:start])
		if bs%2 == 1 {
			sb.WriteString(s[start:end])
			last = end
			continue
		}
		if code, err := strconv.ParseInt(hexStr, 16, 32); err == nil && code > 0x9F && !(code >= 0xD800 && code <= 0xDFFF) {
			sb.WriteRune(rune(code))
		} else {
			sb.WriteString(s[start:end])
		}
		last = end
	}
	sb.WriteString(s[last:])
	return sb.String()
}

func shouldRepairUnicodeArg(canonicalTool, argKey string) bool {
	if codeBearingTools[canonicalTool] || codeBearingArgKeys[argKey] {
		return false
	}
	return true
}

// RepairAndParseMalformedJSON attempts to repair common LLM JSON syntax errors (code fences, trailing commas, unescaped newlines, truncated closing braces).
func RepairAndParseMalformedJSON(raw string) (map[string]any, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return map[string]any{}, nil
	}
	// Strip markdown fences if present
	if strings.HasPrefix(s, "```") {
		if nl := strings.Index(s, "\n"); nl != -1 {
			s = strings.TrimSpace(s[nl+1:])
		}
		if strings.HasSuffix(s, "```") {
			s = strings.TrimSpace(s[:len(s)-3])
		}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err == nil && out != nil {
		return out, nil
	}

	// Remove trailing commas before } or ]
	trailingCommaRe := regexp.MustCompile(`,\s*([}\]])`)
	repaired := trailingCommaRe.ReplaceAllString(s, "$1")
	if err := json.Unmarshal([]byte(repaired), &out); err == nil && out != nil {
		return out, nil
	}

	// Extract first {...} object if surrounded by extra text
	firstBrace := strings.Index(repaired, "{")
	lastBrace := strings.LastIndex(repaired, "}")
	if firstBrace != -1 && lastBrace > firstBrace {
		sub := repaired[firstBrace : lastBrace+1]
		if err := json.Unmarshal([]byte(sub), &out); err == nil && out != nil {
			return out, nil
		}
	}

	// If truncated at the end, try closing quotes/braces
	if firstBrace != -1 && lastBrace < firstBrace {
		candidate := repaired[firstBrace:] + `"}`
		if err := json.Unmarshal([]byte(candidate), &out); err == nil && out != nil {
			return out, nil
		}
	}

	return nil, fmt.Errorf("malformed JSON arguments: %s", truncatePreview(raw, 240))
}

// NormalizeToolCall normalizes tool name aliases, repairs malformed _raw JSON arguments, and coerces parameter aliases.
func NormalizeToolCall(name string, args map[string]any) (string, map[string]any, error) {
	return NormalizeToolCallWithOptions(name, args, true)
}

// NormalizeToolCallWithOptions normalizes a tool call and optionally repairs double-escaped non-ASCII unicode
// on non-code arguments (never modifying code/regex/command/pattern/edit payloads).
func NormalizeToolCallWithOptions(name string, args map[string]any, repairUnicode bool) (string, map[string]any, error) {
	cleanName := strings.TrimSpace(name)
	lowerName := strings.ToLower(cleanName)
	lowerName = strings.ReplaceAll(lowerName, "-", "_")

	if args == nil {
		args = make(map[string]any)
	} else {
		cloned := make(map[string]any, len(args))
		for k, v := range args {
			cloned[k] = v
		}
		args = cloned
	}

	// Check for unparsed _raw JSON arguments
	if rawVal, hasRaw := args["_raw"]; hasRaw {
		rawStr := fmt.Sprint(rawVal)
		repairedMap, err := RepairAndParseMalformedJSON(rawStr)
		if err != nil {
			return cleanName, args, err
		}
		delete(args, "_raw")
		for k, v := range repairedMap {
			args[k] = v
		}
	}

	// Handle Anthropic/OpenHands str_replace_editor command multiplexer
	if lowerName == "str_replace_editor" || lowerName == "str_replace_based_edit_tool" {
		cmd := strings.ToLower(strings.TrimSpace(getString(args, "command")))
		switch cmd {
		case "view":
			cleanName = "read_file"
			if vr, ok := args["view_range"].([]any); ok && len(vr) >= 2 {
				args["start_line"] = vr[0]
				args["end_line"] = vr[1]
			}
		case "create":
			cleanName = "write_file"
			if ft := getString(args, "file_text"); ft != "" && getString(args, "content") == "" {
				args["content"] = ft
			}
		default:
			cleanName = "edit_file"
		}
	} else if mapped, exists := toolAliasMap[lowerName]; exists {
		cleanName = mapped
	}

	// Only repair double-escaped non-ASCII unicode when explicitly allowed and never on code-bearing tools/keys.
	if repairUnicode {
		for k, v := range args {
			if strVal, ok := v.(string); ok && shouldRepairUnicodeArg(cleanName, k) {
				args[k] = repairDoubleEscapedUnicodeSafe(strVal)
			}
		}
	}

	// Normalize common parameter aliases across tools
	if cleanName == "read_file" || cleanName == "write_file" || cleanName == "edit_file" || cleanName == "list_dir" {
		if getString(args, "path") == "" {
			if v := getString(args, "file_path", "filepath", "filename", "file", "target_file"); v != "" {
				args["path"] = v
			}
		}
	}
	if cleanName == "edit_file" {
		if getString(args, "old_string") == "" {
			if v := getString(args, "old_str", "oldText", "old_text", "search", "find"); v != "" {
				args["old_string"] = v
			}
		}
		if _, hasNew := args["new_string"]; !hasNew {
			for _, k := range []string{"new_str", "newText", "new_text", "replace"} {
				if v, ok := args[k]; ok {
					args["new_string"] = v
					break
				}
			}
		}
		if _, hasRepAll := args["replace_all"]; !hasRepAll {
			if rn, ok := args["replace_name"]; ok {
				args["replace_all"] = rn == true || fmt.Sprint(rn) == "true"
			}
		}
	} else if cleanName == "read_file" {
		// Support Claude Code Read(offset, limit, length) coercion (Zjr @ mod 330 L138506)
		if _, hasStart := args["start_line"]; !hasStart {
			if off, ok := args["offset"]; ok {
				if arr, isArr := off.([]any); isArr && len(arr) == 1 {
					off = arr[0]
				}
				if offInt, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(off))); err == nil && offInt > 0 {
					args["start_line"] = offInt
					if _, hasEnd := args["end_line"]; !hasEnd {
						limVal, hasLim := args["limit"]
						if !hasLim {
							limVal, hasLim = args["length"]
						}
						if hasLim {
							if arr, isArr := limVal.([]any); isArr && len(arr) == 1 {
								limVal = arr[0]
							}
							if limInt, err2 := strconv.Atoi(strings.TrimSpace(fmt.Sprint(limVal))); err2 == nil && limInt > 0 {
								args["end_line"] = offInt + limInt - 1
							}
						}
					}
				}
			}
		}
	} else if cleanName == "write_file" {
		if getString(args, "content") == "" {
			if v := getString(args, "file_text", "text", "body", "contents", "new_text"); v != "" {
				args["content"] = v
			}
		}
	} else if cleanName == "run_command" {
		if getString(args, "command") == "" {
			if v := getString(args, "cmd", "script", "bash_command", "shell_command", "command_line"); v != "" {
				args["command"] = v
			}
		}
		if _, hasTo := args["timeout_seconds"]; !hasTo {
			if tms, ok := args["timeout_ms"]; ok {
				if msInt, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(tms))); err == nil && msInt > 0 {
					args["timeout_seconds"] = (msInt + 999) / 1000
				}
			} else if toVal, ok := args["timeout"]; ok {
				if toInt, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(toVal))); err == nil && toInt > 0 {
					if toInt > 1800 {
						args["timeout_seconds"] = (toInt + 999) / 1000
					} else {
						args["timeout_seconds"] = toInt
					}
				}
			}
		}
	} else if cleanName == "invoke_subagent" {
		if _, hasSubs := args["subagents"]; !hasSubs {
			prompt := getString(args, "prompt", "description", "task")
			if prompt != "" {
				role := getString(args, "role", "subagent_type", "name")
				if role == "" {
					role = "Specialist Subagent"
				}
				args["subagents"] = []map[string]any{
					{
						"role":      role,
						"prompt":    prompt,
						"type_name": getString(args, "type_name", "subagent_type"),
						"model":     "inherit",
					},
				}
			}
		}
	}

	// Coerce stringified booleans and integers
	for _, bk := range []string{"replace_all", "replaceAll", "include_hidden", "case_sensitive", "ask_user", "headless", "keep_open"} {
		if sv, ok := args[bk].(string); ok {
			switch strings.ToLower(strings.TrimSpace(sv)) {
			case "true", "1", "yes":
				args[bk] = true
			case "false", "0", "no":
				args[bk] = false
			}
		}
	}
	for _, ik := range []string{"start_line", "end_line", "StartLine", "EndLine", "offset", "limit", "timeout", "port"} {
		if sv, ok := args[ik].(string); ok {
			if iv, err := strconv.Atoi(strings.TrimSpace(sv)); err == nil {
				args[ik] = iv
			}
		}
	}

	return cleanName, args, nil
}

var (
	xmlToolCallRe     = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)
	gemma4BlockRe     = regexp.MustCompile(`(?s)<\|?tool_call\|?>\s*(.*?)\s*<\|?/?tool_call\|?>`)
	gemma4CallHeadRe  = regexp.MustCompile(`call:([a-zA-Z0-9_.-]+)\{`)
	fencedToolJSONRe  = regexp.MustCompile("(?s)```(?:json|tool_call)?\\s*(\\{\\s*\"(?:name|tool|function)\"\\s*:.*?\\})\\s*```")
	bareToolJSONRe    = regexp.MustCompile(`(?s)(?:^|\bcall\b|\n)\s*(\{\s*"(?:name|tool|function)"\s*:\s*"[^"]+"\s*,\s*"(?:arguments|parameters)"\s*:\s*\{.*?\}\s*\})`)
	imitatedSummaryRe = regexp.MustCompile(`(?m)^[-•*]\s*(web_search|read_url|browser_use|memory_save|memory_recall)\(([^)\n]+)\)\s*(?:->|→)`)
)

// parseGemma4Args converts a Gemma 4 `{key:<|"|>val<|"|>,num:123}` argument body into a map[string]any.
func parseGemma4Args(body string) map[string]any {
	args := make(map[string]any)
	s := strings.TrimSpace(body)
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == ',') {
			i++
		}
		if i >= n {
			break
		}
		// Parse key (optionally quoted or <|"|>quoted<|"|>)
		var key string
		if strings.HasPrefix(s[i:], `<|"|>`) {
			i += 5
			end := strings.Index(s[i:], `<|"|>`)
			if end == -1 {
				break
			}
			key = s[i : i+end]
			i += end + 5
		} else if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			i++
			start := i
			for i < n && s[i] != q {
				if s[i] == '\\' && i+1 < n {
					i++
				}
				i++
			}
			key = s[start:i]
			if i < n {
				i++
			}
		} else {
			start := i
			for i < n && s[i] != ':' && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
				i++
			}
			key = strings.TrimSpace(s[start:i])
		}
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= n || s[i] != ':' {
			break
		}
		i++ // skip ':'
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		// Parse value
		if strings.HasPrefix(s[i:], `<|"|>`) {
			i += 5
			end := strings.Index(s[i:], `<|"|>`)
			if end == -1 {
				args[key] = s[i:]
				break
			}
			args[key] = s[i : i+end]
			i += end + 5
		} else if s[i] == '"' {
			start := i
			i++
			for i < n && s[i] != '"' {
				if s[i] == '\\' && i+1 < n {
					i++
				}
				i++
			}
			if i < n {
				i++
			}
			var unq string
			if err := json.Unmarshal([]byte(s[start:i]), &unq); err == nil {
				args[key] = unq
			} else {
				args[key] = strings.Trim(s[start:i], `"`)
			}
		} else if s[i] == '[' || s[i] == '{' {
			openCh := s[i]
			closeCh := byte(']')
			if openCh == '{' {
				closeCh = '}'
			}
			depth := 0
			start := i
			for i < n {
				if strings.HasPrefix(s[i:], `<|"|>`) {
					i += 5
					end := strings.Index(s[i:], `<|"|>`)
					if end == -1 {
						i = n
						break
					}
					i += end + 5
					continue
				}
				if s[i] == '"' {
					i++
					for i < n && s[i] != '"' {
						if s[i] == '\\' && i+1 < n {
							i++
						}
						i++
					}
					if i < n {
						i++
					}
					continue
				}
				if s[i] == openCh {
					depth++
				} else if s[i] == closeCh {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
				i++
			}
			rawSub := strings.ReplaceAll(s[start:i], `<|"|>`, `"`)
			var subVal any
			if err := json.Unmarshal([]byte(rawSub), &subVal); err == nil {
				args[key] = subVal
			} else if openCh == '{' {
				args[key] = parseGemma4Args(s[start+1 : i-1])
			} else {
				args[key] = rawSub
			}
		} else {
			start := i
			for i < n && s[i] != ',' && s[i] != '}' {
				i++
			}
			valStr := strings.TrimSpace(s[start:i])
			if valStr == "true" {
				args[key] = true
			} else if valStr == "false" {
				args[key] = false
			} else if iv, err := strconv.Atoi(valStr); err == nil {
				args[key] = iv
			} else if fv, err := strconv.ParseFloat(valStr, 64); err == nil {
				args[key] = fv
			} else {
				args[key] = valStr
			}
		}
	}
	return args
}

// extractGemma4ToolCalls extracts one or more `call:NAME{...}` invocations from Gemma 4 `<|tool_call>...<tool_call|>` text.
func extractGemma4ToolCalls(text string) []ExtractedToolCall {
	if !strings.Contains(text, "call:") {
		return nil
	}
	var results []ExtractedToolCall
	var blocks []string
	for _, m := range gemma4BlockRe.FindAllStringSubmatch(text, -1) {
		if len(m) > 1 {
			blocks = append(blocks, m[1])
		}
	}
	if len(blocks) == 0 {
		if idx := strings.Index(text, "<|tool_call"); idx != -1 {
			blocks = append(blocks, text[idx:])
		} else if idx := strings.Index(text, "<tool_call"); idx != -1 {
			blocks = append(blocks, text[idx:])
		} else if gemma4CallHeadRe.MatchString(text) {
			blocks = append(blocks, text)
		}
	}
	for _, b := range blocks {
		locs := gemma4CallHeadRe.FindAllStringSubmatchIndex(b, -1)
		for _, loc := range locs {
			tName := b[loc[2]:loc[3]]
			braceStart := loc[1] - 1 // points at '{'
			depth := 0
			i := braceStart
			n := len(b)
			for i < n {
				if strings.HasPrefix(b[i:], `<|"|>`) {
					i += 5
					end := strings.Index(b[i:], `<|"|>`)
					if end == -1 {
						i = n
						break
					}
					i += end + 5
					continue
				}
				if b[i] == '"' {
					i++
					for i < n && b[i] != '"' {
						if b[i] == '\\' && i+1 < n {
							i++
						}
						i++
					}
					if i < n {
						i++
					}
					continue
				}
				if b[i] == '{' {
					depth++
				} else if b[i] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
				i++
			}
			endIdx := i
			if endIdx > n {
				endIdx = n
			}
			inner := ""
			if endIdx > braceStart+1 {
				inner = b[braceStart+1 : endIdx]
			}
			rawArgs := parseGemma4Args(inner)
			normName, normArgs, normErr := NormalizeToolCall(tName, rawArgs)
			if normErr == nil && normName != "" {
				results = append(results, ExtractedToolCall{
					Name:      normName,
					Arguments: normArgs,
				})
			}
		}
	}
	return results
}

// ExtractedToolCall represents a tool call recovered from assistant text output.
type ExtractedToolCall struct {
	Name      string
	Arguments map[string]any
}

// ShouldExtractToolCallsFromText reports whether fallback text-based tool-call scraping should run
// for the given model. Frontier models with native tool calling should NOT scrape prose/fenced JSON,
// which can accidentally execute quoted <tool_call> examples.
func ShouldExtractToolCallsFromText(modelID string, supportsNativeTools bool) bool {
	if !supportsNativeTools {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(modelID))
	if lower == "" {
		return true
	}
	for _, prefix := range []string{
		"claude-", "claude/", "anthropic/",
		"gpt-4", "gpt-5", "gpt-6", "o1", "o3", "o4", "openai/",
		"gemini-", "google/",
		"deepseek-", "deepseek/",
		"grok-", "xai/",
	} {
		if strings.HasPrefix(lower, prefix) || strings.Contains(lower, "/"+prefix) {
			return false
		}
	}
	return true
}

// ExtractToolCallsFromTextForModel skips fallback text tool-call extraction on native tool-calling
// frontier models so quoted <tool_call> tags or JSON blocks in explanations are never executed.
func ExtractToolCallsFromTextForModel(text string, modelID string, supportsNativeTools bool) []ExtractedToolCall {
	if !ShouldExtractToolCallsFromText(modelID, supportsNativeTools) {
		return nil
	}
	return ExtractToolCallsFromText(text)
}

// ExtractToolCallsFromText recovers structured tool calls when a flash/local model emits them inside XML tags, `call\n{...}`, or JSON blocks instead of native tool_calls.
func ExtractToolCallsFromText(text string) []ExtractedToolCall {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	var calls []ExtractedToolCall
	if gemmaCalls := extractGemma4ToolCalls(trimmed); len(gemmaCalls) > 0 {
		return gemmaCalls
	}
	var rawBlocks []string

	for _, m := range xmlToolCallRe.FindAllStringSubmatch(trimmed, -1) {
		if len(m) > 1 {
			rawBlocks = append(rawBlocks, m[1])
		}
	}
	if len(rawBlocks) == 0 {
		for _, m := range fencedToolJSONRe.FindAllStringSubmatch(trimmed, -1) {
			if len(m) > 1 {
				rawBlocks = append(rawBlocks, m[1])
			}
		}
	}
	if len(rawBlocks) == 0 {
		for _, m := range bareToolJSONRe.FindAllStringSubmatch(trimmed, -1) {
			if len(m) > 1 {
				rawBlocks = append(rawBlocks, m[1])
			}
		}
	}
	if len(rawBlocks) == 0 {
		for _, m := range imitatedSummaryRe.FindAllStringSubmatch(trimmed, -1) {
			if len(m) >= 3 {
				tName := strings.TrimSpace(m[1])
				argVal := strings.Trim(strings.TrimSpace(m[2]), `"'`)
				if argVal != "" {
					switch tName {
					case "read_url":
						calls = append(calls, ExtractedToolCall{Name: "read_url", Arguments: map[string]any{"url": argVal}})
					case "web_search":
						calls = append(calls, ExtractedToolCall{Name: "web_search", Arguments: map[string]any{"query": argVal}})
					case "memory_recall":
						calls = append(calls, ExtractedToolCall{Name: "memory_recall", Arguments: map[string]any{"query": argVal}})
					}
				}
			}
		}
	}

	for _, block := range rawBlocks {
		parsed, err := RepairAndParseMalformedJSON(block)
		if err != nil || parsed == nil {
			continue
		}
		tName := getString(parsed, "name", "tool", "function")
		if tName == "" {
			continue
		}
		var tArgs map[string]any
		if aMap, ok := parsed["arguments"].(map[string]any); ok {
			tArgs = aMap
		} else if aMap, ok := parsed["parameters"].(map[string]any); ok {
			tArgs = aMap
		} else if aStr, ok := parsed["arguments"].(string); ok {
			tArgs, _ = RepairAndParseMalformedJSON(aStr)
		}
		normName, normArgs, normErr := NormalizeToolCall(tName, tArgs)
		if normErr == nil && normName != "" {
			calls = append(calls, ExtractedToolCall{
				Name:      normName,
				Arguments: normArgs,
			})
		}
	}
	return calls
}
