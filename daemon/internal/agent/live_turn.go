package agent

import (
	"time"
	"unjess-daemon/internal/tools"
)

// GetLiveTurnState returns the streaming state for GET /api/harness/live.
func (hm *HarnessManager) GetLiveTurnState() map[string]any {
	// Snapshot hm.mu fields BEFORE acquiring hm.liveMu to enforce strict lock ordering (no cross-lock nesting).
	hm.mu.RLock()
	defaultMode := hm.agentMode
	if defaultMode == "" {
		if hm.settings != nil && hm.settings.ConfirmCommands {
			defaultMode = "Supervised"
		} else {
			defaultMode = "Autonomous"
		}
	}
	baseCaveman := hm.cavemanMode
	basePonytail := hm.ponytailMode
	hm.mu.RUnlock()

	hm.liveMu.RLock()
	defer hm.liveMu.RUnlock()

	lt := hm.liveTurn
	if lt == nil {
		return map[string]any{
			"status":        "ok",
			"running":       false,
			"agent_mode":    defaultMode,
			"caveman_mode":  baseCaveman,
			"ponytail_mode": basePonytail,
		}
	}

	var toolCalls []tools.ToolCallRecord
	var filesTouched []tools.FileTouch
	var diffs []tools.FileDiff
	if lt.Executor != nil {
		toolCalls, filesTouched, diffs = lt.Executor.Snapshot()
	} else {
		toolCalls = lt.ToolCalls
		filesTouched = lt.FilesTouched
		diffs = lt.Diffs
	}
	if toolCalls == nil {
		toolCalls = make([]tools.ToolCallRecord, 0)
	}
	now := time.Now()
	slimToolCalls := make([]tools.ToolCallRecord, len(toolCalls))
	for i := range toolCalls {
		tc := toolCalls[i]
		if tc.Status == "running" && tc.StartedAt > 0 && tc.DurationSec == 0 {
			d := now.Sub(time.Unix(tc.StartedAt, 0)).Seconds()
			if d < 0 {
				d = 0
			}
			tc.DurationSec = d
		}
		// Keep live polling payload lightweight (full tool results are preserved in the final turn)
		if len(tc.Result) > 2000 {
			tc.Result = tc.Result[:2000] + "\n... [live preview truncated]"
		}
		if len(tc.Arguments) > 0 {
			slimArgs := make(map[string]any, len(tc.Arguments))
			for k, v := range tc.Arguments {
				if sv, ok := v.(string); ok && len(sv) > 1000 {
					slimArgs[k] = sv[:1000] + "... [truncated]"
				} else {
					slimArgs[k] = v
				}
			}
			tc.Arguments = slimArgs
		}
		slimToolCalls[i] = tc
	}
	toolCalls = slimToolCalls
	if filesTouched == nil {
		filesTouched = make([]tools.FileTouch, 0)
	}
	if diffs == nil {
		diffs = make([]tools.FileDiff, 0)
	} else if len(diffs) > 0 {
		slimDiffs := make([]tools.FileDiff, len(diffs))
		for i, d := range diffs {
			if len(d.Diff) > 3000 {
				d.Diff = d.Diff[:3000] + "\n... [live diff truncated]"
			}
			slimDiffs[i] = d
		}
		diffs = slimDiffs
	}

	planningSteps := make([]map[string]any, 0, len(lt.PlanningSteps))
	stepCount := len(lt.PlanningSteps)
	for idx, st := range lt.PlanningSteps {
		cp := make(map[string]any, len(st)+1)
		for k, v := range st {
			if k == "detail" {
				// Keep detail only on the newest 2 steps during live polling and cap at 2KB
				if idx < stepCount-2 {
					continue
				}
				if sv, ok := v.(string); ok && len(sv) > 2000 {
					cp[k] = "... [earlier detail truncated]\n" + sv[len(sv)-2000:]
					continue
				}
			}
			cp[k] = v
		}
		if cp["status"] == "running" {
			if ms, ok := cp["started_ms"].(int64); ok && ms > 0 {
				d := float64(now.UnixMilli()-ms) / 1000.0
				if d < 0 {
					d = 0
				}
				cp["duration_s"] = d
			} else if sec, ok := cp["started_at"].(int64); ok && sec > 0 {
				d := now.Sub(time.Unix(sec, 0)).Seconds()
				if d < 0 {
					d = 0
				}
				cp["duration_s"] = d
			}
		}
		planningSteps = append(planningSteps, cp)
	}

	var serializedSubagents []map[string]any
	if lt.Subagents != nil {
		serializedSubagents = make([]map[string]any, 0, len(lt.Subagents))
		for _, sr := range lt.Subagents {
			serializedSubagents = append(serializedSubagents, serializeSubagentRun(sr))
		}
	} else {
		serializedSubagents = make([]map[string]any, 0)
	}

	var pendingAppr any
	if lt.PendingSubagentApproval != nil {
		pendingAppr = lt.PendingSubagentApproval
	}

	var pendingCmdAppr any
	if lt.PendingCommandApproval != nil {
		pendingCmdAppr = lt.PendingCommandApproval
	}

	var pendingQuestion any
	if lt.PendingQuestion != nil {
		pendingQuestion = lt.PendingQuestion
	}

	var pendingPlan any
	if lt.PendingPlan != nil {
		pendingPlan = lt.PendingPlan
	}

	elapsedS := now.Sub(lt.StartedAt).Seconds()
	agentMode := defaultMode
	if lt.AgentMode != "" {
		agentMode = lt.AgentMode
	}

	cavemanMode := baseCaveman
	ponytailMode := basePonytail
	if lt.CavemanMode {
		cavemanMode = true
	}
	if lt.PonytailMode {
		ponytailMode = true
	}

	liveThinking := lt.Thinking
	if len(liveThinking) > 12000 {
		liveThinking = "... [earlier thinking preserved in final turn]\n" + liveThinking[len(liveThinking)-12000:]
	}

	return map[string]any{
		"status":                    "ok",
		"running":                   lt.Running,
		"conv_id":                   lt.ConvID,
		"model":                     lt.Model,
		"provider":                  lt.Provider,
		"context_tokens":            lt.ContextTokens,
		"context_limit":             lt.ContextLimit,
		"auto_compact_budget":       lt.AutoCompactBudget,
		"cliff_tokens":              lt.CliffTokens,
		"system_prompt_tokens":      lt.SystemPromptTokens,
		"tool_schema_tokens":        lt.ToolSchemaTokens,
		"memory_tokens":             lt.MemoryTokens,
		"mcp_eager_count":           lt.MCPEagerCount,
		"mcp_lazy_count":            lt.MCPLazyCount,
		"compaction_mode":           lt.CompactionMode,
		"compaction_fallback":       lt.CompactionFallback,
		"auto_compact_count":        lt.AutoCompactCount,
		"agent_mode":                agentMode,
		"reasoning_effort":          lt.ReasoningEffort,
		"caveman_mode":              cavemanMode,
		"ponytail_mode":             ponytailMode,
		"started_at":                lt.StartedAt.Unix(),
		"elapsed_s":                 elapsedS,
		"thinking":                  liveThinking,
		"text":                      lt.Text,
		"planningSteps":             planningSteps,
		"planning_steps":            planningSteps,
		"toolCalls":                 toolCalls,
		"tool_calls":                toolCalls,
		"filesCreated":              filesTouched,
		"files_touched":             filesTouched,
		"diffs":                     diffs,
		"subagents":                 serializedSubagents,
		"pending_subagent_approval": pendingAppr,
		"pending_command_approval":  pendingCmdAppr,
		"pending_question":          pendingQuestion,
		"pending_plan":              pendingPlan,
		"plan_approved":             lt.PlanApproved,
		"aborted":                   lt.Aborted,
	}
}

// SetLiveTurnForTest sets liveTurn for testing purposes.
func (hm *HarnessManager) SetLiveTurnForTest(lt *LiveTurn) {
	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()
	hm.liveTurn = lt
}
