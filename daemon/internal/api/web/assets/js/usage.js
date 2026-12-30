    // -------------------------------------------------------------------------
// 7b. USAGE, BUDGET & CONTEXT WINDOW INSPECTOR (/budget, /context)
// -------------------------------------------------------------------------
let _lastUsageData = null;
let _lastContextData = null;

function closeUsageContextModal() {
  const modal = document.getElementById('usage-context-modal');
  if (modal) modal.classList.add('hidden');
}

function switchUsageContextTab(tab) {
  const btnBudget = document.getElementById('tab-btn-budget');
  const btnContext = document.getElementById('tab-btn-context');
  const viewBudget = document.getElementById('usage-view-budget');
  const viewContext = document.getElementById('usage-view-context');

  if (tab === 'context') {
    if (btnBudget) btnBudget.className = 'px-3 py-1 rounded-md transition font-medium flex items-center space-x-1.5 text-zinc-400 hover:text-white';
    if (btnContext) btnContext.className = 'px-3 py-1 rounded-md transition font-medium flex items-center space-x-1.5 bg-zinc-800 text-white shadow-sm';
    if (viewBudget) viewBudget.classList.add('hidden');
    if (viewContext) viewContext.classList.remove('hidden');
  } else {
    if (btnBudget) btnBudget.className = 'px-3 py-1 rounded-md transition font-medium flex items-center space-x-1.5 bg-zinc-800 text-white shadow-sm';
    if (btnContext) btnContext.className = 'px-3 py-1 rounded-md transition font-medium flex items-center space-x-1.5 text-zinc-400 hover:text-white';
    if (viewBudget) viewBudget.classList.remove('hidden');
    if (viewContext) viewContext.classList.add('hidden');
  }
  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons();
  }
}

function formatNumber(num) {
  if (typeof num !== 'number' || isNaN(num)) return '0';
  return num.toLocaleString();
}

function calcFallbackModelPricing(modelId, inputTokens, outputTokens) {
  const meta = (typeof getModelMeta === 'function') ? getModelMeta(modelId) : null;
  if (meta && meta.pricing) {
    if (meta.pricing.is_free_local) return 0;
    const inRate = Number(meta.pricing.input_per_1m || 0) / 1000000;
    const outRate = Number(meta.pricing.output_per_1m || 0) / 1000000;
    return (inputTokens * inRate) + (outputTokens * outRate);
  }
  return 0;
}

function getFallbackProviderLabel(modelId) {
  const meta = (typeof getModelMeta === 'function') ? getModelMeta(modelId) : null;
  if (meta && meta.provider) return meta.provider;
  const low = String(modelId || '').toLowerCase();
  if (low.includes('claude')) return 'Anthropic';
  if (low.includes('gpt') || low.startsWith('o1') || low.startsWith('o3') || low.startsWith('o4')) return 'OpenAI';
  if (low.includes('gemini')) return 'Google';
  if (low.includes('deepseek')) return 'DeepSeek';
  if (low.includes('qwen')) return 'Qwen';
  if (low.includes('kimi') || low.includes('moonshot')) return 'Kimi';
  if (low.includes('glm')) return 'Z.ai';
  if (low.includes('minimax')) return 'MiniMax';
  if (low.includes('grok')) return 'xAI';
  if (low.includes('mistral') || low.includes('codestral')) return 'Mistral';
  return 'Local / Unknown';
}

function generateFallbackUsageData(conv) {
  const convs = Array.isArray(state.conversations) ? state.conversations : [];
  const charsPerTok = Number(state.modelDefaults?.chars_per_token || 4.0);
  const now = Date.now();
  const ONE_DAY = 24 * 3600 * 1000;
  const ONE_WEEK = 7 * ONE_DAY;
  const ONE_MONTH = 30 * ONE_DAY;
  const ONE_YEAR = 365 * ONE_DAY;

  function calcBucket(list) {
    let inputTokens = 0;
    let outputTokens = 0;
    let costUsd = 0;
    let turnsCount = 0;
    list.forEach(c => {
      const convModel = c.model || state.selectedModel || '';
      (c.turns || []).forEach(t => {
        turnsCount++;
        const turnModel = t.model || convModel;
        const textLen = (t.text || '').length;
        const estTok = Math.max(1, Math.round(textLen / charsPerTok));
        if (t.role === 'user') {
          inputTokens += estTok;
          costUsd += calcFallbackModelPricing(turnModel, estTok, 0);
        } else {
          let outTok = estTok;
          if (Array.isArray(t.toolCalls)) {
            t.toolCalls.forEach(tc => {
              outTok += Math.round(JSON.stringify(tc).length / charsPerTok);
            });
          }
          outputTokens += outTok;
          costUsd += calcFallbackModelPricing(turnModel, 0, outTok);
        }
      });
    });
    return {
      total_tokens: inputTokens + outputTokens,
      input_tokens: inputTokens,
      output_tokens: outputTokens,
      cost_usd: costUsd,
      turns_count: turnsCount
    };
  }

  const sessionBucket = calcBucket(conv ? [conv] : []);
  const todayConvs = convs.filter(c => (now - new Date(c.updated_at || c.created_at || now).getTime()) <= ONE_DAY);
  const weekConvs = convs.filter(c => (now - new Date(c.updated_at || c.created_at || now).getTime()) <= ONE_WEEK);
  const monthConvs = convs.filter(c => (now - new Date(c.updated_at || c.created_at || now).getTime()) <= ONE_MONTH);
  const yearConvs = convs.filter(c => (now - new Date(c.updated_at || c.created_at || now).getTime()) <= ONE_YEAR);

  const modelMap = {};
  convs.forEach(c => {
    (c.turns || []).forEach(t => {
      const m = t.model || c.model || state.selectedModel || 'unknown';
      if (!modelMap[m]) {
        modelMap[m] = { model: m, provider: getFallbackProviderLabel(m), input_tokens: 0, output_tokens: 0, total_tokens: 0, cost_usd: 0, turns_count: 0 };
      }
      modelMap[m].turns_count++;
      const textLen = (t.text || '').length;
      const estTok = Math.max(1, Math.round(textLen / charsPerTok));
      if (t.role === 'user') {
        modelMap[m].input_tokens += estTok;
      } else {
        modelMap[m].output_tokens += estTok;
      }
      modelMap[m].total_tokens = modelMap[m].input_tokens + modelMap[m].output_tokens;
      modelMap[m].cost_usd = calcFallbackModelPricing(m, modelMap[m].input_tokens, modelMap[m].output_tokens);
    });
  });

  if (Object.keys(modelMap).length === 0) {
    const defaultM = state.selectedModel || 'unknown';
    modelMap[defaultM] = {
      model: defaultM,
      provider: getFallbackProviderLabel(defaultM),
      input_tokens: sessionBucket.input_tokens,
      output_tokens: sessionBucket.output_tokens,
      total_tokens: sessionBucket.total_tokens,
      cost_usd: sessionBucket.cost_usd,
      turns_count: 0
    };
  }

  return {
    is_offline_fallback: true,
    periods: {
      session: sessionBucket,
      today: calcBucket(todayConvs.length ? todayConvs : convs),
      week: calcBucket(weekConvs.length ? weekConvs : convs),
      month: calcBucket(monthConvs.length ? monthConvs : convs),
      year: calcBucket(yearConvs.length ? yearConvs : convs)
    },
    models: Object.values(modelMap)
  };
}

function generateFallbackContextData(conv) {
  const convs = Array.isArray(state.conversations) ? state.conversations : [];
  const charsPerTok = Number(state.modelDefaults?.chars_per_token || 4.0);
  const baseOverhead = Number(state.modelDefaults?.base_overhead_tokens || 0);
  let userTokens = 0;
  let agentTokens = 0;
  let toolTokens = 0;
  let attachmentTokens = 0;

  if (conv && Array.isArray(conv.turns)) {
    const startIdx = Math.max(0, Number(conv.compacted_up_to || 0));
    if (conv.compacted_summary) {
      agentTokens += Math.max(1, Math.round(String(conv.compacted_summary).length / charsPerTok));
    }
    for (let i = startIdx; i < conv.turns.length; i++) {
      const t = conv.turns[i];
      if (!t) continue;
      const tok = Math.max(1, Math.round((t.text || '').length / charsPerTok));
      if (t.role === 'user') userTokens += tok;
      else agentTokens += tok;
      if (Array.isArray(t.images) && t.images.length) attachmentTokens += t.images.length * 1024;
      if (Array.isArray(t.toolCalls)) {
        t.toolCalls.forEach(tc => {
          toolTokens += Math.max(1, Math.round(JSON.stringify(tc).length / charsPerTok));
        });
      }
    }
  }

  const activeModel = state.selectedModel || conv?.model || '';
  const modelMeta = (typeof getModelMeta === 'function') ? getModelMeta(activeModel) : null;
  const contextLimit = (typeof getEffectiveContextWindow === 'function')
    ? getEffectiveContextWindow(activeModel)
    : Number(state.modelDefaults?.context_limit || 32768);
  const autoCompactBudget = (typeof getEffectiveAutoCompactBudget === 'function')
    ? getEffectiveAutoCompactBudget(activeModel)
    : Math.max(16000, Math.round(contextLimit * 0.65));
  const cliffTokens = Number(modelMeta?.pricing?.long_context_threshold || 0);

  const totalContextTokens = baseOverhead + userTokens + agentTokens + toolTokens + attachmentTokens;
  const pct = contextLimit > 0 ? (totalContextTokens / contextLimit) * 100 : 0;

  const sessions = convs.map(c => {
    let tok = baseOverhead;
    const startIdx = Math.max(0, Number(c.compacted_up_to || 0));
    if (c.compacted_summary) {
      tok += Math.max(1, Math.round(String(c.compacted_summary).length / charsPerTok));
    }
    const turns = Array.isArray(c.turns) ? c.turns : [];
    for (let i = startIdx; i < turns.length; i++) {
      const t = turns[i];
      if (!t) continue;
      tok += Math.max(1, Math.round((t.text || '').length / charsPerTok));
      if (Array.isArray(t.images) && t.images.length) tok += t.images.length * 1024;
      if (Array.isArray(t.toolCalls)) {
        t.toolCalls.forEach(tc => {
          tok += Math.max(1, Math.round(JSON.stringify(tc).length / charsPerTok));
        });
      }
    }
    const wsName = c.workspace ? (c.workspace.split(/[/\\]/).filter(Boolean).pop() || c.workspace) : 'quick';
    const sessModel = (turns.length && turns[turns.length - 1].model) || c.model || activeModel || 'unknown';
    const limit = (typeof getEffectiveContextWindow === 'function')
      ? getEffectiveContextWindow(sessModel)
      : contextLimit;
    return {
      id: c.id,
      title: c.title || 'Untitled Session',
      workspace: wsName,
      model: sessModel,
      turns_count: turns.length,
      context_tokens: tok,
      context_limit: limit,
      pct: limit > 0 ? (tok / limit) * 100 : 0
    };
  });

  return {
    is_offline_fallback: true,
    model: activeModel,
    context_tokens: totalContextTokens,
    total_context_tokens: totalContextTokens,
    context_limit: contextLimit,
    auto_compact_budget: autoCompactBudget,
    cliff_tokens: cliffTokens,
    percent: pct,
    percentage: pct,
    components: {
      system_prompt: 0,
      tool_schemas: 0,
      memory: 0,
      user_prompts: userTokens,
      agent_responses: agentTokens,
      tool_outputs: toolTokens,
      attachments: attachmentTokens
    },
    sessions: sessions
  };
}

let _budgetSortState = { key: 'cost_usd', dir: 'desc' };
let _contextSortState = { key: '', dir: 'desc' };

function sortBudgetModels(key) {
  if (_budgetSortState.key === key) {
    _budgetSortState.dir = _budgetSortState.dir === 'desc' ? 'asc' : 'desc';
  } else {
    _budgetSortState.key = key;
    // Default to highest-first ('desc') for numbers, A-Z ('asc') for text
    _budgetSortState.dir = (key === 'model' || key === 'provider') ? 'asc' : 'desc';
  }
  if (_lastUsageData) {
    renderBudgetView(_lastUsageData);
  }
}
window.sortBudgetModels = sortBudgetModels;

function sortContextSessions(key) {
  if (_contextSortState.key === key) {
    _contextSortState.dir = _contextSortState.dir === 'desc' ? 'asc' : 'desc';
  } else {
    _contextSortState.key = key;
    _contextSortState.dir = (key === 'title' || key === 'workspace' || key === 'model') ? 'asc' : 'desc';
  }
  if (_lastContextData) {
    renderContextView(_lastContextData);
  }
}
window.sortContextSessions = sortContextSessions;

function renderBudgetView(usageData) {
  const container = document.getElementById('budget-periods-container');
  const tbody = document.getElementById('budget-models-tbody');
  if (!container || !tbody) return;

  const p = (usageData && usageData.periods) || {};
  const periodsConfig = [
    { key: 'session', label: 'Current Session' },
    { key: 'today', label: 'Today (24h)' },
    { key: 'week', label: 'This Week (7d)' },
    { key: 'month', label: 'This Month (30d)' },
    { key: 'year', label: 'This Year (365d)' },
    { key: 'all_time', label: 'All Time' }
  ];

  container.innerHTML = periodsConfig.map(cfg => {
    const b = p[cfg.key] || { total_tokens: 0, input_tokens: 0, output_tokens: 0, cost_usd: 0, turns_count: 0 };
    return `
      <div class="p-3 rounded-xl bg-zinc-900/90 border border-unjessBorder space-y-2 flex flex-col justify-between">
        <div class="flex items-center justify-between gap-1 text-[11px] text-zinc-400">
          <span class="font-semibold text-white truncate" title="${cfg.label}">${cfg.label}</span>
          <span class="text-[9px] font-mono px-1.5 py-0.5 rounded bg-zinc-800 text-zinc-400 flex-shrink-0">${formatNumber(b.turns_count || 0)} turns</span>
        </div>
        <div>
          <div class="text-base font-bold text-emerald-400 font-mono tracking-tight">$${(b.cost_usd || 0).toFixed(4)}</div>
          <div class="text-[11px] font-mono text-zinc-300 font-medium">${formatNumber(b.total_tokens || 0)} tokens</div>
        </div>
        <div class="pt-1.5 border-t border-white/5 text-[10px] font-mono text-zinc-400 space-y-0.5">
          <div class="flex items-center justify-between"><span>In:</span><span class="text-zinc-300">${formatNumber(b.input_tokens || 0)}</span></div>
          <div class="flex items-center justify-between"><span>Out:</span><span class="text-zinc-300">${formatNumber(b.output_tokens || 0)}</span></div>
          <div class="flex items-center justify-between"><span>Cache:</span><span class="${(b.cache_read_tokens || 0) > 0 ? 'text-emerald-400' : 'text-zinc-500'}">${(b.cache_read_tokens || 0) > 0 ? `${b.cache_hit_pct || 0}% (−$${(b.cache_saved_usd || 0).toFixed(4)})` : '0%'}</span></div>
        </div>
      </div>
    `;
  }).join('');

  // Update sort header indicators
  document.querySelectorAll('[data-budget-sort-indicator]').forEach(el => {
    const k = el.getAttribute('data-budget-sort-indicator');
    if (k === _budgetSortState.key) {
      el.textContent = _budgetSortState.dir === 'desc' ? '▼' : '▲';
      el.className = 'text-emerald-400 ml-0.5 font-bold';
    } else {
      el.textContent = '↕';
      el.className = 'text-zinc-600 ml-0.5';
    }
  });

  const rawModels = (usageData && Array.isArray(usageData.models)) ? [...usageData.models] : [];
  if (rawModels.length === 0) {
    tbody.innerHTML = `<tr><td colspan="7" class="py-3 px-3 text-center text-zinc-500 font-mono">No model usage recorded yet.</td></tr>`;
  } else {
    const { key, dir } = _budgetSortState;
    const mult = dir === 'desc' ? -1 : 1;
    rawModels.sort((a, b) => {
      if (key === 'model' || key === 'provider') {
        const va = String(a[key] || '').toLowerCase();
        const vb = String(b[key] || '').toLowerCase();
        return va.localeCompare(vb) * mult;
      }
      const na = Number(a[key] || 0);
      const nb = Number(b[key] || 0);
      if (na !== nb) return (na - nb) * mult;
      return (Number(b.total_tokens || 0) - Number(a.total_tokens || 0));
    });

    tbody.innerHTML = rawModels.map(m => `
      <tr class="hover:bg-white/[0.02] transition">
        <td class="py-2.5 px-3 font-semibold text-white">${escapeHtml(m.model || 'Unknown')}</td>
        <td class="py-2.5 px-3 text-zinc-400">${escapeHtml(m.provider || 'Provider')}</td>
        <td class="py-2.5 px-3 text-right text-zinc-400">${formatNumber(m.turns_count || 0)}</td>
        <td class="py-2.5 px-3 text-right text-zinc-300">${formatNumber(m.input_tokens || 0)}</td>
        <td class="py-2.5 px-3 text-right text-zinc-300">${formatNumber(m.output_tokens || 0)}</td>
        <td class="py-2.5 px-3 text-right font-medium text-white">${formatNumber(m.total_tokens || 0)}</td>
        <td class="py-2.5 px-3 text-right font-bold text-emerald-400">$${(m.cost_usd || 0).toFixed(4)}</td>
      </tr>
    `).join('');
  }
}

function formatCompactTokLabel(n) {
  const num = Number(n || 0);
  if (num >= 1000000) return `${(num / 1000000).toFixed(num % 1000000 === 0 ? 0 : 1)}M`;
  if (num >= 1000) return `${Math.round(num / 1000)}K`;
  return formatNumber(num);
}

function resolveCompactionStatusBadge(ctxData, conv) {
  const rawMode = String(
    ctxData?.compaction_mode ||
    ctxData?.last_compaction_mode ||
    ctxData?.compaction_status ||
    (state.lastCompactInfo && (!conv || state.lastCompactInfo.conv_id === conv.id) ? state.lastCompactInfo.mode : '') ||
    conv?.last_compaction_mode ||
    ''
  ).toLowerCase().trim();
  const isFallback = Boolean(
    ctxData?.compaction_fallback ||
    (state.lastCompactInfo && (!conv || state.lastCompactInfo.conv_id === conv.id) ? state.lastCompactInfo.fallback : false)
  );
  if (!rawMode && !isFallback) return null;
  if (isFallback || rawMode.includes('deterministic') || rawMode.includes('fallback')) {
    return { label: 'Deterministic fallback', cls: 'ctx-badge-warn', tip: 'Compaction fell back to deterministic extraction without LLM summarization' };
  }
  if (rawMode.includes('responses') || rawMode.includes('/compact')) {
    return { label: 'Responses /compact', cls: 'ctx-badge-info', tip: 'Native Responses API server-side compaction' };
  }
  if (rawMode.includes('llm') || rawMode.includes('summary')) {
    return { label: 'LLM summary', cls: 'ctx-badge-ok', tip: 'Structured LLM handoff summary compaction' };
  }
  return { label: rawMode, cls: 'ctx-badge-info', tip: 'Last compaction method' };
}

function renderContextView(ctxData) {
  const tokensEl = document.getElementById('context-meter-tokens');
  const pctEl = document.getElementById('context-meter-pct');
  const barEl = document.getElementById('context-meter-bar');
  const titleEl = document.getElementById('context-meter-title');
  const compContainer = document.getElementById('context-components-container');
  const tbody = document.getElementById('context-sessions-tbody');

  const conv = getActiveConversation();
  const activeModel = (ctxData && ctxData.model) || state.selectedModel || conv?.model || '';
  if (titleEl) {
    const baseTitle = conv ? (conv.title || 'Current Session') : 'Current Session';
    titleEl.textContent = activeModel ? `${baseTitle} · ${activeModel}` : baseTitle;
  }

  const comps = (ctxData && ctxData.components) || {};
  const total = Number(ctxData ? (ctxData.context_tokens ?? ctxData.total_context_tokens ?? 0) : 0);
  const limit = Number(ctxData ? (ctxData.context_limit || 0) : 0) ||
    ((typeof getEffectiveContextWindow === 'function') ? getEffectiveContextWindow(activeModel) : 32768);
  const autoBudget = Number(ctxData?.auto_compact_budget || 0) ||
    ((typeof getEffectiveAutoCompactBudget === 'function') ? getEffectiveAutoCompactBudget(activeModel) : 0);
  const pct = (ctxData && typeof ctxData.percent === 'number')
    ? ctxData.percent
    : ((ctxData && typeof ctxData.percentage === 'number')
      ? ctxData.percentage
      : (limit > 0 ? (total / limit) * 100 : 0));
  const autoPct = autoBudget > 0 ? Math.min(999, (total / autoBudget) * 100) : 0;
  const activeModelMeta = (typeof getModelMeta === 'function') ? getModelMeta(activeModel) : null;
  const cliffTokens = (ctxData && typeof ctxData.cliff_tokens === 'number')
    ? ctxData.cliff_tokens
    : Number(activeModelMeta?.pricing?.long_context_threshold || 0);
  const cacheReadTokens = Number(ctxData?.cache_read_tokens ?? 0);
  const cacheInputDenom = Number(ctxData?.prompt_tokens ?? ctxData?.input_tokens ?? total);
  const cacheHitPct = (ctxData && typeof ctxData.cache_hit_pct === 'number')
    ? ctxData.cache_hit_pct
    : ((cacheReadTokens > 0 && cacheInputDenom > 0) ? Math.min(100, (cacheReadTokens / Math.max(cacheInputDenom, cacheReadTokens)) * 100) : 0);

  const mcpLazyCount = Number(ctxData?.mcp_lazy_count ?? 0);
  const mcpEagerCount = Number(ctxData?.mcp_eager_count ?? 0);
  const mcpToolCount = Number(ctxData?.mcp_tool_count ?? (mcpLazyCount + mcpEagerCount));
  const isLive = Boolean(ctxData?.is_live || ctxData?.live);
  const isOffline = Boolean(ctxData?.is_offline_fallback);

  // Unified meter: always show true model-window % alongside auto-compact budget %
  if (tokensEl) {
    const budgetPart = autoBudget > 0 ? `  •  Auto-compact @ ${formatNumber(autoBudget)} (${Math.min(100, Math.round(autoPct))}%)` : '';
    tokensEl.textContent = `${formatNumber(total)} / ${formatNumber(limit)} tokens${budgetPart}`;
  }
  if (pctEl) {
    pctEl.textContent = `${pct.toFixed(1)}% of window`;
    pctEl.className = 'font-semibold font-mono ' + (
      pct > 80 ? 'ctx-text-danger' : (pct > 60 || autoPct >= 95 ? 'ctx-text-warn' : 'ctx-text-ok')
    );
  }
  if (barEl) {
    const clampedWidth = total > 0 ? Math.min(100, Math.max(1, pct)) : 0;
    barEl.style.width = `${clampedWidth}%`;
    barEl.className = `h-full transition-all duration-300 ${pct > 80 ? 'ctx-bar-danger' : (autoPct >= 95 || pct > 60 ? 'ctx-bar-warn' : 'ctx-bar-ok')}`;
    const barTrack = barEl.parentElement;
    if (barTrack) {
      barTrack.classList.add('relative');
      let autoMarker = barTrack.querySelector('.ctx-auto-marker');
      if (autoBudget > 0 && limit > 0 && autoBudget < limit) {
        if (!autoMarker) {
          autoMarker = document.createElement('div');
          autoMarker.className = 'ctx-auto-marker';
          barTrack.appendChild(autoMarker);
        }
        autoMarker.style.left = `${Math.min(99, Math.max(1, (autoBudget / limit) * 100)).toFixed(1)}%`;
        autoMarker.title = `Auto-compact budget: ${formatNumber(autoBudget)} tokens`;
      } else if (autoMarker) {
        autoMarker.remove();
      }
      let cliffMarker = barTrack.querySelector('.ctx-cliff-marker');
      if (cliffTokens > 0 && limit > 0 && cliffTokens < limit) {
        if (!cliffMarker) {
          cliffMarker = document.createElement('div');
          cliffMarker.className = 'ctx-cliff-marker';
          barTrack.appendChild(cliffMarker);
        }
        cliffMarker.style.left = `${Math.min(99, Math.max(1, (cliffTokens / limit) * 100)).toFixed(1)}%`;
        cliffMarker.title = `Pricing cliff: ${formatNumber(cliffTokens)} input tokens`;
      } else if (cliffMarker) {
        cliffMarker.remove();
      }
    }
  }

  // Dynamic telemetry badges + pricing cliff warning inside the meter card
  const meterCard = barEl?.closest('.rounded-xl') || document.getElementById('usage-view-context');
  if (meterCard) {
    let metaRow = document.getElementById('context-telemetry-meta');
    if (!metaRow) {
      metaRow = document.createElement('div');
      metaRow.id = 'context-telemetry-meta';
      metaRow.className = 'flex flex-wrap items-center gap-1.5 pt-1 text-[10.5px] font-mono';
      meterCard.appendChild(metaRow);
    }

    const pills = [];
    if (isLive) {
      pills.push(`<span class="ctx-pill ctx-badge-info" title="Computed directly from the active running turn">● Live turn</span>`);
    } else if (isOffline) {
      pills.push(`<span class="ctx-pill ctx-badge-warn" title="Server telemetry unavailable; showing local estimate">Offline estimate</span>`);
    } else {
      pills.push(`<span class="ctx-pill ctx-badge-neutral" title="Computed server-side from /api/harness/context">Server telemetry</span>`);
    }

    if (autoBudget > 0) {
      const autoCls = autoPct >= 100 ? 'ctx-badge-warn' : 'ctx-badge-neutral';
      pills.push(`<span class="ctx-pill ${autoCls}" title="Target threshold before auto-compaction fires">Auto budget: ${formatCompactTokLabel(autoBudget)} (${Math.round(autoPct)}%)</span>`);
    }

    if (cacheReadTokens > 0 || (ctxData && typeof ctxData.cache_hit_pct === 'number')) {
      pills.push(`<span class="ctx-pill ctx-badge-ok" title="${formatNumber(cacheReadTokens)} cached prompt tokens read">Cache hit: ${cacheHitPct.toFixed(1)}%${cacheReadTokens > 0 ? ` (${formatCompactTokLabel(cacheReadTokens)})` : ''}</span>`);
    }

    if (mcpLazyCount > 0 || mcpEagerCount > 0) {
      if (mcpEagerCount > 25) {
        pills.push(`<span class="ctx-pill ctx-badge-warn" title="Large number of eager MCP tool schemas injected into every turn. Toggle servers to Lazy in Settings > MCP to save context.">⚠ ${formatNumber(mcpEagerCount)} eager MCP tools (${formatNumber(mcpLazyCount)} lazy)</span>`);
      } else if (mcpEagerCount > 0) {
        pills.push(`<span class="ctx-pill ctx-badge-neutral" title="Lazy tools are discovered on demand via mcp_search; eager tools are always in prompt">${formatNumber(mcpLazyCount)} MCP tools lazy (via mcp_search) · ${formatNumber(mcpEagerCount)} eager</span>`);
      } else {
        pills.push(`<span class="ctx-pill ctx-badge-ok" title="MCP tool schemas stay out of prompt context until discovered with mcp_search">${formatNumber(mcpLazyCount)} MCP tools lazy (via mcp_search)</span>`);
      }
    } else if (mcpToolCount > 0) {
      pills.push(`<span class="ctx-pill ctx-badge-neutral">${formatNumber(mcpToolCount)} MCP tools</span>`);
    }

    const compactBadge = resolveCompactionStatusBadge(ctxData, conv);
    if (compactBadge) {
      pills.push(`<span class="ctx-pill ${compactBadge.cls}" title="${escapeHtml(compactBadge.tip)}">Compaction: ${escapeHtml(compactBadge.label)}</span>`);
    }

    metaRow.innerHTML = pills.join('');

    let cliffBanner = document.getElementById('context-cliff-warning');
    if (cliffTokens > 0) {
      if (!cliffBanner) {
        cliffBanner = document.createElement('div');
        cliffBanner.id = 'context-cliff-warning';
        meterCard.appendChild(cliffBanner);
      }
      const atCliff = total >= cliffTokens;
      const nearCliff = total >= cliffTokens * 0.75;
      cliffBanner.className = `ctx-cliff-banner ${atCliff ? 'is-danger' : (nearCliff ? 'is-warn' : 'is-info')}`;
      cliffBanner.innerHTML = atCliff
        ? `<i data-lucide="alert-triangle" class="w-3.5 h-3.5 flex-shrink-0"></i><span><strong>Pricing cliff exceeded (${escapeHtml(formatCompactTokLabel(cliffTokens))}):</strong> ${escapeHtml(activeModel || 'This model')} is at ${formatNumber(total)} input tokens — higher long-context rates now apply. Compact context or start a new chat to drop back under ${escapeHtml(formatCompactTokLabel(cliffTokens))}.</span>`
        : nearCliff
          ? `<i data-lucide="alert-triangle" class="w-3.5 h-3.5 flex-shrink-0"></i><span><strong>Approaching pricing cliff (${escapeHtml(formatCompactTokLabel(cliffTokens))}):</strong> ${formatNumber(total)} / ${formatNumber(cliffTokens)} tokens (${Math.round((total / cliffTokens) * 100)}%). Long-context pricing increases past ${escapeHtml(formatCompactTokLabel(cliffTokens))}.</span>`
          : `<i data-lucide="info" class="w-3.5 h-3.5 flex-shrink-0"></i><span>Long-context pricing cliff for <strong>${escapeHtml(activeModel || 'active model')}</strong> starts at ${escapeHtml(formatCompactTokLabel(cliffTokens))} input tokens (${Math.round((total / cliffTokens) * 100)}% used).</span>`;
    } else if (cliffBanner) {
      cliffBanner.remove();
    }
  }

  if (compContainer) {
    const toolSchemasTok = Number(comps.tool_schemas ?? (ctxData && ctxData.tools_tokens) ?? 0);
    const compList = [
      { name: 'System Prompt & Repo Map', tokens: Number(comps.system_prompt ?? (ctxData && ctxData.system_prompt_tokens) ?? 0), icon: 'file-code', note: '' },
      {
        name: 'Tool Schemas',
        tokens: toolSchemasTok,
        icon: 'wrench',
        note: (mcpLazyCount > 0 || mcpEagerCount > 0)
          ? (mcpEagerCount > 25 ? `${mcpEagerCount} eager (high)` : `${mcpLazyCount} lazy`)
          : ''
      },
      { name: 'Cross-Session Memory', tokens: Number(comps.memory ?? (ctxData && ctxData.memory_tokens) ?? 0), icon: 'brain', note: '' },
      { name: 'User Prompts', tokens: Number(comps.user_prompts ?? (ctxData && ctxData.history_user_tokens) ?? 0), icon: 'user', note: '' },
      { name: 'Agent Responses & Reasoning', tokens: Number(comps.agent_responses ?? (ctxData && ctxData.history_agent_tokens) ?? 0), icon: 'bot', note: '' },
      { name: 'Tool Call Outputs', tokens: Number(comps.tool_outputs ?? (ctxData && ctxData.history_tools_tokens) ?? 0), icon: 'terminal', note: '' }
    ];
    const attachmentsTok = Number(comps.attachments ?? (ctxData && ctxData.attachments_tokens) ?? 0);
    if (attachmentsTok > 0 || Object.prototype.hasOwnProperty.call(comps, 'attachments')) {
      compList.push({ name: 'Attachments & Images', tokens: attachmentsTok, icon: 'paperclip', note: '' });
    }

    compContainer.innerHTML = compList.map(c => {
      const cPct = total > 0 ? ((c.tokens / total) * 100).toFixed(1) : '0.0';
      return `
        <div class="p-2.5 rounded-xl bg-zinc-900/90 border border-unjessBorder space-y-1">
          <div class="flex items-center justify-between gap-1 text-[10px] text-zinc-400">
            <div class="flex items-center space-x-1.5 min-w-0">
              <i data-lucide="${c.icon}" class="w-3 h-3 text-sky-400 flex-shrink-0"></i>
              <span class="truncate font-medium">${escapeHtml(c.name)}</span>
            </div>
            ${c.note ? `<span class="ctx-tile-tag flex-shrink-0">${escapeHtml(c.note)}</span>` : ''}
          </div>
          <div class="flex items-baseline justify-between font-mono">
            <span class="text-xs font-bold text-white">${formatNumber(c.tokens)}</span>
            <span class="text-[10px] text-zinc-400">${cPct}%</span>
          </div>
        </div>
      `;
    }).join('');
  }

  document.querySelectorAll('[data-context-sort-indicator]').forEach(el => {
    const k = el.getAttribute('data-context-sort-indicator');
    if (k === _contextSortState.key) {
      el.textContent = _contextSortState.dir === 'desc' ? '▼' : '▲';
      el.className = 'text-sky-400 ml-0.5 font-bold';
    } else {
      el.textContent = '↕';
      el.className = 'text-zinc-600 ml-0.5';
    }
  });

  if (tbody) {
    const rawSessions = (ctxData && Array.isArray(ctxData.sessions)) ? [...ctxData.sessions] : [];
    if (rawSessions.length === 0) {
      tbody.innerHTML = `<tr><td colspan="6" class="py-3 px-3 text-center text-zinc-500 font-mono">No other sessions found.</td></tr>`;
    } else {
      if (_contextSortState.key) {
        const { key, dir } = _contextSortState;
        const mult = dir === 'desc' ? -1 : 1;
        rawSessions.sort((a, b) => {
          if (key === 'title' || key === 'workspace' || key === 'model') {
            return String(a[key] || '').toLowerCase().localeCompare(String(b[key] || '').toLowerCase()) * mult;
          }
          const getVal = (item) => {
            if (key === 'context_tokens') return Number(item.context_tokens ?? item.total_context_tokens ?? 0);
            if (key === 'pct') {
              const sTok = Number(item.context_tokens ?? item.total_context_tokens ?? 0);
              const sLim = Number(item.context_limit || 0) || limit;
              return typeof item.pct === 'number' ? item.pct : (typeof item.usage_percent === 'number' ? item.usage_percent : (sLim > 0 ? (sTok / sLim) * 100 : 0));
            }
            return Number(item[key] || 0);
          };
          return (getVal(a) - getVal(b)) * mult;
        });
      }

      tbody.innerHTML = rawSessions.map(s => {
        const sid = s.id || s.conv_id || '';
        const isCur = sid === (conv ? conv.id : state.activeConvId);
        const sTok = Number(s.context_tokens ?? s.total_context_tokens ?? 0);
        const sLim = Number(s.context_limit || 0) || limit;
        const sPct = typeof s.pct === 'number' ? s.pct : (typeof s.usage_percent === 'number' ? s.usage_percent : (sLim > 0 ? (sTok / sLim) * 100 : 0));
        return `
          <tr onclick="selectConversation('${escapeHtml(sid)}'); closeUsageContextModal();" class="hover:bg-zinc-800/60 cursor-pointer transition ${isCur ? 'bg-zinc-800/40 border-l-2 border-l-emerald-400' : ''}">
            <td class="py-2.5 px-3 font-semibold text-white flex items-center space-x-1.5">
              <span class="truncate max-w-[200px]">${escapeHtml(s.title || 'Untitled')}</span>
              ${isCur ? '<span class="px-1 py-0.2 rounded bg-emerald-950/80 text-emerald-300 border border-emerald-500/40 text-[9px] font-mono">ACTIVE</span>' : ''}
            </td>
            <td class="py-2.5 px-3 text-zinc-400">${escapeHtml(s.workspace || 'project')}</td>
            <td class="py-2.5 px-3 text-zinc-400 text-[11px]">${escapeHtml(s.model || 'model')}</td>
            <td class="py-2.5 px-3 text-right text-zinc-300">${formatNumber(s.turns_count || 0)}</td>
            <td class="py-2.5 px-3 text-right font-medium text-white">${formatNumber(sTok)}</td>
            <td class="py-2.5 px-3 text-right font-mono ${sPct > 80 ? 'ctx-text-danger' : (sPct > 60 ? 'ctx-text-warn' : 'ctx-text-ok')}">${sPct.toFixed(1)}%</td>
          </tr>
        `;
      }).join('');
    }
  }
}

function buildFallbackBudgetMarkdown(data) {
  const p = (data && data.periods) || {};
  const s = p.session || {};
  const d = p.today || {};
  const w = p.week || {};
  const m = p.month || {};
  const y = p.year || {};

  return `### Token Budget & Cost Usage (/budget)

| Period | Turns | Input Tokens | Output Tokens | Total Tokens | Est. Cost (USD) |
|---|---|---|---|---|---|
| **Current Session** | ${s.turns_count || 0} | ${formatNumber(s.input_tokens || 0)} | ${formatNumber(s.output_tokens || 0)} | ${formatNumber(s.total_tokens || 0)} | $${(s.cost_usd || 0).toFixed(4)} |
| **Today (24h)** | ${d.turns_count || 0} | ${formatNumber(d.input_tokens || 0)} | ${formatNumber(d.output_tokens || 0)} | ${formatNumber(d.total_tokens || 0)} | $${(d.cost_usd || 0).toFixed(4)} |
| **This Week (7d)** | ${w.turns_count || 0} | ${formatNumber(w.input_tokens || 0)} | ${formatNumber(w.output_tokens || 0)} | ${formatNumber(w.total_tokens || 0)} | $${(w.cost_usd || 0).toFixed(4)} |
| **This Month (30d)** | ${m.turns_count || 0} | ${formatNumber(m.input_tokens || 0)} | ${formatNumber(m.output_tokens || 0)} | ${formatNumber(m.total_tokens || 0)} | $${(m.cost_usd || 0).toFixed(4)} |
| **This Year (365d)** | ${y.turns_count || 0} | ${formatNumber(y.input_tokens || 0)} | ${formatNumber(y.output_tokens || 0)} | ${formatNumber(y.total_tokens || 0)} | $${(y.cost_usd || 0).toFixed(4)} |

*Type \`/budget\` or click Token /budget in Inspector to inspect the interactive modal with per-model breakdowns.*`;
}

function buildFallbackContextMarkdown(data) {
  const total = Number(data ? (data.context_tokens ?? data.total_context_tokens ?? 0) : 0);
  const limit = Number(data ? (data.context_limit || 0) : 0) ||
    ((typeof getEffectiveContextWindow === 'function') ? getEffectiveContextWindow(state.selectedModel) : 32768);
  const autoBudget = Number(data?.auto_compact_budget || 0);
  const pct = limit > 0 ? (total / limit) * 100 : 0;
  const comps = (data && data.components) || {};
  const sysTok = Number(comps.system_prompt ?? data?.system_prompt_tokens ?? 0);
  const toolTok = Number(comps.tool_schemas ?? data?.tools_tokens ?? 0);
  const memTok = Number(comps.memory ?? data?.memory_tokens ?? 0);
  const usrTok = Number(comps.user_prompts ?? data?.history_user_tokens ?? 0);
  const agTok = Number(comps.agent_responses ?? data?.history_agent_tokens ?? 0);
  const outTok = Number(comps.tool_outputs ?? data?.history_tools_tokens ?? 0);
  const attTok = Number(comps.attachments ?? data?.attachments_tokens ?? 0);

  return `### Context Window Usage (/context)

- **Total Active Context**: ${formatNumber(total)} / ${formatNumber(limit)} tokens (${pct.toFixed(1)}%)
- **Model Limit**: ${formatNumber(limit)} tokens${autoBudget > 0 ? `\n- **Auto-Compact Budget**: ${formatNumber(autoBudget)} tokens` : ''}

| Component | Tokens | % of Context |
|---|---|---|
| System Prompt & Repo Map | ${formatNumber(sysTok)} | ${total ? (sysTok / total * 100).toFixed(1) : '0.0'}% |
| Tool Schemas | ${formatNumber(toolTok)} | ${total ? (toolTok / total * 100).toFixed(1) : '0.0'}% |
| Cross-Session Memory | ${formatNumber(memTok)} | ${total ? (memTok / total * 100).toFixed(1) : '0.0'}% |
| User Prompts | ${formatNumber(usrTok)} | ${total ? (usrTok / total * 100).toFixed(1) : '0.0'}% |
| Agent Responses & Reasoning | ${formatNumber(agTok)} | ${total ? (agTok / total * 100).toFixed(1) : '0.0'}% |
| Tool Call Outputs | ${formatNumber(outTok)} | ${total ? (outTok / total * 100).toFixed(1) : '0.0'}% |${attTok > 0 ? `\n| Attachments & Images | ${formatNumber(attTok)} | ${total ? (attTok / total * 100).toFixed(1) : '0.0'}% |` : ''}

*Type \`/compact\` to summarize and free context window space, or click Inspect /context in Inspector.*`;
}

async function openUsageAndContextModal(initialTab = 'budget') {
  const modal = document.getElementById('usage-context-modal');
  if (modal) modal.classList.remove('hidden');
  switchUsageContextTab(initialTab);

  const conv = getActiveConversation();
  const convId = conv ? conv.id : (state.activeConvId || '');

  let usageData = null;
  let contextData = null;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/usage?conv_id=${encodeURIComponent(convId)}`);
    if (resp.ok) {
      usageData = await resp.json();
      _lastUsageData = usageData;
    }
  } catch (_) {}

  try {
    const activeModelParam = state.selectedModel ? `&model=${encodeURIComponent(state.selectedModel)}` : "";
    const cResp = await fetch(`${API_BASE}/api/harness/context?conv_id=${encodeURIComponent(convId)}${activeModelParam}`);
    if (cResp.ok) {
      contextData = await cResp.json();
      _lastContextData = contextData;
    }
  } catch (_) {}

  if (!usageData) {
    usageData = generateFallbackUsageData(conv);
  }
  if (!contextData) {
    contextData = generateFallbackContextData(conv);
  }

  renderBudgetView(usageData);
  renderContextView(contextData);

  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons();
  }

  return initialTab === 'context' ? contextData : usageData;
}

function openNewChatModal(initialMode = 'quick') {
  const modal = document.getElementById('new-chat-modal');
  if (!modal) return;
  const titleInput = document.getElementById('new-chat-title-input');
  if (titleInput) titleInput.value = '';

  const wsSelect = document.getElementById('new-chat-ws-select');
  if (wsSelect) {
    wsSelect.innerHTML = '<option value="">-- Choose Existing Workspace --</option>';
    (state.workspaces || []).forEach(w => {
      const opt = document.createElement('option');
      opt.value = w.path;
      opt.textContent = `${w.name} (${w.path})`;
      wsSelect.appendChild(opt);
    });
  }

  const folderInput = document.getElementById('new-chat-folder-input');
  if (folderInput) folderInput.value = '';

  const curLabel = document.getElementById('new-chat-current-ws-label');
  if (curLabel) curLabel.textContent = `${state.activeWorkspaceName} (${state.activeWorkspace})`;

  selectNewChatWsMode(initialMode);

  const scrollBody = modal.querySelector('.overflow-y-auto');
  if (scrollBody) {
    scrollBody.scrollLeft = 0;
    scrollBody.scrollTop = 0;
  }

  modal.classList.remove('hidden');
  if (titleInput) titleInput.focus();
  lucide.createIcons();
}

function closeNewChatModal() {
  const modal = document.getElementById('new-chat-modal');
  if (modal) modal.classList.add('hidden');
}

async function confirmNewChat() {
  const title = (document.getElementById('new-chat-title-input')?.value || '').trim();
  const modeRadio = document.querySelector('input[name="new-chat-ws-mode"]:checked');
  let mode = modeRadio ? modeRadio.value : 'quick';

  const manualPath = (document.getElementById('new-chat-folder-input')?.value || '').trim();
  const selectedWs = (document.getElementById('new-chat-ws-select')?.value || '').trim();
  const chosenPath = manualPath || selectedWs;

  // If the user selected or typed a folder path, ALWAYS treat as 'specific' even if radio was on 'quick'!
  if (chosenPath && mode === 'quick') {
    mode = 'specific';
  }

  let reqBody = { title: title };

  if (mode === 'quick') {
    reqBody.mode = 'quick';
  } else if (mode === 'specific') {
    if (!chosenPath) {
      alert('Please enter or browse for a workspace folder path.');
      return;
    }
    reqBody.workspace = chosenPath;
    reqBody.mode = 'workspace';
  } else {
    reqBody.workspace = state.activeWorkspace;
    reqBody.mode = 'workspace';
  }

  closeNewChatModal();

  try {
    const resp = await fetch(`${API_BASE}/api/harness/conversations`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(reqBody)
    });
    if (resp.ok) {
      const data = await resp.json();
      if (data.workspaces) state.workspaces = data.workspaces;
      if (data.active_workspace) {
        state.activeWorkspace = data.active_workspace;
        if (mode !== 'quick') {
          const hasWs = (state.workspaces || []).some(w => normPath(w.path) === normPath(data.active_workspace));
          if (!hasWs) {
            if (!Array.isArray(state.workspaces)) state.workspaces = [];
            state.workspaces.push({
              id: 'ws_' + Date.now().toString(36),
              name: data.active_workspace.split(/[/\\]/).filter(Boolean).pop() || 'workspace',
              path: data.active_workspace
            });
          }
        }
        const wsObj = (state.workspaces || []).find(w => normPath(w.path) === normPath(data.active_workspace));
        state.activeWorkspaceName = wsObj ? wsObj.name : data.active_workspace.split(/[/\\]/).filter(Boolean).pop() || 'workspace';
        updateWorkspaceUI(data.active_workspace);
      }
      if (data.workspace_files) {
        state.workspaceFiles = Array.isArray(data.workspace_files) ? data.workspace_files : (data.workspace_files.files || []);
        state.htmlFiles = Array.isArray(data.workspace_files.html_files) ? data.workspace_files.html_files : [];
        const countBadge = document.getElementById('nav-files-count');
        if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
      }
      if (data.conversation) {
        if (mode !== 'quick') {
          data.conversation.mode = 'workspace';
          expandSidebarForWorkspace(data.conversation.workspace || data.active_workspace || state.activeWorkspace);
        } else {
          expandQuickChatsSection();
        }
        const existingIdx = state.conversations.findIndex(c => c.id === data.conversation.id);
        if (existingIdx !== -1) {
          state.conversations[existingIdx] = data.conversation;
        } else {
          state.conversations.unshift(data.conversation);
        }
        selectConversation(data.conversation.id);
      }
      renderSidebarProjectsTree();
      await refreshWorkspaceFiles();
      switchNavTab('chat');
      return;
    }
  } catch (e) {
    console.warn('Failed creating conversation:', e);
  }

  // Local fallback
  if (mode === 'quick') {
    expandQuickChatsSection();
  } else {
    expandSidebarForWorkspace(state.activeWorkspace);
  }
  const newConv = {
    id: 'conv_' + Date.now().toString(36),
    title: title || `Session in ${state.activeWorkspaceName}`,
    workspace: state.activeWorkspace,
    mode: mode === 'quick' ? 'quick' : 'workspace',
    updated_at: Date.now() / 1000,
    turns: []
  };
  state.conversations.unshift(newConv);
  selectConversation(newConv.id);
  renderSidebarProjectsTree();
}

async function renameConversation(convId, e = null) {
  if (e && typeof e.stopPropagation === 'function') {
    e.stopPropagation();
    e.preventDefault();
  }
  const conv = (state.conversations || []).find(c => c && c.id === convId);
  if (!conv) return;
  const currentTitle = conv.title || 'New Session';
  const newTitle = await ceramicPrompt('Rename conversation:', currentTitle, { title: 'Rename Conversation', confirmText: 'Save Title' });
  if (!newTitle || !newTitle.trim() || newTitle.trim() === currentTitle) return;

  const trimmed = newTitle.trim();
  conv.title = trimmed;
  if (conv.id === state.activeConvId) {
    const feedTitle = document.getElementById('feed-project-title');
    if (feedTitle) feedTitle.textContent = trimmed;
  }
  renderSidebarProjectsTree();

  try {
    await fetch(`${API_BASE}/api/harness/conversations/${convId}/rename`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title: trimmed })
    });
  } catch (err) {}
}

async function deleteConversation(convId, e = null) {
  if (e && typeof e.stopPropagation === 'function') {
    e.stopPropagation();
    e.preventDefault();
  }
  const targetConv = (state.conversations || []).find(c => c.id === convId);
  const convTitle = (targetConv && targetConv.title) ? targetConv.title : 'this conversation';
  const confirmed = await ceramicConfirm(
    `Delete "${convTitle}"? This permanently removes the conversation history.`,
    { title: 'Delete Conversation', confirmText: 'Delete', danger: true }
  );
  if (!confirmed) return;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/conversations/${convId}`, { method: 'DELETE' });
    if (resp.ok) {
      const data = await resp.json();
      state.conversations = data.conversations || [];
      state.activeConvId = data.active_conversation_id || (state.conversations[0]?.id || '');
      selectConversation(state.activeConvId);
      renderSidebarProjectsTree();
      return;
    }
  } catch (err) {}

  state.conversations = state.conversations.filter(c => c.id !== convId);
  if (state.activeConvId === convId) {
    state.activeConvId = state.conversations[0]?.id || '';
  }
  selectConversation(state.activeConvId);
  renderSidebarProjectsTree();
}

function getVisibleSidebarConvIds() {
  const rows = document.querySelectorAll('#projects-tree-container [data-conv-id], #quick-chats-list-container [data-conv-id]');
  const ids = [];
  const seen = new Set();
  rows.forEach(row => {
    const cid = row.dataset.convId;
    if (cid && !seen.has(cid)) {
      seen.add(cid);
      ids.push(cid);
    }
  });
  return ids;
}

function updateMultiselectBar() {
  const bar = document.getElementById('sidebar-multiselect-bar');
  const toggleBtn = document.getElementById('btn-toggle-chat-multiselect');
  const countEl = document.getElementById('sidebar-multiselect-count');
  const delBtn = document.getElementById('btn-multiselect-delete');

  const active = Boolean(state.chatSelectMode);
  const count = state.selectedConvIds ? state.selectedConvIds.size : 0;

  if (bar) bar.classList.toggle('hidden', !active);
  if (toggleBtn) toggleBtn.classList.toggle('is-active', active);
  if (countEl) countEl.textContent = `${count} selected`;
  if (delBtn) delBtn.disabled = count === 0;
}

function toggleChatSelectMode(forceBool = null) {
  const next = forceBool === null ? !state.chatSelectMode : Boolean(forceBool);
  state.chatSelectMode = next;
  if (!next) {
    if (state.selectedConvIds) state.selectedConvIds.clear();
    state.lastSelectedConvId = '';
  }
  updateMultiselectBar();
  renderSidebarProjectsTree();
}

function toggleConvSelection(convId, shiftKey = false) {
  if (!convId) return;
  if (!state.selectedConvIds) state.selectedConvIds = new Set();
  state.chatSelectMode = true;

  if (shiftKey && state.lastSelectedConvId) {
    const visible = getVisibleSidebarConvIds();
    const a = visible.indexOf(state.lastSelectedConvId);
    const b = visible.indexOf(convId);
    if (a !== -1 && b !== -1) {
      const start = Math.min(a, b);
      const end = Math.max(a, b);
      for (let i = start; i <= end; i++) {
        state.selectedConvIds.add(visible[i]);
      }
    } else {
      state.selectedConvIds.add(convId);
    }
  } else if (state.selectedConvIds.has(convId)) {
    state.selectedConvIds.delete(convId);
  } else {
    state.selectedConvIds.add(convId);
  }

  state.lastSelectedConvId = convId;
  updateMultiselectBar();
  renderSidebarProjectsTree();
}

function toggleProjectConvsSelection(convIds) {
  if (!Array.isArray(convIds) || convIds.length === 0) return;
  if (!state.selectedConvIds) state.selectedConvIds = new Set();
  state.chatSelectMode = true;
  const allSelected = convIds.every(id => state.selectedConvIds.has(id));
  convIds.forEach(id => {
    if (allSelected) {
      state.selectedConvIds.delete(id);
    } else {
      state.selectedConvIds.add(id);
    }
  });
  updateMultiselectBar();
  renderSidebarProjectsTree();
}

function selectAllVisibleConvs() {
  if (!state.selectedConvIds) state.selectedConvIds = new Set();
  state.chatSelectMode = true;
  getVisibleSidebarConvIds().forEach(id => state.selectedConvIds.add(id));
  updateMultiselectBar();
  renderSidebarProjectsTree();
}

function clearSelectedConvs() {
  if (state.selectedConvIds) state.selectedConvIds.clear();
  state.lastSelectedConvId = '';
  updateMultiselectBar();
  renderSidebarProjectsTree();
}

async function deleteSelectedConversations() {
  const ids = state.selectedConvIds ? Array.from(state.selectedConvIds) : [];
  if (ids.length === 0) return;

  const confirmed = await ceramicConfirm(
    `Delete ${ids.length} selected chat${ids.length === 1 ? '' : 's'}? This permanently removes their conversation history.`,
    { title: 'Delete Selected Chats', confirmText: `Delete (${ids.length})`, danger: true }
  );
  if (!confirmed) return;

  try {
    const resp = await fetch(`${API_BASE}/api/harness/conversations/batch-delete`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids })
    });
    if (!resp.ok) {
      const errData = await resp.json().catch(() => ({}));
      showToast(errData.error || 'Failed to delete selected chats', 'error');
      return;
    }
    const data = await resp.json();
    state.conversations = data.conversations || [];
    state.activeConvId = data.active_conversation_id || (state.conversations[0]?.id || '');
    toggleChatSelectMode(false);
    selectConversation(state.activeConvId);
    renderSidebarProjectsTree();
    showToast(`Deleted ${data.deleted_count ?? ids.length} chat${ids.length === 1 ? '' : 's'}`, 'success');
  } catch (err) {
    showToast('Failed to delete selected chats: ' + (err?.message || err), 'error');
  }
}

function openRelocateProjectModal(ws) {
  if (!ws || !ws.path) return;
  state.relocatingWorkspace = ws;
  const modal = document.getElementById('relocate-project-modal');
  if (!modal) return;

  const wsNorm = normPath(ws.path);
  const convCount = (state.conversations || []).filter(c => c && c.mode !== 'quick' && normPath(c.workspace) === wsNorm).length;
  const wsDisplayName = ws.name || ws.path.split(/[/\\]/).filter(Boolean).pop() || 'project';

  const summaryEl = document.getElementById('relocate-project-summary');
  const oldPathEl = document.getElementById('relocate-project-old-path');
  const inputEl = document.getElementById('relocate-project-path-input');
  const errEl = document.getElementById('relocate-project-error');

  if (summaryEl) {
    summaryEl.textContent = `Point "${wsDisplayName}" to its new folder on disk. All ${convCount} chat${convCount === 1 ? '' : 's'} and project memories will stay attached.`;
  }
  if (oldPathEl) oldPathEl.textContent = ws.path;
  if (inputEl) inputEl.value = ws.path;
  if (errEl) {
    errEl.textContent = '';
    errEl.classList.add('hidden');
  }

  document.getElementById('project-dropdown-menu')?.classList.add('hidden');
  modal.classList.remove('hidden');
  lucide.createIcons({ root: modal });
  if (inputEl) setTimeout(() => { inputEl.focus(); inputEl.select(); }, 30);
}

function closeRelocateProjectModal() {
  state.relocatingWorkspace = null;
  const modal = document.getElementById('relocate-project-modal');
  if (modal) modal.classList.add('hidden');
}

async function confirmRelocateProject() {
  const ws = state.relocatingWorkspace;
  const inputEl = document.getElementById('relocate-project-path-input');
  const errEl = document.getElementById('relocate-project-error');
  const btn = document.getElementById('btn-confirm-relocate-project');
  if (!ws || !inputEl) {
    closeRelocateProjectModal();
    return;
  }

  const newPath = (inputEl.value || '').trim();
  if (!newPath) {
    if (errEl) {
      errEl.textContent = 'Please enter or browse to a valid directory path.';
      errEl.classList.remove('hidden');
    }
    return;
  }

  if (errEl) errEl.classList.add('hidden');
  if (btn) btn.disabled = true;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspaces/relocate`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        target: ws.id || ws.path,
        old_path: ws.path,
        new_path: newPath
      })
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok || data.status === 'error') {
      if (errEl) {
        errEl.textContent = data.error || 'Failed to change project directory.';
        errEl.classList.remove('hidden');
      }
      return;
    }

    const oldNorm = normPath(data.old_path || ws.path);
    const newNorm = normPath(data.new_path || newPath);
    if (state.expandedProjects && state.expandedProjects[data.old_path || ws.path] !== undefined) {
      state.expandedProjects[data.new_path || newPath] = state.expandedProjects[data.old_path || ws.path];
      delete state.expandedProjects[data.old_path || ws.path];
    }
    if (state.collapsedProjectFolders && state.collapsedProjectFolders[oldNorm] !== undefined) {
      state.collapsedProjectFolders[newNorm] = state.collapsedProjectFolders[oldNorm];
      delete state.collapsedProjectFolders[oldNorm];
      try { localStorage.setItem('unjess_collapsed_project_folders', JSON.stringify(state.collapsedProjectFolders)); } catch (e) {}
    }

    if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
    if (data.active_workspace !== undefined) state.activeWorkspace = data.active_workspace;
    if (Array.isArray(data.conversations)) state.conversations = data.conversations;
    if (data.active_conversation_id) state.activeConvId = data.active_conversation_id;

    closeRelocateProjectModal();
    if (normPath(state.activeWorkspace) === newNorm) {
      updateWorkspaceUI(state.activeWorkspace);
      if (data.git_info) updateGitBadge(data.git_info);
      await refreshWorkspaceFiles();
    }
    renderSidebarProjectsTree();
    renderMessages();

    const movedConvs = data.moved_conversations || 0;
    showToast(`Directory updated — ${movedConvs} chat${movedConvs === 1 ? '' : 's'} preserved`, 'success');
  } catch (err) {
    if (errEl) {
      errEl.textContent = 'Request failed: ' + (err?.message || err);
      errEl.classList.remove('hidden');
    }
  } finally {
    if (btn) btn.disabled = false;
  }
}

window.toggleChatSelectMode = toggleChatSelectMode;
window.toggleConvSelection = toggleConvSelection;
window.toggleProjectConvsSelection = toggleProjectConvsSelection;
window.openRelocateProjectModal = openRelocateProjectModal;
window.closeRelocateProjectModal = closeRelocateProjectModal;
window.confirmRelocateProject = confirmRelocateProject;

let pendingDeleteWorkspace = null;

function openDeleteProjectModal(ws, convCount = 0, e = null) {
  if (e && typeof e.stopPropagation === 'function') {
    e.stopPropagation();
    e.preventDefault();
  }
  if (!ws || !ws.path) return;
  pendingDeleteWorkspace = ws;
  const modal = document.getElementById('delete-project-modal');
  if (!modal) return;

  const wsDisplayName = ws.name || ws.path.split(/[/\\]/).filter(Boolean).pop() || 'project';
  const nameEl = document.getElementById('delete-project-modal-name');
  const pathEl = document.getElementById('delete-project-modal-path');
  const noteEl = document.getElementById('delete-project-modal-convs-note');
  if (nameEl) nameEl.textContent = wsDisplayName;
  if (pathEl) pathEl.textContent = ws.path;
  if (noteEl) {
    noteEl.textContent = convCount > 0
      ? `${convCount} conversation(s) under this project will also be removed from the sidebar.`
      : 'This project has no saved conversations.';
  }

  document.getElementById('project-dropdown-menu')?.classList.add('hidden');
  modal.classList.remove('hidden');
  lucide.createIcons();
}

function closeDeleteProjectModal() {
  pendingDeleteWorkspace = null;
  const modal = document.getElementById('delete-project-modal');
  if (modal) modal.classList.add('hidden');
}

async function confirmDeleteProject() {
  const ws = pendingDeleteWorkspace;
  if (!ws || !ws.path) {
    closeDeleteProjectModal();
    return;
  }
  const targetPath = ws.path;
  const wsDisplayName = ws.name || targetPath.split(/[/\\]/).filter(Boolean).pop() || 'project';
  const btn = document.getElementById('btn-confirm-delete-project');
  const origHtml = btn ? btn.innerHTML : '';
  if (btn) {
    btn.disabled = true;
    btn.innerHTML = '<i data-lucide="loader-2" class="w-3.5 h-3.5 animate-spin"></i><span>Removing...</span>';
    lucide.createIcons();
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspaces/remove`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path: targetPath })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (Array.isArray(data.workspaces)) state.workspaces = data.workspaces;
      if (Array.isArray(data.conversations)) state.conversations = data.conversations;
      if (data.active_workspace) {
        state.activeWorkspace = data.active_workspace;
        updateWorkspaceUI(data.active_workspace);
      }
      if (data.active_conversation_id !== undefined) {
        state.activeConvId = data.active_conversation_id || (state.conversations[0]?.id || '');
      }
      if (data.workspace_files) {
        state.workspaceFiles = Array.isArray(data.workspace_files) ? data.workspace_files : (data.workspace_files.files || []);
        state.htmlFiles = Array.isArray(data.workspace_files.html_files) ? data.workspace_files.html_files : [];
        const countBadge = document.getElementById('nav-files-count');
        if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
      }
      if (data.git_info) {
        updateGitBadge(data.git_info);
      }
    } else {
      const targetNorm = normPath(targetPath);
      state.workspaces = (state.workspaces || []).filter(w => normPath(w?.path) !== targetNorm);
      state.conversations = (state.conversations || []).filter(c => normPath(c?.workspace) !== targetNorm);
    }
  } catch (err) {
    const targetNorm = normPath(targetPath);
    state.workspaces = (state.workspaces || []).filter(w => normPath(w?.path) !== targetNorm);
    state.conversations = (state.conversations || []).filter(c => normPath(c?.workspace) !== targetNorm);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = origHtml;
    }
  }

  const targetNorm = normPath(targetPath);
  if (state.collapsedProjectFolders && state.collapsedProjectFolders[targetNorm]) {
    delete state.collapsedProjectFolders[targetNorm];
    saveSidebarCollapseState();
  }

  closeDeleteProjectModal();
  if (state.activeConvId) {
    selectConversation(state.activeConvId);
  }
  renderWorkspaces();
  renderSidebarProjectsTree();
  renderMessages();
  showToast(`Removed project "${wsDisplayName}"`, 'info');
}

window.openDeleteProjectModal = openDeleteProjectModal;
window.closeDeleteProjectModal = closeDeleteProjectModal;
window.confirmDeleteProject = confirmDeleteProject;

async function selectWorkspace(ws) {
  if (!ws || !ws.path) return;
  if (window.innerWidth < 1024) {
    closeMobileDrawers();
  }
  updateWorkspaceUI(ws.path);

  document.getElementById('project-dropdown-menu')?.classList.add('hidden');

  // Check if there is already a conversation belonging to ws.path
  const matchingConv = (state.conversations || []).find(c => c && normPath(c.workspace) === normPath(ws.path));
  if (matchingConv) {
    state.activeConvId = matchingConv.id;
    const feedTitle = document.getElementById('feed-project-title');
    if (feedTitle) feedTitle.textContent = matchingConv.title;
    const convSubs = getActiveConvSubagents();
    state.activeSubagentId = convSubs.length > 0 ? convSubs[0].id : null;
    renderSubagentRail();
    renderSubagentTranscript();
    updateRunningSubagentsBar();
    renderSidebarProjectsTree();
    _chatStickToBottom = true;
    renderMessages(true);
  } else {
    await createNewConversationInWorkspace(ws);
    return;
  }

  try {
    const resp = await fetch(`${API_BASE}/api/harness/workspaces/select`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ workspace: ws.path })
    });
    if (resp.ok) {
      const data = await resp.json();
      if (data.workspaces) state.workspaces = data.workspaces;
      if (data.workspace_files) {
        state.workspaceFiles = Array.isArray(data.workspace_files) ? data.workspace_files : (data.workspace_files.files || []);
        state.htmlFiles = Array.isArray(data.workspace_files.html_files) ? data.workspace_files.html_files : [];
        const countBadge = document.getElementById('nav-files-count');
        if (countBadge) countBadge.textContent = String(state.workspaceFiles.length);
      }
      if (data.git_info) {
        updateGitBadge(data.git_info);
      }
    }
  } catch (e) {
    console.warn('Failed to switch workspace on backend:', e);
  }

  await refreshWorkspaceFiles();
  renderSidebarProjectsTree();
  renderMessages();
}

async function createNewConversation() {
  openNewChatModal('quick');
}

async function promptAddWorkspace() {
  openNewChatModal('specific');
}

function runQuickPrompt(promptText) {
  switchNavTab('chat');
  const input = document.getElementById('chat-input-textarea');
  if (input) {
    input.value = promptText;
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
    sendUserPrompt();
  }
}

