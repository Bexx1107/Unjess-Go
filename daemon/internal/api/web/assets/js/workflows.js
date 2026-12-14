// -------------------------------------------------------------------------
// 4. WORKFLOWS RENDER & CRUD
// -------------------------------------------------------------------------
function renderWorkflows() {
  const container = document.getElementById('workflows-list-container');
  const countBadge = document.getElementById('nav-workflows-count');
  if (countBadge) countBadge.textContent = String(state.workflows.length);
  if (!container) return;
  container.innerHTML = '';

  state.workflows.forEach(wf => {
    const card = document.createElement('div');
    card.className = 'bg-unjessCard border border-unjessBorder rounded-xl p-4 space-y-3 hover:border-slate-600 transition';

    const stepsList = Array.isArray(wf.steps) ? wf.steps : [];
    const toolsList = Array.isArray(wf.tools) ? wf.tools : [];

    card.innerHTML = `
      <div class="flex items-start justify-between gap-4">
        <div class="space-y-1 min-w-0">
          <div class="flex items-center space-x-2 flex-wrap">
            <i data-lucide="${escapeHtml(wf.icon || 'git-fork')}" class="w-4 h-4 text-unjessEmerald"></i>
            <h4 class="font-semibold text-white text-sm">${escapeHtml(wf.title)}</h4>
            <span class="text-[10px] bg-slate-800 text-unjessCyan border border-white/5 px-2 py-0.5 rounded font-mono">${escapeHtml(wf.category || 'Workflow')}</span>
          </div>
          <p class="text-xs text-slate-400 leading-relaxed">${escapeHtml(wf.description)}</p>
        </div>

        <div class="flex items-center space-x-2 flex-shrink-0">
          <button class="btn-inspect-wf px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-xs font-medium transition flex items-center space-x-1">
            <i data-lucide="sliders" class="w-3.5 h-3.5"></i>
            <span>Inspect / Edit</span>
          </button>
          <button class="btn-run-wf px-3 py-1.5 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 text-xs font-semibold transition flex items-center space-x-1">
            <i data-lucide="play" class="w-3.5 h-3.5"></i>
            <span>Run Workflow</span>
          </button>
        </div>
      </div>

      <!-- Transparent Steps & Prompt Preview -->
      <div class="bg-[#09090b] border border-unjessBorder rounded-lg p-3 space-y-2 text-[11px]">
        <div class="flex items-center justify-between text-slate-400">
          <span class="font-semibold uppercase tracking-wider text-[10px] text-slate-500">Workflow Steps & Tools</span>
          <div class="flex items-center space-x-1 flex-wrap">
            ${toolsList.map(t => `<span class="px-1.5 py-0.2 rounded bg-slate-900 border border-white/5 font-mono text-[10px] text-slate-400">${escapeHtml(t)}</span>`).join('')}
          </div>
        </div>
        <ol class="list-decimal list-inside space-y-1 text-slate-300 font-mono">
          ${stepsList.map(s => `<li>${escapeHtml(s)}</li>`).join('')}
        </ol>
        <div class="pt-1 border-t border-white/5 text-slate-400 font-mono truncate">
          <span class="text-slate-500">Prompt:</span> ${escapeHtml(wf.prompt)}
        </div>
      </div>
    `;

    card.querySelector('.btn-inspect-wf')?.addEventListener('click', () => openWorkflowModal(wf));
    card.querySelector('.btn-run-wf')?.addEventListener('click', () => runQuickPrompt(wf.prompt));
    container.appendChild(card);
  });

  lucide.createIcons();
}

function openWorkflowModal(wf = null) {
  document.getElementById('wf-modal-header-title').textContent = wf ? `Edit Workflow: ${wf.title}` : 'Create New Workflow';
  document.getElementById('wf-input-id').value = wf ? wf.id : '';
  document.getElementById('wf-input-title').value = wf ? wf.title : '';
  document.getElementById('wf-input-category').value = wf ? (wf.category || 'Custom') : 'Custom';
  document.getElementById('wf-input-desc').value = wf ? (wf.description || '') : '';
  document.getElementById('wf-input-steps').value = wf && Array.isArray(wf.steps) ? wf.steps.join('\n') : '';
  document.getElementById('wf-input-tools').value = wf && Array.isArray(wf.tools) ? wf.tools.join(', ') : 'read_file, write_file, edit_file, grep_search, run_command';
  document.getElementById('wf-input-prompt').value = wf ? (wf.prompt || '') : '';

  const delBtn = document.getElementById('wf-modal-delete-btn');
  if (delBtn) delBtn.style.visibility = wf ? 'visible' : 'hidden';

  document.getElementById('workflow-modal').classList.remove('hidden');
  lucide.createIcons();
}

function closeWorkflowModal() {
  document.getElementById('workflow-modal').classList.add('hidden');
}

async function saveWorkflowFromModal(runImmediately = false) {
  const id = document.getElementById('wf-input-id').value.trim();
  const title = document.getElementById('wf-input-title').value.trim();
  const category = document.getElementById('wf-input-category').value.trim() || 'Custom';
  const description = document.getElementById('wf-input-desc').value.trim();
  const steps = document.getElementById('wf-input-steps').value.split('\n').map(s => s.trim()).filter(Boolean);
  const tools = document.getElementById('wf-input-tools').value.split(',').map(s => s.trim()).filter(Boolean);
  const promptText = document.getElementById('wf-input-prompt').value.trim();

  if (!title || !promptText) {
    alert('Please provide both a Workflow Title and a Prompt Template.');
    return;
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/workflows`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id, title, category, description, steps, tools, prompt: promptText })
    });
    if (resp.ok) {
      const data = await resp.json();
      state.workflows = data.workflows || state.workflows;
      renderWorkflows();
    }
  } catch (e) {}

  closeWorkflowModal();
  if (runImmediately) {
    runQuickPrompt(promptText);
  }
}

async function deleteCurrentWorkflow() {
  const id = document.getElementById('wf-input-id').value.trim();
  if (!id) return;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workflows/${id}`, { method: 'DELETE' });
    if (resp.ok) {
      const data = await resp.json();
      state.workflows = data.workflows || [];
      renderWorkflows();
    }
  } catch (e) {}
  closeWorkflowModal();
}

