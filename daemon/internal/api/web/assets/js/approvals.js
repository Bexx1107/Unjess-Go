// -------------------------------------------------------------------------
// 8b. SUBAGENT MODEL SELECTION & INTERACTIVE APPROVAL ENGINE
// -------------------------------------------------------------------------
let activeApprovalId = null;
let activeApprovalData = null;

function buildModelSelectOptionsHtml(selectedModelId) {
  if (!state.models || state.models.length === 0) {
    const fallback = selectedModelId || state.selectedModel || 'gemini-3.8-flash';
    return `<option value="${escapeHtml(fallback)}" selected>${escapeHtml(fallback)}</option>`;
  }
  const groups = {};
  let foundSelected = false;
  state.models.forEach(m => {
    const prov = m.provider || 'Other';
    if (!groups[prov]) groups[prov] = [];
    groups[prov].push(m);
    if (m.id === selectedModelId) foundSelected = true;
  });
  let html = '';
  let emittedSelected = false;
  if (selectedModelId && !foundSelected && selectedModelId !== 'inherit' && selectedModelId !== 'ask') {
    html += `<option value="${escapeHtml(selectedModelId)}" selected>${escapeHtml(selectedModelId)} (Current)</option>`;
    emittedSelected = true;
  }
  const starred = getStarredModelsOrdered(state.models);
  if (starred.length > 0) {
    html += `<optgroup label="Starred (${starred.length})">`;
    starred.forEach(m => {
      const isSel = (!emittedSelected && m.id === selectedModelId) ? 'selected' : '';
      if (isSel) emittedSelected = true;
      html += `<option value="${escapeHtml(m.id)}" ${isSel}>${escapeHtml(m.id)} [${escapeHtml(m.provider || 'Model')}]</option>`;
    });
    html += `</optgroup>`;
  }
  Object.entries(groups).forEach(([providerName, groupModels]) => {
    html += `<optgroup label="${escapeHtml(providerName)} (${groupModels.length})">`;
    groupModels.forEach(m => {
      const isSel = (!emittedSelected && m.id === selectedModelId) ? 'selected' : '';
      if (isSel) emittedSelected = true;
      html += `<option value="${escapeHtml(m.id)}" ${isSel}>${escapeHtml(m.id)}${m.name && m.name !== m.id ? ' (' + escapeHtml(m.name) + ')' : ''}</option>`;
    });
    html += `</optgroup>`;
  });
  return html;
}

function handlePendingSubagentApproval(approval) {
  if (!approval || !approval.id) return;
  // Prevent resetting dropdowns while user is choosing if already rendered for this ID!
  if (activeApprovalId === approval.id) return;

  activeApprovalId = approval.id;
  activeApprovalData = approval;
  renderSubagentApprovalCard(approval);
}

function hideSubagentApprovalCard() {
  const container = document.getElementById('subagent-approval-modal');
  if (container) container.classList.add('hidden');
  activeApprovalId = null;
  activeApprovalData = null;
}

function renderSubagentApprovalCard(approval) {
  const container = document.getElementById('subagent-approval-modal');
  if (!container) return;

  const specs = Array.isArray(approval.specs) ? approval.specs : [];
  const defaultModel = approval.default_model || state.selectedModel || '';

  const specsRowsHtml = specs.map((spec, idx) => {
    const specModel = spec.model || defaultModel || state.selectedModel;
    return `
      <div class="bg-zinc-950/70 border border-white/5 rounded-xl p-3 flex flex-col md:flex-row md:items-center justify-between gap-3 text-xs">
        <div class="min-w-0 flex-1 space-y-1">
          <div class="flex items-center space-x-2">
            <span class="px-2 py-0.5 rounded bg-zinc-800 text-zinc-100 font-semibold font-mono text-[11px] border border-zinc-700/80">
              ${escapeHtml(spec.role || `Worker ${idx + 1}`)}
            </span>
            <span class="text-[10px] text-zinc-500 font-mono">${escapeHtml(spec.type_name || 'self')}</span>
          </div>
          <p class="text-[11px] text-zinc-400 font-mono line-clamp-2 select-text" title="${escapeHtml(spec.prompt || '')}">
            ${escapeHtml(spec.prompt || '(No prompt specified)')}
          </p>
        </div>
        <div class="flex-shrink-0 flex items-center space-x-2">
          <label class="text-[10px] font-mono text-zinc-400 uppercase tracking-wider">Model:</label>
          <select class="subagent-approval-model-select bg-zinc-900 border border-zinc-700 hover:border-zinc-500 rounded-lg px-2.5 py-1.5 text-xs font-mono text-white focus:outline-none focus:border-zinc-400 transition" data-spec-idx="${idx}">
            ${buildModelSelectOptionsHtml(specModel)}
          </select>
        </div>
      </div>
    `;
  }).join('');

  container.innerHTML = `
    <div class="flex items-start justify-between border-b border-white/10 pb-3">
      <div class="space-y-1">
        <div class="flex items-center space-x-2">
          <div class="w-2.5 h-2.5 rounded-full bg-cyan-400 animate-pulse"></div>
          <h3 class="text-xs font-semibold text-white tracking-wide">
            Subagent Spawn Request (${specs.length} parallel ${specs.length === 1 ? 'worker' : 'workers'})
          </h3>
        </div>
        <p class="text-[11px] text-zinc-400">
          Choose which model each subagent should run on (e.g. local Ollama, Ollama API, Gemini Argon/Flash, Anthropic, OpenAI):
        </p>
      </div>
      <div class="flex items-center space-x-2 flex-shrink-0 pl-3">
        <label class="text-[10px] font-mono text-zinc-400">Set All To:</label>
        <select id="subagent-approval-bulk-select" class="bg-zinc-900 border border-zinc-700 hover:border-zinc-500 rounded-lg px-2 py-1 text-[11px] font-mono text-zinc-200 focus:outline-none">
          <option value="">-- Apply to all --</option>
          ${buildModelSelectOptionsHtml(defaultModel)}
        </select>
      </div>
    </div>

    <div class="space-y-2 max-h-64 overflow-y-auto pr-1">
      ${specsRowsHtml}
    </div>

    <div class="flex items-center justify-between pt-2 border-t border-white/5 text-xs">
      <span class="text-[10px] font-mono text-zinc-500">ID: ${escapeHtml(approval.id)}</span>
      <div class="flex items-center space-x-2">
        <button type="button"
          onclick="submitSubagentApproval(false)"
          class="px-3 py-1.5 rounded-lg bg-zinc-900 hover:bg-zinc-800 text-zinc-400 hover:text-white border border-zinc-700 transition font-mono text-xs">
          Cancel Spawn
        </button>
        <button type="button"
          onclick="submitSubagentApproval(true)"
          class="px-4 py-1.5 rounded-lg bg-white hover:bg-zinc-200 text-black font-semibold transition text-xs flex items-center space-x-1.5 shadow-lg">
          <i data-lucide="check" class="w-3.5 h-3.5"></i>
          <span>Approve & Spawn Workers</span>
        </button>
      </div>
    </div>
  `;

  container.classList.remove('hidden');

  const bulkSelect = document.getElementById('subagent-approval-bulk-select');
  if (bulkSelect) {
    bulkSelect.addEventListener('change', (e) => {
      if (!e.target.value) return;
      const chosenVal = e.target.value;
      container.querySelectorAll('.subagent-approval-model-select').forEach(sel => {
        sel.value = chosenVal;
      });
    });
  }

  lucide.createIcons();
}

async function submitSubagentApproval(approved) {
  const container = document.getElementById('subagent-approval-modal');
  if (container) container.classList.add('hidden');

  const currentApproval = activeApprovalData;
  activeApprovalId = null;
  activeApprovalData = null;

  let specsToSubmit = [];
  if (approved && currentApproval && Array.isArray(currentApproval.specs)) {
    specsToSubmit = currentApproval.specs.map((spec, idx) => {
      const select = container ? container.querySelector(`.subagent-approval-model-select[data-spec-idx="${idx}"]`) : null;
      const chosenModel = select && select.value ? select.value : (spec.model || state.selectedModel);
      return {
        ...spec,
        model: chosenModel
      };
    });
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/subagents/approve`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        approved: Boolean(approved),
        specs: specsToSubmit
      })
    });
    if (resp.ok) {
      showToast(approved ? 'Subagents approved and spawning...' : 'Subagent spawn cancelled', 'info');
    } else {
      const err = await resp.json().catch(() => ({}));
      showToast(`Subagent approval failed: ${err.error || resp.statusText}`, 'error');
    }
  } catch (err) {
    console.error('Failed submitting subagent approval:', err);
    showToast(`Approval error: ${err.message}`, 'error');
  }
}

// -------------------------------------------------------------------------
// 8c. SUPERVISED COMMAND APPROVAL ENGINE & AGENT MODE PERSISTENCE
// -------------------------------------------------------------------------
function applyAgentModeUI(mode, syncBackend = true) {
  if (/^chat$/i.test(mode)) {
    state.agentMode = 'Chat';
  } else if (/^freehand$/i.test(mode)) {
    state.agentMode = 'Freehand';
  } else {
    state.agentMode = 'Coding';
  }

  try {
    localStorage.setItem('unjess_agent_mode', state.agentMode);
  } catch (e) {}

  syncAgentModeUI();

  if (syncBackend) {
    fetch(`${API_BASE}/api/harness/agent-mode`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode: state.agentMode })
    }).catch(() => {});

    fetch(`${API_BASE}/api/harness/mode`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        agent_mode: state.agentMode || 'Coding',
        caveman_mode: Boolean(state.cavemanMode),
        ponytail_mode: Boolean(state.ponytailMode)
      })
    }).catch(() => {});
  }
}

function setAgentMode(mode, syncBackend = true) {
  applyAgentModeUI(mode, syncBackend);
}

function syncAgentModeUI() {
  const mode = (state.agentMode === 'Chat') ? 'Chat' : ((state.agentMode === 'Freehand') ? 'Freehand' : 'Coding');

  // Active button classes
  const standardActive = 'agent-mode-pill py-1 px-2.5 rounded-md font-semibold transition flex items-center justify-center space-x-1 bg-zinc-100 text-zinc-950 border border-white/20 shadow';
  const standardInactive = 'agent-mode-pill py-1 px-2.5 rounded-md font-medium transition flex items-center justify-center space-x-1 text-zinc-400 hover:text-white hover:bg-white/5 border border-transparent';

  // Update all mode selector buttons with data-agent-mode
  document.querySelectorAll('[data-agent-mode]').forEach(btn => {
    const btnMode = btn.getAttribute('data-agent-mode');
    const isMatch = (btnMode && btnMode.toLowerCase() === mode.toLowerCase());
    btn.className = isMatch ? standardActive : standardInactive;
  });

  // Update descriptions & placeholders
  const inspectorTitle = document.getElementById('inspector-mode-title');
  const badgeText = document.getElementById('badge-mode-text');
  const badgeEl = document.getElementById('badge-agent-mode');
  const inspectorDesc = document.getElementById('inspector-mode-desc');
  const chatInput = document.getElementById('chat-input-textarea');

  if (mode === 'Chat') {
    if (inspectorTitle) inspectorTitle.textContent = 'Chat Mode';
    if (badgeText) badgeText.textContent = 'Chat';
    if (inspectorDesc) inspectorDesc.textContent = 'Chat mode: Conversational chatbot with basic web search, URL reading, and memory tools.';
    if (chatInput) chatInput.placeholder = 'Chat with Unjess... Ask questions, search the web, or talk naturally';
  } else if (mode === 'Freehand') {
    if (inspectorTitle) inspectorTitle.textContent = 'Freehand Mode';
    if (badgeText) badgeText.textContent = 'Freehand';
    if (inspectorDesc) inspectorDesc.textContent = 'Freehand mode (Frontier models only): ~200-word prompt, shell + self-compact tools, and live resource meter.';
    if (chatInput) chatInput.placeholder = 'Freehand Mode (Frontier models only): Give the model a freehand — shell + self-compact + live meter...';
  } else {
    if (inspectorTitle) inspectorTitle.textContent = 'Coding Mode';
    if (badgeText) badgeText.textContent = 'Coding';
    if (inspectorDesc) inspectorDesc.textContent = 'Hybrid Coding mode: plans & clarifies on initial messages, then automatically switches to autonomous execution.';
    if (chatInput) chatInput.placeholder = 'Coding Mode (Plan → Auto): Describe what to plan, build, or debug... (tell agent "go in duel mode" for security duel)';
  }

  if (badgeEl) {
    const iconName = (mode === 'Chat') ? 'message-circle' : 'code-2';
    const iconEl = badgeEl.querySelector('[data-lucide]');
    if (iconEl) {
      iconEl.setAttribute('data-lucide', iconName);
      if (window.lucide && typeof lucide.createIcons === 'function') {
        lucide.createIcons({ root: badgeEl });
      }
    }
  }
}

function syncStrictSandboxUI(enabled) {
  const active = Boolean(enabled);
  const btn = document.getElementById('inspector-strict-sandbox-btn');
  const badge = document.getElementById('inspector-strict-sandbox-badge');
  const icon = document.getElementById('inspector-strict-sandbox-icon');
  const cb = document.getElementById('settings-strict-workspace-sandbox');
  if (cb) cb.checked = active;
  if (badge) {
    badge.textContent = active ? 'STRICT' : 'OFF';
    badge.className = active
      ? 'px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold bg-emerald-500/20 text-emerald-300 border border-emerald-500/40'
      : 'px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold bg-zinc-800 text-zinc-400 border border-white/10';
  }
  if (icon) {
    icon.className = active ? 'w-3.5 h-3.5 text-emerald-400' : 'w-3.5 h-3.5 text-zinc-400';
  }
  if (btn) {
    btn.className = active
      ? 'w-full text-left p-2.5 rounded-xl bg-emerald-950/20 border border-emerald-500/40 hover:border-emerald-400/60 cursor-pointer select-none transition space-y-1'
      : 'w-full text-left p-2.5 rounded-xl bg-unjessCard border border-unjessBorder hover:border-slate-600 cursor-pointer select-none transition space-y-1';
  }
}

async function toggleStrictWorkspaceSandbox() {
  const current = Boolean(state.settings?.strict_workspace_sandbox);
  const next = !current;
  if (!state.settings) state.settings = {};
  state.settings.strict_workspace_sandbox = next;
  syncStrictSandboxUI(next);
  try {
    const resp = await fetch(`${API_BASE}/api/studio/settings`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ strict_workspace_sandbox: next })
    });
    if (!resp.ok) {
      throw new Error(`HTTP ${resp.status}`);
    }
    if (typeof showToast === 'function') {
      showToast(
        next
          ? 'Strict Workspace Sandbox enabled (confined to active workspace)'
          : 'Strict Workspace Sandbox disabled',
        next ? 'success' : 'info'
      );
    }
  } catch (err) {
    state.settings.strict_workspace_sandbox = current;
    syncStrictSandboxUI(current);
    console.warn('Failed updating strict_workspace_sandbox:', err);
    if (typeof showToast === 'function') {
      showToast('Failed to update Strict Workspace Sandbox setting', 'error');
    }
  }
}

function cycleAgentMode() {
  const nextMode = (state.agentMode === 'Chat') ? 'Coding' : 'Chat';
  applyAgentModeUI(nextMode);
}

// -------------------------------------------------------------------------
// 8d. PROMPT MODIFIERS (CAVEMAN & PONYTAIL MODES) & SKILL PRESET SHORTCUTS
// -------------------------------------------------------------------------
function syncPromptModifiersUI(syncBackend = false) {
  const btnCaveman = document.getElementById('btn-dock-caveman');
  if (btnCaveman) {
    if (state.cavemanMode) {
      btnCaveman.className = 'px-2 py-0.5 rounded-md bg-zinc-100 text-zinc-950 font-semibold border border-white/30 text-[10px] font-mono transition flex items-center space-x-1 shadow';
    } else {
      btnCaveman.className = 'px-2 py-0.5 rounded-md bg-zinc-900/80 hover:bg-zinc-800 text-zinc-400 hover:text-white border border-white/10 text-[10px] font-mono transition flex items-center space-x-1';
    }
  }

  const btnPonytail = document.getElementById('btn-dock-ponytail');
  if (btnPonytail) {
    if (state.ponytailMode) {
      btnPonytail.className = 'px-2 py-0.5 rounded-md bg-zinc-100 text-zinc-950 font-semibold border border-white/30 text-[10px] font-mono transition flex items-center space-x-1 shadow';
    } else {
      btnPonytail.className = 'px-2 py-0.5 rounded-md bg-zinc-900/80 hover:bg-zinc-800 text-zinc-400 hover:text-white border border-white/10 text-[10px] font-mono transition flex items-center space-x-1';
    }
  }

  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons();
  }

  if (syncBackend) {
    fetch(`${API_BASE}/api/harness/mode`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        agent_mode: state.agentMode || 'Autonomous',
        caveman_mode: Boolean(state.cavemanMode),
        ponytail_mode: Boolean(state.ponytailMode)
      })
    }).catch(() => {});
  }
}

function toggleCavemanMode() {
  state.cavemanMode = !state.cavemanMode;
  try {
    localStorage.setItem('unjess_caveman_mode', String(state.cavemanMode));
  } catch (e) {}
  syncPromptModifiersUI(true);
  if (typeof showToast === 'function') {
    showToast(
      state.cavemanMode
        ? 'Caveman Mode ON — Terse output, zero fluff'
        : 'Caveman Mode OFF',
      'info'
    );
  }
}

function togglePonytailMode() {
  state.ponytailMode = !state.ponytailMode;
  try {
    localStorage.setItem('unjess_ponytail_mode', String(state.ponytailMode));
  } catch (e) {}
  syncPromptModifiersUI(true);
  if (typeof showToast === 'function') {
    showToast(
      state.ponytailMode
        ? 'Ponytail Mode ON — Lazy Senior Dev (strict YAGNI, minimal code)'
        : 'Ponytail Mode OFF',
      'info'
    );
  }
}

function installPresetSkill(url) {
  const input = document.getElementById('skill-github-url-input') || document.getElementById('input-install-github-skill');
  if (input) {
    input.value = url;
  }
  installGithubSkillFromInput();
}

window.setAgentMode = setAgentMode;
window.applyAgentModeUI = applyAgentModeUI;
window.syncAgentModeUI = syncAgentModeUI;
window.cycleAgentMode = cycleAgentMode;
window.toggleCavemanMode = toggleCavemanMode;
window.togglePonytailMode = togglePonytailMode;
window.syncPromptModifiersUI = syncPromptModifiersUI;
window.installPresetSkill = installPresetSkill;

let activeCommandApprovalId = null;
let activeCommandApprovalData = null;

function handlePendingCommandApproval(approval) {
  if (!approval || !approval.id) return;
  if (activeCommandApprovalId === approval.id) return;

  activeCommandApprovalId = approval.id;
  activeCommandApprovalData = approval;
  renderCommandApprovalCard(approval);
}

function hideCommandApprovalCard() {
  const container = document.getElementById('command-approval-modal');
  if (container && !container.classList.contains('hidden')) {
    container.classList.add('hidden');
  }
  activeCommandApprovalId = null;
  activeCommandApprovalData = null;
}

function renderCommandApprovalCard(approval) {
  const container = document.getElementById('command-approval-modal');
  if (!container) return;

  const cmdText = approval.command || (approval.arguments && approval.arguments.command) || JSON.stringify(approval.arguments || {});

  container.innerHTML = `
    <div class="flex items-center justify-between border-b border-white/10 pb-3">
      <div class="flex items-center space-x-2.5">
        <div class="w-2.5 h-2.5 rounded-full bg-sky-400 animate-pulse flex-shrink-0"></div>
        <h3 class="text-xs font-semibold text-white tracking-wide">
          Supervised Mode &mdash; Command Approval Required
        </h3>
      </div>
      ${approval.workspace ? `
        <div class="flex items-center space-x-1.5 px-2.5 py-1 rounded-lg bg-zinc-900 border border-zinc-800 text-[11px] font-mono text-zinc-300 max-w-[280px] sm:max-w-md truncate" title="${escapeHtml(approval.workspace)}">
          <i data-lucide="folder" class="w-3 h-3 text-zinc-400 flex-shrink-0"></i>
          <span class="truncate">${escapeHtml(approval.workspace)}</span>
        </div>
      ` : ''}
    </div>

    <div class="space-y-1.5">
      <div class="flex items-center justify-between text-[11px] text-zinc-400 font-mono">
        <span>Proposed Shell Command:</span>
        ${approval.id ? `<span class="text-[10px] text-zinc-500">ID: ${escapeHtml(approval.id)}</span>` : ''}
      </div>
      <pre class="p-3 rounded-xl bg-black/80 border border-white/10 font-mono text-xs text-zinc-100 overflow-x-auto whitespace-pre-wrap">${escapeHtml(cmdText)}</pre>
    </div>

    <div class="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-white/5 text-xs">
      <div class="text-[10px] font-mono text-zinc-500">
        ${approval.tool_name ? `Tool: <span class="text-zinc-400 font-mono">${escapeHtml(approval.tool_name)}</span>` : ''}
      </div>
      <div class="flex flex-wrap items-center space-x-2">
        <button type="button"
          onclick="submitCommandApproval(false, false)"
          class="px-3 py-1.5 rounded-lg bg-red-950/50 hover:bg-red-900/70 text-red-200 border border-red-800/70 transition font-mono text-xs flex items-center space-x-1.5">
          <i data-lucide="x" class="w-3.5 h-3.5"></i>
          <span>Deny Command</span>
        </button>
        <button type="button"
          onclick="submitCommandApproval(true, true)"
          class="px-3.5 py-1.5 rounded-lg bg-zinc-800 hover:bg-zinc-700 text-zinc-200 border border-zinc-600 transition font-mono text-xs flex items-center space-x-1.5">
          <i data-lucide="zap" class="w-3.5 h-3.5 text-zinc-400"></i>
          <span>Allow &amp; Switch to Autonomous</span>
        </button>
        <button type="button"
          onclick="submitCommandApproval(true, false)"
          class="px-4 py-1.5 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 font-semibold transition text-xs flex items-center space-x-1.5 shadow-lg">
          <i data-lucide="check" class="w-3.5 h-3.5"></i>
          <span>Allow Command</span>
        </button>
      </div>
    </div>
  `;

  container.classList.remove('hidden');
  lucide.createIcons();
}

async function submitCommandApproval(approved, switchToAutonomous = false) {
  if (switchToAutonomous) {
    applyAgentModeUI('Autonomous', true);
  }

  hideCommandApprovalCard();

  try {
    const resp = await fetch(`${API_BASE}/api/harness/command/approve`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        approved: Boolean(approved),
        switch_to_autonomous: Boolean(switchToAutonomous),
        agent_mode: switchToAutonomous ? 'Autonomous' : state.agentMode
      })
    });
    if (resp.ok) {
      showToast(approved ? (switchToAutonomous ? 'Command allowed & switched to Autonomous' : 'Command allowed') : 'Command denied', approved ? 'info' : 'warning');
    } else {
      const err = await resp.json().catch(() => ({}));
      showToast(`Command approval failed: ${err.error || resp.statusText}`, 'error');
    }
  } catch (err) {
    console.error('Failed submitting command approval:', err);
    showToast(`Approval error: ${err.message}`, 'error');
  }
}

// -------------------------------------------------------------------------
// 8d. INTERACTIVE CLARIFYING QUESTIONS ENGINE (ask_question)
// -------------------------------------------------------------------------
let activeQuestionId = null;
let activeQuestionData = null;

function handlePendingQuestion(qData) {
  if (!qData || !qData.id) return;
  if (activeQuestionId === qData.id) return; // Prevent wiping user selections/typing during polling

  activeQuestionId = qData.id;
  activeQuestionData = qData;
  renderQuestionCard(qData);
  playQuestionSound();
}

function hideQuestionCard() {
  const container = document.getElementById('question-approval-modal');
  if (container && !container.classList.contains('hidden')) {
    container.classList.add('hidden');
    container.innerHTML = '';
  }
  activeQuestionId = null;
  activeQuestionData = null;
}

function renderQuestionCard(qData) {
  const container = document.getElementById('question-approval-modal');
  if (!container) return;

  const questions = Array.isArray(qData.questions) ? qData.questions : [];

  const questionsHtml = questions.map((q, qIdx) => {
    const isMulti = Boolean(q.is_multi_select);
    const inputType = isMulti ? 'checkbox' : 'radio';
    const inputName = `question_opt_${qIdx}`;
    const options = Array.isArray(q.options) ? q.options : [];

    // Pre-select recommended option by default
    const recIdx = options.findIndex(opt => opt && String(opt).trim().startsWith('(Recommended)'));
    const defaultSelectedIdx = recIdx !== -1 ? recIdx : (!isMulti ? 0 : -1);

    const optionsHtml = options.map((opt, optIdx) => {
      const isChecked = (optIdx === defaultSelectedIdx);
      const isRec = opt && String(opt).trim().startsWith('(Recommended)');
      return `
        <label class="flex items-center space-x-2.5 p-2 rounded-xl bg-zinc-950/80 border ${isRec ? 'border-zinc-700' : 'border-white/5'} hover:border-zinc-500 cursor-pointer transition select-none text-xs text-zinc-200 group">
          <input type="${inputType}" name="${inputName}" value="${escapeHtml(opt)}" ${isChecked ? 'checked' : ''} class="accent-zinc-100 w-3.5 h-3.5 rounded cursor-pointer" />
          <span class="${isRec ? 'font-medium text-white' : 'text-zinc-300'} group-hover:text-white">${escapeHtml(opt)}</span>
        </label>
      `;
    }).join('');

    return `
      <div class="space-y-2 p-3 rounded-xl bg-black/40 border border-white/5">
        <div class="flex items-start justify-between gap-2">
          <div class="text-xs font-semibold text-white tracking-wide">
            ${escapeHtml(q.question || `Question ${qIdx + 1}`)}
          </div>
          <span class="text-[10px] font-mono text-zinc-400 flex-shrink-0">
            ${isMulti ? 'Select all that apply' : 'Select one'}
          </span>
        </div>
        <div class="space-y-1.5 pt-1">
          ${optionsHtml}
        </div>
        <input type="text"
          id="question_writein_${qIdx}"
          placeholder="Add custom details or write-in answer (optional)..."
          class="w-full mt-2 bg-zinc-900 border border-zinc-700/80 rounded-xl px-3 py-1.5 text-xs text-zinc-200 placeholder-zinc-500 focus:outline-none focus:border-zinc-400 font-sans" />
      </div>
    `;
  }).join('');

  container.innerHTML = `
    <div class="flex items-center justify-between border-b border-white/10 pb-3">
      <div class="flex items-center space-x-2.5">
        <div class="w-2.5 h-2.5 rounded-full bg-sky-400 animate-pulse flex-shrink-0"></div>
        <div class="flex items-center space-x-2">
          <i data-lucide="help-circle" class="w-4 h-4 text-zinc-300"></i>
          <h3 class="text-xs font-semibold text-white tracking-wide">
            Clarifying Questions &mdash; Input Needed
          </h3>
        </div>
      </div>
      <span class="text-[10px] font-mono text-zinc-400">
        ${questions.length} ${questions.length === 1 ? 'question' : 'questions'}
      </span>
    </div>

    <div class="space-y-3 max-h-72 overflow-y-auto pr-1">
      ${questionsHtml}
    </div>

    <div class="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-white/5 text-xs">
      <span class="text-[10px] font-mono text-zinc-500">ID: ${escapeHtml(qData.id || '')}</span>
      <div class="flex items-center space-x-2">
        <button type="button"
          onclick="submitQuestionAnswers(true)"
          class="px-3 py-1.5 rounded-lg bg-zinc-900 hover:bg-zinc-800 text-zinc-400 hover:text-white border border-zinc-700 transition font-mono text-xs">
          Skip (Use Recommended)
        </button>
        <button type="button"
          onclick="submitQuestionAnswers(false)"
          class="px-4 py-1.5 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 font-semibold transition text-xs flex items-center space-x-1.5 shadow-lg">
          <i data-lucide="check" class="w-3.5 h-3.5"></i>
          <span>Submit Answers &amp; Continue</span>
        </button>
      </div>
    </div>
  `;

  container.classList.remove('hidden');
  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons({ root: container });
  }
}

async function submitQuestionAnswers(skipped = false) {
  const container = document.getElementById('question-approval-modal');
  if (!container || !activeQuestionData) {
    hideQuestionCard();
    return;
  }

  let formattedAnswers = '';
  if (skipped) {
    formattedAnswers = 'Skipped: Proceed with recommended options.';
  } else {
    const questions = Array.isArray(activeQuestionData.questions) ? activeQuestionData.questions : [];
    const lines = [];
    questions.forEach((q, qIdx) => {
      const checked = Array.from(container.querySelectorAll(`input[name="question_opt_${qIdx}"]:checked`)).map(el => el.value);
      const writeIn = (document.getElementById(`question_writein_${qIdx}`)?.value || '').trim();
      let answerParts = [];
      if (checked.length > 0) answerParts.push(checked.join(', '));
      if (writeIn) answerParts.push(`Custom note: ${writeIn}`);
      if (answerParts.length === 0) answerParts.push('(No selection made)');
      lines.push(`${q.question}\nAnswer: ${answerParts.join(' | ')}`);
    });
    formattedAnswers = lines.join('\n\n');
  }

  hideQuestionCard();

  try {
    const resp = await fetch(`${API_BASE}/api/harness/question/answer`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        answers: formattedAnswers,
        skipped: Boolean(skipped)
      })
    });
    if (resp.ok) {
      showToast(skipped ? 'Questions skipped (using recommended)' : 'Answers submitted', 'info');
    } else {
      const err = await resp.json().catch(() => ({}));
      showToast(`Submitting answers failed: ${err.error || resp.statusText}`, 'error');
    }
  } catch (err) {
    console.error('Failed submitting question answers:', err);
    showToast(`Question error: ${err.message}`, 'error');
  }
}

