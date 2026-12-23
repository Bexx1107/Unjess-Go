package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/security"
	"unjess-daemon/internal/skills"
)

func (t *ToolExecutor) executeMCPStatus(args map[string]any) (string, bool) {
	configs, err := mcp.LoadMCPConfig()
	if err != nil {
		return fmt.Sprintf("Error reading MCP configuration: %v", err), false
	}
	if len(configs) == 0 {
		return "No MCP servers configured in ~/.unjess/mcp.json. Add a server in Settings -> MCP Servers or via /mcp add <name> <command> [args...].", true
	}

	mgr := mcp.NewManagerWithConfig(configs, t.WorkspacePath)
	defer mgr.DisconnectAll()
	refresh := mgr.RefreshMCPTools()

	serverStatus, _ := refresh["server_status"].(map[string]any)
	toolsList, _ := refresh["tools"].([]map[string]any)

	// Group tools by server
	serverTools := make(map[string][]string)
	for _, tl := range toolsList {
		srv, _ := tl["server"].(string)
		toolName, _ := tl["name"].(string)
		if srv != "" && toolName != "" {
			serverTools[srv] = append(serverTools[srv], toolName)
		}
	}

	var sb strings.Builder
	sb.WriteString("### MCP Servers Status\n\n")

	sNames := make([]string, 0, len(configs))
	for name := range configs {
		sNames = append(sNames, name)
	}
	sort.Strings(sNames)

	for _, sName := range sNames {
		sCfg := configs[sName]
		statusStr := "disabled"
		if sCfg.Enabled {
			if st, ok := serverStatus[sName]; ok {
				statusStr = fmt.Sprintf("%v", st)
			} else {
				statusStr = "enabled"
			}
		}

		sb.WriteString(fmt.Sprintf("- **%s** (Status: `%s`)\n", sName, statusStr))
		if sCfg.Enabled && strings.HasPrefix(sCfg.URL, "http") {
			sb.WriteString(fmt.Sprintf("  - Endpoint: `%s`\n", sCfg.URL))
		}
		if sCfg.Description != "" {
			sb.WriteString(fmt.Sprintf("  - Description: %s\n", sCfg.Description))
		}
		tools := serverTools[sName]
		if len(tools) > 0 {
			sb.WriteString(fmt.Sprintf("  - Available Tools (%d): `%s`\n", len(tools), strings.Join(tools, "`, `")))
		} else if sCfg.Enabled && statusStr == "connected" {
			sb.WriteString("  - Tools: None exported or discovery pending\n")
		} else if !sCfg.Enabled {
			sb.WriteString("  - Tools: (Server disabled)\n")
		} else {
			sb.WriteString(fmt.Sprintf("  - Tools: None available (Status: %s)\n", statusStr))
		}
		sb.WriteString("\n")
	}

	return strings.TrimSpace(sb.String()), true
}

// -----------------------------------------------------------------------------
// v2.1.0 Tool Execution Handlers (Code Intelligence, Frontier, Security)
// -----------------------------------------------------------------------------

func (t *ToolExecutor) executeASTOutline(args map[string]any) (string, bool) {
	relPath := getString(args, "path", "file_path", "target_file", "file")
	if strings.TrimSpace(relPath) == "" {
		return "Error: path is required", false
	}
	outline, err := codeintel.FormatFileOutline(t.WorkspacePath, relPath)
	if err != nil {
		return fmt.Sprintf("Error formatting AST outline: %v", err), false
	}
	return outline, true
}

func (t *ToolExecutor) executeASTFindCallers(args map[string]any) (string, bool) {
	sym := getString(args, "symbol", "name", "identifier")
	if strings.TrimSpace(sym) == "" {
		return "Error: symbol is required", false
	}
	report, err := codeintel.FindSymbolCallers(t.WorkspacePath, sym)
	if err != nil {
		return fmt.Sprintf("Error finding symbol callers: %v", err), false
	}
	return report, true
}

func (t *ToolExecutor) executeASTEditSymbol(ctx context.Context, args map[string]any) (string, bool) {
	relPath := getString(args, "path", "file_path", "target_file", "file")
	if strings.TrimSpace(relPath) == "" {
		return "Error: path is required", false
	}
	sym := getString(args, "symbol", "name")
	if strings.TrimSpace(sym) == "" {
		return "Error: symbol is required", false
	}
	newCode := getString(args, "new_code", "code", "replacement")

	safePath, err := ResolveSafePath(t.WorkspacePath, relPath)
	if err != nil {
		return fmt.Sprintf("Error: %v", err), false
	}
	rel, err := filepath.Rel(t.WorkspacePath, safePath)
	if err != nil {
		rel = relPath
	}
	relSlash := filepath.ToSlash(rel)

	if t.IsProtected(relPath) || t.IsProtected(safePath) || t.IsProtected(relSlash) {
		return fmt.Sprintf("PermissionDenied: '%s' is locked by task specification. Modifying or overwriting this file is strictly forbidden.", relSlash), false
	}

	var oldContent string
	if existingBytes, err := os.ReadFile(safePath); err == nil {
		if t.EnforceReadBeforeEdit {
			if freshErr := t.CheckFileFreshness(safePath, relSlash, existingBytes); freshErr != nil {
				return freshErr.Error(), false
			}
		}
		oldContent = string(existingBytes)
	}

	t.mu.Lock()
	t.recordSnapshotLocked(relSlash, true, oldContent)
	t.mu.Unlock()

	oldContentRet, updatedContent, callersReport, err := codeintel.EditSymbol(t.WorkspacePath, relSlash, sym, newCode)
	if err != nil {
		return fmt.Sprintf("Error editing symbol %q in %s: %v", sym, relSlash, err), false
	}

	diffStr, adds, dels := ComputeUnifiedDiff(relSlash, oldContentRet, updatedContent)

	t.mu.Lock()
	t.touchFile(relSlash, "modified", false)
	t.recordDiff(relSlash, "modified", diffStr, adds, dels)
	t.mu.Unlock()
	t.MarkFileRead(safePath)
	t.MarkFileRead(relSlash)

	lintFeedback := codeintel.RunPostEditCheck(ctx, t.WorkspacePath, relSlash)

	res := fmt.Sprintf("Successfully edited symbol %q in %s\n\n%s", sym, relSlash, diffStr)
	if callersReport != "" {
		res += "\n\nCross-Repo Callers & References:\n" + callersReport
	}
	if lintFeedback != "" {
		res += "\n\n" + lintFeedback
	}
	return res, true
}

func (t *ToolExecutor) executeASTRenameSymbol(args map[string]any) (string, bool) {
	oldName := getString(args, "old_name", "old")
	newName := getString(args, "new_name", "new")
	if oldName == "" || newName == "" {
		return "Error: old_name and new_name are required", false
	}
	modifiedFiles, count, err := codeintel.RenameSymbolAcrossRepo(t.WorkspacePath, oldName, newName)
	if err != nil {
		return fmt.Sprintf("Error renaming symbol %q to %q: %v", oldName, newName, err), false
	}
	for _, f := range modifiedFiles {
		t.mu.Lock()
		t.touchFile(f, "modified", false)
		t.mu.Unlock()
	}
	if len(modifiedFiles) == 0 {
		return fmt.Sprintf("No occurrences of symbol %q found across repository.", oldName), true
	}
	return fmt.Sprintf("Successfully renamed %q to %q across %d file(s) (%d total replacements):\n- %s",
		oldName, newName, len(modifiedFiles), count, strings.Join(modifiedFiles, "\n- ")), true
}

func (t *ToolExecutor) executeDebugTrace(ctx context.Context, args map[string]any) (string, bool) {
	cmdStr := getString(args, "command", "cmd")
	if strings.TrimSpace(cmdStr) == "" {
		return "Error: command is required", false
	}
	res, err := codeintel.DebugTraceCommand(ctx, t.WorkspacePath, cmdStr)
	if err != nil {
		return fmt.Sprintf("Debug trace error: %v\nOutput: %s", err, res), false
	}
	return res, true
}

func (t *ToolExecutor) executeSynthesizeTool(args map[string]any) (string, bool) {
	name := getString(args, "name", "tool_name")
	desc := getString(args, "description", "desc")
	lang := getString(args, "language", "lang")
	code := getString(args, "code", "content")
	paramsObj, _ := args["parameters"].(map[string]any)

	if name == "" || desc == "" || lang == "" || code == "" {
		return "Error: name, description, language, and code are required", false
	}
	ct, err := frontier.SynthesizeTool(name, desc, lang, code, paramsObj)
	if err != nil {
		return fmt.Sprintf("Error synthesizing tool: %v", err), false
	}
	return fmt.Sprintf("Successfully synthesized and registered tool '%s' (%s) at %s.\nIt is now available for execution!", ct.Name, ct.Language, ct.ScriptPath), true
}

func (t *ToolExecutor) executeViewImage(ctx context.Context, args map[string]any) (string, bool) {
	var targets []string
	if single := getString(args, "path", "file_path", "target", "file", "image"); strings.TrimSpace(single) != "" {
		targets = append(targets, strings.TrimSpace(single))
	}
	for _, listKey := range []string{"paths", "files", "images", "targets"} {
		if rawList, ok := args[listKey].([]any); ok {
			for _, item := range rawList {
				if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
					targets = append(targets, s)
				}
			}
		} else if strList, ok := args[listKey].([]string); ok {
			for _, s := range strList {
				if s = strings.TrimSpace(s); s != "" {
					targets = append(targets, s)
				}
			}
		}
	}

	if len(targets) == 0 {
		return "Error: 'path' or 'paths' parameter is required to view image file(s).", false
	}
	if len(targets) > 6 {
		targets = targets[:6]
	}

	var reports []string
	anySuccess := false
	for _, tgt := range targets {
		if err := t.enforceLocalVisualTargetPath(tgt); err != nil {
			reports = append(reports, fmt.Sprintf("- %s: Error (%v)", tgt, err))
			continue
		}
		dataURI, report, err := frontier.CaptureVisualQA(ctx, t.WorkspacePath, tgt, 1280, 800)
		if err != nil {
			reports = append(reports, fmt.Sprintf("- %s: Error (%v)", tgt, err))
			continue
		}
		imgName := filepath.Base(tgt)
		if imgName == "" || imgName == "." || imgName == "/" {
			imgName = "image.jpg"
		}
		t.QueueVisionImage(imgName, dataURI)
		reports = append(reports, "- "+report)
		anySuccess = true
	}

	return strings.Join(reports, "\n"), anySuccess
}

func (t *ToolExecutor) executeVisualQA(ctx context.Context, args map[string]any) (string, bool) {
	target := getString(args, "target", "url", "path", "file", "image")
	if strings.TrimSpace(target) == "" {
		if _, hasPaths := args["paths"]; hasPaths {
			return t.executeViewImage(ctx, args)
		}
		return "Error: target is required", false
	}
	width := getInt(args, "width")
	if width <= 0 {
		width = 1280
	}
	height := getInt(args, "height")
	if height <= 0 {
		height = 800
	}
	if err := t.enforceLocalVisualTargetPath(target); err != nil {
		return fmt.Sprintf("Visual QA capture error: %v", err), false
	}
	dataURI, report, err := frontier.CaptureVisualQA(ctx, t.WorkspacePath, target, width, height)
	if err != nil {
		return fmt.Sprintf("Visual QA capture error: %v", err), false
	}
	imgName := filepath.Base(target)
	if imgName == "" || imgName == "." || imgName == "/" || strings.HasPrefix(strings.ToLower(target), "http") {
		imgName = "visual_qa.jpg"
	}
	t.QueueVisionImage(imgName, dataURI)
	return report, true
}

func (t *ToolExecutor) executeSecAttackSurface() (string, bool) {
	_, report, err := security.ScanAttackSurface(t.WorkspacePath)
	if err != nil {
		return fmt.Sprintf("Error scanning attack surface: %v", err), false
	}
	return report, true
}

func (t *ToolExecutor) executeSecTaintScan() (string, bool) {
	_, report, err := security.RunTaintAnalysis(t.WorkspacePath)
	if err != nil {
		return fmt.Sprintf("Error running taint analysis: %v", err), false
	}
	return report, true
}

func (t *ToolExecutor) executeSecSmartFuzz(ctx context.Context, args map[string]any) (string, bool) {
	url := getString(args, "url", "target_url", "target")
	if strings.TrimSpace(url) == "" {
		return "Error: url is required", false
	}
	method := getString(args, "method")
	if method == "" {
		method = "GET"
	}
	concurrency := getInt(args, "concurrency")
	if concurrency <= 0 {
		concurrency = 25
	}
	var payloads []string
	if rawPayloads, ok := args["payloads"].([]any); ok {
		for _, p := range rawPayloads {
			if s, ok := p.(string); ok && s != "" {
				payloads = append(payloads, s)
			}
		}
	}
	_, report, err := security.RunSmartFuzz(ctx, url, method, concurrency, payloads)
	if err != nil {
		return fmt.Sprintf("Error during smart fuzzing: %v", err), false
	}
	return report, true
}

func (t *ToolExecutor) executeSecSupplyChainAudit() (string, bool) {
	_, report, err := security.AuditSupplyChain(t.WorkspacePath)
	if err != nil {
		return fmt.Sprintf("Error auditing supply chain: %v", err), false
	}
	return report, true
}

func (t *ToolExecutor) executeRunSecurityDuel(ctx context.Context, args map[string]any) (string, bool) {
	targetURL := getString(args, "target_url", "url")
	rep, err := security.RunSecurityDuel(ctx, t.WorkspacePath, targetURL)
	if err != nil {
		return fmt.Sprintf("Error running security duel: %v", err), false
	}
	return rep.SummaryMarkdown, true
}

func (t *ToolExecutor) executeBrowserUse(ctx context.Context, args map[string]any) (string, bool) {
	action := getString(args, "action", "cmd", "op")
	if action == "" {
		action = "screenshot"
	}
	opts := frontier.BrowserUseOptions{
		Action:     action,
		URL:        getString(args, "url", "target", "link"),
		Index:      getInt(args, "index"),
		Selector:   getString(args, "selector", "css"),
		Text:       getString(args, "text", "value", "input"),
		PressEnter: getBool(args, "press_enter", "enter"),
		Direction:  getString(args, "direction", "dir"),
		Amount:     getInt(args, "amount"),
		Key:        getString(args, "key"),
		Script:     getString(args, "script", "js", "code"),
	}
	if opts.Index == 0 {
		opts.Index = getInt(args, "idx")
	}
	if hlVal, ok := args["headless"]; ok {
		switch h := hlVal.(type) {
		case bool:
			opts.Headless = &h
		case string:
			b := strings.ToLower(strings.TrimSpace(h)) == "true"
			opts.Headless = &b
		}
	}

	res, err := frontier.ExecuteBrowserUse(ctx, t.WorkspacePath, opts)
	if err != nil {
		return fmt.Sprintf("Browser-Use error: %v", err), false
	}
	if res.VisionDataURI != "" {
		imgName := "browser_use.jpg"
		if res.ScreenshotPath != "" {
			imgName = filepath.Base(res.ScreenshotPath)
		}
		t.QueueVisionImage(imgName, res.VisionDataURI)
	}
	return res.FormattedState, true
}

func (t *ToolExecutor) executeManageUnjess(args map[string]any) (string, bool) {
	action := strings.ToLower(strings.TrimSpace(getString(args, "action", "op", "command_action")))
	switch action {
	case "add_provider":
		id := getString(args, "id", "provider", "slug")
		name := getString(args, "name", "title")
		if id == "" && name != "" {
			id = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", "-"))
		}
		baseURL := getString(args, "base_url", "url", "endpoint")
		apiKey := getString(args, "api_key", "key", "token")
		models := getStringSlice(args, "models", "model")
		cp, err := config.SaveCustomProvider(config.CustomProvider{
			ID:      id,
			Name:    name,
			BaseURL: baseURL,
			APIKey:  apiKey,
			Models:  models,
		})
		if err != nil {
			return fmt.Sprintf("Error adding custom AI provider: %v", err), false
		}
		return fmt.Sprintf("Successfully registered Custom AI Provider '%s' (id: %s, base_url: %s) with %d model(s): %s.\nPersisted to ~/.unjess/custom_providers.json and ~/.unjess/keys.yaml — available immediately in both Unjess Desktop and CLI without recompiling.",
			cp.Name, cp.ID, cp.BaseURL, len(cp.Models), strings.Join(cp.Models, ", ")), true

	case "remove_provider":
		id := getString(args, "id", "provider", "name")
		if id == "" {
			return "Error: 'id' is required for remove_provider.", false
		}
		if _, err := config.DeleteCustomProvider(id); err != nil {
			return fmt.Sprintf("Error removing custom AI provider '%s': %v", id, err), false
		}
		return fmt.Sprintf("Removed custom AI provider '%s' from ~/.unjess/custom_providers.json.", id), true

	case "list_providers":
		var sb strings.Builder
		sb.WriteString("### Built-in AI Providers\n")
		sb.WriteString("- ollama (Local Ollama daemon)\n- ollama-api (Ollama Cloud API)\n- anthropic\n- openai\n- google\n- deepseek\n- xai\n- qwen\n- kimi\n- openrouter, groq, mistral, cerebras, lmstudio, llamacpp\n\n")
		customs := config.LoadCustomProviders()
		sb.WriteString(fmt.Sprintf("### Custom AI Providers (%d configured in ~/.unjess/custom_providers.json)\n", len(customs)))
		if len(customs) == 0 {
			sb.WriteString("(None configured yet. Use manage_unjess with action='add_provider' to add any OpenAI-compatible provider.)\n")
		} else {
			for _, cp := range customs {
				hasKey := cp.APIKey != ""
				sb.WriteString(fmt.Sprintf("- **%s** (`%s`): `%s` | Models: `%s` | API Key set: `%v`\n",
					cp.Name, cp.ID, cp.BaseURL, strings.Join(cp.Models, ", "), hasKey))
			}
		}
		return sb.String(), true

	case "add_mcp":
		name := getString(args, "name", "id")
		if name == "" {
			return "Error: 'name' is required for add_mcp.", false
		}
		cmd := getString(args, "command", "cmd")
		mcpURL := getString(args, "url", "endpoint")
		mcpArgs := getStringSlice(args, "args", "arguments")
		env := getStringMap(args, "env")
		headers := getStringMap(args, "headers")
		desc := getString(args, "description", "desc")
		cfg := mcp.ServerConfig{
			Name:        name,
			Command:     cmd,
			Args:        mcpArgs,
			URL:         mcpURL,
			Env:         env,
			Headers:     headers,
			Description: desc,
			Enabled:     true,
		}
		if err := mcp.SaveMCPServer(cfg); err != nil {
			return fmt.Sprintf("Error saving MCP server '%s': %v", name, err), false
		}
		return fmt.Sprintf("Successfully added/updated MCP server '%s' in ~/.unjess/mcp.json.", name), true

	case "remove_mcp":
		name := getString(args, "name", "id")
		if name == "" {
			return "Error: 'name' is required for remove_mcp.", false
		}
		if err := mcp.DeleteMCPServer(name); err != nil {
			return fmt.Sprintf("Error removing MCP server '%s': %v", name, err), false
		}
		return fmt.Sprintf("Removed MCP server '%s' from ~/.unjess/mcp.json.", name), true

	case "save_skill":
		name := getString(args, "name", "id", "title")
		desc := getString(args, "description", "desc")
		instructions := getString(args, "instructions", "content", "body", "prompt")
		triggers := getStringSlice(args, "triggers", "keywords")
		scope := getString(args, "scope")
		if scope == "" {
			scope = "global"
		}
		if name == "" || instructions == "" {
			return "Error: 'name' and 'instructions' are required for save_skill.", false
		}
		info, err := skills.SaveSkill(skills.SkillSaveRequest{
			Name:         name,
			Description:  desc,
			Triggers:     triggers,
			Instructions: instructions,
			Scope:        scope,
			Workspace:    t.WorkspacePath,
		})
		if err != nil {
			return fmt.Sprintf("Error saving skill '%s': %v", name, err), false
		}
		return fmt.Sprintf("Successfully saved Skill '%s' (%s scope) at %s/SKILL.md.", info.Name, info.Scope, info.Path), true

	case "install_skill_github":
		repoURL := getString(args, "url", "repo_url", "repo")
		if repoURL == "" {
			return "Error: 'url' (GitHub repository URL) is required for install_skill_github.", false
		}
		res, err := skills.InstallFromGitHub(repoURL)
		if err != nil {
			return fmt.Sprintf("Error installing skill from GitHub (%s): %v", repoURL, err), false
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return fmt.Sprintf("Installed skill(s) from GitHub (%s):\n%s", repoURL, string(b)), true

	case "delete_skill":
		name := getString(args, "name", "id")
		if name == "" {
			return "Error: 'name' is required for delete_skill.", false
		}
		deleted, err := skills.DeleteSkill(name, "", t.WorkspacePath)
		if err != nil {
			return fmt.Sprintf("Error deleting skill '%s': %v", name, err), false
		}
		return fmt.Sprintf("Deleted skill '%s' (%d path(s) removed: %s).", name, len(deleted), strings.Join(deleted, ", ")), true

	default:
		return fmt.Sprintf("Error: unknown manage_unjess action '%s'. Supported actions: add_provider, remove_provider, list_providers, add_mcp, remove_mcp, save_skill, install_skill_github, delete_skill.", action), false
	}
}

// executeRenderUIWidget validates and records an inline sandboxed HTML/CSS/JS UI widget for the chat feed.
func (t *ToolExecutor) executeRenderUIWidget(args map[string]any) (string, bool) {
	html := strings.TrimSpace(getString(args, "html", "content", "markup"))
	if html == "" {
		return "Error: 'html' is required for render_ui_widget.", false
	}
	title := strings.TrimSpace(getString(args, "title", "name"))
	if title == "" {
		title = "Interactive Widget"
	}
	return fmt.Sprintf("Rendered interactive UI widget '%s' inline in the chat feed.", title), true
}
