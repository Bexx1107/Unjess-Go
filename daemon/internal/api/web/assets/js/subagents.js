// -------------------------------------------------------------------------
// 5. SUBAGENTS RENDER, LIVE LOGS, CRUD & TASK DISPATCH
// -------------------------------------------------------------------------
function renderAgents() {
  const container = document.getElementById('agents-grid-container');
  const countBadge = document.getElementById('nav-agents-count');
  if (countBadge) countBadge.textContent = String(state.agents.length);
  if (!container) return;
  container.innerHTML = '';

  state.agents.forEach(ag => {
    const card = document.createElement('div');
    card.className = 'bg-unjessCard border border-unjessBorder rounded-xl p-4 flex flex-col justify-between space-y-3 hover:border-slate-600 transition';

    const isRunning = ag.status === 'running';
    const statusBadge = isRunning
      ? `<span class="inline-flex items-center space-x-1 text-[10px] font-mono px-2 py-0.5 rounded-full bg-sky-950/50 text-sky-300 border border-sky-800/60 animate-pulse">● Running</span>`
      : `<span class="inline-flex items-center space-x-1 text-[10px] font-mono px-2 py-0.5 rounded-full bg-zinc-900/80 text-zinc-300 border border-zinc-700/80">● Ready</span>`;

    const toolsList = Array.isArray(ag.tools) ? ag.tools : [];
    const logsList = Array.isArray(ag.logs) ? ag.logs.slice(0, 4) : [];

    card.innerHTML = `
      <div class="space-y-3">
        <div class="flex items-start justify-between">
          <div class="flex items-center space-x-2.5">
            <div class="w-9 h-9 rounded-xl bg-zinc-900/80 border border-zinc-700/80 flex items-center justify-center text-zinc-200 flex-shrink-0">
              <i data-lucide="${escapeHtml(ag.icon || 'bot')}" class="w-4 h-4"></i>
            </div>
            <div>
              <h4 class="font-semibold text-white text-sm">${escapeHtml(ag.name)}</h4>
              <p class="text-[11px] text-slate-400">${escapeHtml(ag.role)}</p>
            </div>
          </div>
          ${statusBadge}
        </div>

        <!-- Current task & Model info -->
        <div class="flex items-center justify-between text-[11px] font-mono bg-unjessBg/70 px-2.5 py-1.5 rounded-lg border border-unjessBorder">
          <span class="text-slate-400 truncate pr-2">Status: <strong class="text-slate-200">${escapeHtml(ag.current_task || 'Idle')}</strong></span>
          <span class="text-unjessCyan flex-shrink-0">model: ${escapeHtml(ag.model || 'inherit')}</span>
        </div>

        <!-- Allowed tools -->
        <div class="flex items-center flex-wrap gap-1">
          ${toolsList.map(t => `<span class="px-1.5 py-0.5 rounded bg-slate-900 border border-white/5 font-mono text-[10px] text-slate-400">${escapeHtml(t)}</span>`).join('')}
        </div>

        <!-- Live Activity Log Box -->
        <div class="bg-[#09090b] border border-unjessBorder rounded-lg p-2.5 space-y-1 font-mono text-[10px] max-h-28 overflow-y-auto">
          <div class="text-slate-500 uppercase font-semibold tracking-wider text-[9px]">Recent Activity Log</div>
          ${logsList.length > 0
            ? logsList.map(l => `<div class="text-slate-300 truncate"><span class="text-slate-500">[${escapeHtml(l.time)}]</span> ${escapeHtml(l.event)}</div>`).join('')
            : `<div class="text-slate-500">No tasks executed yet.</div>`}
        </div>
      </div>

      <!-- Quick Task Dispatch Input & Buttons -->
      <div class="pt-3 border-t border-unjessBorder space-y-2">
        <div class="flex space-x-1.5">
          <input type="text" placeholder="Assign task to ${escapeHtml(ag.name)}..." class="ag-quick-task-input flex-1 bg-slate-900 border border-unjessBorder rounded-lg px-2.5 py-1 text-xs text-white focus:outline-none focus:border-slate-500 select-text">
          <button class="btn-dispatch-ag px-3 py-1 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 text-xs font-semibold transition flex items-center space-x-1 flex-shrink-0">
            <i data-lucide="send" class="w-3 h-3"></i>
            <span>Dispatch</span>
          </button>
        </div>
        <div class="flex items-center justify-between text-[11px]">
          <button class="btn-configure-ag text-slate-400 hover:text-white flex items-center space-x-1 transition">
            <i data-lucide="settings-2" class="w-3 h-3"></i>
            <span>Inspect Prompt, Tools & Full Logs</span>
          </button>
        </div>
      </div>
    `;

    const taskInput = card.querySelector('.ag-quick-task-input');
    const dispatchBtn = card.querySelector('.btn-dispatch-ag');

    function handleDispatch() {
      const taskText = taskInput.value.trim();
      if (!taskText) {
        taskInput.focus();
        return;
      }
      taskInput.value = '';
      dispatchSubagentTask(ag, taskText);
    }

    dispatchBtn?.addEventListener('click', handleDispatch);
    taskInput?.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') handleDispatch();
    });
    card.querySelector('.btn-configure-ag')?.addEventListener('click', () => openAgentModal(ag));

    container.appendChild(card);
  });

  lucide.createIcons();
}

function openAgentModal(ag = null) {
  document.getElementById('ag-modal-header-title').textContent = ag ? `Subagent: ${ag.name}` : 'Create New Subagent';
  document.getElementById('ag-input-id').value = ag ? ag.id : '';
  document.getElementById('ag-input-name').value = ag ? ag.name : '';
  document.getElementById('ag-input-model').value = ag ? (ag.model || 'inherit') : 'inherit';
  document.getElementById('ag-input-role').value = ag ? (ag.role || '') : '';
  document.getElementById('ag-input-tools').value = ag && Array.isArray(ag.tools) ? ag.tools.join(', ') : 'read_file, write_file, edit_file, list_dir, find_by_name, grep_search, run_command';
  document.getElementById('ag-input-prompt').value = ag ? (ag.system_prompt || '') : '';

  const logsBox = document.getElementById('ag-modal-logs-box');
  if (logsBox) {
    const logs = ag && Array.isArray(ag.logs) ? ag.logs : [];
    logsBox.innerHTML = logs.length
      ? logs.map(l => `<div><span class="text-slate-500">[${escapeHtml(l.time)}]</span> ${escapeHtml(l.event)}</div>`).join('')
      : '<div class="text-slate-500">No execution logs yet.</div>';
  }

  const delBtn = document.getElementById('ag-modal-delete-btn');
  if (delBtn) delBtn.style.visibility = ag ? 'visible' : 'hidden';

  document.getElementById('agent-modal').classList.remove('hidden');
  lucide.createIcons();
}

function closeAgentModal() {
  document.getElementById('agent-modal').classList.add('hidden');
}

async function saveAgentFromModal() {
  const id = document.getElementById('ag-input-id').value.trim();
  const name = document.getElementById('ag-input-name').value.trim();
  const model = document.getElementById('ag-input-model').value.trim() || 'inherit';
  const role = document.getElementById('ag-input-role').value.trim();
  const tools = document.getElementById('ag-input-tools').value.split(',').map(s => s.trim()).filter(Boolean);
  const system_prompt = document.getElementById('ag-input-prompt').value.trim();

  if (!name || !system_prompt) {
    alert('Please provide a Subagent Name and System Prompt.');
    return;
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/agents`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, name, model, role, tools, system_prompt })
    });
    if (resp.ok) {
      const data = await resp.json();
      state.agents = data.agents || state.agents;
      renderAgents();
    }
  } catch (e) {}

  closeAgentModal();
}

async function deleteCurrentAgent() {
  const id = document.getElementById('ag-input-id').value.trim();
  if (!id) return;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/agents/${id}`, { method: 'DELETE' });
    if (resp.ok) {
      const data = await resp.json();
      state.agents = data.agents || [];
      renderAgents();
    }
  } catch (e) {}
  closeAgentModal();
}

async function dispatchSubagentTask(ag, taskPrompt) {
  ag.status = 'running';
  ag.current_task = taskPrompt;
  renderAgents();

  // Launch asynchronously via background subagent spawn API
  try {
    await fetch(`${API_BASE}/api/harness/subagents/spawn`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        conv_id: state.activeConvId,
        workspace: state.activeWorkspace,
        subagents: [{
          role: ag.name || ag.role || 'Subagent',
          prompt: taskPrompt,
          model: ag.model || state.selectedModel || 'inherit'
        }]
      })
    });
  } catch (e) {}

  // Switch to chat & open Antigravity Split Panel immediately
  switchNavTab('chat');
  openSubagentPanel();
  refreshSubagents();
}

// -------------------------------------------------------------------------
// 5b. ANTIGRAVITY SPLIT-SCREEN SUBAGENT INSPECTOR & LIVE ACTIVITY ENGINE
// -------------------------------------------------------------------------
let _subagentAutoOpened = false;

function getActiveConvSubagents() {
  const activeId = state.activeConvId;
  if (!activeId) return [];
  const allRuns = Array.isArray(state.subagentRuns) ? state.subagentRuns : [];
  const convRuns = allRuns.filter(s => s && s.conv_id === activeId);
  // Also include any subagents stored directly on turns of the active conversation if not already in convRuns
  const seenIds = new Set(convRuns.map(s => s.id));
  const conv = getActiveConversation();
  if (conv && Array.isArray(conv.turns)) {
    conv.turns.forEach(t => {
      if (Array.isArray(t.subagents)) {
        t.subagents.forEach(s => {
          if (s && s.id && !seenIds.has(s.id)) {
            s.conv_id = activeId;
            seenIds.add(s.id);
            convRuns.push(s);
          }
        });
      }
    });
  }
  return convRuns;
}

function openSubagentPanel(subagentId = null) {
  state.isSubagentSplitOpen = true;

  const runs = getActiveConvSubagents();
  if (subagentId) {
    state.activeSubagentId = subagentId;
  } else if (!state.activeSubagentId && runs.length > 0) {
    const runningSub = runs.find(s => s.status === 'running');
    state.activeSubagentId = runningSub ? runningSub.id : runs[0].id;
  }

  if (state.activeTab !== 'chat') {
    switchNavTab('chat');
  }

  syncResponsiveSidebars();

  renderSubagentRail();
  renderSubagentTranscript(true);
  updateRunningSubagentsBar();
  lucide.createIcons();
}

function closeSubagentPanel() {
  state.isSubagentSplitOpen = false;
  state.isSubagentFullView = false;

  const fullIcon = document.getElementById('subagent-full-view-icon');
  const fullText = document.getElementById('subagent-full-view-text');
  if (fullIcon) fullIcon.setAttribute('data-lucide', 'maximize-2');
  if (fullText) fullText.textContent = 'Full View';

  syncResponsiveSidebars();
  lucide.createIcons();
}

function toggleSubagentSplitPanel() {
  if (state.isSubagentSplitOpen) {
    closeSubagentPanel();
  } else {
    openSubagentPanel();
  }
}

function toggleSubagentFullView() {
  state.isSubagentFullView = !state.isSubagentFullView;

  const fullIcon = document.getElementById('subagent-full-view-icon');
  const fullText = document.getElementById('subagent-full-view-text');

  if (state.isSubagentFullView) {
    if (fullText) fullText.textContent = 'Split View';
    if (fullIcon) fullIcon.setAttribute('data-lucide', 'minimize-2');
  } else {
    if (fullText) fullText.textContent = 'Full View';
    if (fullIcon) fullIcon.setAttribute('data-lucide', 'maximize-2');
  }

  syncResponsiveSidebars();
  lucide.createIcons();
}

function selectSubagent(subagentId) {
  state.activeSubagentId = subagentId;
  renderSubagentRail();
  renderSubagentTranscript(true);
}

let _lastSubagentRailSig = '';
function renderSubagentRail() {
  const railContainer = document.getElementById('subagent-rail-items');
  if (!railContainer) return;

  const runs = getActiveConvSubagents();
  const railSig = `${state.activeSubagentId}:${runs.map(s => `${s.id}:${s.status}:${s.role || s.name || ''}:${s.elapsed_s || 0}`).join('|')}`;
  if (railSig === _lastSubagentRailSig) {
    return;
  }
  _lastSubagentRailSig = railSig;

  if (runs.length === 0) {
    railContainer.innerHTML = `
      <div class="p-3 text-[11px] text-zinc-500 font-mono text-center">
        No active subagents.
      </div>
    `;
    return;
  }

  railContainer.innerHTML = runs.map(sub => {
    const isActive = sub.id === state.activeSubagentId;
    const isRunning = sub.status === 'running';
    const isCompleted = sub.status === 'completed';

    let statusIcon = '';
    if (isRunning) {
      statusIcon = `<i data-lucide="loader-2" class="w-3.5 h-3.5 text-sky-400 animate-spin flex-shrink-0"></i>`;
    } else if (isCompleted) {
      statusIcon = `<span class="w-3.5 h-3.5 rounded-full bg-zinc-800 border border-zinc-600 flex items-center justify-center text-zinc-200 text-[9px] flex-shrink-0 font-bold"><i data-lucide="check" class="w-2.5 h-2.5 text-emerald-400 inline"></i></span>`;
    } else {
      statusIcon = `<span class="w-3.5 h-3.5 rounded-full bg-red-950 border border-red-700 flex items-center justify-center text-red-400 text-[9px] flex-shrink-0 font-bold">!</span>`;
    }

    const pillClasses = isActive
      ? 'bg-zinc-800/90 text-white border border-white/10 shadow-sm'
      : 'text-zinc-400 hover:text-white hover:bg-zinc-900/60 border border-transparent';

    const roleTitle = sub.role || sub.name || sub.id;

    return `
      <div onclick="selectSubagent('${escapeHtml(sub.id)}')" class="flex items-center space-x-2 px-2.5 py-1.5 rounded-lg cursor-pointer transition select-none ${pillClasses} group" title="${escapeHtml(roleTitle)}">
        ${statusIcon}
        <span class="truncate text-xs font-medium">${escapeHtml(roleTitle)}</span>
      </div>
    `;
  }).join('');

  const splitPanel = document.getElementById('subagent-split-panel');
  if (splitPanel && window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons({ root: splitPanel });
  }
}

function buildStepsFromRun(sub) {
  if (!sub) return [];
  const steps = [];

  if (sub.prompt || sub.input) {
    steps.push({
      id: 'step_parent_msg',
      type: 'parent_message',
      title: 'Message from Parent Agent',
      content: sub.prompt || sub.input,
      status: 'completed',
      timestamp: sub.started_at ? new Date(sub.started_at * 1000).toLocaleTimeString() : ''
    });
  }

  if (sub.thinking) {
    steps.push({
      id: 'step_thinking',
      type: 'thinking',
      title: `Thought for ${Math.round(sub.elapsed_s || 12)}s`,
      content: sub.thinking,
      duration_s: Math.round(sub.elapsed_s || 12),
      status: 'completed'
    });
  }

  if (Array.isArray(sub.tool_calls)) {
    sub.tool_calls.forEach((tc, idx) => {
      let title = tc.name ? `${tc.name} ${tc.arguments && tc.arguments.path ? tc.arguments.path : ''}` : `Tool Call ${idx + 1}`;
      if (tc.name === 'browser_use') {
        let args = tc.arguments || {};
        if (typeof args === 'string') {
          try { args = JSON.parse(args); } catch (e) { args = {}; }
        }
        const action = args.action || 'navigate';
        const target = args.url || (args.index !== undefined && args.index !== null && args.index !== '' ? `[${args.index}]` : (args.text ? `"${args.text}"` : ''));
        title = `browser_use • ${action}${target ? ' ' + target : ''}`.trim();
      }
      steps.push({
        id: `step_tc_${idx}`,
        type: 'tool_call',
        title: title,
        tool_name: tc.name,
        arguments: tc.arguments,
        result: tc.result || tc.output,
        status: tc.status || 'completed'
      });
    });
  }

  if (Array.isArray(sub.diffs)) {
    sub.diffs.forEach((d, idx) => {
      steps.push({
        id: `step_diff_${idx}`,
        type: 'edit',
        title: `Edited ${d.path || 'file'}`,
        file_path: d.path,
        additions: d.additions || 0,
        deletions: d.deletions || 0,
        diff: d.diff,
        status: 'completed'
      });
    });
  } else if (Array.isArray(sub.files_touched)) {
    sub.files_touched.forEach((f, idx) => {
      const filePath = typeof f === 'string' ? f : (f.path || '');
      steps.push({
        id: `step_file_${idx}`,
        type: 'edit',
        title: `Edited ${filePath}`,
        file_path: filePath,
        additions: f.additions || 0,
        deletions: f.deletions || 0,
        diff: f.diff || '',
        status: 'completed'
      });
    });
  }

  if (sub.result || sub.text) {
    steps.push({
      id: 'step_reply',
      type: 'reply',
      title: 'Subagent Reply',
      content: sub.result || sub.text,
      status: 'completed'
    });
  }

  return steps;
}

let _lastSubagentTranscriptSig = '';
function renderSubagentTranscript(forceScroll = false) {
  const feed = document.getElementById('subagent-transcript-feed');
  if (!feed) return;

  const runs = getActiveConvSubagents();
  let activeSub = runs.find(s => s.id === state.activeSubagentId);
  if (!activeSub && runs.length > 0) {
    activeSub = runs[0];
    state.activeSubagentId = activeSub.id;
  }

  const roleEl = document.getElementById('subagent-active-role');
  const statusEl = document.getElementById('subagent-active-status');
  const modelEl = document.getElementById('subagent-active-model');
  const typeEl = document.getElementById('subagent-type-badge');
  const stopBtn = document.getElementById('btn-subagent-stop');

  if (!activeSub) {
    if (_lastSubagentTranscriptSig === 'none' && !forceScroll) return;
    _lastSubagentTranscriptSig = 'none';

    if (roleEl) roleEl.textContent = 'No Subagent Selected';
    if (statusEl) {
      statusEl.className = 'px-2 py-0.5 rounded-full text-[10px] font-mono bg-zinc-800 text-zinc-400 border border-white/5';
      statusEl.textContent = 'idle';
    }
    if (modelEl) modelEl.textContent = 'inherit';
    if (stopBtn) stopBtn.classList.add('hidden');

    feed.innerHTML = `
      <div class="my-12 text-center text-zinc-500 font-mono text-xs space-y-2">
        <i data-lucide="cpu" class="w-8 h-8 text-zinc-600 mx-auto"></i>
        <div>No subagents running or selected.</div>
        <p class="text-[11px] text-zinc-600">Click "+ Spawn New" below to dispatch a background subagent.</p>
      </div>
    `;
    const splitPanel = document.getElementById('subagent-split-panel');
    if (splitPanel && window.lucide && typeof lucide.createIcons === 'function') {
      lucide.createIcons({ root: splitPanel });
    }
    return;
  }

  const steps = Array.isArray(activeSub.steps) && activeSub.steps.length > 0
    ? activeSub.steps
    : buildStepsFromRun(activeSub);

  const transcriptSig = `${activeSub.id}:${activeSub.status}:${activeSub.current_action || ''}:${steps.length}:${steps.length > 0 ? (steps[steps.length - 1].status || '') + ':' + (steps[steps.length - 1].content || steps[steps.length - 1].result || '').length : ''}`;
  if (!forceScroll && transcriptSig === _lastSubagentTranscriptSig) {
    return;
  }
  _lastSubagentTranscriptSig = transcriptSig;

  const isRunning = activeSub.status === 'running';
  const isCompleted = activeSub.status === 'completed';

  if (roleEl) roleEl.textContent = activeSub.role || activeSub.name || activeSub.id;
  if (modelEl) modelEl.textContent = activeSub.model || 'inherit';
  if (typeEl) typeEl.textContent = activeSub.type_name || 'self';

  if (statusEl) {
    if (isRunning) {
      statusEl.className = 'inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono bg-sky-950/60 border border-sky-800/60 text-sky-300';
      statusEl.innerHTML = `<span class="w-1.5 h-1.5 rounded-full bg-sky-400 animate-pulse"></span><span>running</span>`;
    } else if (isCompleted) {
      statusEl.className = 'px-2 py-0.5 rounded-full text-[10px] font-mono bg-zinc-800 text-zinc-300 border border-white/10';
      statusEl.textContent = 'completed';
    } else {
      statusEl.className = 'px-2 py-0.5 rounded-full text-[10px] font-mono bg-red-950/80 text-red-300 border border-red-800/80';
      statusEl.textContent = escapeHtml(activeSub.status || 'aborted');
    }
  }

  if (stopBtn) {
    if (isRunning) stopBtn.classList.remove('hidden');
    else stopBtn.classList.add('hidden');
  }

  // Preserve <details> open/closed state & inner scroll positions across polling cycles
  captureInnerScrollStates(feed);
  const openDetailsKeys = new Set();
  const closedDetailsKeys = new Set();
  feed.querySelectorAll('details').forEach(el => {
    const key = el.getAttribute('data-details-key');
    if (key) {
      if (el.open) openDetailsKeys.add(key);
      else closedDetailsKeys.add(key);
    }
  });

  const threshold = 120;
  const isNearBottom = (feed.scrollHeight - feed.scrollTop - feed.clientHeight) <= threshold;

  let stepsHtml = '';
  if (steps.length === 0 && !isRunning) {
    stepsHtml = `
      <div class="my-8 text-center text-zinc-500 font-mono text-xs">
        Subagent initialized. Waiting for task execution trace...
      </div>
    `;
  } else {
    stepsHtml = steps.map((step, sIdx) => {
      const stepKey = `sub_${activeSub.id}_${step.id || sIdx}`;
      const isExplicitlyClosed = closedDetailsKeys.has(stepKey);
      const isExplicitlyOpen = openDetailsKeys.has(stepKey);

      if (step.type === 'parent_message' || step.type === 'user_message') {
        const isOpen = isExplicitlyOpen || (!isExplicitlyClosed && sIdx === 0);
        const isParent = step.type === 'parent_message';
        return `
          <details data-details-key="${stepKey}" ${isOpen ? 'open' : ''} class="bg-[#0e0e11] border border-white/5 rounded-xl overflow-hidden group">
            <summary class="px-3.5 py-2 cursor-pointer hover:bg-white/5 text-zinc-300 flex items-center justify-between text-xs select-none">
              <span class="flex items-center space-x-1.5 font-medium truncate">
                <span>${isParent ? 'Message from Parent Agent' : 'Message from User'}</span>
                <span class="text-zinc-500 font-sans">&rsaquo;</span>
              </span>
              <span class="text-[10px] text-zinc-500 font-mono">${escapeHtml(step.timestamp || '')}</span>
            </summary>
            <div data-scroll-key="scroll_${stepKey}" class="p-3 border-t border-white/5 bg-[#08080a] text-zinc-300 whitespace-pre-wrap text-[11px] leading-relaxed select-text font-mono max-h-56 overflow-y-auto">${escapeHtml(step.content || '')}</div>
          </details>
        `;
      }

      if (step.type === 'thinking') {
        const isOpen = isExplicitlyOpen;
        const thoughtTitle = step.title || `Thought for ${step.duration_s || Math.round(step.elapsed_s || 12)}s`;
        return `
          <details data-details-key="${stepKey}" ${isOpen ? 'open' : ''} class="bg-[#0e0e11] border border-white/5 rounded-xl overflow-hidden group">
            <summary class="px-3.5 py-2 cursor-pointer hover:bg-white/5 text-zinc-400 flex items-center justify-between text-xs select-none">
              <span class="flex items-center space-x-1.5 truncate">
                <span>${escapeHtml(thoughtTitle)}</span>
                <span class="text-zinc-500 font-sans">&rsaquo;</span>
              </span>
              <span class="text-[10px] text-zinc-500 font-mono">${escapeHtml(step.status || 'completed')}</span>
            </summary>
            <div data-scroll-key="scroll_${stepKey}" data-autoscroll-bottom="true" class="p-3 border-t border-white/5 bg-[#08080a] text-zinc-400 whitespace-pre-wrap text-[11px] leading-relaxed select-text font-mono max-h-56 overflow-y-auto">${escapeHtml(step.content || '')}</div>
          </details>
        `;
      }

      if (step.type === 'tool_call') {
        const isRunning = step.status === 'running';
        const isOpen = isRunning || isExplicitlyOpen;
        const toolTitle = step.title || step.tool_name || 'Tool Call';
        const borderClass = isRunning
          ? 'bg-sky-950/25 border-sky-500/80 ring-1 ring-sky-500/50 shadow-lg shadow-sky-500/10 animate-pulse'
          : 'bg-[#0e0e11] border-white/5';
        const statusHtml = isRunning
          ? `<span class="text-[10px] text-sky-400 font-semibold ml-2 flex items-center gap-1.5 flex-shrink-0">
              <span class="w-3 h-3 rounded-full border-2 border-sky-400 border-t-transparent animate-spin inline-block"></span>
              <span>running...</span>
             </span>`
          : `<span class="text-[10px] text-zinc-500 font-mono">${escapeHtml(step.status || 'completed')}</span>`;

        return `
          <details data-details-key="${stepKey}" ${isOpen ? 'open' : ''} class="${borderClass} border rounded-xl overflow-hidden group transition-all">
            <summary class="px-3.5 py-2 cursor-pointer hover:bg-white/5 text-zinc-300 flex items-center justify-between text-xs select-none">
              <span class="flex items-center space-x-1.5 truncate">
                ${isRunning ? `<span class="w-2 h-2 rounded-full bg-sky-400 animate-ping inline-block flex-shrink-0"></span>` : ''}
                <span class="${isRunning ? 'text-sky-300 font-semibold' : 'text-zinc-200'}">${escapeHtml(toolTitle)}</span>
                <span class="text-zinc-500 font-sans">&rsaquo;</span>
              </span>
              ${statusHtml}
            </summary>
            <div class="border-t border-white/5 bg-[#08080a] text-xs font-mono">
              ${step.arguments ? `<div class="px-3 py-1.5 bg-[#060608] text-zinc-500 text-[10px] border-b border-white/5">Args: ${escapeHtml(JSON.stringify(step.arguments))}</div>` : ''}
              <pre data-scroll-key="scroll_${stepKey}" data-autoscroll-bottom="true" class="p-3 text-zinc-300 text-[11px] max-h-56 overflow-y-auto overflow-x-auto whitespace-pre-wrap select-text ${isRunning ? 'animate-pulse text-sky-300/90' : ''}">${escapeHtml(step.result || '(executing...)')}</pre>
            </div>
          </details>
        `;
      }

      if (step.type === 'edit') {
        const isOpen = !isExplicitlyClosed;
        const filePath = step.file_path || step.title || 'file';
        const additions = step.additions || 0;
        const deletions = step.deletions || 0;

        const diffLines = String(step.diff || '').split('\n').map(line => {
          if (line.startsWith('+') && !line.startsWith('+++')) {
            return `<div class="bg-emerald-950/60 text-emerald-300 px-2">${escapeHtml(line)}</div>`;
          } else if (line.startsWith('-') && !line.startsWith('---')) {
            return `<div class="bg-red-950/60 text-red-300 px-2">${escapeHtml(line)}</div>`;
          } else if (line.startsWith('@@')) {
            return `<div class="text-sky-400 bg-sky-950/30 px-2">${escapeHtml(line)}</div>`;
          }
          return `<div class="text-zinc-400 px-2">${escapeHtml(line)}</div>`;
        }).join('');

        return `
          <details data-details-key="${stepKey}" ${isOpen ? 'open' : ''} class="bg-[#0e0e11] border border-white/5 rounded-xl overflow-hidden group">
            <summary class="px-3.5 py-2 cursor-pointer hover:bg-white/5 text-zinc-300 flex items-center justify-between text-xs select-none">
              <span class="flex items-center space-x-2 truncate">
                <span>Edited <strong class="text-white">${escapeHtml(filePath)}</strong></span>
                <span class="text-emerald-400 font-mono text-[11px] font-medium">+${additions}</span>
                <span class="text-red-400 font-mono text-[11px] font-medium">-${deletions}</span>
              </span>
              <span class="text-[10px] text-zinc-500 font-mono">diff &rsaquo;</span>
            </summary>
            <div data-scroll-key="scroll_${stepKey}" data-autoscroll-bottom="true" class="py-1.5 border-t border-white/5 bg-[#060608] font-mono text-[11px] overflow-x-auto overflow-y-auto max-h-64 whitespace-pre">${diffLines || '<div class="px-3 text-zinc-500 text-[10px]">No diff content</div>'}</div>
          </details>
        `;
      }

      if (step.type === 'reply') {
        return `
          <div class="bg-[#0e0e11] border border-white/5 rounded-xl p-3.5 text-zinc-200 text-xs leading-relaxed markdown-body shadow-sm select-text">
            ${renderMarkdownText(step.content || step.result || '')}
          </div>
        `;
      }

      // Fallback generic step
      return `
        <div class="bg-[#0e0e11] border border-white/5 rounded-xl p-3 text-zinc-300 text-xs font-mono">
          <div class="font-medium text-white mb-1">${escapeHtml(step.title || 'Step')}</div>
          <div class="text-zinc-400 whitespace-pre-wrap text-[11px]">${escapeHtml(step.content || '')}</div>
        </div>
      `;
    }).join('');
  }

  if (isRunning && activeSub.thinking && activeSub.thinking.trim()) {
    const liveThinkKey = `sub_${activeSub.id}_live_thinking`;
    const isLiveThinkClosed = closedDetailsKeys.has(liveThinkKey);
    stepsHtml += `
      <details data-details-key="${liveThinkKey}" ${!isLiveThinkClosed ? 'open' : ''} class="bg-[#0e0e11] border border-white/5 rounded-xl overflow-hidden group">
        <summary class="px-3.5 py-2 cursor-pointer hover:bg-white/5 text-zinc-400 flex items-center justify-between text-xs select-none">
          <span class="flex items-center space-x-1.5 truncate">
            <i data-lucide="brain" class="w-3.5 h-3.5 text-zinc-300"></i>
            <span>Streaming Subagent Reasoning...</span>
          </span>
          <span class="text-[10px] text-zinc-400 animate-pulse font-mono">streaming...</span>
        </summary>
        <pre data-scroll-key="scroll_${liveThinkKey}" data-autoscroll-bottom="true" class="p-3 border-t border-white/5 bg-[#08080a] text-zinc-400 whitespace-pre-wrap text-[11px] leading-relaxed select-text font-mono max-h-56 overflow-y-auto">${escapeHtml(activeSub.thinking)}</pre>
      </details>
    `;
  }

  if (isRunning) {
    const actionText = activeSub.current_action ? `Working: ${activeSub.current_action}` : 'Working...';
    stepsHtml += `
      <div class="flex items-center space-x-2 text-zinc-400 text-xs px-2 py-2 font-mono">
        <span class="w-2 h-2 rounded-full bg-sky-400 animate-ping flex-shrink-0"></span>
        <span>${escapeHtml(actionText)}</span>
      </div>
    `;
  }

  feed.innerHTML = stepsHtml;
  restoreInnerScrollStates(feed);
  const splitPanel = document.getElementById('subagent-split-panel');
  if (splitPanel && window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons({ root: splitPanel });
  }

  if (forceScroll || isNearBottom) {
    feed.scrollTop = feed.scrollHeight;
  }
}

function updateRunningSubagentsBar() {
  const runs = getActiveConvSubagents();
  const runningCount = runs.filter(s => s.status === 'running').length;
  const totalCount = runs.length;

  const bar = document.getElementById('running-subagents-bar');
  const barText = document.getElementById('running-subagents-text');
  if (bar && barText) {
    if (runningCount > 0) {
      bar.classList.remove('hidden');
      barText.textContent = `${runningCount} subagent${runningCount > 1 ? 's' : ''}/tasks running`;
    } else {
      bar.classList.add('hidden');
    }
  }

  const headerCountBadge = document.getElementById('subagent-header-count');
  if (headerCountBadge) {
    if (totalCount > 0) {
      headerCountBadge.classList.remove('hidden');
      if (runningCount > 0) {
        headerCountBadge.textContent = `${runningCount} running`;
        headerCountBadge.className = 'text-[10px] px-1.5 py-0.2 rounded-full bg-sky-950 text-sky-300 border border-sky-800 font-mono font-medium animate-pulse';
      } else {
        headerCountBadge.textContent = String(totalCount);
        headerCountBadge.className = 'text-[10px] px-1.5 py-0.2 rounded-full bg-zinc-800 text-zinc-200 border border-zinc-600 font-mono font-medium';
      }
    } else {
      headerCountBadge.classList.add('hidden');
    }
  }
}

function mergeSubagentRuns(incomingRuns) {
  if (!Array.isArray(incomingRuns) || incomingRuns.length === 0) return;

  if (!Array.isArray(state.subagentRuns)) {
    state.subagentRuns = [];
  }

  let hadNew = false;
  incomingRuns.forEach(run => {
    if (!run || !run.id) return;
    if (!run.conv_id && state.activeConvId) {
      run.conv_id = state.activeConvId;
    }
    const existingIdx = state.subagentRuns.findIndex(s => s.id === run.id);
    if (existingIdx !== -1) {
      state.subagentRuns[existingIdx] = Object.assign({}, state.subagentRuns[existingIdx], run);
    } else {
      state.subagentRuns.push(run);
      hadNew = true;
    }
  });

  const convRuns = getActiveConvSubagents();
  if (!state.activeSubagentId && convRuns.length > 0) {
    state.activeSubagentId = convRuns[0].id;
  }

  // Auto-open Split View the first time a subagent starts running
  const anyRunning = convRuns.some(s => s.status === 'running');
  if (anyRunning && !state.isSubagentSplitOpen && !_subagentAutoOpened) {
    _subagentAutoOpened = true;
    openSubagentPanel();
  }

  if (state.isSubagentSplitOpen) {
    renderSubagentRail();
    renderSubagentTranscript();
  }
  updateRunningSubagentsBar();
}

function openSpawnSubagentModal() {
  const modal = document.getElementById('modal-spawn-subagent');
  if (modal) {
    modal.classList.remove('hidden');
    document.getElementById('spawn-input-role')?.focus();
  }
}

function closeSpawnSubagentModal() {
  const modal = document.getElementById('modal-spawn-subagent');
  if (modal) modal.classList.add('hidden');
}

async function submitSpawnSubagent() {
  const roleInput = document.getElementById('spawn-input-role');
  const modelSelect = document.getElementById('quick-spawn-model-select');
  const modelInput = document.getElementById('spawn-input-model');
  const promptInput = document.getElementById('spawn-input-prompt');

  const role = roleInput ? roleInput.value.trim() : '';
  const model = (modelSelect && modelSelect.value) ? modelSelect.value : (modelInput ? (modelInput.value.trim() || 'inherit') : 'inherit');
  const prompt = promptInput ? promptInput.value.trim() : '';

  if (!prompt) {
    alert('Please provide a task prompt for the subagent.');
    promptInput?.focus();
    return;
  }

  const assignedRole = role || 'Subagent Specialist';

  try {
    const resp = await fetch(`${API_BASE}/api/harness/subagents/spawn`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        conv_id: state.activeConvId,
        workspace: state.activeWorkspace,
        subagents: [{
          role: assignedRole,
          prompt: prompt,
          model: model
        }]
      })
    });

    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.subagents)) {
        mergeSubagentRuns(data.subagents);
      }
    }
  } catch (e) {}

  closeSpawnSubagentModal();
  if (roleInput) roleInput.value = '';
  if (promptInput) promptInput.value = '';

  openSubagentPanel();
  refreshSubagents();
}

async function sendSubagentMessage() {
  const inputEl = document.getElementById('subagent-chat-input');
  if (!inputEl) return;
  const text = inputEl.value.trim();
  if (!text) return;
  inputEl.value = '';

  const activeSub = state.subagentRuns.find(s => s.id === state.activeSubagentId);
  if (!activeSub) return;

  // Add temporary step in subagent transcript for instant UI feedback
  if (!Array.isArray(activeSub.steps)) {
    activeSub.steps = buildStepsFromRun(activeSub);
  }
  activeSub.steps.push({
    id: `user_msg_${Date.now()}`,
    type: 'user_message',
    title: 'Message from User',
    content: text,
    status: 'completed',
    timestamp: new Date().toLocaleTimeString()
  });
  activeSub.status = 'running';

  renderSubagentTranscript(true);
  renderSubagentRail();
  updateRunningSubagentsBar();

  try {
    await fetch(`${API_BASE}/api/harness/subagents/${encodeURIComponent(activeSub.id)}/message`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        message: text,
        model: state.selectedModel || activeSub.model || 'inherit'
      })
    });
  } catch (e) {}
}

async function abortActiveSubagent() {
  const activeSub = state.subagentRuns.find(s => s.id === state.activeSubagentId);
  if (!activeSub) return;

  activeSub.status = 'aborted';
  renderSubagentTranscript();
  renderSubagentRail();
  updateRunningSubagentsBar();

  try {
    await fetch(`${API_BASE}/api/harness/subagents/${encodeURIComponent(activeSub.id)}/abort`, {
      method: 'POST'
    });
  } catch (e) {}
}

async function refreshSubagents() {
  try {
    const resp = await fetch(`${API_BASE}/api/harness/subagents`);
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.subagents)) {
        mergeSubagentRuns(data.subagents);
      }
    }
  } catch (e) {}
}

// Background poller: only when agent is not actively running and an active conversation subagent is running
setInterval(async () => {
  if (isAgentRunning) return;
  const hasRunning = getActiveConvSubagents().some(s => s && s.status === 'running');
  if (!hasRunning) return;
  await refreshSubagents();
}, 1200);

