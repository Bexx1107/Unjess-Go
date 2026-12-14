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

async function openFileViewer(relPath) {
  if (!relPath) return;
  const cleanPath = relPath.replace(/^\/+/, '');
  document.getElementById('viewer-modal-filename').textContent = cleanPath;
  document.getElementById('viewer-modal-code-content').textContent = 'Loading file from disk...';
  document.getElementById('file-viewer-modal').classList.remove('hidden');

  try {
    const resp = await fetch(`${API_BASE}/api/harness/file?workspace=${encodeURIComponent(state.activeWorkspace)}&path=${encodeURIComponent(cleanPath)}`);
    if (resp.ok) {
      const data = await resp.json();
      state.fileContentsCache[cleanPath] = data.content;
      document.getElementById('viewer-modal-code-content').textContent = data.content;
    } else {
      document.getElementById('viewer-modal-code-content').textContent = state.fileContentsCache[cleanPath] || `File: ${cleanPath}`;
    }
  } catch (e) {
    document.getElementById('viewer-modal-code-content').textContent = state.fileContentsCache[cleanPath] || '';
  }
  lucide.createIcons();
}

function closeFileViewer() {
  document.getElementById('file-viewer-modal').classList.add('hidden');
}

