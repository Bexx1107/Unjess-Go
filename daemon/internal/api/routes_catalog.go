package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/scheduler"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
)

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	workflows := s.Harness.ListWorkflows()
	if workflows == nil {
		workflows = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"workflows": workflows,
	})
}

func (s *Server) handleSaveWorkflow(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	res := s.Harness.SaveWorkflow(body)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/workflows/")
		id = strings.Trim(p, "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "workflow id is required")
		return
	}
	res := s.Harness.DeleteWorkflow(id)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	agentsList := s.Harness.ListAgents()
	if agentsList == nil {
		agentsList = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"agents": agentsList,
	})
}

func (s *Server) handleSaveAgent(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	res := s.Harness.SaveAgent(body)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/agents/")
		id = strings.Trim(p, "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "agent id is required")
		return
	}
	res := s.Harness.DeleteAgent(id)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRunAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/agents/")
		p = strings.TrimSuffix(p, "/run")
		id = strings.Trim(p, "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "agent id is required")
		return
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	prompt, _ := body["prompt"].(string)
	if prompt == "" {
		prompt, _ = body["task"].(string)
	}
	model, _ := body["model"].(string)
	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}

	res, err := s.Harness.RunSubagentTask(r.Context(), id, prompt, model, ws)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func cleanEagerTools(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func serializeMCPServer(cfg mcp.ServerConfig) map[string]any {
	args := cfg.Args
	if args == nil {
		args = []string{}
	}
	env := cfg.Env
	if env == nil {
		env = map[string]string{}
	}
	headers := cfg.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	m := map[string]any{
		"name":        cfg.Name,
		"command":     cfg.Command,
		"args":        args,
		"env":         env,
		"headers":     headers,
		"enabled":     cfg.Enabled,
		"eager":       cfg.Eager,
		"eager_tools": cleanEagerTools(cfg.EagerTools),
	}
	if cfg.Cwd != "" {
		m["cwd"] = cfg.Cwd
	}
	if cfg.URL != "" {
		m["url"] = cfg.URL
	}
	if cfg.Description != "" {
		m["description"] = cfg.Description
	}
	return m
}

func (s *Server) handleListMCP(w http.ResponseWriter, r *http.Request) {
	servers, err := mcp.ListMCPServers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	serialized := make([]map[string]any, 0, len(servers))
	for _, cfg := range servers {
		serialized = append(serialized, serializeMCPServer(cfg))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"servers": serialized,
		"presets": mcp.MCPPresets,
	})
}

func (s *Server) handleSaveMCP(w http.ResponseWriter, r *http.Request) {
	var cfg mcp.ServerConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	cfg.Name = strings.TrimSpace(cfg.Name)
	if cfg.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	cfg.EagerTools = cleanEagerTools(cfg.EagerTools)
	if err := mcp.SaveMCPServer(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"server": serializeMCPServer(cfg),
	})
}

func (s *Server) handleMCPSummaries(w http.ResponseWriter, r *http.Request) {
	cfgs, err := mcp.LoadMCPConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ws := ""
	if s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	// Note: HarnessManager does not yet expose a live MCP() accessor; construct an
	// in-memory manager from persisted configs (no subprocesses spawned) to reuse
	// the canonical ServerSummaries() formatting and eager flags.
	mgr := mcp.NewManagerWithConfig(cfgs, ws)
	summaries := mgr.ServerSummaries()
	if summaries == nil {
		summaries = []mcp.ServerSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"servers": summaries,
	})
}

func (s *Server) handleToggleMCPEager(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string    `json:"name"`
		Eager      *bool     `json:"eager"`
		EagerTools *[]string `json:"eager_tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.Eager == nil && req.EagerTools == nil {
		writeError(w, http.StatusBadRequest, "eager or eager_tools is required")
		return
	}
	cfgs, err := mcp.LoadMCPConfig()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg, ok := cfgs[name]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("MCP server %q not found", name))
		return
	}
	cfg.Name = name
	if req.Eager != nil {
		cfg.Eager = *req.Eager
	}
	if req.EagerTools != nil {
		cfg.EagerTools = cleanEagerTools(*req.EagerTools)
	}
	if err := mcp.SaveMCPServer(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"server": serializeMCPServer(cfg),
	})
}

func (s *Server) handleDeleteMCP(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/mcp/")
		name = strings.Trim(p, "/")
	}
	if name == "" {
		name = r.URL.Query().Get("name")
	}
	if name == "" && r.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			name, _ = body["name"].(string)
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := mcp.DeleteMCPServer(name); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"deleted": name,
	})
}

func (s *Server) handleRefreshMCP(w http.ResponseWriter, r *http.Request) {
	res := mcp.RefreshMCPTools()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Query().Get("workspace")
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	skillList := skills.DiscoverSkills(ws)
	if skillList == nil {
		skillList = []skills.SkillInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"skills": skillList,
	})
}

func (s *Server) handleSaveSkill(w http.ResponseWriter, r *http.Request) {
	var raw map[string]any
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	var req skills.SkillSaveRequest
	if v, ok := raw["name"].(string); ok {
		req.Name = v
	}
	if v, ok := raw["description"].(string); ok {
		req.Description = v
	}
	if v, ok := raw["instructions"].(string); ok && v != "" {
		req.Instructions = v
	} else if v, ok := raw["content"].(string); ok && v != "" {
		req.Instructions = v
	} else if v, ok := raw["body"].(string); ok && v != "" {
		req.Instructions = v
	}
	if v, ok := raw["scope"].(string); ok {
		req.Scope = v
	}
	if v, ok := raw["repo_url"].(string); ok && v != "" {
		req.RepoURL = v
	} else if v, ok := raw["repo"].(string); ok && v != "" && v != "local" && v != "builtin" {
		req.RepoURL = v
	}
	if v, ok := raw["folder"].(string); ok && v != "" {
		req.Folder = v
	} else if v, ok := raw["category"].(string); ok && v != "" {
		req.Folder = v
	}
	if v, ok := raw["workspace"].(string); ok {
		req.Workspace = v
	}
	if trigArr, ok := raw["triggers"].([]any); ok {
		for _, item := range trigArr {
			if ts, ok := item.(string); ok && strings.TrimSpace(ts) != "" {
				req.Triggers = append(req.Triggers, strings.TrimSpace(ts))
			}
		}
	} else if trigStr, ok := raw["triggers"].(string); ok {
		for _, part := range strings.Split(trigStr, ",") {
			if strings.TrimSpace(part) != "" {
				req.Triggers = append(req.Triggers, strings.TrimSpace(part))
			}
		}
	}
	if req.Workspace == "" {
		req.Workspace = r.URL.Query().Get("workspace")
	}
	if req.Workspace == "" {
		req.Workspace = s.Harness.ActiveWorkspace()
	}
	saved, err := skills.SaveSkill(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"skill":  saved,
		"skills": skills.DiscoverSkills(req.Workspace),
	})
}

func isSkillValidationError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"is required",
		"invalid ",
		"refusing to ",
		"outside allowed",
		"must be strictly inside",
		"must not contain",
		"escapes skills root",
		"reserved device name",
		"absolute path not allowed",
		"not tracked to a github repository",
		"cannot be auto-updated",
		"only directory-based skills",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (s *Server) handleDeleteSkills(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		p := strings.TrimPrefix(r.URL.Path, "/api/harness/skills/")
		if p != r.URL.Path && !strings.Contains(p, "/") {
			name = strings.Trim(p, "/")
		}
	}
	if name == "" {
		name = r.URL.Query().Get("name")
	}
	if name == "" {
		name = r.URL.Query().Get("slug")
	}
	pathParam := r.URL.Query().Get("path")
	ws := r.URL.Query().Get("workspace")

	if (name == "" && pathParam == "" || strings.TrimSpace(ws) == "") && r.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			if name == "" {
				if n, ok := body["name"].(string); ok {
					name = strings.TrimSpace(n)
				} else if sl, ok := body["slug"].(string); ok {
					name = strings.TrimSpace(sl)
				}
			}
			if pathParam == "" {
				if p, ok := body["path"].(string); ok {
					pathParam = strings.TrimSpace(p)
				}
			}
			if strings.TrimSpace(ws) == "" {
				if bw, ok := body["workspace"].(string); ok {
					ws = strings.TrimSpace(bw)
				}
			}
		}
	}
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}

	deleted, err := skills.DeleteSkill(name, pathParam, ws)
	if err != nil {
		status := http.StatusInternalServerError
		if isSkillValidationError(err) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	if deleted == nil {
		deleted = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"deleted": deleted,
	})
}

func (s *Server) handleInstallGitHubSkill(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	rawURL, _ := body["url"].(string)
	if strings.TrimSpace(rawURL) == "" {
		rawURL, _ = body["repo_url"].(string)
	}
	if strings.TrimSpace(rawURL) == "" {
		rawURL, _ = body["repo"].(string)
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		writeError(w, http.StatusBadRequest, "url is required")
		return
	}
	res, err := skills.InstallFromGitHub(rawURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	err := json.NewDecoder(r.Body).Decode(dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (s *Server) handleCheckSkillUpdates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug      string `json:"slug"`
		Name      string `json:"name"`
		Workspace string `json:"workspace"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = strings.TrimSpace(req.Name)
	}
	ws := strings.TrimSpace(req.Workspace)
	if ws == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	updates, err := skills.CheckUpdatesInWorkspace(r.Context(), slug, ws)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if updates == nil {
		updates = []skills.SkillUpdateStatus{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"updates": updates,
	})
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug      string `json:"slug"`
		Name      string `json:"name"`
		Force     bool   `json:"force"`
		Workspace string `json:"workspace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = strings.TrimSpace(req.Name)
	}
	if slug == "" {
		writeError(w, http.StatusBadRequest, "slug is required")
		return
	}
	ws := strings.TrimSpace(req.Workspace)
	if ws == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	res, err := skills.UpdateSkillInWorkspace(r.Context(), slug, req.Force, ws)
	if err != nil {
		var lme *skills.LocalModificationError
		if errors.As(err, &lme) {
			conflictSlug := lme.Slug
			if conflictSlug == "" {
				conflictSlug = slug
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"status":         "conflict",
				"error":          err.Error(),
				"slug":           conflictSlug,
				"modified_files": nonNilStrings(lme.ModifiedFiles),
				"added_files":    nonNilStrings(lme.AddedFiles),
				"removed_files":  nonNilStrings(lme.RemovedFiles),
				"summary":        lme.Summary,
			})
			return
		}
		if errors.Is(err, skills.ErrLocalModifications) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"status":         "conflict",
				"error":          err.Error(),
				"slug":           slug,
				"modified_files": []string{},
				"added_files":    []string{},
				"removed_files":  []string{},
				"summary":        err.Error(),
			})
			return
		}
		status := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			status = http.StatusNotFound
		} else if isSkillValidationError(err) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	resp := map[string]any{
		"status": "ok",
		"result": res,
	}
	if res != nil && res.Skill != nil {
		resp["skill"] = res.Skill
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUpdateAllSkills(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Force     bool   `json:"force"`
		Workspace string `json:"workspace"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	ws := strings.TrimSpace(req.Workspace)
	if ws == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	results, err := skills.UpdateAllInWorkspace(r.Context(), req.Force, ws)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if results == nil {
		results = []skills.SkillUpdateResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"results": results,
	})
}

func (s *Server) handleLinkSkillRepo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug      string `json:"slug"`
		Name      string `json:"name"`
		RepoURL   string `json:"repo_url"`
		URL       string `json:"url"`
		SubPath   string `json:"subpath"`
		Ref       string `json:"ref"`
		Branch    string `json:"branch"`
		Workspace string `json:"workspace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = strings.TrimSpace(req.Name)
	}
	repoURL := strings.TrimSpace(req.RepoURL)
	if repoURL == "" {
		repoURL = strings.TrimSpace(req.URL)
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		ref = strings.TrimSpace(req.Branch)
	}
	if slug == "" {
		writeError(w, http.StatusBadRequest, "slug is required")
		return
	}
	if repoURL == "" {
		writeError(w, http.StatusBadRequest, "repo_url is required")
		return
	}
	ws := strings.TrimSpace(req.Workspace)
	if ws == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	sidecar, err := skills.LinkRepoInWorkspace(slug, repoURL, req.SubPath, ref, ws)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"sidecar": sidecar,
	})
}

// ---------------------------------------------------------------------------
// Persistent Cross-Session Memory Handlers
// ---------------------------------------------------------------------------

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		query = r.URL.Query().Get("query")
	}
	category := r.URL.Query().Get("category")
	workspace := r.URL.Query().Get("workspace")
	if workspace == "" && s.Harness != nil {
		workspace = s.Harness.ActiveWorkspace()
	}

	entries := memory.SearchMemories(query, category, workspace)
	if entries == nil {
		entries = make([]memory.MemoryEntry, 0)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"count":    len(entries),
		"memories": entries,
	})
}

func (s *Server) handleSaveMemory(w http.ResponseWriter, r *http.Request) {
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "request body is required")
		return
	}

	var req struct {
		Key       string   `json:"key"`
		Category  string   `json:"category"`
		Content   string   `json:"content"`
		Workspace string   `json:"workspace"`
		Scope     string   `json:"scope"`
		Tags      []string `json:"tags"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON body: %v", err))
		return
	}

	key := strings.TrimSpace(req.Key)
	if key == "" {
		writeError(w, http.StatusBadRequest, "key is required")
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		writeError(w, http.StatusBadRequest, "content is required")
		return
	}

	ws := strings.TrimSpace(req.Workspace)
	if ws == "" && strings.EqualFold(req.Scope, "workspace") && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}

	entry, err := memory.SaveMemory(key, req.Category, content, ws, req.Tags)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("failed saving memory: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"memory": entry,
	})
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if key == "" {
		key = r.URL.Query().Get("key")
	}
	if key == "" {
		key = r.URL.Query().Get("id")
	}
	if key == "" && strings.HasPrefix(r.URL.Path, "/api/harness/memories/") {
		key = strings.TrimPrefix(r.URL.Path, "/api/harness/memories/")
		key = strings.TrimSuffix(key, "/")
	}

	if key == "" && r.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body != nil {
			if k, ok := body["key"].(string); ok {
				key = k
			} else if id, ok := body["id"].(string); ok {
				key = id
			}
		}
	}

	key = strings.TrimSpace(key)
	if key == "" {
		writeError(w, http.StatusBadRequest, "key or id is required")
		return
	}

	deleted, err := memory.DeleteMemory(key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("failed deleting memory: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"deleted": deleted,
		"key":     key,
	})
}

func (s *Server) handleListCustomTools(w http.ResponseWriter, r *http.Request) {
	cTools, err := frontier.LoadCustomTools()
	if err != nil {
		cTools = []frontier.CustomTool{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"custom_tools": cTools,
	})
}

func (s *Server) handleDeleteCustomTool(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		name = r.URL.Query().Get("name")
	}
	if name == "" && strings.HasPrefix(r.URL.Path, "/api/harness/custom-tools/") {
		name = strings.TrimPrefix(r.URL.Path, "/api/harness/custom-tools/")
		name = strings.TrimSuffix(name, "/")
	}
	if name == "" && r.Body != nil {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		name = getString(body, "name", "tool_name")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "Missing required tool name")
		return
	}
	if err := frontier.DeleteCustomTool(name); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Failed to delete custom tool: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"deleted": name,
	})
}

// -----------------------------------------------------------------------------
// Scheduler TaskExecutor & API Handlers (v2.3.0)
// -----------------------------------------------------------------------------

// ExecuteTask implements scheduler.TaskExecutor interface on Server.
func (s *Server) ExecuteTask(ctx context.Context, task *scheduler.ScheduledTask) (string, error) {
	ws := strings.TrimSpace(task.Workspace)
	if ws == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	if ws == "" {
		ws = "."
	}

	switch strings.ToLower(task.Action) {
	case "watchdog":
		status := frontier.CheckWorkspaceHealth(ctx, ws)
		out := fmt.Sprintf("Watchdog run for %s: %s (healthy: %v, issues: %d)", ws, status.Summary, status.Healthy, len(status.Issues))
		if !status.Healthy && len(status.Issues) > 0 {
			return out, fmt.Errorf("watchdog found %d issues: %s", len(status.Issues), status.Summary)
		}
		return out, nil

	case "command":
		timeout := s.Settings.CommandTimeout
		if timeout <= 0 {
			timeout = 120
		}
		executor := tools.NewToolExecutor(ws, timeout)
		if s.Settings != nil && s.Settings.StrictWorkspaceSandbox {
			executor.StrictWorkspaceSandbox = true
		}
		out, success := executor.Execute(ctx, "run_command", map[string]any{"command": task.Prompt})
		if !success {
			return out, fmt.Errorf("command execution failed: %s", out)
		}
		return out, nil

	default: // "prompt"
		var convID string
		if task.CreateNewChat {
			chatTitle := strings.TrimSpace(task.Title)
			if chatTitle == "" {
				chatTitle = "Scheduled Task"
			}
			chatTitle = fmt.Sprintf("%s (%s)", chatTitle, time.Now().Format("Jan 02 15:04"))
			created := s.Harness.CreateConversation(chatTitle, ws, "workspace")
			if conv, ok := created["conversation"].(map[string]any); ok {
				convID, _ = conv["id"].(string)
				task.LastConversationID = convID
			}
		}

		reqProvider := ""
		if strings.TrimSpace(task.Model) != "" {
			defaultProv := "ollama"
			if s.Settings != nil && s.Settings.Provider != "" {
				defaultProv = s.Settings.Provider
			}
			reqProvider = llm.DetectProvider(task.Model, defaultProv)
		}

		req := agent.ChatTurnRequest{
			ConversationID:  convID,
			Prompt:          task.Prompt,
			Workspace:       ws,
			Model:           strings.TrimSpace(task.Model),
			Provider:        reqProvider,
			ReasoningEffort: task.Effort,
		}
		res, err := s.Harness.RunAgentTurn(ctx, req)
		if err != nil {
			return "", err
		}
		if convID == "" {
			if conv, ok := res["conversation"].(map[string]any); ok {
				if cid, _ := conv["id"].(string); cid != "" {
					task.LastConversationID = cid
				}
			}
		}
		if turn, ok := res["turn"].(map[string]any); ok {
			if txt, ok := turn["text"].(string); ok && txt != "" {
				return txt, nil
			}
		}
		return "Agent task completed successfully.", nil
	}
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	tasks := s.Scheduler.ListTasks()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"schedules": tasks,
	})
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var body scheduler.ScheduledTask
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(body.Workspace) == "" {
		body.Workspace = s.Harness.ActiveWorkspace()
	}
	task, err := s.Scheduler.AddTask(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"schedule": task,
	})
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 3 {
			id = parts[2]
		}
	}
	var updates map[string]any
	if err := json.NewDecoder(r.Body).Decode(&updates); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	task, err := s.Scheduler.UpdateTask(id, updates)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"schedule": task,
	})
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 3 {
			id = parts[2]
		}
	}
	if !s.Scheduler.DeleteTask(id) {
		writeError(w, http.StatusNotFound, "schedule not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"deleted": true,
	})
}

func (s *Server) handleRunScheduleNow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 4 && parts[len(parts)-1] == "run" {
			id = parts[len(parts)-2]
		}
	}
	task, err := s.Scheduler.RunTaskNow(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "error",
			"error":    err.Error(),
			"schedule": task,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"schedule": task,
	})
}

func (s *Server) handleToggleSchedule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 4 && parts[len(parts)-1] == "toggle" {
			id = parts[len(parts)-2]
		}
	}
	task, err := s.Scheduler.ToggleTask(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"schedule": task,
	})
}
