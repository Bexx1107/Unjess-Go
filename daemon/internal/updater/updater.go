// Package updater provides automatic update checks, manifest parsing, changelog merging,
// SHA-256 verified binary staging, GitHub Releases discovery, and atomic rollback for Unjess.
package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"unjess-daemon/internal/version"
)

const (
	CurrentVersion          = version.Current
	DefaultUpdateURL        = "https://unjess.si/releases/version.json"
	GitHubFallbackUpdateURL = "https://raw.githubusercontent.com/Bexx1107/Unjess-Go/main/version.json"
	maxBinaryDownloadBytes  = 250 * 1024 * 1024 // 250 MB safety cap
)

var (
	updaterMu        sync.RWMutex
	parentDesktopExe string
)

// SetParentExecutable records the known path to the parent Unjess desktop executable.
func SetParentExecutable(path string) {
	updaterMu.Lock()
	defer updaterMu.Unlock()
	parentDesktopExe = filepath.Clean(path)
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func cleanVersionTag(v string) string {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	return strings.TrimSpace(s)
}

// CleanupTransientOldFiles removes leftover .old binaries from dir only when explicitly invoked
// after a verified startup. It is deliberately NOT called automatically in init().
func CleanupTransientOldFiles(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	for _, name := range []string{
		"Unjess.exe.old", "unjess-desktop.exe.old", "unjessd.exe.old", "unjess-cli.exe.old", "WebView2Loader.dll.old",
		"unjess-gui.old", "unjessd.old", "unjess.old",
	} {
		p := filepath.Join(dir, name)
		if fileExists(p) {
			_ = os.Remove(p)
		}
	}
}

// ChangelogEntry represents a single version entry in the release changelog.
type ChangelogEntry struct {
	Version string   `json:"version"`
	Date    string   `json:"date"`
	Title   string   `json:"title"`
	Tag     string   `json:"tag"`
	Changes []string `json:"changes"`
}

// VersionManifest defines the structure of version.json hosted on the update server or mirror.
type VersionManifest struct {
	Version                 string           `json:"version"`
	PublishedAt             string           `json:"published_at"`
	Channel                 string           `json:"channel"`
	DownloadURL             string           `json:"download_url"`
	InstallerURL            string           `json:"installer_url"`
	PortableURL             string           `json:"portable_url,omitempty"`
	WebView2LoaderURL       string           `json:"webview2_loader_url,omitempty"`
	DaemonURL               string           `json:"daemon_url"`
	CLIURL                  string           `json:"cli_url,omitempty"`
	DesktopLinuxAMD64URL    string           `json:"desktop_linux_amd64_url,omitempty"`
	DesktopLinuxAMD64SHA256 string           `json:"desktop_linux_amd64_sha256,omitempty"`
	CLILinuxAMD64URL        string           `json:"cli_linux_amd64_url,omitempty"`
	CLILinuxAMD64SHA256     string           `json:"cli_linux_amd64_sha256,omitempty"`
	CLILinuxARM64URL        string           `json:"cli_linux_arm64_url,omitempty"`
	CLILinuxARM64SHA256     string           `json:"cli_linux_arm64_sha256,omitempty"`
	DaemonLinuxAMD64URL     string           `json:"daemon_linux_amd64_url,omitempty"`
	DaemonLinuxAMD64SHA256  string           `json:"daemon_linux_amd64_sha256,omitempty"`
	DaemonLinuxARM64URL     string           `json:"daemon_linux_arm64_url,omitempty"`
	DaemonLinuxARM64SHA256  string           `json:"daemon_linux_arm64_sha256,omitempty"`
	SHA256                  string           `json:"sha256,omitempty"`
	InstallerSHA256         string           `json:"installer_sha256,omitempty"`
	PortableSHA256          string           `json:"portable_sha256,omitempty"`
	DaemonSHA256            string           `json:"daemon_sha256,omitempty"`
	CLISHA256               string           `json:"cli_sha256,omitempty"`
	DesktopSHA256           string           `json:"desktop_sha256,omitempty"`
	WebView2LoaderSHA256    string           `json:"webview2_loader_sha256,omitempty"`
	Notes                   string           `json:"notes"`
	Changelog               []ChangelogEntry `json:"changelog"`
}

func (m VersionManifest) assetURLAndDigest(assetName string) (string, string) {
	switch assetName {
	case "Unjess.exe":
		d := m.DesktopSHA256
		if d == "" {
			d = m.SHA256
		}
		return m.DownloadURL, d
	case "unjessd.exe":
		return m.DaemonURL, m.DaemonSHA256
	case "unjess-cli.exe":
		u := m.CLIURL
		if u == "" && m.DaemonURL != "" {
			u = strings.Replace(m.DaemonURL, "unjessd.exe", "unjess-cli.exe", 1)
		}
		return u, m.CLISHA256
	case "WebView2Loader.dll":
		u := m.WebView2LoaderURL
		if u == "" && m.DaemonURL != "" {
			u = strings.Replace(m.DaemonURL, "unjessd.exe", "WebView2Loader.dll", 1)
		}
		return u, m.WebView2LoaderSHA256
	case "Unjess-Setup.exe":
		return m.InstallerURL, m.InstallerSHA256
	case "Unjess-Portable-win64.zip":
		return m.PortableURL, m.PortableSHA256
	case "unjess-linux-desktop-amd64":
		return m.DesktopLinuxAMD64URL, m.DesktopLinuxAMD64SHA256
	case "unjess-linux-amd64":
		return m.CLILinuxAMD64URL, m.CLILinuxAMD64SHA256
	case "unjess-linux-arm64":
		return m.CLILinuxARM64URL, m.CLILinuxARM64SHA256
	case "unjessd-linux-amd64":
		return m.DaemonLinuxAMD64URL, m.DaemonLinuxAMD64SHA256
	case "unjessd-linux-arm64":
		return m.DaemonLinuxARM64URL, m.DaemonLinuxARM64SHA256
	default:
		return "", ""
	}
}

// BuiltinChangelog returns rich, detailed release notes for recent Unjess versions.
func BuiltinChangelog() []ChangelogEntry {
	return []ChangelogEntry{
		{
			Version: "3.4.5",
			Date:    "2027-01-02",
			Title:   "Unjess v3.4.5 - Windows Auto-Restart Fix & Configurable /autocompact Threshold",
			Tag:     "LATEST",
			Changes: []string{
				"Fixed Unjess not auto-restarting after updates/rollbacks on Windows: added JOB_OBJECT_LIMIT_BREAKAWAY_OK in Unjess.exe and CREATE_BREAKAWAY_FROM_JOB in the detached restart helper so closing Unjess.exe no longer terminates its relaunch script",
				"Added configurable auto-compaction thresholds globally and per-model via /autocompact (e.g. /autocompact 400k, /autocompact 1m, /autocompact 400k --all, /autocompact default) in chat, interactive CLI, Context popover presets, and Settings",
				"Fixed date-sensitive Gemini 3.8 Flash rate test for 2027-01-01 scheduled pricing transition",
			},
		},
		{
			Version: "3.4.4",
			Date:    "2026-12-30",
			Title:   "Unjess v3.4.4 - Chat Multiselect Batch Delete & Change Project Directory",
			Tag:     "UPDATE",
			Changes: []string{
				"Added sidebar chat multiselect mode (toggle icon, Ctrl/Cmd+Click, Shift+Click range select, per-project quick-select, and Esc exit) with atomic batch deletion across Projects and Quick Chats",
				"Added Change Project Directory action on every project folder (with native folder browse, validation, and automatic migration of conversations, memories, schedules, and subagent runs)",
				"Stopped auto-deleting missing workspaces and their chat history on startup/refresh — moved or missing project folders now stay in the sidebar with an amber warning badge so you can relocate them without losing history",
			},
		},
		{
			Version: "3.4.3",
			Date:    "2026-12-24",
			Title:   "Unjess v3.4.3 - Headless Chrome Lifecycle, GPU & Concurrency Hardening",
			Tag:     "UPDATE",
			Changes: []string{
				"Added a 3-minute idle reaper, daemon shutdown cleanup, and turn-abort cleanup for standalone CDP Chrome sessions so browser trees are never left orphaned (multi-turn flows stay warm)",
				"Stopped unconditionally forcing --disable-gpu on Windows/macOS (kept on Linux or UNJESS_HEADLESS_DISABLE_GPU=1) with automatic one-shot --disable-gpu retry only on crash or empty capture",
				"Serialized Visual QA captures (max 1 concurrent) and reused the singleton CDP session via isolated temp tabs without blind timeout retry loops",
				"Raised native sidebar browser bridge staleness tolerance from 20s to 60s, stopped wiping lastSeen on slow-page timeouts, and added an explicit fallback notice when standalone Chrome is used",
				"Replaced bare Process.Kill on CDP startup failures with bounded 5s process-tree termination (Windows CREATE_NEW_PROCESS_GROUP + hidden taskkill /F /T, Unix process group SIGTERM/SIGKILL) and removed --remote-allow-origins=*",
			},
		},
		{
			Version: "3.4.2",
			Date:    "2026-12-24",
			Title:   "Unjess v3.4.2 - Accurate Update vs. Revert Labels & Pin Auto-Clear",
			Tag:     "UPDATE",
			Changes: []string{
				"Added semver comparison in the Version History & Rollback panel so releases newer than the running build show a Newer badge, Update to vX.Y.Z button, Update & Restart dialog, and default Pin to unchecked",
				"Kept Revert to vX.Y.Z / Revert & Restart with Pin checked by default for older releases, and Active (disabled) for the current version",
				"Cleared stale pinned_version in rollback state automatically when upgrading past a previously pinned release with pin set to false",
			},
		},
		{
			Version: "3.4.1",
			Date:    "2026-12-24",
			Title:   "Unjess v3.4.1 - Direct Local File Link Hrefs & Right-Click Context Menu",
			Tag:     "UPDATE",
			Changes: []string{
				"Replaced href=\"#\" on rendered local file chips with real percent-encoded file:/// URLs (including #L line anchors and workspace-relative resolution) so right-click Copy link never resolves to http://127.0.0.1:9757/desktop",
				"Added middle-click opening in the Files inspector and a direct right-click context menu on file chips (Open in Files inspector, Copy Path, Copy file:// Link, Reveal in Explorer, Open Externally; Shift+right-click preserves native menu)",
				"Omitted href on UNC and unresolved relative file chips so they never fall back to the app root URL",
			},
		},
		{
			Version: "3.4.0",
			Date:    "2026-12-23",
			Title:   "Unjess v3.4.0 - Lazy MCP, Dec 2026 APIs, Unified Context, Files Tab, Skill Updates, Rollback & Hardening",
			Tag:     "UPDATE",
			Changes: []string{
				"Switched MCP tool loading to Lazy mode (mcp_search + mcp_call + compact server summaries + deterministic ordering + per-server Lazy/Eager toggle), eliminating ~300k eager schema bloat and per-turn cache busts",
				"Added canonical modelreg catalog and Dec 2026 provider APIs: OpenAI POST /v1/responses + /compact + prompt_cache_options + encrypted_content (gpt-6.3-astra 220k auto-compact under 272K cliff), Anthropic 2026-10-21 adaptive thinking + StopReason + ttl:1h, Gemini x-goog-api-key + finishReason + Interactions API, Ollama \"think\" + prompt_eval_cached_count + /api/show + keep_alive, first-class DeepSeek/Z.ai/MiniMax, and no silent tool/effort stripping",
				"Fixed context compaction and unified telemetry: LLM compaction (no deterministic stub) handling parallel tool batches, batch watermark immutability, MaxTokens>=8192 + 120s + tool_choice=none, progress-based auto-compact (no <3 drift cap), frontier CompactOldToolOutput honoring maxLen with global log offload, subagent compaction/usage recording, single Caveman/Ponytail injection, BM25 memory relevance, and matching Popover + Details modal breakdowns",
				"Added Antigravity-style Files inspector tab with pre-DOMPurify local/file:// links, HTTP Range (206) media streaming, ProRes .mov external-player cards, and authenticated shell-free Reveal in Explorer / Open Externally (executable denylist)",
				"Added Skills Auto-Updater (.unjess-skill.json sidecar, Check Updates, Update All, Link Repo, 409 Conflict Diff modal, strict containment & git protocol guards, slim 96-rune catalog)",
				"Added Version History & Rollback (~/.unjess/rollback/<ver>/ snapshots, GitHub native sha256: digests, downgrade rollback, pinned_version/Unpin, mandatory SHA-256 + PE/ELF update verification, Linux self-update fix, encoded Windows restart, release.yml CI)",
				"Upgraded interactive CLI with zero-dep raw-mode editor, bracketed paste, UTF-8 rune safety, instant / popup + Tab cycling, cached /model autocomplete with fuzzy typo suggestions and --force, -p fix, /skills install fix, and /rollback",
				"Hardened security & reliability: safe network/PIN defaults, redacted API keys with ClearKeySentinel fix, HMAC session auth on /raw /web-proxy /exec, hardened CORS, SSRF guards, rg --, EvalSymlinks containment, DebugTraceCommand sandbox, RevertHunkInFile traversal fix, AB-BA deadlock fix, scheduler inFlight + cron OR fix, and Rust Job Object + CSPRNG IPC + SmartScreen",
			},
		},
		{
			Version: "3.3.13",
			Date:    "2026-12-18",
			Title:   "Unjess v3.3.13 - Clean Workspaces (Global Command & Task Logs)",
			Tag:     "UPDATE",
			Changes: []string{
				"Stored truncated command and background task logs in global ~/.unjess/logs in standard mode so Unjess no longer creates .unjess/ folders inside every new project (strict workspace sandbox still keeps logs inside the workspace)",
				"Printed full absolute log paths in command truncation banners so models never join relative .unjess/logs paths onto skill directories",
			},
		},
		{
			Version: "3.3.12",
			Date:    "2026-12-16",
			Title:   "Unjess v3.3.12 - Live Context Ring Sync & 250k DeepSeek V4.1 Flash Budget",
			Tag:     "UPDATE",
			Changes: []string{
				"Raised DeepSeek V4.1 Flash auto-compact ceiling from 110k to the standard 1M-model 250k budget (400k/600k char tool pruning) so newer checkpoints like deepseek-v4.1-flash:1214 stop self-compacting prematurely at 60-70k tokens",
				"Wired live working ContextTokens through /api/harness/live so the composer context ring immediately drops visually the moment compact_context or mid-turn auto-compaction runs",
			},
		},
		{
			Version: "3.3.11",
			Date:    "2026-12-16",
			Title:   "Unjess v3.3.11 - Native Browser Visibility Hotfix & Narrow-Column Composer Wrap",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed native Sidebar Browser WebView2 viewport staying hidden in v3.3.10 due to [id$=\"-modal\"] matching the visible quick-spawn button: overlay detection now checks .fixed.inset-0, #unjess-ceramic-dialog-backdrop, #unjess-pin-unlock-overlay, and composer popovers",
				"Fixed composer Send button and long model names overflowing when dragging the Browser panel wide: #composer-footer-row now wraps cleanly with flexible model truncation and a 440px minimum chat column width",
			},
		},
		{
			Version: "3.3.10",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.10 - Full-Width Resizable Browser & Inspector Panel",
			Tag:     "UPDATE",
			Changes: []string{
				"Removed the hardcoded 960px max-width cap on the right Browser/Inspector panel: you can now drag it up to 85% of the window width (leaving a 300px minimum for chat)",
				"Switched the right inspector resizer to pointer capture so fast dragging over the embedded WebView2 browser never drops",
				"Fixed Delete Conversation and other confirmation/modal dialogs rendering underneath the native Sidebar Browser WebView2 window by automatically hiding the native browser child HWND whenever any modal or overlay is open",
			},
		},
		{
			Version: "3.3.9",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.9 - Huge User Message Collapse & Chat Paint Containment",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed WebView2 layout/rasterizer glitches when pasting huge multi-megabyte user messages: messages over 4 KB now render a fast 1,200-char preview with overflow-wrap: anywhere and a scrollable Show more toggle (while Copy still copies the full text)",
				"Enforced overflow-x: hidden and CSS paint containment on #messages-container so chat bubbles can never bleed over the top header bar",
			},
		},
		{
			Version: "3.3.8",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.8 - Local Model Context Limit, Live Date Grounding & Deeper Web Search",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed composer context window popover showing 200k for local Ollama models (e.g. nemotron-3.5-bolt, lfm3, ornith): frontend now defaults to 32k matching the Go backend and respects context_window_override",
				"Injected dynamic daily Current date (YYYY-MM-DD, cache-stable all day) into Chat, Freehand, and Coding system prompts so models stop searching outdated years like 2024",
				"Improved web_search tool results and guidance so models follow up with read_url on top result pages whenever search snippets lack the actual facts",
			},
		},
		{
			Version: "3.3.7",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.7 - Mobile Companion Same-Origin API & Security PIN Unlock",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed Mobile Companion blank Projects/Chats/Models when accessed over non-9757 ports, Tailscale Serve, or reverse proxies: API_BASE now uses same-origin relative /api/* requests for all HTTP/HTTPS origins",
				"Wired up end-to-end Mobile Security PIN protection: saving a PIN in Settings enables PIN auth for remote/proxied clients while keeping local Desktop loopback exempt, and mobile browsers now show a Security PIN unlock prompt that stores and sends X-Pin automatically",
			},
		},
		{
			Version: "3.3.6",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.6 - Mobile Companion iPhone/Narrow-Screen UI Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed Mobile Companion composer overflow on narrow phone screens (iPhone): composer footer now wraps cleanly into 2 rows with full-width Select Model pill and pinned Send button",
				"Fixed mobile popovers (#model-menu, #exec-policy-popover, #composer-context-popover) staying cleanly inside viewport bounds and prevented iOS Safari auto-zoom on textarea focus",
				"Fixed top header clipping the Unjess brand title on narrow mobile viewports (<= 520px) by hiding the version pill and tightening icon spacing",
				"Hardened headless Chrome startup flags and timeout for Linux CI stability",
			},
		},
		{
			Version: "3.3.5",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.5 - Mobile Companion Wi-Fi Fix & Native Sidebar Browser Routing",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed Mobile Companion & Remote Access not reachable over Wi-Fi/LAN: unjessd now automatically binds to 0.0.0.0 when mobile_enabled is true and exempts /assets/ from PIN auth so modular UI CSS/JS loads cleanly on mobile",
				"Fixed browser_use spawning standalone headless Chrome (~50% of runs when LLMs pass headless:true/false) instead of using Unjess Desktop's built-in Sidebar WebView2 browser",
				"Fixed Windows headless Chrome cleanup in BrowserUseSession.Close() to terminate the full child process tree (taskkill /F /T) instead of leaving orphan renderer processes",
			},
		},
		{
			Version: "3.3.4",
			Date:    "2026-12-15",
			Title:   "Unjess v3.3.4 - Token-Based Between-Turn Auto-Compaction Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed auto-compaction not firing between turns when the composer context ring reached 100% on heavy multi-tool conversations (<25 turns): turn startup now triggers CompactConversation() whenever uncompacted conversation tokens reach the model's safe auto-compact budget and logs the compaction step in the turn timeline",
			},
		},
		{
			Version: "3.3.3",
			Date:    "2026-12-14",
			Title:   "Unjess v3.3.3 - Zero Hardcoded Skills & MCP Server Presets",
			Tag:     "UPDATE",
			Changes: []string{
				"Removed hardcoded builtin/preinstalled skills (reverse-engineer-anything, browser-use) and seeding logic so only user-installed skills in ~/.unjess/skills/ and .agents/skills/ are discovered",
				"Removed hardcoded MCP server presets (rea, filesystem, github, fetch) from Go daemon, CLI, and Desktop UI while preserving full custom server configuration in ~/.unjess/mcp.json",
				"Cleaned up preset UI cards, badges, and fallback prompts across index.html, skills-mcp.js, approvals.js, and tools/cli descriptions",
			},
		},
		{
			Version: "3.3.2",
			Date:    "2026-12-14",
			Title:   "Unjess v3.3.2 - Complete Go Core Modularization & Linux CI Headless Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Decomposed the remaining large Go production files across internal/frontier/ (5 modules), internal/config/ (3 modules), internal/tools/definitions*.go (5 modules), internal/agent/manager & subagents, and internal/agent/turn*.go",
				"Extracted RunAgentTurn iteration phases and tool execution handlers into turn_step.go and turn_tools.go with new unit tests in turn_test.go",
				"Added --no-sandbox and --disable-dev-shm-usage for headless Chromium on Linux CI and refreshed README architecture docs and v3.3.1 desktop UI screenshot",
			},
		},
		{
			Version: "3.3.1",
			Date:    "2026-12-14",
			Title:   "Unjess v3.3.1 - 100% Offline Vendored UI, Decomposed Agent Loop & GitHub CI",
			Tag:     "UPDATE",
			Changes: []string{
				"Vendored Tailwind CSS, Lucide, Marked, DOMPurify, Highlight.js, and Mermaid locally under /assets/vendor/ with zero external CDN requests on startup",
				"Decomposed RunAgentTurn setup and pre-exit verification guards into turn_setup.go and turn_guards.go with dedicated unit test coverage",
				"Added GitHub Actions CI (.github/workflows/ci.yml) verifying Go tests, offline Web UI / JS checks, and Rust desktop compilation on every push and PR",
			},
		},
		{
			Version: "3.3.0",
			Date:    "2026-12-14",
			Title:   "Unjess v3.3.0 - Modular Architecture Refactoring",
			Tag:     "UPDATE",
			Changes: []string{
				"Split the monolithic 17,900-line embedded_index.html into modular HTML, CSS (9 stylesheets), and classic JS (24 modules) served via go:embed all:web",
				"Modularized the Rust desktop shell (crates/unjess-desktop) into focused modules (types, daemon, cdp, bridge, main)",
				"Refactored Go daemon monoliths (agent.go, tools.go, server.go, cli/commands.go, and frontier/security/skills/config/codeintel/mcp) into cohesive domain files with zero behavioral regressions",
			},
		},
		{
			Version: "3.2.10",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.10 - Running Background Tasks Pill, Chat Links in Sidebar Browser & Browser Awareness",
			Tag:     "UPDATE",
			Changes: []string{
				"Added a live Running Background Tasks pill & popover (with 1-click Cancel Task / Stop button) in the composer whenever background servers or processes are active",
				"Clicking any http:// or https:// link inside chat messages now opens directly in Unjess's built-in Sidebar Browser",
				"Made browser_use always available in Coding mode with a natural, non-nagging system prompt note so the agent knows it can open/screenshot live previews when helpful without spamming on routine edits",
			},
		},
		{
			Version: "3.2.9",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.9 - Composer Turbo / Review Execution Permission Selector",
			Tag:     "UPDATE",
			Changes: []string{
				"Added a sleek Turbo / Review permission selector right next to the model picker in the composer (Turbo runs commands automatically by default; Review asks for your approval before executing shell commands across Coding and Freehand modes)",
			},
		},
		{
			Version: "3.2.8",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.8 - Compact Heavy Turns Fix, Live Thinking Stream & Cleaner Composer",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed Compact button doing nothing on 2-3 turn chats containing a giant tool-heavy turn (>32 KB) by advancing the compaction cutoff past completed heavy turns",
				"Fixed live Thinking stream not displaying while running (always renders .thinking-stream-pre, auto-opens active thinking block, and updates its live timer)",
				"Removed the stacked Freehand and Context-full banners above the composer so the UI stays clean (Freehand tooltip + red context ring are sufficient)",
			},
		},
		{
			Version: "3.2.7",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.7 - Freehand Mode (Frontier), Live Resource Meter & Self-Compaction Tool",
			Tag:     "UPDATE",
			Changes: []string{
				"Added Freehand Mode (pill next to Coding/Chat + /freehand) with a frontier-models-only advisory notice, ultra-lean ~200-word runtime prompt, and just 2 tools (run_command + compact_context)",
				"Added a live resource meter ([Meter: ctx | cost | time | step]) appended to tool results across all modes without busting the KV prompt cache",
				"Added model-callable compact_context tool across Coding and Freehand modes so the agent can proactively compact its own context after major research phases",
			},
		},
		{
			Version: "3.2.6",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.6 - Prompt Caching, Cache-Hit Tracking & Prefix Stability",
			Tag:     "UPDATE",
			Changes: []string{
				"Enabled Anthropic prompt caching (cache_control: ephemeral on system prompt, tool definitions, and rolling message history) for up to 90-95% input cost savings on long agent loops",
				"Parsed real cache hit/write tokens across Anthropic, OpenAI/OpenRouter/Qwen/Kimi, DeepSeek, and Google Gemini, with cache-adjusted cost and savings tracking",
				"Reordered dynamic workspace/git overview after the static system prompt prefix so KV prompt caches stay hot across turns, and added Cache Hit % & Savings to the Usage & Cost dashboard",
			},
		},
		{
			Version: "3.2.5",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.5 - December 2026 Model Catalog, 1M Context Limits & Popover Details Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Updated cloud model catalog, context windows, and pricing for December 2026 releases: Gemini 4 Carbon & Neon (1M), Claude 5.5 Opus/Sonnet/Haiku (1M), GPT-6.3 Astra (1M), Qwen 4 Max & 35B-A3B (1M), DeepSeek V4/V4.1 (1M), Kimi K3.1 Pro (1M), GLM-5.3 (1M), Mistral Large 4 (1M), and Grok 4.7 (500k) / 4.3 (1M)",
				"Fixed the Details button inside the composer Context Window popover so it opens the full Usage & Context modal",
				"Wired model switching (setModel) to immediately refresh the composer context ring and auto-compact budget",
			},
		},
		{
			Version: "3.2.4",
			Date:    "2026-12-13",
			Title:   "Unjess v3.2.4 - Disk-Saved Pasted Images, DeepSeek Flash Compaction & Composer Context Ring",
			Tag:     "UPDATE",
			Changes: []string{
				"Saved all Ctrl+V pasted and attached images to .unjess_attachments/ on disk with exact original bytes and injected their saved_path into the agent prompt",
				"Lowered DeepSeek V4.1 Flash auto-compaction ceiling to 110k tokens (and earlier 200k/320k char tool pruning) to prevent context-rot hallucinations",
				"Replaced the standalone Compact button with a circular context-window ring icon & popover inside the composer (with Compact Now, New Chat, and Auto-Compact toggle) plus an inline warning bar when context gets full",
			},
		},
		{
			Version: "3.2.3",
			Date:    "2026-12-09",
			Title:   "Unjess v3.2.3 - Frameless Custom Desktop Title Bar",
			Tag:     "UPDATE",
			Changes: []string{
				"Replaced the native Windows title bar with a unified frameless header bar featuring integrated minimize, maximize/restore, and close controls",
				"Added native window dragging across empty header space, double-click to maximize/restore, and automatic maximize icon sync with Windows Snap",
			},
		},
		{
			Version: "3.2.2",
			Date:    "2026-12-09",
			Title:   "Unjess v3.2.2 - Matte Ceramic Polish (Model Dropdown & Active Chat Pill)",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed overlapping/transparent sticky group headers when scrolling the Model Selector dropdown",
				"Removed the curved left white edge on active sidebar conversation rows for a cleaner raised ceramic pill",
			},
		},
		{
			Version: "3.2.1",
			Date:    "2026-12-09",
			Title:   "Unjess v3.2.1 - Skills Library Search, Scope Filter & Sorting",
			Tag:     "UPDATE",
			Changes: []string{
				"Added instant client-side search (by name, description, #triggers, scope, or repo), scope filter (All / Workspace / Global / Preinstalled), and sorting (Name A-Z, Name Z-A, Scope, Most Triggers) to the Skills Library",
			},
		},
		{
			Version: "3.2.0",
			Date:    "2026-12-09",
			Title:   "Unjess v3.2.0 - Matte Ceramic UI Redesign (Dark & Light) & Live-Streaming Performance Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Complete Matte Ceramic Desktop UI redesign with Volcanic Basalt (Dark) and Kiln Porcelain (Light) themes in Settings > Display, custom ceramic dialogs replacing native browser popups, and 100% feature parity",
				"Fixed severe UI lag during long AI runs: fixed updateLiveTurnDOM fast path, stopped running Highlight.js/Mermaid mid-stream, added live poll in-flight guard & hidden-tab skip, and slimmed /api/harness/live payloads",
			},
		},
		{
			Version: "3.1.10",
			Date:    "2026-12-09",
			Title:   "Unjess v3.1.10 - Distinct Question Notification Sound",
			Tag:     "UPDATE",
			Changes: []string{
				"Added a distinct 3-note rising chime when Unjess asks you a question (separate from the completion chime), plus Test Done and Test Question buttons in Settings",
			},
		},
		{
			Version: "3.1.9",
			Date:    "2026-12-09",
			Title:   "Unjess v3.1.9 - Scheduled Task Model & New-Chat Option, Plus Sidebar Drag-to-Reorder",
			Tag:     "UPDATE",
			Changes: []string{
				"Added per-task Primary Model selection (with automatic provider routing) and an opt-in 'Create a new chat in project on each run' option for Scheduled Tasks, plus an Open Chat button on task cards",
				"Added drag-to-reorder for Projects and Workspace Folders in the sidebar with glowing drop-position highlight indicators and persistent ordering",
			},
		},
		{
			Version: "3.1.8",
			Date:    "2026-12-09",
			Title:   "Unjess v3.1.8 - UI Responsiveness, Optimistic Updates & Daemon State Optimization",
			Tag:     "UPDATE",
			Changes: []string{
				"Made opening chats and moving/renaming projects instant via optimistic UI updates, DocumentFragment batching, and deferred syntax/Mermaid hydration",
				"Scoped Lucide icon rendering and added a global <0.1ms short-circuit, eliminated duplicate sidebar rebuilds, and stopped rendering hidden Files/Browser tabs on chat switches",
				"Switched daemon state persistence to compact JSON (~3x faster, ~40% smaller), throttled .bak writes to 60s, and moved disk/Git/MCP scans outside hm.mu.RLock()",
			},
		},
		{
			Version: "3.1.7",
			Date:    "2026-12-08",
			Title:   "Unjess v3.1.7 - Context Overflow Guard, Byte-Capped Tool Output & Universal Recovery",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed prompt-too-long crashes (e.g. 1.4M+ tokens on early turns) caused by minified/base64 lines bypassing run_command and read_file truncation",
				"Added hard 120 KB output budget & 4,000-char line cap to read_file and enforced 30 KB byte fallback on line-truncated run_command outputs",
				"Added pre-flight hard context ceiling (80% of model limit) and universal overflow recovery that trims oversized tool outputs even on step 1-2",
			},
		},
		{
			Version: "3.1.6",
			Date:    "2026-12-08",
			Title:   "Unjess v3.1.6 - Non-Destructive Compaction, Workspace Folders, Project Renaming, Quick Chats & Completion Sound",
			Tag:     "UPDATE",
			Changes: []string{
				"Fixed auto-compaction wiping visible chat transcripts on long conversations: all original turns now remain scrollable while LLM context compacts cleanly in the background",
				"Fixed Quick Chats being treated as projects: clicking '+' starts a lightweight Quick Chat immediately, uses a shared scratchpad without spawning per-chat folders, and stays isolated across reloads",
				"Added default-on completion sound notification (Web Audio chime) when Unjess finishes a request, with Settings toggle and Test button",
				"Added collapsible Workspace Folders (e.g. grouping related projects via drag-and-drop or move button) and custom project display renaming in the sidebar without renaming folders on disk",
			},
		},
		{
			Version: "3.1.5",
			Date:    "2026-11-28",
			Title:   "Unjess v3.1.5 - Clean Minimalist Header, Gemma 4 Native Tool Call Parser & Thinking Off Control",
			Tag:     "UPDATE",
			Changes: []string{
				"Removed top-bar and chat sub-header clutter (version/engine status pills, workspace dropdown, git badge, and secondary chat header bar) for a distraction-free chat view",
				"Added native Gemma 4 `<|tool_call>call:NAME{...}<tool_call|>` parser, `chat_template_kwargs: {enable_thinking: false}` when Thinking is set to Off, and automatic tool-call continuation in Chat mode",
			},
		},
		{
			Version: "3.1.4",
			Date:    "2026-11-28",
			Title:   "Unjess v3.1.4 - Rich Markdown, Syntax Highlighting, Mermaid & Sandboxed HTML UI Widgets",
			Tag:     "UPDATE",
			Changes: []string{
				"Upgraded chat response renderer to GFM Markdown (marked + DOMPurify) with Highlight.js syntax highlighting, Copy & Collapse buttons on code blocks, GitHub-style Callout Alerts, and Mermaid.js diagrams",
				"Added `render_ui_widget` tool and fenced ```widget block renderer to display rich interactive HTML/CSS/SVG/JS cards safely inside auto-resizing sandboxed iframes",
			},
		},
		{
			Version: "3.1.3",
			Date:    "2026-11-26",
			Title:   "Unjess v3.1.3 - Project Removal with Confirmation Dialog & Hidden-by-Default Right Sidebar",
			Tag:     "UPDATE",
			Changes: []string{
				"Added project removal button (trash icon) on project folders in the left sidebar and workspace switcher dropdown with a dedicated confirmation modal before removing the project and its chat sessions",
				"Changed the Right Inspector sidebar (Diffs | Browser | Controls) to start hidden by default on startup for a cleaner, distraction-free chat workspace (still opens on demand or when toggling Browser / Inspector)",
			},
		},
		{
			Version: "3.1.2",
			Date:    "2026-11-26",
			Title:   "Unjess v3.1.2 - Automatic Update Polling, Top-Bar Restart & Update Button & Quick Chats Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Added prominent one-click 'Restart & Update (vX.Y.Z)' button directly in the top header bar whenever a new version is available",
				"Added automatic background update polling (on startup and every 15 minutes) across both unjess.si and the GitHub release manifest so new releases appear automatically",
				"Fixed Quick Chats being absorbed into the Projects folder tree when given custom titles or reloaded across daemon restarts",
				"Synchronized both Unjess.exe and unjess-desktop.exe sibling binaries during in-app updates with automatic .old backup cleanup on restart",
			},
		},
		{
			Version: "3.1.1",
			Date:    "2026-11-25",
			Title:   "Unjess v3.1.1 - Response Clarity, Cross-Turn Memory Retention, Model Search & Starred Favorites",
			Tag:     "UPDATE",
			Changes: []string{
				"Eliminated cross-turn tool history amnesia: buildConversationHistoryMessages now preserves all file-mutating tool calls and final verification steps instead of dropping calls after step 12",
				"Fixed CompactConversation live-turn struct extraction, auto-attached PLAN.md into <workspace_overview>, and silenced pre-exit scratch cleanup so internal checks never hijack user-facing replies",
				"Added Antigravity / OpenCode communication & work-efficiency protocol (direct answer first, clear 'What Works vs. What Is Missing' structure, batched commands, and no unsolicited desktop GUI hijacking)",
				"Added instant multi-token Model Search, ★ Starred model pinning (persisted to config.yaml), GFM Markdown table/list/link renderer, and separate 'Ollama Cloud (Local)' vs. 'Ollama API' routing",
			},
		},
		{
			Version: "3.1.0",
			Date:    "2026-11-24",
			Title:   "Unjess v3.1.0 - Native Sidebar Browser (WebView2), Persistent Sessions & Transient Retry Hardening",
			Tag:     "UPDATE",
			Changes: []string{
				"Added embedded Native Sidebar Browser (child WebView2) docked in the Right Inspector (Diffs | Browser | Controls) — zero iframe restrictions, real GPU rendering, persistent logins, and no headless CDP bot flags",
				"Persistent Browser Sessions & Human Handoff: Preserves logins, cookies, and localStorage across restarts in %LOCALAPPDATA%\\Unjess\\browser_webview so you and the agent share authenticated web sessions",
				"Live Agent Browser Auto-Open & Set-of-Mark Bridge: Automatically opens the Sidebar Browser when browser_use runs, indexing [1..N] DOM elements via native ExecuteScript and capturing screenshots in-process",
				"Added automatic exponential backoff retries for transient upstream LLM errors (503, 429, 502, 504, 529), orphaned workspace pruning, workspace removal endpoints, and skill folder frontmatter normalization",
			},
		},
		{
			Version: "3.0.9",
			Date:    "2026-11-20",
			Title:   "Unjess v3.0.9 - Workspace Context Isolation & Opt-In Strict Workspace Sandbox",
			Tag:     "UPDATE",
			Changes: []string{
				"Scoped buildRecentSessionsSummary strictly to the active workspace so unrelated project sessions and snippets no longer leak into prompts",
				"Changed memory_save default scope to 'workspace' and enforced exact normalized workspace boundaries in SearchMemories and FormatForSystemPrompt",
				"Added opt-in Strict Workspace Sandbox toggle (OFF by default in Settings, Right Inspector Controls, and CLI /sandbox) locking reads, writes, searches, visual QA, and shell command paths strictly to the active workspace",
			},
		},
		{
			Version: "3.0.8",
			Date:    "2026-11-20",
			Title:   "Unjess v3.0.8 - Collapsible Sidebar Folders & Sections + Finish-Reply Scroll Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Made individual project folders collapsible so nested conversations under each workspace can be toggled cleanly with persistent state",
				"Added collapsible Projects and Quick Chats section headers to hide sidebar clutter while preserving workspace conversation grouping",
				"Fixed chat viewport jumping up to the user prompt or top of thread when AI finishes replying (removed off-layout content-visibility sizing drift, added overflow-anchor: none, and tracked user scroll intent)",
			},
		},
		{
			Version: "3.0.7",
			Date:    "2026-11-18",
			Title:   "Unjess v3.0.7 - Model-Aware Auto-Compaction, 250k Context Ceiling & Overflow Recovery",
			Tag:     "UPDATE",
			Changes: []string{
				"Wired model-aware auto-compaction honoring enable_compaction (~65% of model context, capped at 250k tokens on 1M+ windows like DeepSeek V4.1 Flash and Gemini)",
				"Connected KV-cache-friendly warm-prefix LLM summarization (with deterministic 8-section fallback) and auto-compacts conversation history beyond 24 turns instead of dropping turns silently",
				"Scaled intra-turn tool pruning thresholds proportionally per model and added automatic context_length_exceeded overflow recovery",
			},
		},
		{
			Version: "3.0.6",
			Date:    "2026-11-18",
			Title:   "Unjess v3.0.6 - Bundle WebView2Loader.dll in Windows Installer & Portable ZIP",
			Tag:     "UPDATE",
			Changes: []string{
				"Embedded WebView2Loader.dll inside Unjess-Setup.exe so Unjess.exe launches cleanly after installation without missing DLL errors",
				"Added dynamic Windows Known-Folder Desktop shortcut resolution (supports OneDrive Desktop redirection) and explicit install path confirmation",
				"Published self-contained Unjess-Portable-win64.zip with Unjess.exe, WebView2Loader.dll, unjessd.exe, and unjess-cli.exe side-by-side",
			},
		},
		{
			Version: "3.0.5",
			Date:    "2026-11-15",
			Title:   "Unjess v3.0.5 - Fresh Desktop Shell Build, Resource Version & Installer Sync",
			Tag:     "UPDATE",
			Changes: []string{
				"Rebuilt Unjess.exe desktop shell and embedded UI fallback from current source instead of legacy v2.9.0/v3.0.0 assets",
				"Updated Windows PE resource version metadata in Unjess.exe, unjessd.exe, and unjess-cli.exe from v2.9.6/v3.0.4 to v3.0.5",
				"Synchronized installer scripts, version manifests, and Caddy/unjess.si release redirects with SHA-256 verified v3.0.5 binaries",
			},
		},
		{
			Version: "3.0.4",
			Date:    "2026-11-15",
			Title:   "Unjess v3.0.4 - Ollama API UI Rename & Provider Selection Persistence Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Renamed 'Ollama Cloud' labels to 'Ollama API' across Settings, model selectors, and backend model discovery",
				"Fixed setModel() and Save All Settings resetting Active LLM Provider from ollama-api back to local ollama when selecting hosted Ollama API models",
				"Preserved ollama-api selection across syncs/saves when an Ollama API key is configured, and added automatic :cloud fallback to OllamaAPIBaseURL when local Ollama is offline",
			},
		},
		{
			Version: "3.0.3",
			Date:    "2026-11-15",
			Title:   "Unjess v3.0.3 - Ollama Cloud Routing & Live Model Discovery Fix",
			Tag:     "UPDATE",
			Changes: []string{
				"Preserved explicit ollama-api provider in DetectProvider so :cloud and hosted Ollama Cloud models route to OllamaAPIBaseURL instead of local Ollama or Qwen",
				"Added live Ollama Cloud (/api/tags) Bearer-authenticated model discovery and normalized Ollama Cloud base URL handling",
				"Added dedicated Ollama Cloud Base URL Fetch button and accurate per-endpoint model counts in Settings",
			},
		},
		{
			Version: "3.0.2",
			Date:    "2026-11-07",
			Title:   "Unjess v3.0.2 - Prototype Rewrite in Go and Rust Wry",
			Tag:     "UPDATE",
			Changes: []string{
				"Go daemon (unjessd) and Rust Wry desktop wrapper with ~10 MB combined footprint",
				"Multi-provider routing: local/cloud Ollama and direct provider APIs (Anthropic, OpenAI, Gemini)",
				"ReAct agent loop with fuzzy JSON argument auto-repair for common LLM syntax slip-ups",
				"Model Context Protocol (MCP) client and custom skills execution",
				"Persistent file-based workspace memory and session tracking",
			},
		},
	}
}

// CompareVersions compares two semver version strings v1 and v2.
// It returns 1 if v1 > v2, -1 if v1 < v2, and 0 if equal.
// Leading 'v' or 'V' prefixes and surrounding whitespaces are stripped.
func CompareVersions(v1, v2 string) int {
	clean1 := cleanVersionTag(v1)
	clean2 := cleanVersionTag(v2)

	parts1 := strings.Split(clean1, ".")
	parts2 := strings.Split(clean2, ".")

	maxLen := len(parts1)
	if len(parts2) > maxLen {
		maxLen = len(parts2)
	}

	for i := 0; i < maxLen; i++ {
		var n1, n2 int
		if i < len(parts1) {
			numStr := strings.Split(parts1[i], "-")[0]
			n1, _ = strconv.Atoi(numStr)
		}
		if i < len(parts2) {
			numStr := strings.Split(parts2[i], "-")[0]
			n2, _ = strconv.Atoi(numStr)
		}
		if n1 > n2 {
			return 1
		}
		if n1 < n2 {
			return -1
		}
	}
	return 0
}

func fetchManifest(updateURL string) (VersionManifest, string, bool) {
	if strings.TrimSpace(updateURL) == "" {
		updateURL = DefaultUpdateURL
	}
	var manifest VersionManifest
	source := "builtin"
	fetched := false

	client := &http.Client{Timeout: 4 * time.Second}
	trimmedUpdateURL := strings.TrimSpace(updateURL)
	candidateURLs := []string{trimmedUpdateURL}
	if strings.EqualFold(trimmedUpdateURL, DefaultUpdateURL) || strings.Contains(strings.ToLower(trimmedUpdateURL), "unjess.si/") {
		candidateURLs = append(candidateURLs, GitHubFallbackUpdateURL)
	}
	for _, candURL := range candidateURLs {
		req, reqErr := http.NewRequest(http.MethodGet, candURL, nil)
		if reqErr != nil {
			continue
		}
		req.Header.Set("Cache-Control", "no-cache")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK && readErr == nil {
			data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
			var candManifest VersionManifest
			if json.Unmarshal(data, &candManifest) == nil && candManifest.Version != "" {
				if !fetched || CompareVersions(candManifest.Version, manifest.Version) > 0 {
					manifest = candManifest
					source = "remote"
					fetched = true
				}
			}
		}
	}

	if !fetched {
		if mirrorDir := strings.TrimSpace(os.Getenv("UNJESS_UPDATE_MIRROR_DIR")); mirrorDir != "" {
			mirrorPath := filepath.Join(mirrorDir, "version.json")
			if data, readErr := os.ReadFile(mirrorPath); readErr == nil {
				data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
				if json.Unmarshal(data, &manifest) == nil && manifest.Version != "" {
					source = "local_mirror"
					fetched = true
				}
			}
		}
	}
	return manifest, source, fetched
}

// CheckForUpdates queries the update server or local mirror for newer versions and manifests.
// It honors pinned_version in ~/.unjess/rollback/state.json so reverted installs are not nagged.
func CheckForUpdates(updateURL string, autoUpdateEnabled bool) map[string]any {
	if strings.TrimSpace(updateURL) == "" {
		updateURL = DefaultUpdateURL
	}

	manifest, source, fetched := fetchManifest(updateURL)

	latestVersion := CurrentVersion
	if fetched && manifest.Version != "" {
		latestVersion = cleanVersionTag(manifest.Version)
	}
	if CompareVersions(CurrentVersion, latestVersion) > 0 {
		latestVersion = CurrentVersion
	}

	rawUpdateAvailable := CompareVersions(latestVersion, CurrentVersion) > 0
	pinnedVersion := GetPinnedVersion()
	pinned := pinnedVersion != ""
	updateAvailable := rawUpdateAvailable
	if pinned && rawUpdateAvailable {
		updateAvailable = false
	}

	var latestBackupVersion string
	if backups, err := ListLocalBackups(); err == nil && len(backups) > 0 {
		latestBackupVersion = backups[0].Version
	}

	manifest.Notes = sanitizeMojibake(manifest.Notes)

	// Merge changelog entries from manifest and builtin (deduplicating by version)
	seen := make(map[string]bool)
	var mergedChangelog []ChangelogEntry
	for _, entry := range manifest.Changelog {
		if entry.Version != "" && !seen[entry.Version] {
			seen[entry.Version] = true
			entry.Title = sanitizeMojibake(entry.Title)
			for ci := range entry.Changes {
				entry.Changes[ci] = sanitizeMojibake(entry.Changes[ci])
			}
			mergedChangelog = append(mergedChangelog, entry)
		}
	}
	for _, entry := range BuiltinChangelog() {
		if entry.Version != "" && !seen[entry.Version] {
			seen[entry.Version] = true
			entry.Title = sanitizeMojibake(entry.Title)
			for ci := range entry.Changes {
				entry.Changes[ci] = sanitizeMojibake(entry.Changes[ci])
			}
			mergedChangelog = append(mergedChangelog, entry)
		}
	}

	sort.SliceStable(mergedChangelog, func(i, j int) bool {
		return CompareVersions(mergedChangelog[i].Version, mergedChangelog[j].Version) > 0
	})

	for i := range mergedChangelog {
		if i == 0 {
			if mergedChangelog[i].Tag == "" || mergedChangelog[i].Tag == "UPDATE" {
				mergedChangelog[i].Tag = "LATEST"
			}
		} else {
			if mergedChangelog[i].Tag == "LATEST" {
				mergedChangelog[i].Tag = "UPDATE"
			}
		}
	}

	return map[string]any{
		"status":                "ok",
		"current_version":       CurrentVersion,
		"latest_version":        latestVersion,
		"available_version":     latestVersion,
		"update_available":      updateAvailable,
		"pinned":                pinned,
		"pinned_version":        pinnedVersion,
		"has_local_backup":      latestBackupVersion != "",
		"latest_backup_version": latestBackupVersion,
		"auto_update_enabled":   autoUpdateEnabled,
		"update_server_url":     updateURL,
		"download_url":          manifest.DownloadURL,
		"installer_url":         manifest.InstallerURL,
		"portable_url":          manifest.PortableURL,
		"webview2_loader_url":   manifest.WebView2LoaderURL,
		"daemon_url":            manifest.DaemonURL,
		"cli_url":               manifest.CLIURL,
		"published_at":          manifest.PublishedAt,
		"notes":                 manifest.Notes,
		"checked_at":            time.Now().Format("2006-01-02 15:04:05"),
		"source":                source,
		"changelog":             mergedChangelog,
	}
}

// sanitizeMojibake cleans up any double-encoded UTF-8 / Windows-1252 sequences in changelog text.
func sanitizeMojibake(s string) string {
	if s == "" {
		return s
	}
	replacer := strings.NewReplacer(
		"\xc3\x83\xc2\xa2\xc3\xa2\xc2\x82\xc2\xac\xc3\xa2\xc2\x80\xc2\x9d", "-",
		"\xc3\x83\xc2\xa2\xc3\xa2\xc2\x82\xc2\xac\xc3\xa2\xc2\x80\xc2\x9c", "-",
		"\xc3\xa2\xc2\x80\xc2\x94", "-",
		"\xc3\xa2\xc2\x80\xc2\x93", "-",
		"\xc3\xa2\xc2\x80\xc2\xa2", "-",
		"Ã¢â‚¬â€\"", "-",
		"Ã¢â‚¬â€", "-",
		"â€”", "-",
		"â€“", "-",
		"\ufffd?\"", "-",
		"\ufffd", "",
	)
	out := replacer.Replace(s)
	out = strings.ReplaceAll(out, "  -  ", " - ")
	return out
}

// normalizeSHA256 strips an optional "sha256:" prefix and verifies a 64-character lowercase hex digest.
func normalizeSHA256(digest string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(digest))
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) != 64 {
		return "", fmt.Errorf("missing or invalid SHA-256 digest (expected 64 hex chars, got %d)", len(d))
	}
	for i := 0; i < len(d); i++ {
		c := d[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", fmt.Errorf("invalid non-hex character in SHA-256 digest")
		}
	}
	return d, nil
}

func checkBinaryMagicHeader(filePath string, assetName string) error {
	lower := strings.ToLower(filepath.Base(assetName))
	needsPE := strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".dll")
	needsELF := strings.HasPrefix(lower, "unjess-linux-") || strings.HasPrefix(lower, "unjessd-linux-") ||
		lower == "unjess-gui" || lower == "unjessd" || lower == "unjess"
	if !needsPE && !needsELF {
		return nil
	}
	if needsELF && runtime.GOOS != "linux" && !strings.HasPrefix(lower, "unjess-linux-") && !strings.HasPrefix(lower, "unjessd-linux-") {
		return nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	var hdr [4]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil && err != io.ErrUnexpectedEOF {
		return fmt.Errorf("reading header of %s: %w", assetName, err)
	}
	if needsPE {
		if n < 2 || hdr[0] != 'M' || hdr[1] != 'Z' {
			return fmt.Errorf("invalid Windows PE header for %s (missing MZ signature)", assetName)
		}
	} else if needsELF {
		if n < 4 || hdr[0] != 0x7f || hdr[1] != 'E' || hdr[2] != 'L' || hdr[3] != 'F' {
			return fmt.Errorf("invalid Linux ELF header for %s", assetName)
		}
	}
	return nil
}

func verifyFileDigestAndHeader(filePath string, expectedSHA256 string, assetName string) (string, error) {
	expected, err := normalizeSHA256(expectedSHA256)
	if err != nil {
		return "", err
	}
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	closeErr := f.Close()
	if err != nil {
		return "", fmt.Errorf("hashing %s: %w", assetName, err)
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n == 0 {
		return "", fmt.Errorf("empty binary payload for %s", assetName)
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
		return "", fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, expected, actual)
	}
	if err := checkBinaryMagicHeader(filePath, assetName); err != nil {
		return "", err
	}
	return actual, nil
}

func copyFileWithSHA256(srcPath, dstPath string, perm os.FileMode) (string, int64, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return "", 0, err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(dst, h), src)
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return "", 0, closeErr
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func downloadAndVerify(ctx context.Context, sourceURL string, destPartPath string, expectedSHA256 string, assetName string) error {
	expected, err := normalizeSHA256(expectedSHA256)
	if err != nil {
		return fmt.Errorf("refusing unverified download for %s: %w", assetName, err)
	}
	if strings.TrimSpace(sourceURL) == "" {
		return fmt.Errorf("empty download URL for %s", assetName)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// Optional local mirror directory (still strictly SHA-256 & header verified!)
	if mirrorDir := strings.TrimSpace(os.Getenv("UNJESS_UPDATE_MIRROR_DIR")); mirrorDir != "" {
		mirrorPath := filepath.Join(mirrorDir, assetName)
		if fileExists(mirrorPath) {
			if _, _, err := copyFileWithSHA256(mirrorPath, destPartPath, 0755); err == nil {
				if _, err := verifyFileDigestAndHeader(destPartPath, expected, assetName); err == nil {
					return nil
				}
				_ = os.Remove(destPartPath)
			}
		}
	}

	if strings.HasPrefix(sourceURL, "http://") || strings.HasPrefix(sourceURL, "https://") {
		reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, sourceURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "unjess-updater/"+CurrentVersion)
		client := &http.Client{Timeout: 90 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("failed downloading from %s: %w", sourceURL, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("download from %s returned HTTP %d", sourceURL, resp.StatusCode)
		}

		out, err := os.OpenFile(destPartPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
		if err != nil {
			return fmt.Errorf("creating temp file %s: %w", destPartPath, err)
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, maxBinaryDownloadBytes+1))
		closeErr := out.Close()
		if copyErr != nil {
			_ = os.Remove(destPartPath)
			return fmt.Errorf("streaming download from %s: %w", sourceURL, copyErr)
		}
		if closeErr != nil {
			_ = os.Remove(destPartPath)
			return closeErr
		}
		if n == 0 {
			_ = os.Remove(destPartPath)
			return fmt.Errorf("no binary data received from %s", sourceURL)
		}
		if n > maxBinaryDownloadBytes {
			_ = os.Remove(destPartPath)
			return fmt.Errorf("binary from %s exceeds safety limit (%d bytes)", sourceURL, maxBinaryDownloadBytes)
		}
		actual := hex.EncodeToString(h.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
			_ = os.Remove(destPartPath)
			return fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, expected, actual)
		}
		if err := checkBinaryMagicHeader(destPartPath, assetName); err != nil {
			_ = os.Remove(destPartPath)
			return err
		}
		return nil
	}

	// Local file fallback (still strictly SHA-256 & header verified!)
	if _, _, err := copyFileWithSHA256(sourceURL, destPartPath, 0755); err != nil {
		return fmt.Errorf("reading local update source %s: %w", sourceURL, err)
	}
	if _, err := verifyFileDigestAndHeader(destPartPath, expected, assetName); err != nil {
		_ = os.Remove(destPartPath)
		return err
	}
	return nil
}

type swapPlan struct {
	assetName  string
	targetPath string
	stagedPath string
	sha256     string
}

func renameWithRetry(src, dst string) error {
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		err := os.Rename(src, dst)
		if err == nil {
			return nil
		}
		lastErr = err
		time.Sleep(time.Duration(100*(attempt+1)) * time.Millisecond)
	}
	return lastErr
}

// atomicSwapFiles swaps every staged binary into its target path using .old backup renames.
// On ANY failure, every already-swapped target is restored immediately from its .old copy.
func atomicSwapFiles(plans []swapPlan) error {
	type doneEntry struct {
		targetPath string
		oldPath    string
		hadOld     bool
		movedNew   bool
	}
	done := make([]doneEntry, 0, len(plans))

	rollbackDone := func() {
		for i := len(done) - 1; i >= 0; i-- {
			d := done[i]
			if d.movedNew {
				_ = os.Remove(d.targetPath)
			}
			if d.hadOld {
				_ = renameWithRetry(d.oldPath, d.targetPath)
			}
		}
	}

	for _, p := range plans {
		oldPath := p.targetPath + ".old"
		hadOld := false
		if _, err := os.Stat(p.targetPath); err == nil {
			_ = os.Remove(oldPath)
			if err := renameWithRetry(p.targetPath, oldPath); err != nil {
				rollbackDone()
				return fmt.Errorf("backing up %s to %s: %w", p.targetPath, oldPath, err)
			}
			hadOld = true
		}
		entry := doneEntry{targetPath: p.targetPath, oldPath: oldPath, hadOld: hadOld}
		if err := renameWithRetry(p.stagedPath, p.targetPath); err != nil {
			done = append(done, entry)
			rollbackDone()
			return fmt.Errorf("moving staged %s to %s: %w", p.stagedPath, p.targetPath, err)
		}
		entry.movedNew = true
		done = append(done, entry)
	}
	return nil
}

type assetTarget struct {
	assetName  string
	targetPath string
	isDesktop  bool
	required   bool
}

func resolvePlatformInstallTargets(goos, goarch string) ([]assetTarget, error) {
	desktopExe := FindDesktopExecutable()
	daemonExe, _ := os.Executable()
	if daemonExe != "" {
		if resolved, err := filepath.EvalSymlinks(daemonExe); err == nil {
			daemonExe = resolved
		}
	}
	return buildPlatformAssetTargets(goos, goarch, desktopExe, daemonExe)
}

// buildPlatformAssetTargets computes OS/arch-appropriate release asset names and install paths.
// Linux targets never emit Windows .exe/.dll names.
func buildPlatformAssetTargets(goos, goarch, desktopExe, daemonExe string) ([]assetTarget, error) {
	var targets []assetTarget
	addUnique := func(t assetTarget) {
		if strings.TrimSpace(t.targetPath) == "" {
			return
		}
		clean := filepath.Clean(t.targetPath)
		for _, existing := range targets {
			if filepath.Clean(existing.targetPath) == clean {
				return
			}
		}
		t.targetPath = clean
		targets = append(targets, t)
	}

	switch goos {
	case "windows":
		if goarch != "amd64" {
			return nil, fmt.Errorf("unsupported Windows architecture: %s", goarch)
		}
		if desktopExe != "" {
			addUnique(assetTarget{assetName: "Unjess.exe", targetPath: desktopExe, isDesktop: true, required: true})
			desktopDir := filepath.Dir(desktopExe)
			for _, alt := range []string{"Unjess.exe", "unjess-desktop.exe"} {
				altPath := filepath.Join(desktopDir, alt)
				if filepath.Clean(altPath) != filepath.Clean(desktopExe) && fileExists(altPath) {
					addUnique(assetTarget{assetName: "Unjess.exe", targetPath: altPath, isDesktop: true, required: false})
				}
			}
			addUnique(assetTarget{assetName: "unjessd.exe", targetPath: filepath.Join(desktopDir, "unjessd.exe"), required: true})
			addUnique(assetTarget{assetName: "unjess-cli.exe", targetPath: filepath.Join(desktopDir, "unjess-cli.exe"), required: false})
			addUnique(assetTarget{assetName: "WebView2Loader.dll", targetPath: filepath.Join(desktopDir, "WebView2Loader.dll"), required: false})
		}
		if daemonExe != "" {
			addUnique(assetTarget{assetName: "unjessd.exe", targetPath: daemonExe, required: true})
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("no Windows update target paths found")
		}
		return targets, nil

	case "linux":
		var cliAsset, daemonAsset, desktopAsset string
		switch goarch {
		case "amd64":
			cliAsset = "unjess-linux-amd64"
			daemonAsset = "unjessd-linux-amd64"
			desktopAsset = "unjess-linux-desktop-amd64"
		case "arm64":
			cliAsset = "unjess-linux-arm64"
			daemonAsset = "unjessd-linux-arm64"
		default:
			return nil, fmt.Errorf("unsupported Linux architecture: %s", goarch)
		}
		if desktopExe != "" && desktopAsset != "" {
			addUnique(assetTarget{assetName: desktopAsset, targetPath: desktopExe, isDesktop: true, required: false})
		}
		if daemonExe != "" {
			addUnique(assetTarget{assetName: daemonAsset, targetPath: daemonExe, required: true})
			siblingCLI := filepath.Join(filepath.Dir(daemonExe), "unjess")
			if fileExists(siblingCLI) {
				addUnique(assetTarget{assetName: cliAsset, targetPath: siblingCLI, required: false})
			}
		}
		if desktopExe != "" {
			siblingCLI := filepath.Join(filepath.Dir(desktopExe), "unjess")
			if fileExists(siblingCLI) {
				addUnique(assetTarget{assetName: cliAsset, targetPath: siblingCLI, required: false})
			}
		}
		if len(targets) == 0 {
			return nil, fmt.Errorf("no Linux update target paths found")
		}
		return targets, nil

	default:
		return nil, fmt.Errorf("unsupported platform for self-update: %s/%s", goos, goarch)
	}
}

func resolveDigestForAsset(ctx context.Context, manifest VersionManifest, version string, assetName string, ghDigests map[string]string) (string, map[string]string, error) {
	_, manifestDigest := manifest.assetURLAndDigest(assetName)
	if d, err := normalizeSHA256(manifestDigest); err == nil {
		return d, ghDigests, nil
	}
	if ghDigests == nil {
		if rel, err := findReleaseByVersion(ctx, version, runtime.GOOS, runtime.GOARCH); err == nil {
			ghDigests = releaseAssetDigestMap(rel)
		} else {
			ghDigests = map[string]string{}
		}
	}
	if d, err := normalizeSHA256(ghDigests[assetName]); err == nil {
		return d, ghDigests, nil
	}
	return "", ghDigests, fmt.Errorf("missing SHA-256 digest for %s (v%s)", assetName, version)
}

// ApplyUpdate downloads, SHA-256 verifies, snapshots current binaries, and atomically stages
// the newest binary release for the current platform.
func ApplyUpdate(updateURL string) (map[string]any, error) {
	if strings.TrimSpace(updateURL) == "" {
		updateURL = DefaultUpdateURL
	}
	manifest, _, fetched := fetchManifest(updateURL)
	latestVersion := CurrentVersion
	if fetched && manifest.Version != "" {
		latestVersion = cleanVersionTag(manifest.Version)
	}
	if CompareVersions(latestVersion, CurrentVersion) <= 0 {
		return map[string]any{
			"status":          "ok",
			"current_version": CurrentVersion,
			"updated_to":      CurrentVersion,
			"restarting":      false,
			"message":         "Unjess is already up to date.",
		}, nil
	}

	targets, err := resolvePlatformInstallTargets(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}

	tmpDir := filepath.Join(RollbackDir(), ".tmp-update-"+latestVersion)
	if err := os.MkdirAll(tmpDir, 0755); err != nil {
		return nil, fmt.Errorf("creating temp update dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	ctx := context.Background()
	var ghDigests map[string]string
	var staged []swapPlan
	cleanupStaged := func() {
		for _, p := range staged {
			_ = os.Remove(p.stagedPath)
		}
	}
	defer func() {
		cleanupStaged()
	}()

	var snapshotTargets []string
	var restartExe string

	for _, t := range targets {
		assetURL, _ := manifest.assetURLAndDigest(t.assetName)
		if assetURL == "" {
			if t.required {
				return nil, fmt.Errorf("manifest for v%s is missing required URL for %s", latestVersion, t.assetName)
			}
			continue
		}
		var expectedHash string
		expectedHash, ghDigests, err = resolveDigestForAsset(ctx, manifest, latestVersion, t.assetName, ghDigests)
		if err != nil {
			if t.required {
				return nil, err
			}
			return nil, fmt.Errorf("refusing unverified update asset: %w", err)
		}

		partPath := filepath.Join(tmpDir, filepath.Base(t.targetPath)+"."+t.assetName+".part")
		if err := downloadAndVerify(ctx, assetURL, partPath, expectedHash, t.assetName); err != nil {
			return nil, fmt.Errorf("failed verifying %s for v%s: %w", t.assetName, latestVersion, err)
		}

		if err := os.MkdirAll(filepath.Dir(t.targetPath), 0755); err != nil {
			return nil, fmt.Errorf("creating directory for %s: %w", t.targetPath, err)
		}
		stagedPath := t.targetPath + ".staged"
		if _, _, err := copyFileWithSHA256(partPath, stagedPath, 0755); err != nil {
			return nil, fmt.Errorf("staging %s: %w", t.assetName, err)
		}
		if _, err := verifyFileDigestAndHeader(stagedPath, expectedHash, t.assetName); err != nil {
			_ = os.Remove(stagedPath)
			return nil, fmt.Errorf("post-stage verification failed for %s: %w", t.assetName, err)
		}

		staged = append(staged, swapPlan{
			assetName:  t.assetName,
			targetPath: t.targetPath,
			stagedPath: stagedPath,
			sha256:     expectedHash,
		})
		snapshotTargets = append(snapshotTargets, t.targetPath)
		if t.isDesktop {
			restartExe = t.targetPath
		}
	}

	if len(staged) == 0 {
		return nil, fmt.Errorf("no update targets could be staged for version %s", latestVersion)
	}

	// Snapshot current binaries BEFORE replacing so user can always roll back instantly.
	if _, err := SnapshotCurrentVersion(CurrentVersion, snapshotTargets, DefaultMaxRollbackBackups); err != nil {
		// Only warn-ignore if nothing existed yet (fresh install); otherwise return error so we never lose rollback.
		for _, tp := range snapshotTargets {
			if fileExists(tp) {
				return nil, fmt.Errorf("failed creating rollback snapshot of v%s before update: %w", CurrentVersion, err)
			}
		}
	}

	if err := atomicSwapFiles(staged); err != nil {
		return nil, fmt.Errorf("failed swapping update binaries: %w", err)
	}
	staged = nil

	// Clear stale version pin automatically when user explicitly updates past the pinned build.
	if pinned := GetPinnedVersion(); pinned != "" && CompareVersions(latestVersion, pinned) > 0 {
		_ = SetPinnedVersion("")
	}

	if restartExe == "" {
		restartExe = FindDesktopExecutable()
	}
	if restartExe == "" {
		if exe, err := os.Executable(); err == nil {
			restartExe = exe
		}
	}

	return map[string]any{
		"status":          "ok",
		"current_version": CurrentVersion,
		"updated_to":      latestVersion,
		"sha256_verified": true,
		"restarting":      true,
		"target_exe":      restartExe,
		"message":         fmt.Sprintf("Update v%s applied successfully (SHA-256 verified). Restarting Unjess...", latestVersion),
	}, nil
}

// ApplyUpdateToTarget downloads, SHA-256 verifies, snapshots, and atomically stages an update
// into targetExe using safe .old rename replacement.
func ApplyUpdateToTarget(updateURL string, targetExe string) (map[string]any, error) {
	if strings.TrimSpace(updateURL) == "" {
		updateURL = DefaultUpdateURL
	}
	manifest, _, fetched := fetchManifest(updateURL)
	latestVersion := CurrentVersion
	if fetched && manifest.Version != "" {
		latestVersion = cleanVersionTag(manifest.Version)
	}

	assetName := filepath.Base(targetExe)
	downloadURL, rawDigest := manifest.assetURLAndDigest(assetName)
	if downloadURL == "" {
		downloadURL = manifest.DownloadURL
		assetName = "Unjess.exe"
		if rawDigest == "" {
			rawDigest = manifest.DesktopSHA256
			if rawDigest == "" {
				rawDigest = manifest.SHA256
			}
		}
	}
	if downloadURL == "" {
		downloadURL = manifest.DaemonURL
		assetName = "unjessd.exe"
		rawDigest = manifest.DaemonSHA256
	}
	if downloadURL == "" {
		downloadURL = manifest.InstallerURL
		assetName = "Unjess-Setup.exe"
		rawDigest = manifest.InstallerSHA256
	}
	if downloadURL == "" {
		return nil, fmt.Errorf("no download URL found for v%s", latestVersion)
	}

	expectedHash, err := normalizeSHA256(rawDigest)
	if err != nil {
		return nil, fmt.Errorf("refusing unverified update for %s: %w", assetName, err)
	}

	cleanTarget := filepath.Clean(targetExe)
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0755); err != nil {
		return nil, fmt.Errorf("creating directory for %s: %w", cleanTarget, err)
	}

	partPath := cleanTarget + ".part"
	if err := downloadAndVerify(context.Background(), downloadURL, partPath, expectedHash, assetName); err != nil {
		return nil, err
	}
	stagedPath := cleanTarget + ".staged"
	if err := renameWithRetry(partPath, stagedPath); err != nil {
		_ = os.Remove(partPath)
		return nil, fmt.Errorf("preparing staged binary for %s: %w", cleanTarget, err)
	}
	defer os.Remove(stagedPath)

	if fileExists(cleanTarget) {
		_, _ = SnapshotCurrentVersion(CurrentVersion, []string{cleanTarget}, DefaultMaxRollbackBackups)
	}

	if err := atomicSwapFiles([]swapPlan{{
		assetName:  assetName,
		targetPath: cleanTarget,
		stagedPath: stagedPath,
		sha256:     expectedHash,
	}}); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":          "ok",
		"updated_to":      latestVersion,
		"sha256_verified": true,
		"restarting":      false,
		"target_exe":      cleanTarget,
		"message":         "Update downloaded and staged (SHA-256 verified). Restart Unjess to complete.",
	}, nil
}

// CalculateSHA256 returns hex-encoded SHA256 checksum of data.
func CalculateSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
