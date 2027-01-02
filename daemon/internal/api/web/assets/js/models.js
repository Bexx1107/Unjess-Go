// -------------------------------------------------------------------------
// 2. OLLAMA & MODEL DISCOVERY (Backend modelreg + Direct Ollama Fallback)
// -------------------------------------------------------------------------
const FALLBACK_EFFORT_TIERS = [
  { id: 'auto', label: 'Auto', tip: 'Provider adaptive reasoning depth' },
  { id: 'low', label: 'Low', tip: 'Fastest reasoning effort' },
  { id: 'medium', label: 'Med', tip: 'Balanced reasoning depth & speed' },
  { id: 'high', label: 'High', tip: 'Deep reasoning effort' },
  { id: 'xhigh', label: 'XHigh', tip: 'Extended high reasoning effort' },
  { id: 'max', label: 'Max', tip: 'Maximum frontier thinking depth' },
  { id: 'none', label: 'Off', tip: 'Disable extended thinking when supported' },
];

function isSecretPlaceholderValue(val) {
  const t = String(val || '').trim();
  if (!t) return false;
  return t === '***REDACTED***' || t === 'REDACTED' || t === '[REDACTED]' || t.startsWith('***') || t.startsWith('•••');
}

function normalizeEffortTier(raw) {
  const clean = String(raw || '').toLowerCase().trim();
  const aliasMap = {
    med: 'medium',
    min: 'low',
    minimal: 'low',
    balanced: 'medium',
    off: 'none',
    disabled: 'none',
    x_high: 'xhigh',
    'x-high': 'xhigh',
    extra_high: 'xhigh',
  };
  const mapped = aliasMap[clean] || clean;
  const valid = ['auto', 'low', 'medium', 'high', 'xhigh', 'max', 'none'];
  return valid.includes(mapped) ? mapped : '';
}

function indexModelMeta(modelsList) {
  const byKey = {};
  (Array.isArray(modelsList) ? modelsList : []).forEach(m => {
    if (!m || !m.id) return;
    const provId = normalizeProviderId(m.provider, m.provider_id);
    if (provId) {
      byKey[`${provId}::${m.id}`] = m;
    }
    if (!byKey[m.id]) {
      byKey[m.id] = m;
    }
  });
  state.modelMetaByKey = byKey;
}

function getModelMeta(modelId, providerId = '') {
  if (!modelId) return null;
  const byKey = state.modelMetaByKey || {};
  const normProv = normalizeProviderId('', providerId || state.selectedProvider || '');
  if (normProv && byKey[`${normProv}::${modelId}`]) {
    return byKey[`${normProv}::${modelId}`];
  }
  const exactMatch = (state.models || []).find(m => m.id === modelId && (!normProv || normalizeProviderId(m.provider, m.provider_id) === normProv));
  if (exactMatch) return exactMatch;
  if (byKey[modelId]) return byKey[modelId];
  return (state.models || []).find(m => m.id === modelId) || null;
}
window.getModelMeta = getModelMeta;

function getEffectiveContextWindow(modelId, providerId = '') {
  const override = Number(state.settings?.context_window_override || 0);
  if (override > 0) return override;
  const meta = getModelMeta(modelId, providerId);
  const win = Number(meta?.context_window || meta?.context_limit || 0);
  if (win > 0) return win;
  const defLimit = Number(state.modelDefaults?.context_limit || 0);
  if (defLimit > 0) return defLimit;
  return 32768;
}
window.getEffectiveContextWindow = getEffectiveContextWindow;

function getEffectiveAutoCompactBudget(modelId, providerId = '') {
  const limit = getEffectiveContextWindow(modelId, providerId);
  const mKey = String(modelId || '').trim().toLowerCase();
  const perModelMap = state.settings?.auto_compact_overrides;
  const perModel = (mKey && perModelMap && typeof perModelMap === 'object') ? Number(perModelMap[mKey] || 0) : 0;
  const globalAc = Number(state.settings?.auto_compact_tokens || 0);
  const userAc = perModel > 0 ? perModel : globalAc;
  if (userAc > 0) {
    const maxSafe = Math.max(8000, Math.round(limit * 0.95));
    return Math.min(maxSafe, Math.max(8000, userAc));
  }

  const override = Number(state.settings?.context_window_override || 0);
  const meta = getModelMeta(modelId, providerId);
  const budget = Number(meta?.auto_compact_budget || meta?.auto_compact_tokens || 0);
  if (override <= 0 && budget > 0) return budget;
  if (budget > 0 && override > 0) {
    return Math.min(budget, Math.max(16000, Math.round(limit * 0.65)));
  }
  return Math.max(16000, Math.round(limit * 0.65));
}
window.getEffectiveAutoCompactBudget = getEffectiveAutoCompactBudget;

function formatTokShort(n) {
  const num = Number(n || 0);
  if (!num || num <= 0) return '';
  if (num >= 1000000) return `${(num / 1000000).toFixed(num % 1000000 === 0 ? 0 : 1)}M`;
  if (num >= 1000) return `${Math.round(num / 1000)}k`;
  return String(num);
}

function getEffortTierDefinitions(modelId = '', providerId = '') {
  const meta = getModelMeta(modelId, providerId);
  const budgets = (meta && meta.effort && meta.effort.budgets && typeof meta.effort.budgets === 'object')
    ? meta.effort.budgets
    : {};
  const labelByTier = {
    auto: 'Auto',
    low: 'Low',
    medium: 'Med',
    high: 'High',
    xhigh: 'XHigh',
    max: 'Max',
    none: 'Off',
  };
  const defaultTipByTier = Object.fromEntries(FALLBACK_EFFORT_TIERS.map(t => [t.id, t.tip]));

  let sourceList = [];
  if (meta && meta.effort && Array.isArray(meta.effort.supported) && meta.effort.supported.length > 0) {
    sourceList = meta.effort.supported;
  } else if (Array.isArray(state.effortTiers) && state.effortTiers.length > 0) {
    sourceList = state.effortTiers;
  } else {
    sourceList = FALLBACK_EFFORT_TIERS.map(t => t.id);
  }

  const seen = new Set();
  const defs = [];
  sourceList.forEach(entry => {
    const rawId = typeof entry === 'string' ? entry : (entry?.id || entry?.value || '');
    const id = normalizeEffortTier(rawId);
    if (!id || seen.has(id)) return;
    seen.add(id);
    const budget = Number(budgets[id] || 0);
    const baseTip = (typeof entry === 'object' && entry?.tip) ? entry.tip : (defaultTipByTier[id] || `${id} reasoning effort`);
    const tip = budget > 0 ? `${baseTip} (${formatTokShort(budget)} budget)` : baseTip;
    defs.push({
      id,
      label: (typeof entry === 'object' && entry?.label) ? entry.label : (labelByTier[id] || id),
      tip,
      budget,
    });
  });

  return defs.length > 0 ? defs : FALLBACK_EFFORT_TIERS;
}

async function fetchAndSyncModels(customOllamaUrl = '', customOllamaKey = '', customLlamaCppUrl = '', customLMStudioUrl = '', customOllamaApiUrl = '') {
  const endpoint = (customOllamaUrl || state.ollamaUrl || 'http://localhost:11434').trim();
  const rawApiKey = (customOllamaKey !== undefined ? customOllamaKey : state.ollamaApiKey).trim();
  const apiKey = isSecretPlaceholderValue(rawApiKey) || rawApiKey === '__CLEAR__' ? '' : rawApiKey;
  const ollamaApiUrl = (customOllamaApiUrl || document.getElementById('settings-ollama-api-url')?.value || state.settings?.ollama_api_base_url || 'https://ollama.com').trim();
  const llamaUrl = (customLlamaCppUrl || document.getElementById('settings-llamacpp-url')?.value || state.settings?.llamacpp_base_url || 'http://localhost:8080').trim();
  const lmStudioUrl = (customLMStudioUrl || document.getElementById('settings-lmstudio-url')?.value || state.settings?.lmstudio_base_url || 'http://localhost:1234').trim();
  const badge = document.getElementById('ollama-connection-badge');
  if (badge) {
    badge.className = 'text-[11px] font-mono px-2.5 py-0.5 rounded-full bg-slate-800 text-slate-300 border border-white/10';
    badge.textContent = `Connecting to models...`;
  }

  let discovered = [];
  let defaultModel = '';
  let isOnline = false;
  let ollamaOnline = false;
  let ollamaApiOnline = false;
  let errMsg = '';

  // 1. Try via Unjess backend /api/studio/models
  try {
    const qsObj = {
      endpoint,
      ollama_url: endpoint,
      ollama_api_url: ollamaApiUrl,
      llamacpp_url: llamaUrl,
      lmstudio_url: lmStudioUrl
    };
    if (apiKey) {
      qsObj.key = apiKey;
      qsObj.ollama_key = apiKey;
    }
    const qs = new URLSearchParams(qsObj);
    const resp = await fetch(`${API_BASE}/api/studio/models?${qs.toString()}`);
    if (resp.ok) {
      const data = await resp.json();
      ollamaOnline = !!data.ollama_online;
      ollamaApiOnline = !!data.ollama_api_online;
      if (data.defaults && typeof data.defaults === 'object') {
        state.modelDefaults = data.defaults;
      }
      if (Array.isArray(data.effort_tiers)) {
        state.effortTiers = data.effort_tiers;
      }
      if (Array.isArray(data.providers)) {
        state.modelProviders = data.providers;
      }
      if (data.status === 'online') {
        isOnline = true;
      } else if (data.error) {
        errMsg = data.error;
      }
      if (Array.isArray(data.models) && data.models.length > 0) {
        discovered = data.models.map(m => {
          const effortObj = (m.effort && typeof m.effort === 'object') ? m.effort : null;
          const pricingObj = (m.pricing && typeof m.pricing === 'object') ? m.pricing : null;
          const ctxWindow = Number(m.context_window || m.context_limit || 0);
          const autoCompact = Number(m.auto_compact_budget || m.auto_compact_tokens || 0);
          const hasEffortField = typeof m.supports_effort === 'boolean';
          return {
            id: m.id,
            name: m.name || m.id,
            provider: m.provider || 'Ollama',
            provider_id: m.provider_id || '',
            desc: m.desc || `${m.provider || 'Ollama Server'} (${m.id})`,
            is_cloud: !!m.is_cloud,
            has_tools: m.has_tools !== false,
            has_thinking: !!m.has_thinking,
            supports_effort: hasEffortField ? m.supports_effort : !!(m.has_thinking || (effortObj && Array.isArray(effortObj.supported) && effortObj.supported.length > 0)),
            context_window: ctxWindow > 0 ? ctxWindow : undefined,
            max_input_tokens: Number(m.max_input_tokens || 0) || undefined,
            max_output_tokens: Number(m.max_output_tokens || 0) || undefined,
            auto_compact_budget: autoCompact > 0 ? autoCompact : undefined,
            auto_compact_tokens: autoCompact > 0 ? autoCompact : undefined,
            stage1_prune_chars: Number(m.stage1_prune_chars || 0) || undefined,
            stage2_prune_chars: Number(m.stage2_prune_chars || 0) || undefined,
            base_overhead_tokens: Number(m.base_overhead_tokens || 0) || undefined,
            chars_per_token: Number(m.chars_per_token || 0) || undefined,
            wire_mode: m.wire_mode || '',
            effort: effortObj,
            pricing: pricingObj,
            priority: Number(m.priority || 0),
            source: m.source || '',
          };
        });
        defaultModel = data.default_model || data.defaults?.model || discovered[0].id;
      }
    }
  } catch (e) {
    errMsg = e.message || 'Backend unreachable';
  }

  // 2. Direct browser fallback to Ollama /api/tags if backend didn't return models
  if (discovered.length === 0) {
    try {
      let clean = endpoint.replace(/\/+$/, '');
      if (!clean.startsWith('http://') && !clean.startsWith('https://')) {
        clean = 'http://' + clean;
      }
      const headers = {};
      if (apiKey) headers['Authorization'] = `Bearer ${apiKey}`;
      const directResp = await fetch(`${clean}/api/tags`, { headers });
      if (directResp.ok) {
        const directData = await directResp.json();
        isOnline = true;
        const rawModels = directData.models || [];
        discovered = rawModels.map(m => {
          const id = m.name || m.model;
          return {
            id,
            name: id,
            provider: 'Ollama',
            provider_id: 'ollama',
            desc: `Ollama Server (${clean})`,
            is_cloud: id.toLowerCase().endsWith(':cloud'),
          };
        });
        if (discovered.length > 0) defaultModel = discovered[0].id;
      }
    } catch (directErr) {
      // Ignore direct CORS/connection error if offline
    }
  }

  // Set discovered models directly from backend / Ollama (NO HARDCODED FALLBACKS)
  state.models = discovered;
  indexModelMeta(discovered);

  if (badge) {
    if (isOnline && discovered.length > 0) {
      badge.className = 'text-[11px] font-mono px-2.5 py-0.5 rounded-full bg-zinc-900/80 text-zinc-300 border border-zinc-700/80';
      badge.textContent = `● Connected (${discovered.length} available models)`;
    } else if (isOnline && discovered.length === 0) {
      badge.className = 'text-[11px] font-mono px-2.5 py-0.5 rounded-full bg-zinc-800 text-zinc-200 border border-zinc-600';
      badge.textContent = `● Ollama Online (0 models pulled — run 'ollama pull <model>')`;
    } else {
      badge.className = 'text-[11px] font-mono px-2.5 py-0.5 rounded-full bg-red-950/80 text-red-300 border border-red-800/60';
      badge.textContent = `○ Ollama Offline (${errMsg || endpoint})`;
    }
  }

  populateAllModelSelectors();

  // Select a valid model:
  // Strictly prioritize user's active choice or saved choice from localStorage/config over blind topmost model!
  const remembered = state.selectedModel ||
                     localStorage.getItem('unjess_last_selected_model') ||
                     state.settings?.default_model ||
                     defaultModel;

  if (remembered && state.models.some(m => m.id === remembered)) {
    const preferred = state.models.find(m => m.id === remembered && m.provider_id === state.selectedProvider)
      || state.models.find(m => m.id === remembered && m.provider_id === 'ollama')
      || state.models.find(m => m.id === remembered);
    setModel(remembered, false, preferred?.provider_id || '');
  } else if (defaultModel && state.models.some(m => m.id === defaultModel)) {
    const preferred = state.models.find(m => m.id === defaultModel && m.provider_id === 'ollama')
      || state.models.find(m => m.id === defaultModel);
    setModel(defaultModel, false, preferred?.provider_id || '');
  } else if (remembered) {
    setModel(remembered, false);
  } else if (state.models.length > 0) {
    setModel(state.models[0].id, false, state.models[0].provider_id || '');
  }

  const typedOllamaKey = (document.getElementById('settings-ollama-key')?.value || '').trim();
  const hasOllamaKey = Boolean(
    state.settings?.has_ollama_key ||
    (typedOllamaKey && !isSecretPlaceholderValue(typedOllamaKey) && typedOllamaKey !== '__CLEAR__') ||
    (apiKey && !isSecretPlaceholderValue(apiKey))
  );
  if (hasOllamaKey && !ollamaOnline && ollamaApiOnline && (!state.selectedProvider || state.selectedProvider === 'ollama')) {
    state.selectedProvider = 'ollama-api';
    if (state.settings) state.settings.provider = 'ollama-api';
    const provSelect = document.getElementById('settings-provider');
    if (provSelect) provSelect.value = 'ollama-api';
  }

  return { isOnline, ollamaOnline, ollamaApiOnline, count: discovered.length, errMsg };
}

function modelSupportsEffort(modelId, provider = '') {
  if (!modelId) return false;
  const mObj = getModelMeta(modelId, provider);
  if (mObj) {
    if (typeof mObj.supports_effort === 'boolean') return mObj.supports_effort;
    if (mObj.has_thinking) return true;
    if (mObj.effort && Array.isArray(mObj.effort.supported) && mObj.effort.supported.length > 0) return true;
  }
  const m = String(modelId).toLowerCase();
  const p = String(provider || mObj?.provider || '').toLowerCase();
  if (
    m.includes('claude-opus-5') || m.includes('claude-sonnet-5') || m.includes('claude-fable') ||
    m.includes('claude-haiku-5-5') || m.includes('claude-opus-4') || m.includes('claude-sonnet-4') ||
    m.includes('claude-3-7') || m.includes('gemini-4') || m.includes('gemini-3') ||
    m.includes('gemini-2.5') || m.includes('antigravity') || m.includes('deep-research') ||
    m.includes('qwen4') || m.includes('qwen3') || m.includes('qwq') || m.includes('deepseek') ||
    m.includes('glm-5') || m.includes('glm-4') || m.includes('kimi-k3') || m.includes('kimi-k2') ||
    m.includes('gpt-6') || m.includes('astra') || m.includes('gpt-5') ||
    m.startsWith('o1') || m.startsWith('o3') || m.startsWith('o4') ||
    m.includes('grok-3') || m.includes('grok-4') || m.includes('mistral-large-4') ||
    m.includes('gemma-4') || m.includes('gemma4') || m.includes('nemotron') ||
    m.includes('ornith') || m.includes('lfm3') || m.includes('cvetka') || m.endsWith(':cloud')
  ) {
    return true;
  }
  if (p.includes('anthropic') || p.includes('google') || p.includes('qwen') || p.includes('moonshot') || p.includes('kimi') || p.includes('deepseek') || p.includes('zai')) {
    return true;
  }
  return false;
}

function updateEffortBadgesUI() {
  const effort = normalizeEffortTier(state.reasoningEffort) || 'high';
  const supported = modelSupportsEffort(state.selectedModel, state.selectedProvider);
  const pillBadge = document.getElementById('active-effort-badge');
  const inspBadge = document.getElementById('inspector-effort-badge');

  const labelMap = { auto: 'auto', low: 'low', medium: 'med', high: 'high', xhigh: 'xhigh', max: 'max', none: 'off' };
  const label = labelMap[effort] || effort;

  [pillBadge, inspBadge].forEach(el => {
    if (!el) return;
    el.textContent = label;
    if (!supported) {
      el.className = 'hidden';
      return;
    }
    if (effort === 'none') {
      el.className = 'px-1.5 py-0.2 rounded bg-zinc-900 text-zinc-500 border border-zinc-700/60 text-[9px] font-mono uppercase flex-shrink-0';
      el.title = `Reasoning Effort: Off (Disabled)`;
    } else if (effort === 'max' || effort === 'xhigh' || effort === 'high') {
      el.className = 'px-1.5 py-0.2 rounded bg-sky-950/80 text-sky-300 border border-sky-500/40 text-[9px] font-mono uppercase flex-shrink-0';
      el.title = `Reasoning Effort: ${effort.toUpperCase()} (Click model pill to change)`;
    } else {
      el.className = 'px-1.5 py-0.2 rounded bg-zinc-800/90 text-zinc-200 border border-zinc-600/70 text-[9px] font-mono uppercase flex-shrink-0';
      el.title = `Reasoning Effort: ${effort.toUpperCase()} (Click model pill to change)`;
    }
  });
}

function setReasoningEffort(effort, persist = true) {
  const valid = normalizeEffortTier(effort) || state.modelDefaults?.effort || 'high';
  state.reasoningEffort = valid;
  try {
    localStorage.setItem('unjess_reasoning_effort', valid);
  } catch (e) {}

  if (persist) {
    fetch(`${API_BASE}/api/studio/settings`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ reasoning_effort: valid })
    }).catch(() => {});
  }

  updateEffortBadgesUI();

  // Update active effort pills inside any open model menus without closing the dropdown
  document.querySelectorAll('.effort-level-pill-btn').forEach(btn => {
    const lvl = btn.getAttribute('data-effort-level');
    if (lvl === valid) {
      btn.className = 'effort-level-pill-btn py-1 px-1 rounded-md text-[10px] font-mono font-semibold bg-sky-500/20 text-sky-200 border border-sky-400/60 shadow-sm transition';
    } else {
      btn.className = 'effort-level-pill-btn py-1 px-1 rounded-md text-[10px] font-mono text-zinc-400 hover:text-white bg-zinc-900/90 hover:bg-zinc-800 border border-zinc-800 transition';
    }
  });
}
window.setReasoningEffort = setReasoningEffort;

function normalizeProviderId(providerLabel, explicitProviderId = '') {
  const exp = String(explicitProviderId || '').trim().toLowerCase();
  if (exp) return exp;
  const low = String(providerLabel || '').trim().toLowerCase();
  if (!low) return '';
  if (low === 'llama.cpp' || low === 'llamacpp') return 'llamacpp';
  if (low.includes('lm studio') || low === 'lmstudio') return 'lmstudio';
  if (low === 'ollama cloud (local)' || low === 'ollama (local)' || low === 'ollama local' || low === 'ollama') return 'ollama';
  if (low === 'ollama api' || low === 'ollama-api') return 'ollama-api';
  if (low === 'google' || low.includes('gemini')) return 'google';
  if (low === 'openai') return 'openai';
  if (low === 'anthropic') return 'anthropic';
  if (low === 'groq') return 'groq';
  if (low === 'mistral') return 'mistral';
  if (low === 'xai' || low.includes('grok')) return 'xai';
  if (low === 'cerebras') return 'cerebras';
  if (low === 'openrouter') return 'openrouter';
  if (low.includes('kimi') || low.includes('moonshot')) return 'kimi';
  if (low.includes('qwen') || low.includes('dashscope')) return 'qwen';
  if (low.includes('deepseek')) return 'deepseek';
  if (low === 'zai' || low.includes('z.ai') || low.includes('zhipu')) return 'zai';
  if (low.includes('minimax')) return 'minimax';
  return low;
}

function setModel(modelId, persist = true, explicitProviderId = '') {
  if (!modelId) return;
  state.selectedModel = modelId;
  const activeConv = getActiveConversation();
  if (activeConv) activeConv.model = modelId;
  try {
    localStorage.setItem('unjess_last_selected_model', modelId);
  } catch (e) {}

  const mObj = (explicitProviderId
    ? state.models.find(m => m.id === modelId && normalizeProviderId(m.provider, m.provider_id) === explicitProviderId)
    : (state.models.find(m => m.id === modelId && normalizeProviderId(m.provider, m.provider_id) === state.selectedProvider)
      || state.models.find(m => m.id === modelId && normalizeProviderId(m.provider, m.provider_id) === 'ollama')))
    || state.models.find(m => m.id === modelId)
    || { id: modelId, name: modelId, desc: 'Selected language model' };

  let matchedProvider = normalizeProviderId(mObj?.provider, explicitProviderId || mObj?.provider_id || '');
  if (matchedProvider) {
    state.selectedProvider = matchedProvider;
    if (state.settings) state.settings.provider = matchedProvider;
    const provSelect = document.getElementById('settings-provider');
    if (provSelect && Array.from(provSelect.options).some(o => o.value === matchedProvider)) {
      provSelect.value = matchedProvider;
    }
  }

  if (persist) {
    // Asynchronously persist selected model and provider to ~/.unjess/config.yaml
    const payload = { default_model: modelId };
    if (matchedProvider) payload.provider = matchedProvider;
    fetch(`${API_BASE}/api/studio/settings`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    }).catch(() => {});
  }

  const pillText = document.getElementById('active-model-text');
  const inspName = document.getElementById('inspector-model-name');
  const inspDesc = document.getElementById('inspector-model-desc');
  const settingsSelect = document.getElementById('settings-default-model');

  if (pillText) pillText.textContent = mObj.id;
  if (inspName) inspName.textContent = mObj.id;
  if (inspDesc) inspDesc.textContent = mObj.desc || 'Active coding model';
  if (settingsSelect && Array.from(settingsSelect.options).some(o => o.value === modelId)) {
    settingsSelect.value = modelId;
  }
  if (typeof updateComposerContextIndicator === 'function') {
    updateComposerContextIndicator(activeConv);
  }

  updateEffortBadgesUI();

  document.getElementById('model-menu')?.classList.add('hidden');
  document.getElementById('inspector-model-menu')?.classList.add('hidden');
  populateAllModelSelectors();
}

function getModelStarKey(m) {
  if (!m || !m.id) return '';
  const provId = normalizeProviderId(m.provider, m.provider_id) || String(m.provider || 'other').toLowerCase().trim();
  return `${provId}::${m.id}`;
}

function isModelStarred(m) {
  if (!m || !m.id || !Array.isArray(state.starredModels) || state.starredModels.length === 0) return false;
  const key = getModelStarKey(m);
  return state.starredModels.includes(key) || state.starredModels.includes(m.id);
}

function getStarredModelsOrdered(modelsList) {
  const list = Array.isArray(modelsList) ? modelsList : (state.models || []);
  if (!Array.isArray(state.starredModels) || state.starredModels.length === 0 || list.length === 0) return [];
  const starred = [];
  const seen = new Set();
  state.starredModels.forEach(entry => {
    list.forEach(m => {
      const composite = getModelStarKey(m);
      if ((entry === composite || entry === m.id) && !seen.has(composite)) {
        seen.add(composite);
        starred.push(m);
      }
    });
  });
  return starred;
}

function toggleStarModel(m) {
  if (!m || !m.id) return;
  if (!Array.isArray(state.starredModels)) state.starredModels = [];
  const key = getModelStarKey(m);
  if (isModelStarred(m)) {
    state.starredModels = state.starredModels.filter(x => x !== key && x !== m.id);
  } else {
    state.starredModels = [key, ...state.starredModels.filter(x => x !== key && x !== m.id)];
  }
  try {
    localStorage.setItem('unjess_starred_models', JSON.stringify(state.starredModels));
  } catch (e) {}
  if (state.settings) state.settings.starred_models = [...state.starredModels];
  fetch(`${API_BASE}/api/studio/settings`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ starred_models: state.starredModels })
  }).catch(() => {});
  refreshModelMenuListsOnly();
  populateSelectDropdownsWithModels();
}

function filterModelsByQuery(modelsList, rawQuery) {
  const list = Array.isArray(modelsList) ? modelsList : [];
  const q = String(rawQuery || '').trim().toLowerCase();
  if (!q) return list;
  const tokens = q.split(/\s+/).filter(Boolean);
  return list.filter(m => {
    const hay = `${m.id || ''} ${m.name || ''} ${m.provider || ''} ${m.provider_id || ''} ${m.desc || ''}`.toLowerCase();
    return tokens.every(tok => hay.includes(tok));
  });
}

function createModelOptionRowEl(m, kbHighlight = false) {
  const mProvId = normalizeProviderId(m.provider, m.provider_id);
  const isSel = m.id === state.selectedModel && (!state.selectedProvider || !mProvId || mProvId === state.selectedProvider);
  const starred = isModelStarred(m);
  const hasEffort = modelSupportsEffort(m.id, m.provider);

  const row = document.createElement('div');
  row.setAttribute('data-model-row', '1');
  row.setAttribute('data-model-id', m.id);
  row.setAttribute('data-provider-id', mProvId || '');
  row.className = `group w-full text-left px-2 py-1.5 rounded-lg hover:bg-zinc-800/90 flex items-center justify-between text-xs font-mono transition my-0.5 cursor-pointer ${
    kbHighlight
      ? 'bg-sky-950/50 border border-sky-500/40 text-white'
      : isSel
        ? 'text-white font-semibold bg-zinc-800/90 border border-zinc-700'
        : 'text-zinc-300 hover:text-white border border-transparent'
  }`;

  const starSvg = starred
    ? `<svg class="w-3.5 h-3.5 text-amber-400 fill-amber-400" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>`
    : `<svg class="w-3.5 h-3.5 text-zinc-600 group-hover:text-zinc-300 hover:text-amber-300 transition" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>`;

  const checkSvg = isSel
    ? `<svg class="w-3.5 h-3.5 text-zinc-100 flex-shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><polyline points="20 6 9 17 4 12"/></svg>`
    : '';

  const ctxBadge = m.context_window ? formatTokShort(m.context_window) : '';
  const cliffTok = Number(m.pricing?.long_context_threshold || 0);
  const autoBudget = Number(m.auto_compact_budget || m.auto_compact_tokens || 0);
  const tipParts = [];
  if (m.context_window) tipParts.push(`Window: ${Number(m.context_window).toLocaleString()} tokens`);
  if (autoBudget > 0) tipParts.push(`Auto-compact: ${autoBudget.toLocaleString()}`);
  if (m.wire_mode) tipParts.push(`Wire: ${m.wire_mode}`);
  if (m.pricing) {
    if (m.pricing.is_free_local) {
      tipParts.push('Cost: Free (local)');
    } else if (typeof m.pricing.input_per_1m === 'number') {
      tipParts.push(`$${m.pricing.input_per_1m}/$${m.pricing.output_per_1m || 0} per 1M`);
    }
    if (cliffTok > 0) tipParts.push(`Pricing cliff: ${formatTokShort(cliffTok)}`);
    if (m.pricing.pricing_note) tipParts.push(m.pricing.pricing_note);
  }
  if (tipParts.length > 0) row.title = tipParts.join(' • ');

  const metaSub = [];
  if (m.desc || m.name || m.provider) metaSub.push(m.desc || m.name || m.provider);
  if (cliffTok > 0) metaSub.push(`cliff @ ${formatTokShort(cliffTok)}`);
  if (m.wire_mode) metaSub.push(m.wire_mode.replace(/_/g, ' '));

  row.innerHTML = `
    <div class="flex items-start space-x-2 min-w-0 flex-1 pr-2">
      <button type="button" class="model-star-btn mt-0.5 p-0.5 rounded hover:bg-zinc-700/60 flex-shrink-0 focus:outline-none" title="${starred ? 'Unstar model' : 'Star model (pin to top)'}">
        ${starSvg}
      </button>
      <div class="truncate min-w-0 flex-1">
        <div class="truncate flex items-center space-x-1.5">
          <span class="truncate">${escapeHtml(m.id)}</span>
          <span class="text-[9px] px-1 py-0.2 rounded bg-zinc-900 text-zinc-400 border border-zinc-700/70 flex-shrink-0">${escapeHtml(m.provider || (m.is_cloud ? 'Cloud' : 'Local'))}</span>
          ${ctxBadge ? `<span class="text-[9px] px-1 py-0.2 rounded bg-zinc-900 text-zinc-300 border border-zinc-700/60 flex-shrink-0">${escapeHtml(ctxBadge)}</span>` : ''}
          ${hasEffort ? `<span class="text-[9px] px-1 py-0.2 rounded bg-sky-950/60 text-sky-300 border border-sky-500/30 flex-shrink-0" title="Supports Reasoning Effort Levels">Effort</span>` : ''}
          ${cliffTok > 0 ? `<span class="text-[9px] px-1 py-0.2 rounded bg-amber-950/60 text-amber-300 border border-amber-500/30 flex-shrink-0" title="Long-context pricing increases above ${escapeHtml(formatTokShort(cliffTok))} input tokens">${escapeHtml(formatTokShort(cliffTok))} cliff</span>` : ''}
        </div>
        <div class="text-[10px] text-zinc-500 font-sans truncate">${escapeHtml(metaSub.join(' · '))}</div>
      </div>
    </div>
    ${checkSvg}
  `;

  const starBtn = row.querySelector('.model-star-btn');
  starBtn?.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    toggleStarModel(m);
  });

  row.addEventListener('click', (e) => {
    e.stopPropagation();
    setModel(m.id, true, mProvId);
  });

  return row;
}

function renderSingleModelMenuResults(menu) {
  if (!menu) return;
  const resultsEl = menu.querySelector('.model-menu-results');
  const searchInput = menu.querySelector('.model-search-input');
  const clearBtn = menu.querySelector('.model-search-clear');
  const countBadge = menu.querySelector('.model-search-count');
  if (!resultsEl) return;

  const query = state.modelSearchQuery || '';
  if (searchInput && document.activeElement !== searchInput && searchInput.value !== query) {
    searchInput.value = query;
  }
  if (clearBtn) {
    clearBtn.classList.toggle('hidden', !query);
  }

  const prevScroll = resultsEl.scrollTop;
  resultsEl.innerHTML = '';

  if (!state.models || state.models.length === 0) {
    if (countBadge) countBadge.textContent = '0';
    const emptyDiv = document.createElement('div');
    emptyDiv.className = 'p-3 text-center text-xs text-zinc-400';
    emptyDiv.innerHTML = `
      <div class="font-medium text-zinc-300">No models detected</div>
      <div class="text-[10px] text-zinc-500 mt-1">Start Ollama locally or enter API keys in Settings</div>
      <button type="button" onclick="switchTab('settings')" class="mt-2 text-[11px] px-2.5 py-1 bg-zinc-800 hover:bg-zinc-700 text-zinc-200 rounded border border-zinc-700 transition">
        Open Settings
      </button>
    `;
    resultsEl.appendChild(emptyDiv);
    menu._flatRenderedModels = [];
    return;
  }

  const filtered = filterModelsByQuery(state.models, query);
  if (countBadge) {
    countBadge.textContent = query ? `${filtered.length}/${state.models.length}` : `${state.models.length}`;
  }

  if (filtered.length === 0) {
    const noMatch = document.createElement('div');
    noMatch.className = 'py-6 px-3 text-center text-xs text-zinc-400';
    noMatch.innerHTML = `
      <div class="text-zinc-300 font-medium">No models match "${escapeHtml(query)}"</div>
      <div class="text-[10px] text-zinc-500 mt-1 font-sans">Try searching by model name (claude, gpt, gemini) or provider (anthropic, ollama)</div>
    `;
    resultsEl.appendChild(noMatch);
    menu._flatRenderedModels = [];
    return;
  }

  const flatOrder = [];
  let rowCursor = 0;
  const kbIdx = typeof menu._kbIndex === 'number' ? menu._kbIndex : -1;

  // 1. Starred / Pinned Models ALWAYS ON TOP
  const starredFiltered = getStarredModelsOrdered(filtered);
  if (starredFiltered.length > 0) {
    const starHeader = document.createElement('div');
    starHeader.className = 'px-2 py-1 mb-0.5 text-[10px] font-semibold text-amber-300 uppercase tracking-wider flex items-center justify-between';
    starHeader.innerHTML = `
      <span class="flex items-center space-x-1">
        <svg class="w-3 h-3 text-amber-400 fill-amber-400" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>
        <span>Starred</span>
      </span>
      <span class="text-[9px] text-amber-400/80 font-mono">${starredFiltered.length}</span>
    `;
    resultsEl.appendChild(starHeader);

    starredFiltered.forEach(m => {
      const isKb = (rowCursor === kbIdx);
      const rowEl = createModelOptionRowEl(m, isKb);
      resultsEl.appendChild(rowEl);
      flatOrder.push({ model: m, el: rowEl });
      rowCursor++;
    });
  }

  // 2. Provider-grouped models
  const groups = {};
  filtered.forEach(m => {
    const prov = m.provider || 'Other';
    if (!groups[prov]) groups[prov] = [];
    groups[prov].push(m);
  });

  Object.entries(groups).forEach(([providerName, groupModels]) => {
    const grpHeader = document.createElement('div');
    grpHeader.className = 'px-2 py-1 mt-2 mb-0.5 text-[10px] font-semibold text-zinc-400 uppercase tracking-wider flex items-center justify-between';
    grpHeader.innerHTML = `
      <span>${escapeHtml(providerName)}</span>
      <span class="text-[9px] text-zinc-500 font-mono">${groupModels.length}</span>
    `;
    resultsEl.appendChild(grpHeader);

    groupModels.forEach(m => {
      const isKb = (rowCursor === kbIdx);
      const rowEl = createModelOptionRowEl(m, isKb);
      resultsEl.appendChild(rowEl);
      flatOrder.push({ model: m, el: rowEl });
      rowCursor++;
    });
  });

  menu._flatRenderedModels = flatOrder;
  resultsEl.scrollTop = prevScroll;
}

function refreshModelMenuListsOnly() {
  const bottomMenu = document.getElementById('model-menu');
  const rightMenu = document.getElementById('inspector-model-menu');
  [bottomMenu, rightMenu].forEach(menu => {
    if (menu && menu.querySelector('.model-menu-results')) {
      renderSingleModelMenuResults(menu);
    }
  });
}

function appendGroupedModelOptgroups(selectEl, modelsList, selectedVal) {
  if (!selectEl || !Array.isArray(modelsList) || modelsList.length === 0) return;
  const starred = getStarredModelsOrdered(modelsList);
  if (starred.length > 0) {
    const starGroup = document.createElement('optgroup');
    starGroup.label = `Starred (${starred.length})`;
    starred.forEach(m => {
      const opt = document.createElement('option');
      opt.value = m.id;
      opt.textContent = `${m.id} [${m.provider || 'Model'}]`;
      if (selectedVal && m.id === selectedVal) opt.selected = true;
      starGroup.appendChild(opt);
    });
    selectEl.appendChild(starGroup);
  }

  const groups = {};
  modelsList.forEach(m => {
    const prov = m.provider || 'Other';
    if (!groups[prov]) groups[prov] = [];
    groups[prov].push(m);
  });
  Object.entries(groups).forEach(([providerName, groupModels]) => {
    const optgroup = document.createElement('optgroup');
    optgroup.label = `${providerName} (${groupModels.length})`;
    groupModels.forEach(m => {
      const opt = document.createElement('option');
      opt.value = m.id;
      opt.textContent = `${m.id}${m.name && m.name !== m.id ? ' (' + m.name + ')' : ''}`;
      if (selectedVal && m.id === selectedVal && !Array.from(selectEl.options).some(o => o.selected)) {
        opt.selected = true;
      }
      optgroup.appendChild(opt);
    });
    selectEl.appendChild(optgroup);
  });
}

function populateSelectDropdownsWithModels() {
  const settingsSelect = document.getElementById('settings-default-model');
  if (settingsSelect) {
    const prev = state.selectedModel || localStorage.getItem('unjess_last_selected_model') || state.settings?.default_model;
    settingsSelect.innerHTML = '';
    if (!state.models || state.models.length === 0) {
      const opt = document.createElement('option');
      opt.value = '';
      opt.textContent = '-- No models detected --';
      settingsSelect.appendChild(opt);
    } else {
      appendGroupedModelOptgroups(settingsSelect, state.models, prev);
      if (prev && Array.from(settingsSelect.options).some(o => o.value === prev)) {
        settingsSelect.value = prev;
      }
    }

    if (!settingsSelect.dataset.listenerAttached) {
      settingsSelect.dataset.listenerAttached = 'true';
      settingsSelect.addEventListener('change', (e) => {
        if (e.target.value) {
          setModel(e.target.value);
        }
      });
    }
  }

  // Subagent worker model selectors (Inspector & Settings)
  const subagentSelect = document.getElementById('inspector-subagent-model-select');
  const settingsSubSelect = document.getElementById('settings-subagent-model');
  const quickSpawnSelect = document.getElementById('quick-spawn-model-select');

  const currentSubagentVal = state.settings?.ask_before_subagent_spawn ? 'ask' : (state.settings?.subagent_model || 'inherit');

  [subagentSelect, settingsSubSelect].forEach(sel => {
    if (!sel) return;
    const prev = sel.value || currentSubagentVal;
    sel.innerHTML = `
      <option value="inherit">Inherit Main Model (${state.selectedModel || 'active'})</option>
      <option value="ask">Ask Me Before Spawning (Pick model per subagent)</option>
    `;
    if (state.models && state.models.length > 0) {
      appendGroupedModelOptgroups(sel, state.models, '');
    }
    if (prev && Array.from(sel.options).some(o => o.value === prev)) {
      sel.value = prev;
    } else {
      sel.value = currentSubagentVal;
    }
  });

  const modeBadge = document.getElementById('inspector-subagent-mode-badge');
  if (modeBadge) {
    const val = subagentSelect ? subagentSelect.value : currentSubagentVal;
    modeBadge.textContent = val === 'ask' ? 'ask user' : (val === 'inherit' ? 'inherit' : (val.length > 12 ? val.slice(0, 10) + '..' : val));
  }

  if (subagentSelect && !subagentSelect.dataset.listenerAttached) {
    subagentSelect.dataset.listenerAttached = 'true';
    subagentSelect.addEventListener('change', async (e) => {
      const val = e.target.value;
      const isAsk = val === 'ask';
      if (!state.settings) state.settings = {};
      state.settings.subagent_model = val;
      state.settings.ask_before_subagent_spawn = isAsk;
      if (settingsSubSelect) settingsSubSelect.value = val;
      if (modeBadge) {
        modeBadge.textContent = isAsk ? 'ask user' : (val === 'inherit' ? 'inherit' : (val.length > 12 ? val.slice(0, 10) + '..' : val));
      }
      try {
        await fetch(`${API_BASE}/api/studio/settings`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ subagent_model: val, ask_before_subagent_spawn: isAsk })
        });
        showToast(isAsk ? 'Subagent mode: Ask before spawning' : `Default subagent model: ${val}`, 'info');
      } catch (err) {
        console.warn('Failed saving subagent model setting:', err);
      }
    });
  }

  if (settingsSubSelect && !settingsSubSelect.dataset.listenerAttached) {
    settingsSubSelect.dataset.listenerAttached = 'true';
    settingsSubSelect.addEventListener('change', (e) => {
      const val = e.target.value;
      if (subagentSelect) {
        subagentSelect.value = val;
        subagentSelect.dispatchEvent(new Event('change'));
      }
    });
  }

  // Quick Spawn modal selector
  if (quickSpawnSelect) {
    const prevQuick = quickSpawnSelect.value || 'inherit';
    quickSpawnSelect.innerHTML = `
      <option value="inherit">Inherit Main Model (${state.selectedModel || 'active'})</option>
    `;
    if (state.models && state.models.length > 0) {
      appendGroupedModelOptgroups(quickSpawnSelect, state.models, '');
    }
    if (prevQuick && Array.from(quickSpawnSelect.options).some(o => o.value === prevQuick)) {
      quickSpawnSelect.value = prevQuick;
    } else {
      quickSpawnSelect.value = 'inherit';
    }
  }
}

function populateAllModelSelectors() {
  const bottomMenu = document.getElementById('model-menu');
  const rightMenu = document.getElementById('inspector-model-menu');

  const activeEffort = normalizeEffortTier(state.reasoningEffort) || 'high';
  const activeSupportsEffort = modelSupportsEffort(state.selectedModel, state.selectedProvider);
  const effortLevels = getEffortTierDefinitions(state.selectedModel, state.selectedProvider);
  const effortCols = Math.max(2, Math.min(7, effortLevels.length));

  [bottomMenu, rightMenu].forEach(menu => {
    if (!menu) return;
    menu.innerHTML = '';
    menu._kbIndex = -1;

    // Pinned Header Wrapper (Search Box + Reasoning Effort Bar)
    const topControls = document.createElement('div');
    topControls.className = 'p-1.5 pb-1 bg-unjessCard border-b border-white/10 space-y-1.5 flex-shrink-0';
    topControls.addEventListener('click', (e) => e.stopPropagation());

    topControls.innerHTML = `
      <div class="relative flex items-center">
        <svg class="w-3.5 h-3.5 text-zinc-500 absolute left-2.5 pointer-events-none" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/></svg>
        <input type="text"
          value="${escapeHtml(state.modelSearchQuery || '')}"
          placeholder="Search models or providers (claude, gpt, gemini...)"
          autocomplete="off"
          spellcheck="false"
          class="model-search-input w-full bg-zinc-950/95 text-white placeholder-zinc-500 text-[11px] font-mono pl-8 pr-14 py-1.5 rounded-lg border border-white/10 focus:outline-none focus:border-sky-500/60 transition" />
        <div class="absolute right-2 flex items-center space-x-1">
          <button type="button" class="model-search-clear ${(state.modelSearchQuery ? '' : 'hidden')} text-zinc-500 hover:text-zinc-200 p-0.5 rounded" title="Clear search">
            <svg class="w-3 h-3" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
          </button>
          <span class="model-search-count text-[9px] font-mono text-zinc-500 px-1 py-0.2 rounded bg-zinc-900 border border-white/5">${(state.models || []).length}</span>
        </div>
      </div>
      <div class="p-1.5 rounded-lg bg-zinc-950/95 border border-white/10 space-y-1 select-none">
        <div class="flex items-center justify-between text-[10px]">
          <span class="font-semibold text-zinc-300 uppercase tracking-wider flex items-center space-x-1">
            <i data-lucide="zap" class="w-3 h-3 text-sky-400"></i><span>Reasoning Effort</span>
          </span>
          <span class="text-[9px] font-mono px-1.5 py-0.2 rounded ${
            activeSupportsEffort
              ? 'bg-sky-950/70 text-sky-300 border border-sky-500/30'
              : 'bg-zinc-900 text-zinc-500 border border-zinc-800'
          }">${activeSupportsEffort ? 'Supported' : 'Model Default'}</span>
        </div>
        <div class="grid gap-1" style="grid-template-columns: repeat(${effortCols}, minmax(0, 1fr));">
          ${effortLevels.map(lvl => {
            const isSelected = lvl.id === activeEffort;
            return `
              <button type="button"
                data-effort-level="${escapeHtml(lvl.id)}"
                title="${escapeHtml(lvl.tip)}"
                class="effort-level-pill-btn py-1 px-1 rounded-md text-[10px] font-mono transition ${
                  isSelected
                    ? 'font-semibold bg-sky-500/20 text-sky-200 border border-sky-400/60 shadow-sm'
                    : 'text-zinc-400 hover:text-white bg-zinc-900/90 hover:bg-zinc-800 border border-zinc-800'
                }">
                ${escapeHtml(lvl.label)}
              </button>
            `;
          }).join('')}
        </div>
      </div>
    `;

    topControls.querySelectorAll('.effort-level-pill-btn').forEach(btn => {
      btn.addEventListener('click', (e) => {
        e.stopPropagation();
        const lvl = btn.getAttribute('data-effort-level');
        if (lvl) setReasoningEffort(lvl, true);
      });
    });

    const searchInput = topControls.querySelector('.model-search-input');
    const clearBtn = topControls.querySelector('.model-search-clear');

    searchInput?.addEventListener('input', (e) => {
      state.modelSearchQuery = e.target.value || '';
      menu._kbIndex = state.modelSearchQuery.trim() ? 0 : -1;
      refreshModelMenuListsOnly();
      const resEl = menu.querySelector('.model-menu-results');
      if (resEl) resEl.scrollTop = 0;
    });

    searchInput?.addEventListener('keydown', (e) => {
      const items = menu._flatRenderedModels || [];
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (items.length > 0) {
          menu._kbIndex = ((typeof menu._kbIndex === 'number' ? menu._kbIndex : -1) + 1) % items.length;
          renderSingleModelMenuResults(menu);
          menu._flatRenderedModels?.[menu._kbIndex]?.el?.scrollIntoView({ block: 'nearest' });
        }
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        if (items.length > 0) {
          const cur = (typeof menu._kbIndex === 'number' && menu._kbIndex >= 0) ? menu._kbIndex : 0;
          menu._kbIndex = (cur - 1 + items.length) % items.length;
          renderSingleModelMenuResults(menu);
          menu._flatRenderedModels?.[menu._kbIndex]?.el?.scrollIntoView({ block: 'nearest' });
        }
      } else if (e.key === 'Enter') {
        e.preventDefault();
        const idx = (typeof menu._kbIndex === 'number' && menu._kbIndex >= 0) ? menu._kbIndex : 0;
        const picked = items[idx]?.model;
        if (picked) {
          const provId = normalizeProviderId(picked.provider, picked.provider_id);
          setModel(picked.id, true, provId);
        }
      } else if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        if (state.modelSearchQuery) {
          state.modelSearchQuery = '';
          searchInput.value = '';
          menu._kbIndex = -1;
          refreshModelMenuListsOnly();
        } else {
          menu.classList.add('hidden');
        }
      }
    });

    clearBtn?.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      state.modelSearchQuery = '';
      if (searchInput) {
        searchInput.value = '';
        searchInput.focus();
      }
      menu._kbIndex = -1;
      refreshModelMenuListsOnly();
    });

    menu.appendChild(topControls);

    const resultsContainer = document.createElement('div');
    resultsContainer.className = 'model-menu-results flex-1 overflow-y-auto px-1.5 pb-1.5 min-h-0';
    menu.appendChild(resultsContainer);

    renderSingleModelMenuResults(menu);
  });

  populateSelectDropdownsWithModels();
  lucide.createIcons();
}

