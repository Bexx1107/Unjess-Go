package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/updater"
)

// ---------------------------------------------------------------------------
// Route Handlers
// ---------------------------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	uptime := time.Since(s.StartTime).Seconds()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": updater.CurrentVersion + "-go",
		"engine":  "go",
		"uptime":  uptime,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "idle",
		"model":    s.Settings.Model,
		"provider": s.Settings.Provider,
		"engine":   "go",
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	dict := config.SerializeSettingsDict(s.Settings)
	resp := make(map[string]any, len(dict)+2)
	for k, v := range dict {
		resp[k] = v
	}
	resp["status"] = "ok"
	resp["settings"] = dict
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	if err := config.ApplySettingsUpdate(s.Settings, body); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Harness.UpdateSettings(s.Settings)
	dict := config.SerializeSettingsDict(s.Settings)
	resp := make(map[string]any, len(dict)+2)
	for k, v := range dict {
		resp[k] = v
	}
	resp["status"] = "ok"
	resp["settings"] = dict
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	ollamaURL := r.URL.Query().Get("ollama_url")
	ollamaAPIURL := r.URL.Query().Get("ollama_api_url")
	ollamaKey := r.URL.Query().Get("ollama_key")
	llamacppURL := r.URL.Query().Get("llamacpp_url")
	lmstudioURL := r.URL.Query().Get("lmstudio_url")

	cfg := s.Settings
	if ollamaAPIURL != "" || llamacppURL != "" || lmstudioURL != "" {
		copyCfg := *s.Settings
		if ollamaAPIURL != "" {
			copyCfg.OllamaAPIBaseURL = ollamaAPIURL
		}
		if llamacppURL != "" {
			copyCfg.LlamaCppBaseURL = llamacppURL
		}
		if lmstudioURL != "" {
			copyCfg.LMStudioBaseURL = lmstudioURL
		}
		cfg = &copyCfg
	}

	modelsData := config.DiscoverModels(cfg, ollamaURL, ollamaKey)
	writeJSON(w, http.StatusOK, modelsData)
}

func (s *Server) handleNetworkInfo(w http.ResponseWriter, r *http.Request) {
	netInfo := config.GetNetworkInfo(s.Settings, s.Port)
	isLoopback := isLoopbackRemote(r)
	authed, _ := s.isRequestAuthorized(r)
	pinEnabled := s.Settings != nil && s.Settings.EnablePinAuth && strings.TrimSpace(s.Settings.MobilePin) != ""
	if !isLoopback && !authed {
		delete(netInfo, "pin")
		netInfo["pin_required"] = true
	} else {
		netInfo["pin_required"] = pinEnabled
	}
	writeJSON(w, http.StatusOK, netInfo)
}

// ---------------------------------------------------------------------------
// Auto-Updater Handlers
// ---------------------------------------------------------------------------

func (s *Server) handleGetUpdates(w http.ResponseWriter, r *http.Request) {
	updateURL := ""
	autoUpdateEnabled := true
	if s.Settings != nil {
		updateURL = s.Settings.UpdateServerURL
		autoUpdateEnabled = s.Settings.AutoUpdateEnabled
	}
	res := updater.CheckForUpdates(updateURL, autoUpdateEnabled)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	updateURL := ""
	autoUpdateEnabled := true
	if s.Settings != nil {
		updateURL = s.Settings.UpdateServerURL
		autoUpdateEnabled = s.Settings.AutoUpdateEnabled
	}

	if r.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body != nil {
			if customURL, ok := body["update_server_url"].(string); ok && strings.TrimSpace(customURL) != "" {
				updateURL = strings.TrimSpace(customURL)
			}
			if b, ok := body["auto_update_enabled"].(bool); ok {
				autoUpdateEnabled = b
			}
		}
	}

	res := updater.CheckForUpdates(updateURL, autoUpdateEnabled)
	writeJSON(w, http.StatusOK, res)
}

func scheduleRestartIfNeeded(res map[string]any) {
	if restarting, _ := res["restarting"].(bool); restarting {
		targetExe, _ := res["target_exe"].(string)
		if targetExe != "" {
			go func(tExe string) {
				time.Sleep(500 * time.Millisecond)
				_ = updater.RestartProcess(tExe)
			}(targetExe)
		}
	}
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	updateURL := ""
	if s.Settings != nil {
		updateURL = s.Settings.UpdateServerURL
	}

	if r.Body != nil {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body != nil {
			if customURL, ok := body["update_server_url"].(string); ok && strings.TrimSpace(customURL) != "" {
				updateURL = strings.TrimSpace(customURL)
			}
		}
	}

	res, err := updater.ApplyUpdate(updateURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to apply update: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, res)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	scheduleRestartIfNeeded(res)
}

func (s *Server) handleListReleases(w http.ResponseWriter, r *http.Request) {
	if refresh := strings.TrimSpace(r.URL.Query().Get("refresh")); refresh == "1" || strings.EqualFold(refresh, "true") {
		updater.ClearReleasesCache()
	}
	backups, _ := updater.ListLocalBackups()
	if backups == nil {
		backups = []updater.RollbackManifest{}
	}
	pinnedVersion := updater.GetPinnedVersion()

	releases, err := updater.ListReleases(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"status":          "error",
			"error":           err.Error(),
			"current_version": updater.CurrentVersion,
			"pinned_version":  pinnedVersion,
			"releases":        []updater.ReleaseInfo{},
			"backups":         backups,
		})
		return
	}
	if releases == nil {
		releases = []updater.ReleaseInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"current_version": updater.CurrentVersion,
		"pinned_version":  pinnedVersion,
		"releases":        releases,
		"backups":         backups,
	})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	backups, err := updater.ListLocalBackups()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if backups == nil {
		backups = []updater.RollbackManifest{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"current_version": updater.CurrentVersion,
		"pinned_version":  updater.GetPinnedVersion(),
		"backups":         backups,
		"rollback_dir":    updater.RollbackDir(),
	})
}

func (s *Server) handleRollbackUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
		Source  string `json:"source"`
		Pin     *bool  `json:"pin"`
		Restart *bool  `json:"restart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	ver := strings.TrimSpace(req.Version)
	if ver == "" {
		writeError(w, http.StatusBadRequest, "version is required")
		return
	}
	source := strings.ToLower(strings.TrimSpace(req.Source))
	if source == "" {
		source = "auto"
	}
	if source != "auto" && source != "backup" && source != "release" {
		writeError(w, http.StatusBadRequest, "source must be one of: auto, backup, release")
		return
	}
	pin := true
	if req.Pin != nil {
		pin = *req.Pin
	}
	shouldRestart := false
	if req.Restart != nil {
		shouldRestart = *req.Restart
	}

	res, err := updater.RollbackWithOptions(r.Context(), updater.RollbackOptions{
		Source:  source,
		Version: ver,
		Pin:     pin,
	})
	if err != nil {
		msg := strings.ToLower(err.Error())
		status := http.StatusInternalServerError
		if strings.Contains(msg, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(msg, "invalid ") || strings.Contains(msg, "not compatible") || strings.Contains(msg, "missing required") {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	if !shouldRestart {
		res["restarting"] = false
	}
	writeJSON(w, http.StatusOK, res)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if shouldRestart {
		scheduleRestartIfNeeded(res)
	}
}

func (s *Server) handleUnpinUpdate(w http.ResponseWriter, r *http.Request) {
	if err := updater.SetPinnedVersion(""); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"pinned":         false,
		"pinned_version": "",
	})
}

func (s *Server) handleWatchdog(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Query().Get("workspace")
	if strings.TrimSpace(ws) == "" {
		ws = s.Harness.ActiveWorkspace()
	}
	if strings.TrimSpace(ws) == "" {
		ws = "."
	}
	status := frontier.CheckWorkspaceHealth(r.Context(), ws)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"watchdog": status,
	})
}

func (s *Server) handlePromptModifiers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		res := s.Harness.SetPromptModifiers(nil, nil)
		writeJSON(w, http.StatusOK, res)
		return
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	var cPtr, pPtr *bool
	if v, ok := body["caveman_mode"].(bool); ok {
		c := v
		cPtr = &c
	}
	if v, ok := body["ponytail_mode"].(bool); ok {
		p := v
		pPtr = &p
	}
	res := s.Harness.SetPromptModifiers(cPtr, pPtr)
	writeJSON(w, http.StatusOK, res)
}
