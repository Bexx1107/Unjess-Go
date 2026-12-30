// Use same-origin relative API calls whenever served over HTTP/HTTPS (any port, LAN IP, Tailscale, or reverse proxy).
// Only fall back to http://127.0.0.1:9757 if loaded from file:// or embedded WebView2 fallback.
const API_BASE = (window.location.protocol === 'http:' || window.location.protocol === 'https:')
  ? ''
  : 'http://127.0.0.1:9757';

// Mobile Companion Security PIN support: attach X-Pin automatically & prompt cleanly on 401
(function initMobilePinAuth() {
  const PIN_KEY = 'unjess_mobile_pin';
  try {
    const params = new URLSearchParams(window.location.search);
    const urlPin = params.get('pin');
    if (urlPin && urlPin.trim()) {
      localStorage.setItem(PIN_KEY, urlPin.trim());
      params.delete('pin');
      const cleanUrl = window.location.pathname + (params.toString() ? '?' + params.toString() : '') + window.location.hash;
      window.history.replaceState({}, '', cleanUrl);
    }
  } catch (e) {}

  let pinModalShown = false;
  function showMobilePinUnlockModal(errorMsg) {
    if (pinModalShown && document.getElementById('unjess-pin-unlock-overlay')) {
      const errEl = document.getElementById('unjess-pin-error');
      if (errEl && errorMsg) {
        errEl.textContent = errorMsg;
        errEl.style.display = 'block';
      }
      return;
    }
    pinModalShown = true;
    const render = () => {
      if (document.getElementById('unjess-pin-unlock-overlay')) return;
      const overlay = document.createElement('div');
      overlay.id = 'unjess-pin-unlock-overlay';
      overlay.style.cssText = 'position:fixed;inset:0;z-index:99999;background:rgba(9,9,11,0.88);display:flex;align-items:center;justify-content:center;padding:16px;';
      overlay.innerHTML = `
        <div style="width:100%;max-width:340px;background:var(--pad,#18181b);color:var(--fg,#f4f4f5);border-radius:18px;padding:22px;box-shadow:0 20px 50px rgba(0,0,0,0.6);border:1px solid var(--divider,rgba(255,255,255,0.08));font-family:inherit;">
          <div style="font-size:15px;font-weight:600;margin-bottom:6px;">Security PIN Required</div>
          <div style="font-size:12px;color:var(--fg-secondary,#a1a1aa);margin-bottom:14px;line-height:1.45;">Enter the Mobile Companion PIN configured in Unjess Settings on your host machine.</div>
          <form id="unjess-pin-form" style="display:flex;flex-direction:column;gap:10px;">
            <input id="unjess-pin-input" type="password" inputmode="numeric" autocomplete="off" placeholder="Enter Security PIN" style="width:100%;box-sizing:border-box;padding:10px 12px;border-radius:11px;border:1px solid var(--divider,rgba(255,255,255,0.12));background:var(--well,#0f0f12);color:var(--fg,#f4f4f5);font-size:16px;outline:none;" />
            <div id="unjess-pin-error" style="display:none;font-size:11.5px;color:#f87171;"></div>
            <button id="unjess-pin-submit" type="submit" style="width:100%;padding:10px 14px;border-radius:11px;border:0;background:var(--primary-bg,#f4f4f5);color:var(--primary-fg,#09090b);font-size:13px;font-weight:600;cursor:pointer;">Unlock</button>
          </form>
        </div>
      `;
      document.body.appendChild(overlay);
      const input = document.getElementById('unjess-pin-input');
      const errEl = document.getElementById('unjess-pin-error');
      const form = document.getElementById('unjess-pin-form');
      if (errorMsg && errEl) {
        errEl.textContent = errorMsg;
        errEl.style.display = 'block';
      }
      if (input) setTimeout(() => input.focus(), 50);
      if (form) {
        form.addEventListener('submit', async (ev) => {
          ev.preventDefault();
          const candidate = (input?.value || '').trim();
          if (!candidate) return;
          if (errEl) errEl.style.display = 'none';
          try {
            const check = await origFetch(`${API_BASE}/api/harness/state`, {
              headers: { 'X-Pin': candidate }
            });
            if (check.ok) {
              try { localStorage.setItem(PIN_KEY, candidate); } catch (e) {}
              overlay.remove();
              pinModalShown = false;
              window.location.reload();
            } else {
              if (errEl) {
                errEl.textContent = 'Incorrect PIN — please try again.';
                errEl.style.display = 'block';
              }
              if (input) { input.select(); input.focus(); }
            }
          } catch (e) {
            if (errEl) {
              errEl.textContent = 'Could not reach Unjess daemon.';
              errEl.style.display = 'block';
            }
          }
        });
      }
    };
    if (document.body) render();
    else document.addEventListener('DOMContentLoaded', render, { once: true });
  }

  const origFetch = window.fetch.bind(window);
  window.fetch = async function patchedFetch(input, init) {
    let urlStr = '';
    if (typeof input === 'string') urlStr = input;
    else if (input && typeof input.url === 'string') urlStr = input.url;

    const isApiCall = urlStr.startsWith('/api/') || (API_BASE && urlStr.startsWith(API_BASE + '/api/')) || urlStr.includes('/api/');
    let nextInit = init;
    if (isApiCall) {
      let savedPin = '';
      try { savedPin = localStorage.getItem(PIN_KEY) || ''; } catch (e) {}
      if (savedPin) {
        const headers = new Headers((init && init.headers) || (input instanceof Request ? input.headers : undefined));
        if (!headers.has('X-Pin')) headers.set('X-Pin', savedPin);
        nextInit = Object.assign({}, init, { headers });
      }
    }

    const resp = await origFetch(input, nextInit);
    if (isApiCall && resp.status === 401) {
      try { localStorage.removeItem(PIN_KEY); } catch (e) {}
      showMobilePinUnlockModal();
    }
    return resp;
  };
})();

// Apply cached accent color immediately to avoid flash
try {
  const initAccent = localStorage.getItem('unjess_accent_color') || '#7dd3fc';
  document.documentElement.style.setProperty('--unjess-accent', initAccent);
} catch (e) {}

// Strict dynamic viewport height sync for mobile browser address/navigation bars
function syncViewportHeight() {
  const vh = window.visualViewport ? window.visualViewport.height : window.innerHeight;
  if (vh && vh > 100) {
    document.documentElement.style.setProperty('--app-height', `${vh}px`);
    document.body.style.height = `${vh}px`;
  }
}
window.addEventListener('resize', syncViewportHeight);
if (window.visualViewport) {
  window.visualViewport.addEventListener('resize', syncViewportHeight);
  window.visualViewport.addEventListener('scroll', syncViewportHeight);
}
syncViewportHeight();

// -------------------------------------------------------------------------
// 1. REAL DYNAMIC APPLICATION STATE (Zero Hardcoded Fake Chats/Workspaces)
// -------------------------------------------------------------------------
const state = {
  activeTab: 'chat',
  activeConvId: '',
  get activeConversationId() { return this.activeConvId; },
  set activeConversationId(val) { this.activeConvId = val; },
  activeWorkspace: '',
  activeWorkspaceName: 'unjess',
  selectedModel: '',
  reasoningEffort: localStorage.getItem('unjess_reasoning_effort') || 'high',
  agentMode: localStorage.getItem('unjess_agent_mode') === 'Chat' ? 'Chat' : 'Coding',
  cavemanMode: localStorage.getItem('unjess_caveman_mode') === 'true',
  ponytailMode: localStorage.getItem('unjess_ponytail_mode') === 'true',
  ollamaUrl: 'http://localhost:11434',
  ollamaApiKey: '',

  conversations: [],
  workspaces: [],
  workspaceFiles: [], // [{ path, size }]
  htmlFiles: [],      // ['index.html', ...]
  fileContentsCache: {},

  workflows: [],
  schedules: [],
  agents: [],
  subagentRuns: [],
  activeSubagentId: '',
  isSubagentSplitOpen: false,
  isSubagentFullView: false,
  skills: [],
  mcpServers: [],
  activeSettingsSubTab: 'models',

  // Responsive & Collapsible Sidebar Drawer States (Right Inspector hidden by default)
  leftSidebarOpen: window.innerWidth >= 1024,
  rightInspectorOpen: false,
  leftSidebarWidth: parseInt(localStorage.getItem('unjess_left_sidebar_width') || '245', 10),
  rightInspectorWidth: parseInt(localStorage.getItem('unjess_right_inspector_width') || '320', 10),
  workspaceGroups: [],
  enableCompletionSound: true,
  collapsedWorkspaceGroups: (() => {
    try {
      const parsed = JSON.parse(localStorage.getItem('unjess_collapsed_workspace_groups') || '{}');
      return (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) ? parsed : {};
    } catch (e) {
      return {};
    }
  })(),
  collapsedProjectFolders: (() => {
    try {
      const parsed = JSON.parse(localStorage.getItem('unjess_collapsed_project_folders') || '{}');
      return (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) ? parsed : {};
    } catch (e) {
      return {};
    }
  })(),
  projectsSectionCollapsed: localStorage.getItem('unjess_projects_section_collapsed') === 'true',
  quickChatsSectionCollapsed: localStorage.getItem('unjess_quick_chats_section_collapsed') === 'true',

  tools: {
    filesystem: { id: 'filesystem', name: 'File system', desc: 'Read, write, edit disk files', icon: 'folder', enabled: true },
    terminal: { id: 'terminal', name: 'Terminal', desc: 'Run real shell commands', icon: 'terminal', enabled: true },
    browser: { id: 'browser', name: 'Browser-Use', desc: 'Browser-Use (CDP interactive [1..N] DOM + Vision screenshots, web_search, read_url)', icon: 'globe', enabled: true },
    git: { id: 'git', name: 'Git', desc: 'Inspect status, diff & commits', icon: 'git-branch', enabled: true },
    linter: { id: 'linter', name: 'Linter & Tests', desc: 'Run pytest / cargo / typecheck', icon: 'check-circle-2', enabled: true },
  },

  models: [],
  modelSearchQuery: '',
  starredModels: (() => {
    try {
      const parsed = JSON.parse(localStorage.getItem('unjess_starred_models') || '[]');
      return Array.isArray(parsed) ? parsed.filter(Boolean) : [];
    } catch (e) {
      return [];
    }
  })(),

  // Browser history stack
  browserHistory: [],
  browserHistoryIdx: -1,

  // Chat attachments (Photos & Documents)
  pendingAttachments: [],

  // Canonical modelreg metadata caches
  modelMetaByKey: {},
  modelDefaults: null,
  effortTiers: [],
  modelProviders: [],

  // Skills update check cache & MCP summaries
  skillUpdatesBySlug: {},
  skillUpdateCheckLoading: false,
  mcpSummaries: [],

  // Release history, rollback backups & version pinning
  availableReleases: [],
  rollbackBackups: [],
  pinnedVersion: '',

  // Last compaction metadata & redacted secret field state
  lastCompactInfo: null,
  redactedKeyState: {},

  // Sidebar chat multiselect & relocate project modal state
  chatSelectMode: false,
  selectedConvIds: new Set(),
  lastSelectedConvId: '',
  relocatingWorkspace: null,
};

// Strict http(s) URL guard to prevent javascript:/data: XSS in rendered links
function isSafeHttpUrl(rawUrl) {
  const s = String(rawUrl || '').trim();
  return /^https?:\/\/\S+/i.test(s);
}
window.isSafeHttpUrl = isSafeHttpUrl;

// Helper that preserves JSON error payloads (e.g. HTTP 409 Conflict diffs) cleanly
async function apiFetch(path, options = {}) {
  const url = (typeof path === 'string' && path.startsWith('/')) ? `${API_BASE}${path}` : path;
  const opts = Object.assign({}, options);
  const headers = new Headers(opts.headers || {});
  if (opts.body && typeof opts.body === 'object' && !(opts.body instanceof FormData) && !(opts.body instanceof Blob) && !(opts.body instanceof URLSearchParams)) {
    if (!headers.has('Content-Type')) headers.set('Content-Type', 'application/json');
    opts.body = JSON.stringify(opts.body);
  }
  opts.headers = headers;

  const resp = await fetch(url, opts);
  const contentType = resp.headers.get('content-type') || '';
  let data = null;
  if (contentType.includes('application/json')) {
    data = await resp.json().catch(() => null);
  } else {
    const text = await resp.text().catch(() => '');
    if (text) {
      try { data = JSON.parse(text); } catch (_) { data = { raw: text }; }
    }
  }
  const errorMsg = !resp.ok
    ? ((data && (data.error || data.summary || data.message)) || resp.statusText || `HTTP ${resp.status}`)
    : '';
  return { ok: resp.ok, status: resp.status, data, error: errorMsg, response: resp };
}
window.apiFetch = apiFetch;

