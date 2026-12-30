// -------------------------------------------------------------------------
// 3. RENDER FUNCTIONS (Conversations, Workspaces, Messages, Files, Agents, Workflows)
// -------------------------------------------------------------------------

function isQuickWorkspacePath(p, name) {
  if (!p) return true;
  if (/quick-\d{8}/i.test(p)) return true;
  if (/quick-\d{8}/i.test(name || '')) return true;
  if (/test-quick-chat/i.test(p)) return true;
  if (/[\\/]\.unjess[\\/]workspaces[\\/]quick/i.test(p)) return true;
  return false;
}

function normPath(p) {
  return (p || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
}

let _unjessAudioCtx = null;
function playCompletionSound(isError = false, force = false) {
  if (!force && state.enableCompletionSound === false) return;
  try {
    const AudioCtx = window.AudioContext || window.webkitAudioContext;
    if (!AudioCtx) return;
    if (!_unjessAudioCtx) {
      _unjessAudioCtx = new AudioCtx();
    }
    if (_unjessAudioCtx.state === 'suspended') {
      _unjessAudioCtx.resume().catch(() => {});
    }
    const now = _unjessAudioCtx.currentTime;
    const notes = isError ? [440, 349.23] : [587.33, 880]; // D5 -> A5 crisp pleasant chime
    notes.forEach((freq, idx) => {
      const osc = _unjessAudioCtx.createOscillator();
      const gain = _unjessAudioCtx.createGain();
      osc.type = 'sine';
      osc.frequency.setValueAtTime(freq, now + idx * 0.09);
      gain.gain.setValueAtTime(0.0001, now + idx * 0.09);
      gain.gain.exponentialRampToValueAtTime(0.09, now + idx * 0.09 + 0.015);
      gain.gain.exponentialRampToValueAtTime(0.0001, now + idx * 0.09 + 0.22);
      osc.connect(gain);
      gain.connect(_unjessAudioCtx.destination);
      osc.start(now + idx * 0.09);
      osc.stop(now + idx * 0.09 + 0.24);
    });
  } catch (e) {
    console.debug('Completion sound skipped:', e);
  }
}

function playQuestionSound(force = false) {
  if (!force && state.enableCompletionSound === false) return;
  try {
    const AudioCtx = window.AudioContext || window.webkitAudioContext;
    if (!AudioCtx) return;
    if (!_unjessAudioCtx) {
      _unjessAudioCtx = new AudioCtx();
    }
    if (_unjessAudioCtx.state === 'suspended') {
      _unjessAudioCtx.resume().catch(() => {});
    }
    const now = _unjessAudioCtx.currentTime;
    // Distinct inquisitive 3-note rising triangle arpeggio (C5 -> E5 -> G5)
    const notes = [523.25, 659.25, 783.99];
    notes.forEach((freq, idx) => {
      const t = now + idx * 0.07;
      const osc = _unjessAudioCtx.createOscillator();
      const gain = _unjessAudioCtx.createGain();
      osc.type = 'triangle';
      osc.frequency.setValueAtTime(freq, t);
      gain.gain.setValueAtTime(0.0001, t);
      gain.gain.exponentialRampToValueAtTime(0.085, t + 0.012);
      gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.19);
      osc.connect(gain);
      gain.connect(_unjessAudioCtx.destination);
      osc.start(t);
      osc.stop(t + 0.21);
    });
  } catch (e) {
    console.debug('Question sound skipped:', e);
  }
}

async function createQuickChat(title = '') {
  expandQuickChatsSection();
  try {
    const resp = await fetch(`${API_BASE}/api/harness/conversations`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        title: title || 'Quick Chat',
        workspace: '__quick__',
        mode: 'quick'
      })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (data.workspaces) state.workspaces = data.workspaces;
      if (data.conversation) {
        data.conversation.mode = 'quick';
        const existingIdx = state.conversations.findIndex(c => c.id === data.conversation.id);
        if (existingIdx !== -1) {
          state.conversations[existingIdx] = data.conversation;
        } else {
          state.conversations.unshift(data.conversation);
        }
        selectConversation(data.conversation.id);
      }
      renderSidebarProjectsTree();
      switchNavTab('chat');
      const input = document.getElementById('chat-input-textarea');
      if (input) input.focus();
      return;
    }
  } catch (e) {
    console.warn('Failed creating quick chat:', e);
  }
  const newConv = {
    id: 'conv_' + Date.now().toString(36),
    title: title || 'Quick Chat',
    workspace: '__quick__',
    mode: 'quick',
    updated_at: Date.now() / 1000,
    turns: []
  };
  state.conversations.unshift(newConv);
  selectConversation(newConv.id);
  renderSidebarProjectsTree();
  switchNavTab('chat');
  const input = document.getElementById('chat-input-textarea');
  if (input) input.focus();
}

function saveSidebarCollapseState() {
  try {
    localStorage.setItem('unjess_collapsed_project_folders', JSON.stringify(state.collapsedProjectFolders || {}));
    localStorage.setItem('unjess_collapsed_workspace_groups', JSON.stringify(state.collapsedWorkspaceGroups || {}));
    localStorage.setItem('unjess_projects_section_collapsed', String(Boolean(state.projectsSectionCollapsed)));
    localStorage.setItem('unjess_quick_chats_section_collapsed', String(Boolean(state.quickChatsSectionCollapsed)));
  } catch (e) {}
}

function toggleWorkspaceGroupCollapse(groupName) {
  const key = String(groupName || '').trim().toLowerCase();
  if (!key) return;
  state.collapsedWorkspaceGroups = state.collapsedWorkspaceGroups || {};
  if (state.collapsedWorkspaceGroups[key]) {
    delete state.collapsedWorkspaceGroups[key];
  } else {
    state.collapsedWorkspaceGroups[key] = true;
  }
  saveSidebarCollapseState();
  renderSidebarProjectsTree();
}

async function promptCreateWorkspaceGroup() {
  const name = await ceramicPrompt('New workspace folder name (e.g. Core, Backend):', '', { title: 'New Workspace Folder', confirmText: 'Create Folder' });
  if (!name || !name.trim()) return;
  const trimmed = name.trim();
  // Optimistic UI update: render folder immediately without waiting for disk save
  if (!Array.isArray(state.workspaceGroups)) state.workspaceGroups = [];
  if (!state.workspaceGroups.some(g => String(g || '').trim().toLowerCase() === trimmed.toLowerCase())) {
    state.workspaceGroups.push(trimmed);
  }
  state.projectsSectionCollapsed = false;
  saveSidebarCollapseState();
  renderSidebarProjectsTree();
  showToast(`Created workspace folder "${trimmed}"`, 'success');
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspace-groups`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: trimmed })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.workspace_groups)) state.workspaceGroups = data.workspace_groups;
      if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
    }
  } catch (e) {
    console.warn('Failed creating workspace folder:', e);
  }
}

async function renameWorkspaceGroup(oldName) {
  const next = await ceramicPrompt(`Rename workspace folder "${oldName}":`, oldName, { title: 'Rename Folder', confirmText: 'Rename' });
  if (!next || !next.trim() || next.trim() === oldName) return;
  const trimmed = next.trim();
  // Optimistic UI update
  const oldLow = oldName.toLowerCase();
  state.workspaceGroups = (state.workspaceGroups || []).map(g =>
    String(g || '').trim().toLowerCase() === oldLow ? trimmed : g
  );
  (state.workspaces || []).forEach(w => {
    if (w && String(w.group || '').trim().toLowerCase() === oldLow) w.group = trimmed;
  });
  renderSidebarProjectsTree();
  showToast(`Renamed folder to "${trimmed}"`, 'success');
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspace-groups/rename`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ old_name: oldName, new_name: trimmed })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.workspace_groups)) state.workspaceGroups = data.workspace_groups;
      if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
    }
  } catch (e) {
    console.warn('Failed renaming workspace folder:', e);
  }
}

async function deleteWorkspaceGroup(groupName) {
  if (!(await ceramicConfirm(`Remove workspace folder "${groupName}"? Projects inside will NOT be deleted — they will move back to top-level Projects.`, { title: 'Remove Workspace Folder', confirmText: 'Remove', danger: true }))) return;
  // Optimistic UI update
  const gLow = groupName.toLowerCase();
  state.workspaceGroups = (state.workspaceGroups || []).filter(g => String(g || '').trim().toLowerCase() !== gLow);
  (state.workspaces || []).forEach(w => {
    if (w && String(w.group || '').trim().toLowerCase() === gLow) delete w.group;
  });
  renderSidebarProjectsTree();
  showToast(`Removed folder "${groupName}"`, 'info');
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspace-groups/delete`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: groupName })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.workspace_groups)) state.workspaceGroups = data.workspace_groups;
      if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
    }
  } catch (e) {
    console.warn('Failed deleting workspace folder:', e);
  }
}

async function renameWorkspaceDisplay(ws) {
  if (!ws || !ws.path) return;
  const currentName = ws.name || ws.path.split(/[/\\]/).filter(Boolean).pop() || 'project';
  const next = await ceramicPrompt(`Rename project display name in Unjess (folder on disk will NOT change):`, currentName, { title: 'Rename Project', confirmText: 'Save Name' });
  if (!next || !next.trim() || next.trim() === currentName) return;
  const trimmed = next.trim();
  // Optimistic UI update
  ws.name = trimmed;
  if (normPath(ws.path) === normPath(state.activeWorkspace)) {
    updateWorkspaceUI(ws.path, false);
  }
  renderSidebarProjectsTree();
  showToast(`Renamed project to "${trimmed}"`, 'success');
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspaces/rename`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: ws.path, id: ws.id || '', name: trimmed })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
    }
  } catch (e) {
    console.warn('Failed renaming project:', e);
  }
}

async function assignWorkspaceGroup(ws, targetGroup) {
  if (!ws || !ws.path) return;
  const group = String(targetGroup || '').trim();
  const prevGroup = ws.group || '';
  // Optimistic UI update: move immediately in the sidebar (<2ms) instead of waiting on disk flush
  if (group) {
    ws.group = group;
    if (!Array.isArray(state.workspaceGroups)) state.workspaceGroups = [];
    if (!state.workspaceGroups.some(g => String(g || '').trim().toLowerCase() === group.toLowerCase())) {
      state.workspaceGroups.push(group);
    }
  } else {
    delete ws.group;
  }
  renderSidebarProjectsTree();
  showToast(group ? `Moved "${ws.name || 'project'}" into "${group}"` : `Moved "${ws.name || 'project'}" to top-level Projects`, 'success');
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspaces/group`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: ws.path, id: ws.id || '', group })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
      if (Array.isArray(data.workspace_groups)) state.workspaceGroups = data.workspace_groups;
    } else {
      if (prevGroup) ws.group = prevGroup; else delete ws.group;
      renderSidebarProjectsTree();
    }
  } catch (e) {
    console.warn('Failed moving project to folder:', e);
    if (prevGroup) ws.group = prevGroup; else delete ws.group;
    renderSidebarProjectsTree();
  }
}

let _sidebarDragState = null;

function clearSidebarDropIndicators() {
  document.querySelectorAll('.sidebar-drop-before, .sidebar-drop-after').forEach(el => {
    el.classList.remove('sidebar-drop-before', 'sidebar-drop-after');
  });
}

async function reorderWorkspaceRelative(srcPath, targetPath, insertAfter, targetGroup) {
  if (!srcPath || !targetPath) return;
  const srcNorm = normPath(srcPath);
  const tgtNorm = normPath(targetPath);
  if (srcNorm === tgtNorm) return;

  const list = Array.isArray(state.workspaces) ? [...state.workspaces] : [];
  const srcIdx = list.findIndex(w => w && normPath(w.path) === srcNorm);
  if (srcIdx === -1) return;
  const [moved] = list.splice(srcIdx, 1);

  const groupClean = String(targetGroup || '').trim();
  const groupChanged = String(moved.group || '').trim().toLowerCase() !== groupClean.toLowerCase();
  if (groupClean) {
    moved.group = groupClean;
  } else {
    delete moved.group;
  }

  const tgtIdx = list.findIndex(w => w && normPath(w.path) === tgtNorm);
  if (tgtIdx === -1) {
    list.push(moved);
  } else {
    list.splice(insertAfter ? tgtIdx + 1 : tgtIdx, 0, moved);
  }

  // Instant optimistic update
  state.workspaces = list;
  renderSidebarProjectsTree();

  try {
    if (groupChanged) {
      await fetch(`${API_BASE}/api/harness/workspaces/group`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ path: moved.path, id: moved.id || '', group: groupClean })
      });
    }
    await fetch(`${API_BASE}/api/harness/workspaces/reorder`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths: list.map(w => w.path) })
    });
  } catch (e) {
    console.warn('Failed persisting workspace order:', e);
  }
}

async function reorderWorkspaceGroupRelative(srcGroup, targetGroup, insertAfter) {
  const sClean = String(srcGroup || '').trim();
  const tClean = String(targetGroup || '').trim();
  if (!sClean || !tClean || sClean.toLowerCase() === tClean.toLowerCase()) return;

  // Build deduplicated ordered group list
  const groups = [];
  const seen = new Set();
  [...(Array.isArray(state.workspaceGroups) ? state.workspaceGroups : []), ...(state.workspaces || []).map(w => w?.group || '')].forEach(g => {
    const c = String(g || '').trim();
    if (c && !seen.has(c.toLowerCase())) {
      seen.add(c.toLowerCase());
      groups.push(c);
    }
  });

  const srcIdx = groups.findIndex(g => g.toLowerCase() === sClean.toLowerCase());
  if (srcIdx === -1) return;
  const [moved] = groups.splice(srcIdx, 1);
  const tgtIdx = groups.findIndex(g => g.toLowerCase() === tClean.toLowerCase());
  if (tgtIdx === -1) {
    groups.push(moved);
  } else {
    groups.splice(insertAfter ? tgtIdx + 1 : tgtIdx, 0, moved);
  }

  // Instant optimistic update
  state.workspaceGroups = groups;
  renderSidebarProjectsTree();

  try {
    await fetch(`${API_BASE}/api/harness/workspace-groups/reorder`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ groups })
    });
  } catch (e) {
    console.warn('Failed persisting workspace folder order:', e);
  }
}

async function promptMoveWorkspaceToGroup(ws) {
  if (!ws || !ws.path) return;
  const existing = Array.from(new Set([
    ...(Array.isArray(state.workspaceGroups) ? state.workspaceGroups : []),
    ...(state.workspaces || []).map(w => (w && w.group) ? String(w.group).trim() : '').filter(Boolean)
  ]));
  const hint = existing.length > 0
    ? `Existing folders: ${existing.join(', ')}\n\nEnter a folder name to move "${ws.name || 'project'}" into (or leave blank to ungroup):`
    : `Enter a new workspace folder name for "${ws.name || 'project'}" (e.g. Core, Backend), or leave blank to ungroup:`;
  const res = await ceramicPrompt(hint, ws.group || '', { title: 'Move Project to Folder', confirmText: 'Move' });
  if (res === null) return;
  await assignWorkspaceGroup(ws, res.trim());
}

function toggleProjectsSection() {
  state.projectsSectionCollapsed = !Boolean(state.projectsSectionCollapsed);
  saveSidebarCollapseState();
  renderSidebarProjectsTree();
}

function toggleQuickChatsSection() {
  state.quickChatsSectionCollapsed = !Boolean(state.quickChatsSectionCollapsed);
  saveSidebarCollapseState();
  renderSidebarProjectsTree();
}

function toggleProjectFolderCollapse(wsPath) {
  const wsNorm = normPath(wsPath);
  if (!wsNorm) return;
  state.collapsedProjectFolders = state.collapsedProjectFolders || {};
  if (state.collapsedProjectFolders[wsNorm]) {
    delete state.collapsedProjectFolders[wsNorm];
  } else {
    state.collapsedProjectFolders[wsNorm] = true;
  }
  saveSidebarCollapseState();
  renderSidebarProjectsTree();
}

function expandSidebarForWorkspace(wsPath) {
  const wsNorm = normPath(wsPath);
  state.projectsSectionCollapsed = false;
  if (wsNorm && state.collapsedProjectFolders && state.collapsedProjectFolders[wsNorm]) {
    delete state.collapsedProjectFolders[wsNorm];
  }
  saveSidebarCollapseState();
}

function expandQuickChatsSection() {
  state.quickChatsSectionCollapsed = false;
  saveSidebarCollapseState();
}

async function createNewConversationInWorkspace(ws) {
  if (!ws || !ws.path) return;
  expandSidebarForWorkspace(ws.path);
  const title = 'New Coding Session';
  try {
    const resp = await fetch(`${API_BASE}/api/harness/conversations`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        title,
        workspace: ws.path,
        mode: 'workspace'
      })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (data.active_workspace) {
        state.activeWorkspace = data.active_workspace;
        updateWorkspaceUI(data.active_workspace);
      }
      if (data.workspaces) state.workspaces = data.workspaces;
      if (data.workspace_files) {
        state.workspaceFiles = data.workspace_files.files || [];
        state.htmlFiles = data.workspace_files.html_files || [];
        const countBadge = document.getElementById('nav-files-count');
        if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
      }
      if (data.conversation) {
        const existingIdx = state.conversations.findIndex(c => c.id === data.conversation.id);
        if (existingIdx !== -1) {
          state.conversations[existingIdx] = data.conversation;
        } else {
          state.conversations.unshift(data.conversation);
        }
        expandSidebarForWorkspace(data.conversation.workspace || ws.path);
        selectConversation(data.conversation.id);
      }
      renderSidebarProjectsTree();
      await refreshWorkspaceFiles();
      switchNavTab('chat');
      const input = document.getElementById('chat-input-textarea');
      if (input) input.focus();
      return;
    }
  } catch (e) {
    console.warn('Failed creating conversation in workspace:', e);
  }

  // Local fallback
  const newConv = {
    id: 'conv_' + Date.now().toString(36),
    title,
    workspace: ws.path,
    updated_at: Date.now() / 1000,
    turns: []
  };
  state.conversations.unshift(newConv);
  state.activeWorkspace = ws.path;
  state.activeWorkspaceName = ws.name || ws.path.split(/[/\\]/).filter(Boolean).pop() || 'workspace';
  updateWorkspaceUI(ws.path);
  expandSidebarForWorkspace(ws.path);
  selectConversation(newConv.id);
  renderSidebarProjectsTree();
  switchNavTab('chat');
  const input = document.getElementById('chat-input-textarea');
  if (input) input.focus();
}

function renderSidebarProjectsTree() {
  const projectsContainer = document.getElementById('projects-tree-container');
  const quickContainer = document.getElementById('quick-chats-list-container');
  if (!projectsContainer && !quickContainer) return;

  if (state.activeWorkspace) {
    const sbName = document.getElementById('sidebar-active-ws-name');
    if (sbName) sbName.textContent = state.activeWorkspaceName || 'unjess';
    const sbPath = document.getElementById('sidebar-active-ws-path');
    if (sbPath) {
      sbPath.textContent = state.activeWorkspace;
      sbPath.title = state.activeWorkspace;
    }
  }

  state.expandedProjects = state.expandedProjects || {};
  state.collapsedProjectFolders = state.collapsedProjectFolders || {};

  // 1. Build list of named project workspaces
  const allWorkspaces = Array.isArray(state.workspaces) ? state.workspaces : [];
  const projectWorkspaces = [];
  const seenWsPaths = new Set();
  allWorkspaces.forEach(ws => {
    if (!ws || !ws.path) return;
    if (isQuickWorkspacePath(ws.path, ws.name)) return;
    const np = normPath(ws.path);
    if (!seenWsPaths.has(np)) {
      seenWsPaths.add(np);
      projectWorkspaces.push(ws);
    }
  });

  // Include non-quick workspaces referenced by conversations so no folder is orphaned
  (state.conversations || []).forEach(conv => {
    if (conv && conv.workspace && conv.mode !== 'quick' && !isQuickWorkspacePath(conv.workspace, '')) {
      const np = normPath(conv.workspace);
      if (np && !seenWsPaths.has(np)) {
        seenWsPaths.add(np);
        const folderName = conv.workspace.split(/[/\\]/).filter(Boolean).pop() || 'project';
        const autoWs = {
          id: 'ws_auto_' + seenWsPaths.size,
          name: folderName,
          path: conv.workspace
        };
        projectWorkspaces.push(autoWs);
        if (!allWorkspaces.some(w => normPath(w.path) === np)) {
          allWorkspaces.push(autoWs);
        }
      }
    }
  });

  // Always map workspace conversations first so collapsed Projects never leak into Quick Chats
  const matchedConvIds = new Set();
  const wsConvsByNorm = new Map();
  projectWorkspaces.forEach(ws => {
    const wsNorm = normPath(ws.path);
    const wsConvs = (state.conversations || []).filter(conv => {
      if (conv && conv.mode !== 'quick' && normPath(conv.workspace) === wsNorm) {
        matchedConvIds.add(conv.id);
        return true;
      }
      return false;
    });
    wsConvsByNorm.set(wsNorm, wsConvs);
  });

  // Sync Projects section header collapse state
  const projectsCollapsed = Boolean(state.projectsSectionCollapsed);
  const projectsToggleBtn = document.getElementById('btn-toggle-projects-section');
  const projectsChevronEl = document.getElementById('projects-section-chevron');
  const projectsCountEl = document.getElementById('projects-section-count');
  if (projectsToggleBtn) projectsToggleBtn.setAttribute('aria-expanded', String(!projectsCollapsed));
  if (projectsChevronEl) projectsChevronEl.classList.toggle('is-collapsed', projectsCollapsed);
  if (projectsCountEl) {
    projectsCountEl.textContent = projectsCollapsed && projectWorkspaces.length > 0 ? `(${projectWorkspaces.length})` : '';
  }

  // 2. Render Projects Tree (grouped by Workspace Folders + ungrouped top-level projects)
  if (projectsContainer) {
    projectsContainer.classList.toggle('hidden', projectsCollapsed);
    projectsContainer.innerHTML = '';

    // Allow dropping a project onto the Projects header to ungroup it
    if (projectsToggleBtn && !projectsToggleBtn.dataset.dropBound) {
      projectsToggleBtn.dataset.dropBound = 'true';
      projectsToggleBtn.addEventListener('dragover', (e) => {
        if (e.dataTransfer && e.dataTransfer.types.includes('text/unjess-ws-path')) {
          e.preventDefault();
          projectsToggleBtn.classList.add('ring-1', 'ring-sky-400/60');
        }
      });
      projectsToggleBtn.addEventListener('dragleave', () => {
        projectsToggleBtn.classList.remove('ring-1', 'ring-sky-400/60');
      });
      projectsToggleBtn.addEventListener('drop', (e) => {
        e.preventDefault();
        projectsToggleBtn.classList.remove('ring-1', 'ring-sky-400/60');
        const wsPath = e.dataTransfer.getData('text/unjess-ws-path');
        const wsObj = (state.workspaces || []).find(w => normPath(w.path) === normPath(wsPath));
        if (wsObj) assignWorkspaceGroup(wsObj, '');
      });
    }

    const renderProjectBlock = (ws) => {
      const wsNorm = normPath(ws.path);
      const isWsActive = wsNorm === normPath(state.activeWorkspace);
      const wsConvs = wsConvsByNorm.get(wsNorm) || [];
      const isFolderCollapsed = Boolean(state.collapsedProjectFolders[wsNorm]);

      const projectBlock = document.createElement('div');
      projectBlock.className = 'space-y-0.5';

      // Project Folder Header Row
      const folderRow = document.createElement('div');
      folderRow.draggable = true;
      folderRow.className = `group flex items-center justify-between px-1.5 py-1 rounded-lg cursor-pointer transition select-none ${
        isWsActive ? 'text-white font-semibold' : 'hover:bg-zinc-800/30'
      }`;

      folderRow.addEventListener('dragstart', (e) => {
        e.stopPropagation();
        _sidebarDragState = { type: 'project', path: ws.path };
        projectBlock.classList.add('sidebar-dragging');
        if (e.dataTransfer) {
          e.dataTransfer.setData('text/unjess-ws-path', ws.path);
          e.dataTransfer.effectAllowed = 'move';
        }
      });
      folderRow.addEventListener('dragend', () => {
        _sidebarDragState = null;
        projectBlock.classList.remove('sidebar-dragging');
        clearSidebarDropIndicators();
      });

      // Drag-to-reorder projects with clear top/bottom drop highlight bar
      projectBlock.addEventListener('dragover', (e) => {
        const isProjDrag = (_sidebarDragState && _sidebarDragState.type === 'project') ||
          (e.dataTransfer && e.dataTransfer.types.includes('text/unjess-ws-path'));
        if (!isProjDrag) return;
        if (_sidebarDragState && normPath(_sidebarDragState.path) === wsNorm) return;
        e.preventDefault();
        e.stopPropagation();
        const rect = folderRow.getBoundingClientRect();
        const after = (e.clientY - rect.top) > (rect.height / 2);
        clearSidebarDropIndicators();
        projectBlock.classList.add(after ? 'sidebar-drop-after' : 'sidebar-drop-before');
      });
      projectBlock.addEventListener('dragleave', (e) => {
        if (!projectBlock.contains(e.relatedTarget)) {
          projectBlock.classList.remove('sidebar-drop-before', 'sidebar-drop-after');
        }
      });
      projectBlock.addEventListener('drop', (e) => {
        const isProjDrag = (_sidebarDragState && _sidebarDragState.type === 'project') ||
          (e.dataTransfer && e.dataTransfer.types.includes('text/unjess-ws-path'));
        if (!isProjDrag) return;
        e.preventDefault();
        e.stopPropagation();
        const rect = folderRow.getBoundingClientRect();
        const after = (e.clientY - rect.top) > (rect.height / 2);
        const srcPath = (e.dataTransfer && e.dataTransfer.getData('text/unjess-ws-path')) || (_sidebarDragState && _sidebarDragState.path) || '';
        clearSidebarDropIndicators();
        if (srcPath && normPath(srcPath) !== wsNorm) {
          reorderWorkspaceRelative(srcPath, ws.path, after, ws.group || '');
        }
      });

      const wsDisplayName = ws.name || ws.path.split(/[/\\]/).filter(Boolean).pop() || 'project';
      const isWsMissing = Boolean(ws.missing);
      const selectMode = Boolean(state.chatSelectMode);
      const allProjectSelected = selectMode && wsConvs.length > 0 && wsConvs.every(c => state.selectedConvIds && state.selectedConvIds.has(c.id));
      folderRow.dataset.wsActive = isWsActive ? 'true' : 'false';
      folderRow.innerHTML = `
        <div class="flex items-center space-x-1.5 min-w-0 pr-1 flex-1">
          <button type="button" class="btn-toggle-folder-collapse p-0.5 -ml-0.5 rounded text-zinc-500 hover:text-zinc-200 hover:bg-zinc-700/60 transition flex-shrink-0 cursor-pointer" aria-expanded="${!isFolderCollapsed}" title="${isFolderCollapsed ? 'Expand' : 'Collapse'} ${escapeHtml(wsDisplayName)} chats">
            <span class="sidebar-chevron ${isFolderCollapsed ? 'is-collapsed' : ''} inline-flex items-center justify-center">
              <i data-lucide="chevron-down" class="w-3.5 h-3.5"></i>
            </span>
          </button>
          ${selectMode && wsConvs.length > 0 ? `
            <button type="button" class="btn-select-project-chats chat-select-checkbox ${allProjectSelected ? 'is-checked' : ''}" title="${allProjectSelected ? 'Deselect' : 'Select'} all ${wsConvs.length} chat(s) in ${escapeHtml(wsDisplayName)}">
              ${allProjectSelected ? '<i data-lucide="check" class="w-2.5 h-2.5"></i>' : ''}
            </button>
          ` : `
            <i data-lucide="${isWsMissing ? 'folder-x' : 'folder'}" class="w-3.5 h-3.5 ${isWsMissing ? 'text-amber-400' : (isWsActive ? 'text-emerald-400 fill-emerald-400/20' : 'text-zinc-500')} flex-shrink-0"></i>
          `}
          <span class="ws-display-name truncate text-xs font-medium ${isWsMissing ? 'text-amber-300' : (isWsActive ? 'text-white font-semibold' : 'text-zinc-400 group-hover:text-zinc-200')}" title="${escapeHtml(ws.path)}${isWsMissing ? ' (Folder not found on disk — click Change Directory to relocate)' : ' (double-click to rename)'}">
            ${escapeHtml(wsDisplayName)}
          </span>
          ${isWsMissing ? `<i data-lucide="alert-triangle" class="w-3 h-3 ws-missing-badge" title="Folder not found on disk — click Change Directory to relocate"></i>` : ''}
        </div>
        <div class="flex items-center space-x-0.5 flex-shrink-0">
          ${isFolderCollapsed && wsConvs.length > 0 ? `<span class="text-[10px] font-mono text-zinc-500 px-1 rounded bg-zinc-800/70" title="${wsConvs.length} chat(s) hidden">${wsConvs.length}</span>` : ''}
          <button type="button" class="btn-relocate-ws ${isWsMissing ? 'inline-flex text-amber-400 hover:text-amber-300' : 'hidden group-hover:inline-flex text-zinc-500 hover:text-emerald-400'} p-0.5 rounded hover:bg-zinc-700/60 transition cursor-pointer" title="Change project directory">
            <i data-lucide="folder-sync" class="w-3 h-3"></i>
          </button>
          <button type="button" class="btn-rename-ws hidden group-hover:inline-flex text-zinc-500 hover:text-zinc-200 p-0.5 rounded hover:bg-zinc-700/60 transition" title="Rename project display name (does not rename folder on disk)">
            <i data-lucide="edit-2" class="w-3 h-3"></i>
          </button>
          <button type="button" class="btn-move-ws-group hidden group-hover:inline-flex text-zinc-500 hover:text-sky-400 p-0.5 rounded hover:bg-zinc-700/60 transition" title="Move project into a workspace folder">
            <i data-lucide="folder-input" class="w-3 h-3"></i>
          </button>
          <button type="button" class="btn-delete-ws hidden group-hover:inline-flex text-zinc-500 hover:text-red-400 p-0.5 rounded hover:bg-zinc-700/60 transition" title="Remove project ${escapeHtml(wsDisplayName)}">
            <i data-lucide="trash-2" class="w-3 h-3"></i>
          </button>
          <button type="button" class="btn-new-conv-in-ws text-zinc-400 hover:text-white p-0.5 rounded hover:bg-zinc-700/60 transition" title="New conversation in ${escapeHtml(wsDisplayName)}">
            <i data-lucide="plus" class="w-3.5 h-3.5"></i>
          </button>
        </div>
      `;

      folderRow.addEventListener('dblclick', (e) => {
        if (e.target.closest('button')) return;
        e.stopPropagation();
        renameWorkspaceDisplay(ws);
      });

      folderRow.addEventListener('click', (e) => {
        if (e.target.closest('.btn-select-project-chats')) {
          e.stopPropagation();
          if (typeof toggleProjectConvsSelection === 'function') {
            toggleProjectConvsSelection(wsConvs.map(c => c.id));
          }
          return;
        }
        if (e.target.closest('.btn-relocate-ws')) {
          e.stopPropagation();
          openRelocateProjectModal(ws);
          return;
        }
        if (e.target.closest('.btn-rename-ws')) {
          e.stopPropagation();
          renameWorkspaceDisplay(ws);
          return;
        }
        if (e.target.closest('.btn-move-ws-group')) {
          e.stopPropagation();
          promptMoveWorkspaceToGroup(ws);
          return;
        }
        if (e.target.closest('.btn-delete-ws')) {
          e.stopPropagation();
          openDeleteProjectModal(ws, wsConvs.length, e);
          return;
        }
        if (e.target.closest('.btn-new-conv-in-ws')) {
          e.stopPropagation();
          createNewConversationInWorkspace(ws);
          return;
        }
        if (e.target.closest('.btn-toggle-folder-collapse')) {
          e.stopPropagation();
          toggleProjectFolderCollapse(ws.path);
          return;
        }
        if (wsConvs.length > 0 || isWsActive) {
          toggleProjectFolderCollapse(ws.path);
          return;
        }
        selectWorkspace(ws);
      });

      projectBlock.appendChild(folderRow);

      // Nested Conversations List under the Folder (omitted when collapsed)
      if (!isFolderCollapsed) {
        const nestedContainer = document.createElement('div');
        nestedContainer.className = 'pl-5 mt-0.5 space-y-0.5';

        if (wsConvs.length === 0) {
          if (isWsActive) {
            nestedContainer.innerHTML = `<div class="px-2 py-1 text-[11px] text-zinc-500 font-mono select-none">No conversations yet</div>`;
            projectBlock.appendChild(nestedContainer);
          }
        } else {
          const isExpanded = Boolean(state.expandedProjects[ws.path]);
          const visibleConvs = isExpanded ? wsConvs : wsConvs.slice(0, 6);

          visibleConvs.forEach(conv => {
            const isConvActive = conv.id === state.activeConvId;
            const isSelected = Boolean(state.selectedConvIds && state.selectedConvIds.has(conv.id));
            const convRow = document.createElement('div');
            convRow.dataset.convActive = isConvActive ? 'true' : 'false';
            convRow.dataset.convId = conv.id;
            convRow.className = isSelected
              ? 'group flex items-center justify-between px-2.5 py-1.5 rounded-lg chat-row-selected font-medium cursor-pointer transition'
              : (isConvActive
                ? 'group flex items-center justify-between px-2.5 py-1.5 rounded-lg bg-zinc-800/90 text-white font-medium cursor-pointer transition'
                : 'group flex items-center justify-between px-2.5 py-1.2 rounded-lg text-zinc-400 hover:text-zinc-200 hover:bg-zinc-900/50 cursor-pointer transition');

            const timeLabel = formatRelativeTime(conv.updated_at || conv.created_at);
            convRow.innerHTML = `
              <div class="flex items-center space-x-2 min-w-0 pr-2">
                ${selectMode ? `
                  <span class="chat-select-checkbox ${isSelected ? 'is-checked' : ''}">
                    ${isSelected ? '<i data-lucide="check" class="w-2.5 h-2.5"></i>' : ''}
                  </span>
                ` : ''}
                <span class="truncate text-[12px]">${escapeHtml(conv.title || 'New Coding Session')}</span>
              </div>
              <div class="flex items-center space-x-1 flex-shrink-0">
                <span class="text-[11px] text-zinc-500 ${selectMode ? '' : 'group-hover:hidden'} flex-shrink-0 font-mono">${timeLabel}</span>
                ${selectMode ? '' : `
                  <button type="button" class="hidden group-hover:inline-flex text-zinc-400 hover:text-zinc-200 p-0.5 rounded transition btn-rename-conv" title="Rename conversation">
                    <i data-lucide="edit-2" class="w-3 h-3"></i>
                  </button>
                  <button type="button" class="hidden group-hover:inline-flex text-zinc-400 hover:text-red-400 p-0.5 rounded transition btn-delete-conv" title="Delete conversation">
                    <i data-lucide="trash-2" class="w-3 h-3"></i>
                  </button>
                `}
              </div>
            `;

            convRow.addEventListener('click', (e) => {
              if (e.target.closest('.btn-rename-conv')) {
                e.stopPropagation();
                renameConversation(conv.id, e);
                return;
              }
              if (e.target.closest('.btn-delete-conv')) {
                e.stopPropagation();
                deleteConversation(conv.id, e);
                return;
              }
              if (state.chatSelectMode || e.ctrlKey || e.metaKey || e.shiftKey) {
                e.preventDefault();
                e.stopPropagation();
                toggleConvSelection(conv.id, e.shiftKey);
                return;
              }
              selectConversation(conv.id);
            });
            convRow.addEventListener('dblclick', (e) => {
              if (state.chatSelectMode) return;
              e.stopPropagation();
              renameConversation(conv.id, e);
            });

            nestedContainer.appendChild(convRow);
          });

          if (wsConvs.length > 6) {
            const expandBtn = document.createElement('button');
            expandBtn.type = 'button';
            expandBtn.className = 'px-2.5 py-1 text-[11px] text-zinc-500 hover:text-zinc-300 transition block text-left';
            expandBtn.textContent = isExpanded ? 'Show less' : `See all (${wsConvs.length})`;
            expandBtn.addEventListener('click', (e) => {
              e.stopPropagation();
              state.expandedProjects[ws.path] = !state.expandedProjects[ws.path];
              renderSidebarProjectsTree();
            });
            nestedContainer.appendChild(expandBtn);
          }
          projectBlock.appendChild(nestedContainer);
        }
      }

      return projectBlock;
    };

    if (!projectsCollapsed) {
      // Collect all named workspace folders (from state.workspaceGroups + any ws.group values)
      const groupNames = [];
      const seenGroups = new Set();
      (Array.isArray(state.workspaceGroups) ? state.workspaceGroups : []).forEach(g => {
        const clean = String(g || '').trim();
        if (clean && !seenGroups.has(clean.toLowerCase())) {
          seenGroups.add(clean.toLowerCase());
          groupNames.push(clean);
        }
      });
      projectWorkspaces.forEach(ws => {
        const g = String(ws.group || '').trim();
        if (g && !seenGroups.has(g.toLowerCase())) {
          seenGroups.add(g.toLowerCase());
          groupNames.push(g);
        }
      });

      if (projectWorkspaces.length === 0 && groupNames.length === 0) {
        projectsContainer.innerHTML = `
          <div class="px-2 py-1.5 text-[11px] text-zinc-500 font-mono">
            No project workspaces open. Click "+" above to add a folder.
          </div>
        `;
      } else {
        // Render each Workspace Folder group first
        groupNames.forEach(groupName => {
          const gKey = groupName.toLowerCase();
          const groupProjects = projectWorkspaces.filter(ws => String(ws.group || '').trim().toLowerCase() === gKey);
          const isGroupCollapsed = Boolean((state.collapsedWorkspaceGroups || {})[gKey]);

          const groupBlock = document.createElement('div');
          groupBlock.className = 'space-y-1 rounded-lg border border-white/[0.04] bg-zinc-900/30 p-1';

          const groupHeader = document.createElement('div');
          groupHeader.draggable = true;
          groupHeader.className = 'group flex items-center justify-between px-1.5 py-1 rounded-md cursor-pointer hover:bg-zinc-800/50 transition select-none';
          groupHeader.addEventListener('dragstart', (e) => {
            e.stopPropagation();
            _sidebarDragState = { type: 'group', name: groupName };
            groupBlock.classList.add('sidebar-dragging');
            if (e.dataTransfer) {
              e.dataTransfer.setData('text/unjess-group-name', groupName);
              e.dataTransfer.effectAllowed = 'move';
            }
          });
          groupHeader.addEventListener('dragend', () => {
            _sidebarDragState = null;
            groupBlock.classList.remove('sidebar-dragging');
            clearSidebarDropIndicators();
          });
          groupHeader.innerHTML = `
            <div class="flex items-center space-x-1.5 min-w-0 flex-1">
              <span class="sidebar-chevron ${isGroupCollapsed ? 'is-collapsed' : ''} inline-flex items-center justify-center text-zinc-500 flex-shrink-0">
                <i data-lucide="chevron-down" class="w-3 h-3"></i>
              </span>
              <i data-lucide="layers" class="w-3.5 h-3.5 text-sky-400/80 flex-shrink-0"></i>
              <span class="truncate text-[11px] font-semibold text-zinc-200 tracking-wide">${escapeHtml(groupName)}</span>
              <span class="text-[10px] font-mono text-zinc-500 flex-shrink-0">(${groupProjects.length})</span>
            </div>
            <div class="flex items-center space-x-0.5 flex-shrink-0">
              <button type="button" class="btn-rename-group hidden group-hover:inline-flex text-zinc-500 hover:text-zinc-200 p-0.5 rounded hover:bg-zinc-700/60 transition" title="Rename workspace folder">
                <i data-lucide="edit-2" class="w-3 h-3"></i>
              </button>
              <button type="button" class="btn-delete-group hidden group-hover:inline-flex text-zinc-500 hover:text-red-400 p-0.5 rounded hover:bg-zinc-700/60 transition" title="Remove workspace folder (keeps projects)">
                <i data-lucide="trash-2" class="w-3 h-3"></i>
              </button>
            </div>
          `;

          groupHeader.addEventListener('click', (e) => {
            if (e.target.closest('.btn-rename-group')) {
              e.stopPropagation();
              renameWorkspaceGroup(groupName);
              return;
            }
            if (e.target.closest('.btn-delete-group')) {
              e.stopPropagation();
              deleteWorkspaceGroup(groupName);
              return;
            }
            toggleWorkspaceGroupCollapse(groupName);
          });

          // Drag & drop: reorder Workspace Folders OR drop a project into this Workspace Folder
          groupBlock.addEventListener('dragover', (e) => {
            const isGroupDrag = (_sidebarDragState && _sidebarDragState.type === 'group') ||
              (e.dataTransfer && e.dataTransfer.types.includes('text/unjess-group-name'));
            if (isGroupDrag) {
              if (_sidebarDragState && String(_sidebarDragState.name || '').toLowerCase() === gKey) return;
              e.preventDefault();
              e.stopPropagation();
              const rect = groupBlock.getBoundingClientRect();
              const after = (e.clientY - rect.top) > (rect.height / 2);
              clearSidebarDropIndicators();
              groupBlock.classList.add(after ? 'sidebar-drop-after' : 'sidebar-drop-before');
              return;
            }
            const isProjDrag = (_sidebarDragState && _sidebarDragState.type === 'project') ||
              (e.dataTransfer && e.dataTransfer.types.includes('text/unjess-ws-path'));
            if (isProjDrag) {
              e.preventDefault();
              groupBlock.classList.add('ring-1', 'ring-sky-400/70', 'bg-sky-950/20');
            }
          });
          groupBlock.addEventListener('dragleave', (e) => {
            if (!groupBlock.contains(e.relatedTarget)) {
              groupBlock.classList.remove('ring-1', 'ring-sky-400/70', 'bg-sky-950/20', 'sidebar-drop-before', 'sidebar-drop-after');
            }
          });
          groupBlock.addEventListener('drop', (e) => {
            e.preventDefault();
            groupBlock.classList.remove('ring-1', 'ring-sky-400/70', 'bg-sky-950/20');
            const isGroupDrag = (_sidebarDragState && _sidebarDragState.type === 'group') ||
              (e.dataTransfer && e.dataTransfer.types.includes('text/unjess-group-name'));
            if (isGroupDrag) {
              e.stopPropagation();
              const rect = groupBlock.getBoundingClientRect();
              const after = (e.clientY - rect.top) > (rect.height / 2);
              const srcGroup = (e.dataTransfer && e.dataTransfer.getData('text/unjess-group-name')) || (_sidebarDragState && _sidebarDragState.name) || '';
              clearSidebarDropIndicators();
              if (srcGroup) reorderWorkspaceGroupRelative(srcGroup, groupName, after);
              return;
            }
            clearSidebarDropIndicators();
            const wsPath = (e.dataTransfer && e.dataTransfer.getData('text/unjess-ws-path')) || (_sidebarDragState && _sidebarDragState.path) || '';
            const wsObj = (state.workspaces || []).find(w => normPath(w.path) === normPath(wsPath));
            if (wsObj) assignWorkspaceGroup(wsObj, groupName);
          });

          groupBlock.appendChild(groupHeader);

          if (!isGroupCollapsed) {
            const groupList = document.createElement('div');
            groupList.className = 'pl-2 space-y-1';
            if (groupProjects.length === 0) {
              groupList.innerHTML = `<div class="px-2 py-1 text-[10px] text-zinc-500 italic select-none">Drag a project here or click the move icon</div>`;
            } else {
              groupProjects.forEach(ws => groupList.appendChild(renderProjectBlock(ws)));
            }
            groupBlock.appendChild(groupList);
          }

          projectsContainer.appendChild(groupBlock);
        });

        // Render ungrouped top-level projects
        const ungroupedProjects = projectWorkspaces.filter(ws => !String(ws.group || '').trim());
        ungroupedProjects.forEach(ws => {
          projectsContainer.appendChild(renderProjectBlock(ws));
        });
      }
    }
  }

  // 3. Render Quick Chats Section
  const quickConvs = (state.conversations || []).filter(conv => !matchedConvIds.has(conv.id));
  const quickCollapsed = Boolean(state.quickChatsSectionCollapsed);
  const quickToggleBtn = document.getElementById('btn-toggle-quick-chats-section');
  const quickChevronEl = document.getElementById('quick-chats-section-chevron');
  const quickCountEl = document.getElementById('quick-chats-section-count');
  if (quickToggleBtn) quickToggleBtn.setAttribute('aria-expanded', String(!quickCollapsed));
  if (quickChevronEl) quickChevronEl.classList.toggle('is-collapsed', quickCollapsed);
  if (quickCountEl) {
    quickCountEl.textContent = quickCollapsed && quickConvs.length > 0 ? `(${quickConvs.length})` : '';
  }

  if (quickContainer) {
    quickContainer.classList.toggle('hidden', quickCollapsed);
    quickContainer.innerHTML = '';

    if (!quickCollapsed) {
      if (quickConvs.length === 0) {
        quickContainer.innerHTML = `<div class="px-2 py-1 text-[11px] text-zinc-600 select-none">No quick chats yet</div>`;
      } else {
        quickConvs.forEach(conv => {
          const isConvActive = conv.id === state.activeConvId;
          const selectMode = Boolean(state.chatSelectMode);
          const isSelected = Boolean(state.selectedConvIds && state.selectedConvIds.has(conv.id));
          const convRow = document.createElement('div');
          convRow.dataset.convId = conv.id;
          convRow.className = isSelected
            ? 'group flex items-center justify-between px-2.5 py-1.5 rounded-lg chat-row-selected font-medium cursor-pointer transition'
            : (isConvActive
              ? 'group flex items-center justify-between px-2.5 py-1.5 rounded-lg bg-zinc-800/90 text-white font-medium cursor-pointer transition'
              : 'group flex items-center justify-between px-2.5 py-1.2 rounded-lg text-zinc-400 hover:text-zinc-200 hover:bg-zinc-900/50 cursor-pointer transition');

          const timeLabel = formatRelativeTime(conv.updated_at || conv.created_at);
          convRow.innerHTML = `
            <div class="flex items-center space-x-2 min-w-0 pr-2">
              ${selectMode ? `
                <span class="chat-select-checkbox ${isSelected ? 'is-checked' : ''}">
                  ${isSelected ? '<i data-lucide="check" class="w-2.5 h-2.5"></i>' : ''}
                </span>
              ` : ''}
              <span class="truncate text-[12px]">${escapeHtml(conv.title || 'Quick Chat')}</span>
            </div>
            <div class="flex items-center space-x-1 flex-shrink-0">
              <span class="text-[11px] text-zinc-500 ${selectMode ? '' : 'group-hover:hidden'} flex-shrink-0 font-mono">${timeLabel}</span>
              ${selectMode ? '' : `
                <button type="button" class="hidden group-hover:inline-flex text-zinc-400 hover:text-zinc-200 p-0.5 rounded transition btn-rename-conv" title="Rename conversation">
                  <i data-lucide="edit-2" class="w-3 h-3"></i>
                </button>
                <button type="button" class="hidden group-hover:inline-flex text-zinc-400 hover:text-red-400 p-0.5 rounded transition btn-delete-conv" title="Delete conversation">
                  <i data-lucide="trash-2" class="w-3 h-3"></i>
                </button>
              `}
            </div>
          `;

          convRow.addEventListener('click', (e) => {
            if (e.target.closest('.btn-rename-conv')) {
              e.stopPropagation();
              renameConversation(conv.id, e);
              return;
            }
            if (e.target.closest('.btn-delete-conv')) {
              e.stopPropagation();
              deleteConversation(conv.id, e);
              return;
            }
            if (state.chatSelectMode || e.ctrlKey || e.metaKey || e.shiftKey) {
              e.preventDefault();
              e.stopPropagation();
              toggleConvSelection(conv.id, e.shiftKey);
              return;
            }
            selectConversation(conv.id);
          });
          convRow.addEventListener('dblclick', (e) => {
            if (state.chatSelectMode) return;
            e.stopPropagation();
            renameConversation(conv.id, e);
          });

          quickContainer.appendChild(convRow);
        });
      }
    }
  }

  // Scope icon hydration strictly to sidebar containers instead of scanning the entire 14k-line DOM
  if (projectsContainer) lucide.createIcons({ root: projectsContainer });
  if (quickContainer) lucide.createIcons({ root: quickContainer });
}

function renderConversations() {
  renderSidebarProjectsTree();
}

function renderWorkspaces() {
  renderSidebarProjectsTree();
}

function renderActiveTools() {
  const container = document.getElementById('tools-list-container');
  if (!container) return;
  container.innerHTML = '';

  Object.values(state.tools).forEach(tool => {
    const row = document.createElement('div');
    row.className = 'flex items-center justify-between group cursor-pointer';
    
    row.innerHTML = `
      <div class="flex items-center space-x-3 min-w-0 pr-2" title="${escapeHtml(tool.desc)}">
        <div class="w-8 h-8 rounded-lg bg-slate-800 border border-white/5 flex items-center justify-center text-slate-300 flex-shrink-0">
          <i data-lucide="${tool.icon}" class="w-4 h-4"></i>
        </div>
        <div class="min-w-0">
          <div class="font-medium text-slate-200 text-xs">${tool.name}</div>
          <div class="text-[11px] text-slate-500 truncate" title="${escapeHtml(tool.desc)}">${tool.desc}</div>
        </div>
      </div>
      <div class="tool-switch cursor-pointer p-0.5" data-tool="${tool.id}">
        <div class="w-7 h-3.5 rounded-full p-0.5 switch-track ${tool.enabled ? 'bg-zinc-200' : 'bg-slate-700'}">
          <div class="w-2.5 h-2.5 rounded-full ${tool.enabled ? 'bg-zinc-950' : 'bg-white'} switch-thumb transform ${tool.enabled ? 'translate-x-3.5' : 'translate-x-0'}"></div>
        </div>
      </div>
    `;

    row.addEventListener('click', () => {
      tool.enabled = !tool.enabled;
      renderActiveTools();
    });
    container.appendChild(row);
  });
  lucide.createIcons();
}

// -------------------------------------------------------------------------
// 3. BACKEND HEALTH CHECK & AUTO-RECONNECT PROBE
// -------------------------------------------------------------------------
let isBackendAlive = true;

function setBackendStatus(online, message = '') {
  const pill = document.getElementById('backend-status-pill');
  const dot = document.getElementById('backend-status-dot');
  const text = document.getElementById('backend-status-text');
  if (!pill || !dot || !text) return;

  if (online) {
    pill.className = '!hidden';
    dot.className = 'w-1.5 h-1.5 rounded-full bg-emerald-400';
    text.textContent = message || 'Engine Ready';
  } else {
    pill.className = '!hidden';
    dot.className = 'w-1.5 h-1.5 rounded-full bg-sky-400 animate-ping';
    text.textContent = message || 'Starting Daemon...';
  }
}

async function checkBackendHealth() {
  try {
    const resp = await fetch(`${API_BASE}/api/health`, {
      cache: 'no-store'
    });
    if (resp.ok) {
      const wasDisconnected = !isBackendAlive;
      isBackendAlive = true;
      setBackendStatus(true, 'Engine Ready');

      if (wasDisconnected) {
        try {
          const stateResp = await fetch(`${API_BASE}/api/harness/state?workspace=${encodeURIComponent(state.activeWorkspace || '')}`, {
            cache: 'no-store'
          });
          if (stateResp.ok) {
            const hData = await stateResp.json();
            if (hData.skills_count !== undefined) {
              const sc = document.getElementById('inspector-skills-count');
              if (sc) sc.textContent = `${hData.skills_count} loaded`;
              const bs = document.getElementById('badge-skills-count');
              if (bs) bs.textContent = String(hData.skills_count);
            }
            if (hData.mcp_count !== undefined) {
              const mc = document.getElementById('inspector-mcp-count');
              if (mc) mc.textContent = `${hData.mcp_count} configured`;
              const bm = document.getElementById('badge-mcp-count');
              if (bm) bm.textContent = String(hData.mcp_count);
            }
            if (Array.isArray(hData.subagent_runs)) {
              mergeSubagentRuns(hData.subagent_runs);
            }

            const hs = hData.state || {};
            if (hs.workspaces && hs.workspaces.length > 0) state.workspaces = hs.workspaces;
            if (Array.isArray(hs.workspace_groups)) state.workspaceGroups = hs.workspace_groups;
            if (hs.conversations && hs.conversations.length > 0) {
              state.conversations = hs.conversations;
              if (isAgentRunning && activePendingTurn) {
                const runningConv = state.conversations.find(c => c && c.id === activePendingTurn._convId);
                if (runningConv) ensurePendingTurnAttached(runningConv);
              }
              hs.conversations.forEach(c => {
                (c.turns || []).forEach(t => {
                  if (Array.isArray(t.subagents) && t.subagents.length > 0) {
                    mergeSubagentRuns(t.subagents);
                  }
                });
              });
            }
            if (hs.workflows) state.workflows = hs.workflows;
            if (hs.agents) state.agents = hs.agents;
            if (Array.isArray(hs.subagent_runs)) mergeSubagentRuns(hs.subagent_runs);

            if (hData.workspace_files) {
              state.workspaceFiles = hData.workspace_files.files || [];
              state.htmlFiles = hData.workspace_files.html_files || [];
              const countBadge = document.getElementById('nav-files-count');
              if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
            }
            if (hData.git_info || (hData.workspace_files && hData.workspace_files.git_info)) {
              updateGitBadge(hData.git_info || hData.workspace_files.git_info);
            }

            renderConversations();
            if (state.activeTab === 'workflows') renderWorkflows();
            if (state.activeTab === 'agents') renderAgents();
            renderMessages();
            if (state.activeTab === 'browser') populateBrowserHtmlDropdown();
          }
        } catch (reSyncErr) {
          console.warn('Failed resyncing state after reconnect:', reSyncErr);
        }
      }
    } else {
      isBackendAlive = false;
      setBackendStatus(false, 'Starting Daemon...');
    }
  } catch (e) {
    isBackendAlive = false;
    setBackendStatus(false, 'Starting Daemon...');
  }
}

