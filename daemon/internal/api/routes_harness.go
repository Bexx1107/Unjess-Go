package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/security"
	"unjess-daemon/internal/tools"
)

func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Harness.GetFullStatePayload())
}

func (s *Server) handleGetLive(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Harness.GetLiveTurnState())
}

func (s *Server) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	convID := r.URL.Query().Get("conv_id")
	if convID == "" {
		convID = r.URL.Query().Get("conversation_id")
	}
	if s.Harness == nil {
		writeError(w, http.StatusInternalServerError, "Harness not initialized")
		return
	}
	summary := s.Harness.GetUsageSummary(convID)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleGetContext(w http.ResponseWriter, r *http.Request) {
	convID := r.URL.Query().Get("conv_id")
	if convID == "" {
		convID = r.URL.Query().Get("conversation_id")
	}
	modelOverride := r.URL.Query().Get("model")
	if s.Harness == nil {
		writeError(w, http.StatusInternalServerError, "Harness not initialized")
		return
	}
	usage := s.Harness.GetContextUsageWithModel(convID, modelOverride)
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) handleAbort(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Harness.AbortTurn())
}

func (s *Server) handleUndoTurn(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	convID := fmt.Sprint(body["conv_id"])
	if convID == "<nil>" {
		convID = ""
	}
	turnID := fmt.Sprint(body["turn_id"])
	if turnID == "<nil>" {
		turnID = ""
	}
	turnIndex := -1
	if ti, ok := body["turn_index"]; ok && ti != nil {
		switch v := ti.(type) {
		case float64:
			turnIndex = int(v)
		case int:
			turnIndex = v
		case int64:
			turnIndex = int(v)
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				turnIndex = n
			}
		}
	}

	res, err := s.Harness.UndoToTurn(convID, turnID, turnIndex)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCreateConversation(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)

	title, _ := body["title"].(string)
	ws, _ := body["workspace"].(string)
	mode, _ := body["mode"].(string)

	res := s.Harness.CreateConversation(title, ws, mode)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteConversation(w http.ResponseWriter, r *http.Request) {
	convID := r.PathValue("id")
	if convID == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/conversations/")
		convID = strings.Trim(p, "/")
	}
	if convID == "" {
		writeError(w, http.StatusBadRequest, "conversation_id is required")
		return
	}
	res := s.Harness.DeleteConversation(convID)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBatchDeleteConversations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids cannot be empty")
		return
	}
	res := s.Harness.DeleteConversations(req.IDs)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleClearConversation(w http.ResponseWriter, r *http.Request) {
	convID := r.PathValue("id")
	if convID == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/conversations/")
		p = strings.TrimSuffix(p, "/clear")
		convID = strings.Trim(p, "/")
	}
	if convID == "" {
		writeError(w, http.StatusBadRequest, "conversation_id is required")
		return
	}
	res := s.Harness.ClearConversation(convID)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRenameConversation(w http.ResponseWriter, r *http.Request) {
	convID := r.PathValue("id")
	if convID == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/conversations/")
		p = strings.TrimSuffix(p, "/rename")
		convID = strings.Trim(p, "/")
	}
	if convID == "" {
		writeError(w, http.StatusBadRequest, "conversation_id is required")
		return
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	title, _ := body["title"].(string)
	res := s.Harness.RenameConversation(convID, title)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSetAgentMode(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	mode := ""
	if m, ok := body["agent_mode"].(string); ok && m != "" {
		mode = m
	} else if m, ok := body["mode"].(string); ok {
		mode = m
	}
	res := s.Harness.SetAgentMode(mode)

	var cavemanPtr *bool
	if cv, ok := body["caveman_mode"].(bool); ok {
		cavemanPtr = &cv
	}
	var ponytailPtr *bool
	if pv, ok := body["ponytail_mode"].(bool); ok {
		ponytailPtr = &pv
	}
	if cavemanPtr != nil || ponytailPtr != nil {
		modRes := s.Harness.SetPromptModifiers(cavemanPtr, ponytailPtr)
		for k, v := range modRes {
			if k != "status" {
				res[k] = v
			}
		}
	} else {
		liveSnap := s.Harness.GetLiveTurnState()
		res["caveman_mode"] = liveSnap["caveman_mode"]
		res["ponytail_mode"] = liveSnap["ponytail_mode"]
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleApproveCommand(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	approved, _ := body["approved"].(bool)
	switchToAutonomous, _ := body["switch_to_autonomous"].(bool)
	if modeStr, ok := body["agent_mode"].(string); ok && strings.EqualFold(modeStr, "autonomous") {
		switchToAutonomous = true
	} else if m, ok := body["mode"].(string); ok && strings.EqualFold(m, "autonomous") {
		switchToAutonomous = true
	}
	res := s.Harness.ResolveCommandApprovalWithMode(approved, switchToAutonomous)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleResolveQuestionApproval(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	skipped, _ := body["skipped"].(bool)
	var answersStr string
	if ans, ok := body["answers"].(string); ok {
		answersStr = ans
	} else if ansMap, ok := body["answers"].(map[string]any); ok {
		b, _ := json.Marshal(ansMap)
		answersStr = string(b)
	} else if ansList, ok := body["answers"].([]any); ok {
		var parts []string
		for _, a := range ansList {
			parts = append(parts, fmt.Sprint(a))
		}
		answersStr = strings.Join(parts, "\n")
	} else if a, ok := body["answer"].(string); ok {
		answersStr = a
	}
	res := s.Harness.ResolveQuestionApproval(answersStr, skipped)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleResolvePlanApproval(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	approved, _ := body["approved"].(bool)
	feedback, _ := body["feedback"].(string)
	res := s.Harness.ResolvePlanApproval(approved, feedback)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	// Max request body: 100MB for 4K images & attachments
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)

	var raw map[string]any
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}

	var req agent.ChatTurnRequest
	if p, ok := raw["prompt"].(string); ok && p != "" {
		req.Prompt = p
	} else if m, ok := raw["message"].(string); ok {
		req.Prompt = m
	}

	if c, ok := raw["conversation_id"].(string); ok {
		req.ConversationID = c
	}
	if m, ok := raw["model"].(string); ok {
		req.Model = m
	}
	if prv, ok := raw["provider"].(string); ok && prv != "" {
		req.Provider = prv
	}
	if ws, ok := raw["workspace"].(string); ok {
		req.Workspace = ws
	}
	if wf, ok := raw["workflow_id"].(string); ok {
		req.WorkflowID = wf
	}
	if a, ok := raw["agent_id"].(string); ok && a != "" {
		req.AgentID = a
	} else if sa, ok := raw["subagent_id"].(string); ok {
		req.AgentID = sa
	}
	if am, ok := raw["agent_mode"].(string); ok && am != "" {
		req.AgentMode = am
	} else if m, ok := raw["mode"].(string); ok {
		req.AgentMode = m
	}

	if re, ok := raw["reasoning_effort"].(string); ok && strings.TrimSpace(re) != "" {
		req.ReasoningEffort = strings.TrimSpace(re)
	} else if re, ok := raw["effort"].(string); ok && strings.TrimSpace(re) != "" {
		req.ReasoningEffort = strings.TrimSpace(re)
	}

	if cv, ok := raw["caveman_mode"].(bool); ok {
		req.CavemanMode = cv
		s.Harness.SetPromptModifiers(&cv, nil)
	}
	if pv, ok := raw["ponytail_mode"].(bool); ok {
		req.PonytailMode = pv
		s.Harness.SetPromptModifiers(nil, &pv)
	}

	if tMap, ok := raw["tools"].(map[string]any); ok {
		req.Tools = make(map[string]bool)
		for k, v := range tMap {
			if b, ok := v.(bool); ok {
				req.Tools[k] = b
			}
		}
	}

	if imgs, ok := raw["images"].([]any); ok {
		for _, it := range imgs {
			if m, ok := it.(map[string]any); ok {
				req.Images = append(req.Images, m)
			}
		}
	}
	if atts, ok := raw["attachments"].([]any); ok {
		for _, it := range atts {
			if m, ok := it.(map[string]any); ok {
				req.Attachments = append(req.Attachments, m)
			}
		}
	}

	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Prompt == "" && (len(req.Images) > 0 || len(req.Attachments) > 0) {
		req.Prompt = "Please analyze the attached file(s)/image(s)."
	}
	if req.Prompt == "" {
		writeError(w, http.StatusBadRequest, "prompt is required")
		return
	}

	// Use context.Background() as parent so an HTTP client/WebView2 socket timeout does not kill a long streaming LLM turn;
	// user cancellation is handled explicitly via POST /api/harness/abort (live.CancelFunc).
	res, err := s.Harness.RunAgentTurn(context.Background(), req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSecurityDuel(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	targetURL := getString(body, "target_url", "url")
	ws := getString(body, "workspace")
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	if strings.TrimSpace(ws) == "" {
		ws = "."
	}

	report, err := security.RunSecurityDuel(r.Context(), ws, targetURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("Security duel failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"report":           report,
		"summary_markdown": report.SummaryMarkdown,
	})
}

func findConvInState(state map[string]any, convID string) (map[string]any, string) {
	if state == nil {
		return nil, convID
	}
	resolved := strings.TrimSpace(convID)
	if resolved == "" {
		resolved, _ = state["active_conversation_id"].(string)
	}
	convs, _ := state["conversations"].([]any)
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			if id, _ := cm["id"].(string); id == resolved {
				return cm, resolved
			}
		}
	}
	return nil, resolved
}

func estimateConvContextTokens(conv map[string]any) (tokens int, compactedUpTo int) {
	if conv == nil {
		return 0, 0
	}
	compactedUpTo = getInt(conv, "compacted_up_to")
	summary, _ := conv["compacted_summary"].(string)
	chars := len(summary)
	turns, _ := conv["turns"].([]any)
	if compactedUpTo < 0 || compactedUpTo > len(turns) {
		compactedUpTo = 0
	}
	for i := compactedUpTo; i < len(turns); i++ {
		tm, ok := turns[i].(map[string]any)
		if !ok {
			continue
		}
		if txt, ok := tm["text"].(string); ok {
			chars += len(txt)
		}
		if th, ok := tm["thinking"].(string); ok {
			chars += len(th)
		}
		tcs, ok := tm["tool_calls"].([]any)
		if !ok {
			tcs, _ = tm["toolCalls"].([]any)
		}
		if len(tcs) > 0 {
			if b, err := json.Marshal(tcs); err == nil {
				chars += len(b)
			}
		}
	}
	return chars / 4, compactedUpTo
}

func (s *Server) handleCompact(w http.ResponseWriter, r *http.Request) {
	convID := r.PathValue("id")
	if convID == "" && strings.HasPrefix(r.URL.Path, "/api/harness/conversations/") && strings.HasSuffix(r.URL.Path, "/compact") {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/conversations/")
		p = strings.TrimSuffix(p, "/compact")
		convID = strings.Trim(p, "/")
	}
	if convID == "" {
		convID = r.URL.Query().Get("conv_id")
	}
	if convID == "" {
		convID = r.URL.Query().Get("conversation_id")
	}
	if convID == "" {
		convID = r.URL.Query().Get("id")
	}

	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if convID == "" {
		convID = getString(body, "conv_id", "conversation_id", "id")
	}

	beforeConv, resolvedID := findConvInState(s.Harness.GetFullStatePayload(), convID)
	beforeTokens, prevCompactedUpTo := estimateConvContextTokens(beforeConv)

	conv, err := s.Harness.CompactConversation(convID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	afterConv, afterResolvedID := findConvInState(s.Harness.GetFullStatePayload(), convID)
	if afterConv == nil {
		afterConv = conv
	}
	if afterResolvedID != "" {
		resolvedID = afterResolvedID
	}
	afterTokens, compactedUpTo := estimateConvContextTokens(afterConv)
	savedTokens := beforeTokens - afterTokens
	if savedTokens < 0 {
		savedTokens = 0
	}

	if convMode, ok := conv["compaction_mode"].(string); !ok || convMode == "" {
		if cm, ok := conv["compacted_mode"].(string); ok && cm != "" {
			conv["compaction_mode"] = cm
		}
	}
	compactionMode, _ := conv["compaction_mode"].(string)
	summaryLen := getInt(conv, "summary_len")
	if summaryLen == 0 {
		if sm, ok := afterConv["compacted_summary"].(string); ok {
			summaryLen = len(sm)
		}
	}
	resp := map[string]any{
		"status":          "ok",
		"conv_id":         resolvedID,
		"compacted":       compactedUpTo > prevCompactedUpTo,
		"before_tokens":   beforeTokens,
		"after_tokens":    afterTokens,
		"saved_tokens":    savedTokens,
		"compacted_up_to": compactedUpTo,
		"compaction_mode": compactionMode,
		"summary_len":     summaryLen,
		"conversation":    conv,
	}
	if b1Before := getInt(conv, "before_tokens"); b1Before > 0 {
		resp["before_tokens"] = b1Before
	}
	if b1After := getInt(conv, "after_tokens"); b1After > 0 {
		resp["after_tokens"] = b1After
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListBackgroundTasks(w http.ResponseWriter, r *http.Request) {
	tasks := tools.GetGlobalTaskManager().ListRunningTasks()
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"tasks":  tasks,
	})
}

func (s *Server) handleCancelBackgroundTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TaskID string `json:"task_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.TaskID) == "" {
		writeError(w, http.StatusBadRequest, "task_id is required")
		return
	}
	msg, err := tools.GetGlobalTaskManager().CancelTask(strings.TrimSpace(body.TaskID))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"message": msg,
		"tasks":   tools.GetGlobalTaskManager().ListRunningTasks(),
	})
}
