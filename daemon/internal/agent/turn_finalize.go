package agent

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

type turnFinalizeParams struct {
	conv                  map[string]any
	convID                string
	wsPath                string
	req                   ChatTurnRequest
	live                  *LiveTurn
	executor              *tools.ToolExecutor
	model                 string
	provider              string
	activeEffort          string
	activeCaveman         bool
	activePonytail        bool
	systemPrompt          string
	toolDefs              []map[string]any
	messages              []llm.Message
	finalAssistantText    string
	lastCommentary        string
	loopErr               error
	totalTokensIn         int
	totalTokensOut        int
	totalCacheReadTokens  int
	totalCacheWriteTokens int
	lastCompactionMode    string
	autoCompactsThisTurn  int
	modelLimit            int
	autoCompactBudget     int
	cliffTokens           int
}

func drainVisionAttachmentMessage(executor *tools.ToolExecutor) (llm.Message, bool) {
	visionItems := executor.DrainVisionImages()
	if len(visionItems) == 0 {
		return llm.Message{}, false
	}
	var atts []llm.ImageAttachment
	var names []string
	for _, item := range visionItems {
		rawURI := item.DataURI
		mimeType := "image/jpeg"
		cleanData := rawURI
		if commaIdx := strings.Index(cleanData, ","); commaIdx != -1 && strings.HasPrefix(cleanData, "data:") {
			header := cleanData[5:commaIdx]
			if semiIdx := strings.Index(header, ";"); semiIdx != -1 {
				mimeType = header[:semiIdx]
			}
			cleanData = cleanData[commaIdx+1:]
		}
		atts = append(atts, llm.ImageAttachment{
			Name:     item.Name,
			MimeType: mimeType,
			Data:     cleanData,
		})
		names = append(names, item.Name)
	}
	return llm.Message{
		Role:    "user",
		Content: fmt.Sprintf("Attached %d image(s) for Vision inspection (%s):", len(atts), strings.Join(names, ", ")),
		Images:  atts,
	}, true
}

func (hm *HarnessManager) finalizeAgentTurn(p turnFinalizeParams) map[string]any {
	finalAssistantText := p.finalAssistantText
	if finalAssistantText == "" && p.lastCommentary != "" && p.loopErr == nil {
		finalAssistantText = p.lastCommentary
	}
	if p.loopErr != nil && finalAssistantText == "" {
		finalAssistantText = fmt.Sprintf("[ERROR] **Execution Error (`%s`)**: %v\n\nPlease verify your model selection and API key / Ollama URL in **Settings**.", p.model, p.loopErr)
	}

	hm.liveMu.RLock()
	planningSteps := make([]map[string]any, 0, len(p.live.PlanningSteps))
	for _, st := range p.live.PlanningSteps {
		cp := make(map[string]any, len(st))
		for k, v := range st {
			cp[k] = v
		}
		if cp["status"] == "running" {
			cp["status"] = "completed"
		}
		planningSteps = append(planningSteps, cp)
	}
	liveThinking := p.live.Thinking
	liveStartedAt := p.live.StartedAt
	liveContextTokens := p.live.ContextTokens
	subagentsCopy := make([]*SubagentRun, len(p.live.Subagents))
	copy(subagentsCopy, p.live.Subagents)
	hm.liveMu.RUnlock()

	toolCallsSnap, filesTouchedSnap, diffsSnap := p.executor.Snapshot()

	normalizedFiles := make([]map[string]any, 0, len(filesTouchedSnap))
	seenPaths := make(map[string]bool)
	for _, f := range filesTouchedSnap {
		relPath := f.Path
		if filepath.IsAbs(relPath) {
			if rel, err := filepath.Rel(p.wsPath, relPath); err == nil {
				relPath = rel
			}
		}
		relPath = filepath.ToSlash(relPath)
		if !seenPaths[relPath] {
			seenPaths[relPath] = true
			normalizedFiles = append(normalizedFiles, map[string]any{
				"path":   relPath,
				"action": f.Action,
				"isDir":  f.IsDir,
			})
		}
	}

	turnSubagents := make([]map[string]any, 0, len(subagentsCopy))
	for _, sr := range subagentsCopy {
		turnSubagents = append(turnSubagents, serializeSubagentRun(sr))
	}

	elapsedS := time.Since(liveStartedAt).Seconds()
	recInputTokens := p.totalTokensIn
	recOutputTokens := p.totalTokensOut
	if recInputTokens == 0 {
		recInputTokens = estimateFullTurnTokens(p.systemPrompt, p.toolDefs, p.messages, p.provider, p.model)
		if recInputTokens < 10 {
			recInputTokens = 10
		}
	}
	if recOutputTokens == 0 {
		recOutputTokens = (len(finalAssistantText) + len(liveThinking)) / 4
		if recOutputTokens < 5 {
			recOutputTokens = 5
		}
	}
	turnCost, turnCacheSaved, _, _ := EstimateModelCostWithCacheUSD(p.model, p.provider, recInputTokens, recOutputTokens, p.totalCacheReadTokens, p.totalCacheWriteTokens)

	stats := map[string]any{
		"tokens_in":           p.totalTokensIn,
		"tokens_out":          p.totalTokensOut,
		"cache_read_tokens":   p.totalCacheReadTokens,
		"cache_write_tokens":  p.totalCacheWriteTokens,
		"total_tokens":        p.totalTokensIn + p.totalTokensOut,
		"cost_usd":            turnCost,
		"cache_saved_usd":     turnCacheSaved,
		"elapsed_s":           elapsedS,
		"context_tokens":      liveContextTokens,
		"context_limit":       p.modelLimit,
		"auto_compact_budget": p.autoCompactBudget,
		"cliff_tokens":        p.cliffTokens,
		"compaction_mode":     p.lastCompactionMode,
		"auto_compact_count":  p.autoCompactsThisTurn,
	}

	assistantTurn := map[string]any{
		"id":               "turn_" + generateID(8),
		"role":             "agent",
		"timestamp":        time.Now().Format("15:04"),
		"model":            p.model,
		"provider":         p.provider,
		"reasoning_effort": p.activeEffort,
		"caveman_mode":     p.activeCaveman,
		"ponytail_mode":    p.activePonytail,
		"planningSteps":    planningSteps,
		"toolCalls":        toolCallsSnap,
		"filesCreated":     normalizedFiles,
		"diffs":            diffsSnap,
		"snapshots":        p.executor.Snapshots,
		"subagents":        turnSubagents,
		"thinking":         liveThinking,
		"text":             finalAssistantText,
		"elapsed_s":        elapsedS,
		"stats":            stats,
	}
	if p.lastCompactionMode != "" {
		assistantTurn["compaction_mode"] = p.lastCompactionMode
	}
	compactTurnInPlace(assistantTurn)

	hm.mu.Lock()
	turns, _ := p.conv["turns"].([]any)
	p.conv["turns"] = append(turns, assistantTurn)

	msgs, _ := p.conv["messages"].([]any)
	msgs = append(msgs, map[string]any{"role": "user", "content": p.req.Prompt})
	if finalAssistantText != "" {
		msgs = append(msgs, map[string]any{"role": "assistant", "content": finalAssistantText})
	}
	p.conv["messages"] = msgs
	p.conv["model"] = p.model
	p.conv["updated_at"] = time.Now().Unix()

	curTokens, _ := hm.state["total_tokens"].(float64)
	if curTokens == 0 {
		if it, ok := hm.state["total_tokens"].(int); ok {
			curTokens = float64(it)
		}
	}
	hm.state["total_tokens"] = int(curTokens) + p.totalTokensIn + p.totalTokensOut

	if p.req.AgentID != "" {
		agents, _ := hm.state["custom_agents"].([]any)
		for _, a := range agents {
			if am, ok := a.(map[string]any); ok && am["id"] == p.req.AgentID {
				am["status"] = "idle"
				am["current_task"] = fmt.Sprintf("Last completed: %s", p.req.Prompt)
				subLogs, _ := am["logs"].([]any)
				subLogs = append([]any{
					map[string]any{
						"time":  time.Now().Format("15:04:05"),
						"event": fmt.Sprintf("Finished task (%d tool calls, %d files touched).", len(toolCallsSnap), len(normalizedFiles)),
					},
				}, subLogs...)
				am["logs"] = subLogs
				break
			}
		}
	}

	_ = hm.saveStateLocked()
	hm.mu.Unlock()

	// Strict lock ordering: ALWAYS call RecordUsage (usageLedgerMu) AFTER releasing hm.mu!
	hm.RecordUsage(UsageRecord{
		ID:               "use_" + generateID(8),
		Timestamp:        time.Now().Unix(),
		ConvID:           p.convID,
		Workspace:        p.wsPath,
		Model:            p.model,
		Provider:         p.provider,
		InputTokens:      recInputTokens,
		OutputTokens:     recOutputTokens,
		CacheReadTokens:  p.totalCacheReadTokens,
		CacheWriteTokens: p.totalCacheWriteTokens,
		TotalTokens:      recInputTokens + recOutputTokens,
		CostUSD:          turnCost,
		CacheSavedUSD:    turnCacheSaved,
	})

	status := "ok"
	if p.loopErr != nil && finalAssistantText == "" {
		status = "error"
	}

	return map[string]any{
		"status":          status,
		"turn":            assistantTurn,
		"conversation":    slimConversationForClient(p.conv),
		"workspace_files": workspace.ListWorkspaceFiles(p.wsPath, 400),
		"git_info":        workspace.GetGitInfo(p.wsPath),
		"stats":           stats,
	}
}
