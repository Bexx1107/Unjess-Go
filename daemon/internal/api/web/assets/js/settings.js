// -------------------------------------------------------------------------
// 11b. SETTINGS, REDACTED KEYS, EXTRA PROVIDERS & NETWORK SECURITY BANNER
// -------------------------------------------------------------------------
const REDACTED_SENTINEL = '***REDACTED***';
const CLEAR_SENTINEL = '__CLEAR__';

const PROVIDER_KEY_FIELDS = [
  { id: 'settings-ollama-key', payloadKey: 'ollama_api_key', hasKey: 'has_ollama_key', hintKeys: ['ollama-api', 'ollama'], placeholder: 'Bearer token for Ollama API (ollama.com)...', label: 'Ollama API Key' },
  { id: 'settings-google-key', payloadKey: 'google_api_key', hasKey: 'has_google_key', hintKeys: ['google', 'gemini'], placeholder: 'AIzaSy...', label: 'Google Gemini API Key' },
  { id: 'settings-openai-key', payloadKey: 'openai_api_key', hasKey: 'has_openai_key', hintKeys: ['openai'], placeholder: 'sk-...', label: 'OpenAI API Key' },
  { id: 'settings-anthropic-key', payloadKey: 'anthropic_api_key', hasKey: 'has_anthropic_key', hintKeys: ['anthropic'], placeholder: 'sk-ant-...', label: 'Anthropic API Key' },
  { id: 'settings-groq-key', payloadKey: 'groq_api_key', hasKey: 'has_groq_key', hintKeys: ['groq'], placeholder: 'gsk_...', label: 'Groq API Key' },
  { id: 'settings-openrouter-key', payloadKey: 'openrouter_api_key', hasKey: 'has_openrouter_key', hintKeys: ['openrouter'], placeholder: 'sk-or-v1-...', label: 'OpenRouter API Key' },
  { id: 'settings-mistral-key', payloadKey: 'mistral_api_key', hasKey: 'has_mistral_key', hintKeys: ['mistral'], placeholder: 'Mistral API key...', label: 'Mistral API Key' },
  { id: 'settings-xai-key', payloadKey: 'xai_api_key', hasKey: 'has_xai_key', hintKeys: ['xai'], placeholder: 'xai-...', label: 'xAI (Grok) API Key' },
  { id: 'settings-cerebras-key', payloadKey: 'cerebras_api_key', hasKey: 'has_cerebras_key', hintKeys: ['cerebras'], placeholder: 'csk-...', label: 'Cerebras API Key' },
  { id: 'settings-kimi-key', payloadKey: 'kimi_api_key', hasKey: 'has_kimi_key', hintKeys: ['kimi'], placeholder: 'sk-...', label: 'Kimi (Moonshot) API Key' },
  { id: 'settings-qwen-key', payloadKey: 'qwen_api_key', hasKey: 'has_qwen_key', hintKeys: ['qwen'], placeholder: 'sk-...', label: 'Qwen (DashScope) API Key' },
  { id: 'settings-deepseek-key', payloadKey: 'deepseek_api_key', hasKey: 'has_deepseek_key', hintKeys: ['deepseek'], placeholder: 'sk-...', label: 'DeepSeek API Key', inject: true },
  { id: 'settings-zai-key', payloadKey: 'zai_api_key', hasKey: 'has_zai_key', hintKeys: ['zai', 'zhipu'], placeholder: 'Z.ai API key...', label: 'Z.ai (GLM) API Key', inject: true },
  { id: 'settings-minimax-key', payloadKey: 'minimax_api_key', hasKey: 'has_minimax_key', hintKeys: ['minimax'], placeholder: 'MiniMax API key...', label: 'MiniMax API Key', inject: true },
];

const EXTRA_BASE_URL_FIELDS = [
  { id: 'settings-deepseek-url', payloadKey: 'deepseek_base_url', label: 'DeepSeek Base URL', placeholder: 'https://api.deepseek.com' },
  { id: 'settings-zai-url', payloadKey: 'zai_base_url', label: 'Z.ai (GLM) Base URL', placeholder: 'https://api.z.ai/api/paas/v4' },
  { id: 'settings-minimax-url', payloadKey: 'minimax_base_url', label: 'MiniMax Base URL', placeholder: 'https://api.minimax.io/v1' },
];

function _isRedactedSecret(val) {
  const t = String(val || '').trim();
  if (!t) return false;
  return t === REDACTED_SENTINEL || t === 'REDACTED' || t === '[REDACTED]' || t.startsWith('***') || t.startsWith('•••');
}

function togglePasswordVisibility(inputId) {
  const el = document.getElementById(inputId);
  if (!el) return;
  el.type = el.type === 'password' ? 'text' : 'password';
  const btn = el.parentElement?.querySelector('button[title="Show/Hide Key"]') || el.parentElement?.querySelector('button');
  if (btn) {
    const iconName = el.type === 'password' ? 'eye' : 'eye-off';
    btn.innerHTML = `<i data-lucide="${iconName}" class="w-3.5 h-3.5"></i>`;
    if (window.renderCeramicIcons) window.renderCeramicIcons(btn);
    else if (window.lucide) lucide.createIcons();
  }
}

function ensureExtraProviderFields() {
  // 1. Add DeepSeek, Z.ai & MiniMax options to Active LLM Provider select
  const provSelect = document.getElementById('settings-provider');
  if (provSelect) {
    const extras = [
      { value: 'deepseek', label: 'DeepSeek' },
      { value: 'zai', label: 'Z.ai (GLM)' },
      { value: 'minimax', label: 'MiniMax' },
    ];
    extras.forEach(opt => {
      if (!provSelect.querySelector(`option[value="${opt.value}"]`)) {
        const o = document.createElement('option');
        o.value = opt.value;
        o.textContent = opt.label;
        provSelect.appendChild(o);
      }
    });
  }

  // 2. Add DeepSeek, Z.ai & MiniMax base URL inputs to Additional Endpoint grid
  const qwenUrlEl = document.getElementById('settings-qwen-url');
  const urlGrid = qwenUrlEl?.closest('.grid');
  if (urlGrid) {
    EXTRA_BASE_URL_FIELDS.forEach(field => {
      if (document.getElementById(field.id)) return;
      const wrap = document.createElement('div');
      wrap.innerHTML = `
        <label class="block text-slate-400 mb-1">${escapeHtml(field.label)}</label>
        <input id="${escapeHtml(field.id)}" type="text" placeholder="${escapeHtml(field.placeholder)}" class="w-full bg-slate-900 border border-unjessBorder rounded-lg p-2 text-white font-mono text-xs focus:outline-none focus:border-slate-500 select-text">
      `;
      urlGrid.appendChild(wrap);
    });
  }

  // 3. Add DeepSeek, Z.ai & MiniMax API key inputs to API Keys grid
  const qwenKeyEl = document.getElementById('settings-qwen-key');
  const keysGrid = qwenKeyEl?.closest('.grid');
  if (keysGrid) {
    PROVIDER_KEY_FIELDS.filter(f => f.inject).forEach(field => {
      if (document.getElementById(field.id)) return;
      const wrap = document.createElement('div');
      wrap.innerHTML = `
        <label class="block text-slate-300 font-medium mb-1">${escapeHtml(field.label)}</label>
        <div class="relative">
          <input id="${escapeHtml(field.id)}" type="password" autocomplete="off" placeholder="${escapeHtml(field.placeholder)}" class="w-full bg-slate-900 border border-unjessBorder rounded-lg p-2 pr-9 text-white font-mono text-xs focus:outline-none focus:border-slate-500 select-text">
          <button type="button" onclick="togglePasswordVisibility('${escapeHtml(field.id)}')" class="absolute right-2 top-2 text-slate-500 hover:text-white" title="Show/Hide Key">
            <i data-lucide="eye" class="w-4 h-4"></i>
          </button>
        </div>
      `;
      keysGrid.appendChild(wrap);
    });
  }

  // 4. Attach Saved / Clear controls for every secret field + mobile PIN
  PROVIDER_KEY_FIELDS.forEach(field => ensureSecretControls(field.id, field.payloadKey, field.placeholder));
  ensureSecretControls('settings-mobile-pin', 'mobile_pin', 'Leave empty for open local Wi-Fi');
}

function ensureSecretControls(inputId, stateKey, defaultPlaceholder) {
  const input = document.getElementById(inputId);
  if (!input) return;
  const fieldContainer = input.parentElement?.classList.contains('relative')
    ? input.parentElement.parentElement
    : input.parentElement;
  const labelRow = fieldContainer ? Array.from(fieldContainer.children).find(el => el.tagName === 'LABEL') : null;
  if (!fieldContainer || !labelRow) return;

  let metaBar = fieldContainer.querySelector(`[data-secret-meta="${stateKey}"]`);
  if (!metaBar) {
    const labelWrap = document.createElement('div');
    labelWrap.className = 'flex items-center justify-between gap-2 mb-1';
    labelRow.classList.remove('mb-1');
    labelRow.parentElement.insertBefore(labelWrap, labelRow);
    labelWrap.appendChild(labelRow);

    metaBar = document.createElement('div');
    metaBar.setAttribute('data-secret-meta', stateKey);
    metaBar.className = 'flex items-center gap-1.5 flex-shrink-0';
    metaBar.innerHTML = `
      <span class="secret-saved-badge hidden" data-secret-badge="${stateKey}">Saved</span>
      <button type="button" class="secret-clear-btn hidden" data-secret-clear="${stateKey}" title="Mark saved secret for removal on Save">Clear</button>
    `;
    labelWrap.appendChild(metaBar);

    metaBar.querySelector(`[data-secret-clear="${stateKey}"]`)?.addEventListener('click', () => {
      if (!state.redactedKeyState) state.redactedKeyState = {};
      const cur = state.redactedKeyState[stateKey] || { saved: false, hint: '', pendingClear: false };
      cur.pendingClear = !cur.pendingClear;
      state.redactedKeyState[stateKey] = cur;
      if (cur.pendingClear) input.value = '';
      syncSecretFieldUI(inputId, stateKey, defaultPlaceholder);
    });
  }

  if (!input.dataset.secretInputWired) {
    input.dataset.secretInputWired = 'true';
    input.addEventListener('input', () => {
      const val = input.value.trim();
      if (val && !_isRedactedSecret(val) && state.redactedKeyState?.[stateKey]?.pendingClear) {
        state.redactedKeyState[stateKey].pendingClear = false;
        syncSecretFieldUI(inputId, stateKey, defaultPlaceholder);
      }
    });
  }
}

function syncSecretFieldUI(inputId, stateKey, defaultPlaceholder) {
  const input = document.getElementById(inputId);
  if (!input) return;
  const info = (state.redactedKeyState && state.redactedKeyState[stateKey]) || { saved: false, hint: '', pendingClear: false };
  const badge = document.querySelector(`[data-secret-badge="${stateKey}"]`);
  const clearBtn = document.querySelector(`[data-secret-clear="${stateKey}"]`);

  if (info.pendingClear) {
    input.placeholder = 'Will be cleared on Save (click Undo to keep)';
    if (badge) {
      badge.className = 'secret-saved-badge is-clearing';
      badge.textContent = 'Clearing';
    }
    if (clearBtn) {
      clearBtn.className = 'secret-clear-btn';
      clearBtn.textContent = 'Undo';
    }
  } else if (info.saved) {
    const suffix = info.hint ? ` (${info.hint.replace(/^…/, '••••')})` : ' (••••)';
    input.placeholder = `Saved${suffix} — leave blank to keep`;
    if (badge) {
      badge.className = 'secret-saved-badge';
      badge.textContent = info.hint ? `Saved ${info.hint.replace(/^…/, '••')}` : 'Saved';
    }
    if (clearBtn) {
      clearBtn.className = 'secret-clear-btn';
      clearBtn.textContent = 'Clear';
    }
  } else {
    input.placeholder = defaultPlaceholder;
    if (badge) badge.className = 'secret-saved-badge hidden';
    if (clearBtn) clearBtn.className = 'secret-clear-btn hidden';
  }
}

function renderNetworkAuthWarning(warningText) {
  const msg = String(warningText || '').trim();
  const contentWrap = document.querySelector('#settings-subtab-models')?.parentElement;
  if (!contentWrap) return;

  let banner = document.getElementById('settings-network-auth-warning');
  if (!msg) {
    if (banner) banner.remove();
    return;
  }
  if (!banner) {
    banner = document.createElement('div');
    banner.id = 'settings-network-auth-warning';
    contentWrap.insertBefore(banner, contentWrap.firstChild);
  }
  banner.className = 'settings-network-warning-banner';
  banner.innerHTML = `
    <div class="flex items-start gap-2.5 min-w-0 flex-1">
      <i data-lucide="alert-triangle" class="w-4 h-4 flex-shrink-0 mt-0.5"></i>
      <div class="space-y-0.5 min-w-0">
        <div class="font-semibold text-xs">Unauthenticated Network Access Warning</div>
        <div class="text-[11.5px] leading-relaxed">${escapeHtml(msg)}</div>
      </div>
    </div>
    <button type="button" id="btn-jump-mobile-pin" class="settings-warning-cta flex-shrink-0">Set PIN</button>
  `;
  banner.querySelector('#btn-jump-mobile-pin')?.addEventListener('click', () => {
    switchSettingsSubTab('display');
    setTimeout(() => {
      const pinEl = document.getElementById('settings-mobile-pin');
      if (pinEl) {
        pinEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
        pinEl.focus();
      }
    }, 80);
  });
  lucide.createIcons({ root: banner });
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
    if (typeof loadReleasesHistory === 'function') {
      loadReleasesHistory(false);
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
      qrImg.onload = () => { if (qrLoading) qrLoading.classList.add('hidden'); };
      qrImg.onerror = () => { if (qrLoading) qrLoading.classList.add('hidden'); };
      if (info.qr_data_url) {
        qrImg.src = info.qr_data_url;
        if (qrLoading) qrLoading.classList.add('hidden');
      } else {
        qrImg.src = `https://api.qrserver.com/v1/create-qr-code/?size=160x160&margin=0&data=${encodeURIComponent(companionUrl)}`;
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
  document.documentElement.style.removeProperty('--unjess-accent');
}

function setAccentPreset(hex) {
  applyAccentColor(hex);
}

async function loadAllSettings() {
  ensureExtraProviderFields();
  try {
    const resp = await fetch(`${API_BASE}/api/studio/settings`);
    if (!resp.ok) return;
    const rawResp = await resp.json();
    const s = (rawResp && typeof rawResp.settings === 'object' && rawResp.settings !== null)
      ? { ...rawResp, ...rawResp.settings }
      : rawResp;
    const apiKeys = (s && typeof s.api_keys === 'object' && s.api_keys !== null) ? s.api_keys : {};
    const keyHints = (s && typeof s.api_key_hints === 'object' && s.api_key_hints !== null) ? s.api_key_hints : {};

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

    // Never keep "***REDACTED***" in memory or form input values
    state.ollamaApiKey = '';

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
    setVal('settings-deepseek-url', s.deepseek_base_url || '');
    setVal('settings-zai-url', s.zai_base_url || '');
    setVal('settings-minimax-url', s.minimax_base_url || '');

    // Redacted API Keys (14 providers)
    if (!state.redactedKeyState) state.redactedKeyState = {};
    PROVIDER_KEY_FIELDS.forEach(field => {
      const input = document.getElementById(field.id);
      if (input) input.value = '';
      const rawVal = s[field.payloadKey];
      const mapVal = field.hintKeys.map(k => apiKeys[k]).find(Boolean);
      const hasSaved = Boolean(s[field.hasKey] || _isRedactedSecret(rawVal) || _isRedactedSecret(mapVal) || rawVal || mapVal);
      const hint = field.hintKeys.map(k => keyHints[k]).find(Boolean) || '';
      state.redactedKeyState[field.payloadKey] = { saved: hasSaved, hint, pendingClear: false };
      syncSecretFieldUI(field.id, field.payloadKey, field.placeholder);
    });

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
    setVal('settings-auto-compact-tokens', s.auto_compact_tokens !== undefined ? s.auto_compact_tokens : 0);
    setChecked('settings-enable-stuck', s.enable_stuck_detection !== undefined ? s.enable_stuck_detection : true);
    const completionSoundEnabled = s.enable_completion_sound !== undefined ? Boolean(s.enable_completion_sound) : true;
    state.enableCompletionSound = completionSoundEnabled;
    setChecked('settings-enable-completion-sound', completionSoundEnabled);
    if (document.getElementById('settings-ignore-patterns')) {
      const pats = Array.isArray(s.ignore_patterns) ? s.ignore_patterns.join('\n') : (s.ignore_patterns || '');
      document.getElementById('settings-ignore-patterns').value = pats;
    }

    // Display, Theme & Mobile (with redacted mobile_pin + network_auth_warning banner)
    setVal('settings-verbosity', s.verbosity || 'normal');
    const accent = s.accent_color || localStorage.getItem('unjess_accent_color') || '#7dd3fc';
    setVal('settings-accent-color', accent);
    applyAccentColor(accent);
    setChecked('settings-show-diffs', s.show_diffs !== undefined ? s.show_diffs : true);
    setChecked('settings-show-cost', s.show_cost !== undefined ? s.show_cost : true);
    setChecked('settings-show-stats', s.show_stats !== undefined ? s.show_stats : true);
    setChecked('settings-mobile-enabled', s.mobile_enabled !== undefined ? s.mobile_enabled : true);
    setVal('settings-mobile-port', s.mobile_port || 8080);

    const pinInput = document.getElementById('settings-mobile-pin');
    if (pinInput) pinInput.value = '';
    const hasMobilePin = Boolean(s.has_mobile_pin || _isRedactedSecret(s.mobile_pin) || s.mobile_pin);
    state.redactedKeyState['mobile_pin'] = { saved: hasMobilePin, hint: '', pendingClear: false };
    syncSecretFieldUI('settings-mobile-pin', 'mobile_pin', 'Leave empty for open local Wi-Fi');

    renderNetworkAuthWarning(s.network_auth_warning || '');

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
      window.UNJESS_VERSION = s.current_version;
      const vTitle = document.getElementById('update-current-version-title');
      if (vTitle) vTitle.textContent = `Unjess v${s.current_version}`;
      const hvText = document.getElementById('header-version-text');
      if (hvText && !state.updateAvailable) hvText.textContent = `v${s.current_version}`;
    }

    loadNetworkInfo();
    lucide.createIcons();
  } catch (e) {
    console.warn('Failed to load settings:', e);
  }
}

async function saveAllSettings() {
  ensureExtraProviderFields();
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
    ollama_api_base_url: getVal('settings-ollama-api-url'),
    lmstudio_base_url: getVal('settings-lmstudio-url'),
    llamacpp_base_url: getVal('settings-llamacpp-url'),
    kimi_base_url: getVal('settings-kimi-url'),
    qwen_base_url: getVal('settings-qwen-url'),
    deepseek_base_url: getVal('settings-deepseek-url'),
    zai_base_url: getVal('settings-zai-url'),
    minimax_base_url: getVal('settings-minimax-url'),

    max_iterations: getInt('settings-max-iterations', 200),
    subagent_max_turns: getInt('settings-subagent-max-turns', 50),
    command_timeout: getInt('settings-command-timeout', 1200),
    llm_timeout: getInt('settings-llm-timeout', 300),
    planning_mode: planningModeVal,
    context_window_override: getInt('settings-context-override', 0),
    auto_compact_tokens: getInt('settings-auto-compact-tokens', 0),
    auto_compact_overrides: (state.settings && state.settings.auto_compact_overrides) ? state.settings.auto_compact_overrides : {},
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

  // Secrets: NEVER send "***REDACTED***"! Send "__CLEAR__" only when explicitly cleared.
  const applySecretToPayload = (inputId, payloadKey) => {
    const val = getVal(inputId);
    const info = state.redactedKeyState?.[payloadKey];
    if (info && info.pendingClear && !val) {
      payload[payloadKey] = CLEAR_SENTINEL;
    } else if (val && !_isRedactedSecret(val)) {
      payload[payloadKey] = val;
    }
  };
  PROVIDER_KEY_FIELDS.forEach(field => applySecretToPayload(field.id, field.payloadKey));
  applySecretToPayload('settings-mobile-pin', 'mobile_pin');

  const newOllamaKey = (payload.ollama_api_key && payload.ollama_api_key !== CLEAR_SENTINEL) ? payload.ollama_api_key : '';
  state.ollamaUrl = payload.ollama_base_url;
  state.ollamaApiKey = newOllamaKey;
  state.enableCompletionSound = Boolean(payload.enable_completion_sound);

  const btnText = document.getElementById('save-settings-btn-text');
  const statusMsg = document.getElementById('settings-status-msg');
  if (btnText) btnText.textContent = 'Saving...';

  try {
    const res = await apiFetch('/api/studio/settings', {
      method: 'POST',
      body: payload
    });
    if (res.ok) {
      state.selectedProvider = payload.provider || 'ollama';
      if (!state.settings) state.settings = {};
      state.settings.provider = state.selectedProvider;
      state.settings.strict_workspace_sandbox = Boolean(payload.strict_workspace_sandbox);
      syncStrictSandboxUI(state.settings.strict_workspace_sandbox);

      await loadAllSettings();

      if (payload.default_model) setModel(payload.default_model, false);
      const syncRes = await fetchAndSyncModels(payload.ollama_base_url, newOllamaKey, '', '', payload.ollama_api_base_url);
      const hasOllamaKey = Boolean(state.settings?.has_ollama_key || newOllamaKey);
      if (hasOllamaKey && syncRes && !syncRes.ollamaOnline && syncRes.ollamaApiOnline && (state.selectedProvider === 'ollama' || !state.selectedProvider)) {
        state.selectedProvider = 'ollama-api';
        state.settings.provider = 'ollama-api';
        const provEl = document.getElementById('settings-provider');
        if (provEl) provEl.value = 'ollama-api';
        await fetch(`${API_BASE}/api/studio/settings`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ provider: 'ollama-api' })
        }).catch(() => {});
      }
      if (btnText) btnText.textContent = 'Saved Successfully';
      if (statusMsg) statusMsg.textContent = 'Saved to ~/.unjess/config.yaml & keys.yaml';
    } else {
      if (btnText) btnText.textContent = 'Save Failed';
      if (statusMsg) statusMsg.textContent = `Error: ${res.error}`;
    }
  } catch (err) {
    if (btnText) btnText.textContent = 'Network Error';
    if (statusMsg) statusMsg.textContent = `Could not reach backend: ${err.message}`;
  }

  setTimeout(() => {
    if (btnText) btnText.textContent = 'Save All Settings';
  }, 2500);
}
