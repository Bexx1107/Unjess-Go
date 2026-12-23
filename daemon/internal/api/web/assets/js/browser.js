// -------------------------------------------------------------------------
// 7. WORKING BROWSER PREVIEW ENGINE
// -------------------------------------------------------------------------
function populateBrowserHtmlDropdown() {
  const sel = document.getElementById('browser-workspace-file-select');
  if (!sel) return;
  sel.innerHTML = `<option value="">Preview workspace HTML (${state.htmlFiles.length})...</option>`;
  state.htmlFiles.forEach(hp => {
    const opt = document.createElement('option');
    opt.value = hp;
    opt.textContent = hp;
    sel.appendChild(opt);
  });
}

function isNativeWebViewHost() {
  return Boolean(window.ipc && typeof window.ipc.postMessage === 'function');
}

function sendNativeIpc(payload) {
  if (!isNativeWebViewHost()) return false;
  try {
    const msg = (payload && typeof payload === 'object') ? Object.assign({}, payload) : payload;
    const tok = window.__UNJESS_IPC_TOKEN__;
    if (msg && typeof msg === 'object' && tok && !msg.token) {
      msg.token = tok;
    }
    window.ipc.postMessage(JSON.stringify(msg));
    return true;
  } catch (e) {
    return false;
  }
}

window.__onNativeWindowState = function(st) {
  if (!st || typeof st !== 'object') return;
  const isMax = Boolean(st.maximized);
  const maxIcon = document.getElementById('icon-win-max');
  const restoreIcon = document.getElementById('icon-win-restore');
  const maxBtn = document.getElementById('btn-win-maximize');
  if (maxIcon) maxIcon.classList.toggle('hidden', isMax);
  if (restoreIcon) restoreIcon.classList.toggle('hidden', !isMax);
  if (maxBtn) {
    maxBtn.title = isMax ? 'Restore' : 'Maximize';
    maxBtn.setAttribute('aria-label', isMax ? 'Restore' : 'Maximize');
  }
};

(function initNativeWindowChrome() {
  if (!isNativeWebViewHost()) return;
  const ctrls = document.getElementById('native-window-controls');
  if (ctrls) {
    ctrls.classList.remove('hidden');
    ctrls.classList.add('flex');
  }
  const btnMin = document.getElementById('btn-win-minimize');
  const btnMax = document.getElementById('btn-win-maximize');
  const btnClose = document.getElementById('btn-win-close');
  if (btnMin) btnMin.addEventListener('click', () => sendNativeIpc({ type: 'window_control', action: 'minimize' }));
  if (btnMax) btnMax.addEventListener('click', () => sendNativeIpc({ type: 'window_control', action: 'toggle_maximize' }));
  if (btnClose) btnClose.addEventListener('click', () => sendNativeIpc({ type: 'window_control', action: 'close' }));

  const header = document.getElementById('app-top-header');
  if (header) {
    const isInteractiveTarget = (el) => {
      if (!el || !el.closest) return false;
      return Boolean(el.closest('button, a, input, select, textarea, [onclick], #native-window-controls, .no-drag'));
    };
    header.addEventListener('mousedown', (e) => {
      if (e.button !== 0 || e.detail !== 1) return;
      if (isInteractiveTarget(e.target)) return;
      sendNativeIpc({ type: 'window_control', action: 'drag' });
    });
    header.addEventListener('dblclick', (e) => {
      if (isInteractiveTarget(e.target)) return;
      sendNativeIpc({ type: 'window_control', action: 'toggle_maximize' });
    });
  }
  sendNativeIpc({ type: 'window_control', action: 'sync_state' });
})();

state.browserEngineMode = state.browserEngineMode || (isNativeWebViewHost() ? 'native' : 'proxy');
state.nativeBrowserUrl = state.nativeBrowserUrl || '';
state.nativeBrowserInitialized = false;

function hasBlockingOverlayOpen() {
  const overlayIds = [
    'unjess-ceramic-dialog-backdrop',
    'unjess-pin-unlock-overlay',
    'inspector-model-menu',
    'model-menu',
    'exec-policy-popover',
    'composer-context-popover',
    'bg-tasks-popover'
  ];
  for (const id of overlayIds) {
    const el = document.getElementById(id);
    if (el && !el.classList.contains('hidden')) {
      return true;
    }
  }
  // Automatically detect ANY visible full-screen modal backdrop (.fixed.inset-0)
  const overlays = document.querySelectorAll('.fixed.inset-0');
  for (const el of overlays) {
    if (!el || el.id === 'mobile-sidebar-backdrop' || el.id === 'toast-container') continue;
    if (el.classList.contains('hidden')) continue;
    const cs = window.getComputedStyle(el);
    if (cs && cs.display !== 'none' && cs.visibility !== 'hidden' && cs.opacity !== '0') {
      return true;
    }
  }
  return false;
}

let _lastBoundsSig = '';
function syncNativeBrowserBounds() {
  const statusText = document.getElementById('sidebar-browser-status-text');
  const fallbackIframe = document.getElementById('sidebar-browser-fallback-iframe');
  const placeholder = document.getElementById('sidebar-browser-placeholder');

  if (!isNativeWebViewHost()) {
    if (statusText) statusText.textContent = 'Web Companion Proxy Mode';
    const showFallback = state.activeTab === 'chat' && state.rightInspectorOpen && state.inspectorView === 'browser';
    if (fallbackIframe) fallbackIframe.classList.toggle('hidden', !showFallback);
    if (placeholder) placeholder.classList.add('hidden');
    return;
  }

  if (hasBlockingOverlayOpen()) {
    const sig = 'hidden';
    if (_lastBoundsSig !== sig) {
      _lastBoundsSig = sig;
      sendNativeIpc({ type: 'browser_bounds', visible: false, x: 0, y: 0, width: 0, height: 0 });
    }
    return;
  }

  let hostEl = null;
  if (state.activeTab === 'chat' && state.rightInspectorOpen && !state.isSubagentSplitOpen && state.inspectorView === 'browser') {
    hostEl = document.getElementById('sidebar-browser-viewport');
  } else if (state.activeTab === 'browser' && state.browserEngineMode === 'native') {
    hostEl = document.getElementById('main-browser-viewport');
  }

  if (!hostEl) {
    const sig = 'hidden';
    if (_lastBoundsSig !== sig) {
      _lastBoundsSig = sig;
      sendNativeIpc({ type: 'browser_bounds', visible: false, x: 0, y: 0, width: 0, height: 0 });
    }
    return;
  }

  const rect = hostEl.getBoundingClientRect();
  const visible = rect.width >= 24 && rect.height >= 24;
  const x = Math.round(rect.left);
  const y = Math.round(rect.top);
  const width = Math.round(rect.width);
  const height = Math.round(rect.height);
  const sig = `${visible}:${x},${y},${width},${height}`;
  if (_lastBoundsSig !== sig) {
    _lastBoundsSig = sig;
    sendNativeIpc({ type: 'browser_bounds', visible, x, y, width, height });
  }
}
window.syncNativeBrowserBounds = syncNativeBrowserBounds;

window.__onNativeBrowserState = function(ev) {
  if (!ev) return;
  if (ev.url && ev.url !== 'about:blank') {
    state.nativeBrowserUrl = ev.url;
    const sbInput = document.getElementById('sidebar-browser-url-input');
    const mainInput = document.getElementById('browser-url-input');
    if (sbInput && document.activeElement !== sbInput) sbInput.value = ev.url;
    if (mainInput && document.activeElement !== mainInput) mainInput.value = ev.url;
    const placeholder = document.getElementById('sidebar-browser-placeholder');
    if (placeholder) placeholder.classList.add('hidden');
  }
  const reloadIcon = document.getElementById('sidebar-browser-reload-icon');
  if (reloadIcon) {
    reloadIcon.classList.toggle('animate-spin', Boolean(ev.loading));
  }
  const statusText = document.getElementById('sidebar-browser-status-text');
  if (statusText) {
    if (ev.loading) {
      statusText.textContent = 'Loading page...';
    } else if (ev.title) {
      statusText.textContent = ev.title;
    } else {
      statusText.textContent = 'Native WebView2 • Persistent Logins';
    }
  }
};

let _agentBrowserDotTimer = null;
window.__onAgentBrowserActivity = function(ev) {
  const hdrDot = document.getElementById('header-browser-live-dot');
  const tabDot = document.getElementById('inspector-browser-agent-dot');
  if (hdrDot) hdrDot.classList.remove('hidden');
  if (tabDot) tabDot.classList.remove('hidden');
  if (_agentBrowserDotTimer) clearTimeout(_agentBrowserDotTimer);
  _agentBrowserDotTimer = setTimeout(() => {
    if (hdrDot) hdrDot.classList.add('hidden');
    if (tabDot) tabDot.classList.add('hidden');
  }, 6000);

  // Automatically reveal the Sidebar Browser beside Chat when the agent browses!
  if (state.activeTab === 'chat' && !state.isSubagentSplitOpen) {
    if (!state.rightInspectorOpen) {
      toggleRightInspector(true);
    }
    if (state.inspectorView !== 'browser') {
      toggleInspectorView('browser');
    } else {
      syncNativeBrowserBounds();
    }
  }
  if (ev && ev.url) {
    const sbInput = document.getElementById('sidebar-browser-url-input');
    if (sbInput && document.activeElement !== sbInput) sbInput.value = ev.url;
  }
};

function ensureInitialBrowserLoaded() {
  if (state.nativeBrowserInitialized) return;
  state.nativeBrowserInitialized = true;
  const defaultHtml = (state.htmlFiles || []).find(h => h.endsWith('index.html')) || '';
  const initialTarget = state.nativeBrowserUrl || defaultHtml || 'https://duckduckgo.com';
  navigateSidebarBrowser(initialTarget, true);
}

function navigateSidebarBrowser(targetInput, pushHistory = true) {
  const sbInput = document.getElementById('sidebar-browser-url-input');
  const mainInput = document.getElementById('browser-url-input');
  const raw = targetInput !== undefined ? targetInput : (sbInput?.value || mainInput?.value || '');
  const resolved = resolveBrowserInputTarget(raw, isNativeWebViewHost());
  if (resolved.kind === 'local_file') {
    if (typeof openFileInSidebar === 'function') {
      openFileInSidebar(resolved.path, { line: resolved.line, lineEnd: resolved.lineEnd });
    } else if (typeof openFileViewer === 'function') {
      openFileViewer(resolved.path, { line: resolved.line, lineEnd: resolved.lineEnd });
    }
    return;
  }
  if (sbInput) sbInput.value = resolved.display;
  if (mainInput) mainInput.value = resolved.display;
  state.nativeBrowserUrl = resolved.url;

  const placeholder = document.getElementById('sidebar-browser-placeholder');
  if (placeholder) placeholder.classList.add('hidden');

  if (isNativeWebViewHost()) {
    sendNativeIpc({ type: 'browser_nav', action: 'navigate', url: resolved.url });
    syncNativeBrowserBounds();
  } else {
    const fb = document.getElementById('sidebar-browser-fallback-iframe');
    if (fb) {
      fb.classList.remove('hidden');
      fb.src = resolved.kind === 'external'
        ? `${API_BASE}/api/harness/web-proxy?url=${encodeURIComponent(resolved.url)}`
        : resolved.url;
    }
  }

  if (pushHistory) {
    state.browserHistory = (state.browserHistory || []).slice(0, (state.browserHistoryIdx ?? -1) + 1);
    state.browserHistory.push(resolved.display);
    state.browserHistoryIdx = state.browserHistory.length - 1;
  }
}
window.navigateSidebarBrowser = navigateSidebarBrowser;

function sidebarBrowserBack() {
  if (isNativeWebViewHost()) {
    sendNativeIpc({ type: 'browser_nav', action: 'back', url: '' });
  } else if (state.browserHistoryIdx > 0) {
    state.browserHistoryIdx--;
    navigateSidebarBrowser(state.browserHistory[state.browserHistoryIdx], false);
  }
}
window.sidebarBrowserBack = sidebarBrowserBack;

function sidebarBrowserForward() {
  if (isNativeWebViewHost()) {
    sendNativeIpc({ type: 'browser_nav', action: 'forward', url: '' });
  } else if (state.browserHistory && state.browserHistoryIdx < state.browserHistory.length - 1) {
    state.browserHistoryIdx++;
    navigateSidebarBrowser(state.browserHistory[state.browserHistoryIdx], false);
  }
}
window.sidebarBrowserForward = sidebarBrowserForward;

function sidebarBrowserReload() {
  if (isNativeWebViewHost()) {
    sendNativeIpc({ type: 'browser_nav', action: 'reload', url: '' });
  } else {
    navigateSidebarBrowser(document.getElementById('sidebar-browser-url-input')?.value, false);
  }
}
window.sidebarBrowserReload = sidebarBrowserReload;

function popSidebarBrowserToTab() {
  if (isNativeWebViewHost()) {
    state.browserEngineMode = 'native';
  }
  switchNavTab('browser');
  setBrowserEngineMode(state.browserEngineMode);
}
window.popSidebarBrowserToTab = popSidebarBrowserToTab;

function openCurrentBrowserExternal() {
  const raw = state.nativeBrowserUrl || document.getElementById('sidebar-browser-url-input')?.value || document.getElementById('browser-url-input')?.value || '';
  if (!raw || raw === 'about:blank') return;
  const resolved = resolveBrowserInputTarget(raw, true);
  if (resolved.kind === 'local_file') {
    if (typeof openFileInSidebar === 'function') {
      openFileInSidebar(resolved.path, { line: resolved.line, lineEnd: resolved.lineEnd });
    }
    return;
  }
  if (!resolved.url || !/^https?:\/\//i.test(resolved.url)) {
    if (typeof showToast === 'function') showToast('Only http/https URLs can be opened externally.', 'error');
    return;
  }
  if (isNativeWebViewHost() && window.__UNJESS_IPC_TOKEN__) {
    sendNativeIpc({
      type: 'open_external_url',
      url: resolved.url,
      token: window.__UNJESS_IPC_TOKEN__,
      request_id: 'url_' + Date.now().toString(36)
    });
    return;
  }
  window.open(resolved.url, '_blank', 'noopener,noreferrer');
}
window.openCurrentBrowserExternal = openCurrentBrowserExternal;

function setBrowserEngineMode(mode) {
  if (mode === 'native' && !isNativeWebViewHost()) {
    mode = 'proxy';
  }
  state.browserEngineMode = (mode === 'cdp' || mode === 'native') ? mode : 'proxy';
  const nativeBtn = document.getElementById('browser-mode-native-btn');
  const proxyBtn = document.getElementById('browser-mode-proxy-btn');
  const cdpBtn = document.getElementById('browser-mode-cdp-btn');
  const nativeView = document.getElementById('main-browser-viewport');
  const iframe = document.getElementById('browser-preview-iframe');
  const cdpView = document.getElementById('browser-cdp-view');

  const activeBtnCls = 'px-2 py-0.5 rounded bg-zinc-100 text-zinc-950 font-semibold transition';
  const idleBtnCls = 'px-2 py-0.5 rounded text-zinc-400 hover:text-white transition';
  if (nativeBtn) {
    nativeBtn.classList.toggle('hidden', !isNativeWebViewHost());
    nativeBtn.className = (state.browserEngineMode === 'native' ? activeBtnCls : idleBtnCls) + (isNativeWebViewHost() ? '' : ' hidden');
  }
  if (proxyBtn) proxyBtn.className = state.browserEngineMode === 'proxy' ? activeBtnCls : idleBtnCls;
  if (cdpBtn) cdpBtn.className = state.browserEngineMode === 'cdp' ? activeBtnCls : idleBtnCls;

  if (nativeView) nativeView.classList.toggle('hidden', state.browserEngineMode !== 'native');
  if (iframe) iframe.classList.toggle('hidden', state.browserEngineMode !== 'proxy');
  if (cdpView) cdpView.classList.toggle('hidden', state.browserEngineMode !== 'cdp');

  syncNativeBrowserBounds();
  const currentInput = document.getElementById('browser-url-input')?.value?.trim();
  if (currentInput) {
    navigateBrowser(currentInput, false);
  }
}

async function runBrowserCdpAction(payload) {
  const loadingEl = document.getElementById('browser-cdp-loading');
  const loadingText = document.getElementById('browser-cdp-loading-text');
  if (loadingEl) loadingEl.classList.remove('hidden');
  if (loadingText) loadingText.textContent = `Running CDP ${payload.action || 'action'}...`;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/browser/action`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(Object.assign({ workspace: state.activeWorkspace }, payload))
    });
    const data = await resp.json();
    const res = data.result || {};
    const urlInput = document.getElementById('browser-url-input');
    if (res.url && urlInput) urlInput.value = res.url;

    const imgEl = document.getElementById('browser-cdp-screenshot');
    const emptyEl = document.getElementById('browser-cdp-empty');
    const visionUri = data.vision_data_uri || res.vision_data_uri || '';
    if (visionUri && imgEl) {
      imgEl.src = visionUri;
      imgEl.classList.remove('hidden');
      if (emptyEl) emptyEl.classList.add('hidden');
    }
    const listEl = document.getElementById('browser-cdp-elements-list');
    if (listEl) {
      const els = Array.isArray(res.elements) ? res.elements : [];
      if (els.length === 0) {
        listEl.innerHTML = '<div class="text-zinc-500 p-2">No interactive elements indexed on this view.</div>';
      } else {
        listEl.innerHTML = els.slice(0, 80).map(el => `
          <div class="flex items-center justify-between p-1.5 rounded bg-unjessCard hover:bg-zinc-800 border border-white/5 transition group">
            <button type="button" onclick="runBrowserCdpAction({action:'click', index:${el.index}})" class="flex-1 text-left truncate pr-2" title="Click [${el.index}] ${escapeHtml(el.text || el.href || el.tag)}">
              <span class="px-1 py-0.2 rounded bg-emerald-950 text-emerald-300 border border-emerald-500/30 text-[10px] mr-1">[${el.index}]</span>
              <span class="text-zinc-400">&lt;${escapeHtml(el.tag)}&gt;</span>
              <span class="text-zinc-200 ml-1">${escapeHtml(el.text || el.href || '')}</span>
            </button>
            <button type="button" onclick="document.getElementById('browser-cdp-index-input').value='${el.index}';document.getElementById('browser-cdp-text-input').focus();" class="opacity-0 group-hover:opacity-100 px-1.5 py-0.5 rounded bg-zinc-700 text-zinc-200 text-[9px]">Fill</button>
          </div>
        `).join('');
      }
    }
  } catch (err) {
    showToast('CDP Browser error: ' + (err.message || err), 'error');
  } finally {
    if (loadingEl) loadingEl.classList.add('hidden');
  }
}

function submitBrowserCdpType() {
  const idx = parseInt(document.getElementById('browser-cdp-index-input')?.value || '0', 10);
  const txt = document.getElementById('browser-cdp-text-input')?.value || '';
  if (!idx || idx < 1) {
    showToast('Select or enter an element [idx] first', 'info');
    return;
  }
  runBrowserCdpAction({ action: 'type', index: idx, text: txt, press_enter: true });
}

window.addEventListener('message', (e) => {
  if (e.data && e.data.type === 'unjess-browser-nav' && e.data.url) {
    const urlInput = document.getElementById('browser-url-input');
    if (urlInput) urlInput.value = e.data.url;
  }
});

function resolveBrowserInputTarget(rawInput, useRealSearchEngine = false) {
  let raw = (rawInput || '').trim();
  const wsFiles = Array.isArray(state.workspaceFiles) ? state.workspaceFiles : [];
  const htmlFiles = Array.isArray(state.htmlFiles) ? state.htmlFiles : [];

  if (!raw) {
    const localHtml = htmlFiles.find(h => h.toLowerCase().endsWith('index.html')) || htmlFiles[0] || '';
    if (localHtml) {
      return { kind: 'workspace', display: localHtml, url: `${API_BASE}/api/harness/raw?workspace=${encodeURIComponent(state.activeWorkspace)}&path=${encodeURIComponent(localHtml)}` };
    }
    const defaultWeb = useRealSearchEngine ? 'https://duckduckgo.com' : 'https://html.duckduckgo.com/html/';
    return { kind: 'external', display: defaultWeb, url: defaultWeb };
  }

  const cleanRel = raw.replace(/^workspace:\/\//, '').replace(/^\/+/, '');
  const isKnownWsFile = wsFiles.some(f => (f.path || f) === cleanRel) || htmlFiles.includes(cleanRel);
  const localInfo = (typeof classifyLocalFileReference === 'function')
    ? classifyLocalFileReference(raw, { allowRelative: false })
    : null;
  if (localInfo && localInfo.isLocal) {
    // Allow explicit workspace HTML previews in browser when relative/in-workspace
    if (!localInfo.isAbsOutside && /\.(html|htm)$/i.test(localInfo.path)) {
      return {
        kind: 'workspace',
        display: localInfo.path,
        url: `${API_BASE}/api/harness/raw?workspace=${encodeURIComponent(state.activeWorkspace)}&path=${encodeURIComponent(localInfo.path)}`
      };
    }
    return {
      kind: 'local_file',
      display: localInfo.path,
      path: localInfo.path,
      line: localInfo.line || 0,
      lineEnd: localInfo.lineEnd || 0,
      url: ''
    };
  }
  if (!/^https?:\/\//i.test(raw) && isKnownWsFile && !/\.(html|htm)$/i.test(cleanRel)) {
    return {
      kind: 'local_file',
      display: cleanRel,
      path: cleanRel,
      line: 0,
      lineEnd: 0,
      url: ''
    };
  }
  // Catch bare relative/non-HTML local files (e.g. intro.mov, src/app.go) instead of searching DuckDuckGo
  if (!/^https?:\/\//i.test(raw) && !raw.includes(' ') && /^[a-zA-Z0-9._/\\-]+\.(mov|mp4|m4v|webm|mkv|avi|wav|mp3|flac|ogg|png|jpe?g|gif|webp|pdf|go|rs|py|js|ts|tsx|jsx|json|yaml|yml|toml|md|txt|css|flotion|blend|psd|zip)$/i.test(raw)) {
    return {
      kind: 'local_file',
      display: cleanRel,
      path: cleanRel,
      line: 0,
      lineEnd: 0,
      url: ''
    };
  }
  const looksLikeLocalFile = !raw.startsWith('http://') && !raw.startsWith('https://') && (isKnownWsFile || /\.(html|htm)$/i.test(cleanRel));

  if (looksLikeLocalFile) {
    return {
      kind: 'workspace',
      display: cleanRel,
      url: `${API_BASE}/api/harness/raw?workspace=${encodeURIComponent(state.activeWorkspace)}&path=${encodeURIComponent(cleanRel)}`
    };
  }

  if (raw.startsWith('localhost:') || raw.startsWith('127.0.0.1:')) {
    const localUrl = 'http://' + raw;
    return { kind: 'localhost', display: localUrl, url: localUrl };
  }
  if (/^https?:\/\/(localhost|127\.0\.0\.1)(:\d+)?(\/.*)?$/i.test(raw)) {
    return { kind: 'localhost', display: raw, url: raw };
  }
  if (raw.startsWith('http://') || raw.startsWith('https://')) {
    return { kind: 'external', display: raw, url: raw };
  }
  if (!raw.includes(' ') && /^[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)+(\/.*)?$/.test(raw)) {
    const fullUrl = 'https://' + raw;
    return { kind: 'external', display: fullUrl, url: fullUrl };
  }

  const searchUrl = useRealSearchEngine
    ? `https://duckduckgo.com/?q=${encodeURIComponent(raw)}`
    : `https://html.duckduckgo.com/html/?q=${encodeURIComponent(raw)}`;
  return { kind: 'external', display: searchUrl, url: searchUrl };
}

function navigateBrowser(targetInput, pushHistory = true) {
  const iframe = document.getElementById('browser-preview-iframe');
  const urlInput = document.getElementById('browser-url-input');
  const sbInput = document.getElementById('sidebar-browser-url-input');
  if (!iframe) return;

  const useReal = state.browserEngineMode === 'native' && isNativeWebViewHost();
  const resolved = resolveBrowserInputTarget(targetInput !== undefined ? targetInput : urlInput?.value, useReal);
  if (resolved.kind === 'local_file') {
    if (typeof openFileInSidebar === 'function') {
      openFileInSidebar(resolved.path, { line: resolved.line, lineEnd: resolved.lineEnd });
    } else if (typeof openFileViewer === 'function') {
      openFileViewer(resolved.path, { line: resolved.line, lineEnd: resolved.lineEnd });
    }
    return;
  }
  if (urlInput) urlInput.value = resolved.display;
  if (sbInput) sbInput.value = resolved.display;

  if (state.browserEngineMode === 'native' && isNativeWebViewHost()) {
    state.nativeBrowserUrl = resolved.url;
    sendNativeIpc({ type: 'browser_nav', action: 'navigate', url: resolved.url });
    syncNativeBrowserBounds();
  } else if (state.browserEngineMode === 'cdp') {
    runBrowserCdpAction({ action: 'navigate', url: resolved.url, engine: 'cdp' });
  } else {
    iframe.removeAttribute('srcdoc');
    if (resolved.kind === 'external') {
      iframe.src = `${API_BASE}/api/harness/web-proxy?url=${encodeURIComponent(resolved.url)}`;
    } else {
      iframe.src = resolved.url;
    }
  }

  if (pushHistory) {
    state.browserHistory = state.browserHistory.slice(0, state.browserHistoryIdx + 1);
    state.browserHistory.push(resolved.display);
    state.browserHistoryIdx = state.browserHistory.length - 1;
  }
}

