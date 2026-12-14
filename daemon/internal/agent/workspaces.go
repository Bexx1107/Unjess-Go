package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/workspace"
)

// PruneMissingWorkspaces removes workspaces whose directories no longer exist on disk
// (e.g. when deleted in File Explorer) and cleans up orphaned workspace conversations.
func (hm *HarnessManager) PruneMissingWorkspaces() {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	rawWS, _ := hm.state["workspaces"].([]any)
	if len(rawWS) <= 1 {
		return
	}

	changed := false
	removedPaths := make(map[string]bool)
	keptWS := make([]any, 0, len(rawWS))

	for _, item := range rawWS {
		wm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		p := strings.TrimSpace(fmt.Sprint(wm["path"]))
		if p == "" || p == "." {
			keptWS = append(keptWS, wm)
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			keptWS = append(keptWS, wm)
		} else {
			removedPaths[strings.ToLower(filepath.Clean(p))] = true
			changed = true
		}
	}

	if len(keptWS) == 0 && len(rawWS) > 0 {
		keptWS = append(keptWS, rawWS[0])
		changed = false
		removedPaths = nil
	}

	if changed {
		hm.state["workspaces"] = keptWS
		activeWS := strings.TrimSpace(fmt.Sprint(hm.state["active_workspace"]))
		if activeWS != "" && removedPaths[strings.ToLower(filepath.Clean(activeWS))] {
			if firstMap, ok := keptWS[0].(map[string]any); ok {
				hm.state["active_workspace"] = fmt.Sprint(firstMap["path"])
			}
		}
	}

	rawConvs, _ := hm.state["conversations"].([]any)
	if len(rawConvs) > 0 {
		keptConvs := make([]any, 0, len(rawConvs))
		convsChanged := false
		for _, item := range rawConvs {
			cm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			cMode := strings.ToLower(strings.TrimSpace(fmt.Sprint(cm["mode"])))
			cWS := strings.TrimSpace(fmt.Sprint(cm["workspace"]))
			if cMode == "quick" || cWS == "" || cWS == "<nil>" || cWS == "." {
				keptConvs = append(keptConvs, cm)
				continue
			}
			cleanCWS := strings.ToLower(filepath.Clean(cWS))
			if removedPaths[cleanCWS] {
				convsChanged = true
				continue
			}
			if fi, err := os.Stat(cWS); err != nil || !fi.IsDir() {
				convsChanged = true
				continue
			}
			keptConvs = append(keptConvs, cm)
		}
		if convsChanged {
			hm.state["conversations"] = keptConvs
			activeCID := fmt.Sprint(hm.state["active_conversation_id"])
			foundActive := false
			for _, c := range keptConvs {
				if cm, ok := c.(map[string]any); ok && fmt.Sprint(cm["id"]) == activeCID {
					foundActive = true
					break
				}
			}
			if !foundActive {
				if len(keptConvs) > 0 {
					if cm, ok := keptConvs[0].(map[string]any); ok {
						hm.state["active_conversation_id"] = cm["id"]
					}
				} else {
					hm.state["active_conversation_id"] = ""
				}
			}
			changed = true
		}
	}

	if changed {
		_ = hm.saveStateLocked()
	}
}

// RemoveWorkspace removes a project workspace folder and its sessions from the harness state.
func (hm *HarnessManager) RemoveWorkspace(target string) map[string]any {
	cleanTarget := strings.TrimSpace(target)
	if abs, err := filepath.Abs(cleanTarget); err == nil && cleanTarget != "" {
		cleanTarget = abs
	}
	normTarget := strings.ToLower(filepath.Clean(cleanTarget))

	hm.mu.Lock()
	defer hm.mu.Unlock()

	rawWS, _ := hm.state["workspaces"].([]any)
	keptWS := make([]any, 0, len(rawWS))
	removed := false

	for _, item := range rawWS {
		wm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		wID := strings.TrimSpace(fmt.Sprint(wm["id"]))
		wName := strings.TrimSpace(fmt.Sprint(wm["name"]))
		wPath := strings.TrimSpace(fmt.Sprint(wm["path"]))
		normPath := strings.ToLower(filepath.Clean(wPath))

		if strings.EqualFold(wID, target) || strings.EqualFold(wName, target) || normPath == normTarget {
			removed = true
			continue
		}
		keptWS = append(keptWS, wm)
	}

	if len(keptWS) == 0 {
		defPath, err := workspace.DefaultQuickWorkspace()
		if err != nil || defPath == "" {
			defPath, _ = os.Getwd()
		}
		keptWS = append(keptWS, map[string]any{
			"id":   "ws_" + generateID(8),
			"name": filepath.Base(defPath),
			"path": defPath,
		})
	}
	hm.state["workspaces"] = keptWS

	rawConvs, _ := hm.state["conversations"].([]any)
	keptConvs := make([]any, 0, len(rawConvs))
	for _, item := range rawConvs {
		cm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cWS := strings.TrimSpace(fmt.Sprint(cm["workspace"]))
		if cWS != "" && cWS != "<nil>" && strings.ToLower(filepath.Clean(cWS)) == normTarget {
			removed = true
			continue
		}
		keptConvs = append(keptConvs, cm)
	}
	hm.state["conversations"] = keptConvs

	activeWS := strings.TrimSpace(fmt.Sprint(hm.state["active_workspace"]))
	if activeWS == "" || strings.ToLower(filepath.Clean(activeWS)) == normTarget {
		if firstMap, ok := keptWS[0].(map[string]any); ok {
			activeWS = fmt.Sprint(firstMap["path"])
			hm.state["active_workspace"] = activeWS
		}
	}

	activeCID := fmt.Sprint(hm.state["active_conversation_id"])
	foundActive := false
	for _, c := range keptConvs {
		if cm, ok := c.(map[string]any); ok && fmt.Sprint(cm["id"]) == activeCID {
			foundActive = true
			break
		}
	}
	if !foundActive {
		if len(keptConvs) > 0 {
			if cm, ok := keptConvs[0].(map[string]any); ok {
				hm.state["active_conversation_id"] = cm["id"]
			}
		} else {
			hm.state["active_conversation_id"] = ""
		}
	}

	_ = hm.saveStateLocked()

	return map[string]any{
		"status":                 "ok",
		"removed":                removed,
		"workspaces":             hm.state["workspaces"],
		"active_workspace":       hm.state["active_workspace"],
		"conversations":          hm.state["conversations"],
		"active_conversation_id": hm.state["active_conversation_id"],
		"workspace_files":        workspace.ListWorkspaceFiles(activeWS, 400),
		"git_info":               workspace.GetGitInfo(activeWS),
	}
}

// ListWorkspaces returns the list of configured workspaces.
func (hm *HarnessManager) ListWorkspaces() []map[string]any {
	hm.PruneMissingWorkspaces()
	hm.mu.RLock()
	defer hm.mu.RUnlock()
	raw, _ := hm.state["workspaces"].([]any)
	res := make([]map[string]any, 0, len(raw))
	for _, w := range raw {
		if wm, ok := w.(map[string]any); ok {
			res = append(res, wm)
		}
	}
	return res
}

// AddWorkspace adds a folder to the workspaces list and selects it.
func (hm *HarnessManager) AddWorkspace(wsPath, name string) (map[string]any, error) {
	if wsPath == "" {
		return nil, fmt.Errorf("workspace path cannot be empty")
	}

	absPath, err := filepath.Abs(wsPath)
	if err != nil {
		return nil, fmt.Errorf("invalid workspace path: %w", err)
	}

	if err := os.MkdirAll(absPath, 0755); err != nil {
		return nil, fmt.Errorf("failed to create workspace directory: %w", err)
	}

	wsName := strings.TrimSpace(name)
	if wsName == "" {
		wsName = filepath.Base(absPath)
	}

	hm.mu.Lock()
	defer hm.mu.Unlock()

	workspaces, _ := hm.state["workspaces"].([]any)
	var foundEntry map[string]any
	for _, w := range workspaces {
		if wm, ok := w.(map[string]any); ok {
			if strings.EqualFold(fmt.Sprint(wm["path"]), absPath) {
				foundEntry = wm
				break
			}
		}
	}

	if foundEntry == nil {
		foundEntry = map[string]any{
			"id":   "ws_" + generateID(8),
			"name": wsName,
			"path": absPath,
		}
		workspaces = append(workspaces, foundEntry)
		hm.state["workspaces"] = workspaces
	}

	hm.state["active_workspace"] = absPath
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"workspace":        foundEntry,
		"workspaces":       hm.state["workspaces"],
		"workspace_groups": hm.state["workspace_groups"],
		"active_workspace": absPath,
		"workspace_files":  workspace.ListWorkspaceFiles(absPath, 400),
	}, nil
}

// findWorkspaceLocked locates a workspace entry by path, id, or name. Caller must hold hm.mu.
func (hm *HarnessManager) findWorkspaceLocked(target string) map[string]any {
	t := strings.TrimSpace(target)
	if t == "" {
		return nil
	}
	tClean := filepath.Clean(t)
	workspaces, _ := hm.state["workspaces"].([]any)
	for _, w := range workspaces {
		wm, ok := w.(map[string]any)
		if !ok {
			continue
		}
		p := fmt.Sprint(wm["path"])
		id := fmt.Sprint(wm["id"])
		if strings.EqualFold(p, t) || strings.EqualFold(filepath.Clean(p), tClean) || id == t {
			return wm
		}
	}
	for _, w := range workspaces {
		wm, ok := w.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(fmt.Sprint(wm["name"]), t) {
			return wm
		}
	}
	return nil
}

// RenameWorkspace updates ONLY the display name of a project in Unjess without renaming its directory on disk.
func (hm *HarnessManager) RenameWorkspace(target, newName string) (map[string]any, error) {
	trimmed := strings.TrimSpace(newName)
	if trimmed == "" {
		return nil, fmt.Errorf("new project name cannot be empty")
	}

	hm.mu.Lock()
	defer hm.mu.Unlock()

	wm := hm.findWorkspaceLocked(target)
	if wm == nil {
		return nil, fmt.Errorf("workspace not found: %s", target)
	}
	wm["name"] = trimmed
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"workspace":        wm,
		"workspaces":       hm.state["workspaces"],
		"workspace_groups": hm.state["workspace_groups"],
	}, nil
}

// SetWorkspaceGroup assigns a project to a named sidebar folder/group (or "" to ungroup).
func (hm *HarnessManager) SetWorkspaceGroup(target, groupName string) (map[string]any, error) {
	group := strings.TrimSpace(groupName)

	hm.mu.Lock()
	defer hm.mu.Unlock()

	wm := hm.findWorkspaceLocked(target)
	if wm == nil {
		return nil, fmt.Errorf("workspace not found: %s", target)
	}
	if group == "" {
		delete(wm, "group")
	} else {
		wm["group"] = group
		hm.ensureWorkspaceGroupLocked(group)
	}
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"workspace":        wm,
		"workspaces":       hm.state["workspaces"],
		"workspace_groups": hm.state["workspace_groups"],
	}, nil
}

func (hm *HarnessManager) ensureWorkspaceGroupLocked(group string) {
	g := strings.TrimSpace(group)
	if g == "" {
		return
	}
	raw, _ := hm.state["workspace_groups"].([]any)
	for _, item := range raw {
		if strings.EqualFold(strings.TrimSpace(fmt.Sprint(item)), g) {
			return
		}
	}
	raw = append(raw, g)
	hm.state["workspace_groups"] = raw
}

// CreateWorkspaceGroup creates a named project folder/group in the sidebar.
func (hm *HarnessManager) CreateWorkspaceGroup(name string) (map[string]any, error) {
	g := strings.TrimSpace(name)
	if g == "" {
		return nil, fmt.Errorf("workspace folder name cannot be empty")
	}
	hm.mu.Lock()
	defer hm.mu.Unlock()

	hm.ensureWorkspaceGroupLocked(g)
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"group":            g,
		"workspace_groups": hm.state["workspace_groups"],
		"workspaces":       hm.state["workspaces"],
	}, nil
}

// RenameWorkspaceGroup renames a sidebar project folder and updates all projects assigned to it.
func (hm *HarnessManager) RenameWorkspaceGroup(oldName, newName string) (map[string]any, error) {
	oldG := strings.TrimSpace(oldName)
	newG := strings.TrimSpace(newName)
	if oldG == "" || newG == "" {
		return nil, fmt.Errorf("old and new folder names are required")
	}

	hm.mu.Lock()
	defer hm.mu.Unlock()

	raw, _ := hm.state["workspace_groups"].([]any)
	updated := make([]any, 0, len(raw))
	seen := make(map[string]bool)
	for _, item := range raw {
		s := strings.TrimSpace(fmt.Sprint(item))
		if s == "" {
			continue
		}
		if strings.EqualFold(s, oldG) {
			s = newG
		}
		k := strings.ToLower(s)
		if !seen[k] {
			seen[k] = true
			updated = append(updated, s)
		}
	}
	if !seen[strings.ToLower(newG)] {
		updated = append(updated, newG)
	}
	hm.state["workspace_groups"] = updated

	workspaces, _ := hm.state["workspaces"].([]any)
	for _, w := range workspaces {
		if wm, ok := w.(map[string]any); ok {
			if strings.EqualFold(strings.TrimSpace(fmt.Sprint(wm["group"])), oldG) {
				wm["group"] = newG
			}
		}
	}

	_ = hm.saveStateLocked()
	return map[string]any{
		"status":           "ok",
		"group":            newG,
		"workspace_groups": hm.state["workspace_groups"],
		"workspaces":       hm.state["workspaces"],
	}, nil
}

// DeleteWorkspaceGroup removes a sidebar project folder and ungroups any projects inside it (projects are kept).
func (hm *HarnessManager) DeleteWorkspaceGroup(name string) (map[string]any, error) {
	g := strings.TrimSpace(name)
	if g == "" {
		return nil, fmt.Errorf("folder name is required")
	}

	hm.mu.Lock()
	defer hm.mu.Unlock()

	raw, _ := hm.state["workspace_groups"].([]any)
	updated := make([]any, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(fmt.Sprint(item))
		if s != "" && !strings.EqualFold(s, g) {
			updated = append(updated, s)
		}
	}
	hm.state["workspace_groups"] = updated

	workspaces, _ := hm.state["workspaces"].([]any)
	for _, w := range workspaces {
		if wm, ok := w.(map[string]any); ok {
			if strings.EqualFold(strings.TrimSpace(fmt.Sprint(wm["group"])), g) {
				delete(wm, "group")
			}
		}
	}

	_ = hm.saveStateLocked()
	return map[string]any{
		"status":           "ok",
		"workspace_groups": hm.state["workspace_groups"],
		"workspaces":       hm.state["workspaces"],
	}, nil
}

// ReorderWorkspaces persists a custom drag-and-drop display order for project workspaces.
func (hm *HarnessManager) ReorderWorkspaces(orderedPaths []string) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	raw, _ := hm.state["workspaces"].([]any)
	byNorm := make(map[string]map[string]any, len(raw))
	for _, w := range raw {
		if wm, ok := w.(map[string]any); ok {
			p := strings.ToLower(filepath.Clean(fmt.Sprint(wm["path"])))
			byNorm[p] = wm
		}
	}

	reordered := make([]any, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, p := range orderedPaths {
		key := strings.ToLower(filepath.Clean(strings.TrimSpace(p)))
		if wm, ok := byNorm[key]; ok && !seen[key] {
			seen[key] = true
			reordered = append(reordered, wm)
		}
	}
	// Preserve any workspaces not present in orderedPaths (e.g. quick-chat)
	for _, w := range raw {
		if wm, ok := w.(map[string]any); ok {
			key := strings.ToLower(filepath.Clean(fmt.Sprint(wm["path"])))
			if !seen[key] {
				seen[key] = true
				reordered = append(reordered, wm)
			}
		}
	}

	hm.state["workspaces"] = reordered
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"workspaces":       hm.state["workspaces"],
		"workspace_groups": hm.state["workspace_groups"],
	}
}

// ReorderWorkspaceGroups persists a custom drag-and-drop display order for sidebar workspace folders.
func (hm *HarnessManager) ReorderWorkspaceGroups(orderedGroups []string) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	raw, _ := hm.state["workspace_groups"].([]any)
	reordered := make([]any, 0, len(orderedGroups)+len(raw))
	seen := make(map[string]bool)
	for _, g := range orderedGroups {
		trimmed := strings.TrimSpace(g)
		if trimmed == "" {
			continue
		}
		k := strings.ToLower(trimmed)
		if !seen[k] {
			seen[k] = true
			reordered = append(reordered, trimmed)
		}
	}
	for _, item := range raw {
		s := strings.TrimSpace(fmt.Sprint(item))
		if s == "" {
			continue
		}
		k := strings.ToLower(s)
		if !seen[k] {
			seen[k] = true
			reordered = append(reordered, s)
		}
	}

	hm.state["workspace_groups"] = reordered
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"workspace_groups": hm.state["workspace_groups"],
		"workspaces":       hm.state["workspaces"],
	}
}

// SelectWorkspace activates a workspace, adding it to workspaces list if absent.
func (hm *HarnessManager) SelectWorkspace(wsPath string) (map[string]any, error) {
	raw := strings.TrimSpace(wsPath)
	if raw == "" {
		return nil, fmt.Errorf("workspace path cannot be empty")
	}

	var resolved string
	if filepath.IsAbs(raw) {
		resolved = filepath.Clean(raw)
	} else {
		if cwd, err := os.Getwd(); err == nil {
			candidate := filepath.Join(cwd, raw)
			if fi, err := os.Stat(candidate); err == nil && fi.IsDir() && !workspace.IsInternalUnjessDir(candidate) {
				resolved = candidate
			}
		}
		if resolved == "" {
			home, _ := os.UserHomeDir()
			resolved = filepath.Join(home, ".unjess", "workspaces", raw)
		}
	}

	absPath, err := filepath.Abs(resolved)
	if err != nil {
		return nil, fmt.Errorf("failed resolving path: %w", err)
	}
	_ = os.MkdirAll(absPath, 0755)

	hm.mu.Lock()
	defer hm.mu.Unlock()

	workspaces, _ := hm.state["workspaces"].([]any)
	var wsEntry map[string]any
	for _, w := range workspaces {
		if wm, ok := w.(map[string]any); ok {
			if strings.EqualFold(fmt.Sprint(wm["path"]), absPath) {
				wsEntry = wm
				break
			}
		}
	}

	if wsEntry == nil {
		wsEntry = map[string]any{
			"id":   "ws_" + generateID(8),
			"name": filepath.Base(absPath),
			"path": absPath,
		}
		workspaces = append(workspaces, wsEntry)
		hm.state["workspaces"] = workspaces
	}

	hm.state["active_workspace"] = absPath

	convs, _ := hm.state["conversations"].([]any)
	cleanTarget := filepath.Clean(absPath)
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			wPath := fmt.Sprint(cm["workspace"])
			if strings.EqualFold(filepath.Clean(wPath), cleanTarget) {
				hm.state["active_conversation_id"] = cm["id"]
				cm["mode"] = "workspace"
				break
			}
		}
	}

	_ = hm.saveStateLocked()

	return map[string]any{
		"status":                 "ok",
		"workspace":              wsEntry,
		"workspaces":             hm.state["workspaces"],
		"active_workspace":       absPath,
		"active_conversation_id": hm.state["active_conversation_id"],
		"conversations":          hm.state["conversations"],
		"workspace_files":        workspace.ListWorkspaceFiles(absPath, 400),
		"git_info":               workspace.GetGitInfo(absPath),
	}, nil
}
