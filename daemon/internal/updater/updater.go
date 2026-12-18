// Package updater provides automatic update checks, manifest parsing, changelog merging,
// and safe binary staging for Unjess Desktop & Daemon.
package updater

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func init() {
	// Clean up any leftover .old binary from a previous update on startup
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			oldExe := resolved + ".old"
			if _, err := os.Stat(oldExe); err == nil {
				_ = os.Remove(oldExe)
			}
			dir := filepath.Dir(resolved)
			for _, name := range []string{"Unjess.exe.old", "unjess-desktop.exe.old", "unjessd.exe.old", "unjess-cli.exe.old", "WebView2Loader.dll.old"} {
				p := filepath.Join(dir, name)
				if _, err := os.Stat(p); err == nil {
					_ = os.Remove(p)
				}
			}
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
	Version           string           `json:"version"`
	PublishedAt       string           `json:"published_at"`
	Channel           string           `json:"channel"`
	DownloadURL       string           `json:"download_url"`
	InstallerURL      string           `json:"installer_url"`
	WebView2LoaderURL string           `json:"webview2_loader_url,omitempty"`
	DaemonURL         string           `json:"daemon_url"`
	SHA256            string           `json:"sha256,omitempty"`
	Notes             string           `json:"notes"`
	Changelog         []ChangelogEntry `json:"changelog"`
}

// BuiltinChangelog returns rich, detailed release notes for recent Unjess versions.
func BuiltinChangelog() []ChangelogEntry {
	return []ChangelogEntry{
		{
			Version: "3.3.13",
			Date:    "2026-12-18",
			Title:   "Unjess v3.3.13 - Clean Workspaces (Global Command & Task Logs)",
			Tag:     "LATEST",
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
	clean1 := strings.TrimSpace(v1)
	clean1 = strings.TrimPrefix(clean1, "v")
	clean1 = strings.TrimPrefix(clean1, "V")

	clean2 := strings.TrimSpace(v2)
	clean2 = strings.TrimPrefix(clean2, "v")
	clean2 = strings.TrimPrefix(clean2, "V")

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

// CheckForUpdates queries the update server or local mirror for newer versions and manifests.
func CheckForUpdates(updateURL string, autoUpdateEnabled bool) map[string]any {
	if strings.TrimSpace(updateURL) == "" {
		updateURL = DefaultUpdateURL
	}

	var manifest VersionManifest
	source := "builtin"
	fetched := false

	// 1. Try remote HTTP GET with 4s timeout (and check GitHub canonical manifest when using DefaultUpdateURL so CDN lag never hides a newer release)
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
		data, readErr := io.ReadAll(resp.Body)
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

	// 2. If remote fetch failed, check local mirror fallback if configured via UNJESS_UPDATE_MIRROR_DIR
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

	// If no manifest found, default latest version to CurrentVersion
	latestVersion := CurrentVersion
	if fetched && manifest.Version != "" {
		latestVersion = manifest.Version
	}
	if CompareVersions(CurrentVersion, latestVersion) > 0 {
		latestVersion = CurrentVersion
	}

	updateAvailable := CompareVersions(latestVersion, CurrentVersion) > 0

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

	// Sort merged changelog strictly descending by version so the newest is always on top!
	sort.SliceStable(mergedChangelog, func(i, j int) bool {
		return CompareVersions(mergedChangelog[i].Version, mergedChangelog[j].Version) > 0
	})

	// Ensure the newest entry has Tag = "LATEST" and older entries do NOT retain "LATEST"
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
		"status":              "ok",
		"current_version":     CurrentVersion,
		"latest_version":      latestVersion,
		"update_available":    updateAvailable,
		"auto_update_enabled": autoUpdateEnabled,
		"update_server_url":   updateURL,
		"download_url":        manifest.DownloadURL,
		"installer_url":       manifest.InstallerURL,
		"webview2_loader_url": manifest.WebView2LoaderURL,
		"daemon_url":          manifest.DaemonURL,
		"published_at":        manifest.PublishedAt,
		"notes":               manifest.Notes,
		"checked_at":          time.Now().Format("2006-01-02 15:04:05"),
		"source":              source,
		"changelog":           mergedChangelog,
	}
}

// sanitizeMojibake cleans up any double-encoded UTF-8 / Windows-1252 sequences (such as â€” or Ã¢â‚¬â€) in changelog text.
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

// stageBinary downloads or reads binary bytes and safely writes to targetPath via .old rename.
func stageBinary(sourceURL string, targetPath string, localMirrorFileName string) error {
	var newBytes []byte

	// 1. Check local mirror directory if configured via UNJESS_UPDATE_MIRROR_DIR
	if mirrorDir := strings.TrimSpace(os.Getenv("UNJESS_UPDATE_MIRROR_DIR")); mirrorDir != "" {
		mirrorPath := filepath.Join(mirrorDir, localMirrorFileName)
		if data, err := os.ReadFile(mirrorPath); err == nil && len(data) > 0 {
			newBytes = data
		}
	}

	// 2. Download from remote HTTP URL
	if len(newBytes) == 0 && (strings.HasPrefix(sourceURL, "http://") || strings.HasPrefix(sourceURL, "https://")) {
		client := &http.Client{Timeout: 90 * time.Second}
		resp, err := client.Get(sourceURL)
		if err != nil {
			return fmt.Errorf("failed downloading from %s: %w", sourceURL, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("download from %s returned HTTP %d", sourceURL, resp.StatusCode)
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("reading download stream: %w", err)
		}
		newBytes = data
	} else if len(newBytes) == 0 && sourceURL != "" {
		// Local file path fallback
		if data, err := os.ReadFile(sourceURL); err == nil && len(data) > 0 {
			newBytes = data
		}
	}

	if len(newBytes) == 0 {
		return fmt.Errorf("no binary data received from %s", sourceURL)
	}

	// Ensure target directory exists
	if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
		return fmt.Errorf("creating directory for %s: %w", targetPath, err)
	}

	// Rename current target to .old
	oldExe := targetPath + ".old"
	hasOld := false
	if _, err := os.Stat(targetPath); err == nil {
		_ = os.Remove(oldExe) // Remove stale .old
		if err := os.Rename(targetPath, oldExe); err != nil {
			return fmt.Errorf("renaming %s to %s: %w", targetPath, oldExe, err)
		}
		hasOld = true
	}

	// Write new binary
	if err := os.WriteFile(targetPath, newBytes, 0755); err != nil {
		if hasOld {
			_ = os.Rename(oldExe, targetPath)
		}
		return fmt.Errorf("writing new binary to %s: %w", targetPath, err)
	}

	return nil
}

// ApplyUpdate downloads and stages the newest binary release for the current running executable.
func ApplyUpdate(updateURL string) (map[string]any, error) {
	info := CheckForUpdates(updateURL, true)
	latestVersion, _ := info["latest_version"].(string)
	if latestVersion == "" {
		latestVersion = CurrentVersion
	}

	downloadURL, _ := info["download_url"].(string)
	daemonURL, _ := info["daemon_url"].(string)
	installerURL, _ := info["installer_url"].(string)

	isAvailable, _ := info["update_available"].(bool)
	if !isAvailable && CompareVersions(latestVersion, CurrentVersion) <= 0 {
		return map[string]any{
			"status":          "ok",
			"current_version": CurrentVersion,
			"updated_to":      CurrentVersion,
			"restarting":      false,
			"message":         "Unjess is already up to date.",
		}, nil
	}

	desktopExe := FindDesktopExecutable()
	daemonExe, _ := os.Executable()
	if daemonExe != "" {
		if resolved, err := filepath.EvalSymlinks(daemonExe); err == nil {
			daemonExe = resolved
		}
	}

	var updatedAny bool

	// 1. Stage desktop executable if found (and keep sibling Unjess.exe / unjess-desktop.exe in sync)
	if desktopExe != "" && downloadURL != "" {
		if err := stageBinary(downloadURL, desktopExe, "Unjess.exe"); err == nil {
			updatedAny = true
		}
		desktopDir := filepath.Dir(desktopExe)
		for _, altName := range []string{"Unjess.exe", "unjess-desktop.exe"} {
			altPath := filepath.Join(desktopDir, altName)
			if filepath.Clean(altPath) != filepath.Clean(desktopExe) && fileExists(altPath) {
				_ = stageBinary(downloadURL, altPath, "Unjess.exe")
			}
		}
	}

	// 2. Stage daemon executable
	if daemonExe != "" {
		targetURL := daemonURL
		mirrorName := "unjessd.exe"
		if targetURL == "" {
			targetURL = downloadURL
			mirrorName = "Unjess.exe"
		}
		if targetURL != "" {
			if err := stageBinary(targetURL, daemonExe, mirrorName); err == nil {
				updatedAny = true
			}
		}
	}

	// 3. Ensure sibling daemon & CLI are staged next to desktop executable
	// This permanently eliminates runtime dropper extraction for existing users upgrading via auto-update.
	if desktopExe != "" {
		desktopDir := filepath.Dir(desktopExe)
		if daemonURL != "" {
			siblingDaemon := filepath.Join(desktopDir, "unjessd.exe")
			if filepath.Clean(siblingDaemon) != filepath.Clean(daemonExe) {
				_ = stageBinary(daemonURL, siblingDaemon, "unjessd.exe")
			}
			siblingCli := filepath.Join(desktopDir, "unjess-cli.exe")
			if filepath.Clean(siblingCli) != filepath.Clean(daemonExe) {
				cliURL := strings.Replace(daemonURL, "unjessd.exe", "unjess-cli.exe", 1)
				if cliURL != daemonURL && cliURL != "" {
					_ = stageBinary(cliURL, siblingCli, "unjess-cli.exe")
				}
			}
			siblingWebView2 := filepath.Join(desktopDir, "WebView2Loader.dll")
			wv2URL, _ := info["webview2_loader_url"].(string)
			if wv2URL == "" {
				wv2URL = strings.Replace(daemonURL, "unjessd.exe", "WebView2Loader.dll", 1)
			}
			if wv2URL != daemonURL && wv2URL != "" {
				_ = stageBinary(wv2URL, siblingWebView2, "WebView2Loader.dll")
			}
		}
	}

	if !updatedAny {
		// Fallback: try staging downloadURL or installerURL into daemonExe
		fallbackURL := downloadURL
		if fallbackURL == "" {
			fallbackURL = installerURL
		}
		if daemonExe != "" && fallbackURL != "" {
			if err := stageBinary(fallbackURL, daemonExe, "Unjess.exe"); err != nil {
				return nil, fmt.Errorf("failed to stage update: %w", err)
			}
			updatedAny = true
		} else {
			return nil, fmt.Errorf("no update targets could be staged for version %s", latestVersion)
		}
	}

	restartExe := desktopExe
	if restartExe == "" {
		restartExe = daemonExe
	}

	return map[string]any{
		"status":          "ok",
		"current_version": CurrentVersion,
		"updated_to":      latestVersion,
		"restarting":      true,
		"target_exe":      restartExe,
		"message":         fmt.Sprintf("Update v%s applied successfully. Restarting Unjess...", latestVersion),
	}, nil
}

// ApplyUpdateToTarget stages an update into targetExe using safe Windows rename replacement.
func ApplyUpdateToTarget(updateURL string, targetExe string) (map[string]any, error) {
	info := CheckForUpdates(updateURL, true)
	latestVersion, _ := info["latest_version"].(string)
	if latestVersion == "" {
		latestVersion = CurrentVersion
	}

	downloadURL, _ := info["download_url"].(string)
	if downloadURL == "" {
		downloadURL, _ = info["daemon_url"].(string)
	}
	if downloadURL == "" {
		downloadURL, _ = info["installer_url"].(string)
	}

	if err := stageBinary(downloadURL, targetExe, "Unjess.exe"); err != nil {
		if !info["update_available"].(bool) {
			return map[string]any{
				"status":          "ok",
				"updated_to":      CurrentVersion,
				"message":         "Unjess is already up to date.",
				"current_version": CurrentVersion,
			}, nil
		}
		return nil, err
	}

	return map[string]any{
		"status":     "ok",
		"updated_to": latestVersion,
		"restarting": false,
		"target_exe": targetExe,
		"message":    "Update downloaded and staged. Restart Unjess to complete.",
	}, nil
}

// CalculateSHA256 returns hex-encoded SHA256 checksum of data.
func CalculateSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
