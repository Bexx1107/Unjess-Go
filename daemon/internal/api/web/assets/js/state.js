// Always connect to port 9757 even if WebView2 falls back to embedded HTML
const API_BASE = (window.location.protocol === 'http:' || window.location.protocol === 'https:') && window.location.host.includes('9757')
  ? ''
  : 'http://127.0.0.1:9757';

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
};

