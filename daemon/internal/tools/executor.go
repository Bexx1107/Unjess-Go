package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/worktree"
)

var _ = worktree.ScoreCandidate

// ToolDefinition represents an LLM tool schema.
type ToolDefinition struct {
	Type     string                 `json:"type"`
	Name     string                 `json:"name"`
	Function ToolFunctionDefinition `json:"function"`
}

// ToolFunctionDefinition represents function metadata in an LLM tool definition.
type ToolFunctionDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCallRecord tracks a single executed tool call and its outcome.
type ToolCallRecord struct {
	Name        string         `json:"name"`
	Arguments   map[string]any `json:"arguments"`
	Result      string         `json:"result"`
	Status      string         `json:"status"` // "running", "completed", or "error"
	StartedAt   int64          `json:"started_at,omitempty"`
	DurationSec float64        `json:"duration_s,omitempty"`
	startedTime time.Time
}

// FileTouch tracks a file created, modified, or deleted by a tool.
type FileTouch struct {
	Path   string `json:"path"`
	Action string `json:"action"` // "created", "modified", "deleted"
	IsDir  bool   `json:"isDir"`
}

// FileDiff records unified diffs and addition/deletion line counts.
type FileDiff struct {
	Path      string `json:"path"`
	Action    string `json:"action"` // "created", "modified", "deleted"
	Diff      string `json:"diff"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// FileSnapshot tracks the pre-modification state of a file within a turn for clean undo/revert.
type FileSnapshot struct {
	Path          string `json:"path"`
	ExistedBefore bool   `json:"existed_before"`
	BeforeContent string `json:"before_content"`
}

// VisionImageItem represents a loaded or captured image queued for Vision LLM inspection.
type VisionImageItem struct {
	Name    string `json:"name"`
	DataURI string `json:"data_uri"`
}

// TodoItem represents a structured task checklist item managed via todo_write.
type TodoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"` // "pending", "in_progress", "completed"
}

// FileObservation tracks the observed on-disk state of a file when read or written by the agent (dsh-fs-observation-policy parity).
type FileObservation struct {
	ObservedAt      time.Time
	ModTimeUnixNano int64
	Size            int64
	ContentHash     uint64
	ConfirmedAbsent bool
}

// ToolExecutor executes core agent tools safely within a workspace sandbox.
type ToolExecutor struct {
	WorkspacePath          string
	CommandTimeoutSec      int
	ReadOnly               bool
	EnforceReadBeforeEdit  bool
	StrictWorkspaceSandbox bool
	ProtectedPaths         []string
	ToolCalls              []ToolCallRecord
	FilesTouched           []FileTouch
	Diffs                  []FileDiff
	Snapshots              []FileSnapshot `json:"snapshots"`
	ReadFiles              map[string]time.Time
	FileObservations       map[string]FileObservation
	SessionCwd             string
	SessionEnv             map[string]string
	Todos                  []TodoItem
	UnlockedDeferredTools  map[string]bool
	LatestVisualQAImage    string
	PendingVisionImages    []VisionImageItem
	mu                     sync.Mutex
}

// ResetShellSession resets the persistent shell working directory and environment variables (e.g. after a command timeout or abort).
func (t *ToolExecutor) ResetShellSession() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.SessionCwd = t.WorkspacePath
	t.SessionEnv = make(map[string]string)
}

// MarkFileRead records that a file has been read or written in this session (Read-Before-Edit & Version Freshness ledger).
func (t *ToolExecutor) MarkFileRead(relOrAbsPath string) {
	if t == nil || strings.TrimSpace(relOrAbsPath) == "" {
		return
	}
	now := time.Now()
	var obs FileObservation
	obs.ObservedAt = now

	diskPath := relOrAbsPath
	if !filepath.IsAbs(diskPath) && t.WorkspacePath != "" {
		diskPath = filepath.Join(t.WorkspacePath, filepath.FromSlash(relOrAbsPath))
	}
	if info, err := os.Stat(diskPath); err == nil && !info.IsDir() {
		obs.ModTimeUnixNano = info.ModTime().UnixNano()
		obs.Size = info.Size()
		if info.Size() <= 4*1024*1024 {
			if data, errR := os.ReadFile(diskPath); errR == nil {
				obs.ContentHash = hashBytesFNV1a(data)
			}
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ReadFiles == nil {
		t.ReadFiles = make(map[string]time.Time)
	}
	if t.FileObservations == nil {
		t.FileObservations = make(map[string]FileObservation)
	}
	clean := filepath.ToSlash(filepath.Clean(relOrAbsPath))
	t.ReadFiles[clean] = now
	t.ReadFiles[strings.ToLower(clean)] = now
	if diskClean := filepath.ToSlash(filepath.Clean(diskPath)); diskClean != "" {
		t.ReadFiles[diskClean] = now
		t.ReadFiles[strings.ToLower(diskClean)] = now
	}
	if obs.ContentHash != 0 || obs.ModTimeUnixNano != 0 {
		t.FileObservations[clean] = obs
		t.FileObservations[strings.ToLower(clean)] = obs
		if diskClean := filepath.ToSlash(filepath.Clean(diskPath)); diskClean != "" {
			t.FileObservations[diskClean] = obs
			t.FileObservations[strings.ToLower(diskClean)] = obs
		}
	}
	if t.WorkspacePath != "" {
		if rel, err := filepath.Rel(t.WorkspacePath, diskPath); err == nil && !strings.HasPrefix(rel, "..") {
			relSlash := filepath.ToSlash(rel)
			t.ReadFiles[relSlash] = now
			t.ReadFiles[strings.ToLower(relSlash)] = now
			if obs.ContentHash != 0 || obs.ModTimeUnixNano != 0 {
				t.FileObservations[relSlash] = obs
				t.FileObservations[strings.ToLower(relSlash)] = obs
			}
		}
	}
}

// MarkFileAbsent records that read_file observed a file did not exist on disk (Confirmed Absence).
func (t *ToolExecutor) MarkFileAbsent(relOrAbsPath string) {
	if t == nil || strings.TrimSpace(relOrAbsPath) == "" {
		return
	}
	now := time.Now()
	obs := FileObservation{
		ObservedAt:      now,
		ConfirmedAbsent: true,
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ReadFiles == nil {
		t.ReadFiles = make(map[string]time.Time)
	}
	if t.FileObservations == nil {
		t.FileObservations = make(map[string]FileObservation)
	}
	clean := filepath.ToSlash(filepath.Clean(relOrAbsPath))
	t.ReadFiles[clean] = now
	t.ReadFiles[strings.ToLower(clean)] = now
	t.FileObservations[clean] = obs
	t.FileObservations[strings.ToLower(clean)] = obs
	if t.WorkspacePath != "" {
		diskPath := relOrAbsPath
		if !filepath.IsAbs(diskPath) {
			diskPath = filepath.Join(t.WorkspacePath, filepath.FromSlash(relOrAbsPath))
		}
		if rel, err := filepath.Rel(t.WorkspacePath, diskPath); err == nil && !strings.HasPrefix(rel, "..") {
			relSlash := filepath.ToSlash(rel)
			t.ReadFiles[relSlash] = now
			t.ReadFiles[strings.ToLower(relSlash)] = now
			t.FileObservations[relSlash] = obs
			t.FileObservations[strings.ToLower(relSlash)] = obs
		}
	}
}

// CheckFileFreshness verifies that the on-disk file has not been modified externally since the agent's last read or write.
func (t *ToolExecutor) CheckFileFreshness(safePath, displayPath string, currentData []byte) error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.FileObservations) == 0 {
		return nil
	}
	clean := filepath.ToSlash(filepath.Clean(safePath))
	obs, ok := t.FileObservations[clean]
	if !ok {
		obs, ok = t.FileObservations[strings.ToLower(clean)]
	}
	if !ok && displayPath != "" {
		dispClean := filepath.ToSlash(filepath.Clean(displayPath))
		obs, ok = t.FileObservations[dispClean]
		if !ok {
			obs, ok = t.FileObservations[strings.ToLower(dispClean)]
		}
	}
	if !ok {
		return nil
	}
	if obs.ConfirmedAbsent {
		return fmt.Errorf("Error [FS_STALE_VERSION]: File '%s' was previously observed absent by read_file, but now exists on disk (%d bytes). Re-read the file with read_file to inspect its current contents before modifying it.", displayPath, len(currentData))
	}
	if obs.ContentHash == 0 {
		return nil
	}
	currentHash := hashBytesFNV1a(currentData)
	if currentHash != obs.ContentHash {
		return fmt.Errorf("Error [FS_STALE_VERSION]: File '%s' has been modified on disk since you last read or edited it (observed %d bytes -> current %d bytes). Re-read the file with read_file to inspect the latest contents before editing so external changes are not overwritten.", displayPath, obs.Size, len(currentData))
	}
	return nil
}

// HasReadFile checks whether a file has been read or modified in this session.
func (t *ToolExecutor) HasReadFile(relOrAbsPath string) bool {
	if t == nil || strings.TrimSpace(relOrAbsPath) == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	clean := filepath.ToSlash(filepath.Clean(relOrAbsPath))
	if t.ReadFiles != nil {
		if _, ok := t.ReadFiles[clean]; ok {
			return true
		}
		if _, ok := t.ReadFiles[strings.ToLower(clean)]; ok {
			return true
		}
		if !filepath.IsAbs(relOrAbsPath) && t.WorkspacePath != "" {
			absCand := filepath.ToSlash(filepath.Clean(filepath.Join(t.WorkspacePath, filepath.FromSlash(relOrAbsPath))))
			if _, ok := t.ReadFiles[absCand]; ok {
				return true
			}
			if _, ok := t.ReadFiles[strings.ToLower(absCand)]; ok {
				return true
			}
		} else if t.WorkspacePath != "" {
			if rel, err := filepath.Rel(t.WorkspacePath, relOrAbsPath); err == nil && !strings.HasPrefix(rel, "..") {
				relSlash := filepath.ToSlash(filepath.Clean(rel))
				if _, ok := t.ReadFiles[relSlash]; ok {
					return true
				}
				if _, ok := t.ReadFiles[strings.ToLower(relSlash)]; ok {
					return true
				}
			}
		}
	}
	for _, ft := range t.FilesTouched {
		ftClean := filepath.ToSlash(filepath.Clean(ft.Path))
		if ftClean == clean || strings.EqualFold(ftClean, clean) {
			return true
		}
	}
	return false
}

// RevertAllSnapshots restores all modified/created files in the turn back to their pre-turn state.
func (t *ToolExecutor) RevertAllSnapshots() ([]string, error) {
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	snaps := make([]FileSnapshot, len(t.Snapshots))
	copy(snaps, t.Snapshots)
	t.mu.Unlock()

	var reverted []string
	var lastErr error
	for _, snap := range snaps {
		targetPath := snap.Path
		if !filepath.IsAbs(targetPath) {
			targetPath = filepath.Join(t.WorkspacePath, filepath.FromSlash(snap.Path))
		}
		if snap.ExistedBefore {
			if err := writeFileWithRetry(targetPath, []byte(snap.BeforeContent), 0644); err != nil {
				lastErr = err
			} else {
				reverted = append(reverted, snap.Path)
				t.MarkFileRead(targetPath)
				t.MarkFileRead(snap.Path)
			}
		} else {
			if err := os.Remove(targetPath); err != nil && !os.IsNotExist(err) {
				lastErr = err
			} else {
				reverted = append(reverted, snap.Path+" (removed)")
				t.MarkFileAbsent(targetPath)
				t.MarkFileAbsent(snap.Path)
			}
		}
	}
	t.mu.Lock()
	t.FilesTouched = make([]FileTouch, 0)
	t.Diffs = make([]FileDiff, 0)
	t.mu.Unlock()
	return reverted, lastErr
}

// QueueVisionImage thread-safely queues an image dataURI for attachment to the Vision LLM input on the next step.
func (t *ToolExecutor) QueueVisionImage(name, dataURI string) {
	if strings.TrimSpace(dataURI) == "" {
		return
	}
	if strings.TrimSpace(name) == "" {
		name = "visual_qa.jpg"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.LatestVisualQAImage = dataURI
	for _, existing := range t.PendingVisionImages {
		if existing.Name == name && existing.DataURI == dataURI {
			return
		}
	}
	t.PendingVisionImages = append(t.PendingVisionImages, VisionImageItem{
		Name:    name,
		DataURI: dataURI,
	})
}

// DrainVisionImages thread-safely drains and returns all queued Vision images for the current step.
func (t *ToolExecutor) DrainVisionImages() []VisionImageItem {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	items := t.PendingVisionImages
	if len(items) == 0 && t.LatestVisualQAImage != "" {
		items = []VisionImageItem{
			{
				Name:    "visual_qa.jpg",
				DataURI: t.LatestVisualQAImage,
			},
		}
	}
	t.PendingVisionImages = nil
	t.LatestVisualQAImage = ""
	return items
}

// TouchFile thread-safely records a file touch action.
func (t *ToolExecutor) TouchFile(relPath, action string, isDir bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.touchFile(relPath, action, isDir)
}

// NewToolExecutor creates a new ToolExecutor bound to the given workspace.
func NewToolExecutor(wsPath string, timeoutSec int) *ToolExecutor {
	if timeoutSec <= 0 {
		timeoutSec = 120
	}
	return &ToolExecutor{
		WorkspacePath:         wsPath,
		CommandTimeoutSec:     timeoutSec,
		ProtectedPaths:        make([]string, 0),
		ToolCalls:             make([]ToolCallRecord, 0),
		FilesTouched:          make([]FileTouch, 0),
		Diffs:                 make([]FileDiff, 0),
		Snapshots:             make([]FileSnapshot, 0),
		ReadFiles:             make(map[string]time.Time),
		FileObservations:      make(map[string]FileObservation),
		SessionCwd:            wsPath,
		SessionEnv:            make(map[string]string),
		Todos:                 make([]TodoItem, 0),
		UnlockedDeferredTools: make(map[string]bool),
		PendingVisionImages:   make([]VisionImageItem, 0),
	}
}

// SetProtectedPaths registers files/paths that cannot be modified or deleted.
func (t *ToolExecutor) SetProtectedPaths(paths []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ProtectedPaths = paths
}

// IsProtected checks whether a given file path is in the protected paths list.
func (t *ToolExecutor) IsProtected(relOrAbsPath string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.ProtectedPaths) == 0 || strings.TrimSpace(relOrAbsPath) == "" {
		return false
	}
	cleanInput := filepath.ToSlash(filepath.Clean(relOrAbsPath))
	cleanInputBase := filepath.Base(cleanInput)

	for _, p := range t.ProtectedPaths {
		cleanP := filepath.ToSlash(filepath.Clean(p))
		if cleanInput == cleanP || strings.HasSuffix(cleanInput, "/"+cleanP) || strings.HasSuffix(cleanP, "/"+cleanInput) {
			return true
		}
		if cleanInputBase == filepath.Base(cleanP) && (strings.Contains(cleanP, "/") || strings.Contains(cleanInput, "/")) {
			return true
		}
	}
	return false
}

// BeginToolCall thread-safely appends a tool call with status "running" and returns its index.
func (t *ToolExecutor) BeginToolCall(name string, args map[string]any) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	idx := len(t.ToolCalls)
	t.ToolCalls = append(t.ToolCalls, ToolCallRecord{
		Name:        name,
		Arguments:   args,
		Result:      "Executing...",
		Status:      "running",
		StartedAt:   now.Unix(),
		startedTime: now,
	})
	return idx
}

// CompleteToolCall thread-safely updates the tool call at idx with its final result and status.
func (t *ToolExecutor) CompleteToolCall(idx int, result string, success bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	status := "completed"
	if !success {
		status = "error"
	}
	if idx >= 0 && idx < len(t.ToolCalls) {
		t.ToolCalls[idx].Result = result
		t.ToolCalls[idx].Status = status
		if !t.ToolCalls[idx].startedTime.IsZero() {
			t.ToolCalls[idx].DurationSec = time.Since(t.ToolCalls[idx].startedTime).Seconds()
		}
	} else {
		t.ToolCalls = append(t.ToolCalls, ToolCallRecord{
			Result: result,
			Status: status,
		})
	}
}

// Snapshot returns a thread-safe copy of ToolCalls, FilesTouched, and Diffs.
func (t *ToolExecutor) Snapshot() ([]ToolCallRecord, []FileTouch, []FileDiff) {
	if t == nil {
		return nil, nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	tcCopy := make([]ToolCallRecord, len(t.ToolCalls))
	copy(tcCopy, t.ToolCalls)

	ftCopy := make([]FileTouch, len(t.FilesTouched))
	copy(ftCopy, t.FilesTouched)

	dfCopy := make([]FileDiff, len(t.Diffs))
	copy(dfCopy, t.Diffs)

	return tcCopy, ftCopy, dfCopy
}

// ExecuteWithoutRecording executes any of the core tools safely inside WorkspacePath without recording a ToolCallRecord.
func (t *ToolExecutor) ExecuteWithoutRecording(ctx context.Context, name string, args map[string]any) (string, bool) {
	normName, normArgs, normErr := NormalizeToolCall(name, args)
	if normErr != nil {
		return fmt.Sprintf("Error [malformed_tool_use]: %v. Please re-invoke tool '%s' with valid JSON object arguments.", normErr, name), false
	}
	name = normName
	args = normArgs

	if t.ReadOnly && (name == "write_file" || name == "edit_file" || name == "run_command" ||
		name == "start_task" || name == "cancel_task" ||
		name == "ast_edit_symbol" || name == "ast_rename_symbol" || name == "synthesize_tool" ||
		name == "debug_trace" || name == "sec_smart_fuzz" || name == "run_security_duel" ||
		name == "speculative_execute" || name == "invoke_subagent" || name == "manage_unjess" ||
		name == "mcp_call" || isCustomToolName(name)) {
		return "Error: Tool '" + name + "' is disabled in read-only research subagent mode.", false
	}

	switch name {
	case "read_file":
		return t.executeReadFile(args)
	case "view_image":
		return t.executeViewImage(ctx, args)
	case "write_file":
		return t.executeWriteFile(ctx, args)
	case "edit_file":
		return t.executeEditFile(ctx, args)
	case "list_dir":
		return t.executeListDir(args)
	case "grep_search":
		return t.executeGrepSearch(ctx, args)
	case "find_by_name":
		return t.executeFindByName(args)
	case "run_command":
		return t.executeRunCommand(ctx, args)
	case "start_task":
		return t.executeStartTask(ctx, args)
	case "poll_task":
		return t.executePollTask(args)
	case "cancel_task":
		return t.executeCancelTask(args)
	case "git_status":
		return t.executeGitStatus()
	case "git_diff":
		return t.executeGitDiff(args)
	case "todo_write":
		return t.executeTodoWrite(args)
	case "tool_search":
		return t.executeToolSearch(args)
	case "memory_save":
		return t.executeMemorySave(args)
	case "memory_recall":
		return t.executeMemoryRecall(args)
	case "memory_delete":
		return t.executeMemoryDelete(args)
	case "web_search":
		return t.executeWebSearch(ctx, args)
	case "read_url":
		return t.executeReadURL(ctx, args)
	case "mcp_status":
		return t.executeMCPStatus(args)
	case "mcp_search":
		return "Error: mcp_search must be executed via HarnessManager with an active MCP manager.", false
	case "mcp_call":
		return "Error: mcp_call must be executed via HarnessManager with an active MCP manager.", false
	case "ask_question":
		return "Error: ask_question requires an interactive session with the user via HarnessManager.", false
	case "propose_plan":
		return "Error: propose_plan requires an interactive session with the user via HarnessManager.", false
	case "invoke_subagent":
		return "Error: invoke_subagent must be executed via HarnessManager.", false
	case "speculative_execute":
		return "Error: speculative_execute must be executed via HarnessManager/RunAgentTurn.", false
	case "ast_outline":
		return t.executeASTOutline(args)
	case "ast_find_callers":
		return t.executeASTFindCallers(args)
	case "ast_edit_symbol":
		return t.executeASTEditSymbol(ctx, args)
	case "ast_rename_symbol":
		return t.executeASTRenameSymbol(args)
	case "git_archeology":
		return t.executeGitArcheology(ctx, args)
	case "debug_trace":
		return t.executeDebugTrace(ctx, args)
	case "synthesize_tool":
		return t.executeSynthesizeTool(args)
	case "visual_qa_screenshot":
		return t.executeVisualQA(ctx, args)
	case "sec_attack_surface":
		return t.executeSecAttackSurface()
	case "sec_taint_scan":
		return t.executeSecTaintScan()
	case "sec_smart_fuzz":
		return t.executeSecSmartFuzz(ctx, args)
	case "sec_supply_chain_audit":
		return t.executeSecSupplyChainAudit()
	case "run_security_duel":
		return t.executeRunSecurityDuel(ctx, args)
	case "browser_use":
		return t.executeBrowserUse(ctx, args)
	case "manage_unjess":
		return t.executeManageUnjess(args)
	case "render_ui_widget":
		return t.executeRenderUIWidget(args)
	default:
		out, found, err := frontier.ExecuteCustomTool(ctx, t.WorkspacePath, name, args)
		if found {
			if err != nil {
				return fmt.Sprintf("Error executing custom tool '%s': %v\nOutput: %s", name, err, out), false
			}
			return out, true
		}
		return fmt.Sprintf("Error: unrecognized tool '%s'. Use tool_search(query='all') to list available tools.", name), false
	}
}

// executeTodoWrite updates the structured checklist for the current agent turn.
func (t *ToolExecutor) executeTodoWrite(args map[string]any) (string, bool) {
	rawList, ok := args["todos"].([]any)
	if !ok {
		if typedList, okTyped := args["todos"].([]map[string]any); okTyped {
			for _, m := range typedList {
				rawList = append(rawList, m)
			}
		} else {
			return "Error: 'todos' array is required.", false
		}
	}

	var items []TodoItem
	for idx, raw := range rawList {
		if m, ok := raw.(map[string]any); ok {
			id := strings.TrimSpace(getString(m, "id"))
			if id == "" {
				id = strconv.Itoa(idx + 1)
			}
			content := strings.TrimSpace(getString(m, "content", "task", "title", "text"))
			status := strings.ToLower(strings.TrimSpace(getString(m, "status", "state")))
			if status != "completed" && status != "in_progress" && status != "pending" {
				status = "pending"
			}
			if content != "" {
				items = append(items, TodoItem{
					ID:      id,
					Content: content,
					Status:  status,
				})
			}
		}
	}

	t.mu.Lock()
	t.Todos = items
	t.mu.Unlock()

	completedCount := 0
	for _, it := range items {
		if it.Status == "completed" {
			completedCount++
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Todos updated (%d/%d completed):\n", completedCount, len(items)))
	for _, it := range items {
		marker := "[ ]"
		if it.Status == "completed" {
			marker = "[x]"
		} else if it.Status == "in_progress" {
			marker = "[~]"
		}
		sb.WriteString(fmt.Sprintf("  %s #%s: %s (%s)\n", marker, it.ID, it.Content, it.Status))
	}
	return strings.TrimRight(sb.String(), "\n"), true
}

func (t *ToolExecutor) executeToolSearch(args map[string]any) (string, bool) {
	query := strings.ToLower(strings.TrimSpace(getString(args, "query", "name", "keyword")))
	if query == "" {
		query = "all"
	}

	tokens := strings.FieldsFunc(query, func(r rune) bool {
		return r == ' ' || r == ',' || r == ';' || r == '/'
	})

	allDefs := CoreToolDefinitions()
	var matched []map[string]any
	for _, d := range allDefs {
		name, _ := d["name"].(string)
		desc, _ := d["description"].(string)
		lowerName := strings.ToLower(name)
		lowerDesc := strings.ToLower(desc)

		isMatch := false
		if query == "all" || query == "*" || strings.Contains(lowerName, query) || strings.Contains(lowerDesc, query) {
			isMatch = true
		} else if len(tokens) > 0 {
			for _, tok := range tokens {
				if len(tok) >= 2 && (strings.Contains(lowerName, tok) || strings.Contains(lowerDesc, tok)) {
					isMatch = true
					break
				}
			}
		}

		if isMatch {
			matched = append(matched, d)
			t.mu.Lock()
			if t.UnlockedDeferredTools == nil {
				t.UnlockedDeferredTools = make(map[string]bool)
			}
			t.UnlockedDeferredTools[name] = true
			t.mu.Unlock()
		}
	}

	if len(matched) == 0 {
		return fmt.Sprintf("No tools matched query '%s'. Try tool_search with query='all' to see all tools.", query), true
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Unlocked and matched %d tool(s) for '%s':\n", len(matched), query))
	for _, d := range matched {
		name, _ := d["name"].(string)
		desc, _ := d["description"].(string)
		sb.WriteString(fmt.Sprintf("- **%s**: %s\n", name, desc))
	}
	return strings.TrimRight(sb.String(), "\n"), true
}

// Execute executes any of the core tools safely inside WorkspacePath and records the tool call.
func (t *ToolExecutor) Execute(ctx context.Context, name string, args map[string]any) (string, bool) {
	idx := t.BeginToolCall(name, args)
	result, success := t.ExecuteWithoutRecording(ctx, name, args)
	t.CompleteToolCall(idx, result, success)
	return result, success
}

func (t *ToolExecutor) touchFile(relPath string, action string, isDir bool) {
	for i, f := range t.FilesTouched {
		if f.Path == relPath {
			t.FilesTouched[i].Action = action
			return
		}
	}
	t.FilesTouched = append(t.FilesTouched, FileTouch{
		Path:   relPath,
		Action: action,
		IsDir:  isDir,
	})
}

func (t *ToolExecutor) recordDiff(relPath, action, diffStr string, adds, dels int) {
	t.Diffs = append(t.Diffs, FileDiff{
		Path:      relPath,
		Action:    action,
		Diff:      diffStr,
		Additions: adds,
		Deletions: dels,
	})
}

// recordSnapshotLocked records the pre-turn snapshot of a file.
// If an entry for relPath already exists, it is NOT overwritten so we keep the earliest pre-turn state.
func (t *ToolExecutor) recordSnapshotLocked(relPath string, existedBefore bool, beforeContent string) {
	cleanRel := filepath.ToSlash(relPath)
	for _, snap := range t.Snapshots {
		if snap.Path == cleanRel {
			return
		}
	}
	t.Snapshots = append(t.Snapshots, FileSnapshot{
		Path:          cleanRel,
		ExistedBefore: existedBefore,
		BeforeContent: beforeContent,
	})
}

// MergeSnapshots merges snapshots from a subagent or another executor into t, preserving earliest state.
func (t *ToolExecutor) MergeSnapshots(snapshots []FileSnapshot) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, snap := range snapshots {
		t.recordSnapshotLocked(snap.Path, snap.ExistedBefore, snap.BeforeContent)
	}
}

const (
	opEqual diffOp = iota
	opDelete
	opInsert
)
