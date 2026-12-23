// -------------------------------------------------------------------------
// 6. REAL DISK FILES EXPLORER & EDITOR
// -------------------------------------------------------------------------
async function refreshWorkspaceFiles() {
  try {
    const resp = await fetch(`${API_BASE}/api/harness/files?workspace=${encodeURIComponent(state.activeWorkspace)}`);
    if (resp.ok) {
      const data = await resp.json();
      state.workspaceFiles = data.files || [];
      state.htmlFiles = data.html_files || [];
      const countBadge = document.getElementById('nav-files-count');
      if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
      if (data.git_info) {
        updateGitBadge(data.git_info);
      }
      if (state.activeTab === 'files') {
        renderFilesTabTree();
      }
      if (state.activeTab === 'browser') {
        populateBrowserHtmlDropdown();
      }
    }
  } catch (e) {}
}

function renderFilesTabTree() {
  const container = document.getElementById('files-tab-tree-container');
  const wsNameEl = document.getElementById('files-sidebar-ws-name');
  if (wsNameEl) wsNameEl.textContent = state.activeWorkspaceName || 'Workspace Files';
  if (!container) return;
  container.innerHTML = '';

  const filterText = (document.getElementById('files-filter-input')?.value || '').trim().toLowerCase();
  const filtered = state.workspaceFiles.filter(f => !filterText || f.path.toLowerCase().includes(filterText));

  if (filtered.length === 0) {
    container.innerHTML = `<div class="p-3 text-slate-500 text-xs">No matching files found.</div>`;
    return;
  }

  const frag = document.createDocumentFragment();
  filtered.forEach(fileObj => {
    const item = document.createElement('div');
    const isCurrent = currentEditorPath === fileObj.path;
    item.className = `flex items-center justify-between py-1.5 px-2 rounded cursor-pointer transition ${
      isCurrent ? 'bg-unjessCard text-white border border-unjessBorder' : 'text-slate-300 hover:bg-unjessCard/60 hover:text-white'
    }`;
    const kb = fileObj.size > 1024 ? `${(fileObj.size / 1024).toFixed(1)}KB` : `${fileObj.size}B`;
    item.innerHTML = `
      <div class="flex items-center space-x-2 truncate pr-2">
        <i data-lucide="file-code" class="w-3.5 h-3.5 ${isCurrent ? 'text-unjessEmerald' : 'text-slate-400'} flex-shrink-0"></i>
        <span class="truncate" title="${escapeHtml(fileObj.path)}">${escapeHtml(fileObj.path)}</span>
      </div>
      <span class="text-[9px] text-slate-500 font-mono flex-shrink-0">${kb}</span>
    `;
    item.addEventListener('click', () => openFileInEditor(fileObj.path));
    frag.appendChild(item);
  });
  container.appendChild(frag);
  lucide.createIcons({ root: container });
}

let currentEditorPath = null;
async function openFileInEditor(relPath) {
  if (!relPath) return;
  currentEditorPath = relPath;
  document.getElementById('editor-filename').textContent = relPath;
  const textarea = document.getElementById('file-editor-textarea');
  if (textarea) textarea.value = 'Loading from disk...';
  renderFilesTabTree();

  try {
    const resp = await fetch(`${API_BASE}/api/harness/file?workspace=${encodeURIComponent(state.activeWorkspace)}&path=${encodeURIComponent(relPath)}`);
    if (resp.ok) {
      const data = await resp.json();
      state.fileContentsCache[relPath] = data.content;
      if (textarea) textarea.value = data.content;
    } else {
      const err = await resp.json();
      if (textarea) textarea.value = err.error || 'Could not read file.';
    }
  } catch (e) {
    if (textarea) textarea.value = state.fileContentsCache[relPath] || '';
  }
}

async function saveCurrentEditorFile() {
  if (!currentEditorPath) return;
  const content = document.getElementById('file-editor-textarea').value;
  state.fileContentsCache[currentEditorPath] = content;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/file`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        workspace: state.activeWorkspace,
        path: currentEditorPath,
        content: content
      })
    });
    if (resp.ok) {
      const badge = document.getElementById('editor-status-badge');
      if (badge) {
        badge.classList.remove('hidden');
        setTimeout(() => badge.classList.add('hidden'), 1800);
      }
      refreshWorkspaceFiles();
    }
  } catch (e) {}
}

let _nativeFileActionSeq = 0;
const _pendingNativeFileActions = new Map();
let _activeInspectorFileInfo = null;
let _activeInspectorReqSeq = 0;
let _activeViewerPath = '';

const _DANGEROUS_EXTERNAL_EXTS = new Set([
  '.exe', '.bat', '.cmd', '.ps1', '.psm1', '.vbs', '.vbe', '.js', '.jse',
  '.wsf', '.wsh', '.hta', '.msi', '.msp', '.scr', '.lnk', '.reg', '.com',
  '.pif', '.sh', '.command', '.app', '.cpl', '.jar'
]);

function _hasDesktopFileIpc() {
  const hostOk = typeof isNativeWebViewHost === 'function'
    ? isNativeWebViewHost()
    : Boolean(window.ipc && typeof window.ipc.postMessage === 'function');
  return hostOk && Boolean(window.__UNJESS_IPC_TOKEN__);
}

function _setInspectorFileFeedback(message, isError = false, isSuccess = false) {
  const el = document.getElementById('inspector-files-action-feedback');
  if (!el) return;
  if (!message) {
    el.classList.add('hidden');
    el.textContent = '';
    return;
  }
  el.textContent = message;
  el.classList.remove('hidden', 'is-error', 'is-success');
  if (isError) el.classList.add('is-error');
  else if (isSuccess) el.classList.add('is-success');
}

function invokeNativeFileAction(type, targetPathOrUrl) {
  if (!_hasDesktopFileIpc()) {
    return { sent: false, reason: 'unavailable' };
  }
  const requestId = `fa_${Date.now().toString(36)}_${++_nativeFileActionSeq}`;
  const payload = {
    type,
    token: window.__UNJESS_IPC_TOKEN__,
    request_id: requestId
  };
  if (type === 'open_external_url') {
    payload.url = targetPathOrUrl;
  } else {
    payload.path = targetPathOrUrl;
  }
  _pendingNativeFileActions.set(requestId, { type, target: targetPathOrUrl, ts: Date.now() });
  setTimeout(() => { _pendingNativeFileActions.delete(requestId); }, 15000);

  try {
    if (typeof sendNativeIpc === 'function') {
      const ok = sendNativeIpc(payload);
      return { sent: ok, requestId };
    }
    window.ipc.postMessage(JSON.stringify(payload));
    return { sent: true, requestId };
  } catch (err) {
    _pendingNativeFileActions.delete(requestId);
    return { sent: false, reason: String(err && err.message || err) };
  }
}
window.invokeNativeFileAction = invokeNativeFileAction;

window.__onNativeFileActionResult = function(res) {
  if (!res || typeof res !== 'object') return;
  const reqId = res.request_id || '';
  if (reqId) _pendingNativeFileActions.delete(reqId);
  const action = res.action || '';
  if (res.ok) {
    const label = action === 'reveal_in_explorer'
      ? 'Revealed in File Explorer'
      : (action === 'open_external_url' ? 'Opened link in default browser' : 'Opened in default application');
    if (typeof showToast === 'function') showToast(label, 'success');
    _setInspectorFileFeedback(label, false, true);
  } else {
    const errText = String(res.error || 'Native file action blocked or failed.');
    const fullMsg = action === 'open_external'
      ? `Cannot open externally: ${errText}`
      : (action === 'reveal_in_explorer' ? `Reveal failed: ${errText}` : errText);
    if (typeof showToast === 'function') showToast(fullMsg, 'error');
    _setInspectorFileFeedback(fullMsg, true, false);
  }
};

function copyInspectedFilePath(path) {
  const text = String(path || '').trim();
  if (!text) return;
  if (typeof copyTextToClipboard === 'function') {
    copyTextToClipboard(text);
  } else if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).catch(() => {});
  }
  if (typeof showToast === 'function') showToast('Copied path to clipboard', 'success');
  _setInspectorFileFeedback('Path copied to clipboard.', false, true);
}
window.copyInspectedFilePath = copyInspectedFilePath;

function revealFileInExplorer(absPath) {
  const target = String(absPath || '').trim();
  if (!target) return;
  const res = invokeNativeFileAction('reveal_in_explorer', target);
  if (!res.sent) {
    if (typeof copyTextToClipboard === 'function') copyTextToClipboard(target);
    const msg = 'Reveal in Explorer requires Unjess Desktop. Full path copied instead.';
    if (typeof showToast === 'function') showToast(msg, 'info');
    _setInspectorFileFeedback(msg, false, false);
  }
}
window.revealFileInExplorer = revealFileInExplorer;

function openFileExternally(absPath) {
  const target = String(absPath || '').trim();
  if (!target) return;
  const res = invokeNativeFileAction('open_external', target);
  if (!res.sent) {
    const msg = 'Open Externally requires Unjess Desktop. Use Download or Copy Path in browser mode.';
    if (typeof showToast === 'function') showToast(msg, 'info');
    _setInspectorFileFeedback(msg, false, false);
  }
}
window.openFileExternally = openFileExternally;

function buildRawFileUrl(pathForRaw, download = false) {
  const ws = state.activeWorkspace || '';
  const base = `${API_BASE}/api/harness/raw?path=${encodeURIComponent(pathForRaw)}${ws ? `&workspace=${encodeURIComponent(ws)}` : ''}`;
  return download ? `${base}&download=1` : base;
}

function _getInspectorCategoryLabel(info) {
  if (info.is_dir) return 'FOLDER';
  if (info.is_video) return 'VIDEO';
  if (info.is_audio) return 'AUDIO';
  if (info.is_image) return 'IMAGE';
  if ((info.ext || '').toLowerCase() === '.pdf') return 'PDF';
  if (info.category === 'text') return 'TEXT / CODE';
  return (info.ext ? info.ext.replace(/^\./, '').toUpperCase() : 'FILE');
}

function _getInspectorCategoryIcon(info) {
  if (info.is_dir) return 'folder';
  if (info.is_video) return 'film';
  if (info.is_audio) return 'music';
  if (info.is_image) return 'image';
  if ((info.ext || '').toLowerCase() === '.pdf') return 'file-text';
  if (info.category === 'text') return 'file-code';
  return 'file';
}

function _buildExternalOrFallbackCardHtml(info, reasonText) {
  const ext = (info.ext || '').toLowerCase();
  const isDangerous = _DANGEROUS_EXTERNAL_EXTS.has(ext);
  const iconName = _getInspectorCategoryIcon(info);
  const sizeText = info.exists && !info.is_dir ? formatBytes(info.size || 0) : '';
  const metaParts = [info.ext || '', info.mime || '', sizeText].filter(Boolean).join(' · ');

  return `
    <div class="inspector-media-card" data-inspector-fallback-card="1">
      <div class="inspector-media-icon-wrap">
        <i data-lucide="${iconName}" class="w-6 h-6"></i>
      </div>
      <div class="space-y-1 max-w-full">
        <div class="text-xs font-semibold break-all" style="color:var(--fg);">${escapeHtml(info.name || info.path || 'File')}</div>
        ${metaParts ? `<div class="text-[10px] font-mono break-all" style="color:var(--fg-muted);">${escapeHtml(metaParts)}</div>` : ''}
      </div>
      <p class="text-[11px] leading-relaxed max-w-[290px]" style="color:var(--fg-secondary);">${escapeHtml(reasonText)}</p>
      <div class="inspector-file-actions justify-center pt-1">
        ${info.exists && !info.is_dir ? `
          <button type="button" data-file-action="open-external" class="inspector-file-action-btn ${isDangerous ? 'inspector-file-action-warn' : 'inspector-file-action-primary'}">
            <i data-lucide="external-link" class="w-3.5 h-3.5"></i>
            <span>${isDangerous ? 'Open Externally (Restricted)' : 'Open Externally'}</span>
          </button>
        ` : ''}
        <button type="button" data-file-action="reveal" class="inspector-file-action-btn">
          <i data-lucide="folder-open" class="w-3.5 h-3.5"></i>
          <span>Reveal in Explorer</span>
        </button>
        <button type="button" data-file-action="copy-path" class="inspector-file-action-btn">
          <i data-lucide="copy" class="w-3.5 h-3.5"></i>
          <span>Copy Path</span>
        </button>
      </div>
    </div>
  `;
}

function _bindInspectorFileActions(rootEl, info) {
  if (!rootEl || !info) return;
  const absPath = info.abs_path || info.path || '';
  rootEl.querySelectorAll('[data-file-action]').forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.preventDefault();
      const act = btn.getAttribute('data-file-action');
      if (act === 'copy-path') {
        copyInspectedFilePath(absPath);
      } else if (act === 'reveal') {
        revealFileInExplorer(absPath);
      } else if (act === 'open-external') {
        openFileExternally(absPath);
      } else if (act === 'expand-modal') {
        openFileViewer(info.rel_path || absPath, { info });
      } else if (act === 'edit-file' && info.in_workspace && info.rel_path) {
        switchNavTab('files');
        openFileInEditor(info.rel_path);
      }
    });
  });
}

function _renderSyntaxHighlightedCodeTable(content, ext, lineStart, lineEnd) {
  const MAX_PREVIEW_BYTES = 512 * 1024;
  let truncated = false;
  let text = String(content || '');
  if (text.length > MAX_PREVIEW_BYTES) {
    text = text.slice(0, MAX_PREVIEW_BYTES);
    truncated = true;
  }

  let highlightedLines = null;
  if (typeof hljs !== 'undefined' && text.length < 150000) {
    const langMap = {
      '.js': 'javascript', '.mjs': 'javascript', '.jsx': 'javascript',
      '.ts': 'typescript', '.tsx': 'typescript', '.go': 'go', '.rs': 'rust',
      '.py': 'python', '.json': 'json', '.html': 'xml', '.htm': 'xml',
      '.xml': 'xml', '.svg': 'xml', '.css': 'css', '.yaml': 'yaml',
      '.yml': 'yaml', '.md': 'markdown', '.sh': 'bash', '.ps1': 'powershell',
      '.toml': 'ini', '.sql': 'sql', '.c': 'c', '.cpp': 'cpp', '.h': 'c'
    };
    const lang = langMap[String(ext || '').toLowerCase()];
    try {
      const res = lang && hljs.getLanguage(lang)
        ? hljs.highlight(text, { language: lang, ignoreIllegals: true })
        : hljs.highlightAuto(text);
      if (res && res.value) {
        highlightedLines = res.value.replace(/\r\n/g, '\n').split('\n');
      }
    } catch (_) {}
  }

  const rawLines = text.replace(/\r\n/g, '\n').split('\n');
  const rows = [];
  const hiStart = Number(lineStart || 0);
  const hiEnd = Number(lineEnd || hiStart || 0);
  for (let i = 0; i < rawLines.length; i++) {
    const ln = i + 1;
    const isHl = hiStart > 0 && ln >= hiStart && ln <= hiEnd;
    const cellHtml = highlightedLines && highlightedLines[i] !== undefined ? highlightedLines[i] : escapeHtml(rawLines[i]);
    rows.push(`<tr class="${isHl ? 'inspector-code-line-hl' : ''}" data-line="${ln}"><td class="inspector-code-ln">${ln}</td><td class="inspector-code-text">${cellHtml || ' '}</td></tr>`);
  }

  const truncBanner = truncated
    ? `<div class="px-3 py-1.5 text-[10px] font-mono border-b" style="border-color:var(--divider);color:#f59e0b;">Preview truncated at 512 KB — click Download or Open Externally for the full file.</div>`
    : '';
  return `<div class="inspector-code-well">${truncBanner}<table class="inspector-code-table"><tbody>${rows.join('')}</tbody></table></div>`;
}

async function openFileInSidebar(rawPath, opts = {}) {
  const parsedInfo = (typeof classifyLocalFileReference === 'function')
    ? classifyLocalFileReference(String(rawPath || ''), { allowRelative: true })
    : null;
  const fallbackAnchor = (typeof parseLocalFileLineAnchor === 'function')
    ? parseLocalFileLineAnchor(String(rawPath || ''))
    : { path: String(rawPath || '').trim(), line: 0, lineEnd: 0 };

  const cleanPath = (parsedInfo && parsedInfo.path) || fallbackAnchor.path;
  const lineStart = Number(opts.line || (parsedInfo && parsedInfo.line) || fallbackAnchor.line || 0);
  const lineEnd = Number(opts.lineEnd || (parsedInfo && parsedInfo.lineEnd) || fallbackAnchor.lineEnd || lineStart || 0);
  if (!cleanPath) return;

  // If Subagent Split is covering the right inspector on desktop, display in #file-viewer-modal instead of hiding it.
  if (state.isSubagentSplitOpen && window.innerWidth >= 1024) {
    openFileViewer(cleanPath, { line: lineStart, lineEnd });
    return;
  }

  if (state.activeTab !== 'chat' && typeof switchNavTab === 'function') {
    switchNavTab('chat');
  }
  if (!state.rightInspectorOpen && typeof toggleRightInspector === 'function') {
    toggleRightInspector(true);
  }
  if (typeof toggleInspectorView === 'function') {
    toggleInspectorView('files');
  }

  const emptyEl = document.getElementById('inspector-files-empty');
  const contentEl = document.getElementById('inspector-files-content');
  if (!contentEl) {
    openFileViewer(cleanPath, { line: lineStart, lineEnd });
    return;
  }

  const reqSeq = ++_activeInspectorReqSeq;
  if (emptyEl) emptyEl.classList.add('hidden');
  contentEl.classList.remove('hidden');

  const guessName = cleanPath.split(/[/\\]/).filter(Boolean).pop() || cleanPath;
  if (parsedInfo && parsedInfo.isUnc) {
    contentEl.innerHTML = `
      <div class="inspector-file-body">
        <div class="inspector-media-card">
          <div class="inspector-media-icon-wrap"><i data-lucide="shield-alert" class="w-6 h-6" style="color:var(--danger-fg);"></i></div>
          <div class="text-xs font-semibold" style="color:var(--fg);">UNC Path Blocked</div>
          <p class="text-[11px] leading-relaxed" style="color:var(--fg-secondary);">Network share paths (${escapeHtml(cleanPath)}) cannot be opened by Unjess for security.</p>
          <button type="button" data-file-action="copy-path" class="inspector-file-action-btn"><i data-lucide="copy" class="w-3.5 h-3.5"></i><span>Copy Path</span></button>
        </div>
      </div>
    `;
    _bindInspectorFileActions(contentEl, { path: cleanPath, abs_path: cleanPath });
    if (window.lucide) lucide.createIcons({ root: contentEl });
    return;
  }

  contentEl.innerHTML = `
    <div class="inspector-file-header">
      <div class="flex items-center gap-2 min-w-0">
        <i data-lucide="loader-2" class="w-4 h-4 animate-spin flex-shrink-0" style="color:var(--fg-secondary);"></i>
        <span class="font-semibold text-xs truncate" style="color:var(--fg);">${escapeHtml(guessName)}</span>
      </div>
      <div class="inspector-file-path-well"><span class="truncate flex-1" title="${escapeHtml(cleanPath)}">${escapeHtml(cleanPath)}</span></div>
    </div>
    <div class="inspector-file-body">
      <div class="text-[11px] font-mono" style="color:var(--fg-muted);">Inspecting file metadata...</div>
    </div>
  `;
  if (window.lucide) lucide.createIcons({ root: contentEl });

  try {
    const wsParam = state.activeWorkspace ? `&workspace=${encodeURIComponent(state.activeWorkspace)}` : '';
    const infoResp = await fetch(`${API_BASE}/api/harness/file-info?path=${encodeURIComponent(cleanPath)}${wsParam}`);
    if (reqSeq !== _activeInspectorReqSeq) return;

    if (!infoResp.ok) {
      let errMsg = `Could not inspect file (HTTP ${infoResp.status}).`;
      try {
        const errJson = await infoResp.json();
        if (errJson && errJson.error) errMsg = errJson.error;
      } catch (_) {}
      contentEl.innerHTML = `
        <div class="inspector-file-header">
          <div class="flex items-center gap-2 min-w-0">
            <i data-lucide="shield-alert" class="w-4 h-4 flex-shrink-0" style="color:var(--danger-fg);"></i>
            <span class="font-semibold text-xs truncate" style="color:var(--fg);">${escapeHtml(guessName)}</span>
            <span class="inspector-file-badge inspector-file-badge-warn">Unavailable</span>
          </div>
          <div class="inspector-file-path-well"><span class="truncate flex-1" title="${escapeHtml(cleanPath)}">${escapeHtml(cleanPath)}</span></div>
        </div>
        <div class="inspector-file-body">
          <div class="inspector-media-card">
            <div class="inspector-media-icon-wrap"><i data-lucide="lock" class="w-5 h-5" style="color:var(--danger-fg);"></i></div>
            <p class="text-[11px] leading-relaxed" style="color:var(--fg-secondary);">${escapeHtml(errMsg)}</p>
            <div class="inspector-file-actions justify-center">
              <button type="button" data-file-action="copy-path" class="inspector-file-action-btn"><i data-lucide="copy" class="w-3.5 h-3.5"></i><span>Copy Path</span></button>
            </div>
          </div>
        </div>
      `;
      _bindInspectorFileActions(contentEl, { path: cleanPath, abs_path: cleanPath });
      if (window.lucide) lucide.createIcons({ root: contentEl });
      return;
    }

    const info = await infoResp.json();
    if (reqSeq !== _activeInspectorReqSeq) return;
    _activeInspectorFileInfo = info;

    const absPath = info.abs_path || info.path || cleanPath;
    const relPath = info.rel_path || cleanPath;
    const ext = String(info.ext || '').toLowerCase();
    const isDangerous = _DANGEROUS_EXTERNAL_EXTS.has(ext);
    const canStream = Boolean(info.in_workspace && info.exists && !info.is_dir);
    const rawUrl = canStream ? buildRawFileUrl(relPath, false) : '';
    const downloadUrl = canStream ? buildRawFileUrl(relPath, true) : '';
    const catLabel = _getInspectorCategoryLabel(info);
    const iconName = _getInspectorCategoryIcon(info);
    const isDesktop = _hasDesktopFileIpc();

    const headerHtml = `
      <div class="inspector-file-header">
        <div class="flex items-center justify-between gap-2 min-w-0">
          <div class="flex items-center gap-2 min-w-0">
            <i data-lucide="${iconName}" class="w-4 h-4 flex-shrink-0" style="color:var(--fg-secondary);"></i>
            <span class="font-semibold text-xs truncate" style="color:var(--fg);" title="${escapeHtml(info.name || guessName)}">${escapeHtml(info.name || guessName)}</span>
          </div>
          <div class="flex items-center gap-1 flex-shrink-0">
            <span class="inspector-file-badge">${escapeHtml(catLabel)}</span>
            ${!info.in_workspace ? '<span class="inspector-file-badge inspector-file-badge-external">External</span>' : ''}
            ${isDangerous ? '<span class="inspector-file-badge inspector-file-badge-warn">Exec</span>' : ''}
          </div>
        </div>
        <div class="flex items-center gap-2 text-[10px] font-mono" style="color:var(--fg-muted);">
          ${info.exists && !info.is_dir ? `<span>${escapeHtml(formatBytes(info.size || 0))}</span>` : `<span>${info.is_dir ? 'Directory' : 'Missing'}</span>`}
          ${info.mime ? `<span class="truncate">· ${escapeHtml(info.mime)}</span>` : ''}
          ${lineStart > 0 ? `<span class="text-sky-400">· L${lineStart}${lineEnd > lineStart ? `-L${lineEnd}` : ''}</span>` : ''}
        </div>
        <div class="inspector-file-path-well">
          <span class="truncate flex-1 select-text" title="${escapeHtml(absPath)}">${escapeHtml(absPath)}</span>
          <button type="button" data-file-action="copy-path" class="p-0.5 rounded hover:bg-white/10 transition flex-shrink-0 cursor-pointer" title="Copy full path" style="color:var(--fg-secondary);">
            <i data-lucide="copy" class="w-3 h-3"></i>
          </button>
        </div>
        <div class="inspector-file-actions">
          <button type="button" data-file-action="copy-path" class="inspector-file-action-btn" title="Copy full path">
            <i data-lucide="copy" class="w-3 h-3"></i>
            <span>Copy Path</span>
          </button>
          <button type="button" data-file-action="reveal" class="inspector-file-action-btn" title="${isDesktop ? 'Show in File Explorer' : 'Available in Unjess Desktop (copies path in browser mode)'}">
            <i data-lucide="folder-open" class="w-3 h-3"></i>
            <span>Reveal</span>
          </button>
          ${info.exists && !info.is_dir ? `
            <button type="button" data-file-action="open-external" class="inspector-file-action-btn ${isDangerous ? 'inspector-file-action-warn' : ''}" title="${isDesktop ? (isDangerous ? 'Blocked executable type — Rust IPC enforces denylist' : 'Open with default system app') : 'Available in Unjess Desktop'}">
              <i data-lucide="external-link" class="w-3 h-3"></i>
              <span>Open</span>
            </button>
          ` : ''}
          ${canStream ? `
            <a href="${escapeHtml(downloadUrl)}" download="${escapeHtml(info.name || '')}" class="inspector-file-action-btn" title="Download file">
              <i data-lucide="download" class="w-3 h-3"></i>
              <span>Download</span>
            </a>
          ` : ''}
          ${canStream && info.category === 'text' ? `
            <button type="button" data-file-action="edit-file" class="inspector-file-action-btn" title="Open in Files Editor">
              <i data-lucide="edit-3" class="w-3 h-3"></i>
              <span>Edit</span>
            </button>
            <button type="button" data-file-action="expand-modal" class="inspector-file-action-btn" title="Expand in modal">
              <i data-lucide="maximize-2" class="w-3 h-3"></i>
            </button>
          ` : ''}
        </div>
        <div id="inspector-files-action-feedback" class="inspector-file-feedback hidden"></div>
      </div>
    `;

    let bodyHtml = '';
    if (!info.exists) {
      bodyHtml = _buildExternalOrFallbackCardHtml(info, 'This file does not currently exist on disk. Verify the path or reveal its parent directory.');
    } else if (info.is_dir) {
      bodyHtml = _buildExternalOrFallbackCardHtml(info, 'This path is a directory. Use Reveal in Explorer to browse its contents on disk.');
    } else if (info.is_video && info.browser_playable && info.in_workspace) {
      bodyHtml = `
        <div id="inspector-video-wrap" class="space-y-2">
          <video id="inspector-video-player" controls preload="metadata" playsinline src="${escapeHtml(rawUrl)}" class="inspector-media-video"></video>
          <div class="text-[10px] font-mono text-center" style="color:var(--fg-muted);">Streaming with HTTP Range seeking · Click Open to launch in system player</div>
        </div>
      `;
    } else if (info.is_video) {
      let reason = '';
      if (!info.browser_playable) {
        reason = (ext === '.mov' || ext === '.prores')
          ? `ProRes 4444 / QuickTime ${ext} cannot decode natively inside WebView2 — open in your system media player.`
          : `${ext || 'This video format'} cannot play natively inside WebView2 — open in your system media player.`;
      } else {
        reason = 'This video is outside the active workspace (metadata-only preview for security). Open it externally or reveal it in Explorer.';
      }
      bodyHtml = _buildExternalOrFallbackCardHtml(info, reason);
    } else if (info.is_audio && info.in_workspace) {
      bodyHtml = `
        <div class="inspector-media-card">
          <div class="inspector-media-icon-wrap"><i data-lucide="music" class="w-6 h-6"></i></div>
          <div class="text-xs font-semibold break-all" style="color:var(--fg);">${escapeHtml(info.name || '')}</div>
          <audio id="inspector-audio-player" controls preload="metadata" src="${escapeHtml(rawUrl)}" class="w-full mt-1"></audio>
        </div>
      `;
    } else if (info.is_image && info.in_workspace) {
      bodyHtml = `
        <div class="space-y-2">
          <div class="inspector-media-image-wrap">
            <img id="inspector-image-preview" src="${escapeHtml(rawUrl)}" alt="${escapeHtml(info.name || '')}" class="inspector-media-image" />
          </div>
          <div id="inspector-image-dims" class="text-[10px] font-mono text-center" style="color:var(--fg-muted);"></div>
        </div>
      `;
    } else if (ext === '.pdf' && info.in_workspace) {
      bodyHtml = `<iframe src="${escapeHtml(rawUrl)}" class="inspector-pdf-frame" title="${escapeHtml(info.name || 'PDF Preview')}"></iframe>`;
    } else if (!info.in_workspace) {
      bodyHtml = _buildExternalOrFallbackCardHtml(
        info,
        'This file is outside the active workspace, so Unjess only displays metadata here. Open it externally or reveal it in Explorer.'
      );
    } else if (info.category === 'text') {
      bodyHtml = `<div id="inspector-text-loading" class="text-[11px] font-mono" style="color:var(--fg-muted);">Loading file contents...</div>`;
    } else {
      bodyHtml = _buildExternalOrFallbackCardHtml(
        info,
        `Binary or project file (${ext || info.mime || 'unknown format'}). Use Open Externally, Reveal in Explorer, or Download.`
      );
    }

    contentEl.innerHTML = `${headerHtml}<div class="inspector-file-body">${bodyHtml}</div>`;
    _bindInspectorFileActions(contentEl, info);

    // Video codec error fallback (e.g. HEVC/ProRes inside .mp4 container)
    const videoEl = document.getElementById('inspector-video-player');
    if (videoEl) {
      videoEl.addEventListener('error', () => {
        const wrap = document.getElementById('inspector-video-wrap');
        if (!wrap) return;
        wrap.innerHTML = _buildExternalOrFallbackCardHtml(
          info,
          `This video's codec could not be decoded by WebView2 (${ext || 'video'}). Open it in your system media player.`
        );
        _bindInspectorFileActions(wrap, info);
        if (window.lucide) lucide.createIcons({ root: wrap });
      }, { once: true });
    }

    const imgEl = document.getElementById('inspector-image-preview');
    if (imgEl) {
      imgEl.addEventListener('load', () => {
        const dimsEl = document.getElementById('inspector-image-dims');
        if (dimsEl && imgEl.naturalWidth) {
          dimsEl.textContent = `${imgEl.naturalWidth} × ${imgEl.naturalHeight} px`;
        }
      });
    }

    if (window.lucide) lucide.createIcons({ root: contentEl });

    // Load syntax-highlighted text contents if in-workspace text/code file
    if (info.in_workspace && info.exists && !info.is_dir && info.category === 'text') {
      try {
        const textResp = await fetch(`${API_BASE}/api/harness/file?workspace=${encodeURIComponent(state.activeWorkspace || '')}&path=${encodeURIComponent(relPath)}`);
        if (reqSeq !== _activeInspectorReqSeq) return;
        const bodyEl = contentEl.querySelector('.inspector-file-body');
        if (!bodyEl) return;
        if (textResp.ok) {
          const textData = await textResp.json();
          state.fileContentsCache[relPath] = textData.content || '';
          bodyEl.innerHTML = _renderSyntaxHighlightedCodeTable(textData.content || '', ext, lineStart, lineEnd);
          if (lineStart > 0) {
            const hlRow = bodyEl.querySelector(`tr[data-line="${lineStart}"]`);
            if (hlRow) hlRow.scrollIntoView({ behavior: 'smooth', block: 'center' });
          }
        } else {
          const errJson = await textResp.json().catch(() => ({}));
          bodyEl.innerHTML = _buildExternalOrFallbackCardHtml(info, errJson.error || 'Could not load text contents.');
          _bindInspectorFileActions(bodyEl, info);
          if (window.lucide) lucide.createIcons({ root: bodyEl });
        }
      } catch (e) {
        if (reqSeq !== _activeInspectorReqSeq) return;
        const bodyEl = contentEl.querySelector('.inspector-file-body');
        if (bodyEl) bodyEl.innerHTML = `<div class="text-[11px]" style="color:var(--danger-fg);">Failed reading file contents.</div>`;
      }
    }
  } catch (err) {
    if (reqSeq !== _activeInspectorReqSeq) return;
    contentEl.innerHTML = `
      <div class="inspector-file-body">
        <div class="inspector-media-card">
          <div class="text-xs font-semibold" style="color:var(--danger-fg);">Failed to inspect file</div>
          <p class="text-[11px]" style="color:var(--fg-secondary);">${escapeHtml(err && err.message || 'Network error')}</p>
          <button type="button" data-file-action="copy-path" class="inspector-file-action-btn"><i data-lucide="copy" class="w-3.5 h-3.5"></i><span>Copy Path</span></button>
        </div>
      </div>
    `;
    _bindInspectorFileActions(contentEl, { path: cleanPath, abs_path: cleanPath });
    if (window.lucide) lucide.createIcons({ root: contentEl });
  }
}
window.openFileInSidebar = openFileInSidebar;

async function openFileViewer(relPath, opts = {}) {
  if (!relPath) return;
  const parsed = (typeof classifyLocalFileReference === 'function')
    ? classifyLocalFileReference(String(relPath), { allowRelative: true })
    : null;
  const cleanPath = ((parsed && parsed.path) || String(relPath)).replace(/^\/+/, '');
  const rawCandidate = (parsed && parsed.path) || String(relPath);
  const displayPath = /^[a-zA-Z]:[\\/]/.test(rawCandidate) ? rawCandidate : cleanPath;
  _activeViewerPath = displayPath;

  const fnameEl = document.getElementById('viewer-modal-filename');
  const codeEl = document.getElementById('viewer-modal-code-content');
  const tagEl = document.getElementById('viewer-modal-tag');
  const editBtn = document.getElementById('viewer-modal-edit-btn');
  const modalEl = document.getElementById('file-viewer-modal');
  if (!modalEl || !codeEl || !fnameEl) return;

  fnameEl.textContent = displayPath;
  codeEl.className = 'leading-relaxed whitespace-pre font-mono';
  codeEl.textContent = 'Loading file from disk...';
  modalEl.classList.remove('hidden');

  try {
    let info = opts.info || null;
    if (!info) {
      const wsParam = state.activeWorkspace ? `&workspace=${encodeURIComponent(state.activeWorkspace)}` : '';
      const metaResp = await fetch(`${API_BASE}/api/harness/file-info?path=${encodeURIComponent(rawCandidate)}${wsParam}`);
      if (metaResp.ok) info = await metaResp.json();
    }

    if (info && !info.in_workspace) {
      if (tagEl) tagEl.textContent = 'external';
      if (editBtn) editBtn.classList.add('hidden');
      codeEl.textContent = `${info.name || displayPath}\nPath: ${info.abs_path || displayPath}\nSize: ${formatBytes(info.size || 0)}\nType: ${info.mime || info.category || 'file'}\n\nOutside active workspace (metadata-only). Open externally or reveal in Explorer from the Files inspector tab.`;
      if (window.lucide) lucide.createIcons();
      return;
    }
    if (info && info.category !== 'text') {
      if (tagEl) tagEl.textContent = info.category || 'binary';
      if (editBtn) editBtn.classList.add('hidden');
      codeEl.textContent = `${info.name || displayPath}\nPath: ${info.abs_path || displayPath}\nSize: ${formatBytes(info.size || 0)}\nType: ${info.mime || info.ext || 'binary'}\n\nUse the Files inspector tab to preview media, download, or open externally.`;
      if (window.lucide) lucide.createIcons();
      return;
    }

    if (tagEl) tagEl.textContent = 'workspace';
    if (editBtn) editBtn.classList.remove('hidden');
    const fetchPath = (info && info.rel_path) ? info.rel_path : cleanPath;
    const resp = await fetch(`${API_BASE}/api/harness/file?workspace=${encodeURIComponent(state.activeWorkspace)}&path=${encodeURIComponent(fetchPath)}`);
    if (resp.ok) {
      const data = await resp.json();
      state.fileContentsCache[fetchPath] = data.content;
      codeEl.textContent = data.content;
      if (typeof hljs !== 'undefined' && (data.content || '').length < 150000) {
        try { hljs.highlightElement(codeEl); } catch (_) {}
      }
    } else {
      const errJson = await resp.json().catch(() => ({}));
      codeEl.textContent = state.fileContentsCache[fetchPath] || errJson.error || `File: ${displayPath}`;
    }
  } catch (e) {
    codeEl.textContent = state.fileContentsCache[cleanPath] || '';
  }
  if (window.lucide) lucide.createIcons();
}

function closeFileViewer() {
  document.getElementById('file-viewer-modal')?.classList.add('hidden');
}

