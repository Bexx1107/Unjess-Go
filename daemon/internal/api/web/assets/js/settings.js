// -------------------------------------------------------------------------
// 11b. SETTINGS, SKILLS LIBRARY & MODEL CONTEXT PROTOCOL (MCP) ENGINE
// -------------------------------------------------------------------------
function togglePasswordVisibility(inputId) {
  const el = document.getElementById(inputId);
  if (!el) return;
  el.type = el.type === 'password' ? 'text' : 'password';
  const btn = el.parentElement?.querySelector('button');
  if (btn) {
    const iconName = el.type === 'password' ? 'eye' : 'eye-off';
    btn.innerHTML = `<i data-lucide="${iconName}" class="w-3.5 h-3.5"></i>`;
    if (window.renderCeramicIcons) window.renderCeramicIcons(btn);
    else if (window.lucide) lucide.createIcons();
  }
}

function switchSettingsSubTab(subTabId) {
  const subtabs = ['models', 'keys', 'skills', 'mcp', 'behavior', 'display', 'updates'];
  if (!subtabs.includes(subTabId)) subTabId = 'models';
  state.activeSettingsSubTab = subTabId;

  subtabs.forEach(id => {
    const btn = document.getElementById(`btn-settings-subtab-${id}`) || 
                document.getElementById(`settings-subtab-btn-${id}`) ||
                document.querySelector(`[data-settings-tab="${id}"]`);
    const tabEl = document.getElementById(`settings-subtab-${id}`) ||
                  document.getElementById(`settings-panel-${id}`);
    const isActive = id === subTabId;

    if (btn) {
      if (isActive) {
        btn.className = 'px-3 py-1.5 rounded-lg text-xs font-medium text-white bg-unjessCard border border-unjessBorder transition flex items-center space-x-1.5 flex-shrink-0 shadow-sm';
      } else {
        btn.className = 'px-3 py-1.5 rounded-lg text-xs font-medium text-slate-400 hover:text-white hover:bg-slate-800 transition flex items-center space-x-1.5 flex-shrink-0';
      }
    }
    if (tabEl) {
      tabEl.classList.toggle('hidden', !isActive);
    }
  });

  if (subTabId === 'skills') {
    loadSkillsList();
  } else if (subTabId === 'mcp') {
    loadMcpServers();
  } else if (subTabId === 'display') {
    loadNetworkInfo();
  } else if (subTabId === 'updates') {
    if (!state.updatesChecked) {
      checkForUpdates(true);
    }
  }
  lucide.createIcons();
}
window.switchSettingsSubtab = switchSettingsSubTab;

async function loadNetworkInfo() {
  try {
    const resp = await fetch(`${API_BASE}/api/harness/network-info`);
    if (!resp.ok) return;
    const info = await resp.json();
    const companionUrl = info.companion_url || `http://${window.location.hostname || '127.0.0.1'}:9757`;
    state.companionUrl = companionUrl;

    const urlText = document.getElementById('mobile-companion-url-text');
    if (urlText) urlText.textContent = companionUrl;
    const urlLink = document.getElementById('mobile-companion-link');
    if (urlLink) urlLink.href = companionUrl;

    // Render QR Code
    const qrImg = document.getElementById('mobile-qr-image');
    const qrLoading = document.getElementById('mobile-qr-loading');
    if (qrImg) {
      qrImg.onload = () => {
        if (qrLoading) qrLoading.classList.add('hidden');
      };
      qrImg.onerror = () => {
        if (qrLoading) qrLoading.classList.add('hidden');
      };
      if (info.qr_data_url) {
        qrImg.src = info.qr_data_url;
        if (qrLoading) qrLoading.classList.add('hidden');
      } else {
        const qrApiUrl = `https://api.qrserver.com/v1/create-qr-code/?size=160x160&margin=0&data=${encodeURIComponent(companionUrl)}`;
        qrImg.src = qrApiUrl;
      }
    }
  } catch (err) {
    console.warn('Failed to load network info:', err);
  }
}

function copyMobileUrl() {
  const url = state.companionUrl || document.getElementById('mobile-companion-url-text')?.textContent || window.location.href;
  navigator.clipboard.writeText(url).then(() => {
    const btnText = document.getElementById('copy-mobile-btn-text');
    if (btnText) {
      btnText.textContent = 'Copied!';
      setTimeout(() => { btnText.textContent = 'Copy Link'; }, 2000);
    }
  }).catch(() => {});
}

function applyAccentColor(_hex) {
  // Pack 04 Sculpted Matte Ceramic uses monochrome ceramic ink tokens (--fg / --primary-bg).
  document.documentElement.style.removeProperty('--unjess-accent');
}

function setAccentPreset(hex) {
  applyAccentColor(hex);
}

async function loadAllSettings() {
  try {
    const resp = await fetch(`${API_BASE}/api/studio/settings`);
    if (!resp.ok) return;
    const rawResp = await resp.json();
    const s = (rawResp && typeof rawResp.settings === 'object' && rawResp.settings !== null)
      ? { ...rawResp, ...rawResp.settings }
      : rawResp;
    const apiKeys = (s && typeof s.api_keys === 'object' && s.api_keys !== null) ? s.api_keys : {};

    // Model & Providers
    const rememberedModel = localStorage.getItem('unjess_last_selected_model') || s.default_model;
    if (rememberedModel) {
      state.selectedModel = rememberedModel;
      const modelSelect = document.getElementById('settings-default-model');
      if (modelSelect) modelSelect.value = rememberedModel;
    }
    const rememberedEffort = localStorage.getItem('unjess_reasoning_effort') || s.reasoning_effort || 'high';
    setReasoningEffort(rememberedEffort, false);
    if (Array.isArray(s.starred_models) && s.starred_models.length > 0) {
      const mergedStars = [...s.starred_models, ...(state.starredModels || [])].filter(Boolean);
      state.starredModels = Array.from(new Set(mergedStars));
      try { localStorage.setItem('unjess_starred_models', JSON.stringify(state.starredModels)); } catch (e) {}
      refreshModelMenuListsOnly();
      populateSelectDropdownsWithModels();
    } else if (Array.isArray(state.starredModels) && state.starredModels.length > 0) {
      fetch(`${API_BASE}/api/studio/settings`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ starred_models: state.starredModels })
      }).catch(() => {});
    }
    if (s.ollama_base_url !== undefined) {
      state.ollamaUrl = s.ollama_base_url || 'http://localhost:11434';
      const el = document.getElementById('settings-ollama-url');
      if (el) el.value = state.ollamaUrl;
    }
    const ollamaKeyVal = s.ollama_api_key || apiKeys['ollama-api'] || apiKeys['ollama'] || '';
    state.ollamaApiKey = ollamaKeyVal;
    const ollamaKeyEl = document.getElementById('settings-ollama-key');
    if (ollamaKeyEl) ollamaKeyEl.value = ollamaKeyVal;

    const setVal = (id, val) => {
      const el = document.getElementById(id);
      if (el && val !== undefined && val !== null) el.value = val;
    };
    const setChecked = (id, val) => {
      const el = document.getElementById(id);
      if (el && val !== undefined && val !== null) el.checked = Boolean(val);
    };

    state.selectedProvider = s.provider || 'ollama';
    setVal('settings-provider', s.provider || 'ollama');
    const provSelect = document.getElementById('settings-provider');
    if (provSelect && !provSelect.dataset.listenerAttached) {
      provSelect.dataset.listenerAttached = 'true';
      provSelect.addEventListener('change', (e) => {
        const newProv = e.target.value || 'ollama';
        state.selectedProvider = newProv;
        if (state.settings) state.settings.provider = newProv;
        const updatePayload = { provider: newProv };
        const currentObj = (state.models || []).find(m => m.id === state.selectedModel);
        const currentProv = currentObj ? normalizeProviderId(currentObj.provider, currentObj.provider_id) : '';
        if (currentProv !== newProv) {
          const firstMatch = (state.models || []).find(m => normalizeProviderId(m.provider, m.provider_id) === newProv);
          if (firstMatch) {
            updatePayload.default_model = firstMatch.id;
            setModel(firstMatch.id, false, newProv);
          }
        }
        fetch(`${API_BASE}/api/studio/settings`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(updatePayload)
        }).then(() => {
          fetchAndSyncModels();
        }).catch(() => {});
      });
    }

    setVal('settings-ollama-api-url', s.ollama_api_base_url || '');
    setVal('settings-lmstudio-url', s.lmstudio_base_url || '');
    setVal('settings-llamacpp-url', s.llamacpp_base_url || '');
    setVal('settings-kimi-url', s.kimi_base_url || '');
    setVal('settings-qwen-url', s.qwen_base_url || '');

    // API Keys (12 keys)
    setVal('settings-openai-key', s.openai_api_key || apiKeys['openai'] || '');
    setVal('settings-anthropic-key', s.anthropic_api_key || apiKeys['anthropic'] || '');
    setVal('settings-google-key', s.google_api_key || apiKeys['google'] || apiKeys['gemini'] || '');
    setVal('settings-groq-key', s.groq_api_key || apiKeys['groq'] || '');
    setVal('settings-openrouter-key', s.openrouter_api_key || apiKeys['openrouter'] || '');
    setVal('settings-mistral-key', s.mistral_api_key || apiKeys['mistral'] || '');
    setVal('settings-xai-key', s.xai_api_key || apiKeys['xai'] || '');
    setVal('settings-cerebras-key', s.cerebras_api_key || apiKeys['cerebras'] || '');
    setVal('settings-kimi-key', s.kimi_api_key || apiKeys['kimi'] || '');
    setVal('settings-qwen-key', s.qwen_api_key || apiKeys['qwen'] || '');

    // Agent Behavior & Execution
    setVal('settings-max-iterations', s.max_iterations !== undefined ? s.max_iterations : 200);
    setVal('settings-subagent-max-turns', s.subagent_max_turns !== undefined ? s.subagent_max_turns : 50);
    setVal('settings-command-timeout', s.command_timeout !== undefined ? s.command_timeout : 1200);
    setVal('settings-llm-timeout', s.llm_timeout !== undefined ? s.llm_timeout : 300);
    setVal('settings-planning-mode', s.planning_mode || 'auto');
    setVal('settings-context-override', s.context_window_override !== undefined ? s.context_window_override : 0);
    const savedAgentMode = localStorage.getItem('unjess_agent_mode');
    if (savedAgentMode === 'Duel') {
      state.agentMode = 'Duel';
      setChecked('settings-confirm-commands', false);
    } else if (savedAgentMode === 'Plan' || s.planning_mode === 'on') {
      state.agentMode = 'Plan';
      setChecked('settings-confirm-commands', false);
    } else if (savedAgentMode === 'Supervised' || savedAgentMode === 'Autonomous') {
      state.agentMode = savedAgentMode;
      setChecked('settings-confirm-commands', state.agentMode === 'Supervised');
    } else {
      const confirmCmd = (s.confirm_commands !== undefined) ? Boolean(s.confirm_commands) : false;
      setChecked('settings-confirm-commands', confirmCmd);
      if (typeof syncExecPolicyUI === 'function') syncExecPolicyUI(confirmCmd);
      state.agentMode = confirmCmd ? 'Supervised' : 'Autonomous';
    }
    applyAgentModeUI(state.agentMode, false);
    const strictSandbox = Boolean(s.strict_workspace_sandbox);
    setChecked('settings-strict-workspace-sandbox', strictSandbox);
    syncStrictSandboxUI(strictSandbox);
    setChecked('settings-enable-compaction', s.enable_compaction !== undefined ? s.enable_compaction : true);
    setChecked('composer-auto-compact-toggle', s.enable_compaction !== undefined ? s.enable_compaction : true);
    setChecked('settings-enable-stuck', s.enable_stuck_detection !== undefined ? s.enable_stuck_detection : true);
    const completionSoundEnabled = s.enable_completion_sound !== undefined ? Boolean(s.enable_completion_sound) : true;
    state.enableCompletionSound = completionSoundEnabled;
    setChecked('settings-enable-completion-sound', completionSoundEnabled);
    if (document.getElementById('settings-ignore-patterns')) {
      const pats = Array.isArray(s.ignore_patterns) ? s.ignore_patterns.join('\n') : (s.ignore_patterns || '');
      document.getElementById('settings-ignore-patterns').value = pats;
    }

    // Display, Theme & Mobile
    setVal('settings-verbosity', s.verbosity || 'normal');
    const accent = s.accent_color || localStorage.getItem('unjess_accent_color') || '#7dd3fc';
    setVal('settings-accent-color', accent);
    applyAccentColor(accent);
    setChecked('settings-show-diffs', s.show_diffs !== undefined ? s.show_diffs : true);
    setChecked('settings-show-cost', s.show_cost !== undefined ? s.show_cost : true);
    setChecked('settings-show-stats', s.show_stats !== undefined ? s.show_stats : true);
    setChecked('settings-mobile-enabled', s.mobile_enabled !== undefined ? s.mobile_enabled : true);
    setVal('settings-mobile-port', s.mobile_port || 8080);
    setVal('settings-mobile-pin', s.mobile_pin || '');

    // Budget, Free Mode & RAG
    setVal('settings-max-cost', s.max_cost_per_session !== undefined ? s.max_cost_per_session : 0.0);
    setVal('settings-max-tokens', s.max_tokens_per_message !== undefined ? s.max_tokens_per_message : 0);
    setChecked('settings-free-mode', s.free_mode_enabled !== undefined ? s.free_mode_enabled : false);
    if (document.getElementById('settings-fallback-chain')) {
      const fb = Array.isArray(s.fallback_chain) ? s.fallback_chain.join(', ') : (s.fallback_chain || '');
      document.getElementById('settings-fallback-chain').value = fb;
    }
    setChecked('settings-enable-rag', s.enable_rag !== undefined ? s.enable_rag : false);

    // Updates & Changelog Settings
    state.settings = s;
    const subVal = s.ask_before_subagent_spawn ? 'ask' : (s.subagent_model || 'inherit');
    setVal('settings-subagent-model', subVal);
    const inspSubSelect = document.getElementById('inspector-subagent-model-select');
    if (inspSubSelect) inspSubSelect.value = subVal;
    const modeBadge = document.getElementById('inspector-subagent-mode-badge');
    if (modeBadge) {
      modeBadge.textContent = subVal === 'ask' ? 'ask user' : (subVal === 'inherit' ? 'inherit' : (subVal.length > 12 ? subVal.slice(0, 10) + '..' : subVal));
    }
    setChecked('settings-auto-update', s.auto_update_enabled !== undefined ? s.auto_update_enabled : true);
    setVal('settings-update-url', s.update_server_url || 'https://unjess.si/releases/version.json');
    if (s.current_version) {
      const vTitle = document.getElementById('update-current-version-title');
      if (vTitle) vTitle.textContent = `Unjess v${s.current_version}`;
      const hvText = document.getElementById('header-version-text');
      if (hvText && !state.updateAvailable) hvText.textContent = `v${s.current_version}`;
    }

    loadNetworkInfo();
  } catch (e) {
    console.warn('Failed to load settings:', e);
  }
}

async function saveAllSettings() {
  const getVal = (id) => (document.getElementById(id)?.value ?? '').trim();
  const getNum = (id, fallback) => {
    const v = parseFloat(document.getElementById(id)?.value);
    return isNaN(v) ? fallback : v;
  };
  const getInt = (id, fallback) => {
    const v = parseInt(document.getElementById(id)?.value, 10);
    return isNaN(v) ? fallback : v;
  };
  const getChecked = (id) => Boolean(document.getElementById(id)?.checked);

  const rawPats = document.getElementById('settings-ignore-patterns')?.value || '';
  const ignorePats = rawPats.split('\n').map(p => p.trim()).filter(Boolean);

  const confirmCommandsChecked = getChecked('settings-confirm-commands');
  const planningModeVal = getVal('settings-planning-mode') || 'auto';
  if (planningModeVal === 'on' || (state.agentMode === 'Plan' && !confirmCommandsChecked)) {
    applyAgentModeUI('Plan', true);
  } else {
    applyAgentModeUI(confirmCommandsChecked ? 'Supervised' : 'Autonomous', true);
  }

  const payload = {
    default_model: getVal('settings-default-model'),
    provider: getVal('settings-provider') || 'ollama',
    ollama_base_url: getVal('settings-ollama-url') || 'http://localhost:11434',
    ollama_api_key: getVal('settings-ollama-key'),
    ollama_api_base_url: getVal('settings-ollama-api-url'),
    lmstudio_base_url: getVal('settings-lmstudio-url'),
    llamacpp_base_url: getVal('settings-llamacpp-url'),
    kimi_base_url: getVal('settings-kimi-url'),
    qwen_base_url: getVal('settings-qwen-url'),

    openai_api_key: getVal('settings-openai-key'),
    anthropic_api_key: getVal('settings-anthropic-key'),
    google_api_key: getVal('settings-google-key'),
    groq_api_key: getVal('settings-groq-key'),
    openrouter_api_key: getVal('settings-openrouter-key'),
    mistral_api_key: getVal('settings-mistral-key'),
    xai_api_key: getVal('settings-xai-key'),
    cerebras_api_key: getVal('settings-cerebras-key'),
    kimi_api_key: getVal('settings-kimi-key'),
    qwen_api_key: getVal('settings-qwen-key'),

    max_iterations: getInt('settings-max-iterations', 200),
    subagent_max_turns: getInt('settings-subagent-max-turns', 50),
    command_timeout: getInt('settings-command-timeout', 1200),
    llm_timeout: getInt('settings-llm-timeout', 300),
    planning_mode: planningModeVal,
    context_window_override: getInt('settings-context-override', 0),
    confirm_commands: confirmCommandsChecked,
    strict_workspace_sandbox: getChecked('settings-strict-workspace-sandbox'),
    enable_compaction: getChecked('settings-enable-compaction'),
    enable_stuck_detection: getChecked('settings-enable-stuck'),
    enable_completion_sound: getChecked('settings-enable-completion-sound'),
    ignore_patterns: ignorePats,

    verbosity: getVal('settings-verbosity') || 'normal',
    language: 'en',
    accent_color: getVal('settings-accent-color') || '#7dd3fc',
    show_diffs: getChecked('settings-show-diffs'),
    show_cost: getChecked('settings-show-cost'),
    show_stats: getChecked('settings-show-stats'),
    mobile_enabled: getChecked('settings-mobile-enabled'),
    mobile_port: getInt('settings-mobile-port', 8080),
    mobile_pin: getVal('settings-mobile-pin'),

    max_cost_per_session: getNum('settings-max-cost', 0.0),
    max_tokens_per_message: getInt('settings-max-tokens', 0),
    free_mode_enabled: getChecked('settings-free-mode'),
    fallback_chain: getVal('settings-fallback-chain'),
    starred_models: Array.isArray(state.starredModels) ? state.starredModels : [],
    enable_rag: getChecked('settings-enable-rag'),

    auto_update_enabled: getChecked('settings-auto-update'),
    update_server_url: getVal('settings-update-url') || 'https://unjess.si/releases/version.json',
    subagent_model: getVal('settings-subagent-model') || getVal('inspector-subagent-model-select') || 'inherit',
    ask_before_subagent_spawn: (getVal('settings-subagent-model') === 'ask' || getVal('inspector-subagent-model-select') === 'ask'),
  };

  state.ollamaUrl = payload.ollama_base_url;
  state.ollamaApiKey = payload.ollama_api_key;
  state.enableCompletionSound = Boolean(payload.enable_completion_sound);

  const btnText = document.getElementById('save-settings-btn-text');
  const statusMsg = document.getElementById('settings-status-msg');
  if (btnText) btnText.textContent = 'Saving...';

  try {
    const resp = await fetch(`${API_BASE}/api/studio/settings`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    if (resp.ok) {
      state.selectedProvider = payload.provider || 'ollama';
      if (!state.settings) state.settings = {};
      state.settings.provider = state.selectedProvider;
      state.settings.ollama_api_key = payload.ollama_api_key;
      state.settings.ollama_api_base_url = payload.ollama_api_base_url;
      state.settings.strict_workspace_sandbox = Boolean(payload.strict_workspace_sandbox);
      syncStrictSandboxUI(state.settings.strict_workspace_sandbox);
      if (payload.default_model) setModel(payload.default_model, false);
      const syncRes = await fetchAndSyncModels(payload.ollama_base_url, payload.ollama_api_key, '', '', payload.ollama_api_base_url);
      const hasKey = Boolean((payload.ollama_api_key || '').trim());
      if (hasKey && syncRes && !syncRes.ollamaOnline && syncRes.ollamaApiOnline && (state.selectedProvider === 'ollama' || !state.selectedProvider)) {
        state.selectedProvider = 'ollama-api';
        state.settings.provider = 'ollama-api';
        setVal('settings-provider', 'ollama-api');
        await fetch(`${API_BASE}/api/studio/settings`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ provider: 'ollama-api' })
        }).catch(() => {});
      }
      loadNetworkInfo();
      if (btnText) btnText.textContent = 'Saved Successfully';
      if (statusMsg) statusMsg.textContent = 'Saved to ~/.unjess/config.yaml & keys.yaml';
    } else {
      const err = await resp.json().catch(() => ({}));
      if (btnText) btnText.textContent = 'Save Failed';
      if (statusMsg) statusMsg.textContent = `Error: ${err.error || resp.statusText}`;
    }
  } catch (err) {
    if (btnText) btnText.textContent = 'Network Error';
    if (statusMsg) statusMsg.textContent = `Could not reach backend: ${err.message}`;
  }

  setTimeout(() => {
    if (btnText) btnText.textContent = 'Save All Settings';
  }, 2500);
}

