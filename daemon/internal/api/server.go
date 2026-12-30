// Package api implements the HTTP REST server and routes for Unjess Desktop,
// Mobile Companion, and Agentic Coding Harness.
package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/scheduler"
)

const (
	sessionCookieName = "unjess_session"
	sessionTokenTTL   = 24 * time.Hour
	authFailWindow    = 1 * time.Minute
	authMaxFailures   = 15
)

type authFailEntry struct {
	count       int
	windowStart time.Time
}

// Server encapsulates the HTTP API and static file server for Unjess Desktop & Mobile Companion.
type Server struct {
	Port              int
	Host              string
	Settings          *config.Settings
	Harness           *agent.HarnessManager
	Scheduler         *scheduler.Scheduler
	StartTime         time.Time
	httpServer        *http.Server
	sessionSecretOnce sync.Once
	sessionSecret     []byte
	authFailMu        sync.Mutex
	authFails         map[string]*authFailEntry
	webProxyClient    *http.Client // optional test override; nil uses strict SSRF-safe client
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
		authFails: make(map[string]*authFailEntry),
	}
	s.ensureSessionSecret()
	s.Scheduler = scheduler.NewScheduler("", s)
	return s
}

func (s *Server) ensureSessionSecret() []byte {
	s.sessionSecretOnce.Do(func() {
		if len(s.sessionSecret) == 0 {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err != nil {
				sum := sha256.Sum256([]byte(fmt.Sprintf("%d-%d", time.Now().UnixNano(), s.Port)))
				buf = sum[:]
			}
			s.sessionSecret = buf
		}
	})
	return s.sessionSecret
}

func pinMatches(candidate, expected string) bool {
	if candidate == "" || expected == "" {
		return false
	}
	cSum := sha256.Sum256([]byte(candidate))
	eSum := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(cSum[:], eSum[:]) == 1
}

func (s *Server) signSessionToken(pin string) string {
	secret := s.ensureSessionSecret()
	exp := time.Now().Add(sessionTokenTTL).Unix()
	payload := fmt.Sprintf("%d", exp)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(pin))
	mac.Write([]byte(":"))
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) verifySessionToken(token, pin string) bool {
	if token == "" || pin == "" {
		return false
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	sigBytes, err := hex.DecodeString(parts[1])
	if err != nil || len(sigBytes) != sha256.Size {
		return false
	}
	secret := s.ensureSessionSecret()
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(pin))
	mac.Write([]byte(":"))
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	return subtle.ConstantTimeCompare(sigBytes, expected) == 1
}

func clientIPKey(r *http.Request) string {
	if r == nil {
		return ""
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}

func (s *Server) isAuthRateLimited(ip string) bool {
	if ip == "" {
		return false
	}
	now := time.Now()
	s.authFailMu.Lock()
	defer s.authFailMu.Unlock()
	if s.authFails == nil {
		s.authFails = make(map[string]*authFailEntry)
	}
	entry, ok := s.authFails[ip]
	if !ok {
		return false
	}
	if now.Sub(entry.windowStart) > authFailWindow {
		delete(s.authFails, ip)
		return false
	}
	return entry.count >= authMaxFailures
}

func (s *Server) recordAuthFailure(ip string) {
	if ip == "" {
		return
	}
	now := time.Now()
	s.authFailMu.Lock()
	defer s.authFailMu.Unlock()
	if s.authFails == nil {
		s.authFails = make(map[string]*authFailEntry)
	}
	if len(s.authFails) > 512 {
		for k, v := range s.authFails {
			if now.Sub(v.windowStart) > authFailWindow {
				delete(s.authFails, k)
			}
		}
	}
	entry, ok := s.authFails[ip]
	if !ok || now.Sub(entry.windowStart) > authFailWindow {
		s.authFails[ip] = &authFailEntry{count: 1, windowStart: now}
		return
	}
	entry.count++
}

func (s *Server) clearAuthFailure(ip string) {
	if ip == "" {
		return
	}
	s.authFailMu.Lock()
	delete(s.authFails, ip)
	s.authFailMu.Unlock()
}

// isRequestAuthorized verifies whether r carries a valid PIN or HMAC session token.
// Returns (authorized, authenticatedViaPin).
func (s *Server) isRequestAuthorized(r *http.Request) (bool, bool) {
	if s.Settings == nil || !s.Settings.EnablePinAuth || s.Settings.MobilePin == "" {
		return false, false
	}
	expectedPin := s.Settings.MobilePin

	if pin := r.Header.Get("X-Pin"); pin != "" && pinMatches(pin, expectedPin) {
		return true, true
	}
	if tok := r.Header.Get("X-Session-Token"); tok != "" && s.verifySessionToken(tok, expectedPin) {
		return true, false
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" && s.verifySessionToken(c.Value, expectedPin) {
		return true, false
	}
	if tok := r.URL.Query().Get("token"); tok != "" && s.verifySessionToken(tok, expectedPin) {
		return true, false
	}
	if pin := r.URL.Query().Get("pin"); pin != "" && pinMatches(pin, expectedPin) {
		return true, true
	}
	return false, false
}

// corsMiddleware enforces strict origin/referer checks across all bind interfaces so arbitrary
// external websites cannot issue CSRF/CORS requests to localhost or LAN/Tailscale instances.
func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		referer := r.Header.Get("Referer")
		isAPI := strings.HasPrefix(r.URL.Path, "/api/")
		isMutating := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions

		if origin != "" && !isAllowedOrigin(origin, r) {
			http.Error(w, "Forbidden: Cross-origin access from untrusted origin rejected", http.StatusForbidden)
			return
		}
		if referer != "" && (isAPI || isMutating) && !isAllowedOrigin(referer, r) {
			http.Error(w, "Forbidden: Cross-origin access from untrusted referer rejected", http.StatusForbidden)
			return
		}

		if origin != "" && isAllowedOrigin(origin, r) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, PATCH, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Pin, X-Session-Token")
		w.Header().Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAllowedOrigin(rawOrigin string, r *http.Request) bool {
	if rawOrigin == "" {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(rawOrigin))
	if lower == "null" {
		return false
	}
	if strings.HasPrefix(lower, "tauri://") || strings.HasPrefix(lower, "wry://") || strings.HasPrefix(lower, "vscode-webview://") {
		return true
	}
	u, err := url.Parse(rawOrigin)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	originHost := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if originHost == "" {
		return false
	}
	if originHost == "127.0.0.1" || originHost == "localhost" || originHost == "::1" {
		return true
	}
	// Allow exact same-host Mobile Companion origins on private LAN, Tailscale, or mDNS hosts only
	// (rejects public domains and DNS rebinding hosts).
	if r != nil && r.Host != "" {
		reqHost := r.Host
		if h, _, err := net.SplitHostPort(reqHost); err == nil {
			reqHost = h
		}
		reqHost = strings.ToLower(strings.Trim(reqHost, "[]"))
		if originHost == reqHost && isPrivateOrTailscaleHost(originHost) {
			return true
		}
	}
	return false
}

func isPrivateOrTailscaleHost(host string) bool {
	if host == "" {
		return false
	}
	if strings.HasSuffix(host, ".ts.net") || strings.HasSuffix(host, ".local") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4.IsLoopback() || ip4.IsPrivate() {
			return true
		}
		// Tailscale / CGNAT range 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func isLocalOrigin(origin string) bool {
	return isAllowedOrigin(origin, nil)
}

func isLocalReferer(referer string) bool {
	return isAllowedOrigin(referer, nil)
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

// authMiddleware enforces PIN/session authentication across all API routes (including /raw, /file-info,
// /web-proxy, and /exec) when EnablePinAuth is active, and gates remote /exec even when PIN auth is off.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// Exempt only UI shell, static assets, and unprivileged health/status endpoints.
		if path == "/" || path == "/desktop" || path == "/mobile" ||
			path == "/app" || path == "/openclaw" || path == "/studio" ||
			strings.HasPrefix(path, "/assets/") ||
			path == "/api/health" || path == "/api/status" {
			next.ServeHTTP(w, r)
			return
		}

		pinEnabled := s.Settings != nil && s.Settings.EnablePinAuth && s.Settings.MobilePin != ""
		if !isLoopbackRemote(r) {
			if path == "/api/harness/exec" && !pinEnabled {
				writeError(w, http.StatusForbidden, "Remote command execution requires PIN authentication to be enabled")
				return
			}
		}

		if pinEnabled {
			if isLoopbackRemote(r) {
				next.ServeHTTP(w, r)
				return
			}
			ip := clientIPKey(r)
			if s.isAuthRateLimited(ip) {
				writeError(w, http.StatusTooManyRequests, "Too many failed authentication attempts; try again later")
				return
			}
			ok, viaPin := s.isRequestAuthorized(r)
			if !ok {
				s.recordAuthFailure(ip)
				writeError(w, http.StatusUnauthorized, "Invalid or missing PIN")
				return
			}
			s.clearAuthFailure(ip)
			// Issue an HttpOnly HMAC session cookie after valid PIN auth so Mobile Companion
			// <img>, <video>, and <iframe> subresources authenticate seamlessly without URL PINs.
			if viaPin {
				isSecure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
				http.SetCookie(w, &http.Cookie{
					Name:     sessionCookieName,
					Value:    s.signSessionToken(s.Settings.MobilePin),
					Path:     "/api/harness/",
					HttpOnly: true,
					SameSite: http.SameSiteLaxMode,
					Secure:   isSecure,
					MaxAge:   int(sessionTokenTTL.Seconds()),
				})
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
	mux.HandleFunc("POST /api/harness/conversations/batch-delete", s.handleBatchDeleteConversations)
	mux.HandleFunc("DELETE /api/harness/conversations/{id}", s.handleDeleteConversation)
	mux.HandleFunc("POST /api/harness/conversations/{id}/clear", s.handleClearConversation)
	mux.HandleFunc("POST /api/harness/conversations/{id}/rename", s.handleRenameConversation)
	mux.HandleFunc("POST /api/harness/conversations/{id}/compact", s.handleCompact)
	mux.HandleFunc("PATCH /api/harness/conversations/{id}", s.handleRenameConversation)
	mux.HandleFunc("DELETE /api/harness/conversations/", s.handleDeleteConversation)
	mux.HandleFunc("POST /api/harness/conversations/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/batch-delete") {
			s.handleBatchDeleteConversations(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/clear") {
			s.handleClearConversation(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/rename") {
			s.handleRenameConversation(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/compact") {
			s.handleCompact(w, r)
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
	mux.HandleFunc("POST /api/harness/workspaces/relocate", s.handleRelocateWorkspace)

	// 7. Workspace Files & Raw Delivery
	mux.HandleFunc("GET /api/harness/files", s.handleListFiles)
	mux.HandleFunc("GET /api/harness/file", s.handleReadFile)
	mux.HandleFunc("POST /api/harness/file", s.handleWriteFile)
	mux.HandleFunc("DELETE /api/harness/file", s.handleDeleteFile)
	mux.HandleFunc("GET /api/harness/file-info", s.handleFileInfo)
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
	mux.HandleFunc("GET /api/harness/mcp/summaries", s.handleMCPSummaries)
	mux.HandleFunc("POST /api/harness/mcp", s.handleSaveMCP)
	mux.HandleFunc("POST /api/harness/mcp/eager", s.handleToggleMCPEager)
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
	mux.HandleFunc("POST /api/harness/skills/check-updates", s.handleCheckSkillUpdates)
	mux.HandleFunc("POST /api/harness/skills/update", s.handleUpdateSkill)
	mux.HandleFunc("POST /api/harness/skills/update-all", s.handleUpdateAllSkills)
	mux.HandleFunc("POST /api/harness/skills/link-repo", s.handleLinkSkillRepo)

	// 13. Auto-Updater & Release Changelog Engine
	mux.HandleFunc("GET /api/harness/updates", s.handleGetUpdates)
	mux.HandleFunc("GET /api/harness/updates/", s.handleGetUpdates)
	mux.HandleFunc("GET /api/harness/updates/releases", s.handleListReleases)
	mux.HandleFunc("GET /api/harness/updates/backups", s.handleListBackups)
	mux.HandleFunc("POST /api/harness/updates/check", s.handleCheckUpdates)
	mux.HandleFunc("POST /api/harness/updates/apply", s.handleApplyUpdate)
	mux.HandleFunc("POST /api/harness/updates/rollback", s.handleRollbackUpdate)
	mux.HandleFunc("POST /api/harness/updates/unpin", s.handleUnpinUpdate)
	mux.HandleFunc("POST /api/harness/updates/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/check") {
			s.handleCheckUpdates(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/apply") {
			s.handleApplyUpdate(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/rollback") {
			s.handleRollbackUpdate(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/unpin") {
			s.handleUnpinUpdate(w, r)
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
