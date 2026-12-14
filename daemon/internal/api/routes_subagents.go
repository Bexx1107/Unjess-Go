package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) handleListSubagents(w http.ResponseWriter, r *http.Request) {
	convID := r.URL.Query().Get("conv_id")
	subs := s.Harness.ListSubagentRuns(convID)
	if subs == nil {
		subs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"subagents": subs,
	})
}

func (s *Server) handleSpawnSubagents(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	convID := fmt.Sprint(body["conv_id"])
	if convID == "" || convID == "<nil>" {
		convID = s.Harness.ActiveConversationID()
	}
	ws := fmt.Sprint(body["workspace"])
	if ws == "" || ws == "<nil>" {
		ws = s.Harness.ActiveWorkspace()
	}

	var specs []map[string]any
	if rawSub, ok := body["subagents"].([]any); ok {
		for _, item := range rawSub {
			if m, ok := item.(map[string]any); ok {
				specs = append(specs, m)
			}
		}
	} else if rawSubMap, ok := body["subagents"].([]map[string]any); ok {
		specs = rawSubMap
	} else if prompt, ok := body["prompt"].(string); ok && strings.TrimSpace(prompt) != "" {
		specs = append(specs, body)
	}

	if len(specs) == 0 {
		writeError(w, http.StatusBadRequest, "No subagent specifications provided")
		return
	}

	runs := s.Harness.SpawnSubagents(context.Background(), convID, ws, specs, false)
	serialized := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		serialized = append(serialized, s.Harness.SerializeSubagentRun(r))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"subagents": serialized,
	})
}

func (s *Server) handleGetSubagent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/subagents/")
		id = strings.Trim(p, "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "subagent id is required")
		return
	}
	sub, found := s.Harness.GetSubagentRun(id)
	if !found {
		writeError(w, http.StatusNotFound, fmt.Sprintf("subagent '%s' not found", id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"subagent": sub,
	})
}

func (s *Server) handleMessageSubagent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/subagents/")
		p = strings.TrimSuffix(p, "/message")
		id = strings.Trim(p, "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "subagent id is required")
		return
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	message := strings.TrimSpace(fmt.Sprint(body["message"]))
	if message == "" || message == "<nil>" {
		message = strings.TrimSpace(fmt.Sprint(body["prompt"]))
	}
	if message == "" || message == "<nil>" {
		writeError(w, http.StatusBadRequest, "message or prompt is required")
		return
	}
	modelOverride := strings.TrimSpace(fmt.Sprint(body["model"]))
	if modelOverride == "<nil>" {
		modelOverride = ""
	}

	sub, err := s.Harness.SendSubagentMessage(r.Context(), id, message, modelOverride)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"subagent": sub,
	})
}

func (s *Server) handleAbortSubagent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/subagents/")
		p = strings.TrimSuffix(p, "/abort")
		id = strings.Trim(p, "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "subagent id is required")
		return
	}
	res := s.Harness.AbortSubagentRun(id)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleApproveSubagents(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	approved, _ := body["approved"].(bool)
	var specs []map[string]any
	if rawSpecs, ok := body["specs"].([]any); ok {
		for _, item := range rawSpecs {
			if m, ok := item.(map[string]any); ok {
				specs = append(specs, m)
			}
		}
	} else if rawSpecsMap, ok := body["specs"].([]map[string]any); ok {
		specs = rawSpecsMap
	}

	res := s.Harness.ResolveSubagentApproval(specs, approved)
	writeJSON(w, http.StatusOK, res)
}
