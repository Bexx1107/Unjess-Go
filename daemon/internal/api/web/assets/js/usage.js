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

function generateFallbackUsageData(conv) {
  const convs = Array.isArray(state.conversations) ? state.conversations : [];
  const now = Date.now();
  const ONE_DAY = 24 * 3600 * 1000;
  const ONE_WEEK = 7 * ONE_DAY;
  const ONE_MONTH = 30 * ONE_DAY;
  const ONE_YEAR = 365 * ONE_DAY;

  function calcBucket(list) {
    let inputTokens = 0;
    let outputTokens = 0;
    let turnsCount = 0;
    list.forEach(c => {
      (c.turns || []).forEach(t => {
        turnsCount++;
        const textLen = (t.text || '').length;
        const estTok = Math.max(1, Math.round(textLen / 3.8));
        if (t.role === 'user') {
          inputTokens += estTok + 250;
        } else {
          outputTokens += estTok;
          if (Array.isArray(t.toolCalls)) {
            t.toolCalls.forEach(tc => {
              outputTokens += Math.round(JSON.stringify(tc).length / 3.8);
            });
          }
        }
      });
    });
    const totalTokens = inputTokens + outputTokens;
    const costUsd = (inputTokens * 0.0000002) + (outputTokens * 0.0000008);
    return {
      total_tokens: totalTokens,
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
      const m = t.model || state.selectedModel || 'gemini-2.5-flash';
      if (!modelMap[m]) {
        let provider = 'Google DeepMind';
        if (m.includes('claude')) provider = 'Anthropic';
        else if (m.includes('gpt') || m.includes('o1') || m.includes('o3') || m.includes('o4')) provider = 'OpenAI';
        else if (m.includes('ollama') || m.includes('deepseek') || m.includes('llama') || m.includes('qwen')) provider = 'Ollama (Local)';
        modelMap[m] = { model: m, provider: provider, input_tokens: 0, output_tokens: 0, total_tokens: 0, cost_usd: 0 };
      }
      const textLen = (t.text || '').length;
      const estTok = Math.max(1, Math.round(textLen / 3.8));
      if (t.role === 'user') {
        modelMap[m].input_tokens += estTok + 250;
      } else {
        modelMap[m].output_tokens += estTok;
      }
      modelMap[m].total_tokens = modelMap[m].input_tokens + modelMap[m].output_tokens;
      modelMap[m].cost_usd = (modelMap[m].input_tokens * 0.0000002) + (modelMap[m].output_tokens * 0.0000008);
    });
  });

  if (Object.keys(modelMap).length === 0) {
    const defaultM = state.selectedModel || 'gemini-2.5-flash';
    modelMap[defaultM] = {
      model: defaultM,
      provider: 'Google DeepMind',
      input_tokens: sessionBucket.input_tokens,
      output_tokens: sessionBucket.output_tokens,
      total_tokens: sessionBucket.total_tokens,
      cost_usd: sessionBucket.cost_usd
    };
  }

  return {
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
  let userTokens = 0;
  let agentTokens = 0;
  let toolTokens = 0;

  if (conv && Array.isArray(conv.turns)) {
    conv.turns.forEach(t => {
      const tok = Math.max(1, Math.round((t.text || '').length / 3.8));
      if (t.role === 'user') userTokens += tok;
      else agentTokens += tok;
      if (Array.isArray(t.toolCalls)) {
        t.toolCalls.forEach(tc => {
          toolTokens += Math.max(1, Math.round(JSON.stringify(tc).length / 3.8));
        });
      }
    });
  }

  const sysPromptTokens = 2450;
  const toolSchemasTokens = 1850;
  const memoryTokens = 480;
  const totalContextTokens = sysPromptTokens + toolSchemasTokens + memoryTokens + userTokens + agentTokens + toolTokens;
  const activeModLower = (state.selectedModel || '').toLowerCase();
  let contextLimit = 200000;
  if (
    activeModLower.includes('gemini') ||
    activeModLower.includes('claude-opus-5-5') || activeModLower.includes('claude-opus-5.5') ||
    activeModLower.includes('claude-sonnet-5-5') || activeModLower.includes('claude-sonnet-5.5') ||
    activeModLower.includes('claude-haiku-5-5') || activeModLower.includes('claude-haiku-5.5') ||
    activeModLower.includes('gpt-6') || activeModLower.includes('astra') ||
    activeModLower.includes('qwen4') || activeModLower.includes('qwen3.8-flash') ||
    activeModLower.includes('deepseek-v4') || activeModLower.includes('deepseek-flash') || activeModLower.includes('dsflash') ||
    activeModLower.includes('glm-5.3') || activeModLower.includes('kimi-k3') ||
    activeModLower.includes('mistral-large-4') || activeModLower.includes('minimax-m2.7') ||
    activeModLower.includes('grok-4.3') || activeModLower.includes('grok-4.20')
  ) {
    contextLimit = 1000000;
  } else if (activeModLower.includes('grok-4.7') || activeModLower.includes('grok-4.5')) {
    contextLimit = 500000;
  } else if (activeModLower.includes('deepseek-r1') || activeModLower.includes('qwen3') || activeModLower.includes('kimi') || activeModLower.includes('glm-5') || activeModLower.includes('grok-4') || activeModLower.endsWith(':cloud')) {
    contextLimit = 262144;
  } else if (activeModLower.includes('claude') || activeModLower.includes('gpt-5') || activeModLower.includes('o3') || activeModLower.includes('o4')) {
    contextLimit = 200000;
  } else if (activeModLower.includes('qwen')) {
    contextLimit = 131072;
  }
  const pct = (totalContextTokens / contextLimit) * 100;

  const sessions = convs.map(c => {
    let tok = 2450 + 1850 + 480;
    (c.turns || []).forEach(t => {
      tok += Math.max(1, Math.round((t.text || '').length / 3.8));
      if (Array.isArray(t.toolCalls)) {
        t.toolCalls.forEach(tc => {
          tok += Math.max(1, Math.round(JSON.stringify(tc).length / 3.8));
        });
      }
    });
    const wsName = c.workspace ? (c.workspace.split(/[/\\]/).filter(Boolean).pop() || c.workspace) : 'quick';
    const limit = 200000;
    return {
      id: c.id,
      title: c.title || 'Untitled Session',
      workspace: wsName,
      model: (c.turns && c.turns.length && c.turns[c.turns.length - 1].model) || state.selectedModel || 'gemini-2.5-flash',
      turns_count: (c.turns || []).length,
      context_tokens: tok,
      pct: (tok / limit) * 100
    };
  });

  return {
    total_context_tokens: totalContextTokens,
    context_limit: contextLimit,
    percentage: pct,
    components: {
      system_prompt: sysPromptTokens,
      tool_schemas: toolSchemasTokens,
      memory: memoryTokens,
      user_prompts: userTokens,
      agent_responses: agentTokens,
      tool_outputs: toolTokens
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

function renderContextView(ctxData) {
  const tokensEl = document.getElementById('context-meter-tokens');
  const pctEl = document.getElementById('context-meter-pct');
  const barEl = document.getElementById('context-meter-bar');
  const titleEl = document.getElementById('context-meter-title');
  const compContainer = document.getElementById('context-components-container');
  const tbody = document.getElementById('context-sessions-tbody');

  const conv = getActiveConversation();
  if (titleEl) titleEl.textContent = conv ? (conv.title || 'Current Session') : 'Current Session';

  const total = ctxData ? (ctxData.total_context_tokens || 0) : 0;
  const limit = ctxData ? (ctxData.context_limit || 200000) : 200000;
  const pct = limit > 0 ? (total / limit) * 100 : 0;

  if (tokensEl) tokensEl.textContent = `${formatNumber(total)} / ${formatNumber(limit)} tokens`;
  if (pctEl) {
    pctEl.textContent = `${pct.toFixed(1)}%`;
    pctEl.className = pct > 80 ? 'text-red-400 font-semibold' : (pct > 60 ? 'text-amber-400 font-semibold' : 'text-emerald-400 font-semibold');
  }
  if (barEl) {
    barEl.style.width = `${Math.min(100, Math.max(1, pct))}%`;
    barEl.className = `h-full transition-all duration-300 ${pct > 80 ? 'bg-red-500' : (pct > 60 ? 'bg-amber-500' : 'bg-emerald-500')}`;
  }

  if (compContainer) {
    const comps = (ctxData && ctxData.components) || {};
    const compList = [
      { name: 'System Prompt & Repo Map', tokens: comps.system_prompt ?? (ctxData && ctxData.system_prompt_tokens) ?? 1650, icon: 'file-code' },
      { name: 'Tool Schemas', tokens: comps.tool_schemas ?? (ctxData && ctxData.tools_tokens) ?? 1850, icon: 'wrench' },
      { name: 'Cross-Session Memory', tokens: comps.memory ?? (ctxData && ctxData.memory_tokens) ?? 320, icon: 'brain' },
      { name: 'User Prompts', tokens: comps.user_prompts ?? (ctxData && ctxData.history_user_tokens) ?? 0, icon: 'user' },
      { name: 'Agent Responses & Reasoning', tokens: comps.agent_responses ?? (ctxData && ctxData.history_agent_tokens) ?? 0, icon: 'bot' },
      { name: 'Tool Call Outputs', tokens: comps.tool_outputs ?? (ctxData && ctxData.history_tools_tokens) ?? 0, icon: 'terminal' }
    ];

    compContainer.innerHTML = compList.map(c => {
      const cPct = total > 0 ? ((c.tokens / total) * 100).toFixed(1) : '0.0';
      return `
        <div class="p-2.5 rounded-xl bg-zinc-900/90 border border-unjessBorder space-y-1">
          <div class="flex items-center space-x-1.5 text-[10px] text-zinc-400">
            <i data-lucide="${c.icon}" class="w-3 h-3 text-sky-400 flex-shrink-0"></i>
            <span class="truncate font-medium">${c.name}</span>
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
              const sTok = item.context_tokens ?? item.total_context_tokens ?? 0;
              const sLim = item.context_limit || limit || 262144;
              return typeof item.pct === 'number' ? item.pct : (typeof item.usage_percent === 'number' ? item.usage_percent : (sTok ? (sTok / sLim) * 100 : 0));
            }
            return Number(item[key] || 0);
          };
          return (getVal(a) - getVal(b)) * mult;
        });
      }

      tbody.innerHTML = rawSessions.map(s => {
        const sid = s.id || s.conv_id || '';
        const isCur = sid === (conv ? conv.id : state.activeConvId);
        const sTok = s.context_tokens ?? s.total_context_tokens ?? 0;
        const sLim = s.context_limit || limit || 262144;
        const sPct = typeof s.pct === 'number' ? s.pct : (typeof s.usage_percent === 'number' ? s.usage_percent : (sTok ? (sTok / sLim) * 100 : 0));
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
            <td class="py-2.5 px-3 text-right font-mono ${sPct > 80 ? 'text-red-400' : (sPct > 60 ? 'text-amber-400' : 'text-emerald-400')}">${sPct.toFixed(1)}%</td>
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
  const total = data ? data.total_context_tokens || 0 : 0;
  const limit = data ? data.context_limit || 200000 : 200000;
  const pct = limit > 0 ? (total / limit) * 100 : 0;
  const comps = (data && data.components) || {};

  return `### Context Window Usage (/context)

- **Total Active Context**: ${formatNumber(total)} / ${formatNumber(limit)} tokens (${pct.toFixed(1)}%)
- **Model Limit**: ${formatNumber(limit)} tokens
- **Compaction State**: Auto-compaction active

| Component | Est. Tokens | % of Context |
|---|---|---|
| System Prompt & Repo Map | ${formatNumber(comps.system_prompt || 2450)} | ${total ? ((comps.system_prompt || 2450) / total * 100).toFixed(1) : '0.0'}% |
| Tool Schemas | ${formatNumber(comps.tool_schemas || 1850)} | ${total ? ((comps.tool_schemas || 1850) / total * 100).toFixed(1) : '0.0'}% |
| Cross-Session Memory | ${formatNumber(comps.memory || 480)} | ${total ? ((comps.memory || 480) / total * 100).toFixed(1) : '0.0'}% |
| User Prompts | ${formatNumber(comps.user_prompts || 0)} | ${total ? ((comps.user_prompts || 0) / total * 100).toFixed(1) : '0.0'}% |
| Agent Responses & Reasoning | ${formatNumber(comps.agent_responses || 0)} | ${total ? ((comps.agent_responses || 0) / total * 100).toFixed(1) : '0.0'}% |
| Tool Call Outputs | ${formatNumber(comps.tool_outputs || 0)} | ${total ? ((comps.tool_outputs || 0) / total * 100).toFixed(1) : '0.0'}% |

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

