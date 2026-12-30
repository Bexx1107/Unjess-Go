// -------------------------------------------------------------------------
// 12. BOOTSTRAP & EVENT BINDINGS
// -------------------------------------------------------------------------
document.addEventListener('DOMContentLoaded', async () => {
  syncViewportHeight();
  // Responsive initial drawer configuration (Right Inspector hidden by default)
  if (window.innerWidth < 1024) {
    state.leftSidebarOpen = false;
    state.rightInspectorOpen = false;
    state.isSubagentSplitOpen = false;
  } else {
    state.leftSidebarOpen = true;
    state.rightInspectorOpen = false;
  }
  syncResponsiveSidebars();
  initSidepanelResizers();

  window.addEventListener('resize', () => {
    syncViewportHeight();
    syncResponsiveSidebars();
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput();
  });

  renderActiveTools();
  initTerminal();
  initMentionAutocomplete();
  if (typeof autoResizeChatInput === 'function') autoResizeChatInput();

  // 1. Load All Settings & Skills & MCP Servers first
  await loadAllSettings();
  await loadSkillsList();
  await loadMcpServers();
  await loadSchedules();

  // 2. Load Real Harness State (Workspaces, Conversations, Workflows, Subagents)
  try {
    const hResp = await fetch(`${API_BASE}/api/harness/state`);
    if (hResp.ok) {
      const hData = await hResp.json();
      isBackendAlive = true;
      setBackendStatus(true, 'Engine Ready');
      const hs = hData.state || {};
      state.workspaces = hs.workspaces || [];
      state.workspaceGroups = Array.isArray(hs.workspace_groups) ? hs.workspace_groups : [];
      state.conversations = hs.conversations || [];
      state.workflows = hs.workflows || [];
      state.agents = hs.agents || [];
      state.activeConvId = hs.active_conversation_id || (state.conversations[0]?.id || '');

      const initialConv = state.conversations.find(c => c.id === state.activeConvId);
      const initialIsQuick = initialConv ? (initialConv.mode === 'quick' || isQuickWorkspacePath(initialConv.workspace)) : false;
      const activeWs = (initialConv && initialConv.workspace) || hs.active_workspace || (state.workspaces[0]?.path || '');
      updateWorkspaceUI(activeWs, initialIsQuick);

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

      if (hData.workspace_files) {
        state.workspaceFiles = hData.workspace_files.files || [];
        state.htmlFiles = hData.workspace_files.html_files || [];
        const countBadge = document.getElementById('nav-files-count');
        if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
      }
      if (hData.git_info || (hData.workspace_files && hData.workspace_files.git_info)) {
        updateGitBadge(hData.git_info || hData.workspace_files.git_info);
      }
    } else {
      isBackendAlive = false;
      setBackendStatus(false, 'Starting Daemon...');
    }
  } catch (e) {
    isBackendAlive = false;
    setBackendStatus(false, 'Starting Daemon...');
  }

  renderWorkspaces();
  renderConversations();
  renderWorkflows();
  renderAgents();
  _chatStickToBottom = true;
  renderMessages(true);
  syncAgentModeUI();
  syncPromptModifiersUI(true);
  populateBrowserHtmlDropdown();

  const activeConv = getActiveConversation();
  if (activeConv) {
    document.getElementById('feed-project-title').textContent = activeConv.title;
  }

  // 3. Fetch Ollama & Provider Models
  const savedModel = localStorage.getItem('unjess_last_selected_model');
  if (savedModel) state.selectedModel = savedModel;
  await fetchAndSyncModels(state.ollamaUrl, state.ollamaApiKey);

  // Workspace selector dropdown
  const projBtn = document.getElementById('project-selector-btn');
  const projMenu = document.getElementById('project-dropdown-menu');
  projBtn?.addEventListener('click', (e) => {
    e.stopPropagation();
    projMenu.classList.toggle('hidden');
    if (!projMenu.classList.contains('hidden')) {
      const container = document.getElementById('project-dropdown-items');
      container.innerHTML = '';
      state.workspaces.forEach(ws => {
        const item = document.createElement('div');
        const isAct = ws.path === state.activeWorkspace;
        const wsConvsCount = (state.conversations || []).filter(c => c && c.mode !== 'quick' && normPath(c.workspace) === normPath(ws.path)).length;
        item.className = 'group w-full text-left px-2.5 py-1.5 rounded-lg hover:bg-slate-800 text-slate-300 hover:text-white flex items-center justify-between text-xs font-mono transition cursor-pointer';
        item.innerHTML = `
          <div class="truncate pr-2 flex-1 min-w-0">
            <div class="text-white font-medium truncate">${escapeHtml(ws.name)}</div>
            <div class="text-[10px] text-slate-500 truncate">${escapeHtml(ws.path)}</div>
          </div>
          <div class="flex items-center space-x-1.5 flex-shrink-0">
            ${isAct ? '<i data-lucide="check" class="w-3.5 h-3.5 text-unjessEmerald flex-shrink-0"></i>' : ''}
            <button type="button" class="btn-dropdown-delete-ws hidden group-hover:inline-flex p-1 rounded text-zinc-500 hover:text-red-400 hover:bg-zinc-700/60 transition" title="Remove project ${escapeHtml(ws.name)}">
              <i data-lucide="trash-2" class="w-3.5 h-3.5"></i>
            </button>
          </div>
        `;
        item.addEventListener('click', (ev) => {
          if (ev.target.closest('.btn-dropdown-delete-ws')) {
            ev.stopPropagation();
            openDeleteProjectModal(ws, wsConvsCount, ev);
            return;
          }
          selectWorkspace(ws);
        });
        container.appendChild(item);
      });
      lucide.createIcons();
    }
  });

  document.getElementById('btn-toggle-projects-section')?.addEventListener('click', toggleProjectsSection);
  document.getElementById('btn-toggle-quick-chats-section')?.addEventListener('click', toggleQuickChatsSection);
  document.getElementById('btn-create-project-dropdown')?.addEventListener('click', promptAddWorkspace);
  document.getElementById('btn-add-workspace-group')?.addEventListener('click', promptCreateWorkspaceGroup);
  document.getElementById('btn-add-workspace')?.addEventListener('click', promptAddWorkspace);
  document.getElementById('btn-add-conversation')?.addEventListener('click', () => createQuickChat());
  document.getElementById('btn-quick-new-chat')?.addEventListener('click', () => openNewChatModal('quick'));

  // Send prompt button binding (Enter key and @ autocomplete handled in initMentionAutocomplete)
  document.getElementById('send-btn')?.addEventListener('click', () => sendUserPrompt());

  // Subagent chat input Enter key binding
  document.getElementById('subagent-chat-input')?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendSubagentMessage();
    }
  });

  // File attachment button & input
  document.getElementById('btn-dock-file')?.addEventListener('click', () => {
    document.getElementById('chat-file-input')?.click();
  });
  document.getElementById('chat-file-input')?.addEventListener('change', async (e) => {
    if (e.target.files && e.target.files.length > 0) {
      await processAndAttachFiles(e.target.files);
      e.target.value = '';
    }
  });

  // Folder selection controls in #new-chat-modal
  const wsSelectEl = document.getElementById('new-chat-ws-select');
  wsSelectEl?.addEventListener('focus', () => selectNewChatWsMode('specific'));
  wsSelectEl?.addEventListener('click', () => selectNewChatWsMode('specific'));
  wsSelectEl?.addEventListener('change', () => {
    selectNewChatWsMode('specific');
    if (wsSelectEl.value) {
      const folderInput = document.getElementById('new-chat-folder-input');
      if (folderInput) folderInput.value = wsSelectEl.value;
    }
  });

  const folderInputEl = document.getElementById('new-chat-folder-input');
  folderInputEl?.addEventListener('focus', () => selectNewChatWsMode('specific'));
  folderInputEl?.addEventListener('click', () => selectNewChatWsMode('specific'));
  folderInputEl?.addEventListener('input', () => selectNewChatWsMode('specific'));

  // Native Windows folder browser button in #new-chat-modal
  document.getElementById('btn-browse-native-folder')?.addEventListener('click', async () => {
    selectNewChatWsMode('specific');
    const btn = document.getElementById('btn-browse-native-folder');
    const origHtml = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Waiting...</span>';
    lucide.createIcons();

    const controller = new AbortController();
    const timeoutId = setTimeout(() => controller.abort(), 35000);

    try {
      const resp = await fetch(`${API_BASE}/api/harness/workspaces/browse`, {
        method: 'POST',
        signal: controller.signal
      });
      clearTimeout(timeoutId);
      if (resp.ok) {
        const data = await resp.json();
        if (data.status === 'ok' && data.path) {
          const folderInput = document.getElementById('new-chat-folder-input');
          if (folderInput) folderInput.value = data.path;
          const wsSel = document.getElementById('new-chat-ws-select');
          if (wsSel) {
            wsSel.value = Array.from(wsSel.options).some(o => o.value === data.path) ? data.path : '';
          }
          selectNewChatWsMode('specific');
        }
      }
    } catch (e) {
      console.warn('Browse native folder cancelled or timed out:', e);
    } finally {
      clearTimeout(timeoutId);
      btn.disabled = false;
      btn.innerHTML = origHtml;
      lucide.createIcons();
    }
  });

  // Chat multiselect toolbar & Escape shortcut
  document.getElementById('btn-toggle-chat-multiselect')?.addEventListener('click', () => toggleChatSelectMode());
  document.getElementById('btn-multiselect-all')?.addEventListener('click', () => selectAllVisibleConvs());
  document.getElementById('btn-multiselect-clear')?.addEventListener('click', () => clearSelectedConvs());
  document.getElementById('btn-multiselect-delete')?.addEventListener('click', () => deleteSelectedConversations());
  document.getElementById('btn-multiselect-done')?.addEventListener('click', () => toggleChatSelectMode(false));

  // Relocate Project Directory modal browse + Enter submit
  document.getElementById('btn-browse-relocate-folder')?.addEventListener('click', async () => {
    const btn = document.getElementById('btn-browse-relocate-folder');
    const origHtml = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Waiting...</span>';
    lucide.createIcons({ root: btn });
    try {
      const resp = await fetch(`${API_BASE}/api/harness/workspaces/browse`, { method: 'POST' });
      if (resp.ok) {
        const data = await resp.json();
        if (data.status === 'ok' && data.path) {
          const inp = document.getElementById('relocate-project-path-input');
          if (inp) inp.value = data.path;
        }
      }
    } catch (e) {
      console.warn('Browse relocate folder cancelled:', e);
    } finally {
      btn.disabled = false;
      btn.innerHTML = origHtml;
      lucide.createIcons({ root: btn });
    }
  });

  document.getElementById('relocate-project-path-input')?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      confirmRelocateProject();
    }
  });

  window.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    const relocateModal = document.getElementById('relocate-project-modal');
    if (relocateModal && !relocateModal.classList.contains('hidden')) {
      closeRelocateProjectModal();
      return;
    }
    if (state.chatSelectMode) {
      toggleChatSelectMode(false);
    }
  });

  // Paste (Ctrl+V) file & image support
  const chatInputArea = document.getElementById('chat-input-textarea');
  chatInputArea?.addEventListener('paste', async (e) => {
    const items = e.clipboardData?.items ? Array.from(e.clipboardData.items) : [];
    const itemFiles = items.filter(it => it.kind === 'file').map(it => it.getAsFile()).filter(Boolean);
    const files = itemFiles.length > 0 ? itemFiles : (e.clipboardData?.files ? Array.from(e.clipboardData.files) : []);
    if (files.length > 0) {
      e.preventDefault();
      e.stopPropagation();
      await processAndAttachFiles(files);
    }
  });

  window.addEventListener('paste', async (e) => {
    if (e.defaultPrevented) return;
    if (document.activeElement?.id === 'chat-input-textarea') return;
    if (state.activeTab !== 'chat') return;
    const activeTag = document.activeElement ? document.activeElement.tagName : '';
    if ((activeTag === 'INPUT' || activeTag === 'TEXTAREA') && document.activeElement?.id !== 'chat-input-textarea') {
      return;
    }
    const items = e.clipboardData?.items ? Array.from(e.clipboardData.items) : [];
    const itemFiles = items.filter(it => it.kind === 'file').map(it => it.getAsFile()).filter(Boolean);
    const files = itemFiles.length > 0 ? itemFiles : (e.clipboardData?.files ? Array.from(e.clipboardData.files) : []);
    if (files.length > 0) {
      e.preventDefault();
      e.stopPropagation();
      await processAndAttachFiles(files);
    }
  });

  // Drag and Drop files onto Chat Tab & Window
  const chatTabView = document.getElementById('tab-view-chat');
  const chatBox = document.getElementById('chat-input-box');
  
  const handleDragOver = (e) => {
    if (state.activeTab !== 'chat') return;
    e.preventDefault();
    e.stopPropagation();
    if (chatBox) chatBox.classList.add('border-zinc-400', 'bg-zinc-800/30');
  };
  const handleDragLeave = (e) => {
    if (state.activeTab !== 'chat') return;
    e.preventDefault();
    e.stopPropagation();
    if (chatBox) chatBox.classList.remove('border-zinc-400', 'bg-zinc-800/30');
  };
  const handleDrop = async (e) => {
    if (state.activeTab !== 'chat') return;
    e.preventDefault();
    e.stopPropagation();
    if (chatBox) chatBox.classList.remove('border-zinc-400', 'bg-zinc-800/30');
    const files = e.dataTransfer?.files;
    if (files && files.length > 0) {
      await processAndAttachFiles(files);
    }
  };

  ['dragenter', 'dragover'].forEach(ev => window.addEventListener(ev, handleDragOver));
  ['dragleave'].forEach(ev => window.addEventListener(ev, handleDragLeave));
  window.addEventListener('drop', handleDrop);

  // Dock helper buttons
  document.getElementById('btn-dock-search')?.addEventListener('click', () => {
    state.tools.browser.enabled = !state.tools.browser.enabled;
    renderActiveTools();
  });

  // SEPARATE Model Dropdowns: Bottom Pill vs Right Inspector Card!
  const modelPillBtn = document.getElementById('model-pill-btn');
  const bottomModelMenu = document.getElementById('model-menu');
  const inspectorModelCard = document.getElementById('inspector-model-card');
  const rightModelMenu = document.getElementById('inspector-model-menu');

  const openAndPrepareModelMenu = (targetMenu, otherMenu) => {
    otherMenu?.classList.add('hidden');
    if (!targetMenu) return;
    const willOpen = targetMenu.classList.contains('hidden');
    targetMenu.classList.toggle('hidden');
    if (willOpen) {
      state.modelSearchQuery = '';
      targetMenu._kbIndex = -1;
      refreshModelMenuListsOnly();
      const resEl = targetMenu.querySelector('.model-menu-results');
      if (resEl) resEl.scrollTop = 0;
      requestAnimationFrame(() => {
        const inp = targetMenu.querySelector('.model-search-input');
        if (inp) {
          inp.value = '';
          inp.focus();
        }
      });
    }
  };

  modelPillBtn?.addEventListener('click', (e) => {
    e.stopPropagation();
    openAndPrepareModelMenu(bottomModelMenu, rightModelMenu);
  });

  inspectorModelCard?.addEventListener('click', (e) => {
    e.stopPropagation();
    openAndPrepareModelMenu(rightModelMenu, bottomModelMenu);
  });

  document.getElementById('btn-refresh-models-inline')?.addEventListener('click', (e) => {
    e.stopPropagation();
    fetchAndSyncModels(state.ollamaUrl, state.ollamaApiKey);
  });

  // Collapsible Active Tools section
  const toolsHeader = document.getElementById('tools-toggle-header');
  const toolsBody = document.getElementById('tools-card-body');
  toolsHeader?.addEventListener('click', () => {
    toolsBody?.classList.toggle('hidden');
  });

  // Agent Mode restore & toggle
  const savedMode = localStorage.getItem('unjess_agent_mode') || 'Autonomous';
  applyAgentModeUI(savedMode);

  document.getElementById('agent-mode-selector-btn')?.addEventListener('click', () => {
    cycleAgentMode();
  });

  // Clear Context
  const btnClearContext = document.getElementById('btn-clear-context');
  const btnFeedClear = document.getElementById('btn-feed-clear-context');
  btnClearContext?.addEventListener('click', handleClearContext);
  btnFeedClear?.addEventListener('click', handleClearContext);

  // File Viewer Modal
  document.getElementById('viewer-modal-close-btn')?.addEventListener('click', closeFileViewer);
  document.getElementById('file-viewer-modal')?.addEventListener('click', (e) => {
    if (e.target.id === 'file-viewer-modal') closeFileViewer();
  });
  document.getElementById('viewer-modal-copy-btn')?.addEventListener('click', () => {
    const code = document.getElementById('viewer-modal-code-content').textContent;
    navigator.clipboard.writeText(code).then(() => {
      const text = document.getElementById('viewer-copy-text');
      text.textContent = 'Copied!';
      setTimeout(() => { text.textContent = 'Copy code'; }, 1500);
    });
  });
  document.getElementById('viewer-modal-edit-btn')?.addEventListener('click', () => {
    const filename = document.getElementById('viewer-modal-filename').textContent;
    closeFileViewer();
    switchNavTab('files');
    openFileInEditor(filename);
  });

  // Files Tab Editor Actions
  document.getElementById('files-filter-input')?.addEventListener('input', renderFilesTabTree);
  document.getElementById('btn-editor-save')?.addEventListener('click', saveCurrentEditorFile);
  document.getElementById('btn-editor-copy')?.addEventListener('click', () => {
    const content = document.getElementById('file-editor-textarea').value;
    navigator.clipboard.writeText(content).then(() => {
      const text = document.getElementById('editor-copy-text');
      text.textContent = 'Copied';
      setTimeout(() => { text.textContent = 'Copy'; }, 1500);
    });
  });
  document.getElementById('btn-editor-ask-agent')?.addEventListener('click', () => {
    if (!currentEditorPath) return;
    switchNavTab('chat');
    const input = document.getElementById('chat-input-textarea');
    input.value = `Please inspect \`${currentEditorPath}\` in the workspace and `;
    input.focus();
  });
  document.getElementById('btn-editor-delete')?.addEventListener('click', async () => {
    if (!currentEditorPath) return;
    if (!(await ceramicConfirm(`Delete ${currentEditorPath} from disk?`, { title: 'Delete File', confirmText: 'Delete File', danger: true }))) return;
    try {
      const resp = await fetch(`${API_BASE}/api/harness/file`, {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ workspace: state.activeWorkspace, path: currentEditorPath })
      });
      if (resp.ok) {
        currentEditorPath = null;
        document.getElementById('editor-filename').textContent = 'Select a file from disk';
        document.getElementById('file-editor-textarea').value = '';
        await refreshWorkspaceFiles();
      }
    } catch (e) {}
  });
  document.getElementById('btn-files-tab-add')?.addEventListener('click', async () => {
    const fname = await ceramicPrompt('Enter relative path for new file (e.g. src/new_module.py):', '', { title: 'Create New File', confirmText: 'Create File' });
    if (fname && fname.trim()) {
      const clean = fname.trim();
      currentEditorPath = clean;
      document.getElementById('editor-filename').textContent = clean;
      document.getElementById('file-editor-textarea').value = '';
      await saveCurrentEditorFile();
      openFileInEditor(clean);
    }
  });
  document.getElementById('btn-files-tab-refresh')?.addEventListener('click', refreshWorkspaceFiles);

  // Workflows & Subagents Modals
  document.getElementById('btn-new-workflow')?.addEventListener('click', () => openWorkflowModal(null));
  document.getElementById('btn-new-agent')?.addEventListener('click', () => openAgentModal(null));

  // Browser Controls
  document.getElementById('browser-go-btn')?.addEventListener('click', () => navigateBrowser());
  document.getElementById('browser-url-input')?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') navigateBrowser();
  });
  document.getElementById('browser-workspace-file-select')?.addEventListener('change', (e) => {
    if (e.target.value) navigateBrowser(e.target.value);
  });
  document.getElementById('sidebar-browser-url-input')?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') navigateSidebarBrowser();
  });
  document.getElementById('browser-refresh-btn')?.addEventListener('click', () => {
    if (state.browserEngineMode === 'native' && isNativeWebViewHost()) {
      sendNativeIpc({ type: 'browser_nav', action: 'reload', url: '' });
    } else {
      navigateBrowser(document.getElementById('browser-url-input')?.value, false);
    }
  });
  document.getElementById('browser-back-btn')?.addEventListener('click', () => {
    if (state.browserEngineMode === 'native' && isNativeWebViewHost()) {
      sendNativeIpc({ type: 'browser_nav', action: 'back', url: '' });
    } else if (state.browserHistoryIdx > 0) {
      state.browserHistoryIdx--;
      navigateBrowser(state.browserHistory[state.browserHistoryIdx], false);
    }
  });
  document.getElementById('browser-forward-btn')?.addEventListener('click', () => {
    if (state.browserEngineMode === 'native' && isNativeWebViewHost()) {
      sendNativeIpc({ type: 'browser_nav', action: 'forward', url: '' });
    } else if (state.browserHistoryIdx < state.browserHistory.length - 1) {
      state.browserHistoryIdx++;
      navigateBrowser(state.browserHistory[state.browserHistoryIdx], false);
    }
  });
  document.getElementById('browser-open-external-btn')?.addEventListener('click', () => {
    openCurrentBrowserExternal();
  });

  // Keep Native Child WebView2 bounds synchronized on resize, layout changes, and modal toggles
  if (typeof ResizeObserver !== 'undefined') {
    const ro = new ResizeObserver(() => syncNativeBrowserBounds());
    ['sidebar-browser-viewport', 'main-browser-viewport', 'right-inspector'].forEach(id => {
      const el = document.getElementById(id);
      if (el) ro.observe(el);
    });
  }
  window.addEventListener('resize', () => syncNativeBrowserBounds());
  if (typeof MutationObserver !== 'undefined') {
    const mo = new MutationObserver(() => syncNativeBrowserBounds());
    document.querySelectorAll('.fixed.inset-0, #inspector-model-menu, #model-menu, #exec-policy-popover, #composer-context-popover, #bg-tasks-popover').forEach(el => {
      if (el && el.id !== 'mobile-sidebar-backdrop') {
        mo.observe(el, { attributes: true, attributeFilter: ['class', 'style'] });
      }
    });
    if (document.body) {
      mo.observe(document.body, { childList: true });
    }
  }
  setBrowserEngineMode(state.browserEngineMode);

  // Settings: Test & Fetch Ollama Models button
  document.getElementById('btn-test-ollama')?.addEventListener('click', async () => {
    const url = document.getElementById('settings-ollama-url').value.trim() || 'http://localhost:11434';
    const key = document.getElementById('settings-ollama-key').value.trim();
    state.ollamaUrl = url;
    state.ollamaApiKey = key;
    const statusMsg = document.getElementById('settings-status-msg');
    if (statusMsg) statusMsg.textContent = `Fetching models from ${url}...`;
    const res = await fetchAndSyncModels(url, key);
    const ollamaModels = (state.models || []).filter(m => m.provider === 'Ollama' || m.provider === 'Ollama Cloud (Local)');
    if (statusMsg) {
      statusMsg.textContent = res.ollamaOnline
        ? `Loaded ${ollamaModels.length} Ollama models from ${url}`
        : `Could not reach Ollama at ${url} (${res.errMsg || 'check server or URL'})`;
    }
  });

  // Settings: Test & Fetch Ollama API Models button
  document.getElementById('btn-test-ollama-api')?.addEventListener('click', async () => {
    const apiUrl = (document.getElementById('settings-ollama-api-url')?.value || '').trim() || 'https://ollama.com';
    const key = (document.getElementById('settings-ollama-key')?.value || '').trim();
    state.ollamaApiKey = key;
    const statusMsg = document.getElementById('settings-status-msg');
    if (statusMsg) statusMsg.textContent = `Fetching Ollama API models from ${apiUrl}...`;
    const res = await fetchAndSyncModels('', key, '', '', apiUrl);
    const cloudModels = (state.models || []).filter(m => m.provider === 'Ollama API');
    if (statusMsg) {
      statusMsg.textContent = res.ollamaApiOnline
        ? `Connected to Ollama API (${cloudModels.length} live models from ${apiUrl})`
        : (key ? `Could not reach Ollama API at ${apiUrl} (check base URL or API key)` : 'Enter your Ollama API Key first under API Keys');
    }
  });

  // Settings: Test & Fetch llama.cpp Models button
  document.getElementById('btn-test-llamacpp')?.addEventListener('click', async () => {
    const url = (document.getElementById('settings-llamacpp-url')?.value || '').trim() || 'http://localhost:8080';
    const statusMsg = document.getElementById('settings-status-msg');
    if (statusMsg) statusMsg.textContent = `Fetching models from llama.cpp at ${url}...`;
    await fetchAndSyncModels('', '', url, '');
    const llamaModels = (state.models || []).filter(m => m.provider === 'llama.cpp');
    if (statusMsg) {
      statusMsg.textContent = llamaModels.length > 0
        ? `Discovered ${llamaModels.length} model(s) from llama.cpp at ${url}`
        : `No models returned from llama.cpp at ${url} (is llama-server running?)`;
    }
  });

  // Settings: Test & Fetch LM Studio Models button
  document.getElementById('btn-test-lmstudio')?.addEventListener('click', async () => {
    const url = (document.getElementById('settings-lmstudio-url')?.value || '').trim() || 'http://localhost:1234';
    const statusMsg = document.getElementById('settings-status-msg');
    if (statusMsg) statusMsg.textContent = `Fetching models from LM Studio at ${url}...`;
    await fetchAndSyncModels('', '', '', url);
    const lmModels = (state.models || []).filter(m => m.provider === 'LM Studio');
    if (statusMsg) {
      statusMsg.textContent = lmModels.length > 0
        ? `Discovered ${lmModels.length} model(s) from LM Studio at ${url}`
        : `No models returned from LM Studio at ${url} (is LM Studio running?)`;
    }
  });

  // Settings: Save Settings button
  document.getElementById('btn-save-settings')?.addEventListener('click', saveAllSettings);

  // Chat Session Title Rename buttons
  document.getElementById('feed-project-title')?.addEventListener('click', () => {
    if (state.activeConvId) renameConversation(state.activeConvId);
  });
  document.getElementById('btn-rename-feed-title')?.addEventListener('click', () => {
    if (state.activeConvId) renameConversation(state.activeConvId);
  });

  // Settings: Subtab navigation buttons
  ['models', 'keys', 'skills', 'mcp', 'behavior', 'display', 'updates'].forEach(tabId => {
    document.getElementById(`settings-subtab-btn-${tabId}`)?.addEventListener('click', () => switchSettingsSubTab(tabId));
  });

  // Settings: Updates & Changelog buttons & triggers
  document.getElementById('btn-check-updates')?.addEventListener('click', () => checkForUpdates(false));
  document.getElementById('btn-apply-update')?.addEventListener('click', applyUpdate);
  document.getElementById('btn-header-apply-update')?.addEventListener('click', applyUpdate);
  document.getElementById('btn-settings-subtab-updates')?.addEventListener('click', () => switchSettingsSubTab('updates'));
  document.querySelector('[data-settings-tab="updates"]')?.addEventListener('click', () => switchSettingsSubTab('updates'));

  // Auto-update toggle instant save
  document.getElementById('settings-auto-update')?.addEventListener('change', async (e) => {
    try {
      await fetch(`${API_BASE}/api/studio/settings`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          auto_update_enabled: e.target.checked,
          update_server_url: document.getElementById('settings-update-url')?.value?.trim() || 'https://unjess.si/releases/version.json'
        })
      });
      showToast(e.target.checked ? 'Automatic updates enabled' : 'Automatic updates disabled', 'info');
    } catch (err) {
      console.warn('Failed to save auto-update toggle:', err);
    }
  });

  // Header Version Badge click
  document.getElementById('btn-header-version')?.addEventListener('click', () => {
    switchNavTab('settings');
    switchSettingsSubTab('updates');
    checkForUpdates(false);
  });

  // Initial render of default changelog
  renderChangelog();

  // Startup background update check (after 2.5 seconds) & periodic 15-minute auto-polling
  setTimeout(() => {
    if (state.settings?.auto_update_enabled !== false) {
      checkForUpdates(true);
    }
  }, 2500);
  setInterval(() => {
    if (state.settings?.auto_update_enabled !== false) {
      checkForUpdates(true);
    }
  }, 15 * 60 * 1000);

  // Startup Ghost-Coder Sentinel Watchdog check (after 3 seconds)
  setTimeout(() => {
    pollWatchdogStatus(false);
  }, 3000);
  window.initApp = function() {
    syncPromptModifiersUI(true);
    setTimeout(() => pollWatchdogStatus(false), 3000);
  };

  // Settings: Skills Library buttons
  document.getElementById('btn-new-skill')?.addEventListener('click', () => openSkillModal(null));
  document.getElementById('btn-refresh-skills')?.addEventListener('click', loadSkillsList);
  document.getElementById('btn-install-github-skill')?.addEventListener('click', installGithubSkillFromInput);
  const skillInputEl = document.getElementById('skill-github-url-input') || document.getElementById('input-install-github-skill');
  skillInputEl?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') installGithubSkillFromInput();
  });
  document.getElementById('input-install-github-skill')?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') installGithubSkillFromInput();
  });

  // Settings: MCP Server buttons
  document.getElementById('btn-new-mcp')?.addEventListener('click', () => openMcpModal(null));
  document.getElementById('btn-refresh-mcp-tools')?.addEventListener('click', refreshMcpTools);

  // Modal backdrop click-to-close
  document.getElementById('delete-project-modal')?.addEventListener('click', (e) => {
    if (e.target.id === 'delete-project-modal') closeDeleteProjectModal();
  });
  document.getElementById('skill-modal')?.addEventListener('click', (e) => {
    if (e.target.id === 'skill-modal') closeSkillModal();
  });
  document.getElementById('mcp-modal')?.addEventListener('click', (e) => {
    if (e.target.id === 'mcp-modal') closeMcpModal();
  });

  // Global click to close popovers
  document.addEventListener('click', (e) => {
    if (!e.target.closest('#project-selector-btn') && !e.target.closest('#project-dropdown-menu')) {
      projMenu?.classList.add('hidden');
    }
    if (!e.target.closest('#model-pill-btn') && !e.target.closest('#model-menu')) {
      bottomModelMenu?.classList.add('hidden');
    }
    if (!e.target.closest('#inspector-model-card') && !e.target.closest('#inspector-model-menu')) {
      rightModelMenu?.classList.add('hidden');
    }
  });

  // Global keyboard shortcuts
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      closeDeleteProjectModal();
      closeFileViewer();
      closeWorkflowModal();
      closeAgentModal();
      closeSkillModal();
      closeMcpModal();
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      document.getElementById('header-terminal-btn')?.click();
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's' && state.activeTab === 'files') {
      e.preventDefault();
      saveCurrentEditorFile();
    }
  });

  // Auto-reconnect probe every 5 seconds to ping /api/health and recover from daemon restarts
  setInterval(checkBackendHealth, 5000);
});
