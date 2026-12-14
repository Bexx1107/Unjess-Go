// -------------------------------------------------------------------------
// 4b. SCHEDULES ENGINE (v2.3.0)
// -------------------------------------------------------------------------
async function loadSchedules() {
  try {
    const resp = await fetch(`${API_BASE}/api/schedules`);
    if (resp.ok) {
      const data = await resp.json();
      state.schedules = data.schedules || [];
      renderSchedules();
    }
  } catch (err) {
    console.warn('Failed to load schedules:', err);
  }
}

function renderSchedules() {
  const container = document.getElementById('schedules-list-container');
  const countBadge = document.getElementById('nav-schedules-count');
  if (countBadge) countBadge.textContent = String(state.schedules.length);
  if (!container) return;
  container.innerHTML = '';

  if (state.schedules.length === 0) {
    container.innerHTML = `
      <div class="p-8 text-center border border-dashed border-unjessBorder rounded-2xl bg-unjessCard/30 space-y-3">
        <div class="w-12 h-12 rounded-xl bg-zinc-900 border border-zinc-800 flex items-center justify-center mx-auto text-zinc-400">
          <i data-lucide="clock" class="w-6 h-6"></i>
        </div>
        <div>
          <h3 class="text-sm font-semibold text-white">No Scheduled Tasks Yet</h3>
          <p class="text-xs text-slate-400 max-w-sm mx-auto mt-1">Configure automated cron or interval tasks that run in the background via the unjessd resident daemon.</p>
        </div>
        <button onclick="openNewScheduleModal()" class="px-4 py-2 rounded-xl bg-zinc-100 hover:bg-white text-zinc-950 text-xs font-semibold transition">
          Create Your First Schedule
        </button>
      </div>
    `;
    lucide.createIcons();
    return;
  }

  state.schedules.forEach(sc => {
    const card = document.createElement('div');
    card.className = 'bg-unjessCard border border-unjessBorder rounded-xl p-4 space-y-3 hover:border-slate-600 transition';

    const isEnabled = sc.enabled !== false;
    const statusBadge = isEnabled
      ? `<span class="inline-flex items-center space-x-1 text-[10px] font-mono px-2 py-0.5 rounded-full bg-emerald-950/60 text-emerald-300 border border-emerald-800/60">● Active</span>`
      : `<span class="inline-flex items-center space-x-1 text-[10px] font-mono px-2 py-0.5 rounded-full bg-zinc-900/80 text-zinc-400 border border-zinc-700/80">○ Paused</span>`;

    let lastStatusBadge = '';
    if (sc.last_status === 'success') {
      lastStatusBadge = `<span class="text-[10px] font-mono px-1.5 py-0.2 rounded bg-emerald-950/60 text-emerald-300 border border-emerald-800/50">Success</span>`;
    } else if (sc.last_status === 'error') {
      lastStatusBadge = `<span class="text-[10px] font-mono px-1.5 py-0.2 rounded bg-red-950/60 text-red-300 border border-red-800/50">Error</span>`;
    }

    const nextRunStr = isEnabled && sc.next_run_at ? new Date(sc.next_run_at).toLocaleString() : 'Paused';
    const lastRunStr = sc.last_run_at ? new Date(sc.last_run_at).toLocaleString() : 'Never';

    let outputBlock = '';
    if (sc.last_output) {
      const outPreview = escapeHtml(sc.last_output);
      outputBlock = `
        <details class="text-[11px] font-mono bg-slate-950/70 border border-unjessBorder rounded-lg p-2.5 space-y-1">
          <summary class="text-slate-400 hover:text-slate-200 cursor-pointer select-none">Last Execution Output</summary>
          <pre class="mt-2 text-slate-300 whitespace-pre-wrap max-h-48 overflow-y-auto leading-relaxed">${outPreview}</pre>
        </details>
      `;
    }

    const modelBadge = sc.model
      ? `<span class="text-[10px] bg-zinc-800/90 text-sky-300 border border-sky-500/20 px-2 py-0.5 rounded font-mono">${escapeHtml(sc.model)}</span>`
      : '';
    const newChatBadge = sc.create_new_chat
      ? `<span class="text-[10px] bg-emerald-950/60 text-emerald-300 border border-emerald-500/20 px-2 py-0.5 rounded font-mono">New Chat</span>`
      : '';
    const openChatBtn = sc.last_conversation_id
      ? `<button onclick="openScheduledTaskChat('${escapeHtml(sc.last_conversation_id)}')" class="px-2.5 py-1.5 rounded-lg bg-sky-950/60 hover:bg-sky-900/70 text-sky-300 border border-sky-500/30 text-xs font-medium transition flex items-center space-x-1" title="Open the chat created by the last run">
          <i data-lucide="message-square" class="w-3.5 h-3.5"></i>
          <span>Open Chat</span>
        </button>`
      : '';

    card.innerHTML = `
      <div class="flex items-start justify-between gap-4">
        <div class="space-y-1 min-w-0">
          <div class="flex items-center space-x-2 flex-wrap gap-y-1">
            <i data-lucide="clock" class="w-4 h-4 text-unjessEmerald"></i>
            <h4 class="font-semibold text-white text-sm">${escapeHtml(sc.title || sc.prompt || 'Untitled Task')}</h4>
            <span class="text-[10px] bg-slate-800 text-yellow-300 border border-white/5 px-2 py-0.5 rounded font-mono">${escapeHtml(sc.cron_expression)}</span>
            <span class="text-[10px] bg-slate-800 text-unjessCyan border border-white/5 px-2 py-0.5 rounded font-mono">${escapeHtml(sc.action || 'prompt')}</span>
            ${modelBadge}
            ${newChatBadge}
            ${statusBadge}
          </div>
          <p class="text-xs text-slate-300 font-mono line-clamp-2">${escapeHtml(sc.prompt || '')}</p>
        </div>

        <div class="flex items-center space-x-2 flex-shrink-0">
          ${openChatBtn}
          <button onclick="toggleScheduleEnabled('${escapeHtml(sc.id)}')" class="px-2.5 py-1.5 rounded-lg border border-unjessBorder hover:bg-slate-800 text-slate-300 text-xs transition" title="Toggle active/paused">
            ${isEnabled ? 'Pause' : 'Resume'}
          </button>
          <button onclick="openEditScheduleModal('${escapeHtml(sc.id)}')" class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-xs font-medium transition flex items-center space-x-1">
            <i data-lucide="sliders" class="w-3.5 h-3.5"></i>
            <span>Edit</span>
          </button>
          <button onclick="runScheduleNow('${escapeHtml(sc.id)}')" class="px-3 py-1.5 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 text-xs font-semibold transition flex items-center space-x-1">
            <i data-lucide="play" class="w-3.5 h-3.5"></i>
            <span>Run Now</span>
          </button>
        </div>
      </div>

      <div class="flex items-center justify-between text-[11px] font-mono text-slate-400 pt-1 border-t border-white/5 flex-wrap gap-2">
        <div>Next Run: <strong class="text-slate-200">${nextRunStr}</strong></div>
        <div class="flex items-center space-x-1.5">
          <span>Last Run: <strong class="text-slate-200">${lastRunStr}</strong></span>
          ${lastStatusBadge}
        </div>
      </div>

      ${outputBlock}
    `;

    container.appendChild(card);
  });

  lucide.createIcons();
}

function populateScheduleModalSelects(selectedModel = '') {
  const wsList = document.getElementById('schedule-workspace-list');
  if (wsList) {
    wsList.innerHTML = '';
    (state.workspaces || []).forEach(w => {
      if (!w || !w.path || isQuickWorkspacePath(w.path, w.name)) return;
      const opt = document.createElement('option');
      opt.value = w.path;
      opt.label = w.name ? `${w.name} (${w.path})` : w.path;
      wsList.appendChild(opt);
    });
  }
  const modelSelect = document.getElementById('schedule-input-model');
  if (modelSelect) {
    modelSelect.innerHTML = `<option value="">Default (Active App Model${state.selectedModel ? ': ' + state.selectedModel : ''})</option>`;
    if (Array.isArray(state.models) && state.models.length > 0 && typeof appendGroupedModelOptgroups === 'function') {
      appendGroupedModelOptgroups(modelSelect, state.models, '');
    }
    if (selectedModel && !Array.from(modelSelect.options).some(o => o.value === selectedModel)) {
      const customOpt = document.createElement('option');
      customOpt.value = selectedModel;
      customOpt.textContent = selectedModel;
      modelSelect.appendChild(customOpt);
    }
    modelSelect.value = selectedModel || '';
  }
}

async function openScheduledTaskChat(convId) {
  if (!convId) return;
  if (!state.conversations.some(c => c.id === convId)) {
    try {
      const hResp = await fetch(`${API_BASE}/api/harness/state`);
      if (hResp.ok) {
        const hData = await hResp.json();
        const hs = hData.state || {};
        if (Array.isArray(hs.conversations)) state.conversations = hs.conversations;
        if (Array.isArray(hs.workspaces)) state.workspaces = hs.workspaces;
      }
    } catch (e) {}
  }
  if (state.conversations.some(c => c.id === convId)) {
    selectConversation(convId);
  } else {
    showToast('Chat session no longer exists.', 'info');
  }
}

function openNewScheduleModal() {
  populateScheduleModalSelects('');
  document.getElementById('schedule-input-id').value = '';
  document.getElementById('schedule-input-title').value = '';
  document.getElementById('schedule-input-cron').value = '0 22 * * *';
  document.getElementById('schedule-input-action').value = 'prompt';
  document.getElementById('schedule-input-workspace').value = state.activeWorkspace || '';
  document.getElementById('schedule-input-notify').value = 'on_error';
  document.getElementById('schedule-input-create-new-chat').checked = false;
  document.getElementById('schedule-input-prompt').value = '';
  document.getElementById('schedule-input-enabled').checked = true;

  document.getElementById('schedule-modal-header-title').textContent = 'Create New Scheduled Task';
  document.getElementById('schedule-modal-delete-btn').classList.add('hidden');
  document.getElementById('schedule-modal').classList.remove('hidden');
  lucide.createIcons({ root: document.getElementById('schedule-modal') });
}

function openEditScheduleModal(id) {
  const sc = state.schedules.find(s => s.id === id);
  if (!sc) return;

  populateScheduleModalSelects(sc.model || '');
  document.getElementById('schedule-input-id').value = sc.id;
  document.getElementById('schedule-input-title').value = sc.title || '';
  document.getElementById('schedule-input-cron').value = sc.cron_expression || '';
  document.getElementById('schedule-input-action').value = sc.action || 'prompt';
  document.getElementById('schedule-input-workspace').value = sc.workspace || '';
  document.getElementById('schedule-input-notify').value = sc.notify_on || 'on_error';
  document.getElementById('schedule-input-create-new-chat').checked = Boolean(sc.create_new_chat);
  document.getElementById('schedule-input-prompt').value = sc.prompt || '';
  document.getElementById('schedule-input-enabled').checked = sc.enabled !== false;

  document.getElementById('schedule-modal-header-title').textContent = 'Edit Scheduled Task';
  document.getElementById('schedule-modal-delete-btn').classList.remove('hidden');
  document.getElementById('schedule-modal').classList.remove('hidden');
  lucide.createIcons({ root: document.getElementById('schedule-modal') });
}

function closeScheduleModal() {
  document.getElementById('schedule-modal').classList.add('hidden');
}

function setScheduleTimingPreset(val) {
  document.getElementById('schedule-input-cron').value = val;
}

async function saveScheduleFromModal(runImmediately = false) {
  const id = document.getElementById('schedule-input-id').value.trim();
  const title = document.getElementById('schedule-input-title').value.trim();
  const cronExpr = document.getElementById('schedule-input-cron').value.trim();
  const action = document.getElementById('schedule-input-action').value;
  const workspace = document.getElementById('schedule-input-workspace').value.trim();
  const model = (document.getElementById('schedule-input-model')?.value || '').trim();
  const notify = document.getElementById('schedule-input-notify').value;
  const createNewChat = Boolean(document.getElementById('schedule-input-create-new-chat')?.checked);
  const prompt = document.getElementById('schedule-input-prompt').value.trim();
  const enabled = document.getElementById('schedule-input-enabled').checked;

  if (!cronExpr) {
    alert('Please specify a schedule timing expression (e.g. 0 22 * * * or every 2h).');
    return;
  }
  if (!prompt) {
    alert('Please enter an instruction prompt or shell command.');
    return;
  }

  const payload = {
    title: title || prompt,
    cron_expression: cronExpr,
    action,
    workspace,
    model,
    create_new_chat: createNewChat,
    notify_on: notify,
    prompt,
    enabled,
  };

  try {
    let resp;
    if (id) {
      resp = await fetch(`${API_BASE}/api/schedules/${encodeURIComponent(id)}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
    } else {
      resp = await fetch(`${API_BASE}/api/schedules`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
    }

    if (resp.ok) {
      const data = await resp.json();
      const savedId = id || data.schedule?.id;
      closeScheduleModal();
      await loadSchedules();

      if (runImmediately && savedId) {
        await runScheduleNow(savedId);
      }
    } else {
      const errData = await resp.json().catch(() => ({}));
      alert('Failed to save schedule: ' + (errData.error || resp.statusText));
    }
  } catch (err) {
    alert('Network error saving schedule: ' + err.message);
  }
}

async function toggleScheduleEnabled(id) {
  try {
    const resp = await fetch(`${API_BASE}/api/schedules/${encodeURIComponent(id)}/toggle`, { method: 'POST' });
    if (resp.ok) {
      await loadSchedules();
    }
  } catch (err) {
    console.error('Failed to toggle schedule:', err);
  }
}

async function runScheduleNow(id) {
  try {
    const resp = await fetch(`${API_BASE}/api/schedules/${encodeURIComponent(id)}/run`, { method: 'POST' });
    if (resp.ok) {
      const data = await resp.json().catch(() => ({}));
      await loadSchedules();
      if (data.schedule && data.schedule.last_conversation_id) {
        try {
          const hResp = await fetch(`${API_BASE}/api/harness/state`);
          if (hResp.ok) {
            const hData = await hResp.json();
            const hs = hData.state || {};
            if (Array.isArray(hs.conversations)) state.conversations = hs.conversations;
            if (Array.isArray(hs.workspaces)) state.workspaces = hs.workspaces;
            renderSidebarProjectsTree();
          }
        } catch (_) {}
      }
    }
  } catch (err) {
    console.error('Failed to run schedule:', err);
  }
}

async function deleteCurrentScheduleFromModal() {
  const id = document.getElementById('schedule-input-id').value.trim();
  if (!id) return;
  if (!(await ceramicConfirm('Are you sure you want to delete this scheduled task?', { title: 'Delete Schedule', confirmText: 'Delete', danger: true }))) return;

  try {
    const resp = await fetch(`${API_BASE}/api/schedules/${encodeURIComponent(id)}`, { method: 'DELETE' });
    if (resp.ok) {
      closeScheduleModal();
      await loadSchedules();
    }
  } catch (err) {
    alert('Failed to delete schedule: ' + err.message);
  }
}

