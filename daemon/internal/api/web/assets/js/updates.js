// -------------------------------------------------------------------------
// UPDATES & CHANGELOG CONTROL CENTER
// -------------------------------------------------------------------------
function showToast(message, type = 'info') {
  let container = document.getElementById('unjess-toast-container');
  if (!container) {
    container = document.createElement('div');
    container.id = 'unjess-toast-container';
    container.className = 'fixed bottom-5 right-5 z-50 flex flex-col space-y-2 pointer-events-none';
    document.body.appendChild(container);
  }

  // Deduplicate: If an existing toast with identical message exists, remove it immediately
  const existing = Array.from(container.children).find(el => el.dataset.toastMsg === message);
  if (existing) {
    existing.remove();
  }

  // Cap maximum active toasts to 3
  while (container.children.length >= 3) {
    container.removeChild(container.firstChild);
  }

  const toast = document.createElement('div');
  toast.dataset.toastMsg = message;
  toast.className = 'pointer-events-auto max-w-sm px-4 py-2.5 rounded-xl bg-zinc-900 border border-zinc-700/80 text-white text-xs shadow-2xl flex items-center space-x-2.5 transition-all duration-300 transform translate-y-2 opacity-0 select-text';

  let iconHtml = '<i data-lucide="info" class="w-4 h-4 text-zinc-300 flex-shrink-0"></i>';
  if (type === 'success') {
    iconHtml = '<i data-lucide="check-circle-2" class="w-4 h-4 text-emerald-400 flex-shrink-0"></i>';
  } else if (type === 'error') {
    iconHtml = '<i data-lucide="alert-circle" class="w-4 h-4 text-zinc-300 flex-shrink-0"></i>';
  }

  toast.innerHTML = `
    ${iconHtml}
    <span class="flex-1 font-medium leading-relaxed">${escapeHtml(message)}</span>
    <button type="button" class="text-zinc-500 hover:text-white transition p-0.5"><i data-lucide="x" class="w-3.5 h-3.5"></i></button>
  `;

  toast.querySelector('button')?.addEventListener('click', () => {
    toast.classList.add('opacity-0', 'translate-y-2');
    setTimeout(() => toast.remove(), 300);
  });

  container.appendChild(toast);
  lucide.createIcons();

  requestAnimationFrame(() => {
    toast.classList.remove('opacity-0', 'translate-y-2');
  });

  setTimeout(() => {
    if (toast.parentElement) {
      toast.classList.add('opacity-0', 'translate-y-2');
      setTimeout(() => toast.remove(), 300);
    }
  }, 4000);
}

function renderChangelog(changelog) {
  const container = document.getElementById('updates-changelog-container');
  if (!container) return;

  if (!Array.isArray(changelog) || changelog.length === 0) {
    const activeVer = state.settings?.current_version || window.UNJESS_VERSION || '';
    changelog = [
      ...(activeVer && activeVer !== '3.3.5' ? [{
        version: activeVer,
        date: "2026-12-23",
        title: `Unjess v${activeVer} — Live Release Notes Unavailable`,
        tag: "CURRENT",
        changes: [
          "Connected daemon version is running locally. Click Refresh Releases or Check for Updates when online to load full GitHub release notes and rollback history."
        ]
      }] : []),
      {
        version: "3.3.5",
        date: "2026-12-15",
        title: "Unjess v3.3.5 - Mobile Companion Wi-Fi Fix & Native Sidebar Browser Routing",
        tag: "UPDATE",
        changes: [
          "Fixed Mobile Companion & Remote Access not reachable over Wi-Fi/LAN: unjessd now automatically binds to 0.0.0.0 when mobile_enabled is true and exempts /assets/ from PIN auth so modular UI CSS/JS loads cleanly on mobile",
          "Fixed browser_use spawning standalone headless Chrome (~50% of runs when LLMs pass headless:true/false) instead of using Unjess Desktop's built-in Sidebar WebView2 browser",
          "Fixed Windows headless Chrome cleanup in BrowserUseSession.Close() to terminate the full child process tree (taskkill /F /T) instead of leaving orphan renderer processes"
        ]
      },
      {
        version: "3.3.4",
        date: "2026-12-15",
        title: "Unjess v3.3.4 - Token-Based Between-Turn Auto-Compaction Fix",
        tag: "UPDATE",
        changes: [
          "Fixed auto-compaction not firing between turns when the composer context ring reached 100% on heavy multi-tool conversations (<25 turns): turn startup now triggers CompactConversation() whenever uncompacted conversation tokens reach the model's safe auto-compact budget and logs the compaction step in the turn timeline"
        ]
      },
      {
        version: "3.3.3",
        date: "2026-12-14",
        title: "Unjess v3.3.3 - Zero Hardcoded Skills & MCP Server Presets",
        tag: "UPDATE",
        changes: [
          "Removed hardcoded builtin/preinstalled skills (reverse-engineer-anything, browser-use) and seeding logic so only user-installed skills in ~/.unjess/skills/ and .agents/skills/ are discovered",
          "Removed hardcoded MCP server presets (rea, filesystem, github, fetch) from Go daemon, CLI, and Desktop UI while preserving full custom server configuration in ~/.unjess/mcp.json",
          "Cleaned up preset UI cards, badges, and fallback prompts across index.html, skills-mcp.js, approvals.js, and tools/cli descriptions"
        ]
      },
      {
        version: "3.3.2",
        date: "2026-12-14",
        title: "Unjess v3.3.2 - Complete Go Core Modularization & Linux CI Headless Fix",
        tag: "UPDATE",
        changes: [
          "Decomposed the remaining large Go production files across internal/frontier/ (5 modules), internal/config/ (3 modules), internal/tools/definitions*.go (5 modules), internal/agent/manager & subagents, and internal/agent/turn*.go",
          "Extracted RunAgentTurn iteration phases and tool execution handlers into turn_step.go and turn_tools.go with new unit tests in turn_test.go",
          "Added --no-sandbox and --disable-dev-shm-usage for headless Chromium on Linux CI and refreshed README architecture docs and v3.3.1 desktop UI screenshot"
        ]
      },
      {
        version: "3.3.1",
        date: "2026-12-14",
        title: "Unjess v3.3.1 - 100% Offline Vendored UI, Decomposed Agent Loop & GitHub CI",
        tag: "UPDATE",
        changes: [
          "Vendored Tailwind CSS, Lucide, Marked, DOMPurify, Highlight.js, and Mermaid locally under /assets/vendor/ with zero external CDN requests on startup",
          "Decomposed RunAgentTurn setup and pre-exit verification guards into turn_setup.go and turn_guards.go with dedicated unit test coverage",
          "Added GitHub Actions CI (.github/workflows/ci.yml) verifying Go tests, offline Web UI / JS checks, and Rust desktop compilation on every push and PR"
        ]
      },
      {
        version: "3.3.0",
        date: "2026-12-14",
        title: "Unjess v3.3.0 - Modular Architecture Refactoring",
        tag: "UPDATE",
        changes: [
          "Split the monolithic 17,900-line embedded_index.html into modular HTML, CSS (9 stylesheets), and classic JS (24 modules) served via go:embed all:web",
          "Modularized the Rust desktop shell (crates/unjess-desktop) into focused modules (types, daemon, cdp, bridge, main)",
          "Refactored Go daemon monoliths (agent.go, tools.go, server.go, cli/commands.go, and frontier/security/skills/config/codeintel/mcp) into cohesive domain files with zero behavioral regressions"
        ]
      },
      {
        version: "3.2.10",
        date: "2026-12-13",
        title: "Unjess v3.2.10 - Running Background Tasks Pill, Chat Links in Sidebar Browser & Browser Awareness",
        tag: "UPDATE",
        changes: [
          "Added a live Running Background Tasks pill & popover (with 1-click Cancel Task / Stop button) in the composer whenever background servers or processes are active",
          "Clicking any http:// or https:// link inside chat messages now opens directly in Unjess's built-in Sidebar Browser",
          "Made browser_use always available in Coding mode with a natural, non-nagging system prompt note so the agent knows it can open/screenshot live previews when helpful without spamming on routine edits"
        ]
      },
      {
        version: "3.2.9",
        date: "2026-12-13",
        title: "Unjess v3.2.9 - Composer Turbo / Review Execution Permission Selector",
        tag: "UPDATE",
        changes: [
          "Added a sleek Turbo / Review permission selector right next to the model picker in the composer (Turbo runs commands automatically by default; Review asks for your approval before executing shell commands across Coding and Freehand modes)"
        ]
      },
      {
        version: "3.2.8",
        date: "2026-12-13",
        title: "Unjess v3.2.8 - Compact Heavy Turns Fix, Live Thinking Stream & Cleaner Composer",
        tag: "UPDATE",
        changes: [
          "Fixed Compact button doing nothing on 2-3 turn chats containing a giant tool-heavy turn (>32 KB) by advancing the compaction cutoff past completed heavy turns",
          "Fixed live Thinking stream not displaying while running (always renders .thinking-stream-pre, auto-opens active thinking block, and updates its live timer)",
          "Removed the stacked Freehand and Context-full banners above the composer so the UI stays clean (Freehand tooltip + red context ring are sufficient)"
        ]
      },
      {
        version: "3.2.7",
        date: "2026-12-13",
        title: "Unjess v3.2.7 - Freehand Mode (Frontier), Live Resource Meter & Self-Compaction Tool",
        tag: "UPDATE",
        changes: [
          "Added Freehand Mode (pill next to Coding/Chat + /freehand) with a frontier-models-only advisory notice, ultra-lean ~200-word runtime prompt, and just 2 tools (run_command + compact_context)",
          "Added a live resource meter ([Meter: ctx | cost | time | step]) appended to tool results across all modes without busting the KV prompt cache",
          "Added model-callable compact_context tool across Coding and Freehand modes so the agent can proactively compact its own context after major research phases"
        ]
      },
      {
        version: "3.2.6",
        date: "2026-12-13",
        title: "Unjess v3.2.6 - Prompt Caching, Cache-Hit Tracking & Prefix Stability",
        tag: "UPDATE",
        changes: [
          "Enabled Anthropic prompt caching (cache_control: ephemeral on system prompt, tool definitions, and rolling message history) for up to 90-95% input cost savings on long agent loops",
          "Parsed real cache hit/write tokens across Anthropic, OpenAI/OpenRouter/Qwen/Kimi, DeepSeek, and Google Gemini, with cache-adjusted cost and savings tracking",
          "Reordered dynamic workspace/git overview after the static system prompt prefix so KV prompt caches stay hot across turns, and added Cache Hit % & Savings to the Usage & Cost dashboard"
        ]
      },
      {
        version: "3.2.5",
        date: "2026-12-13",
        title: "Unjess v3.2.5 - December 2026 Model Catalog, 1M Context Limits & Popover Details Fix",
        tag: "UPDATE",
        changes: [
          "Updated cloud model catalog, context windows, and pricing for December 2026 releases: Gemini 4 Carbon & Neon (1M), Claude 5.5 Opus/Sonnet/Haiku (1M), GPT-6.3 Astra (1M), Qwen 4 Max & 35B-A3B (1M), DeepSeek V4/V4.1 (1M), Kimi K3.1 Pro (1M), GLM-5.3 (1M), Mistral Large 4 (1M), and Grok 4.7 (500k) / 4.3 (1M)",
          "Fixed the Details button inside the composer Context Window popover so it opens the full Usage & Context modal",
          "Wired model switching (setModel) to immediately refresh the composer context ring and auto-compact budget"
        ]
      },
      {
        version: "3.2.4",
        date: "2026-12-13",
        title: "Unjess v3.2.4 - Disk-Saved Pasted Images, DeepSeek Flash Compaction & Composer Context Ring",
        tag: "UPDATE",
        changes: [
          "Saved all Ctrl+V pasted and attached images to .unjess_attachments/ on disk with exact original bytes and injected their saved_path into the agent prompt",
          "Lowered DeepSeek V4.1 Flash auto-compaction ceiling to 110k tokens (and earlier 200k/320k char tool pruning) to prevent context-rot hallucinations",
          "Replaced the standalone Compact button with a circular context-window ring icon & popover inside the composer (with Compact Now, New Chat, and Auto-Compact toggle) plus an inline warning bar when context gets full"
        ]
      },
      {
        version: "3.2.3",
        date: "2026-12-09",
        title: "Unjess v3.2.3 - Frameless Custom Desktop Title Bar",
        tag: "UPDATE",
        changes: [
          "Replaced the native Windows title bar with a unified frameless header bar featuring integrated minimize, maximize/restore, and close controls",
          "Added native window dragging across empty header space, double-click to maximize/restore, and automatic maximize icon sync with Windows Snap"
        ]
      },
      {
        version: "3.2.2",
        date: "2026-12-09",
        title: "Unjess v3.2.2 - Matte Ceramic Polish (Model Dropdown & Active Chat Pill)",
        tag: "UPDATE",
        changes: [
          "Fixed overlapping/transparent sticky group headers when scrolling the Model Selector dropdown",
          "Removed the curved left white edge on active sidebar conversation rows for a cleaner raised ceramic pill"
        ]
      },
      {
        version: "3.2.1",
        date: "2026-12-09",
        title: "Unjess v3.2.1 - Skills Library Search, Scope Filter & Sorting",
        tag: "UPDATE",
        changes: [
          "Added instant client-side search (by name, description, #triggers, scope, or repo), scope filter (All / Workspace / Global / Preinstalled), and sorting (Name A-Z, Name Z-A, Scope, Most Triggers) to the Skills Library"
        ]
      },
      {
        version: "3.2.0",
        date: "2026-12-09",
        title: "Unjess v3.2.0 - Matte Ceramic UI Redesign (Dark & Light) & Live-Streaming Performance Fix",
        tag: "UPDATE",
        changes: [
          "Complete Matte Ceramic Desktop UI redesign with Volcanic Basalt (Dark) and Kiln Porcelain (Light) themes in Settings > Display, custom ceramic dialogs replacing native browser popups, and 100% feature parity",
          "Fixed severe UI lag during long AI runs: fixed updateLiveTurnDOM fast path, stopped running Highlight.js/Mermaid mid-stream, added live poll in-flight guard & hidden-tab skip, and slimmed /api/harness/live payloads"
        ]
      },
      {
        version: "3.1.10",
        date: "2026-12-09",
        title: "Unjess v3.1.10 - Distinct Question Notification Sound",
        tag: "UPDATE",
        changes: [
          "Added a distinct 3-note rising chime when Unjess asks you a question (separate from the completion chime), plus Test Done and Test Question buttons in Settings"
        ]
      },
      {
        version: "3.1.9",
        date: "2026-12-09",
        title: "Unjess v3.1.9 - Scheduled Task Model & New-Chat Option, Plus Sidebar Drag-to-Reorder",
        tag: "UPDATE",
        changes: [
          "Added per-task Primary Model selection (with automatic provider routing) and an opt-in 'Create a new chat in project on each run' option for Scheduled Tasks, plus an Open Chat button on task cards",
          "Added drag-to-reorder for Projects and Workspace Folders in the sidebar with glowing drop-position highlight indicators and persistent ordering"
        ]
      },
      {
        version: "3.1.8",
        date: "2026-12-09",
        title: "Unjess v3.1.8 - UI Responsiveness, Optimistic Updates & Daemon State Optimization",
        tag: "UPDATE",
        changes: [
          "Made opening chats and moving/renaming projects instant via optimistic UI updates, DocumentFragment batching, and deferred syntax/Mermaid hydration",
          "Scoped Lucide icon rendering and added a global <0.1ms short-circuit, eliminated duplicate sidebar rebuilds, and stopped rendering hidden Files/Browser tabs on chat switches",
          "Switched daemon state persistence to compact JSON (~3x faster, ~40% smaller), throttled .bak writes to 60s, and moved disk/Git/MCP scans outside hm.mu.RLock()"
        ]
      },
      {
        version: "3.1.7",
        date: "2026-12-08",
        title: "Unjess v3.1.7 - Context Overflow Guard, Byte-Capped Tool Output & Universal Recovery",
        tag: "UPDATE",
        changes: [
          "Fixed prompt-too-long crashes (e.g. 1.4M+ tokens on early turns) caused by minified/base64 lines bypassing run_command and read_file truncation",
          "Added hard 120 KB output budget & 4,000-char line cap to read_file and enforced 30 KB byte fallback on line-truncated run_command outputs",
          "Added pre-flight hard context ceiling (80% of model limit) and universal overflow recovery that trims oversized tool outputs even on step 1-2"
        ]
      },
      {
        version: "3.1.6",
        date: "2026-12-08",
        title: "Unjess v3.1.6 - Non-Destructive Compaction, Workspace Folders, Project Renaming, Quick Chats & Completion Sound",
        tag: "UPDATE",
        changes: [
          "Fixed auto-compaction wiping visible chat transcripts on long conversations: all original turns now remain scrollable while LLM context compacts cleanly in the background",
          "Fixed Quick Chats being treated as projects: clicking '+' starts a lightweight Quick Chat immediately, uses a shared scratchpad without spawning per-chat folders, and stays isolated across reloads",
          "Added default-on completion sound notification (Web Audio chime) when Unjess finishes a request, with Settings toggle and Test button",
          "Added collapsible Workspace Folders (e.g. grouping related projects via drag-and-drop or move button) and custom project display renaming in the sidebar without renaming folders on disk"
        ]
      },
      {
        version: "3.1.5",
        date: "2026-11-28",
        title: "Unjess v3.1.5 - Clean Minimalist Header, Gemma 4 Native Tool Call Parser & Thinking Off Control",
        tag: "UPDATE",
        changes: [
          "Removed top-bar and chat sub-header clutter (version/engine status pills, workspace dropdown, git badge, and secondary chat header bar) for a distraction-free chat view",
          "Added native Gemma 4 `<|tool_call>call:NAME{...}<tool_call|>` parser, `chat_template_kwargs: {enable_thinking: false}` when Thinking is set to Off, and automatic tool-call continuation in Chat mode"
        ]
      },
      {
        version: "3.1.4",
        date: "2026-11-28",
        title: "Unjess v3.1.4 - Rich Markdown, Syntax Highlighting, Mermaid & Sandboxed HTML UI Widgets",
        tag: "UPDATE",
        changes: [
          "Upgraded chat response renderer to GFM Markdown (marked + DOMPurify) with Highlight.js syntax highlighting, Copy & Collapse buttons on code blocks, GitHub-style Callout Alerts, and Mermaid.js diagrams",
          "Added render_ui_widget tool and fenced widget block renderer to display rich interactive HTML/CSS/SVG/JS cards safely inside auto-resizing sandboxed iframes"
        ]
      },
      {
        version: "3.1.3",
        date: "2026-11-26",
        title: "Unjess v3.1.3 - Project Removal with Confirmation Dialog & Hidden-by-Default Right Sidebar",
        tag: "UPDATE",
        changes: [
          "Added project removal button (trash icon) on project folders in the left sidebar and workspace switcher dropdown with a dedicated confirmation modal before removing the project and its chat sessions",
          "Changed the Right Inspector sidebar (Diffs | Browser | Controls) to start hidden by default on startup for a cleaner, distraction-free chat workspace (still opens on demand or when toggling Browser / Inspector)"
        ]
      },
      {
        version: "3.1.2",
        date: "2026-11-26",
        title: "Unjess v3.1.2 - Automatic Update Polling, Top-Bar Restart & Update Button & Quick Chats Fix",
        tag: "UPDATE",
        changes: [
          "Added prominent one-click 'Restart & Update (vX.Y.Z)' button directly in the top header bar whenever a new version is available",
          "Added automatic background update polling (on startup and every 15 minutes) across both unjess.si and the GitHub release manifest so new releases appear automatically",
          "Fixed Quick Chats being absorbed into the Projects folder tree when given custom titles or reloaded across daemon restarts",
          "Synchronized both Unjess.exe and unjess-desktop.exe sibling binaries during in-app updates with automatic .old backup cleanup on restart"
        ]
      },
      {
        version: "3.1.1",
        date: "2026-11-25",
        title: "Unjess v3.1.1 - Response Clarity, Cross-Turn Memory Retention, Model Search & Starred Favorites",
        tag: "UPDATE",
        changes: [
          "Eliminated cross-turn tool history amnesia: buildConversationHistoryMessages now preserves all file-mutating tool calls and final verification steps instead of dropping calls after step 12",
          "Fixed CompactConversation live-turn struct extraction, auto-attached PLAN.md into <workspace_overview>, and silenced pre-exit scratch cleanup so internal checks never hijack user-facing replies",
          "Added Antigravity / OpenCode communication & work-efficiency protocol (direct answer first, clear 'What Works vs. What Is Missing' structure, batched commands, and no unsolicited desktop GUI hijacking)",
          "Added instant multi-token Model Search, ★ Starred model pinning (persisted to config.yaml), GFM Markdown table/list/link renderer, and separate 'Ollama Cloud (Local)' vs. 'Ollama API' routing"
        ]
      },
      {
        version: "3.1.0",
        date: "2026-11-24",
        title: "Unjess v3.1.0 - Native Sidebar Browser (WebView2), Persistent Sessions & Transient Retry Hardening",
        tag: "UPDATE",
        changes: [
          "Added embedded Native Sidebar Browser (child WebView2) docked alongside Chat and in the Browser tab — zero iframe restrictions, real GPU rendering, and no headless CDP bot flags",
          "Persistent Browser Sessions & Human Handoff: Preserves logins, cookies, and localStorage across restarts in %LOCALAPPDATA%\\Unjess\\browser_webview so you and the agent share authenticated web sessions",
          "Live Agent Browser Auto-Open & Set-of-Mark Bridge: Automatically opens the Sidebar Browser when browser_use runs, indexing [1..N] DOM elements via native ExecuteScript and capturing screenshots in-process",
          "Added automatic exponential backoff retries for transient upstream LLM errors (503, 429, 502, 504, 529), orphaned workspace pruning, workspace removal endpoints, and skill folder frontmatter normalization"
        ]
      },
      {
        version: "3.0.9",
        date: "2026-11-20",
        title: "Unjess v3.0.9 - Workspace Context Isolation & Opt-In Strict Workspace Sandbox",
        tag: "UPDATE",
        changes: [
          "Scoped buildRecentSessionsSummary strictly to the active workspace so unrelated project sessions and snippets no longer leak into prompts",
          "Changed memory_save default scope to 'workspace' and enforced exact normalized workspace boundaries in SearchMemories and FormatForSystemPrompt",
          "Added opt-in Strict Workspace Sandbox toggle (OFF by default in Settings, Right Inspector Controls, and CLI /sandbox) locking reads, writes, searches, visual QA, and shell command paths strictly to the active workspace"
        ]
      },
      {
        version: "3.0.8",
        date: "2026-11-20",
        title: "Unjess v3.0.8 - Collapsible Sidebar Folders & Sections + Finish-Reply Scroll Fix",
        tag: "UPDATE",
        changes: [
          "Made individual project folders collapsible so nested conversations under each workspace can be toggled cleanly with persistent state",
          "Added collapsible Projects and Quick Chats section headers to hide sidebar clutter while preserving workspace conversation grouping",
          "Fixed chat viewport jumping up to the user prompt or top of thread when AI finishes replying (removed off-layout content-visibility sizing drift, added overflow-anchor: none, and tracked user scroll intent)"
        ]
      },
      {
        version: "3.0.7",
        date: "2026-11-18",
        title: "Unjess v3.0.7 - Model-Aware Auto-Compaction, 250k Context Ceiling & Overflow Recovery",
        tag: "UPDATE",
        changes: [
          "Wired model-aware auto-compaction honoring enable_compaction (~65% of model context, capped at 250k tokens on 1M+ windows)",
          "Connected warm-prefix LLM summarization and automatic >24 turn conversation compaction without silent turn drops",
          "Scaled intra-turn tool pruning per model and added automatic context_length_exceeded overflow recovery"
        ]
      },
      {
        version: "3.0.6",
        date: "2026-11-18",
        title: "Unjess v3.0.6 - Bundle WebView2Loader.dll in Windows Installer & Portable ZIP",
        tag: "UPDATE",
        changes: [
          "Embedded WebView2Loader.dll inside Unjess-Setup.exe so Unjess.exe launches cleanly after installation without missing DLL errors",
          "Added dynamic Windows Known-Folder Desktop shortcut resolution (supports OneDrive Desktop) and explicit install path confirmation",
          "Published self-contained Unjess-Portable-win64.zip with Unjess.exe, WebView2Loader.dll, unjessd.exe, and unjess-cli.exe"
        ]
      },
      {
        version: "3.0.5",
        date: "2026-11-15",
        title: "Unjess v3.0.5 - Fresh Desktop Shell Build, Resource Version & Installer Sync",
        tag: "UPDATE",
        changes: [
          "Rebuilt Unjess.exe desktop shell and embedded UI fallback from current source instead of legacy v2.9.0/v3.0.0 assets",
          "Updated Windows PE resource version metadata in Unjess.exe, unjessd.exe, and unjess-cli.exe to v3.0.5",
          "Synchronized installer scripts, version manifests, and unjess.si release links with SHA-256 verified v3.0.5 binaries"
        ]
      },
      {
        version: "3.0.4",
        date: "2026-11-15",
        title: "Unjess v3.0.4 - Ollama API UI Rename & Provider Selection Persistence Fix",
        tag: "UPDATE",
        changes: [
          "Renamed 'Ollama Cloud' labels to 'Ollama API' across Settings, model selectors, and backend model discovery",
          "Fixed setModel() and Save All Settings resetting Active LLM Provider from ollama-api back to local ollama when selecting hosted Ollama API models",
          "Preserved ollama-api selection across syncs/saves when an Ollama API key is configured, and added automatic :cloud fallback to OllamaAPIBaseURL when local Ollama is offline"
        ]
      },
      {
        version: "3.0.3",
        date: "2026-11-15",
        title: "Unjess v3.0.3 - Ollama Cloud Routing & Live Model Discovery Fix",
        tag: "UPDATE",
        changes: [
          "Preserved explicit ollama-api provider in DetectProvider so :cloud and hosted Ollama Cloud models route to OllamaAPIBaseURL instead of local Ollama or Qwen",
          "Added live Ollama Cloud (/api/tags) Bearer-authenticated model discovery and normalized Ollama Cloud base URL handling",
          "Added dedicated Ollama Cloud Base URL Fetch button and accurate per-endpoint model counts in Settings"
        ]
      },
      {
        version: "3.0.0",
        date: "2026-11-01",
        title: "Unjess 3.0 Milestone: Architecture Unification, Dynamic Prompt Raising & Silent Windows Execution",
        tag: "UPDATE",
        changes: [
          "Unjess 3.0 Major Milestone: Fully unified autonomous Go daemon, Rust Wry/Tao desktop shell, and zero-dependency terminal CLI",
          "Dynamic Prompt Field Auto-Raise: Zero-latency 120 FPS auto-resizing textarea smoothly raising prompt dock up to 240px (10-12 lines)",
          "Silent Windows Background Daemon: Built with PE32+ GUI subsystem (-H=windowsgui) eliminating CMD popups",
          "GGUF & Local Provider Path Routing: Direct handling of Windows drive paths (E:\\models\\...) and .gguf files to llamacpp/lmstudio",
          "Dynamic Model Discovery: Probing /v1/models on llama-server and LM Studio with dedicated test controls",
          "Interactive Chat Session Renaming: Seamless inline renaming (pencil icon, double-click, header button) with atomic state persistence"
        ]
      },
      {
        version: "2.9.9",
        date: "2026-11-01",
        title: "Interactive Chat Session Renaming & Dynamic Prompt Raising",
        tag: "UPDATE",
        changes: [
          "Interactive Chat Session Renaming: Added inline rename button (pencil icon) and double-click to rename conversations across both project workspace trees and quick chats",
          "Header Session Renaming: Clickable middle header session title with dedicated rename button for instant title updates",
          "Dynamic Prompt Field Auto-Resize: Textarea smoothly raises and expands up to 240px (10-12 lines) as user types multi-line prompts, eliminating cramped single-line scrolling and resetting cleanly on send",
          "Conversation Rename REST API: Added POST and PATCH /api/harness/conversations/{id}/rename with atomic title persistence in ~/.unjess/state.json"
        ]
      },
      {
        version: "2.9.8",
        date: "2026-11-01",
        title: "Silent Windows Daemon Execution (-H=windowsgui) & GGUF Local Provider Routing",
        tag: "UPDATE",
        changes: [
          "Silent Windows Daemon Execution: Built unjessd.exe with -H=windowsgui linker flag (PE32+ GUI subsystem) to eliminate terminal/cmd popups",
          "GGUF & Windows Path Provider Routing: Fixed provider detection so Windows absolute file paths (e.g. E:\\models\\...) and .gguf files route cleanly to llama.cpp / LM Studio rather than failing with Ollama 'invalid model name' error",
          "OpenAI /v1 Base URL Normalization: Automatically ensures llama.cpp and LM Studio endpoints call /v1/chat/completions even if user specifies root port URL",
          "Active Provider Synchronization: Synchronizes active provider in settings and chat execution payload when selecting models from local providers"
        ]
      },
      {
        version: "2.9.7",
        date: "2026-11-01",
        title: "Dynamic Model Discovery for llama.cpp & LM Studio, Test & Fetch Controls",
        tag: "UPDATE",
        changes: [
          "Automated llama.cpp Model Discovery: Directly queries /v1/models on llama-server to populate active GGUF models into UI dropdowns",
          "LM Studio Discovery: Directly queries /v1/models on LM Studio server with automatic optgroup categorization",
          "Instant Settings Probing: Added dedicated 'Fetch' model discovery controls for llama.cpp and LM Studio endpoints",
          "Dynamic Runtime Versioning: Complete unification of runtime versioning across daemon, CLI, desktop shell, and system prompts"
        ]
      },
      {
        version: "2.9.6",
        date: "2026-11-01",
        title: "Terminal-Bench 4.0 Near-Miss Hardening & Dynamic Execution Parity",
        tag: "UPDATE",
        changes: [
          "Terminal-Bench 4.0 Near-Miss Hardening: Pre-exit verifier guard and automated residual convergence checks",
          "Dynamic Runtime Versioning: Unified canonical version across Go daemon, CLI, settings API, and agent self-knowledge prompts",
          "Headless Execution Reliability: Streamlined subprocess monitoring and graceful container cleanup"
        ]
      },
      {
        version: "2.3.8",
        date: "2026-10-31",
        title: "Execution-Surface Verification Doctrine, Symbolic Adversarial Testing & Domain Rule Validation",
        tag: "UPDATE",
        changes: [
          "Execution-Surface Verification Doctrine: Enforces active independent test execution on changed paths with zero tolerance for partial passes ('3 of 4 passed' is treated as failure until 100% clean)",
          "Symbolic & Mathematical Grader Hardening: Added explicit handling for symbolic edge cases including set unions, integration constants (+ C), piecewise expressions, units stripping, boxed LaTeX extraction, and tuple structures",
          "Domain Rule & Classification Alignment: Enforces strict evaluation of rule ordering, exclusion semantics in mutual exclusion pairs, strict vs non-strict inequalities, and ground truth validation",
          "Continuous Self-Correction Loop: Mandates immediate iterative root-cause fixes before concluding any execution turn"
        ]
      },
      {
        version: "2.3.7",
        date: "2026-10-31",
        title: "Harness Hardening: Negative File Constraints, Autonomous Continuation Invariants & Catalog Optimization",
        tag: "UPDATE",
        changes: [
          "Negative File Constraints & Protected Paths: Automatically parses negative constraints from task prompts ('Do not modify /app/...') and locks write_file, edit_file, and mutating bash commands with PermissionDenied",
          "Autonomous Continuation Invariant: Detects intermediate narration commentary ('I will now test...', 'Let me inspect...') or empty reasoning turns, injecting immediate system guidance to keep execution active instead of exiting prematurely",
          "Subagent Model Catalog Optimization: Only injects the full 25-model subagent catalog when tasks explicitly reference parallel workers, delegation, or models, slashing system prompt token bloat",
          "Active Tool Surface Unification: Dynamic tool definition filtering respecting per-turn disabled tool sets and unified MCP tool registration"
        ]
      },
      {
        version: "2.3.5",
        date: "2026-10-31",
        title: "Antigravity 7-Point Harness Engine: Smart Micro-Compaction, 30KB Output Windowing & AST Tool Alignment",
        tag: "UPDATE",
        changes: [
          "Smart Micro-Compaction & Token Conservation: Compacts historical assistant turns and superseded file-read tool outputs into dense single-line references once context exceeds 140,000 characters, maximizing KV-cache reuse while avoiding context window overflow",
          "Output Windowing & Truncation Caching: Caches terminal tool outputs >30,000 bytes or 300 lines to disk with head, error-context, and tail slicing, preventing context exhaustion from verbose build and test outputs",
          "12-Tool Core Routing & Adaptive Tool Search: Replaced monolithic tool schemas with 12 foundational tools and dynamic runtime tool search, saving thousands of tokens per prompt",
          "Hardened Smart File Editing: Advanced multi-pass fuzzy matching with auto-strip of markdown/line numbers and relative indentation preservation for zero-failure file edits",
          "Tool Call Aliasing & Auto-Repair: Automatic normalization of hallucinated tool names and fuzzy JSON parameter repair for unformatted model outputs",
          "Autonomous Prompt Optimization & Zero Double-Thinking: Ultra-lean system instructions preventing duplicate <think> blocks on reasoning-capable models and automatic scratch file cleanup"
        ]
      },
      {
        version: "2.3.4",
        date: "2026-10-31",
        title: "Unified Antigravity-Style Activity Timeline, Lag-Free Typing & Crisp Tool Status Dots",
        tag: "UPDATE",
        changes: [
          "Unified Antigravity-Style Activity Timeline: Replaced fragmented multi-box execution trace with a single unified chronological timeline list in Agent Activity — clean compact rows with friendly action labels, duration badges, and inline expandable details",
          "100% Lag-Free Typing: Eliminated UI thread DOM thrashing by caching structural signatures and diff calculations, ensuring instant keystroke response in the chat textarea even while the agent is actively executing",
          "Crisp, Solid Status Dots: Fixed status dot visibility across all tool calls and execution steps with dedicated solid core indicators and surrounding pulse animations that never clip or disappear"
        ]
      },
      {
        version: "2.3.3",
        date: "2026-10-31",
        title: "Strict Hidden-by-Default Activity Traces & Execution Details",
        tag: "UPDATE",
        changes: [
          "Hidden-by-Default Activity Traces: Enforced strict collapsed-by-default behavior across Agent Activity trace, execution steps, tool call details, and reasoning tokens both during live streaming and upon completion",
          "Zero Visual Clutter: Live streaming displays only clean animated status row and streamed markdown text unless details are explicitly expanded by the user",
          "Persistent User Toggle State: Details only expand when user explicitly clicks [Show details], preserving state seamlessly across streaming updates"
        ]
      },
      {
        version: "2.3.2",
        date: "2026-10-31",
        title: "Changes & Code Diffs Inspector Panel & Clean Chat Stream",
        tag: "UPDATE",
        changes: [
          "Code Changes & Diffs Inspector: Transformed right inspector sidebar into dedicated file diffs view with addition/deletion stats (+A -D), unified diffs, and individual hunk reversion",
          "Eliminated Duplicate Thinking: Fixed UI logic so reasoning tokens render strictly once in Model Thinking & Reasoning rather than duplicating in planning step details",
          "Ultra-Clean Chat Feed: Removed code diffs from the chat message feed completely, showing only assistant answers and collapsed Execution Trace pills with interactive Diff buttons"
        ]
      },
      {
        version: "2.3.1",
        date: "2026-10-31",
        title: "MCP Large Payload & Binary Attachment Interceptor",
        tag: "UPDATE",
        changes: [
          "Automatic Binary Extraction: Automatically intercepts large Base64 / binary file payloads (PDFs, images, archives) returned by email, fetch, or file MCP tools and extracts them directly to workspace downloads/",
          "Context Window Protection: Replaces multi-megabyte Base64 payload blobs with clean disk file pointers, preventing context truncation and token exhaustion",
          "Full Binary Parity: Instant support for PDF, PNG, JPEG, WEBP, ZIP, DOCX, and raw binaries with clean metadata (filePath, status, size_bytes)"
        ]
      },
      {
        version: "2.3.0",
        date: "2026-10-30",
        title: "Persistent Task Scheduler, CLI Session Isolation, Quoting Fixes & Tooling Upgrades",
        tag: "UPDATE",
        changes: [
          "Persistent Task Scheduler: Native cron, wall-clock, and interval scheduler engine running persistently in background daemon with REST API, CLI /schedule command, and Desktop GUI management tab",
          "CLI Session Isolation: Enforced clean, dedicated conversation sessions for CLI launches, eliminating cross-GUI context leakage",
          "Windows Execution Robustness: Git Bash auto-routing and PowerShell Base64 -EncodedCommand execution preventing quote stripping on Windows",
          "Large File Streaming: Added start_line and end_line range slicing with streaming reader in read_file primitive for massive files",
          "Plan Mode Scratchpad Allowance: Permitted write_file in scratch/ and .tmp/ directories during Plan Mode for non-destructive diagnostic exploration",
          "CLI Trace Compaction: Support for collapsible single-line tool execution traces with /trace and Ctrl+O toggles"
        ]
      },
      {
        version: "2.2.4",
        date: "2026-10-30",
        title: "Hotfix: Clean JavaScript Execution, Lucide Icon Restoration & UI Reactivity",
        tag: "UPDATE",
        changes: [
          "JavaScript Engine Fix: Eliminated trailing syntax error in desktop interface ensuring 100% clean evaluation across all scripts",
          "Lucide Icon Restoration: Restored full vector icon rendering across sidebar tabs, model selector, and settings views",
          "Immediate Auto-Update Detection: Bumped release version so existing installations immediately detect update and refresh without manual reinstall"
        ]
      },
      {
        version: "2.2.3",
        date: "2026-10-30",
        title: "Header Minimalism, Window Min-Size Reduction & Draggable Sidepanels",
        tag: "UPDATE",
        changes: [
          "Header Minimalism: Stripped redundant badges and engine pills for a clean, focused navigation bar",
          "Reduced Window Min-Size: Lowered desktop minimum window bounds to 480x400 for flexible screen tiling",
          "Draggable Resizable Sidepanels: Added interactive split dividers for sidebar and context inspector with width persistence",
          "Synchronized Go & Rust Architecture: Full parity across daemon, desktop runner, and distribution binaries"
        ]
      },
      {
        version: "2.2.2",
        date: "2026-10-30",
        title: "Collapsible Execution Trace, Noir Minimal UI & File Drag-and-Drop Fix",
        tag: "UPDATE",
        changes: [
          "Collapsible Execution Trace: Pure monochrome noir activity drawer grouping tool calls, diffs, thinking streams, and file touches into an expandable row, collapsed by default for clean response reading",
          "Zero-Emoji Technical Minimalism: Eliminated all decorative emojis from activity summaries, headers, and UI status bars in favor of refined Lucide vector icons",
          "Image & Screenshot Drag-and-Drop Fix: Added runasoriginaluser to installer preventing Windows UIPI elevation drop-blocks and broadened image extension detection (.png, .jpg, .webp, .gif)",
          "Seamless In-App Update: Streamlined binary staging and auto-restart across Unjess Desktop and background daemon"
        ]
      },
      {
        version: "2.0.3",
        date: "2026-10-17",
        title: "Seamless Windows Process Restart & Robust Update Pipeline",
        changes: [
          "Added robust Windows detached process restart engine launching new Unjess.exe and cleanly closing old instances",
          "Added target executable resolution updating both desktop shell (Unjess.exe) and background daemon (unjessd.exe)",
          "Added frontend active health polling with automatic window reload when new version comes online",
          "Fixed update button state handling with reliable try/finally guards preventing indefinite spinning"
        ]
      }
    ];
  }

  const countBadge = document.getElementById('changelog-count-badge');
  if (countBadge) {
    countBadge.textContent = `${changelog.length} ${changelog.length === 1 ? 'Release' : 'Releases'}`;
  }

  container.innerHTML = changelog.map((entry, idx) => {
    const changes = Array.isArray(entry.changes) ? entry.changes : [];
    const isLatest = idx === 0;
    const tag = entry.tag || (isLatest ? 'LATEST' : '');

    return `
      <div class="relative pl-6 pb-4 border-l border-zinc-800 last:border-transparent">
        <!-- Timeline dot -->
        <div class="absolute -left-[5px] top-1 w-2.5 h-2.5 rounded-full ${isLatest ? 'bg-cyan-400' : 'bg-zinc-500'} border-2 border-zinc-950"></div>

        <div class="space-y-2">
          <div class="flex flex-wrap items-center gap-2">
            <span class="font-mono text-xs font-bold text-white">v${escapeHtml(entry.version || '')}</span>
            ${tag ? `<span class="px-1.5 py-0.5 rounded text-[9px] font-mono font-semibold ${tag === 'LATEST' ? 'bg-zinc-100 text-zinc-950' : 'bg-zinc-800 text-zinc-300 border border-zinc-700/60'} uppercase tracking-wide">${escapeHtml(tag)}</span>` : ''}
            <span class="text-[11px] font-mono text-zinc-400">${escapeHtml(entry.date || '')}</span>
          </div>

          ${entry.title ? `<h4 class="text-xs font-semibold text-zinc-200 leading-snug">${escapeHtml(entry.title)}</h4>` : ''}

          ${changes.length > 0 ? `
            <ul class="space-y-1.5 pt-1">
              ${changes.map(ch => `
                <li class="flex items-start space-x-2 text-xs text-zinc-400">
                  <span class="text-zinc-600 mt-1 select-none">•</span>
                  <span class="leading-relaxed select-text">${escapeHtml(ch)}</span>
                </li>
              `).join('')}
            </ul>
          ` : ''}
        </div>
      </div>
    `;
  }).join('');
  lucide.createIcons();
}

async function checkForUpdates(silent = false) {
  state.updatesChecked = true;
  const btn = document.getElementById('btn-check-updates');
  const btnText = document.getElementById('btn-check-updates-text');
  const badge = document.getElementById('update-check-status-badge');
  const badgeDot = document.getElementById('update-status-badge-dot');
  const badgeText = document.getElementById('update-status-badge-text');
  const applyBtn = document.getElementById('btn-apply-update');
  const headerApplyBtn = document.getElementById('btn-header-apply-update');
  const headerApplyText = document.getElementById('header-apply-update-text');
  const lastCheckedEl = document.getElementById('update-last-checked');
  const headerVersionDot = document.getElementById('header-version-dot');
  const headerVersionText = document.getElementById('header-version-text');
  const subtabBadge = document.getElementById('badge-update-indicator');
  const vTitle = document.getElementById('update-current-version-title');

  if (!silent) {
    if (btn) {
      btn.disabled = true;
      btn.querySelectorAll('.animate-spin, svg, i').forEach(el => el.classList.remove('animate-spin'));
      const ic = btn.querySelector('svg, i');
      if (ic) ic.classList.add('animate-spin');
    }
    if (btnText) btnText.textContent = 'Checking...';
  }

  const controller = new AbortController();
  const timeoutId = setTimeout(() => controller.abort(), 12000);

  try {
    let resp = await fetch(`${API_BASE}/api/harness/updates/check`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        update_server_url: document.getElementById('settings-update-url')?.value?.trim() || ''
      }),
      signal: controller.signal
    }).catch(() => null);

    if (!resp || !resp.ok) {
      resp = await fetch(`${API_BASE}/api/harness/updates`, { signal: controller.signal }).catch(() => null);
    }
    clearTimeout(timeoutId);

    if (resp && resp.ok) {
      const data = await resp.json();
      state.updates = data;
      const currentVer = data.current_version || state.settings?.current_version || window.UNJESS_VERSION || 'unknown';
      const latestVer = data.latest_version || currentVer;
      const pinnedVer = String(data.pinned_version || '').trim();
      const isPinned = Boolean(data.pinned || pinnedVer);
      state.pinnedVersion = pinnedVer;
      const isAvailable = Boolean(data.update_available) && !isPinned;
      state.updateAvailable = isAvailable;

      if (vTitle) vTitle.textContent = `Unjess v${currentVer}`;

      const nowStr = data.checked_at || new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
      if (lastCheckedEl) lastCheckedEl.textContent = nowStr;

      if (isPinned) {
        if (badgeDot) badgeDot.className = 'w-1.5 h-1.5 rounded-full bg-amber-400';
        if (badgeText) badgeText.textContent = `Pinned on v${pinnedVer || currentVer}`;
        if (badge) badge.className = 'px-2.5 py-1 rounded-full text-[11px] font-mono flex items-center space-x-1.5 bg-amber-950/60 border border-amber-700/60 text-amber-300';
        if (applyBtn) applyBtn.classList.add('hidden');
        if (headerApplyBtn) {
          headerApplyBtn.classList.add('hidden');
          headerApplyBtn.classList.remove('inline-flex');
        }
        if (headerVersionDot) headerVersionDot.classList.add('hidden');
        if (headerVersionText) headerVersionText.textContent = `v${currentVer}`;
        if (subtabBadge) subtabBadge.classList.add('hidden');
        if (!silent) showToast(`Updates paused — pinned on v${pinnedVer || currentVer}`, 'info');
      } else if (isAvailable) {
        if (badgeDot) {
          badgeDot.className = 'w-1.5 h-1.5 rounded-full bg-cyan-400 animate-pulse';
        }
        if (badgeText) {
          badgeText.textContent = `Update Available: v${latestVer}!`;
        }
        if (badge) {
          badge.className = 'px-2.5 py-1 rounded-full text-[11px] font-mono flex items-center space-x-1.5 bg-cyan-950/60 border border-cyan-800/80 text-cyan-300';
        }
        if (applyBtn) applyBtn.classList.remove('hidden');
        if (headerApplyBtn) {
          headerApplyBtn.classList.remove('hidden');
          headerApplyBtn.classList.add('inline-flex');
          headerApplyBtn.title = `Click to install Unjess v${latestVer} and restart automatically`;
        }
        if (headerApplyText) {
          headerApplyText.textContent = `Restart & Update (v${latestVer})`;
        }
        if (headerVersionDot) headerVersionDot.classList.remove('hidden');
        if (headerVersionText) headerVersionText.textContent = `Update v${latestVer}`;
        if (subtabBadge) subtabBadge.classList.remove('hidden');

        if (!silent) {
          showToast(`New update v${latestVer} available!`, 'success');
        }
      } else {
        if (badgeDot) {
          badgeDot.className = 'w-1.5 h-1.5 rounded-full bg-emerald-400';
        }
        if (badgeText) {
          badgeText.textContent = `Up to date (v${currentVer})`;
        }
        if (badge) {
          badge.className = 'px-2.5 py-1 rounded-full text-[11px] font-mono flex items-center space-x-1.5 bg-zinc-900 border border-zinc-700/60 text-zinc-300';
        }
        if (applyBtn) applyBtn.classList.add('hidden');
        if (headerApplyBtn) {
          headerApplyBtn.classList.add('hidden');
          headerApplyBtn.classList.remove('inline-flex');
        }
        if (headerVersionDot) headerVersionDot.classList.add('hidden');
        if (headerVersionText) headerVersionText.textContent = `v${currentVer}`;
        if (subtabBadge) subtabBadge.classList.add('hidden');

        if (!silent) {
          showToast(`Unjess v${currentVer} is up to date`, 'info');
        }
      }

      if (Array.isArray(data.changelog) && data.changelog.length > 0) {
        renderChangelog(data.changelog);
      } else {
        renderChangelog();
      }
      renderRollbackPanel();
      if (!silent) {
        loadReleasesHistory(false);
      }
    } else {
      throw new Error('Update server unreachable');
    }
  } catch (err) {
    clearTimeout(timeoutId);
    console.warn('Update check failed:', err);
    if (badgeDot) badgeDot.className = 'w-1.5 h-1.5 rounded-full bg-zinc-500';
    if (badgeText) badgeText.textContent = 'Check Offline';
    renderChangelog();
    if (!silent) {
      showToast(`Could not check for updates: ${err.message}`, 'error');
    }
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.querySelectorAll('.animate-spin, svg, i').forEach(el => el.classList.remove('animate-spin'));
    }
    if (btnText) btnText.textContent = 'Check for Updates';
    lucide.createIcons();
    if (btn) {
      btn.querySelectorAll('.animate-spin').forEach(el => el.classList.remove('animate-spin'));
    }
  }
}

async function applyUpdate() {
  const applyBtn = document.getElementById('btn-apply-update');
  const headerApplyBtn = document.getElementById('btn-header-apply-update');
  const originalHtml = applyBtn ? applyBtn.innerHTML : '<i data-lucide="download" class="w-3.5 h-3.5"></i><span>Install Update & Restart</span>';
  const originalHeaderHtml = headerApplyBtn ? headerApplyBtn.innerHTML : '<i data-lucide="download" class="w-3.5 h-3.5 text-emerald-400 flex-shrink-0"></i><span>Restart & Update</span>';
  if (applyBtn) {
    applyBtn.disabled = true;
    applyBtn.innerHTML = '<i data-lucide="refresh-cw" class="w-3.5 h-3.5 animate-spin"></i><span>Applying Update...</span>';
  }
  if (headerApplyBtn) {
    headerApplyBtn.disabled = true;
    headerApplyBtn.innerHTML = '<i data-lucide="refresh-cw" class="w-3.5 h-3.5 animate-spin text-emerald-400"></i><span>Updating...</span>';
  }
  lucide.createIcons();

  showToast('Downloading and applying update...', 'info');

  const controller = new AbortController();
  const timeoutId = setTimeout(() => controller.abort(), 90000);

  try {
    const resp = await fetch(`${API_BASE}/api/harness/updates/apply`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      signal: controller.signal
    });
    clearTimeout(timeoutId);

    if (resp && resp.ok) {
      const data = await resp.json().catch(() => ({}));
      showToast('Update applied successfully! Restarting Unjess...', 'success');
      const badgeText = document.getElementById('update-status-badge-text');
      if (badgeText) badgeText.textContent = 'Restarting Unjess...';
      if (applyBtn) {
        applyBtn.innerHTML = '<i data-lucide="refresh-cw" class="w-3.5 h-3.5 animate-spin"></i><span>Restarting...</span>';
      }
      if (headerApplyBtn) {
        headerApplyBtn.innerHTML = '<i data-lucide="refresh-cw" class="w-3.5 h-3.5 animate-spin text-emerald-400"></i><span>Restarting...</span>';
      }
      lucide.createIcons();

      // Active health check polling to detect when the newly spawned Unjess is live
      setTimeout(() => {
        let attempts = 0;
        const maxAttempts = 30; // 30 * 600ms = 18s
        const interval = setInterval(async () => {
          attempts++;
          try {
            const healthRes = await fetch(`${API_BASE}/api/health?_t=${Date.now()}`, { cache: 'no-store' });
            if (healthRes.ok) {
              clearInterval(interval);
              showToast('Unjess restarted successfully!', 'success');
              setTimeout(() => {
                window.location.reload();
              }, 400);
              return;
            }
          } catch (_) {
            // Expected while processes are restarting
          }

          if (attempts >= maxAttempts) {
            clearInterval(interval);
            if (applyBtn) {
              applyBtn.disabled = false;
              applyBtn.innerHTML = originalHtml;
            }
            if (headerApplyBtn) {
              headerApplyBtn.disabled = false;
              headerApplyBtn.innerHTML = originalHeaderHtml;
            }
            lucide.createIcons();
            showToast('Update staged. Please restart Unjess manually to finish.', 'info');
          }
        }, 600);
      }, 1200);

    } else {
      const err = await resp.json().catch(() => ({}));
      showToast(`Failed to apply update: ${err.error || resp?.statusText || 'Unknown error'}`, 'error');
      if (applyBtn) {
        applyBtn.disabled = false;
        applyBtn.innerHTML = originalHtml;
      }
      if (headerApplyBtn) {
        headerApplyBtn.disabled = false;
        headerApplyBtn.innerHTML = originalHeaderHtml;
      }
      lucide.createIcons();
    }
  } catch (err) {
    clearTimeout(timeoutId);
    showToast(`Could not apply update: ${err.message}`, 'error');
    if (applyBtn) {
      applyBtn.disabled = false;
      applyBtn.innerHTML = originalHtml;
    }
    if (headerApplyBtn) {
      headerApplyBtn.disabled = false;
      headerApplyBtn.innerHTML = originalHeaderHtml;
    }
    lucide.createIcons();
  }
}

// -------------------------------------------------------------------------
// VERSION HISTORY, PINNING & ROLLBACK PANEL
// -------------------------------------------------------------------------
function ensureRollbackPanel() {
  const host = document.getElementById('settings-panel-updates');
  if (!host) return null;
  let panel = document.getElementById('updates-rollback-panel');
  if (panel) return panel;

  panel = document.createElement('div');
  panel.id = 'updates-rollback-panel';
  panel.className = 'bg-unjessCard border border-unjessBorder rounded-xl p-5 space-y-4';
  panel.innerHTML = `
    <div class="flex items-center justify-between gap-3 flex-wrap border-b border-unjessBorder pb-3">
      <div class="flex items-center space-x-2">
        <i data-lucide="rotate-ccw" class="w-4 h-4 text-zinc-300"></i>
        <h3 class="text-xs font-semibold text-white uppercase tracking-wider">Version History &amp; Rollback</h3>
        <span id="rollback-releases-count" class="skill-meta-pill">0 Releases</span>
      </div>
      <button id="btn-refresh-releases" type="button" class="skill-toolbar-btn px-2.5 py-1 rounded-lg text-[11px] font-mono flex items-center space-x-1.5 cursor-pointer">
        <i data-lucide="refresh-cw" class="w-3 h-3"></i>
        <span>Refresh Releases</span>
      </button>
    </div>
    <div id="rollback-pinned-banner-slot"></div>
    <div id="rollback-releases-list" class="space-y-2 max-h-96 overflow-y-auto pr-1">
      <div class="text-xs text-slate-400 font-mono py-2">Open Updates tab or click Refresh Releases to inspect published versions &amp; local backups.</div>
    </div>
  `;
  const changelogCard = document.getElementById('updates-changelog-container')?.closest('.bg-unjessCard');
  if (changelogCard && changelogCard.parentElement === host) {
    host.insertBefore(panel, changelogCard);
  } else {
    host.appendChild(panel);
  }
  panel.querySelector('#btn-refresh-releases')?.addEventListener('click', () => loadReleasesHistory(true));
  lucide.createIcons({ root: panel });
  return panel;
}

async function loadReleasesHistory(forceRefresh = false) {
  ensureRollbackPanel();
  const btn = document.getElementById('btn-refresh-releases');
  const listEl = document.getElementById('rollback-releases-list');
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3 h-3 animate-spin"></i><span>Loading...</span>';
    lucide.createIcons({ root: btn });
  }
  try {
    const qs = forceRefresh ? '?refresh=1' : '';
    const res = await apiFetch(`/api/harness/updates/releases${qs}`);
    if (!res.ok || !res.data) {
      if (listEl) listEl.innerHTML = `<div class="text-xs text-slate-400 py-2">Could not load release history: ${escapeHtml(res.error || 'Unavailable')}</div>`;
      return;
    }
    state.availableReleases = Array.isArray(res.data.releases) ? res.data.releases : [];
    state.rollbackBackups = Array.isArray(res.data.backups) ? res.data.backups : [];
    state.pinnedVersion = String(res.data.pinned_version || '').trim();
    if (res.data.current_version && state.settings) {
      state.settings.current_version = res.data.current_version;
    }
    renderRollbackPanel();
  } catch (e) {
    if (listEl) listEl.innerHTML = `<div class="text-xs text-slate-400 py-2">Release history unavailable: ${escapeHtml(e.message)}</div>`;
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<i data-lucide="refresh-cw" class="w-3 h-3"></i><span>Refresh Releases</span>';
      lucide.createIcons({ root: btn });
    }
  }
}
window.loadReleasesHistory = loadReleasesHistory;

function _compareSemver(a, b) {
  const parse = (v) => {
    const clean = String(v || '').trim().replace(/^v/i, '').split('-')[0].split('+')[0];
    if (!clean) return [];
    return clean.split('.').map(n => parseInt(n, 10) || 0);
  };
  const pa = parse(a);
  const pb = parse(b);
  const maxLen = Math.max(pa.length, pb.length);
  for (let i = 0; i < maxLen; i++) {
    const na = pa[i] || 0;
    const nb = pb[i] || 0;
    if (na !== nb) return na > nb ? 1 : -1;
  }
  return 0;
}

function renderRollbackPanel() {
  const panel = ensureRollbackPanel();
  if (!panel) return;
  const pinnedSlot = document.getElementById('rollback-pinned-banner-slot');
  const listEl = document.getElementById('rollback-releases-list');
  const countBadge = document.getElementById('rollback-releases-count');

  const pinnedVer = String(state.pinnedVersion || state.updates?.pinned_version || '').trim();
  if (pinnedSlot) {
    if (pinnedVer) {
      const avail = state.updates?.available_version || state.updates?.latest_version || '';
      pinnedSlot.innerHTML = `
        <div class="rollback-pinned-banner">
          <div class="flex items-center space-x-2">
            <i data-lucide="lock" class="w-4 h-4 flex-shrink-0"></i>
            <span><strong>Pinned on v${escapeHtml(pinnedVer)}</strong> — automatic update prompts are paused${avail && avail !== pinnedVer ? ` (v${escapeHtml(avail)} available)` : ''}.</span>
          </div>
          <button type="button" id="btn-unpin-version" class="skill-dialog-btn-secondary">Unpin</button>
        </div>
      `;
      pinnedSlot.querySelector('#btn-unpin-version')?.addEventListener('click', unpinVersion);
      lucide.createIcons({ root: pinnedSlot });
    } else {
      pinnedSlot.innerHTML = '';
    }
  }

  const releases = Array.isArray(state.availableReleases) ? state.availableReleases : [];
  const currentRel = releases.find(r => r && r.is_current);
  const currentVer = String(
    (currentRel && (currentRel.version || currentRel.tag)) ||
    state.updates?.current_version ||
    state.settings?.current_version ||
    window.UNJESS_VERSION ||
    ''
  ).replace(/^v/i, '');
  if (countBadge) {
    countBadge.textContent = `${releases.length} ${releases.length === 1 ? 'Release' : 'Releases'}`;
  }
  if (!listEl) return;

  if (releases.length === 0) {
    listEl.innerHTML = `<div class="text-xs text-slate-400 py-2 font-mono">No published releases loaded yet.</div>`;
    return;
  }

  listEl.innerHTML = '';
  const frag = document.createDocumentFragment();
  releases.forEach(rel => {
    if (!rel) return;
    const ver = String(rel.version || rel.tag || '').replace(/^v/i, '');
    const isCurrent = Boolean(rel.is_current);
    const cmp = (!isCurrent && currentVer && ver) ? _compareSemver(ver, currentVer) : 0;
    const isNewer = cmp > 0;
    const actionLabel = isNewer ? `Update to v${ver}` : `Revert to v${ver}`;
    const hasBackup = Boolean(rel.has_local_backup);
    const compatible = rel.compatible !== false;
    const hasVerifiedSha = Boolean(rel.verified || (Array.isArray(rel.assets) && rel.assets.some(a => Boolean(a && a.sha256))));
    const pubDate = rel.published_at ? String(rel.published_at).slice(0, 10) : '';
    const badges = [];
    if (isCurrent) badges.push('<span class="skill-status-pill is-ok">Current</span>');
    if (isNewer) badges.push('<span class="skill-status-pill is-update">Newer</span>');
    if (hasBackup) badges.push('<span class="skill-status-pill is-update">Backup on disk</span>');
    if (hasVerifiedSha) badges.push('<span class="skill-meta-pill">GitHub verified</span>');
    if (!compatible) badges.push(`<span class="skill-status-pill is-danger" title="${escapeHtml(rel.incompatible_reason || 'Missing binaries for this platform')}">Incompatible</span>`);
    if (rel.desktop_available) badges.push('<span class="skill-meta-pill">Desktop</span>');
    if (rel.cli_available) badges.push('<span class="skill-meta-pill">CLI</span>');
    if (rel.portable_zip_available) badges.push('<span class="skill-meta-pill">ZIP</span>');

    const row = document.createElement('div');
    row.className = 'rollback-release-row';
    row.innerHTML = `
      <div class="min-w-0 flex-1 space-y-1">
        <div class="flex items-center flex-wrap gap-1.5">
          <span class="font-mono text-xs font-bold" style="color:var(--fg);">v${escapeHtml(ver)}</span>
          ${pubDate ? `<span class="text-[10.5px] font-mono" style="color:var(--fg-muted);">${escapeHtml(pubDate)}</span>` : ''}
          ${badges.join('')}
        </div>
        <div class="text-[11px] truncate" style="color:var(--fg-secondary);">${escapeHtml(rel.name || rel.tag || '')}${(!compatible && rel.incompatible_reason) ? ` — ${escapeHtml(rel.incompatible_reason)}` : ''}</div>
      </div>
      <button type="button" class="rollback-release-btn flex-shrink-0" ${isCurrent || !compatible ? 'disabled' : ''} title="${isCurrent ? 'Currently running version' : (!compatible ? escapeHtml(rel.incompatible_reason || 'Incompatible with this platform') : escapeHtml(actionLabel))}">
        ${isCurrent ? 'Active' : escapeHtml(actionLabel)}
      </button>
    `;

    if (!isCurrent && compatible) {
      row.querySelector('.rollback-release-btn')?.addEventListener('click', () => {
        confirmRollbackToVersion(ver, hasBackup, hasVerifiedSha, isNewer);
      });
    }
    frag.appendChild(row);
  });
  listEl.appendChild(frag);
}

async function unpinVersion() {
  const btn = document.getElementById('btn-unpin-version');
  if (btn) { btn.disabled = true; btn.textContent = 'Unpinning...'; }
  try {
    const res = await apiFetch('/api/harness/updates/unpin', { method: 'POST', body: {} });
    if (!res.ok) {
      showToast(`Could not unpin version: ${res.error}`, 'error');
      return;
    }
    state.pinnedVersion = '';
    if (state.updates) {
      state.updates.pinned = false;
      state.updates.pinned_version = '';
    }
    showToast('Version pin removed — tracking latest releases again.', 'success');
    renderRollbackPanel();
    await checkForUpdates(true);
  } catch (e) {
    showToast(`Unpin error: ${e.message}`, 'error');
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = 'Unpin'; }
  }
}
window.unpinVersion = unpinVersion;

function confirmRollbackToVersion(version, hasBackup, hasVerifiedSha, isNewer = false) {
  document.getElementById('rollback-confirm-modal')?.remove();
  const verb = isNewer ? 'Update' : 'Revert';
  const icon = isNewer ? 'arrow-up-circle' : 'rotate-ccw';
  const backdrop = document.createElement('div');
  backdrop.id = 'rollback-confirm-modal';
  backdrop.className = 'fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/75';
  backdrop.innerHTML = `
    <div class="skill-dialog-sheet w-full max-w-md overflow-hidden flex flex-col">
      <div class="h-12 px-5 flex items-center justify-between border-b border-unjessBorder">
        <div class="flex items-center space-x-2">
          <i data-lucide="${icon}" class="w-4 h-4"></i>
          <span class="text-xs font-semibold">${verb} to Unjess v${escapeHtml(version)}</span>
        </div>
        <button type="button" id="btn-rb-close" class="p-1 rounded hover:bg-white/10 text-zinc-400 hover:text-white"><i data-lucide="x" class="w-4 h-4"></i></button>
      </div>
      <div class="p-5 space-y-3 text-xs">
        <p class="leading-relaxed" style="color:var(--fg-secondary);">
          ${hasBackup
            ? `A verified local backup for <strong>v${escapeHtml(version)}</strong> is ready on disk for an instant offline ${isNewer ? 'switch' : 'revert'}.`
            : `Unjess will download <strong>v${escapeHtml(version)}</strong> from GitHub Releases${hasVerifiedSha ? ' and verify SHA-256 checksums' : ''} before replacing binaries.`}
          A backup of your current version and config will be kept first.
        </p>
        <label class="flex items-start space-x-2 cursor-pointer select-none pt-1">
          <input id="rollback-pin-checkbox" type="checkbox" ${isNewer ? '' : 'checked'} class="mt-0.5 rounded border-slate-700 bg-slate-900">
          <span style="color:var(--fg);">Pin to v${escapeHtml(version)} (pause update prompts until unpinned)</span>
        </label>
      </div>
      <div class="px-5 py-3.5 border-t border-unjessBorder flex items-center justify-end gap-2">
        <button type="button" id="btn-rb-cancel" class="skill-dialog-btn-secondary">Cancel</button>
        <button type="button" id="btn-rb-confirm" class="skill-dialog-btn-primary">${verb} &amp; Restart</button>
      </div>
    </div>
  `;
  document.body.appendChild(backdrop);
  const close = () => backdrop.remove();
  backdrop.addEventListener('click', (e) => { if (e.target === backdrop) close(); });
  backdrop.querySelector('#btn-rb-close')?.addEventListener('click', close);
  backdrop.querySelector('#btn-rb-cancel')?.addEventListener('click', close);
  backdrop.querySelector('#btn-rb-confirm')?.addEventListener('click', async () => {
    const pin = Boolean(backdrop.querySelector('#rollback-pin-checkbox')?.checked);
    close();
    await executeRollback(version, 'auto', pin);
  });
  lucide.createIcons({ root: backdrop });
}

async function executeRollback(version, source = 'auto', pin = true) {
  showToast(`Switching to Unjess v${version}...`, 'info');
  try {
    const res = await apiFetch('/api/harness/updates/rollback', {
      method: 'POST',
      body: { version, source, pin: Boolean(pin), restart: true }
    });
    if (!res.ok) {
      showToast(`Rollback failed: ${res.error}`, 'error');
      return;
    }
    showToast(`Switched to v${version}. Restarting Unjess...`, 'success');
    setTimeout(() => {
      let attempts = 0;
      const interval = setInterval(async () => {
        attempts++;
        try {
          const healthRes = await fetch(`${API_BASE}/api/health?_t=${Date.now()}`, { cache: 'no-store' });
          if (healthRes.ok) {
            clearInterval(interval);
            window.location.reload();
            return;
          }
        } catch (_) {}
        if (attempts >= 30) {
          clearInterval(interval);
          showToast('Rollback staged. Please restart Unjess manually to finish.', 'info');
        }
      }, 600);
    }, 1200);
  } catch (e) {
    showToast(`Rollback error: ${e.message}`, 'error');
  }
}

// Skills Library
