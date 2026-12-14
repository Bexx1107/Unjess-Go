package agent

import (
	"fmt"
	"strings"
	"time"
)

// ListWorkflows returns the configured workflows.
func (hm *HarnessManager) ListWorkflows() []map[string]any {
	hm.mu.RLock()
	defer hm.mu.RUnlock()

	var res []map[string]any
	if wfs, ok := hm.state["workflows"].([]any); ok {
		for _, w := range wfs {
			if wm, ok := w.(map[string]any); ok {
				res = append(res, wm)
			}
		}
	}
	if res == nil {
		res = make([]map[string]any, 0)
	}
	return res
}

// SaveWorkflow creates or updates a workflow in state.
func (hm *HarnessManager) SaveWorkflow(body map[string]any) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	wfID := strings.TrimSpace(fmt.Sprint(body["id"]))
	if wfID == "" || wfID == "<nil>" {
		wfID = "wf_" + generateID(8)
	}
	title := strings.TrimSpace(fmt.Sprint(body["title"]))
	prompt := strings.TrimSpace(fmt.Sprint(body["prompt"]))

	category := strings.TrimSpace(fmt.Sprint(body["category"]))
	if category == "" || category == "<nil>" {
		category = "Custom"
	}
	icon := strings.TrimSpace(fmt.Sprint(body["icon"]))
	if icon == "" || icon == "<nil>" {
		icon = "git-fork"
	}
	desc := strings.TrimSpace(fmt.Sprint(body["description"]))
	if desc == "" || desc == "<nil>" {
		if len(prompt) > 100 {
			desc = prompt[:100]
		} else {
			desc = prompt
		}
	}

	steps := body["steps"]
	if steps == nil {
		steps = []any{"Execute workflow prompt with active workspace tools"}
	}
	toolsList := body["tools"]
	if toolsList == nil {
		toolsList = []any{"read_file", "write_file", "edit_file", "grep_search", "run_command"}
	}

	wfObj := map[string]any{
		"id":          wfID,
		"title":       title,
		"category":    category,
		"icon":        icon,
		"description": desc,
		"steps":       steps,
		"tools":       toolsList,
		"prompt":      prompt,
	}

	wfs, _ := hm.state["workflows"].([]any)
	replaced := false
	for i, w := range wfs {
		if wm, ok := w.(map[string]any); ok && wm["id"] == wfID {
			wfs[i] = wfObj
			replaced = true
			break
		}
	}
	if !replaced {
		wfs = append([]any{wfObj}, wfs...)
	}
	hm.state["workflows"] = wfs
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":    "ok",
		"workflow":  wfObj,
		"workflows": wfs,
	}
}

// DeleteWorkflow removes a workflow by ID.
func (hm *HarnessManager) DeleteWorkflow(wfID string) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	wfs, _ := hm.state["workflows"].([]any)
	newWfs := make([]any, 0, len(wfs))
	for _, w := range wfs {
		if wm, ok := w.(map[string]any); ok && wm["id"] != wfID {
			newWfs = append(newWfs, w)
		}
	}
	hm.state["workflows"] = newWfs
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":    "ok",
		"workflows": newWfs,
	}
}

// ListAgents returns custom agents list from state.
func (hm *HarnessManager) ListAgents() []map[string]any {
	hm.mu.RLock()
	defer hm.mu.RUnlock()

	var res []map[string]any
	agents, ok := hm.state["custom_agents"].([]any)
	if !ok || len(agents) == 0 {
		agents, _ = hm.state["agents"].([]any)
	}
	for _, a := range agents {
		if am, ok := a.(map[string]any); ok {
			res = append(res, am)
		}
	}
	if res == nil {
		res = make([]map[string]any, 0)
	}
	return res
}

// SaveAgent creates or updates a custom subagent.
func (hm *HarnessManager) SaveAgent(body map[string]any) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	agentID := strings.TrimSpace(fmt.Sprint(body["id"]))
	if agentID == "" || agentID == "<nil>" {
		agentID = "agent_" + generateID(8)
	}
	name := strings.TrimSpace(fmt.Sprint(body["name"]))
	sysPrompt := strings.TrimSpace(fmt.Sprint(body["system_prompt"]))
	role := strings.TrimSpace(fmt.Sprint(body["role"]))
	if role == "" || role == "<nil>" {
		role = "Specialized Autonomous Subagent"
	}
	icon := strings.TrimSpace(fmt.Sprint(body["icon"]))
	if icon == "" || icon == "<nil>" {
		icon = "bot"
	}
	color := strings.TrimSpace(fmt.Sprint(body["color"]))
	if color == "" || color == "<nil>" {
		color = "zinc"
	}
	model := strings.TrimSpace(fmt.Sprint(body["model"]))
	if model == "" || model == "<nil>" {
		model = "inherit"
	}
	toolsList := body["tools"]
	if toolsList == nil {
		toolsList = []any{"read_file", "write_file", "edit_file", "grep_search", "run_command"}
	}

	var existingLogs any
	agents, _ := hm.state["custom_agents"].([]any)
	for _, a := range agents {
		if am, ok := a.(map[string]any); ok && am["id"] == agentID {
			existingLogs = am["logs"]
			break
		}
	}
	if existingLogs == nil {
		existingLogs = []any{
			map[string]any{
				"time":  time.Now().Format("15:04:05"),
				"event": fmt.Sprintf("Configured subagent '%s'.", name),
			},
		}
	}

	agentObj := map[string]any{
		"id":            agentID,
		"name":          name,
		"role":          role,
		"icon":          icon,
		"color":         color,
		"model":         model,
		"status":        "idle",
		"current_task":  "Standing by for instructions",
		"tools":         toolsList,
		"system_prompt": sysPrompt,
		"logs":          existingLogs,
	}

	replaced := false
	for i, a := range agents {
		if am, ok := a.(map[string]any); ok && am["id"] == agentID {
			agents[i] = agentObj
			replaced = true
			break
		}
	}
	if !replaced {
		agents = append(agents, agentObj)
	}

	hm.state["custom_agents"] = agents
	hm.state["agents"] = agents
	_ = hm.saveStateLocked()

	return map[string]any{
		"status": "ok",
		"agent":  agentObj,
		"agents": agents,
	}
}

// DeleteAgent removes a custom subagent by ID.
func (hm *HarnessManager) DeleteAgent(agentID string) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	agents, _ := hm.state["custom_agents"].([]any)
	newAgents := make([]any, 0, len(agents))
	for _, a := range agents {
		if am, ok := a.(map[string]any); ok && am["id"] != agentID {
			newAgents = append(newAgents, a)
		}
	}

	hm.state["custom_agents"] = newAgents
	hm.state["agents"] = newAgents
	_ = hm.saveStateLocked()

	return map[string]any{
		"status": "ok",
		"agents": newAgents,
	}
}
