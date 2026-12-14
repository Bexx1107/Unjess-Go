package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/tools"
)

// serializeSubagentRun thread-safely serializes sr into a map[string]any.
func serializeSubagentRun(sr *SubagentRun) map[string]any {
	if sr == nil {
		return nil
	}
	sr.mu.RLock()
	defer sr.mu.RUnlock()

	elapsed := sr.ElapsedSec
	if sr.Status == "running" && !sr.startedTime.IsZero() {
		elapsed = time.Since(sr.startedTime).Seconds()
	}

	steps := sr.Steps
	if steps == nil {
		steps = make([]SubagentStep, 0)
	} else {
		stepsCopy := make([]SubagentStep, len(steps))
		for i, s := range steps {
			sCopy := s
			if len(sCopy.Result) > 2500 {
				sCopy.Result = sCopy.Result[:2500] + "\n... [truncated]"
			}
			if sCopy.Type != "reply" && len(sCopy.Content) > 2500 {
				sCopy.Content = sCopy.Content[:2500] + "\n... [truncated]"
			}
			if len(sCopy.Diff) > 8000 {
				sCopy.Diff = sCopy.Diff[:8000] + "\n... [truncated]"
			}
			sCopy.Arguments = compactArgsMap(sCopy.Arguments)
			stepsCopy[i] = sCopy
		}
		steps = stepsCopy
	}

	toolCalls := sr.ToolCalls
	if toolCalls == nil {
		toolCalls = make([]tools.ToolCallRecord, 0)
	} else {
		tcCopy := make([]tools.ToolCallRecord, len(toolCalls))
		for i, tc := range toolCalls {
			tCopy := tc
			if len(tCopy.Result) > 500 {
				tCopy.Result = tCopy.Result[:500] + "..."
			}
			tCopy.Arguments = compactArgsMap(tCopy.Arguments)
			tcCopy[i] = tCopy
		}
		toolCalls = tcCopy
	}

	filesTouched := sr.FilesTouched
	if filesTouched == nil {
		filesTouched = make([]tools.FileTouch, 0)
	} else {
		ftCopy := make([]tools.FileTouch, len(filesTouched))
		copy(ftCopy, filesTouched)
		filesTouched = ftCopy
	}

	diffs := sr.Diffs
	if diffs == nil {
		diffs = make([]tools.FileDiff, 0)
	} else {
		dCopy := make([]tools.FileDiff, len(diffs))
		for i, d := range diffs {
			dItem := d
			if len(dItem.Diff) > 8000 {
				dItem.Diff = dItem.Diff[:8000] + "\n... [truncated]"
			}
			dCopy[i] = dItem
		}
		diffs = dCopy
	}

	thinking := sr.Thinking
	if len(thinking) > 4000 {
		thinking = thinking[:4000] + "\n... [truncated]"
	}

	return map[string]any{
		"id":             sr.ID,
		"conv_id":        sr.ConvID,
		"role":           sr.Role,
		"type_name":      sr.TypeName,
		"model":          sr.Model,
		"provider":       sr.Provider,
		"workspace":      sr.Workspace,
		"prompt":         sr.Prompt,
		"status":         sr.Status,
		"current_action": sr.CurrentAction,
		"started_at":     sr.StartedAt,
		"elapsed_s":      elapsed,
		"thinking":       thinking,
		"text":           sr.Text,
		"result":         sr.Result,
		"steps":          steps,
		"tool_calls":     toolCalls,
		"files_touched":  filesTouched,
		"diffs":          diffs,
	}
}

// SerializeSubagentRun exports serializeSubagentRun for use across packages.
func (hm *HarnessManager) SerializeSubagentRun(sr *SubagentRun) map[string]any {
	return serializeSubagentRun(sr)
}

// subagentRunFromMap deserializes a subagent run from a JSON map (e.g. from persisted turns).
func subagentRunFromMap(m map[string]any, defaultConvID string) *SubagentRun {
	if m == nil {
		return nil
	}
	id := fmt.Sprint(m["id"])
	if id == "" || id == "<nil>" {
		id = "sub_" + generateID(8)
	}
	convID := fmt.Sprint(m["conv_id"])
	if convID == "" || convID == "<nil>" {
		convID = defaultConvID
	}
	role := fmt.Sprint(m["role"])
	if role == "<nil>" {
		role = ""
	}
	typeName := fmt.Sprint(m["type_name"])
	if typeName == "<nil>" {
		typeName = ""
	}
	model := fmt.Sprint(m["model"])
	if model == "<nil>" {
		model = ""
	}
	provider := fmt.Sprint(m["provider"])
	if provider == "<nil>" {
		provider = ""
	}
	workspacePath := fmt.Sprint(m["workspace"])
	if workspacePath == "<nil>" {
		workspacePath = ""
	}
	prompt := fmt.Sprint(m["prompt"])
	if prompt == "<nil>" {
		prompt = ""
	}
	status := fmt.Sprint(m["status"])
	if status == "running" || status == "" || status == "<nil>" {
		status = "completed"
	}
	currentAction := fmt.Sprint(m["current_action"])
	if currentAction == "<nil>" {
		currentAction = ""
	}
	var startedAt int64
	switch v := m["started_at"].(type) {
	case float64:
		startedAt = int64(v)
	case int64:
		startedAt = v
	case int:
		startedAt = int64(v)
	}
	var elapsedSec float64
	switch v := m["elapsed_s"].(type) {
	case float64:
		elapsedSec = v
	case int:
		elapsedSec = float64(v)
	}
	thinking := fmt.Sprint(m["thinking"])
	if thinking == "<nil>" {
		thinking = ""
	}
	text := fmt.Sprint(m["text"])
	if text == "<nil>" {
		text = ""
	}
	result := fmt.Sprint(m["result"])
	if result == "<nil>" {
		result = ""
	}

	var steps []SubagentStep
	if rawSteps, ok := m["steps"].([]any); ok {
		b, _ := json.Marshal(rawSteps)
		_ = json.Unmarshal(b, &steps)
	}
	if steps == nil {
		steps = make([]SubagentStep, 0)
	}

	var toolCalls []tools.ToolCallRecord
	if rawTC, ok := m["tool_calls"].([]any); ok {
		b, _ := json.Marshal(rawTC)
		_ = json.Unmarshal(b, &toolCalls)
	}
	if toolCalls == nil {
		toolCalls = make([]tools.ToolCallRecord, 0)
	}

	var filesTouched []tools.FileTouch
	if rawFT, ok := m["files_touched"].([]any); ok {
		b, _ := json.Marshal(rawFT)
		_ = json.Unmarshal(b, &filesTouched)
	}
	if filesTouched == nil {
		filesTouched = make([]tools.FileTouch, 0)
	}

	var diffs []tools.FileDiff
	if rawDiffs, ok := m["diffs"].([]any); ok {
		b, _ := json.Marshal(rawDiffs)
		_ = json.Unmarshal(b, &diffs)
	}
	if diffs == nil {
		diffs = make([]tools.FileDiff, 0)
	}

	return &SubagentRun{
		ID:            id,
		ConvID:        convID,
		Role:          role,
		TypeName:      typeName,
		Model:         model,
		Provider:      provider,
		Workspace:     workspacePath,
		Prompt:        prompt,
		Status:        status,
		CurrentAction: currentAction,
		StartedAt:     startedAt,
		ElapsedSec:    elapsedSec,
		Thinking:      thinking,
		Text:          text,
		Result:        result,
		Steps:         steps,
		ToolCalls:     toolCalls,
		FilesTouched:  filesTouched,
		Diffs:         diffs,
	}
}

// SpawnSubagents launches one or more subagents concurrently in parallel goroutines.
// If wait is true, blocks until all subagents in this batch finish.
func (hm *HarnessManager) SpawnSubagents(ctx context.Context, convID, wsPath string, specs []map[string]any, wait bool) []*SubagentRun {
	if wsPath == "" {
		wsPath = hm.ActiveWorkspace()
	}
	if strings.TrimSpace(convID) == "" || convID == "<nil>" {
		convID = hm.ActiveConversationID()
	}
	cmdTimeout := 120
	if hm.settings != nil && hm.settings.CommandTimeout > 0 {
		cmdTimeout = hm.settings.CommandTimeout
	}
	defaultModel := ""
	defaultProvider := ""
	if hm.settings != nil {
		defaultModel = hm.settings.Model
		defaultProvider = hm.settings.Provider
	}

	runs := make([]*SubagentRun, 0, len(specs))
	for _, spec := range specs {
		role := strings.TrimSpace(fmt.Sprint(spec["role"]))
		if role == "" || role == "<nil>" {
			role = "Autonomous Subagent"
		}
		prompt := strings.TrimSpace(fmt.Sprint(spec["prompt"]))
		if prompt == "" || prompt == "<nil>" {
			prompt = strings.TrimSpace(fmt.Sprint(spec["task"]))
		}
		model := strings.TrimSpace(fmt.Sprint(spec["model"]))
		if model == "" || model == "<nil>" || model == "inherit" {
			if hm.settings != nil && hm.settings.SubagentModel != "" && hm.settings.SubagentModel != "inherit" && hm.settings.SubagentModel != "ask" {
				model = hm.settings.SubagentModel
			} else {
				model = defaultModel
			}
		}
		typeName := strings.TrimSpace(fmt.Sprint(spec["type_name"]))
		if typeName == "" || typeName == "<nil>" {
			typeName = strings.TrimSpace(fmt.Sprint(spec["type"]))
		}
		if typeName == "" || typeName == "<nil>" {
			typeName = "self"
		}
		provider := llm.DetectProvider(model, defaultProvider)

		maxTurns := 0
		if mt, ok := spec["max_turns"].(float64); ok && mt > 0 {
			maxTurns = int(mt)
		} else if mt, ok := spec["max_turns"].(int); ok && mt > 0 {
			maxTurns = mt
		} else if mtStr := strings.TrimSpace(fmt.Sprint(spec["max_turns"])); mtStr != "" && mtStr != "<nil>" {
			if n, err := strconv.Atoi(mtStr); err == nil && n > 0 {
				maxTurns = n
			}
		}

		now := time.Now()
		sr := &SubagentRun{
			ID:            "sub_" + generateID(8),
			ConvID:        convID,
			Role:          role,
			TypeName:      typeName,
			Model:         model,
			Provider:      provider,
			Workspace:     wsPath,
			Prompt:        prompt,
			Status:        "running",
			CurrentAction: "Initializing...",
			MaxTurns:      maxTurns,
			StartedAt:     now.Unix(),
			startedTime:   now,
			Steps: []SubagentStep{
				{
					ID:        "step_" + generateID(6),
					Type:      "parent_message",
					Title:     "Message from Parent Agent",
					Content:   prompt,
					Status:    "completed",
					Timestamp: now.Format("15:04:05"),
				},
			},
			ToolCalls:    make([]tools.ToolCallRecord, 0),
			FilesTouched: make([]tools.FileTouch, 0),
			Diffs:        make([]tools.FileDiff, 0),
			Executor: func() *tools.ToolExecutor {
				exec := tools.NewToolExecutor(wsPath, cmdTimeout)
				exec.StrictWorkspaceSandbox = hm.settings != nil && hm.settings.StrictWorkspaceSandbox
				if strings.EqualFold(typeName, "research") || strings.EqualFold(typeName, "readonly") || strings.EqualFold(typeName, "read_only") {
					exec.ReadOnly = true
				}
				return exec
			}(),
		}

		runs = append(runs, sr)

		hm.subagentsMu.Lock()
		hm.subagentRuns = append([]*SubagentRun{sr}, hm.subagentRuns...)
		hm.subagentsMu.Unlock()

		hm.liveMu.Lock()
		if hm.liveTurn != nil {
			hm.liveTurn.Subagents = append(hm.liveTurn.Subagents, sr)
		}
		hm.liveMu.Unlock()
	}

	const maxConcurrentSubagents = 3
	sem := make(chan struct{}, maxConcurrentSubagents)

	if wait {
		var wg sync.WaitGroup
		for _, sr := range runs {
			wg.Add(1)
			go func(s *SubagentRun) {
				defer wg.Done()
				s.mu.Lock()
				s.CurrentAction = "Queued..."
				s.mu.Unlock()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				hm.executeSubagentLoop(ctx, s, s.Prompt, false)
			}(sr)
		}
		wg.Wait()
	} else {
		for _, sr := range runs {
			go func(s *SubagentRun) {
				s.mu.Lock()
				s.CurrentAction = "Queued..."
				s.mu.Unlock()
				sem <- struct{}{}
				defer func() { <-sem }()
				hm.executeSubagentLoop(context.Background(), s, s.Prompt, false)
			}(sr)
		}
	}

	return runs
}

// ListSubagentRuns returns all subagent runs, optionally filtered by conversation ID.
func (hm *HarnessManager) ListSubagentRuns(convID string) []map[string]any {
	hm.subagentsMu.RLock()
	defer hm.subagentsMu.RUnlock()

	res := make([]map[string]any, 0, len(hm.subagentRuns))
	for _, sr := range hm.subagentRuns {
		if convID != "" && sr.ConvID != convID {
			continue
		}
		res = append(res, serializeSubagentRun(sr))
	}
	return res
}

// GetSubagentRun looks up a single subagent run by ID.
func (hm *HarnessManager) GetSubagentRun(subID string) (map[string]any, bool) {
	hm.subagentsMu.RLock()
	defer hm.subagentsMu.RUnlock()

	for _, sr := range hm.subagentRuns {
		if sr.ID == subID {
			return serializeSubagentRun(sr), true
		}
	}
	return nil, false
}

// SendSubagentMessage sends a follow-up prompt to a running or completed subagent.
func (hm *HarnessManager) SendSubagentMessage(ctx context.Context, subID, message, modelOverride string) (map[string]any, error) {
	hm.subagentsMu.RLock()
	var target *SubagentRun
	for _, sr := range hm.subagentRuns {
		if sr.ID == subID {
			target = sr
			break
		}
	}
	hm.subagentsMu.RUnlock()

	if target == nil {
		return nil, fmt.Errorf("subagent run '%s' not found", subID)
	}

	target.mu.Lock()
	if modelOverride != "" && modelOverride != "inherit" {
		target.Model = modelOverride
		if hm.settings != nil {
			target.Provider = llm.DetectProvider(modelOverride, hm.settings.Provider)
		}
	}
	target.mu.Unlock()

	go hm.executeSubagentLoop(context.Background(), target, message, true)
	return serializeSubagentRun(target), nil
}

// AbortSubagentRun cancels an in-progress subagent run.
func (hm *HarnessManager) AbortSubagentRun(subID string) map[string]any {
	hm.subagentsMu.RLock()
	var target *SubagentRun
	for _, sr := range hm.subagentRuns {
		if sr.ID == subID {
			target = sr
			break
		}
	}
	hm.subagentsMu.RUnlock()

	if target == nil {
		return map[string]any{
			"status":  "error",
			"message": fmt.Sprintf("subagent run '%s' not found", subID),
		}
	}

	target.mu.Lock()
	if target.CancelFunc != nil {
		target.CancelFunc()
	}
	target.Status = "aborted"
	target.CurrentAction = "Aborted"
	if !target.startedTime.IsZero() {
		target.ElapsedSec = time.Since(target.startedTime).Seconds()
	}
	target.mu.Unlock()

	return map[string]any{
		"status":   "ok",
		"subagent": serializeSubagentRun(target),
	}
}
