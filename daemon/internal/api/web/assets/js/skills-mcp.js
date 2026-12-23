// -------------------------------------------------------------------------
// SKILLS LIBRARY (Update Checker, Conflict Diff, Link Repo) & MCP LAZY/EAGER
// -------------------------------------------------------------------------

function _notifyToast(message, type = 'info') {
  if (typeof showToast === 'function') {
    showToast(message, type);
  }
}

function _safeHref(url) {
  const clean = String(url || '').trim();
  if (typeof isSafeHttpUrl === 'function') {
    return isSafeHttpUrl(clean) ? clean : '';
  }
  return /^https?:\/\/\S+/i.test(clean) ? clean : '';
}

function _skillSlug(skill) {
  if (!skill) return '';
  return String(skill.slug || skill.name || '').trim();
}

function _shortCommit(sha) {
  const s = String(sha || '').trim();
  return s ? s.slice(0, 7) : '';
}

function _getSkillUpdateEntry(skill) {
  if (!skill) return null;
  const map = state.skillUpdatesBySlug || {};
  return map[_skillSlug(skill)] || map[skill.name] || null;
}

function _isSkillUpdatable(skill, upd) {
  if (upd && typeof upd.updatable === 'boolean') return upd.updatable;
  if (typeof skill?.updatable === 'boolean') return skill.updatable;
  return Boolean(skill?.repo_url && _safeHref(skill.repo_url));
}

function _countAvailableSkillUpdates() {
  const map = state.skillUpdatesBySlug || {};
  const seen = new Set();
  let count = 0;
  (Array.isArray(state.skills) ? state.skills : []).forEach(sk => {
    const slug = _skillSlug(sk);
    if (!slug || seen.has(slug)) return;
    seen.add(slug);
    const upd = _getSkillUpdateEntry(sk);
    if (upd && upd.has_update) count++;
  });
  return count;
}

function ensureSkillsToolbarControls() {
  const subtab = document.getElementById('settings-subtab-skills');
  if (!subtab) return;

  // Add updatable / has-updates / local-modified filter options dynamically
  const scopeFilter = document.getElementById('skills-scope-filter');
  if (scopeFilter && !scopeFilter.querySelector('option[value="has-updates"]')) {
    const extraOpts = [
      { value: 'has-updates', label: 'Has Updates' },
      { value: 'updatable', label: 'Updatable (GitHub)' },
      { value: 'modified', label: 'Local Changes' },
      { value: 'untracked', label: 'Untracked / Local' },
    ];
    extraOpts.forEach(opt => {
      const o = document.createElement('option');
      o.value = opt.value;
      o.textContent = opt.label;
      scopeFilter.appendChild(o);
    });
  }

  // Inject Check Updates & Update All buttons right beside Reload Skills
  const reloadBtn = subtab.querySelector('button[onclick="loadSkillsList()"]');
  if (reloadBtn && !document.getElementById('skills-update-toolbar')) {
    const parent = reloadBtn.parentElement;
    if (!parent) return;
    const toolbar = document.createElement('div');
    toolbar.id = 'skills-update-toolbar';
    toolbar.className = 'flex items-center flex-wrap gap-2';

    const checkBtn = document.createElement('button');
    checkBtn.id = 'btn-check-skill-updates';
    checkBtn.type = 'button';
    checkBtn.className = 'skill-toolbar-btn px-2.5 py-1 rounded-lg text-[11px] font-mono transition flex items-center space-x-1.5 cursor-pointer';
    checkBtn.innerHTML = '<i data-lucide="refresh-cw" class="w-3 h-3"></i><span id="btn-check-skill-updates-text">Check Updates</span>';
    checkBtn.addEventListener('click', () => checkSkillUpdates());

    const updateAllBtn = document.createElement('button');
    updateAllBtn.id = 'btn-update-all-skills';
    updateAllBtn.type = 'button';
    updateAllBtn.className = 'skill-toolbar-btn-primary hidden px-2.5 py-1 rounded-lg text-[11px] font-semibold transition flex items-center space-x-1.5 cursor-pointer';
    updateAllBtn.innerHTML = '<i data-lucide="download" class="w-3 h-3"></i><span id="btn-update-all-skills-text">Update All</span>';
    updateAllBtn.addEventListener('click', () => updateAllSkills(false));

    parent.insertBefore(toolbar, reloadBtn);
    toolbar.appendChild(checkBtn);
    toolbar.appendChild(updateAllBtn);
    toolbar.appendChild(reloadBtn);
  }

  syncSkillsUpdateToolbar();
}

function syncSkillsUpdateToolbar() {
  const count = _countAvailableSkillUpdates();
  const updateAllBtn = document.getElementById('btn-update-all-skills');
  const updateAllText = document.getElementById('btn-update-all-skills-text');
  if (updateAllBtn) {
    updateAllBtn.classList.toggle('hidden', count === 0);
  }
  if (updateAllText) {
    updateAllText.textContent = count > 0 ? `Update All (${count})` : 'Update All';
  }
}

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

  ensureSkillsToolbarControls();

  try {
    const ws = state.activeWorkspace ? `?workspace=${encodeURIComponent(state.activeWorkspace)}` : '';
    const res = await apiFetch(`/api/harness/skills${ws}`);
    if (res.ok && res.data) {
      state.skills = Array.isArray(res.data.skills) ? res.data.skills : [];
    }
  } catch (e) {
    console.warn('Failed to load skills:', e);
  }

  const count = state.skills.length;
  const countBadge = document.getElementById('badge-skills-count');
  if (countBadge) countBadge.textContent = String(count);
  const inspCount = document.getElementById('inspector-skills-count');
  if (inspCount) inspCount.textContent = `${count} loaded`;

  syncSkillsUpdateToolbar();
  renderSkillsGrid();
}

async function checkSkillUpdates(slug = '') {
  if (state.skillUpdateCheckLoading) return;
  ensureSkillsToolbarControls();
  state.skillUpdateCheckLoading = true;

  const btn = document.getElementById('btn-check-skill-updates');
  const btnText = document.getElementById('btn-check-skill-updates-text');
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3 h-3 animate-spin"></i><span id="btn-check-skill-updates-text">Checking...</span>';
    lucide.createIcons({ root: btn });
  } else if (btnText) {
    btnText.textContent = 'Checking...';
  }

  try {
    const body = {};
    if (slug) body.slug = slug;
    if (state.activeWorkspace) body.workspace = state.activeWorkspace;
    const res = await apiFetch('/api/harness/skills/check-updates', {
      method: 'POST',
      body
    });
    if (!res.ok) {
      _notifyToast(`Failed to check skill updates: ${res.error}`, 'error');
      return;
    }
    const list = Array.isArray(res.data?.updates) ? res.data.updates : [];
    if (!slug) state.skillUpdatesBySlug = {};
    let updatesCount = 0;
    let errCount = 0;
    list.forEach(item => {
      if (!item) return;
      const key = String(item.slug || item.name || '').trim();
      if (!key) return;
      state.skillUpdatesBySlug[key] = item;
      if (item.name && item.name !== key) state.skillUpdatesBySlug[item.name] = item;
      if (item.has_update) updatesCount++;
      if (item.error) errCount++;
    });

    syncSkillsUpdateToolbar();
    renderSkillsGrid();

    if (updatesCount > 0) {
      _notifyToast(`${updatesCount} skill update${updatesCount === 1 ? '' : 's'} available${errCount ? ` (${errCount} check errors)` : ''}.`, 'success');
    } else if (errCount > 0) {
      _notifyToast(`Checked ${list.length} skill(s) — ${errCount} could not be checked.`, 'info');
    } else {
      _notifyToast(`All checked skills are up to date (${list.length} inspected).`, 'info');
    }
  } catch (e) {
    _notifyToast(`Error checking updates: ${e.message}`, 'error');
  } finally {
    state.skillUpdateCheckLoading = false;
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<i data-lucide="refresh-cw" class="w-3 h-3"></i><span id="btn-check-skill-updates-text">Check Updates</span>';
      lucide.createIcons({ root: btn });
    }
  }
}
window.checkSkillUpdates = checkSkillUpdates;

async function updateSkillBySlug(slug, force = false, confirmScripts = false) {
  if (!slug) return;
  const triggerBtn = document.querySelector(`[data-skill-update-btn="${CSS.escape ? CSS.escape(slug) : slug}"]`);
  const origHtml = triggerBtn ? triggerBtn.innerHTML : '';
  if (triggerBtn) {
    triggerBtn.disabled = true;
    triggerBtn.innerHTML = '<i data-lucide="loader-2" class="w-3 h-3 animate-spin"></i><span>Updating...</span>';
    lucide.createIcons({ root: triggerBtn });
  }

  try {
    const body = { slug, force: Boolean(force) };
    if (confirmScripts) body.confirm_scripts = true;
    if (state.activeWorkspace) body.workspace = state.activeWorkspace;

    const res = await apiFetch('/api/harness/skills/update', {
      method: 'POST',
      body
    });

    if (res.status === 409) {
      openSkillConflictModal(res.data || {}, slug);
      return;
    }
    if (!res.ok) {
      _notifyToast(`Update failed for "${slug}": ${res.error}`, 'error');
      return;
    }

    const updatedSkill = res.data?.result?.skill || res.data?.skill || null;
    if (state.skillUpdatesBySlug && state.skillUpdatesBySlug[slug]) {
      state.skillUpdatesBySlug[slug] = {
        ...state.skillUpdatesBySlug[slug],
        has_update: false,
        local_modified: false,
        current_commit: res.data?.result?.new_commit || res.data?.result?.commit || updatedSkill?.commit || state.skillUpdatesBySlug[slug].remote_commit || ''
      };
    }
    _notifyToast(`Updated skill "${slug}" successfully (backup kept).`, 'success');
    await loadSkillsList();
    if (document.getElementById('skill-modal') && !document.getElementById('skill-modal').classList.contains('hidden')) {
      const openOrig = document.getElementById('skill-input-original-name')?.value?.trim();
      const refreshed = (state.skills || []).find(s => _skillSlug(s) === slug || s.name === openOrig);
      if (refreshed) openSkillModal(refreshed);
    }
  } catch (e) {
    _notifyToast(`Error updating skill "${slug}": ${e.message}`, 'error');
  } finally {
    if (triggerBtn) {
      triggerBtn.disabled = false;
      triggerBtn.innerHTML = origHtml;
      lucide.createIcons({ root: triggerBtn });
    }
  }
}
window.updateSkillBySlug = updateSkillBySlug;

async function updateAllSkills(force = false) {
  const btn = document.getElementById('btn-update-all-skills');
  const origHtml = btn ? btn.innerHTML : '';
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3 h-3 animate-spin"></i><span>Updating...</span>';
    lucide.createIcons({ root: btn });
  }

  try {
    const body = { force: Boolean(force) };
    if (state.activeWorkspace) body.workspace = state.activeWorkspace;
    const res = await apiFetch('/api/harness/skills/update-all', {
      method: 'POST',
      body
    });
    if (!res.ok) {
      _notifyToast(`Update All failed: ${res.error}`, 'error');
      return;
    }

    const results = Array.isArray(res.data?.results) ? res.data.results : [];
    const updated = [];
    const conflicts = [];
    const failed = [];
    results.forEach(r => {
      if (!r) return;
      const s = r.slug || r.name || 'skill';
      if (r.status === 'conflict' || r.local_modified || r.conflict) {
        conflicts.push(r);
      } else if (r.status === 'error' || r.error) {
        failed.push(r);
      } else if (r.status === 'updated' || r.updated || r.status === 'ok') {
        updated.push(s);
        if (state.skillUpdatesBySlug && state.skillUpdatesBySlug[s]) {
          state.skillUpdatesBySlug[s].has_update = false;
          state.skillUpdatesBySlug[s].local_modified = false;
        }
      }
    });

    const summaryParts = [];
    if (updated.length > 0) summaryParts.push(`${updated.length} updated`);
    if (conflicts.length > 0) summaryParts.push(`${conflicts.length} conflict${conflicts.length === 1 ? '' : 's'} skipped`);
    if (failed.length > 0) summaryParts.push(`${failed.length} failed`);
    _notifyToast(
      summaryParts.length > 0 ? `Update All: ${summaryParts.join(', ')}.` : 'No skills required updating.',
      failed.length > 0 ? 'error' : (conflicts.length > 0 ? 'info' : 'success')
    );

    await loadSkillsList();
    if (conflicts.length === 1) {
      const c = conflicts[0];
      openSkillConflictModal(c, c.slug || c.name || '');
    }
  } catch (e) {
    _notifyToast(`Update All error: ${e.message}`, 'error');
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = origHtml;
      syncSkillsUpdateToolbar();
      lucide.createIcons({ root: btn });
    }
  }
}
window.updateAllSkills = updateAllSkills;

function closeSkillConflictModal() {
  document.getElementById('skill-conflict-modal')?.remove();
}
window.closeSkillConflictModal = closeSkillConflictModal;

function openSkillConflictModal(conflict, fallbackSlug = '') {
  closeSkillConflictModal();
  const slug = String(conflict.slug || fallbackSlug || '').trim();
  const modified = Array.isArray(conflict.modified_files) ? conflict.modified_files : [];
  const added = Array.isArray(conflict.added_files) ? conflict.added_files : [];
  const removed = Array.isArray(conflict.removed_files) ? conflict.removed_files : [];
  const scriptsChanged = Array.isArray(conflict.scripts_changed)
    ? conflict.scripts_changed
    : [...modified, ...added].filter(f => /(^|\/)scripts\//i.test(String(f || '')));
  const summary = String(conflict.summary || conflict.error || 'Local changes conflict with the incoming upstream update.');

  const renderList = (label, files, cls) => {
    if (!files || files.length === 0) return '';
    return `
      <div class="space-y-1">
        <div class="text-[10.5px] font-semibold uppercase tracking-wider ${cls}">${escapeHtml(label)} (${files.length})</div>
        <div class="skill-diff-file-list">
          ${files.map(f => `<div class="skill-diff-file-row">${escapeHtml(String(f))}</div>`).join('')}
        </div>
      </div>
    `;
  };

  const backdrop = document.createElement('div');
  backdrop.id = 'skill-conflict-modal';
  backdrop.className = 'fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/75';
  backdrop.innerHTML = `
    <div class="skill-dialog-sheet w-full max-w-lg max-h-[85vh] flex flex-col overflow-hidden">
      <div class="h-12 px-5 flex items-center justify-between border-b border-unjessBorder">
        <div class="flex items-center space-x-2 min-w-0">
          <i data-lucide="alert-triangle" class="w-4 h-4 text-amber-400 flex-shrink-0"></i>
          <span class="text-xs font-semibold truncate">Update Conflict: ${escapeHtml(slug)}</span>
        </div>
        <button type="button" id="btn-skill-conflict-close" class="p-1 rounded hover:bg-white/10 text-zinc-400 hover:text-white"><i data-lucide="x" class="w-4 h-4"></i></button>
      </div>
      <div class="flex-1 overflow-y-auto p-5 space-y-3 text-xs">
        <p class="leading-relaxed" style="color:var(--fg-secondary);">${escapeHtml(summary)}</p>
        ${scriptsChanged.length > 0 ? `
          <div class="skill-scripts-warning">
            <i data-lucide="shield" class="w-4 h-4 flex-shrink-0"></i>
            <div>
              <div class="font-semibold">Executable scripts changed (${scriptsChanged.length})</div>
              <div class="text-[11px] opacity-90 mt-0.5">Review incoming script changes carefully before forcing an update: ${escapeHtml(scriptsChanged.slice(0, 6).join(', '))}${scriptsChanged.length > 6 ? '…' : ''}</div>
            </div>
          </div>
        ` : ''}
        ${renderList('Modified Files', modified, 'text-amber-400')}
        ${renderList('Added Files', added, 'text-emerald-400')}
        ${renderList('Removed Files', removed, 'text-red-400')}
        ${(!modified.length && !added.length && !removed.length) ? `<div class="skill-diff-file-list"><div class="skill-diff-file-row">Local directory hash differs from recorded upstream metadata.</div></div>` : ''}
        <p class="text-[11px]" style="color:var(--fg-muted);">Forcing the update saves a backup copy of your current directory under <code class="font-mono">~/.unjess/backups/skills/</code> before replacing it.</p>
      </div>
      <div class="px-5 py-3.5 border-t border-unjessBorder flex items-center justify-end gap-2">
        <button type="button" id="btn-skill-conflict-cancel" class="skill-dialog-btn-secondary">Cancel</button>
        <button type="button" id="btn-skill-conflict-force" class="skill-dialog-btn-danger">Force Update (backup kept)</button>
      </div>
    </div>
  `;
  document.body.appendChild(backdrop);

  const onKey = (ev) => {
    if (ev.key === 'Escape') {
      document.removeEventListener('keydown', onKey);
      closeSkillConflictModal();
    }
  };
  document.addEventListener('keydown', onKey);
  backdrop.addEventListener('click', (e) => { if (e.target === backdrop) closeSkillConflictModal(); });
  backdrop.querySelector('#btn-skill-conflict-close')?.addEventListener('click', closeSkillConflictModal);
  backdrop.querySelector('#btn-skill-conflict-cancel')?.addEventListener('click', closeSkillConflictModal);
  backdrop.querySelector('#btn-skill-conflict-force')?.addEventListener('click', async () => {
    document.removeEventListener('keydown', onKey);
    closeSkillConflictModal();
    await updateSkillBySlug(slug, true, true);
  });
  lucide.createIcons({ root: backdrop });
}
window.openSkillConflictModal = openSkillConflictModal;

function closeLinkSkillRepoModal() {
  document.getElementById('skill-link-repo-modal')?.remove();
}
window.closeLinkSkillRepoModal = closeLinkSkillRepoModal;

function openLinkSkillRepoModal(skill) {
  closeLinkSkillRepoModal();
  const slug = _skillSlug(skill);
  const backdrop = document.createElement('div');
  backdrop.id = 'skill-link-repo-modal';
  backdrop.className = 'fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/75';
  backdrop.innerHTML = `
    <div class="skill-dialog-sheet w-full max-w-md overflow-hidden flex flex-col">
      <div class="h-12 px-5 flex items-center justify-between border-b border-unjessBorder">
        <div class="flex items-center space-x-2 min-w-0">
          <i data-lucide="github" class="w-4 h-4 flex-shrink-0"></i>
          <span class="text-xs font-semibold truncate">Link Repo: ${escapeHtml(skill?.name || slug)}</span>
        </div>
        <button type="button" id="btn-link-repo-close" class="p-1 rounded hover:bg-white/10 text-zinc-400 hover:text-white"><i data-lucide="x" class="w-4 h-4"></i></button>
      </div>
      <form id="form-link-skill-repo" class="p-5 space-y-3 text-xs">
        <p class="text-[11px] leading-relaxed" style="color:var(--fg-secondary);">Attach an upstream GitHub repository URL so Unjess can check and safely update this skill.</p>
        <div>
          <label class="block mb-1 font-medium" style="color:var(--fg-secondary);">GitHub Repository URL</label>
          <input id="link-repo-url-input" type="text" required value="${escapeHtml(skill?.repo_url || '')}" placeholder="https://github.com/owner/repo" class="w-full font-mono text-xs select-text" />
        </div>
        <div class="grid grid-cols-2 gap-2.5">
          <div>
            <label class="block mb-1 font-medium" style="color:var(--fg-secondary);">Subpath (optional)</label>
            <input id="link-repo-subpath-input" type="text" value="${escapeHtml(skill?.subpath || '')}" placeholder="skills/my-skill" class="w-full font-mono text-xs select-text" />
          </div>
          <div>
            <label class="block mb-1 font-medium" style="color:var(--fg-secondary);">Branch / Ref (optional)</label>
            <input id="link-repo-ref-input" type="text" value="${escapeHtml(skill?.ref || skill?.branch || '')}" placeholder="main" class="w-full font-mono text-xs select-text" />
          </div>
        </div>
        <div class="flex items-center justify-end gap-2 pt-2">
          <button type="button" id="btn-link-repo-cancel" class="skill-dialog-btn-secondary">Cancel</button>
          <button type="submit" id="btn-link-repo-submit" class="skill-dialog-btn-primary">Link Repository</button>
        </div>
      </form>
    </div>
  `;
  document.body.appendChild(backdrop);

  backdrop.addEventListener('click', (e) => { if (e.target === backdrop) closeLinkSkillRepoModal(); });
  backdrop.querySelector('#btn-link-repo-close')?.addEventListener('click', closeLinkSkillRepoModal);
  backdrop.querySelector('#btn-link-repo-cancel')?.addEventListener('click', closeLinkSkillRepoModal);
  backdrop.querySelector('#form-link-skill-repo')?.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const repoUrl = backdrop.querySelector('#link-repo-url-input')?.value.trim() || '';
    const subpath = backdrop.querySelector('#link-repo-subpath-input')?.value.trim() || '';
    const ref = backdrop.querySelector('#link-repo-ref-input')?.value.trim() || '';
    if (!_safeHref(repoUrl)) {
      _notifyToast('Please enter a valid http:// or https:// repository URL.', 'error');
      return;
    }
    const submitBtn = backdrop.querySelector('#btn-link-repo-submit');
    if (submitBtn) { submitBtn.disabled = true; submitBtn.textContent = 'Linking...'; }
    try {
      const body = { slug, repo_url: repoUrl };
      if (subpath) body.subpath = subpath;
      if (ref) body.ref = ref;
      if (state.activeWorkspace) body.workspace = state.activeWorkspace;
      const res = await apiFetch('/api/harness/skills/link-repo', { method: 'POST', body });
      if (!res.ok) {
        _notifyToast(`Failed to link repository: ${res.error}`, 'error');
        if (submitBtn) { submitBtn.disabled = false; submitBtn.textContent = 'Link Repository'; }
        return;
      }
      closeLinkSkillRepoModal();
      _notifyToast(`Linked "${slug}" to ${repoUrl}. Checking for updates...`, 'success');
      await loadSkillsList();
      await checkSkillUpdates(slug);
    } catch (e) {
      _notifyToast(`Error linking repository: ${e.message}`, 'error');
      if (submitBtn) { submitBtn.disabled = false; submitBtn.textContent = 'Link Repository'; }
    }
  });
  setTimeout(() => backdrop.querySelector('#link-repo-url-input')?.focus(), 40);
  lucide.createIcons({ root: backdrop });
}
window.openLinkSkillRepoModal = openLinkSkillRepoModal;

function renderSkillsGrid() {
  const container = document.getElementById('skills-grid-container');
  if (!container) return;

  ensureSkillsToolbarControls();

  const allSkills = Array.isArray(state.skills) ? state.skills : [];
  const query = (document.getElementById('skills-search-input')?.value || '').trim().toLowerCase();
  const scopeFilter = (document.getElementById('skills-scope-filter')?.value || 'all').toLowerCase();
  const sortBy = (document.getElementById('skills-sort-select')?.value || 'name-asc').toLowerCase();

  const clearBtn = document.getElementById('skills-search-clear');
  if (clearBtn) clearBtn.classList.toggle('hidden', !query);

  const filtered = allSkills.filter(skill => {
    if (!skill) return false;
    const upd = _getSkillUpdateEntry(skill);
    const scopeVal = String(skill.scope || 'global').toLowerCase();
    const isUpdatable = _isSkillUpdatable(skill, upd);
    const isModified = Boolean(skill.local_modified || upd?.local_modified);
    const isUntracked = Boolean(upd?.untracked || !skill.repo_url);

    if (scopeFilter === 'global' || scopeFilter === 'workspace') {
      if (scopeVal !== scopeFilter) return false;
    } else if (scopeFilter === 'has-updates') {
      if (!upd?.has_update) return false;
    } else if (scopeFilter === 'updatable') {
      if (!isUpdatable) return false;
    } else if (scopeFilter === 'modified') {
      if (!isModified) return false;
    } else if (scopeFilter === 'untracked') {
      if (!isUntracked) return false;
    }

    if (!query) return true;
    const triggersStr = Array.isArray(skill.triggers) ? skill.triggers.join(' ') : '';
    const haystack = `${skill.name || ''} ${skill.slug || ''} ${skill.description || ''} ${triggersStr} ${skill.scope || ''} ${skill.repo_url || ''}`.toLowerCase();
    return haystack.includes(query);
  });

  const scopeRank = (sk) => (String(sk.scope || '').toLowerCase() === 'workspace' ? 0 : 1);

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
        <p class="text-xs text-slate-500">Create a custom skill or install one from any GitHub skill repository URL above.</p>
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
        <p class="text-xs text-slate-500">No skills matched "${escapeHtml(query)}" in the selected filter.</p>
      </div>
    `;
    lucide.createIcons({ root: container });
    return;
  }

  container.innerHTML = '';
  const frag = document.createDocumentFragment();
  filtered.forEach(skill => {
    const slug = _skillSlug(skill);
    const triggers = Array.isArray(skill.triggers) ? skill.triggers : [];
    const upd = _getSkillUpdateEntry(skill);
    const safeRepoUrl = _safeHref(skill.repo_url);
    const isUpdatable = _isSkillUpdatable(skill, upd);
    const isModified = Boolean(skill.local_modified || upd?.local_modified);
    const isUntracked = Boolean(upd?.untracked || !skill.repo_url);
    const hasUpdate = Boolean(upd?.has_update);
    const shortSha = _shortCommit(skill.commit || upd?.current_commit);
    const remoteSha = _shortCommit(upd?.remote_commit);

    const statusBadges = [];
    if (shortSha) {
      statusBadges.push(`<span class="skill-meta-pill" title="Installed commit ${escapeHtml(skill.commit || upd?.current_commit || '')}">@${escapeHtml(shortSha)}</span>`);
    }
    if (hasUpdate) {
      statusBadges.push(`<span class="skill-status-pill is-update" title="Remote commit ${escapeHtml(upd?.remote_commit || '')}">Update${remoteSha ? ` → ${escapeHtml(remoteSha)}` : ' available'}</span>`);
    } else if (upd && isUpdatable && !upd.error) {
      statusBadges.push(`<span class="skill-status-pill is-ok">Up to date</span>`);
    }
    if (isModified) {
      statusBadges.push(`<span class="skill-status-pill is-warn" title="Local files differ from recorded upstream manifest">Local changes</span>`);
    }
    if (upd && upd.error) {
      statusBadges.push(`<span class="skill-status-pill is-danger" title="${escapeHtml(upd.error)}">Check error</span>`);
    }
    if (isUntracked) {
      statusBadges.push(`<span class="skill-meta-pill" title="No upstream GitHub repository linked">Untracked</span>`);
    }

    const card = document.createElement('div');
    card.className = 'bg-slate-900/60 border border-unjessBorder hover:border-slate-600 rounded-xl p-4 flex flex-col justify-between space-y-3 transition group';

    card.innerHTML = `
      <div class="space-y-2.5">
        <div class="flex items-start justify-between gap-2">
          <div class="flex items-center space-x-2.5 min-w-0 pr-1">
            <div class="w-8 h-8 rounded-lg bg-slate-800 border border-white/5 text-unjessEmerald flex items-center justify-center flex-shrink-0">
              <i data-lucide="sparkles" class="w-4 h-4"></i>
            </div>
            <div class="min-w-0">
              <div class="flex items-center space-x-2">
                <h4 class="font-bold text-white text-xs truncate font-mono">${escapeHtml(skill.name)}</h4>
              </div>
              <div class="text-[10px] text-slate-400 truncate">${escapeHtml(skill.scope || 'global')} scope${skill.source_type ? ` · ${escapeHtml(skill.source_type)}` : ''}</div>
            </div>
          </div>
          <span class="px-2 py-0.5 rounded-full text-[10px] font-mono bg-slate-800 text-slate-400 flex-shrink-0">
            ${skill.scope === 'workspace' ? 'Workspace' : 'Global'}
          </span>
        </div>

        <p class="text-xs text-slate-300 line-clamp-2 leading-relaxed">
          ${escapeHtml(skill.description || 'Custom reusable workflow skill for Unjess.')}
        </p>

        ${statusBadges.length > 0 ? `<div class="flex items-center flex-wrap gap-1">${statusBadges.join('')}</div>` : ''}

        ${triggers.length > 0 ? `
          <div class="flex items-center flex-wrap gap-1 pt-0.5">
            ${triggers.slice(0, 4).map(t => `<span class="px-1.5 py-0.5 rounded bg-slate-950/70 border border-white/5 font-mono text-[10px] text-slate-400">#${escapeHtml(t)}</span>`).join('')}
            ${triggers.length > 4 ? `<span class="text-[10px] text-slate-500 font-mono">+${triggers.length - 4}</span>` : ''}
          </div>
        ` : ''}

        ${safeRepoUrl ? `
          <div class="text-[10px] font-mono text-cyan-400 truncate">
            <a href="${escapeHtml(safeRepoUrl)}" target="_blank" rel="noopener noreferrer" class="hover:underline flex items-center space-x-1" onclick="event.stopPropagation()">
              <i data-lucide="github" class="w-3 h-3 flex-shrink-0"></i>
              <span class="truncate">${escapeHtml(safeRepoUrl.replace(/^https?:\/\/github\.com\//i, ''))}</span>
            </a>
          </div>
        ` : ''}
      </div>

      <div class="pt-3 border-t border-unjessBorder/60 flex items-center justify-between gap-2 flex-wrap">
        <div class="flex items-center gap-1.5 flex-wrap">
          <button type="button" class="btn-use-skill px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px] font-medium transition flex items-center space-x-1">
            <i data-lucide="message-square" class="w-3 h-3 text-unjessCyan"></i>
            <span>Use in Chat</span>
          </button>
          ${isUpdatable ? `
            <button type="button" data-skill-update-btn="${escapeHtml(slug)}" class="btn-update-skill px-2 py-1 rounded-lg text-[11px] font-medium transition flex items-center space-x-1 ${hasUpdate ? 'is-highlighted' : ''}" title="${hasUpdate ? 'Install upstream update' : 'Re-check and update from GitHub'}">
              <i data-lucide="download" class="w-3 h-3"></i>
              <span>${hasUpdate ? 'Update Now' : 'Update'}</span>
            </button>
          ` : ''}
          ${isUntracked ? `
            <button type="button" class="btn-link-repo px-2 py-1 rounded-lg text-[11px] font-medium transition flex items-center space-x-1 skill-toolbar-btn" title="Link an upstream GitHub repository URL for future updates">
              <i data-lucide="github" class="w-3 h-3"></i>
              <span>Link Repo</span>
            </button>
          ` : ''}
        </div>
        <div class="flex items-center space-x-1">
          <button type="button" class="btn-edit-skill px-2 py-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-white text-[11px] transition" title="Inspect / Edit SKILL.md">
            <i data-lucide="edit-3" class="w-3.5 h-3.5"></i>
          </button>
          <button type="button" class="btn-delete-skill p-1 rounded-lg hover:bg-red-950/60 text-slate-500 hover:text-red-400 text-[11px] transition" title="Delete skill">
            <i data-lucide="trash-2" class="w-3.5 h-3.5"></i>
          </button>
        </div>
      </div>
    `;

    card.querySelector('.btn-use-skill')?.addEventListener('click', (e) => {
      e.stopPropagation();
      useSkillInChat(skill.name);
    });
    card.querySelector('.btn-update-skill')?.addEventListener('click', (e) => {
      e.stopPropagation();
      updateSkillBySlug(slug, false);
    });
    card.querySelector('.btn-link-repo')?.addEventListener('click', (e) => {
      e.stopPropagation();
      openLinkSkillRepoModal(skill);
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
    nameInput.readOnly = false;
  }
  if (scopeSelect) scopeSelect.value = skill ? (skill.scope || 'global') : 'global';
  if (descInput) descInput.value = skill ? (skill.description || '') : '';
  if (triggersInput) triggersInput.value = skill && Array.isArray(skill.triggers) ? skill.triggers.join(', ') : '';
  if (repoInput) repoInput.value = skill ? (skill.repo_url || '') : '';
  if (instructionsInput) instructionsInput.value = skill ? (skill.body || skill.instructions || '') : '';

  if (delBtn) delBtn.style.visibility = skill ? 'visible' : 'hidden';
  if (useBtn) useBtn.style.visibility = skill ? 'visible' : 'hidden';

  // Render read-only origin metadata strip inside skill modal dynamically
  const modalBody = instructionsInput?.closest('.overflow-y-auto');
  let metaStrip = document.getElementById('skill-modal-origin-strip');
  if (modalBody && skill) {
    if (!metaStrip) {
      metaStrip = document.createElement('div');
      metaStrip.id = 'skill-modal-origin-strip';
      modalBody.insertBefore(metaStrip, modalBody.firstChild);
    }
    const upd = _getSkillUpdateEntry(skill);
    const parts = [];
    parts.push(`<span>Source: <strong>${escapeHtml(skill.source_type || (skill.repo_url ? 'github' : 'local'))}</strong></span>`);
    if (skill.ref || skill.branch) parts.push(`<span>Ref: <strong class="font-mono">${escapeHtml(skill.ref || skill.branch)}</strong></span>`);
    if (skill.subpath) parts.push(`<span>Subpath: <strong class="font-mono">${escapeHtml(skill.subpath)}</strong></span>`);
    if (skill.commit) parts.push(`<span>Commit: <strong class="font-mono">${escapeHtml(_shortCommit(skill.commit))}</strong></span>`);
    if (skill.updated_at) parts.push(`<span>Updated: <strong>${escapeHtml(String(skill.updated_at).slice(0, 10))}</strong></span>`);
    if (skill.local_modified || upd?.local_modified) parts.push(`<span class="skill-status-pill is-warn">Local changes</span>`);
    if (skill.has_sidecar) parts.push(`<span class="skill-meta-pill">Sidecar tracked</span>`);
    metaStrip.className = 'skill-origin-strip';
    metaStrip.innerHTML = parts.join('');
  } else if (metaStrip) {
    metaStrip.remove();
  }

  document.getElementById('skill-modal')?.classList.remove('hidden');
  lucide.createIcons();
}

function closeSkillModal() {
  document.getElementById('skill-modal')?.classList.add('hidden');
}

async function saveSkillFromModal() {
  const originalName = document.getElementById('skill-input-original-name')?.value.trim() || '';
  const name = document.getElementById('skill-input-name')?.value.trim();
  const scope = document.getElementById('skill-input-scope')?.value || 'global';
  const description = document.getElementById('skill-input-desc')?.value.trim();
  const triggersStr = document.getElementById('skill-input-triggers')?.value.trim();
  const repoUrl = document.getElementById('skill-input-repo')?.value.trim();
  const instructions = document.getElementById('skill-input-instructions')?.value.trim();

  if (!name) {
    _notifyToast('Please specify a skill name (e.g. my-custom-skill).', 'info');
    return;
  }

  const triggers = triggersStr ? triggersStr.split(',').map(s => s.trim()).filter(Boolean) : [];

  try {
    const res = await apiFetch('/api/harness/skills', {
      method: 'POST',
      body: {
        name,
        original_name: originalName || undefined,
        scope,
        description,
        triggers,
        repo_url: repoUrl,
        instructions,
        workspace: state.activeWorkspace || undefined
      }
    });
    if (res.ok) {
      closeSkillModal();
      _notifyToast(`Saved skill "${name}".`, 'success');
      await loadSkillsList();
    } else {
      _notifyToast(`Failed to save skill: ${res.error}`, 'error');
    }
  } catch (e) {
    _notifyToast(`Error: ${e.message}`, 'error');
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
    const res = await apiFetch(`/api/harness/skills?name=${encodeURIComponent(name)}`, {
      method: 'DELETE'
    });
    if (res.ok) {
      _notifyToast(`Deleted skill "${name}".`, 'info');
      await loadSkillsList();
    } else {
      _notifyToast(`Could not delete skill: ${res.error}`, 'error');
    }
  } catch (e) {
    _notifyToast(`Error: ${e.message}`, 'error');
  }
}

async function installGithubSkillFromInput() {
  const input = document.getElementById('skill-github-url-input') || document.getElementById('input-install-github-skill');
  const btn = document.getElementById('btn-install-github-skill');
  const repoUrl = (input?.value || '').trim();
  if (!repoUrl) {
    _notifyToast('Please enter a GitHub repository or SKILL.md URL.', 'info');
    input?.focus();
    return;
  }

  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Installing...</span>';
    lucide.createIcons();
  }

  try {
    const res = await apiFetch('/api/harness/skills/install-github', {
      method: 'POST',
      body: { url: repoUrl, repo_url: repoUrl }
    });
    const data = res.data || {};
    if (res.ok && (data.success || data.status === 'ok')) {
      if (input) input.value = '';
      const installedNames = (Array.isArray(data.installed) && data.installed.length > 0)
        ? data.installed.join(', ')
        : (data.skill?.name || 'Skill');
      _notifyToast(`Installed skill(s): ${installedNames}`, 'success');
      await loadSkillsList();
    } else {
      _notifyToast(`Installation failed: ${data.error || res.error || 'Check repository URL'}`, 'error');
    }
  } catch (e) {
    _notifyToast(`Installation error: ${e.message}`, 'error');
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<i data-lucide="download-cloud" class="w-3.5 h-3.5"></i><span>Install</span>';
      lucide.createIcons();
    }
  }
}

// -------------------------------------------------------------------------
// MCP Server Management (with Lazy / Eager Mode & Tool Summaries)
// -------------------------------------------------------------------------
async function loadMcpServers() {
  const container = document.getElementById('mcp-servers-container');
  if (!container) return;

  const summaryByName = {};
  const [mcpRes, sumRes] = await Promise.all([
    apiFetch('/api/harness/mcp').catch(() => ({ ok: false, data: null })),
    apiFetch('/api/harness/mcp/summaries').catch(() => ({ ok: false, data: null }))
  ]);

  if (mcpRes.ok && mcpRes.data) {
    state.mcpServers = Array.isArray(mcpRes.data.servers) ? mcpRes.data.servers : [];
  }
  if (sumRes.ok && sumRes.data && Array.isArray(sumRes.data.servers)) {
    state.mcpSummaries = sumRes.data.servers;
    sumRes.data.servers.forEach(item => {
      if (item && item.name) summaryByName[item.name] = item;
    });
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
        <p class="text-xs text-slate-500">Click "Add MCP Server" above or add server entries to ~/.unjess/mcp.json.</p>
      </div>
    `;
    lucide.createIcons();
    return;
  }

  container.innerHTML = '';
  state.mcpServers.forEach(srv => {
    const sum = summaryByName[srv.name] || null;
    const isHttp = Boolean(srv.url || (srv.command && (srv.command.startsWith('http://') || srv.command.startsWith('https://'))));
    const endpointUrl = srv.url || (isHttp ? srv.command : '');
    const isEnabled = srv.enabled !== false;
    const isEager = Boolean(sum && typeof sum.eager === 'boolean' ? sum.eager : srv.eager);
    const toolCount = sum ? Number(sum.tool_count || 0) : null;
    const connected = sum && typeof sum.connected === 'boolean' ? sum.connected : null;
    const serverSummary = sum && sum.summary ? String(sum.summary) : '';
    const argsStr = Array.isArray(srv.args) ? srv.args.join(' ') : (srv.args || '');
    const envKeys = srv.env ? Object.keys(srv.env) : [];
    const hasAuth = Boolean(
      (srv.headers && (srv.headers.Authorization || srv.headers.authorization)) ||
      (srv.env && (srv.env.Authorization || srv.env.authorization || srv.env.MCP_AUTH_TOKEN))
    );

    const card = document.createElement('div');
    card.className = 'bg-slate-900/60 border border-unjessBorder hover:border-slate-600 rounded-xl p-4 flex flex-col justify-between space-y-3 transition group';

    card.innerHTML = `
      <div class="space-y-3">
        <div class="flex items-start justify-between gap-2">
          <div class="flex items-center space-x-2.5 min-w-0 pr-2">
            <div class="w-9 h-9 rounded-xl bg-slate-800 border border-white/5 text-slate-300 flex items-center justify-center flex-shrink-0">
              <i data-lucide="server" class="w-4 h-4"></i>
            </div>
            <div class="min-w-0">
              <div class="flex items-center flex-wrap gap-1.5">
                <h4 class="font-bold text-white text-sm font-mono truncate">${escapeHtml(srv.name)}</h4>
                ${isHttp ? '<span class="px-1.5 py-0.5 rounded text-[9px] font-bold bg-zinc-800 text-zinc-200 border border-zinc-600 tracking-wider">HTTP MCP</span>' : ''}
                ${toolCount !== null ? `<span class="skill-meta-pill">${toolCount} tool${toolCount === 1 ? '' : 's'}</span>` : ''}
                ${connected === true ? '<span class="skill-status-pill is-ok">Connected</span>' : (connected === false ? '<span class="skill-meta-pill">Disconnected</span>' : '')}
              </div>
              <p class="text-[11px] text-slate-400 font-mono truncate">${isHttp ? escapeHtml(endpointUrl) : `${escapeHtml(srv.command || '')} ${escapeHtml(argsStr)}`}</p>
            </div>
          </div>

          <div class="flex items-center gap-2 flex-shrink-0">
            <button type="button"
              class="btn-toggle-mcp-eager mcp-mode-pill ${isEager ? 'is-eager' : 'is-lazy'}"
              title="${isEager ? 'Eager: injects all tool schemas into every turn prompt. Click to switch to Lazy.' : 'Lazy (default): discovers tools on demand via mcp_search without bloating context'}">
              ${isEager ? 'Eager' : 'Lazy'}
            </button>
            <div class="tool-switch cursor-pointer p-0.5" title="${isEnabled ? 'Server enabled' : 'Server disabled'}">
              <div class="w-7 h-3.5 rounded-full p-0.5 switch-track ${isEnabled ? 'bg-zinc-200' : 'bg-slate-700'}">
                <div class="w-2.5 h-2.5 rounded-full ${isEnabled ? 'bg-zinc-950' : 'bg-white'} switch-thumb transform ${isEnabled ? 'translate-x-3.5' : 'translate-x-0'}"></div>
              </div>
            </div>
          </div>
        </div>

        ${serverSummary ? `<p class="text-[11px] leading-relaxed" style="color:var(--fg-secondary);">${escapeHtml(serverSummary)}</p>` : ''}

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
              <span class="text-slate-500">cmd:</span> <strong class="text-slate-200">${escapeHtml(srv.command || '')}</strong>
            </div>
            <div class="truncate text-slate-400">
              <span class="text-slate-500">args:</span> <span class="text-slate-300">${escapeHtml(argsStr) || '(none)'}</span>
            </div>
            ${envKeys.length > 0 ? `
              <div class="truncate text-slate-400 sm:col-span-2">
                <span class="text-slate-500">env:</span> <span class="text-zinc-300">${escapeHtml(envKeys.join(', '))}</span>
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

      <div class="pt-2 border-t border-unjessBorder/60 flex items-center justify-between text-xs gap-2 flex-wrap">
        <span class="text-[11px] text-slate-500 font-mono">
          ${isEnabled
            ? `<span class="text-emerald-400">● Active</span> · ${isEager ? 'Eager schemas in every prompt' : 'Lazy via mcp_search'}`
            : '<span class="text-slate-500">○ Disabled</span>'}
        </span>
        <div class="flex items-center space-x-2">
          <button type="button" class="btn-edit-mcp px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 text-[11px] font-medium transition flex items-center space-x-1">
            <i data-lucide="settings-2" class="w-3.5 h-3.5 text-slate-400"></i>
            <span>Configure</span>
          </button>
          <button type="button" class="btn-delete-mcp p-1 rounded-lg hover:bg-red-950/60 text-slate-500 hover:text-red-400 text-[11px] transition" title="Delete MCP Server">
            <i data-lucide="trash-2" class="w-3.5 h-3.5"></i>
          </button>
        </div>
      </div>
    `;

    card.querySelector('.btn-toggle-mcp-eager')?.addEventListener('click', (e) => {
      e.stopPropagation();
      toggleMcpServerEager(srv.name, !isEager);
    });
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

async function toggleMcpServerEager(name, eager) {
  try {
    const res = await apiFetch('/api/harness/mcp/eager', {
      method: 'POST',
      body: { name, eager: Boolean(eager) }
    });
    if (!res.ok) {
      _notifyToast(`Failed to toggle Lazy/Eager mode for "${name}": ${res.error}`, 'error');
      return;
    }
    _notifyToast(
      eager
        ? `"${name}" switched to Eager mode (schemas injected every turn).`
        : `"${name}" switched to Lazy mode (discovered on demand via mcp_search).`,
      'success'
    );
    await loadMcpServers();
  } catch (e) {
    _notifyToast(`Error updating MCP mode: ${e.message}`, 'error');
  }
}
window.toggleMcpServerEager = toggleMcpServerEager;

async function toggleMcpServer(name, enabled) {
  const srv = state.mcpServers.find(s => s.name === name);
  if (!srv) return;

  const updated = { ...srv, enabled, eager: Boolean(srv.eager) };
  try {
    const res = await apiFetch('/api/harness/mcp', {
      method: 'POST',
      body: updated
    });
    if (res.ok) {
      await loadMcpServers();
    } else {
      _notifyToast(`Failed to update MCP server: ${res.error}`, 'error');
    }
  } catch (e) {
    _notifyToast(`Error: ${e.message}`, 'error');
  }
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
    nameInput.readOnly = false;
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

  // Dynamically inject Eager toggle checkbox inside #mcp-modal so saving preserves eager mode
  let eagerInput = document.getElementById('mcp-input-eager');
  if (!eagerInput && enabledInput?.parentElement?.parentElement) {
    const row = document.createElement('div');
    row.className = 'flex items-start space-x-2 pt-1';
    row.innerHTML = `
      <input id="mcp-input-eager" type="checkbox" class="rounded border-slate-700 bg-slate-900 text-zinc-300 focus:ring-0 mt-0.5">
      <label for="mcp-input-eager" class="text-slate-300 font-medium select-none cursor-pointer leading-snug">
        Eager tool injection <span class="font-normal text-slate-400">(unchecked = Lazy default: discovers tools on demand via <code class="font-mono">mcp_search</code> without bloating context)</span>
      </label>
    `;
    enabledInput.parentElement.parentElement.appendChild(row);
    eagerInput = document.getElementById('mcp-input-eager');
  }
  if (eagerInput) eagerInput.checked = Boolean(srv?.eager);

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
  const eager = Boolean(document.getElementById('mcp-input-eager')?.checked);

  if (!name || !command) {
    _notifyToast('Please enter both a Server Name and Command or URL.', 'info');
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
    enabled,
    eager
  };

  if (isHttp) {
    if (env.Authorization || env.authorization) {
      payload.headers = { Authorization: env.Authorization || env.authorization };
    }
  }

  try {
    const res = await apiFetch('/api/harness/mcp', {
      method: 'POST',
      body: payload
    });
    if (res.ok) {
      closeMcpModal();
      _notifyToast(`Saved MCP server "${name}".`, 'success');
      await loadMcpServers();
    } else {
      _notifyToast(`Failed to save MCP server: ${res.error}`, 'error');
    }
  } catch (e) {
    _notifyToast(`Error: ${e.message}`, 'error');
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
    const res = await apiFetch(`/api/harness/mcp/${encodeURIComponent(name)}`, {
      method: 'DELETE'
    });
    if (res.ok) {
      _notifyToast(`Deleted MCP server "${name}".`, 'info');
      await loadMcpServers();
    } else {
      _notifyToast(`Could not delete server: ${res.error}`, 'error');
    }
  } catch (e) {
    _notifyToast(`Error: ${e.message}`, 'error');
  }
}

async function refreshMcpTools() {
  const btn = document.getElementById('btn-refresh-mcp') || document.getElementById('btn-refresh-mcp-tools');
  const statusEl = document.getElementById('mcp-refresh-status');
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Refreshing...</span>';
    lucide.createIcons();
  }

  try {
    const res = await apiFetch('/api/harness/mcp/refresh', { method: 'POST' });
    if (res.ok) {
      const count = res.data?.tools_count ?? 0;
      await loadMcpServers();
      if (statusEl) statusEl.textContent = `${count} tools discovered`;
      _notifyToast(`MCP Tools refreshed! Discovered: ${count} tools.`, 'success');
    } else {
      _notifyToast(`MCP refresh failed: ${res.error}`, 'error');
    }
  } catch (e) {
    _notifyToast(`MCP refresh error: ${e.message}`, 'error');
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = '<i data-lucide="refresh-cw" class="w-3.5 h-3.5"></i><span>Test & Refresh Tools</span>';
      lucide.createIcons();
    }
  }
}
