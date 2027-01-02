// -------------------------------------------------------------------------
// 8e. INTERACTIVE IMPLEMENTATION PLAN ENGINE (propose_plan)
// -------------------------------------------------------------------------
let activePlanId = null;
let activePlanData = null;

function handlePendingPlan(planData) {
  if (!planData || !planData.id) return;
  if (activePlanId === planData.id) return; // Prevent wiping feedback input during live polling

  activePlanId = planData.id;
  activePlanData = planData;
  renderPlanCard(planData);
}

function hidePlanCard() {
  const container = document.getElementById('plan-approval-modal');
  if (container && !container.classList.contains('hidden')) {
    container.classList.add('hidden');
    container.innerHTML = '';
  }
  activePlanId = null;
  activePlanData = null;
}

let isPlanCardExpanded = false;

function togglePlanCardSize() {
  isPlanCardExpanded = !isPlanCardExpanded;
  const modal = document.getElementById('plan-approval-modal');
  const body = document.getElementById('plan-card-scroll-body');
  const btnText = document.getElementById('plan-card-expand-label');
  if (modal && body) {
    if (isPlanCardExpanded) {
      modal.classList.remove('max-h-[60vh]');
      modal.classList.add('max-h-[80vh]');
      body.classList.remove('max-h-[34vh]');
      body.classList.add('max-h-[54vh]');
      if (btnText) btnText.textContent = 'Compact';
    } else {
      modal.classList.remove('max-h-[80vh]');
      modal.classList.add('max-h-[60vh]');
      body.classList.remove('max-h-[54vh]');
      body.classList.add('max-h-[34vh]');
      if (btnText) btnText.textContent = 'Expand';
    }
  }
}

function renderPlanCard(planData) {
  const container = document.getElementById('plan-approval-modal');
  if (!container) return;

  const steps = Array.isArray(planData.steps) ? planData.steps : [];
  const openQuestions = Array.isArray(planData.open_questions) ? planData.open_questions : [];

  const stepsHtml = steps.length > 0 ? `
    <div class="space-y-1.5">
      <div class="flex items-center justify-between text-[11px] font-mono text-zinc-400">
        <span>Proposed Implementation Steps (${steps.length}):</span>
      </div>
      <div class="space-y-1 font-mono text-[11px]">
        ${steps.map((step, idx) => `
          <div class="py-1.5 px-2.5 rounded-lg bg-black/50 border border-white/5 text-zinc-300 flex items-start space-x-2">
            <span class="text-zinc-500 select-none flex-shrink-0">${idx + 1}.</span>
            <span class="leading-relaxed select-text whitespace-pre-wrap">${escapeHtml(step.replace(/^\d+\.\s*/, ''))}</span>
          </div>
        `).join('')}
      </div>
    </div>
  ` : '';

  const openQuestionsHtml = openQuestions.length > 0 ? `
    <div class="space-y-1.5 p-3 rounded-xl bg-zinc-950 border border-zinc-700/80 text-xs">
      <div class="flex items-center space-x-1.5 text-zinc-200 font-medium">
        <i data-lucide="help-circle" class="w-3.5 h-3.5 text-zinc-400"></i>
        <span>Open Architectural Questions</span>
      </div>
      <ul class="space-y-1 text-zinc-300 list-disc list-inside text-[11px] font-mono leading-relaxed">
        ${openQuestions.map(q => `<li class="select-text">${escapeHtml(q)}</li>`).join('')}
      </ul>
    </div>
  ` : '';

  const bodyMaxH = isPlanCardExpanded ? 'max-h-[54vh]' : 'max-h-[34vh]';
  const expandLabel = isPlanCardExpanded ? 'Compact' : 'Expand';

  container.innerHTML = `
    <div class="flex-shrink-0 flex items-center justify-between border-b border-white/10 pb-2.5">
      <div class="flex items-center space-x-2.5 min-w-0">
        <div class="w-2.5 h-2.5 rounded-full bg-emerald-400 animate-pulse flex-shrink-0"></div>
        <div class="min-w-0">
          <div class="flex items-center space-x-2">
            <span class="px-2 py-0.5 rounded-full text-[10px] font-mono font-medium bg-zinc-900 border border-zinc-700 text-zinc-300">
              Plan Review &bull; Approval Needed
            </span>
            <span class="text-[10px] font-mono text-zinc-500">Scroll to review full plan</span>
          </div>
          <h3 class="text-xs font-semibold text-white tracking-wide truncate mt-1">
            ${escapeHtml(planData.title || 'Implementation Plan')}
          </h3>
        </div>
      </div>
      <div class="flex items-center space-x-2 flex-shrink-0">
        <button type="button" onclick="togglePlanCardSize()" title="Expand or compact plan review card height" class="px-2 py-0.5 rounded-md bg-zinc-900 hover:bg-zinc-800 border border-zinc-700 text-[10px] font-mono text-zinc-300 hover:text-white transition flex items-center space-x-1">
          <i data-lucide="maximize-2" class="w-2.5 h-2.5"></i>
          <span id="plan-card-expand-label">${expandLabel}</span>
        </button>
        <span class="text-[10px] font-mono text-zinc-500 hidden sm:inline">ID: ${escapeHtml(planData.id || '')}</span>
      </div>
    </div>

    <div id="plan-card-scroll-body" class="flex-1 min-h-0 ${bodyMaxH} overflow-y-auto space-y-3 my-2.5 pr-1.5">
      ${planData.summary ? `
        <div class="text-xs leading-relaxed select-text pb-2" style="color:var(--fg-secondary);border-bottom:1px solid var(--divider);">${escapeHtml(String(planData.summary).trim())}</div>
      ` : ''}

      ${stepsHtml}
      ${openQuestionsHtml}
    </div>

    <div class="flex-shrink-0 pt-2.5 border-t border-white/10 space-y-2 bg-[#0d0d11]">
      <div class="space-y-1">
        <label for="plan-approval-feedback-input" class="text-[11px] font-mono text-zinc-400 flex items-center justify-between">
          <span>Feedback or answers to open questions:</span>
          <span class="text-[10px] text-zinc-500">Optional</span>
        </label>
        <textarea id="plan-approval-feedback-input"
          rows="2"
          placeholder="Answer open questions or request modifications before building (optional)..."
          class="w-full bg-zinc-900 border border-zinc-700/80 rounded-xl px-3 py-1.5 text-xs text-zinc-200 placeholder-zinc-500 focus:outline-none focus:border-zinc-400 font-sans resize-none"></textarea>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 pt-1 text-xs">
        <span class="text-[10px] font-mono text-zinc-500">Saved to PLAN.md in workspace</span>
        <div class="flex items-center space-x-2">
          <button type="button"
            onclick="submitPlanApproval(false)"
            class="px-3 py-1.5 rounded-lg bg-zinc-900 hover:bg-zinc-800 text-zinc-300 hover:text-white border border-zinc-700 transition font-mono text-xs flex items-center space-x-1.5">
            <i data-lucide="rotate-ccw" class="w-3.5 h-3.5"></i>
            <span>Request Revisions</span>
          </button>
          <button type="button"
            onclick="submitPlanApproval(true)"
            class="px-4 py-1.5 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 font-semibold transition text-xs flex items-center space-x-1.5 shadow-lg">
            <i data-lucide="check" class="w-3.5 h-3.5"></i>
            <span>Approve &amp; Build Plan</span>
          </button>
        </div>
      </div>
    </div>
  `;

  container.classList.remove('hidden');
  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons({ root: container });
  }
}

async function submitPlanApproval(approved = true) {
  const feedbackInput = document.getElementById('plan-approval-feedback-input');
  const feedback = feedbackInput ? feedbackInput.value.trim() : '';

  hidePlanCard();

  try {
    const resp = await fetch(`${API_BASE}/api/harness/plan/approve`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        approved: Boolean(approved),
        feedback: feedback
      })
    });
    if (resp.ok) {
      showToast(approved ? 'Plan approved! Beginning implementation...' : 'Plan revision requested with your feedback', approved ? 'info' : 'warning');
    } else {
      const err = await resp.json().catch(() => ({}));
      showToast(`Plan approval failed: ${err.error || resp.statusText}`, 'error');
    }
  } catch (err) {
    console.error('Failed submitting plan approval:', err);
    showToast(`Plan error: ${err.message}`, 'error');
  }
}

let _lastWatchdogData = null;

async function pollWatchdogStatus(manual = false) {
  const badgeEl = document.getElementById('watchdog-status-badge');
  if (!badgeEl) return;
  const summaryEl = document.getElementById('watchdog-summary-text');
  const timeEl = document.getElementById('watchdog-checked-time');
  const autofixBtn = document.getElementById('btn-watchdog-autofix');

  if (manual && summaryEl) {
    summaryEl.textContent = 'Running compiler & syntax checks...';
  }

  try {
    const wsParam = encodeURIComponent(state.activeWorkspace || '');
    const resp = await fetch(`${API_BASE}/api/harness/watchdog?workspace=${wsParam}`);
    if (!resp.ok) {
      if (manual) showToast(`Watchdog check failed: HTTP ${resp.status}`, 'error');
      return;
    }

    const data = await resp.json();
    const wd = data.watchdog || {};
    _lastWatchdogData = wd;

    const isHealthy = Boolean(wd.healthy);
    const timeStr = wd.checked_at || new Date().toLocaleTimeString();

    if (timeEl) timeEl.textContent = timeStr;

    if (badgeEl) {
      if (isHealthy) {
        badgeEl.className = 'inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono bg-emerald-950/60 text-emerald-300 border border-emerald-500/30';
        badgeEl.innerHTML = '<span class="w-1.5 h-1.5 rounded-full bg-emerald-400 inline-block animate-pulse"></span><span>● Healthy</span>';
      } else {
        badgeEl.className = 'inline-flex items-center space-x-1 px-2 py-0.5 rounded-full text-[10px] font-mono bg-red-950/80 text-red-300 border border-red-500/50';
        badgeEl.innerHTML = '<span class="w-1.5 h-1.5 rounded-full bg-red-400 inline-block animate-pulse"></span><span>Issues Detected</span>';
      }
    }

    if (summaryEl) {
      if (isHealthy) {
        summaryEl.textContent = wd.summary || 'All checked files passed syntax/compiler checks.';
        summaryEl.className = 'text-[11px] text-zinc-400 leading-snug line-clamp-2';
      } else {
        const firstIssue = (wd.issues && wd.issues.length > 0) ? wd.issues[0] : null;
        const issueText = firstIssue ? `${firstIssue.file}: ${firstIssue.message}` : (wd.summary || 'Compiler or syntax error detected');
        summaryEl.textContent = issueText;
        summaryEl.className = 'text-[11px] text-red-300/90 leading-snug line-clamp-2';
      }
    }

    if (autofixBtn) {
      if (!isHealthy && wd.suggested_prompt) {
        autofixBtn.classList.remove('hidden');
      } else {
        autofixBtn.classList.add('hidden');
      }
    }

    if (manual) {
      if (isHealthy) {
        showToast('Watchdog: Workspace is healthy (0 errors)', 'success');
      } else {
        showToast('Watchdog: Issues detected in workspace', 'error');
      }
    }
  } catch (err) {
    console.warn('Watchdog poll error:', err);
    if (manual) showToast(`Watchdog check error: ${err.message}`, 'error');
  }
}

function applyWatchdogAutofix() {
  const prompt = (_lastWatchdogData && _lastWatchdogData.suggested_prompt) ? _lastWatchdogData.suggested_prompt : '';
  if (!prompt) {
    showToast('No auto-fix prompt available', 'info');
    return;
  }
  const chatInput = document.getElementById('chat-input-textarea');
  if (chatInput) {
    chatInput.value = prompt;
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(chatInput);
  }
  const autofixBtn = document.getElementById('btn-watchdog-autofix');
  if (autofixBtn) autofixBtn.classList.add('hidden');
  sendPrompt();
}

async function launchSecurityDuelAudit() {
  setAgentMode('Duel');
  const duelPrompt = '/duel Perform a full 6-pillar Red Team vs. White Team security audit (attack surface, AST taint analysis, supply-chain audit, PoC verification, and surgical remediation) on this workspace.';
  const chatInput = document.getElementById('chat-input-textarea');
  if (chatInput) {
    chatInput.value = duelPrompt;
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(chatInput);
  }
  showToast('Launching Red/White Security Duel...', 'info');
  sendPrompt();
}

function sendPrompt(text) {
  if (text !== undefined && text !== null) {
    const input = document.getElementById('chat-input-textarea');
    if (input) {
      input.value = text;
      if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
    }
  }
  return sendUserPrompt();
}

window.pollWatchdogStatus = pollWatchdogStatus;
window.applyWatchdogAutofix = applyWatchdogAutofix;
window.launchSecurityDuelAudit = launchSecurityDuelAudit;
window.sendPrompt = sendPrompt;

window.applyAgentModeUI = applyAgentModeUI;
window.cycleAgentMode = cycleAgentMode;
window.handlePendingCommandApproval = handlePendingCommandApproval;
window.hideCommandApprovalCard = hideCommandApprovalCard;
window.renderCommandApprovalCard = renderCommandApprovalCard;
window.submitCommandApproval = submitCommandApproval;
window.handlePendingQuestion = handlePendingQuestion;
window.hideQuestionCard = hideQuestionCard;
window.renderQuestionCard = renderQuestionCard;
window.submitQuestionAnswers = submitQuestionAnswers;
window.handlePendingPlan = handlePendingPlan;
window.hidePlanCard = hidePlanCard;
window.renderPlanCard = renderPlanCard;
window.submitPlanApproval = submitPlanApproval;
window.renderSidebarProjectsTree = renderSidebarProjectsTree;
window.createNewConversationInWorkspace = createNewConversationInWorkspace;
window.deleteConversation = deleteConversation;
window.getActiveConvSubagents = getActiveConvSubagents;

async function sendUserPrompt(subagentId = '') {
  const input = document.getElementById('chat-input-textarea');
  const typedText = input ? input.value.trim() : '';
  const hasAttachments = state.pendingAttachments && state.pendingAttachments.length > 0;

  if (isAgentRunning) {
    await abortRunningAgent();
    if (!typedText && !hasAttachments) {
      return;
    }
  }

  let text = typedText;
  if (!text && !hasAttachments) return;

  if (!text && hasAttachments) {
    text = 'Please analyze the attached file(s)/image(s).';
  }

  // Check for Slash Commands
  const trimmedText = text.trim();
  const firstWord = trimmedText.split(/\s+/)[0].toLowerCase();

  if (firstWord === '/budget' || firstWord === '/price') {
    if (input) {
      input.value = '';
      if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
    }
    state.pendingAttachments = [];
    renderPendingAttachments();
    let conv = getActiveConversation();
    if (!conv) {
      await createNewConversationFallback();
      conv = getActiveConversation();
    }
    const usageData = await openUsageAndContextModal('budget');
    const report = (usageData && usageData.markdown_report) ? usageData.markdown_report : buildFallbackBudgetMarkdown(usageData);
    conv.turns.push({
      role: 'user',
      text: firstWord,
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
    });
    conv.turns.push({
      role: 'agent',
      model: 'system',
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
      text: report
    });
    renderMessages();
    return;
  }

  if (firstWord === '/context') {
    if (input) {
      input.value = '';
      if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
    }
    state.pendingAttachments = [];
    renderPendingAttachments();
    let conv = getActiveConversation();
    if (!conv) {
      await createNewConversationFallback();
      conv = getActiveConversation();
    }
    const ctxData = await openUsageAndContextModal('context');
    const report = (ctxData && ctxData.markdown_report) ? ctxData.markdown_report : buildFallbackContextMarkdown(ctxData);
    conv.turns.push({
      role: 'user',
      text: '/context',
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
    });
    conv.turns.push({
      role: 'agent',
      model: 'system',
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
      text: report
    });
    renderMessages();
    return;
  }

  if (firstWord === '/clear') {
    if (input) {
      input.value = '';
      if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
    }
    state.pendingAttachments = [];
    renderPendingAttachments();
    await handleClearContext();
    return;
  }

  if (firstWord === '/help') {
    if (input) {
      input.value = '';
      if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
    }
    state.pendingAttachments = [];
    renderPendingAttachments();
    let conv = getActiveConversation();
    if (!conv) {
      await createNewConversationFallback();
      conv = getActiveConversation();
    }
    conv.turns.push({
      role: 'user',
      text: '/help',
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
    });
    conv.turns.push({
      role: 'agent',
      model: 'system',
      timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
      text: `### Unjess Slash Commands & Shortcuts\n\n| Command | Description |\n|---|---|\n| \`/caveman\` | Toggle Caveman mode: ultra-terse responses, zero fluff, ~75% token savings |\n| \`/ponytail\` | Toggle Ponytail mode: Lazy Senior Dev (strict YAGNI, minimal code) |\n| \`/compact\` | Summarize and compact conversation history to free context window |\n| \`/autocompact [400k|1m|default] [--all]\` | View or set auto-compaction token threshold (this model or all) |\n| \`/goal <task>\` | Autonomous mode: run tools until the goal is 100% achieved and verified |\n| \`/plan <task>\` | Architectural planning mode: create a step-by-step plan before editing files |\n| \`/subagent <task>\` | Launch parallel subagents to tackle concurrent tasks |\n| \`/skill <name>\` | Activate an installed skill (e.g. \`/skill reverse-engineer-anything\`) |\n| \`/web <query>\` | Search the live web and analyze online documentation |\n| \`/clear\` | Clear the current conversation context |\n| \`/mcp\` | Check connected MCP servers and their available tools |\n| \`/memory <query>\` | Search and inspect persistent cross-session memories |\n| \`/help\` | Show all available slash commands and keyboard shortcuts |\n\n**Keyboard Shortcuts:**\n- \`Enter\`: Send message / select command from palette\n- \`Shift + Enter\`: Insert newline in prompt\n- \`/\`: Open slash commands palette\n- \`@\`: Open file & git context autocomplete\n- \`Escape\`: Dismiss popovers & modals\n- \`Ctrl + K\` / \`Cmd + K\`: Focus prompt input`
    });
    renderMessages();
    return;
  }

  if (firstWord === '/caveman') {
    const rest = trimmedText.slice(8).trim();
    if (!rest) {
      if (input) {
        input.value = '';
        if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
      }
      state.pendingAttachments = [];
      renderPendingAttachments();
      toggleCavemanMode();
      return;
    }
    if (!state.cavemanMode) {
      toggleCavemanMode();
    }
    text = rest;
  } else if (firstWord === '/ponytail') {
    const rest = trimmedText.slice(9).trim();
    if (!rest) {
      if (input) {
        input.value = '';
        if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
      }
      state.pendingAttachments = [];
      renderPendingAttachments();
      togglePonytailMode();
      return;
    }
    if (!state.ponytailMode) {
      togglePonytailMode();
    }
    text = rest;
  } else if (firstWord === '/compact') {
    text = 'Please summarize and compact our conversation history, preserving key architectural decisions, modified files, and open tasks so we can free up context window space.';
  } else if (firstWord === '/mcp') {
    text = 'Please call mcp_status and list all connected MCP servers and their tools.';
  } else if (firstWord === '/plan') {
    const rest = trimmedText.slice(5).trim();
    text = `[MODE: PLAN ONLY] Create a detailed step-by-step implementation plan for the following task without modifying files yet: ${rest || 'Analyze codebase and plan next steps'}`;
  } else if (firstWord === '/goal') {
    const rest = trimmedText.slice(5).trim();
    text = `[MODE: AUTONOMOUS GOAL] You are in autonomous goal mode. Execute all necessary tools, verify results, and do not stop until the goal is fully achieved: ${rest || 'Complete the assigned objective autonomously'}`;
  } else if (firstWord === '/web') {
    const rest = trimmedText.slice(4).trim();
    text = `[WEB RESEARCH] Use the web_search and read_url tools to research: ${rest || 'latest information and documentation'}`;
  } else if (firstWord === '/subagent') {
    const rest = trimmedText.slice(9).trim();
    text = `[MODE: SUBAGENT DELEGATION] Launch parallel subagent workers to accomplish: ${rest || 'the subtasks in parallel'}`;
  } else if (firstWord === '/skill') {
    const rest = trimmedText.slice(6).trim();
    text = `Activate and execute skill: ${rest || 'matching the project needs'}`;
  } else if (firstWord === '/duel') {
    const rest = trimmedText.slice(5).trim();
    text = `[MODE: SECURITY DUEL] Launch a Red Team vs. White Team autonomous security duel: ${rest || 'Perform full 6-pillar attack surface enumeration, AST taint analysis, supply-chain audit, PoC verification, and surgical remediation'}`;
    setAgentMode('Duel');
  } else if (firstWord === '/memory') {
    const rest = trimmedText.slice(7).trim();
    text = `Use memory_recall to search persistent memories for: ${rest || 'recent project insights and decisions'}`;
  }

  if (input) {
    input.value = '';
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(input);
  }

  const currentAttachments = [...(state.pendingAttachments || [])];
  state.pendingAttachments = [];
  renderPendingAttachments();

  const imagesPayload = currentAttachments
    .filter(a => a.kind === 'image')
    .map(a => ({ name: a.name, mime_type: a.mime_type, data: a.data_base64 }));

  const docsPayload = currentAttachments
    .filter(a => a.kind === 'document')
    .map(a => ({ name: a.name, size: a.size, mime_type: a.mime_type, data_base64: a.data_base64, text_content: a.text_content }));

  const userTurnImages = currentAttachments
    .filter(a => a.kind === 'image')
    .map(a => ({ name: a.name, mime_type: a.mime_type, data_url: a.preview_url }));

  const userTurnAttachments = currentAttachments
    .filter(a => a.kind === 'document')
    .map(a => ({ name: a.name, size: a.size, mime_type: a.mime_type }));

  isAgentRunning = true;
  const myRunId = ++activeTurnRunId;
  activeChatAbortController = new AbortController();

  const sendBtn = document.getElementById('send-btn');
  if (sendBtn) {
    sendBtn.className = 'w-7 h-7 rounded-lg bg-red-600 hover:bg-red-500 text-white border border-red-500/50 flex items-center justify-center transition shadow-lg';
    sendBtn.title = 'Stop generation';
    sendBtn.innerHTML = '<i data-lucide="square" class="w-3 h-3 fill-current"></i>';
  }
  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons();
  }

  let conv = getActiveConversation();
  if (!conv) {
    await createNewConversationFallback();
    conv = getActiveConversation();
  }

  if (!conv.turns || conv.turns.length === 0) {
    conv.title = text.slice(0, 42) + (text.length > 42 ? '...' : '');
    document.getElementById('feed-project-title').textContent = conv.title;
    renderConversations();
  }

  // Append user message and optimistic running turn
  conv.turns.push({
    role: 'user',
    text: text,
    images: userTurnImages,
    attachments: userTurnAttachments,
    timestamp: new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  });

  const pendingTurn = {
    _isLivePendingTurn: true,
    _convId: conv.id,
    role: 'agent',
    model: state.selectedModel,
    reasoning_effort: state.reasoningEffort || 'high',
    caveman_mode: Boolean(state.cavemanMode),
    ponytail_mode: Boolean(state.ponytailMode),
    timestamp: 'running...',
    planningSteps: [
      { text: `Running Unjess Agent (${state.selectedModel}) in ${state.activeWorkspaceName}...`, status: 'running' }
    ],
    toolCalls: [],
    filesCreated: [],
    diffs: [],
    text: ''
  };
  activePendingTurn = pendingTurn;
  conv.turns.push(pendingTurn);
  _chatStickToBottom = true;
  renderMessages(true);

  // Poll /api/harness/live every 650ms with an in-flight guard so slow turns never pile up overlapping requests
  if (activeLivePollTimer) clearInterval(activeLivePollTimer);
  let _livePollInFlight = false;
  activeLivePollTimer = setInterval(async () => {
    if (!isAgentRunning || myRunId !== activeTurnRunId || _livePollInFlight) return;
    _livePollInFlight = true;
    try {
      const liveResp = await fetch(`${API_BASE}/api/harness/live`);
      if (liveResp.ok) {
        const live = await liveResp.json();
        if (live) {
          if (live.pending_subagent_approval) {
            handlePendingSubagentApproval(live.pending_subagent_approval);
          } else if (activeApprovalId) {
            hideSubagentApprovalCard();
          }
          if (live.pending_command_approval) {
            handlePendingCommandApproval(live.pending_command_approval);
          } else {
            hideCommandApprovalCard();
          }
          if (live.pending_question) {
            handlePendingQuestion(live.pending_question);
          } else {
            hideQuestionCard();
          }
          if (live.pending_plan) {
            handlePendingPlan(live.pending_plan);
          } else {
            hidePlanCard();
          }
          if (live.running) {
            if (typeof live.conv_id === 'string' && live.conv_id) {
              pendingTurn._convId = live.conv_id;
              const targetConv = (state.conversations || []).find(c => c && c.id === live.conv_id);
              if (targetConv) ensurePendingTurnAttached(targetConv);
            }
            if (typeof live.reasoning_effort === 'string' && live.reasoning_effort) pendingTurn.reasoning_effort = live.reasoning_effort;
            if (typeof live.caveman_mode === 'boolean') pendingTurn.caveman_mode = live.caveman_mode;
            if (typeof live.ponytail_mode === 'boolean') pendingTurn.ponytail_mode = live.ponytail_mode;
            const liveSteps = live.planningSteps || live.planning_steps;
            if (Array.isArray(liveSteps) && liveSteps.length > 0) {
              pendingTurn.planningSteps = liveSteps;
            }
            const liveTools = live.toolCalls || live.tool_calls;
            if (Array.isArray(liveTools)) {
              pendingTurn.toolCalls = liveTools;
            }
            const liveFiles = live.filesCreated || live.files_touched;
            if (Array.isArray(liveFiles)) {
              pendingTurn.filesCreated = liveFiles;
            }
            if (Array.isArray(live.diffs)) {
              pendingTurn.diffs = live.diffs;
            }
            if (Array.isArray(live.subagents) && live.subagents.length > 0) {
              pendingTurn.subagents = live.subagents;
              mergeSubagentRuns(live.subagents);
            }
            if (typeof live.thinking === 'string') {
              pendingTurn.thinking = live.thinking;
            }
            if (typeof live.elapsed_s === 'number') {
              pendingTurn.elapsed_s = live.elapsed_s;
              pendingTurn.timestamp = `running (${live.elapsed_s.toFixed(1)}s)...`;
            }
            if (typeof live.text === 'string') {
              pendingTurn.text = live.text;
            }
            if (typeof live.context_tokens === 'number' && live.context_tokens > 0) {
              state.liveContextTokens = live.context_tokens;
              state.liveContextConvId = live.conv_id || '';
              if (typeof updateComposerContextIndicator === 'function') {
                updateComposerContextIndicator(getActiveConversation());
              }
            }
            if (!document.hidden) {
              updateLiveTurnDOM(pendingTurn);
            }
          } else {
            state.liveContextTokens = 0;
            state.liveContextConvId = '';
          }
        }
      }
    } catch (e) {
    } finally {
      _livePollInFlight = false;
    }
  }, 650);

  const enabledToolsMap = {};
  Object.values(state.tools).forEach(t => { enabledToolsMap[t.id] = t.enabled; });

  const activeModelObj = (state.selectedProvider
    ? state.models.find(m => m.id === state.selectedModel && normalizeProviderId(m.provider, m.provider_id) === state.selectedProvider)
    : null) || state.models.find(m => m.id === state.selectedModel);
  const modelProviderId = activeModelObj ? normalizeProviderId(activeModelObj.provider, activeModelObj.provider_id) : '';
  const activeProvider = modelProviderId || state.selectedProvider || (state.settings && state.settings.provider) || '';

  const reqBodyStr = JSON.stringify({
    conversation_id: conv.id,
    prompt: text,
    model: state.selectedModel,
    provider: activeProvider,
    reasoning_effort: state.reasoningEffort || 'high',
    workspace: (conv && (conv.mode === 'quick' || isQuickWorkspacePath(conv.workspace))) ? (conv.workspace || '__quick__') : (conv && conv.workspace ? conv.workspace : state.activeWorkspace),
    tools: enabledToolsMap,
    agent_mode: state.agentMode || 'Autonomous',
    caveman_mode: Boolean(state.cavemanMode),
    ponytail_mode: Boolean(state.ponytailMode),
    subagent_id: subagentId,
    images: imagesPayload,
    attachments: docsPayload,
  });

  try {
    let resp = null;
    let syncedViaLiveState = false;
    const reqStartTime = Date.now();
    try {
      resp = await fetch(`${API_BASE}/api/harness/chat`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: reqBodyStr,
        signal: activeChatAbortController ? activeChatAbortController.signal : undefined
      });
    } catch (initialErr) {
      if (initialErr.name === 'AbortError' || myRunId !== activeTurnRunId) {
        return;
      }
      // Check if the turn is actively running on the backend (e.g. WebView2 HTTP connection timed out during a long turn)
      let liveRunning = false;
      try {
        const checkResp = await fetch(`${API_BASE}/api/harness/live`);
        if (checkResp.ok) {
          const checkData = await checkResp.json();
          liveRunning = Boolean(checkData && checkData.running);
        }
      } catch (_) {}

      if (liveRunning || (Date.now() - reqStartTime > 3000)) {
        // Wait until the backend finishes the running turn instead of sending a duplicate POST!
        while (isAgentRunning && myRunId === activeTurnRunId) {
          await new Promise(r => setTimeout(r, 600));
          if (myRunId !== activeTurnRunId) return;
          try {
            const pollR = await fetch(`${API_BASE}/api/harness/live`);
            if (pollR.ok) {
              const pollD = await pollR.json();
              if (!pollD || !pollD.running) break;
            }
          } catch (_) {
            break;
          }
        }
        if (myRunId !== activeTurnRunId) return;
        const stateResp = await fetch(`${API_BASE}/api/harness/state`);
        if (stateResp.ok) {
          const stateData = await stateResp.json();
          const syncedConvs = (stateData.state && stateData.state.conversations) || stateData.conversations;
          if (Array.isArray(syncedConvs)) {
            state.conversations = syncedConvs;
          }
          await refreshWorkspaceFiles();
          syncedViaLiveState = true;
        } else {
          throw initialErr;
        }
      } else {
        // Immediate connection hiccup (<3s and not running): wait 800ms and retry once
        await new Promise(r => setTimeout(r, 800));
        if (myRunId !== activeTurnRunId) return;
        resp = await fetch(`${API_BASE}/api/harness/chat`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: reqBodyStr,
          signal: activeChatAbortController ? activeChatAbortController.signal : undefined
        });
      }
    }

    if (activeLivePollTimer) {
      clearInterval(activeLivePollTimer);
      activeLivePollTimer = null;
    }
    hideSubagentApprovalCard();
    hideCommandApprovalCard();
    hideQuestionCard();
    hidePlanCard();

    if (myRunId !== activeTurnRunId) return;

    if (syncedViaLiveState) {
      isBackendAlive = true;
      setBackendStatus(true, 'Engine Ready');
      playCompletionSound(false);
    } else if (resp && resp.ok) {
      isBackendAlive = true;
      setBackendStatus(true, 'Engine Ready');
      const data = await resp.json();
      if (data.settings) {
        state.settings = data.settings;
        const globalInput = document.getElementById('settings-auto-compact-tokens');
        if (globalInput && data.settings.auto_compact_tokens !== undefined) {
          globalInput.value = String(data.settings.auto_compact_tokens);
        }
        state.contextTelemetry = null;
        if (typeof syncComposerAutoCompactUI === 'function') syncComposerAutoCompactUI();
        if (typeof updateComposerContextIndicator === 'function') updateComposerContextIndicator(getActiveConversation());
      }
      if (data.conversation) {
        const idx = state.conversations.findIndex(c => c.id === conv.id);
        if (idx !== -1) {
          state.conversations[idx] = data.conversation;
        } else {
          state.conversations.unshift(data.conversation);
          state.activeConvId = data.conversation.id;
        }
      }
      if (data.agent) {
        const agIdx = state.agents.findIndex(a => a.id === data.agent.id);
        if (agIdx !== -1) state.agents[agIdx] = data.agent;
        renderAgents();
      }
      if (Array.isArray(data.subagent_runs)) {
        mergeSubagentRuns(data.subagent_runs);
      } else if (Array.isArray(data.subagents)) {
        mergeSubagentRuns(data.subagents);
      }
      await refreshWorkspaceFiles();
      playCompletionSound(false);
    } else {
      const errData = await (resp ? resp.json().catch(() => ({})) : Promise.resolve({}));
      pendingTurn.planningSteps = [{ text: 'Request failed', status: 'error' }];
      pendingTurn.text = `**Error**: ${errData.error || (resp ? 'HTTP ' + resp.status : 'Request failed')}`;
    }
  } catch (err) {
    if (activeLivePollTimer) {
      clearInterval(activeLivePollTimer);
      activeLivePollTimer = null;
    }
    hideSubagentApprovalCard();
    hideCommandApprovalCard();
    hideQuestionCard();
    hidePlanCard();
    if (err.name === 'AbortError' || myRunId !== activeTurnRunId) {
      return;
    }
    isBackendAlive = false;
    setBackendStatus(false, 'Starting Daemon...');
    pendingTurn.planningSteps = [{ text: 'Backend connection error', status: 'error' }];
    pendingTurn.text = `**Cannot reach Unjess backend at ${API_BASE}**: ${err.message}\n\n*Auto-reconnect will restore status as soon as the engine is ready.*`;
  }

  if (myRunId === activeTurnRunId) {
    const shouldStickAtFinish = _chatStickToBottom;
    activeChatAbortController = null;
    resetSendButtonUI();
    renderConversations();
    renderMessages(shouldStickAtFinish);
    pollWatchdogStatus(false).catch(() => {});
  }
}

