// -------------------------------------------------------------------------
// 9. REAL CHAT EXECUTION ENGINE (/api/harness/chat + /api/harness/live + /api/harness/abort)
// -------------------------------------------------------------------------
let isAgentRunning = false;
let activeChatAbortController = null;
let activeLivePollTimer = null;
let activeTurnRunId = 0;
let activePendingTurn = null;

function ensurePendingTurnAttached(conv) {
  if (!conv || !Array.isArray(conv.turns) || !isAgentRunning || !activePendingTurn) return;
  if (activePendingTurn._convId && conv.id !== activePendingTurn._convId) return;
  if (!conv.turns.includes(activePendingTurn)) {
    const lastIdx = conv.turns.length - 1;
    if (lastIdx >= 0 && conv.turns[lastIdx] && conv.turns[lastIdx].role === 'agent' && String(conv.turns[lastIdx].timestamp || '').startsWith('running')) {
      conv.turns[lastIdx] = activePendingTurn;
    } else {
      conv.turns.push(activePendingTurn);
    }
  }
}

function resetSendButtonUI() {
  isAgentRunning = false;
  activePendingTurn = null;
  if (activeLivePollTimer) {
    clearInterval(activeLivePollTimer);
    activeLivePollTimer = null;
  }
  const sendBtn = document.getElementById('send-btn');
  if (sendBtn) {
    sendBtn.className = 'w-7 h-7 rounded-lg bg-zinc-100 hover:bg-white text-zinc-950 border border-zinc-200 flex items-center justify-center transition shadow-lg';
    sendBtn.title = 'Send message (Enter)';
    sendBtn.innerHTML = '<i data-lucide="send" class="w-3.5 h-3.5"></i>';
  }
  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons();
  }
}

async function abortRunningAgent() {
  activeTurnRunId++; // Invalidate any in-flight turn completion handler
  if (activeLivePollTimer) {
    clearInterval(activeLivePollTimer);
    activeLivePollTimer = null;
  }
  if (activeChatAbortController) {
    try { activeChatAbortController.abort(); } catch (_) {}
    activeChatAbortController = null;
  }
  hideSubagentApprovalCard();
  hideCommandApprovalCard();
  hideQuestionCard();
  hidePlanCard();

  // Mark any optimistic "running..." turn in the active conversation as Stopped
  const conv = getActiveConversation();
  if (conv && Array.isArray(conv.turns) && conv.turns.length > 0) {
    const lastTurn = conv.turns[conv.turns.length - 1];
    if (lastTurn && lastTurn.role === 'agent' && String(lastTurn.timestamp || '').startsWith('running')) {
      lastTurn.timestamp = 'stopped';
      if (Array.isArray(lastTurn.planningSteps)) {
        lastTurn.planningSteps.forEach(s => { if (s.status === 'running') s.status = 'completed'; });
      }
      if (Array.isArray(lastTurn.toolCalls)) {
        lastTurn.toolCalls.forEach(tc => { if (tc.status === 'running') tc.status = 'error'; });
      }
      if (!lastTurn.text) {
        lastTurn.text = '[Turn stopped by user]';
      }
    }
  }
  resetSendButtonUI();
  renderMessages(false);
  showToast('Generation stopped', 'info');

  try {
    await fetch(`${API_BASE}/api/harness/abort`, { method: 'POST' });
  } catch (e) {}
}

async function handleClearContext() {
  const conv = getActiveConversation();
  if (!conv) return;
  conv.turns = [];
  renderMessages();
  const btnClearContext = document.getElementById('btn-clear-context');
  if (btnClearContext) {
    btnClearContext.textContent = 'History cleared';
    setTimeout(() => { btnClearContext.textContent = 'Clear conversation history'; }, 1500);
  }
  try {
    await fetch(`${API_BASE}/api/harness/conversations/${conv.id}/clear`, { method: 'POST' });
  } catch (e) {}
}

