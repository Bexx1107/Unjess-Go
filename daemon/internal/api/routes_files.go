package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
	"unjess-daemon/internal/worktree"
)

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Query().Get("workspace")
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	if strings.TrimSpace(ws) == "" {
		ws = "."
	}
	files := workspace.ListWorkspaceFiles(ws, 400)
	gitInfo := workspace.GetGitInfo(ws)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"workspace": ws,
		"files":     files,
		"git_info":  gitInfo,
	})
}

func (s *Server) handleReadFile(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Query().Get("workspace")
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	safePath, err := workspace.ResolveSafePath(ws, relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data, err := os.ReadFile(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("File not found: %s", relPath))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    relPath,
		"content": string(data),
		"size":    len(data),
	})
}

func (s *Server) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	relPath, _ := body["path"].(string)
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	content, _ := body["content"].(string)
	safePath, err := workspace.ResolveSafePath(ws, relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(safePath), 0755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(safePath, []byte(content), 0644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"path":   relPath,
		"size":   len(content),
	})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)

	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" {
		ws = r.URL.Query().Get("workspace")
	}
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	relPath, _ := body["path"].(string)
	if strings.TrimSpace(relPath) == "" {
		relPath = r.URL.Query().Get("path")
	}
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	safePath, err := workspace.ResolveSafePath(ws, relPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.RemoveAll(safePath); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "deleted",
		"path":   relPath,
	})
}

func (s *Server) handleRawFile(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Query().Get("workspace")
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		relPath = "index.html"
	}
	safePath, err := workspace.ResolveSafePath(ws, relPath)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(fmt.Sprintf("<h3>Access denied: %v</h3>", err)))
		return
	}
	fi, err := os.Stat(safePath)
	if err != nil || fi.IsDir() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(fmt.Sprintf("<h3>File not found in workspace: %s</h3>", relPath)))
		return
	}
	data, err := os.ReadFile(safePath)
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(fmt.Sprintf("<h3>Error reading file: %v</h3>", err)))
		return
	}
	contentType := getMimeType(safePath, data)
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleExec(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	cmd, _ := body["command"].(string)
	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	if strings.TrimSpace(ws) == "" {
		ws = "."
	}
	timeout := s.Settings.CommandTimeout
	if timeout <= 0 {
		timeout = 120
	}
	executor := tools.NewToolExecutor(ws, timeout)
	if s.Settings != nil && s.Settings.StrictWorkspaceSandbox {
		executor.StrictWorkspaceSandbox = true
	}
	out, success := executor.Execute(r.Context(), "run_command", map[string]any{"command": cmd})
	rc := 0
	if !success {
		rc = 1
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"command":    cmd,
		"stdout":     out,
		"stderr":     "",
		"output":     out,
		"returncode": rc,
		"cwd":        ws,
	})
}

// -----------------------------------------------------------------------------
// v2.1.0 Handlers (Revert Hunk, Watchdog, Custom Tools, Security Duel, Compact)
// -----------------------------------------------------------------------------

func (s *Server) handleRevertHunk(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	relPath := getString(body, "path", "file_path", "file")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, http.StatusBadRequest, "Missing required field: path")
		return
	}
	diffText := getString(body, "diff", "diff_text")
	hunkIndex := getInt(body, "hunk_index")

	ws := s.Harness.ActiveWorkspace()
	if ws == "" {
		ws = "."
	}

	updatedDiff, err := worktree.RevertHunkInFile(ws, relPath, hunkIndex, diffText)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Failed to revert hunk: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"path":            relPath,
		"hunk_index":      hunkIndex,
		"updated_diff":    updatedDiff,
		"workspace_files": workspace.ListWorkspaceFiles(ws, 400),
		"git_info":        workspace.GetGitInfo(ws),
	})
}
