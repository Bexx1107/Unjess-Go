// -------------------------------------------------------------------------
// 8. NAVIGATION & CONVERSATION / WORKSPACE SWITCHING
// -------------------------------------------------------------------------
function switchNavTab(tabId, subTabId = '') {
  state.activeTab = tabId;

  if (window.innerWidth < 1024) {
    closeMobileDrawers();
  }

  ['chat', 'agents', 'workflows', 'schedules', 'files', 'browser', 'settings'].forEach(id => {
    const btn = document.getElementById(`nav-btn-${id}`);
    const view = document.getElementById(`tab-view-${id}`);
    if (btn) {
      if (id === tabId) {
        btn.className = 'w-full flex items-center justify-between px-3 py-1.5 rounded-md bg-unjessCard text-white border border-unjessBorder text-left transition';
        const icon = btn.querySelector('i');
        if (icon) icon.className = 'w-4 h-4 text-unjessEmerald';
      } else {
        btn.className = 'w-full flex items-center justify-between px-3 py-1.5 rounded-md text-slate-400 hover:text-slate-200 hover:bg-unjessCard/50 text-left transition';
        const icon = btn.querySelector('i');
        if (icon) icon.className = 'w-4 h-4 text-slate-400';
      }
    }
    if (view) {
      view.classList.toggle('hidden', id !== tabId);
    }
  });

  if (tabId === 'settings') {
    if (subTabId) {
      switchSettingsSubTab(subTabId);
    }
    loadAllSettings();
    loadSkillsList();
    loadMcpServers();
  } else if (tabId === 'schedules') {
    loadSchedules();
  } else if (tabId === 'files') {
    refreshWorkspaceFiles().then(() => {
      if (!currentEditorPath && state.workspaceFiles.length > 0) {
        const readme = state.workspaceFiles.find(f => f.path.toLowerCase() === 'readme.md') || state.workspaceFiles[0];
        if (readme) openFileInEditor(readme.path);
      }
    });
  } else if (tabId === 'browser') {
    populateBrowserHtmlDropdown();
    setBrowserEngineMode(state.browserEngineMode || (isNativeWebViewHost() ? 'native' : 'proxy'));
    const urlInput = document.getElementById('browser-url-input');
    if (!urlInput.value) {
      const defaultHtml = state.htmlFiles.find(h => h.endsWith('index.html')) || state.htmlFiles[0] || '';
      const fallbackSearch = isNativeWebViewHost() ? 'https://duckduckgo.com' : 'https://html.duckduckgo.com/html/';
      navigateBrowser(defaultHtml || fallbackSearch);
    }
  } else if (tabId === 'agents') {
    renderAgents();
  } else if (tabId === 'workflows') {
    renderWorkflows();
  }
  lucide.createIcons();
  if (typeof syncNativeBrowserBounds === 'function') {
    requestAnimationFrame(syncNativeBrowserBounds);
  }
}

function updateWorkspaceUI(wsPath, isQuickOverride = null) {
  if (!wsPath) return;
  state.activeWorkspace = wsPath;
  const isQuick = isQuickOverride !== null ? Boolean(isQuickOverride) : isQuickWorkspacePath(wsPath);
  const matchedWs = !isQuick ? (state.workspaces || []).find(w => w && w.path && normPath(w.path) === normPath(wsPath)) : null;
  const parts = wsPath.replace(/\\/g, '/').split('/').filter(Boolean);
  state.activeWorkspaceName = isQuick
    ? 'Quick Chat'
    : ((matchedWs && matchedWs.name) || parts[parts.length - 1] || wsPath);
  const displayPath = isQuick ? 'Quick Chat (No project folder)' : wsPath;

  const activeProjEl = document.getElementById('active-project-name');
  if (activeProjEl) activeProjEl.textContent = state.activeWorkspaceName;
  const feedPathEl = document.getElementById('feed-working-path');
  if (feedPathEl) feedPathEl.textContent = displayPath;
  const inspNameEl = document.getElementById('inspector-workspace-name');
  if (inspNameEl) inspNameEl.textContent = state.activeWorkspaceName;
  const inspPathEl = document.getElementById('inspector-workspace-path');
  if (inspPathEl) inspPathEl.textContent = displayPath;
  const termCwd = document.getElementById('terminal-cwd-label');
  if (termCwd) termCwd.textContent = `(${wsPath})`;

  const sbName = document.getElementById('sidebar-active-ws-name');
  if (sbName) sbName.textContent = state.activeWorkspaceName;
  const sbPath = document.getElementById('sidebar-active-ws-path');
  if (sbPath) {
    sbPath.textContent = displayPath;
    sbPath.title = wsPath;
  }
  const dockWsName = document.getElementById('dock-active-folder-name');
  if (dockWsName) dockWsName.textContent = state.activeWorkspaceName;
  const dockWsPath = document.getElementById('dock-active-folder-path');
  if (dockWsPath) {
    dockWsPath.textContent = displayPath;
    dockWsPath.title = wsPath;
  }
}

function selectConversation(convId) {
  state.activeConvId = convId;
  if (window.innerWidth < 1024) {
    closeMobileDrawers();
  }
  let wsChanged = false;
  const conv = getActiveConversation();
  if (conv) {
    ensurePendingTurnAttached(conv);
    const titleEl = document.getElementById('feed-project-title');
    if (titleEl) titleEl.textContent = conv.title;
    const convIsQuick = conv.mode === 'quick' || isQuickWorkspacePath(conv.workspace);
    if (conv.workspace) {
      const matchingWs = !convIsQuick ? state.workspaces.find(w => w && w.path && normPath(w.path) === normPath(conv.workspace)) : null;
      const targetWs = matchingWs ? matchingWs.path : conv.workspace;
      wsChanged = normPath(targetWs) !== normPath(state.activeWorkspace);
      updateWorkspaceUI(targetWs, convIsQuick);
    }
  }

  const convSubs = getActiveConvSubagents();
  state.activeSubagentId = convSubs.length > 0 ? convSubs[0].id : null;
  if (convSubs.length > 0) {
    renderSubagentRail();
    renderSubagentTranscript();
  }
  updateRunningSubagentsBar();

  // Single sidebar rebuild (previously rebuilt twice via renderWorkspaces + renderConversations)
  renderConversations();
  _chatStickToBottom = true;
  renderMessages(true);
  switchNavTab('chat');
  if (wsChanged) {
    // Refresh disk files asynchronously after the chat paints
    setTimeout(() => { refreshWorkspaceFiles(); }, 0);
  }
}

function selectNewChatWsMode(mode) {
  const radio = document.querySelector(`input[name="new-chat-ws-mode"][value="${mode}"]`);
  if (radio) radio.checked = true;

  document.querySelectorAll('.new-chat-option-card').forEach(card => {
    const isSelected = card.getAttribute('data-mode') === mode;
    card.classList.toggle('border-white/30', isSelected);
    card.classList.toggle('bg-zinc-900/90', isSelected);
    card.classList.toggle('shadow-md', isSelected);
    card.classList.toggle('border-unjessBorder', !isSelected);
    card.classList.toggle('bg-slate-900/50', !isSelected);

    const circle = card.querySelector('.new-chat-radio-circle');
    if (circle) {
      circle.className = `new-chat-radio-circle w-4 h-4 rounded-full border flex items-center justify-center mt-0.5 flex-shrink-0 transition ${
        isSelected ? 'border-white bg-white text-zinc-950' : 'border-zinc-600 bg-transparent'
      }`;
      circle.innerHTML = isSelected ? '<div class="w-1.5 h-1.5 rounded-full bg-zinc-950"></div>' : '';
    }
  });
}

