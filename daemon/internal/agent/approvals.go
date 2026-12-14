package agent

import (
	"strings"
)

// ResolveSubagentApproval resolves a pending user approval for spawning subagents.
func (hm *HarnessManager) ResolveSubagentApproval(specs []map[string]any, approved bool) map[string]any {
	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()

	lt := hm.liveTurn
	if lt == nil || lt.PendingSubagentApproval == nil || lt.SubagentApprovalCh == nil {
		return map[string]any{
			"status":  "error",
			"message": "No pending subagent approval",
		}
	}

	ch := lt.SubagentApprovalCh
	lt.PendingSubagentApproval = nil
	lt.SubagentApprovalCh = nil

	if !approved {
		select {
		case ch <- nil:
		default:
		}
	} else {
		select {
		case ch <- specs:
		default:
		}
	}

	return map[string]any{
		"status":   "ok",
		"approved": approved,
	}
}

// ResolveCommandApproval resolves a pending user approval for executing a command in Supervised mode.
func (hm *HarnessManager) ResolveCommandApproval(approved bool) map[string]any {
	return hm.ResolveCommandApprovalWithMode(approved, false)
}

// ResolveCommandApprovalWithMode resolves a pending command approval and optionally switches the agent to Autonomous mode.
func (hm *HarnessManager) ResolveCommandApprovalWithMode(approved bool, switchToAutonomous bool) map[string]any {
	if switchToAutonomous {
		hm.SetAgentMode("Autonomous")
		return map[string]any{
			"status":     "ok",
			"approved":   true,
			"agent_mode": "Autonomous",
		}
	}

	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()

	lt := hm.liveTurn
	if lt == nil || lt.PendingCommandApproval == nil || lt.CommandApprovalCh == nil {
		return map[string]any{
			"status":  "error",
			"message": "No pending command approval",
		}
	}

	ch := lt.CommandApprovalCh
	lt.PendingCommandApproval = nil
	lt.CommandApprovalCh = nil

	select {
	case ch <- approved:
	default:
	}

	return map[string]any{
		"status":   "ok",
		"approved": approved,
	}
}

// ResolveQuestionApproval resolves a pending interactive question requiring user choice/answer.
func (hm *HarnessManager) ResolveQuestionApproval(answers string, skipped bool) map[string]any {
	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()

	lt := hm.liveTurn
	if lt == nil || lt.PendingQuestion == nil || lt.QuestionAnswerCh == nil {
		return map[string]any{
			"status":  "error",
			"message": "No pending question approval",
		}
	}

	ch := lt.QuestionAnswerCh
	lt.PendingQuestion = nil
	lt.QuestionAnswerCh = nil

	ans := strings.TrimSpace(answers)
	if skipped && ans == "" {
		ans = "[User skipped answering this question. Proceed with best judgment.]"
	}

	select {
	case ch <- ans:
	default:
	}

	return map[string]any{
		"status":  "ok",
		"answers": ans,
		"skipped": skipped,
	}
}

// ResolvePlanApproval resolves a pending plan proposal approval or feedback.
func (hm *HarnessManager) ResolvePlanApproval(approved bool, feedback string) map[string]any {
	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()

	lt := hm.liveTurn
	if lt == nil || lt.PendingPlan == nil || lt.PlanApprovalCh == nil {
		return map[string]any{
			"status":  "error",
			"message": "No pending plan approval",
		}
	}

	ch := lt.PlanApprovalCh
	lt.PendingPlan = nil
	lt.PlanApprovalCh = nil

	if approved {
		lt.PlanApproved = true
	}

	res := map[string]any{
		"approved": approved,
		"feedback": strings.TrimSpace(feedback),
	}

	select {
	case ch <- res:
	default:
	}

	return map[string]any{
		"status":   "ok",
		"approved": approved,
		"feedback": feedback,
	}
}
