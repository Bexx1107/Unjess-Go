function clearSkillsSearch() {
  const inp = document.getElementById('skills-search-input');
  if (inp) {
    inp.value = '';
    inp.focus();
  }
  renderSkillsGrid();
}

async function loadSkillsList() {
  const container = document.getElementById('skills-grid-container');
  if (!container) return;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/skills`);
    if (resp.ok) {
      const data = await resp.json();
      state.skills = data.skills || [];
    }
  } catch (e) {
    console.warn('Failed to load skills:', e);
  }

  const count = state.skills.length;
  const countBadge = document.getElementById('badge-skills-count');
  if (countBadge) countBadge.textContent = String(count);
  const inspCount = document.getElementById('inspector-skills-count');
  if (inspCount) inspCount.textContent = `${count} loaded`;

  renderSkillsGrid();
}

function renderSkillsGrid() {
  const container = document.getElementById('skills-grid-container');
  if (!container) return;

  const allSkills = Array.isArray(state.skills) ? state.skills : [];
  const query = (document.getElementById('skills-search-input')?.value || '').trim().toLowerCase();
  const scopeFilter = (document.getElementById('skills-scope-filter')?.value || 'all').toLowerCase();
  const sortBy = (document.getElementById('skills-sort-select')?.value || 'name-asc').toLowerCase();

  const clearBtn = document.getElementById('skills-search-clear');
  if (clearBtn) clearBtn.classList.toggle('hidden', !query);

  const isPreinstalledSkill = (sk) =>
    sk.scope === 'preinstalled' ||
    sk.name === 'reverse-engineer-anything' ||
    (Array.isArray(sk.triggers) && sk.triggers.includes('reverse engineer'));

  const filtered = allSkills.filter(skill => {
    if (!skill) return false;
    const pre = isPreinstalledSkill(skill);
    const scopeVal = pre ? 'preinstalled' : String(skill.scope || 'global').toLowerCase();
    if (scopeFilter !== 'all' && scopeVal !== scopeFilter) return false;
    if (!query) return true;
    const triggersStr = Array.isArray(skill.triggers) ? skill.triggers.join(' ') : '';
    const haystack = `${skill.name || ''} ${skill.description || ''} ${triggersStr} ${skill.scope || ''} ${skill.repo || ''}`.toLowerCase();
    return haystack.includes(query);
  });

  const scopeRank = (sk) => {
    if (String(sk.scope || '').toLowerCase() === 'workspace') return 0;
    if (isPreinstalledSkill(sk)) return 1;
    return 2;
  };

  filtered.sort((a, b) => {
    const na = String(a.name || '').toLowerCase();
    const nb = String(b.name || '').toLowerCase();
    if (sortBy === 'name-desc') return nb.localeCompare(na);
    if (sortBy === 'scope') {
      const d = scopeRank(a) - scopeRank(b);
      return d !== 0 ? d : na.localeCompare(nb);
    }
    if (sortBy === 'triggers') {
      const ta = Array.isArray(a.triggers) ? a.triggers.length : 0;
      const tb = Array.isArray(b.triggers) ? b.triggers.length : 0;
      return tb !== ta ? tb - ta : na.localeCompare(nb);
    }
    return na.localeCompare(nb);
  });

  const countEl = document.getElementById('skills-filtered-count');
  if (countEl) {
    countEl.textContent = (query || scopeFilter !== 'all')
      ? `(${filtered.length} of ${allSkills.length})`
      : (allSkills.length > 0 ? `(${allSkills.length})` : '');
  }

  if (allSkills.length === 0) {
    container.innerHTML = `
      <div class="col-span-full p-8 text-center bg-slate-900/40 border border-unjessBorder rounded-xl space-y-2">
        <i data-lucide="sparkles" class="w-8 h-8 text-slate-500 mx-auto"></i>
        <div class="text-sm font-semibold text-slate-300">No skills found</div>
        <p class="text-xs text-slate-500">Create a new skill or install from GitHub (e.g. https://github.com/morluto/rea)</p>
      </div>
    `;
    lucide.createIcons({ root: container });
    return;
  }

  if (filtered.length === 0) {
    container.innerHTML = `
      <div class="col-span-full p-8 text-center bg-slate-900/40 border border-unjessBorder rounded-xl space-y-2">
        <i data-lucide="search" class="w-7 h-7 text-slate-500 mx-auto"></i>
        <div class="text-sm font-semibold text-slate-300">No matching skills</div>
        <p class="text-xs text-slate-500">No skills matched "${escapeHtml(query)}" in the selected scope.</p>
      </div>
    `;
    lucide.createIcons({ root: container });
    return;
  }

  container.innerHTML = '';
  const frag = document.createDocumentFragment();
  filtered.forEach(skill => {
    const isREA = skill.name === 'reverse-engineer-anything' || (skill.triggers && skill.triggers.includes('reverse engineer'));
    const triggers = Array.isArray(skill.triggers) ? skill.triggers : [];

    const card = document.createElement('div');
    card.className = `bg-slate-900/60 border rounded-xl p-4 flex flex-col justify-between space-y-3 transition group ${
      isREA
        ? 'border-cyan-500/50 bg-gradient-to-b from-cyan-950/20 to-slate-900/80 hover:border-cyan-400 shadow-lg shadow-cyan-950/20'
        : 'border-unjessBorder hover:border-slate-600'
    }`;

    card.innerHTML = `
      <div class="space-y-2.5">
        <div class="flex items-start justify-between">
          <div class="flex items-center space-x-2.5 min-w-0 pr-2">
            <div class="w-8 h-8 rounded-lg ${isREA ? 'bg-cyan-500/20 border border-cyan-400/50 text-cyan-300' : 'bg-slate-800 border border-white/5 text-unjessEmerald'} flex items-center justify-center flex-shrink-0">
              <i data-lucide="${isREA ? 'cpu' : 'sparkles'}" class="w-4 h-4"></i>
            </div>
            <div class="min-w-0">
              <div class="flex items-center space-x-2">
                <h4 class="font-bold text-white text-xs truncate font-mono">${escapeHtml(skill.name)}</h4>
                ${isREA ? '<span class="px-1.5 py-0.5 rounded text-[9px] font-bold bg-cyan-900/60 text-cyan-300 border border-cyan-500/50 tracking-wider">PREINSTALLED</span>' : ''}
              </div>
              <div class="text-[10px] text-slate-400 truncate">${escapeHtml(skill.scope || 'global')} scope</div>
            </div>
          </div>
          <span class="px-2 py-0.5 rounded-full text-[10px] font-mono ${isREA ? 'bg-cyan-950 text-cyan-400 border border-cyan-800' : 'bg-slate-800 text-slate-400'} flex-shrink-0">
            ${isREA ? 'morluto/rea' : (skill.scope === 'workspace' ? 'Workspace' : 'Global')}
          </span>
        </div>

        <p class="text-xs text-slate-300 line-clamp-2 leading-relaxed">
          ${escapeHtml(skill.description || 'Custom reusable workflow skill for Unjess.')}
        </p>

        ${triggers.length > 0 ? `
          <div class="flex items-center flex-wrap gap-1 pt-1">
            ${triggers.slice(0, 4).map(t => `<span class="px-1.5 py-0.5 rounded bg-slate-950/70 border border-white/5 font-mono text-[10px] text-slate-400">#${escapeHtml(t)}</span>`).join('')}
            ${triggers.length > 4 ? `<span class="text-[10px] text-slate-500 font-mono">+${triggers.length - 4}</span>` : ''}
          </div>
        ` : ''}

        ${skill.repo ? `
          <div class="text-[10px] font-mono text-cyan-400 truncate">
            <a href="${escapeHtml(skill.repo)}" target="_blank" class="hover:underline flex items-center space-x-1" onclick="event.stopPropagation()">
              <i data-lucide="github" class="w-3 h-3"></i>
              <span>${escapeHtml(skill.repo.replace(/^https?:\/\/github\.com\//, ''))}</span>
            </a>
          </div>
        ` : ''}
      </div>

      <div class="pt-3 border-t border-unjessBorder/60 flex items-center justify-between">
        <button class="btn-use-skill px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px] font-medium transition flex items-center space-x-1">
          <i data-lucide="message-square" class="w-3 h-3 text-unjessCyan"></i>
          <span>Use in Chat</span>
        </button>
        <div class="flex items-center space-x-1">
          <button class="btn-edit-skill px-2 py-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white text-[11px] transition" title="Inspect / Edit SKILL.md">
            <i data-lucide="edit-3" class="w-3.5 h-3.5"></i>
          </button>
          <button class="btn-delete-skill p-1 rounded-lg hover:bg-red-950/60 text-slate-500 hover:text-red-400 text-[11px] transition" title="Delete skill">
            <i data-lucide="trash-2" class="w-3.5 h-3.5"></i>
          </button>
        </div>
      </div>
    `;

    card.querySelector('.btn-use-skill')?.addEventListener('click', (e) => {
      e.stopPropagation();
      useSkillInChat(skill.name);
    });
    card.querySelector('.btn-edit-skill')?.addEventListener('click', (e) => {
      e.stopPropagation();
      openSkillModal(skill);
    });
    card.querySelector('.btn-delete-skill')?.addEventListener('click', (e) => {
      e.stopPropagation();
      deleteSkillByName(skill.name);
    });

    frag.appendChild(card);
  });
  container.appendChild(frag);
  lucide.createIcons({ root: container });
}

function useSkillInChat(skillName) {
  if (!skillName) return;
  switchNavTab('chat');
  const textarea = document.getElementById('chat-input-textarea');
  if (textarea) {
    textarea.value = `Use the "${skillName}" skill to `;
    textarea.focus();
    const len = textarea.value.length;
    textarea.setSelectionRange(len, len);
  }
}

function useCurrentSkillInChat() {
  const name = document.getElementById('skill-input-name')?.value.trim();
  closeSkillModal();
  if (name) {
    useSkillInChat(name);
  }
}

function openSkillModal(skill = null) {
  const header = document.getElementById('skill-modal-header-title');
  const origNameInput = document.getElementById('skill-input-original-name');
  const nameInput = document.getElementById('skill-input-name');
  const scopeSelect = document.getElementById('skill-input-scope');
  const descInput = document.getElementById('skill-input-desc');
  const triggersInput = document.getElementById('skill-input-triggers');
  const repoInput = document.getElementById('skill-input-repo');
  const instructionsInput = document.getElementById('skill-input-instructions');
  const delBtn = document.getElementById('skill-modal-delete-btn');
  const useBtn = document.getElementById('skill-modal-use-btn');

  if (header) header.textContent = skill ? `Skill: ${skill.name}` : 'Create / Install New Skill';
  if (origNameInput) origNameInput.value = skill ? skill.name : '';
  if (nameInput) {
    nameInput.value = skill ? skill.name : '';
    nameInput.readOnly = Boolean(skill && skill.name === 'reverse-engineer-anything');
  }
  if (scopeSelect) scopeSelect.value = skill ? (skill.scope || 'global') : 'global';
  if (descInput) descInput.value = skill ? (skill.description || '') : '';
  if (triggersInput) triggersInput.value = skill && Array.isArray(skill.triggers) ? skill.triggers.join(', ') : '';
  if (repoInput) repoInput.value = skill ? (skill.repo || '') : '';
  if (instructionsInput) instructionsInput.value = skill ? (skill.body || skill.instructions || '') : '';

  if (delBtn) delBtn.style.visibility = skill ? 'visible' : 'hidden';
  if (useBtn) useBtn.style.visibility = skill ? 'visible' : 'hidden';

  document.getElementById('skill-modal')?.classList.remove('hidden');
  lucide.createIcons();
}

function closeSkillModal() {
  document.getElementById('skill-modal')?.classList.add('hidden');
}

async function saveSkillFromModal() {
  const name = document.getElementById('skill-input-name')?.value.trim();
  const scope = document.getElementById('skill-input-scope')?.value || 'global';
  const description = document.getElementById('skill-input-desc')?.value.trim();
  const triggersStr = document.getElementById('skill-input-triggers')?.value.trim();
  const repo = document.getElementById('skill-input-repo')?.value.trim();
  const instructions = document.getElementById('skill-input-instructions')?.value.trim();

  if (!name) {
    alert('Please specify a skill name (e.g. reverse-engineer-anything).');
    return;
  }

  const triggers = triggersStr ? triggersStr.split(',').map(s => s.trim()).filter(Boolean) : [];

  try {
    const resp = await fetch(`${API_BASE}/api/harness/skills`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name,
        scope,
        description,
        triggers,
        repo,
        instructions
      })
    });
    if (resp.ok) {
      closeSkillModal();
      await loadSkillsList();
    } else {
      const err = await resp.json().catch(() => ({}));
      alert(`Failed to save skill: ${err.error || resp.statusText}`);
    }
  } catch (e) {
    alert(`Error: ${e.message}`);
  }
}

async function deleteCurrentSkill() {
  const origName = document.getElementById('skill-input-original-name')?.value.trim() || document.getElementById('skill-input-name')?.value.trim();
  if (!origName) return;
  await deleteSkillByName(origName);
  closeSkillModal();
}

async function deleteSkillByName(name) {
  if (!name) return;
  if (!(await ceramicConfirm(`Are you sure you want to delete skill "${name}"?`, { title: 'Delete Skill', confirmText: 'Delete', danger: true }))) return;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/skills?name=${encodeURIComponent(name)}`, {
      method: 'DELETE'
    });
    if (resp.ok) {
      await loadSkillsList();
    } else {
      const err = await resp.json().catch(() => ({}));
      alert(`Could not delete skill: ${err.error || resp.statusText}`);
    }
  } catch (e) {
    alert(`Error: ${e.message}`);
  }
}

async function installGithubSkillFromInput() {
  const input = document.getElementById('skill-github-url-input') || document.getElementById('input-install-github-skill');
  const btn = document.getElementById('btn-install-github-skill');
  const repoUrl = (input?.value || '').trim() || 'https://github.com/morluto/rea';

  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Installing...</span>';
    lucide.createIcons();
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/skills/install-github`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ url: repoUrl, repo_url: repoUrl })
    });
    const data = await resp.json();
    if (resp.ok && (data.success || data.status === 'ok')) {
      if (input) input.value = '';
      const installedNames = (Array.isArray(data.installed) && data.installed.length > 0)
        ? data.installed.join(', ')
        : (data.skill?.name || 'Skill');
      if (typeof showToast === 'function') {
        showToast(`Installed skill(s): ${installedNames}`, 'success');
      } else {
        alert(`Skill "${installedNames}" successfully installed to ~/.unjess/skills!`);
      }
      await loadSkillsList();
    } else {
      if (typeof showToast === 'function') {
        showToast(`Installation failed: ${data.error || 'Check repository URL'}`, 'error');
      } else {
        alert(`Installation failed: ${data.error || 'Check repository URL'}`);
      }
    }
  } catch (e) {
    if (typeof showToast === 'function') {
      showToast(`Installation error: ${e.message}`, 'error');
    } else {
      alert(`Installation error: ${e.message}`);
    }
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<i data-lucide="download-cloud" class="w-3.5 h-3.5"></i><span>Install</span>';
      lucide.createIcons();
    }
  }
}

// MCP Server Management
async function loadMcpServers() {
  const container = document.getElementById('mcp-servers-container');
  if (!container) return;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/mcp`);
    if (resp.ok) {
      const data = await resp.json();
      state.mcpServers = data.servers || [];
    }
  } catch (e) {
    console.warn('Failed to load MCP servers:', e);
  }

  const count = state.mcpServers.length;
  const countBadge = document.getElementById('badge-mcp-count');
  if (countBadge) countBadge.textContent = String(count);
  const inspCount = document.getElementById('inspector-mcp-count');
  if (inspCount) inspCount.textContent = `${count} configured`;

  if (state.mcpServers.length === 0) {
    container.innerHTML = `
      <div class="p-8 text-center bg-slate-900/40 border border-unjessBorder rounded-xl space-y-2">
        <i data-lucide="server" class="w-8 h-8 text-slate-500 mx-auto"></i>
        <div class="text-sm font-semibold text-slate-300">No MCP Servers Configured</div>
        <p class="text-xs text-slate-500">Use one of the 1-click presets above (REA, Filesystem, GitHub, Fetch) or add a custom server.</p>
      </div>
    `;
    lucide.createIcons();
    return;
  }

  container.innerHTML = '';
  state.mcpServers.forEach(srv => {
    const isREA = srv.name === 'rea';
    const isHttp = Boolean(srv.url || (srv.command && (srv.command.startsWith('http://') || srv.command.startsWith('https://'))));
    const endpointUrl = srv.url || (isHttp ? srv.command : '');
    const isEnabled = srv.enabled !== false;
    const argsStr = Array.isArray(srv.args) ? srv.args.join(' ') : (srv.args || '');
    const envKeys = srv.env ? Object.keys(srv.env) : [];
    const hasAuth = Boolean(
      (srv.headers && (srv.headers.Authorization || srv.headers.authorization)) ||
      (srv.env && (srv.env.Authorization || srv.env.authorization || srv.env.MCP_AUTH_TOKEN))
    );

    const card = document.createElement('div');
    card.className = `bg-slate-900/60 border rounded-xl p-4 flex flex-col justify-between space-y-3 transition group ${
      isREA
        ? 'border-zinc-700 bg-slate-900/80 hover:border-zinc-500'
        : 'border-unjessBorder hover:border-slate-600'
    }`;

    card.innerHTML = `
      <div class="space-y-3">
        <div class="flex items-start justify-between">
          <div class="flex items-center space-x-2.5 min-w-0 pr-2">
            <div class="w-9 h-9 rounded-xl ${isREA ? 'bg-zinc-800 border border-zinc-700 text-zinc-200' : 'bg-slate-800 border border-white/5 text-slate-300'} flex items-center justify-center flex-shrink-0">
              <i data-lucide="server" class="w-4 h-4"></i>
            </div>
            <div class="min-w-0">
              <div class="flex items-center space-x-2">
                <h4 class="font-bold text-white text-sm font-mono truncate">${escapeHtml(srv.name)}</h4>
                ${isHttp ? '<span class="px-1.5 py-0.5 rounded text-[9px] font-bold bg-zinc-800 text-zinc-200 border border-zinc-600 tracking-wider">HTTP MCP</span>' : isREA ? '<span class="px-1.5 py-0.5 rounded text-[9px] font-bold bg-zinc-800 text-zinc-200 border border-zinc-600 tracking-wider">REA MCP</span>' : ''}
              </div>
              <p class="text-[11px] text-slate-400 font-mono truncate">${isHttp ? escapeHtml(endpointUrl) : `${escapeHtml(srv.command)} ${escapeHtml(argsStr)}`}</p>
            </div>
          </div>

          <div class="flex items-center space-x-2 flex-shrink-0">
            <div class="tool-switch cursor-pointer p-0.5" title="${isEnabled ? 'Server enabled' : 'Server disabled'}">
              <div class="w-7 h-3.5 rounded-full p-0.5 switch-track ${isEnabled ? 'bg-zinc-200' : 'bg-slate-700'}">
                <div class="w-2.5 h-2.5 rounded-full ${isEnabled ? 'bg-zinc-950' : 'bg-white'} switch-thumb transform ${isEnabled ? 'translate-x-3.5' : 'translate-x-0'}"></div>
              </div>
            </div>
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-2 text-[11px] font-mono bg-slate-950/60 p-2.5 rounded-lg border border-white/5">
          ${isHttp ? `
            <div class="truncate text-slate-400 sm:col-span-2">
              <span class="text-slate-500">url:</span> <strong class="text-sky-300 font-normal">${escapeHtml(endpointUrl)}</strong>
            </div>
            <div class="truncate text-slate-400 sm:col-span-2">
              <span class="text-slate-500">auth:</span> ${hasAuth ? '<span class="text-emerald-400 font-semibold">● Bearer Token Configured</span>' : '<span class="text-zinc-400">○ Token Required (Configure in API Keys)</span>'}
            </div>
          ` : `
            <div class="truncate text-slate-400">
              <span class="text-slate-500">cmd:</span> <strong class="text-slate-200">${escapeHtml(srv.command)}</strong>
            </div>
            <div class="truncate text-slate-400">
              <span class="text-slate-500">args:</span> <span class="text-slate-300">${escapeHtml(argsStr) || '(none)'}</span>
            </div>
            ${envKeys.length > 0 ? `
              <div class="truncate text-slate-400 sm:col-span-2">
                <span class="text-slate-500">env:</span> <span class="text-zinc-300">${envKeys.join(', ')}</span>
              </div>
            ` : ''}
            ${srv.cwd ? `
              <div class="truncate text-slate-400 sm:col-span-2">
                <span class="text-slate-500">cwd:</span> <span class="text-slate-400">${escapeHtml(srv.cwd)}</span>
              </div>
            ` : ''}
          `}
        </div>
      </div>

      <div class="pt-2 border-t border-unjessBorder/60 flex items-center justify-between text-xs">
        <span class="text-[11px] text-slate-500 font-mono">
          ${isEnabled ? '<span class="text-emerald-400">● Active</span> in agent turns' : '<span class="text-slate-500">○ Disabled</span>'}
        </span>
        <div class="flex items-center space-x-2">
          <button class="btn-edit-mcp px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px] font-medium transition flex items-center space-x-1">
            <i data-lucide="settings-2" class="w-3.5 h-3.5 text-slate-400"></i>
            <span>Configure</span>
          </button>
          <button class="btn-delete-mcp p-1 rounded-lg hover:bg-red-950/60 text-slate-500 hover:text-red-400 text-[11px] transition" title="Delete MCP Server">
            <i data-lucide="trash-2" class="w-3.5 h-3.5"></i>
          </button>
        </div>
      </div>
    `;

    card.querySelector('.tool-switch')?.addEventListener('click', (e) => {
      e.stopPropagation();
      toggleMcpServer(srv.name, !isEnabled);
    });
    card.querySelector('.btn-edit-mcp')?.addEventListener('click', (e) => {
      e.stopPropagation();
      openMcpModal(srv);
    });
    card.querySelector('.btn-delete-mcp')?.addEventListener('click', (e) => {
      e.stopPropagation();
      deleteMcpServer(srv.name);
    });

    container.appendChild(card);
  });

  lucide.createIcons();
}

async function toggleMcpServer(name, enabled) {
  const srv = state.mcpServers.find(s => s.name === name);
  if (!srv) return;

  const updated = { ...srv, enabled };
  try {
    const resp = await fetch(`${API_BASE}/api/harness/mcp`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(updated)
    });
    if (resp.ok) {
      await loadMcpServers();
    }
  } catch (e) {}
}

function addMcpPreset(key) {
  const presets = {
    rea: {
      name: 'rea',
      command: 'npx',
      args: ['-y', 'rea-agents@latest', 'mcp'],
      enabled: true,
      env: {},
      cwd: ''
    },
    filesystem: {
      name: 'filesystem',
      command: 'npx',
      args: ['-y', '@modelcontextprotocol/server-filesystem', '${workspaceRoot}'],
      enabled: true,
      env: {},
      cwd: ''
    },
    github: {
      name: 'github',
      command: 'npx',
      args: ['-y', '@modelcontextprotocol/server-github'],
      enabled: true,
      env: { GITHUB_PERSONAL_ACCESS_TOKEN: '' },
      cwd: ''
    },
    fetch: {
      name: 'fetch',
      command: 'uvx',
      args: ['mcp-server-fetch'],
      enabled: true,
      env: {},
      cwd: ''
    }
  };

  const preset = presets[key];
  if (!preset) return;

  openMcpModal(preset);
}

function openMcpModal(srv = null) {
  const header = document.getElementById('mcp-modal-header-title');
  const nameInput = document.getElementById('mcp-input-name');
  const cmdInput = document.getElementById('mcp-input-command');
  const argsInput = document.getElementById('mcp-input-args');
  const envInput = document.getElementById('mcp-input-env');
  const cwdInput = document.getElementById('mcp-input-cwd');
  const enabledInput = document.getElementById('mcp-input-enabled');
  const delBtn = document.getElementById('mcp-modal-delete-btn');

  if (header) header.textContent = srv ? `Configure MCP Server: ${srv.name}` : 'Add New MCP Server';
  if (nameInput) {
    nameInput.value = srv ? srv.name : '';
    nameInput.readOnly = Boolean(srv && srv.name === 'rea');
  }
  if (cmdInput) cmdInput.value = srv ? (srv.url || srv.command || 'npx') : 'npx';
  if (argsInput) {
    const a = srv ? (Array.isArray(srv.args) ? srv.args.join(' ') : (srv.args || '')) : '';
    argsInput.value = a;
  }
  if (envInput) {
    let envVal = '';
    if (srv && srv.headers && Object.keys(srv.headers).length > 0) {
      envVal = JSON.stringify(srv.headers, null, 2);
    } else if (srv && srv.env && Object.keys(srv.env).length > 0) {
      envVal = JSON.stringify(srv.env, null, 2);
    }
    envInput.value = envVal;
  }
  if (cwdInput) cwdInput.value = srv ? (srv.cwd || '') : '';
  if (enabledInput) enabledInput.checked = srv ? srv.enabled !== false : true;

  if (delBtn) delBtn.style.visibility = (srv && srv.name) ? 'visible' : 'hidden';

  document.getElementById('mcp-modal')?.classList.remove('hidden');
  lucide.createIcons();
}

function closeMcpModal() {
  document.getElementById('mcp-modal')?.classList.add('hidden');
}

async function saveMcpFromModal() {
  const name = document.getElementById('mcp-input-name')?.value.trim();
  const command = document.getElementById('mcp-input-command')?.value.trim();
  const argsStr = document.getElementById('mcp-input-args')?.value.trim();
  const envStr = document.getElementById('mcp-input-env')?.value.trim();
  const cwd = document.getElementById('mcp-input-cwd')?.value.trim();
  const enabled = Boolean(document.getElementById('mcp-input-enabled')?.checked);

  if (!name || !command) {
    alert('Please enter both a Server Name and Command or URL.');
    return;
  }

  let args = [];
  if (argsStr) {
    const matches = argsStr.match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g) || [];
    args = matches.map(m => m.replace(/^["']|["']$/g, ''));
  }

  let env = {};
  if (envStr) {
    try {
      env = JSON.parse(envStr);
    } catch {
      envStr.split('\n').forEach(line => {
        const idx = line.indexOf('=');
        if (idx > 0) {
          const k = line.slice(0, idx).trim();
          const v = line.slice(idx + 1).trim();
          if (k) env[k] = v;
        }
      });
    }
  }

  const isHttp = command.startsWith('http://') || command.startsWith('https://');
  const payload = {
    name,
    command,
    url: isHttp ? command : '',
    args,
    env,
    cwd,
    enabled
  };

  if (isHttp) {
    if (env.Authorization || env.authorization) {
      payload.headers = { Authorization: env.Authorization || env.authorization };
    }
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/mcp`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    if (resp.ok) {
      closeMcpModal();
      await loadMcpServers();
    } else {
      const err = await resp.json().catch(() => ({}));
      alert(`Failed to save MCP server: ${err.error || resp.statusText}`);
    }
  } catch (e) {
    alert(`Error: ${e.message}`);
  }
}

async function deleteCurrentMcpServer() {
  const name = document.getElementById('mcp-input-name')?.value.trim();
  if (!name) return;
  await deleteMcpServer(name);
  closeMcpModal();
}

async function deleteMcpServer(name) {
  if (!name) return;
  if (!(await ceramicConfirm(`Are you sure you want to delete MCP server "${name}"?`, { title: 'Delete MCP Server', confirmText: 'Delete', danger: true }))) return;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/mcp/${encodeURIComponent(name)}`, {
      method: 'DELETE'
    });
    if (resp.ok) {
      await loadMcpServers();
    } else {
      const err = await resp.json().catch(() => ({}));
      alert(`Could not delete server: ${err.error || resp.statusText}`);
    }
  } catch (e) {
    alert(`Error: ${e.message}`);
  }
}

async function refreshMcpTools() {
  const btn = document.getElementById('btn-refresh-mcp-tools');
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Refreshing...</span>';
    lucide.createIcons();
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/mcp/refresh`, { method: 'POST' });
    if (resp.ok) {
      const data = await resp.json();
      await loadMcpServers();
      alert(`MCP Tools refreshed successfully! Discovered: ${data.tools_count || 0} tools.`);
    }
  } catch (e) {
    console.warn(e);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<i data-lucide="refresh-cw" class="w-3.5 h-3.5"></i><span>Refresh Tools</span>';
      lucide.createIcons();
    }
  }
}

