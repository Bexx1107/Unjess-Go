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
