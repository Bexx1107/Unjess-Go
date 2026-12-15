// Package api implements the HTTP REST server and routes for Unjess Desktop,
// Mobile Companion, and Agentic Coding Harness.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/scheduler"
)

// Server encapsulates the HTTP API and static file server for Unjess Desktop & Mobile Companion.
type Server struct {
	Port       int
	Host       string
	Settings   *config.Settings
	Harness    *agent.HarnessManager
	Scheduler  *scheduler.Scheduler
	StartTime  time.Time
	httpServer *http.Server
}

// NewServer initializes a new Server instance.
func NewServer(port int, host string, settings *config.Settings, harness *agent.HarnessManager) *Server {
	if port <= 0 {
		port = 9757
	}
	if host == "" {
		host = "127.0.0.1"
	}
	s := &Server{
		Port:      port,
		Host:      host,
		Settings:  settings,
		Harness:   harness,
		StartTime: time.Now(),
	}
	s.Scheduler = scheduler.NewScheduler("", s)
	return s
}

// corsMiddleware provides Cross-Origin Resource Sharing headers for web, desktop, and mobile companion clients,
// while strictly rejecting untrusted external browser origins on localhost to prevent CSRF / DNS rebinding RCE.
func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		referer := r.Header.Get("Referer")

		// On local interfaces (127.0.0.1 / localhost), reject external web origins/referers
		if s.Host == "127.0.0.1" || s.Host == "localhost" {
			if origin != "" && !isLocalOrigin(origin) {
				http.Error(w, "Forbidden: Cross-origin access from untrusted external origin rejected", http.StatusForbidden)
				return
			}
			if referer != "" && !isLocalReferer(referer) {
				http.Error(w, "Forbidden: Cross-origin access from untrusted external referer rejected", http.StatusForbidden)
				return
			}
		}

		if origin != "" {
			if s.Host == "127.0.0.1" || s.Host == "localhost" {
				if isLocalOrigin(origin) {
					w.Header().Set("Access-Control-Allow-Origin", origin)
				}
			} else {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			}
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Pin, X-Session-Token")
		w.Header().Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	if strings.HasPrefix(origin, "tauri://") || strings.HasPrefix(origin, "wry://") || strings.HasPrefix(origin, "vscode-webview://") {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost"
}

func isLocalReferer(referer string) bool {
	u, err := url.Parse(referer)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost"
}

func isLoopbackRemote(r *http.Request) bool {
	if r == nil {
		return false
	}
	// Never trust loopback if forwarded through a reverse proxy (e.g., Tailscale Serve / Caddy / nginx)
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("Forwarded") != "" {
		return false
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// authMiddleware enforces PIN authentication if configured, exempting public UI and iframe endpoints.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// Exempt UI, static assets, health, and iframe endpoints that cannot pass custom headers
		if path == "/" || path == "/desktop" || path == "/mobile" ||
			path == "/app" || path == "/openclaw" || path == "/studio" ||
			strings.HasPrefix(path, "/assets/") ||
			path == "/api/health" || path == "/api/status" ||
			path == "/api/harness/raw" || path == "/api/harness/web-proxy" {
			next.ServeHTTP(w, r)
			return
		}

		if s.Settings != nil && s.Settings.EnablePinAuth && s.Settings.MobilePin != "" {
			if isLoopbackRemote(r) {
				next.ServeHTTP(w, r)
				return
			}
			pin := r.Header.Get("X-Pin")
			if pin == "" {
				pin = r.URL.Query().Get("pin")
			}
			if pin != s.Settings.MobilePin {
				writeError(w, http.StatusUnauthorized, "Invalid or missing PIN")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

// Routes constructs the main http.ServeMux routing table for all Unjess Desktop & Harness endpoints.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// 1. Desktop UI, Mobile Companion HTML & Modular Static Assets
	mux.Handle("GET /assets/", s.handleWebAssets())
	mux.HandleFunc("GET /", s.handleDesktopUI)
	mux.HandleFunc("GET /desktop", s.handleDesktopUI)
	mux.HandleFunc("GET /mobile", s.handleDesktopUI)
	mux.HandleFunc("GET /app", s.handleDesktopUI)
	mux.HandleFunc("GET /openclaw", s.handleDesktopUI)
	mux.HandleFunc("GET /studio", s.handleDesktopUI)

	// 2. Health & Status
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/status", s.handleStatus)

	// 3. Settings & Models
	mux.HandleFunc("GET /api/studio/settings", s.handleGetSettings)
	mux.HandleFunc("POST /api/studio/settings", s.handleSaveSettings)
	mux.HandleFunc("GET /api/config", s.handleGetSettings)
	mux.HandleFunc("PUT /api/config", s.handleSaveSettings)
	mux.HandleFunc("GET /api/studio/models", s.handleModels)
	mux.HandleFunc("GET /api/harness/models", s.handleModels)
	mux.HandleFunc("GET /api/harness/network-info", s.handleNetworkInfo)
	mux.HandleFunc("GET /api/studio/network-info", s.handleNetworkInfo)

	// 4. State & Turn Control
	mux.HandleFunc("GET /api/harness/state", s.handleGetState)
	mux.HandleFunc("GET /api/harness/live", s.handleGetLive)
	mux.HandleFunc("GET /api/harness/usage", s.handleGetUsage)
	mux.HandleFunc("GET /api/harness/context", s.handleGetContext)
	mux.HandleFunc("POST /api/harness/abort", s.handleAbort)
	mux.HandleFunc("POST /api/harness/undo", s.handleUndoTurn)

	// 5. Conversations
	mux.HandleFunc("POST /api/harness/conversations", s.handleCreateConversation)
	mux.HandleFunc("DELETE /api/harness/conversations/{id}", s.handleDeleteConversation)
	mux.HandleFunc("POST /api/harness/conversations/{id}/clear", s.handleClearConversation)
	mux.HandleFunc("POST /api/harness/conversations/{id}/rename", s.handleRenameConversation)
	mux.HandleFunc("PATCH /api/harness/conversations/{id}", s.handleRenameConversation)
	mux.HandleFunc("DELETE /api/harness/conversations/", s.handleDeleteConversation)
	mux.HandleFunc("POST /api/harness/conversations/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/clear") {
			s.handleClearConversation(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/rename") {
			s.handleRenameConversation(w, r)
			return
		}
		s.handleCreateConversation(w, r)
	})

	// 6. Workspaces
	mux.HandleFunc("POST /api/harness/workspaces", s.handleAddWorkspace)
	mux.HandleFunc("DELETE /api/harness/workspaces", s.handleRemoveWorkspace)
	mux.HandleFunc("POST /api/harness/workspaces/remove", s.handleRemoveWorkspace)
	mux.HandleFunc("POST /api/harness/workspaces/select", s.handleSelectWorkspace)
	mux.HandleFunc("POST /api/harness/workspaces/rename", s.handleRenameWorkspace)
	mux.HandleFunc("POST /api/harness/workspaces/group", s.handleSetWorkspaceGroup)
	mux.HandleFunc("POST /api/harness/workspaces/reorder", s.handleReorderWorkspaces)
	mux.HandleFunc("POST /api/harness/workspace-groups", s.handleCreateWorkspaceGroup)
	mux.HandleFunc("POST /api/harness/workspace-groups/rename", s.handleRenameWorkspaceGroup)
	mux.HandleFunc("POST /api/harness/workspace-groups/delete", s.handleDeleteWorkspaceGroup)
	mux.HandleFunc("POST /api/harness/workspace-groups/reorder", s.handleReorderWorkspaceGroups)
	mux.HandleFunc("DELETE /api/harness/workspace-groups", s.handleDeleteWorkspaceGroup)
	mux.HandleFunc("PUT /api/harness/workspace", s.handleSelectWorkspace)
	mux.HandleFunc("POST /api/harness/workspaces/browse", s.handleBrowseWorkspace)

	// 7. Workspace Files & Raw Delivery
	mux.HandleFunc("GET /api/harness/files", s.handleListFiles)
	mux.HandleFunc("GET /api/harness/file", s.handleReadFile)
	mux.HandleFunc("POST /api/harness/file", s.handleWriteFile)
	mux.HandleFunc("DELETE /api/harness/file", s.handleDeleteFile)
	mux.HandleFunc("GET /api/harness/raw", s.handleRawFile)

	// 8. Command Execution & Chat Turns
	mux.HandleFunc("POST /api/harness/exec", s.handleExec)
	mux.HandleFunc("POST /api/harness/chat", s.handleChat)
	mux.HandleFunc("POST /api/chat", s.handleChat)
	mux.HandleFunc("POST /api/harness/mode", s.handleSetAgentMode)
	mux.HandleFunc("POST /api/harness/command/approve", s.handleApproveCommand)
	mux.HandleFunc("POST /api/harness/command/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/approve") {
			s.handleApproveCommand(w, r)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /api/harness/question/answer", s.handleResolveQuestionApproval)
	mux.HandleFunc("POST /api/harness/question/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/answer") {
			s.handleResolveQuestionApproval(w, r)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /api/harness/plan/approve", s.handleResolvePlanApproval)
	mux.HandleFunc("POST /api/harness/plan/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/approve") {
			s.handleResolvePlanApproval(w, r)
			return
		}
		http.NotFound(w, r)
	})

	// 9. Workflows CRUD
	mux.HandleFunc("GET /api/harness/workflows", s.handleListWorkflows)
	mux.HandleFunc("POST /api/harness/workflows", s.handleSaveWorkflow)
	mux.HandleFunc("DELETE /api/harness/workflows/{id}", s.handleDeleteWorkflow)
	mux.HandleFunc("DELETE /api/harness/workflows/", s.handleDeleteWorkflow)

	// 10. Autonomous Subagents CRUD & Run
	mux.HandleFunc("GET /api/harness/agents", s.handleListAgents)
	mux.HandleFunc("POST /api/harness/agents", s.handleSaveAgent)
	mux.HandleFunc("DELETE /api/harness/agents/{id}", s.handleDeleteAgent)
	mux.HandleFunc("POST /api/harness/agents/{id}/run", s.handleRunAgent)
	mux.HandleFunc("DELETE /api/harness/agents/", s.handleDeleteAgent)
	mux.HandleFunc("POST /api/harness/agents/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/run") {
			s.handleRunAgent(w, r)
			return
		}
		s.handleSaveAgent(w, r)
	})

	// 10b. Parallel Subagent Engine & Live Transcript API
	mux.HandleFunc("GET /api/harness/subagents", s.handleListSubagents)
	mux.HandleFunc("POST /api/harness/subagents/spawn", s.handleSpawnSubagents)
	mux.HandleFunc("POST /api/harness/subagents/approve", s.handleApproveSubagents)
	mux.HandleFunc("GET /api/harness/subagents/{id}", s.handleGetSubagent)
	mux.HandleFunc("POST /api/harness/subagents/{id}/message", s.handleMessageSubagent)
	mux.HandleFunc("POST /api/harness/subagents/{id}/abort", s.handleAbortSubagent)
	mux.HandleFunc("GET /api/harness/subagents/", s.handleListSubagents)
	mux.HandleFunc("POST /api/harness/subagents/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/spawn") {
			s.handleSpawnSubagents(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/approve") {
			s.handleApproveSubagents(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/message") {
			s.handleMessageSubagent(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/abort") {
			s.handleAbortSubagent(w, r)
			return
		}
		http.NotFound(w, r)
	})

	// 11. MCP Servers CRUD & Live Tool Discovery
	mux.HandleFunc("GET /api/harness/mcp", s.handleListMCP)
	mux.HandleFunc("POST /api/harness/mcp", s.handleSaveMCP)
	mux.HandleFunc("DELETE /api/harness/mcp/{name}", s.handleDeleteMCP)
	mux.HandleFunc("DELETE /api/harness/mcp/", s.handleDeleteMCP)
	mux.HandleFunc("POST /api/harness/mcp/refresh", s.handleRefreshMCP)

	// 12. Skills Library CRUD & GitHub Installer
	mux.HandleFunc("GET /api/harness/skills", s.handleListSkills)
	mux.HandleFunc("POST /api/harness/skills", s.handleSaveSkill)
	mux.HandleFunc("DELETE /api/harness/skills/{name}", s.handleDeleteSkills)
	mux.HandleFunc("DELETE /api/harness/skills", s.handleDeleteSkills)
	mux.HandleFunc("DELETE /api/harness/skills/", s.handleDeleteSkills)
	mux.HandleFunc("POST /api/harness/skills/install-github", s.handleInstallGitHubSkill)

	// 13. Auto-Updater & Release Changelog Engine
	mux.HandleFunc("GET /api/harness/updates", s.handleGetUpdates)
	mux.HandleFunc("GET /api/harness/updates/", s.handleGetUpdates)
	mux.HandleFunc("POST /api/harness/updates/check", s.handleCheckUpdates)
	mux.HandleFunc("POST /api/harness/updates/apply", s.handleApplyUpdate)
	mux.HandleFunc("POST /api/harness/updates/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/check") {
			s.handleCheckUpdates(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/apply") {
			s.handleApplyUpdate(w, r)
			return
		}
		http.NotFound(w, r)
	})

	// 14. Persistent Cross-Session Memory
	mux.HandleFunc("GET /api/harness/memories", s.handleListMemories)
	mux.HandleFunc("GET /api/harness/memories/", s.handleListMemories)
	mux.HandleFunc("POST /api/harness/memories", s.handleSaveMemory)
	mux.HandleFunc("POST /api/harness/memories/", s.handleSaveMemory)
	mux.HandleFunc("DELETE /api/harness/memories/{key}", s.handleDeleteMemory)
	mux.HandleFunc("DELETE /api/harness/memories", s.handleDeleteMemory)
	mux.HandleFunc("DELETE /api/harness/memories/", s.handleDeleteMemory)

	// 15. v2.1.0 Frontier, Worktree, Watchdog, Security Duel & Prompt Modifiers
	mux.HandleFunc("POST /api/harness/diff/revert-hunk", s.handleRevertHunk)
	mux.HandleFunc("GET /api/harness/watchdog", s.handleWatchdog)
	mux.HandleFunc("GET /api/harness/custom-tools", s.handleListCustomTools)
	mux.HandleFunc("GET /api/harness/custom-tools/", s.handleListCustomTools)
	mux.HandleFunc("DELETE /api/harness/custom-tools/{name}", s.handleDeleteCustomTool)
	mux.HandleFunc("DELETE /api/harness/custom-tools", s.handleDeleteCustomTool)
	mux.HandleFunc("DELETE /api/harness/custom-tools/", s.handleDeleteCustomTool)
	mux.HandleFunc("POST /api/harness/security/duel", s.handleSecurityDuel)
	mux.HandleFunc("POST /api/harness/compact", s.handleCompact)
	mux.HandleFunc("GET /api/harness/tasks", s.handleListBackgroundTasks)
	mux.HandleFunc("POST /api/harness/tasks/cancel", s.handleCancelBackgroundTask)
	mux.HandleFunc("GET /api/harness/modifiers", s.handlePromptModifiers)
	mux.HandleFunc("POST /api/harness/modifiers", s.handlePromptModifiers)

	// 16. Web Proxy, Native Sidebar WebView2 Bridge & Interactive CDP Browser
	mux.HandleFunc("GET /api/harness/web-proxy", s.handleWebProxy)
	mux.HandleFunc("POST /api/harness/browser/action", s.handleBrowserAction)
	mux.HandleFunc("POST /api/harness/browser/native-bridge", s.handleRegisterNativeBrowserBridge)
	mux.HandleFunc("GET /api/harness/browser/native-bridge", s.handleGetNativeBrowserBridge)

	// 17. Persistent Task Scheduler & Automation Engine (v2.3.0)
	mux.HandleFunc("GET /api/schedules", s.handleListSchedules)
	mux.HandleFunc("GET /api/schedules/", s.handleListSchedules)
	mux.HandleFunc("POST /api/schedules", s.handleCreateSchedule)
	mux.HandleFunc("PUT /api/schedules/{id}", s.handleUpdateSchedule)
	mux.HandleFunc("DELETE /api/schedules/{id}", s.handleDeleteSchedule)
	mux.HandleFunc("POST /api/schedules/{id}/run", s.handleRunScheduleNow)
	mux.HandleFunc("POST /api/schedules/{id}/toggle", s.handleToggleSchedule)

	mux.HandleFunc("GET /api/harness/schedules", s.handleListSchedules)
	mux.HandleFunc("GET /api/harness/schedules/", s.handleListSchedules)
	mux.HandleFunc("POST /api/harness/schedules", s.handleCreateSchedule)
	mux.HandleFunc("PUT /api/harness/schedules/{id}", s.handleUpdateSchedule)
	mux.HandleFunc("DELETE /api/harness/schedules/{id}", s.handleDeleteSchedule)
	mux.HandleFunc("POST /api/harness/schedules/{id}/run", s.handleRunScheduleNow)
	mux.HandleFunc("POST /api/harness/schedules/{id}/toggle", s.handleToggleSchedule)

	return mux
}

// Start begins listening on Host:Port and serves HTTP requests.
func (s *Server) Start() error {
	if s.Scheduler != nil {
		s.Scheduler.Start(context.Background())
	}
	addr := fmt.Sprintf("%s:%d", s.Host, s.Port)
	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           s.corsMiddleware(s.authMiddleware(s.Routes())),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return s.httpServer.ListenAndServe()
}

// Shutdown gracefully stops the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.Scheduler != nil {
		s.Scheduler.Stop()
	}
	if s.httpServer != nil {
		return s.httpServer.Shutdown(ctx)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func getString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func getInt(m map[string]any, keys ...string) int {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch val := v.(type) {
			case int:
				return val
			case int64:
				return int(val)
			case float64:
				return int(val)
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
					return n
				}
			}
		}
	}
	return 0
}
