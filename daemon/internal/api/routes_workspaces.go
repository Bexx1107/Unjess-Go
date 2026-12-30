package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"unjess-daemon/internal/workspace"
)

func (s *Server) handleAddWorkspace(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	wsPath, _ := body["path"].(string)
	if wsPath == "" {
		wsPath, _ = body["name"].(string)
	}
	wsPath = strings.TrimSpace(wsPath)
	if wsPath == "" {
		writeError(w, http.StatusBadRequest, "path or name is required")
		return
	}
	name, _ := body["name"].(string)
	res, err := s.Harness.AddWorkspace(wsPath, name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRemoveWorkspace(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	wsPath, _ := body["path"].(string)
	if wsPath == "" {
		wsPath, _ = body["workspace"].(string)
	}
	if wsPath == "" {
		wsPath, _ = body["id"].(string)
	}
	if wsPath == "" {
		wsPath, _ = body["name"].(string)
	}
	if wsPath == "" {
		wsPath = r.URL.Query().Get("path")
	}
	if wsPath == "" {
		wsPath = r.URL.Query().Get("workspace")
	}
	wsPath = strings.TrimSpace(wsPath)
	if wsPath == "" {
		writeError(w, http.StatusBadRequest, "workspace path or id is required")
		return
	}
	res := s.Harness.RemoveWorkspace(wsPath)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSelectWorkspace(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	wsPath, _ := body["workspace"].(string)
	if wsPath == "" {
		wsPath, _ = body["path"].(string)
	}
	if wsPath == "" {
		wsPath, _ = body["name"].(string)
	}
	wsPath = strings.TrimSpace(wsPath)
	if wsPath == "" {
		writeError(w, http.StatusBadRequest, "workspace path is required")
		return
	}
	res, err := s.Harness.SelectWorkspace(wsPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRenameWorkspace(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	target, _ := body["path"].(string)
	if target == "" {
		target, _ = body["id"].(string)
	}
	if target == "" {
		target, _ = body["workspace"].(string)
	}
	newName, _ := body["name"].(string)
	res, err := s.Harness.RenameWorkspace(target, newName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSetWorkspaceGroup(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	target, _ := body["path"].(string)
	if target == "" {
		target, _ = body["id"].(string)
	}
	if target == "" {
		target, _ = body["workspace"].(string)
	}
	group, _ := body["group"].(string)
	res, err := s.Harness.SetWorkspaceGroup(target, group)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCreateWorkspaceGroup(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	name, _ := body["name"].(string)
	res, err := s.Harness.CreateWorkspaceGroup(name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRenameWorkspaceGroup(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	oldName, _ := body["old_name"].(string)
	newName, _ := body["new_name"].(string)
	res, err := s.Harness.RenameWorkspaceGroup(oldName, newName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteWorkspaceGroup(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	name, _ := body["name"].(string)
	if name == "" {
		name = r.URL.Query().Get("name")
	}
	res, err := s.Harness.DeleteWorkspaceGroup(name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleReorderWorkspaces(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.Harness.ReorderWorkspaces(body.Paths))
}

func (s *Server) handleReorderWorkspaceGroups(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Groups []string `json:"groups"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.Harness.ReorderWorkspaceGroups(body.Groups))
}

func (s *Server) handleBrowseWorkspace(w http.ResponseWriter, r *http.Request) {
	chosen, err := workspace.BrowseNativeFolder()
	if err != nil || strings.TrimSpace(chosen) == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "cancelled",
			"path":   "",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"path":   chosen,
	})
}

func (s *Server) handleRelocateWorkspace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Target  string `json:"target"`
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	target := strings.TrimSpace(req.Target)
	if target == "" {
		target = strings.TrimSpace(req.OldPath)
	}
	if target == "" || strings.TrimSpace(req.NewPath) == "" {
		writeError(w, http.StatusBadRequest, "target and new_path are required")
		return
	}

	res, err := s.Harness.RelocateWorkspace(target, req.NewPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if s.Scheduler != nil {
		oldP, _ := res["old_path"].(string)
		newP, _ := res["new_path"].(string)
		res["moved_schedules"] = s.Scheduler.RelocateWorkspace(oldP, newP)
	}
	writeJSON(w, http.StatusOK, res)
}
