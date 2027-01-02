// -------------------------------------------------------------------------
// 3b. GIT BRANCH BADGE & MESSAGES RENDERER (Smart Scroll + State Preservation)
// -------------------------------------------------------------------------
function updateGitBadge(gitInfo) {
  if (gitInfo) state.gitInfo = gitInfo;
  const info = gitInfo || state.gitInfo;
  const badge = document.getElementById('header-git-badge');
  const branchEl = document.getElementById('header-git-branch');
  const dotEl = document.getElementById('header-git-status-dot');
  const changesEl = document.getElementById('header-git-changes');
  if (!badge || !branchEl || !dotEl || !changesEl) return;

  if (!info || !info.is_repo) {
    badge.classList.add('hidden');
    badge.classList.remove('flex');
    return;
  }

  badge.classList.remove('hidden');
  badge.classList.add('flex');
  branchEl.textContent = info.branch || 'HEAD';

  if (info.is_dirty) {
    dotEl.className = 'w-1.5 h-1.5 rounded-full bg-sky-400 animate-pulse';
    dotEl.title = `${info.changed_count} uncommitted changed files`;
    changesEl.textContent = `+${info.changed_count}`;
    changesEl.classList.remove('hidden');
    badge.title = `Git Branch: ${info.branch} (${info.changed_count} uncommitted changes)`;
  } else {
    dotEl.className = 'w-1.5 h-1.5 rounded-full bg-emerald-400';
    dotEl.title = 'Working tree clean';
    changesEl.classList.add('hidden');
    badge.title = `Git Branch: ${info.branch} (Clean working tree)`;
  }
}

let lastRenderedTurnsFingerprint = '';
let lastRenderedConvId = '';

function computeTurnsFingerprint(turns) {
  if (!Array.isArray(turns) || turns.length === 0) return '0';
  let fp = String(turns.length);
  for (let i = 0; i < turns.length; i++) {
    const t = turns[i];
    if (!t) continue;
    const textLen = (t.text || '').length;
    const textTail = (t.text || '').slice(-16);
    const planLen = (t.planningSteps || []).length;
    const lastStep = planLen > 0 ? t.planningSteps[planLen - 1] : null;
    const lastStepSig = lastStep ? `${lastStep.status || ''}:${(lastStep.text || '').slice(-20)}:${(lastStep.detail || '').length}` : '';
    const toolsLen = (t.toolCalls || []).length;
    const subLen = (t.subagents || []).length;
    const diffsLen = (t.diffs || []).length;
    const filesLen = (t.filesCreated || []).length;
    const thinkLen = (t.thinking || '').length;
    const ts = t.timestamp || '';
    const lastTcObj = toolsLen > 0 ? t.toolCalls[toolsLen - 1] : null;
    const lastTc = lastTcObj ? `${lastTcObj.status || ''}:${lastTcObj.name || ''}:${JSON.stringify(lastTcObj.arguments || '')}` : '';
    fp += `|${i}:${t.role}:${textLen}:${textTail}:${planLen}:${lastStepSig}:${toolsLen}:${lastTc}:${subLen}:${diffsLen}:${filesLen}:${thinkLen}:${ts}`;
  }
  return fp;
}

function copyTextToClipboard(text) {
  if (!text) return;
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).catch(() => {});
  } else {
    const ta = document.createElement('textarea');
    ta.value = text;
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); } catch(e){}
    document.body.removeChild(ta);
  }
}
window.copyTextToClipboard = copyTextToClipboard;

function formatToolCleanAction(toolName, args, status) {
  if (typeof args === 'string') {
    try { args = JSON.parse(args); } catch (e) { args = {}; }
  }
  args = args || {};
  const isRunning = status === 'running';

  if (toolName === 'run_command' || toolName === 'bash' || toolName === 'cmd' || toolName === 'powershell' || toolName === 'exec') {
    const cmd = args.command || args.cmd || args.CommandLine || '';
    const shortCmd = cmd.length > 70 ? cmd.slice(0, 67) + '...' : cmd;
    if (isRunning) return { label: `Running ${shortCmd || 'command'}...`, full: cmd, icon: 'terminal', iconColor: 'text-sky-400' };
    if (status === 'error') return { label: `Failed: ${shortCmd || 'command'}`, full: cmd, icon: 'terminal', iconColor: 'text-red-400' };
    return { label: `Ran ${shortCmd || 'command'}`, full: cmd, icon: 'terminal', iconColor: 'text-sky-400' };
  }

  if (toolName === 'read_file' || toolName === 'read_file_range' || toolName === 'view_file') {
    const path = args.Path || args.path || args.file || '';
    const base = path.split(/[/\\]/).pop() || path || 'file';
    const range = (args.StartLine || args.start_line) ? ` (lines ${args.StartLine || args.start_line}-${args.EndLine || args.end_line || ''})` : '';
    const label = `Read ${base}${range}`;
    return { label, full: path, icon: 'file-text', iconColor: 'text-zinc-400' };
  }

  if (toolName === 'edit_file') {
    const path = args.Path || args.path || args.file || '';
    const base = path.split(/[/\\]/).pop() || path || 'file';
    const label = `Edited ${base}`;
    return { label, full: path, icon: 'file-code', iconColor: 'text-emerald-400', isEdit: true, path };
  }

  if (toolName === 'write_file') {
    const path = args.Path || args.path || args.file || '';
    const base = path.split(/[/\\]/).pop() || path || 'file';
    const label = `Created ${base}`;
    return { label, full: path, icon: 'file-plus', iconColor: 'text-emerald-400', isCreate: true, path };
  }

  if (toolName === 'grep_search' || toolName === 'file_search' || toolName === 'find_by_name') {
    const q = args.query || args.pattern || args.search_term || '';
    const shortQ = q.length > 40 ? q.slice(0, 37) + '...' : q;
    const label = shortQ ? `Searched for "${shortQ}"` : `Searched codebase`;
    return { label, full: q, icon: 'search', iconColor: 'text-amber-400' };
  }

  if (toolName === 'browser_use') {
    const action = args.action || 'action';
    const target = args.url || (args.index !== undefined && args.index !== null && args.index !== '' ? '[' + args.index + ']' : (args.text ? '"' + (args.text.length > 25 ? args.text.slice(0, 22) + '...' : args.text) + '"' : ''));
    const label = `Browser • ${action}${target ? ' ' + target : ''}`;
    return { label, full: JSON.stringify(args), icon: 'globe', iconColor: 'text-sky-400', isBrowser: true };
  }

  if (toolName === 'ask_question') {
    return { label: `Asked question`, full: JSON.stringify(args), icon: 'help-circle', iconColor: 'text-amber-400' };
  }

  if (toolName === 'invoke_subagent' || toolName === 'subagent') {
    const role = args.Role || args.role || args.TypeName || 'subagent';
    return { label: `Spawned subagent: ${role}`, full: JSON.stringify(args), icon: 'users', iconColor: 'text-indigo-400' };
  }

  const shortArgs = JSON.stringify(args).slice(0, 45);
  return { label: `${toolName} ${shortArgs !== '{}' ? shortArgs : ''}`.trim(), full: JSON.stringify(args), icon: 'wrench', iconColor: 'text-zinc-400' };
}

function getUnifiedActivityItems(turn, turnIdx) {
  const items = [];
  const steps = Array.isArray(turn.planningSteps) ? turn.planningSteps : [];
  const toolCalls = Array.isArray(turn.toolCalls) ? turn.toolCalls : [];
  const subagents = Array.isArray(turn.subagents) ? turn.subagents : [];

  let toolIdx = 0;

  if (steps.length > 0) {
    steps.forEach((step, sIdx) => {
      if (step.text && step.text.startsWith('Running Unjess Agent') && steps.length > 1) {
        return;
      }

      if (step.type === 'thinking') {
        const dur = (typeof step.duration_s === 'number' && step.duration_s >= 0) ? step.duration_s : null;
        const durText = dur !== null ? (dur < 10 ? dur.toFixed(1) + 's' : Math.round(dur) + 's') : '';
        const isRunning = step.status === 'running';
        const content = step.detail || '';
        if (!isRunning && !content.trim()) {
          return;
        }
        const title = isRunning ? `Thinking...${durText ? ' (' + durText + ')' : ''}` : `Thought for ${durText || 'a moment'}`;
        items.push({
          id: step.id || `think_${sIdx}`,
          type: 'thinking',
          status: step.status || (isRunning ? 'running' : 'completed'),
          title: title,
          content: content,
          durationText: durText,
          duration_s: dur
        });
      } else if (step.type === 'analysis') {
        items.push({
          id: step.id || `analysis_${sIdx}`,
          type: 'analysis',
          status: step.status || 'completed',
          title: step.text || 'Analysis Note',
          content: step.detail || ''
        });
      } else if (step.type === 'tool' || step.tool) {
        let tc = null;
        if (toolIdx < toolCalls.length) {
          tc = toolCalls[toolIdx++];
        }
        const toolName = (tc && tc.name) || step.tool || 'tool';
        const toolArgs = (tc && tc.arguments) || step.arguments || step.args || {};
        const toolResult = (tc && (tc.result || tc.output)) || step.detail || '';
        const dur = (tc && typeof tc.duration_s === 'number') ? tc.duration_s : ((typeof step.duration_s === 'number') ? step.duration_s : null);
        const durText = dur !== null ? (dur < 10 ? dur.toFixed(1) + 's' : Math.round(dur) + 's') : '';
        const status = (tc && tc.status) || step.status || 'completed';

        items.push({
          id: (tc && (tc.id || tc.call_id)) || step.id || `tool_${sIdx}`,
          type: 'tool',
          toolName: toolName,
          arguments: toolArgs,
          result: toolResult,
          status: status,
          durationText: durText,
          duration_s: dur,
          stepText: step.text,
          tc: tc
        });
      } else {
        items.push({
          id: step.id || `step_${sIdx}`,
          type: 'step',
          status: step.status || 'completed',
          title: step.text || 'Action',
          content: step.detail || '',
          duration_s: step.duration_s
        });
      }
    });

    while (toolIdx < toolCalls.length) {
      const tc = toolCalls[toolIdx++];
      const dur = typeof tc.duration_s === 'number' ? tc.duration_s : null;
      const durText = dur !== null ? (dur < 10 ? dur.toFixed(1) + 's' : Math.round(dur) + 's') : '';
      items.push({
        id: tc.id || `tc_extra_${toolIdx}`,
        type: 'tool',
        toolName: tc.name,
        arguments: tc.arguments,
        result: tc.result || tc.output || '',
        status: tc.status || 'completed',
        durationText: durText,
        duration_s: dur,
        tc: tc
      });
    }
  } else {
    if (turn.thinking && String(turn.thinking).trim()) {
      const dur = typeof turn.elapsed_s === 'number' ? turn.elapsed_s : null;
      const durText = dur !== null ? (dur < 10 ? dur.toFixed(1) + 's' : Math.round(dur) + 's') : '';
      items.push({
        id: 'think_direct',
        type: 'thinking',
        status: 'completed',
        title: `Thought for ${durText || 'a moment'}`,
        content: turn.thinking,
        durationText: durText,
        duration_s: dur
      });
    }
    toolCalls.forEach((tc, tIdx) => {
      const dur = typeof tc.duration_s === 'number' ? tc.duration_s : null;
      const durText = dur !== null ? (dur < 10 ? dur.toFixed(1) + 's' : Math.round(dur) + 's') : '';
      items.push({
        id: tc.id || `tc_${tIdx}`,
        type: 'tool',
        toolName: tc.name,
        arguments: tc.arguments,
        result: tc.result || tc.output || '',
        status: tc.status || 'completed',
        durationText: durText,
        duration_s: dur,
        tc: tc
      });
    });
  }

  subagents.forEach((sub, subIdx) => {
    items.push({
      id: sub.id || `sub_${subIdx}`,
      type: 'subagent',
      status: sub.status || 'completed',
      subagent: sub
    });
  });

  return items;
}

function computeActivitySubtitle(turn, items) {
  const isRunning = turn.timestamp && String(turn.timestamp).startsWith('running');
  let cmdCount = 0;
  let editCount = 0;
  let readCount = 0;
  let writeCount = 0;
  let thinkSeconds = 0;
  let lastActionLabel = '';

  items.forEach(it => {
    if (it.type === 'thinking') {
      if (typeof it.duration_s === 'number') thinkSeconds += it.duration_s;
    } else if (it.type === 'tool') {
      const name = it.toolName;
      if (name === 'run_command' || name === 'bash' || name === 'cmd' || name === 'powershell' || name === 'exec') {
        cmdCount++;
        if (it.status === 'running') lastActionLabel = 'running command';
      } else if (name === 'edit_file') {
        editCount++;
        if (it.status === 'running') lastActionLabel = 'editing file';
      } else if (name === 'read_file' || name === 'read_file_range' || name === 'view_file') {
        readCount++;
        if (it.status === 'running') lastActionLabel = 'reading file';
      } else if (name === 'write_file') {
        writeCount++;
        if (it.status === 'running') lastActionLabel = 'creating file';
      } else {
        if (it.status === 'running') lastActionLabel = name;
      }
    }
  });

  const parts = [];
  if (readCount > 0 && editCount === 0 && cmdCount === 0) {
    parts.push(readCount === 1 ? 'Explored file' : `Explored ${readCount} files`);
  }
  if (cmdCount > 0) {
    parts.push(cmdCount === 1 ? 'ran command' : `ran ${cmdCount} commands`);
  }
  if (editCount > 0) {
    parts.push(editCount === 1 ? 'edited file' : `edited ${editCount} files`);
  }
  if (writeCount > 0) {
    parts.push(writeCount === 1 ? 'created file' : `created ${writeCount} files`);
  }

  if (parts.length > 0) {
    parts[0] = parts[0].charAt(0).toUpperCase() + parts[0].slice(1);
  }

  const thinkText = thinkSeconds > 0 ? `Thought for ${thinkSeconds < 10 ? thinkSeconds.toFixed(1) + 's' : Math.round(thinkSeconds) + 's'}` : '';

  if (parts.length === 0) {
    if (thinkText) return thinkText;
    if (isRunning) return lastActionLabel ? `Working • ${lastActionLabel}...` : 'Working...';
    return 'Completed actions';
  }

  let summary = parts.join(', ');
  if (thinkText) {
    summary += ` • ${thinkText}`;
  }
  return summary;
}

function buildAgentTurnInnerHtml(turn, turnIdx, openDetailsKeys = new Set(), closedDetailsKeys = new Set(), openPlanningKeys = new Set()) {
  // 0. Store diffs in global registry for right inspector panel
  if (turn.diffs && turn.diffs.length > 0) {
    window._turnDiffStore = window._turnDiffStore || {};
    turn.diffs.forEach(d => {
      if (d && d.path) {
        window._turnDiffStore[`${turnIdx}::${d.path}`] = d.diff || '';
      }
    });
  }

  // Map to find diff stats by path
  const diffMap = new Map();
  (turn.diffs || []).forEach(d => {
    if (d && d.path) {
      diffMap.set(d.path, d);
      const base = d.path.split(/[/\\]/).pop();
      if (base) diffMap.set(base, d);
    }
  });

  // 1. Build unified Antigravity-style activity timeline items
  const unifiedItems = getUnifiedActivityItems(turn, turnIdx);
  const isRunning = turn.timestamp && String(turn.timestamp).startsWith('running');
  const hasTechnicalContent = unifiedItems.length > 0 || (turn.diffs && turn.diffs.length > 0);

  let activityHtml = '';
  if (hasTechnicalContent) {
    const activityKey = `activity_turn_${turnIdx}`;
    // Strict hidden-by-default: only open if explicitly opened by user
    const isActivityOpen = openDetailsKeys.has(activityKey);
    const durText = (typeof turn.elapsed_s === 'number' && turn.elapsed_s > 0)
      ? (turn.elapsed_s < 60 ? turn.elapsed_s.toFixed(1) + 's' : Math.floor(turn.elapsed_s / 60) + 'm ' + Math.round(turn.elapsed_s % 60) + 's')
      : '';

    const subtitleText = computeActivitySubtitle(turn, unifiedItems);

    const unifiedTimelineHtml = unifiedItems.map((item, itemIdx) => {
      const itemKey = `act_item_${turnIdx}_${item.id || itemIdx}`;
      const itemRunning = item.status === 'running';
      const isItemOpen = openDetailsKeys.has(itemKey) || (itemRunning && item.type === 'thinking' && !closedDetailsKeys.has(itemKey));

      // Solid, unclipped status dot (never clipped by overflow:hidden)
      let statusDotHtml = '';
      if (itemRunning) {
        statusDotHtml = `
          <span class="relative flex h-2 w-2 flex-shrink-0 mr-2.5">
            <span class="animate-ping absolute inline-flex h-full w-full rounded-full bg-sky-400 opacity-75"></span>
            <span class="relative inline-flex rounded-full h-2 w-2 bg-sky-400 shadow-[0_0_8px_rgba(56,189,248,0.8)]"></span>
          </span>
        `;
      } else if (item.status === 'error') {
        statusDotHtml = `<span class="w-2 h-2 rounded-full bg-red-400 flex-shrink-0 mr-2.5 shadow-[0_0_6px_rgba(248,113,113,0.5)]"></span>`;
      } else {
        statusDotHtml = `<span class="w-2 h-2 rounded-full bg-emerald-400 flex-shrink-0 mr-2.5 shadow-[0_0_6px_rgba(52,211,153,0.4)]"></span>`;
      }

      let iconHtml = '';
      let titleHtml = '';
      let tooltipText = '';
      let diffBadgeHtml = '';
      let diffButtonHtml = '';
      let bodyHtml = '';

      if (item.type === 'thinking') {
        iconHtml = `<i data-lucide="brain" class="w-3.5 h-3.5 text-purple-400 flex-shrink-0 mr-1.5"></i>`;
        titleHtml = `<span class="${itemRunning ? 'live-thinking-title ' : ''}text-slate-300 font-mono text-[11px]">${escapeHtml(item.title)}</span>`;
        const thinkBody = String(item.content || (itemRunning ? (turn.thinking || '') : '')).trim();
        if (itemRunning || thinkBody) {
          bodyHtml = `
            <pre data-scroll-key="think_scroll_${turnIdx}" data-autoscroll-bottom="${itemRunning ? 'true' : 'false'}" class="thinking-stream-pre mt-1 ml-6 mr-1 p-2.5 rounded-lg bg-black/70 border border-sky-500/20 text-slate-300 font-mono text-[10.5px] leading-relaxed max-h-56 overflow-y-auto whitespace-pre-wrap select-text">${escapeHtml(thinkBody || 'Reasoning...')}</pre>
          `;
        }
      } else if (item.type === 'analysis') {
        iconHtml = `<i data-lucide="message-square-code" class="w-3.5 h-3.5 text-sky-400 flex-shrink-0 mr-1.5"></i>`;
        titleHtml = `<span class="text-slate-300 font-mono text-[11px]">${escapeHtml(item.title)}</span>`;
        if (item.content) {
          bodyHtml = `
            <pre data-scroll-key="act_scroll_${turnIdx}_${item.id}" class="mt-1 ml-6 mr-1 p-2 rounded-lg bg-black/70 border border-white/5 text-slate-300 font-mono text-[10.5px] leading-relaxed max-h-48 overflow-y-auto whitespace-pre-wrap select-text">${escapeHtml(String(item.content).trim())}</pre>
          `;
        }
      } else if (item.type === 'tool') {
        const action = formatToolCleanAction(item.toolName, item.arguments, item.status);
        iconHtml = `<i data-lucide="${action.icon}" class="w-3.5 h-3.5 ${action.iconColor} flex-shrink-0 mr-1.5"></i>`;
        titleHtml = `<span class="text-slate-200 font-mono text-[11px] font-medium">${escapeHtml(action.label)}</span>`;
        tooltipText = action.full || '';

        if (action.path) {
          const matchedDiff = diffMap.get(action.path);
          if (matchedDiff) {
            diffBadgeHtml = `
              <span class="inline-flex items-center space-x-1 font-mono text-[10px] ml-1.5 flex-shrink-0">
                ${matchedDiff.additions > 0 ? `<span class="text-emerald-400">+${matchedDiff.additions}</span>` : ''}
                ${matchedDiff.deletions > 0 ? `<span class="text-red-400">-${matchedDiff.deletions}</span>` : ''}
              </span>
            `;
            diffButtonHtml = `
              <button type="button" onclick="event.stopPropagation(); focusInspectorDiff('${escapeHtml(action.path)}')" class="ml-2 text-[10px] text-emerald-400 hover:text-emerald-300 hover:underline px-1.5 py-0.5 rounded bg-emerald-950/40 border border-emerald-500/20 inline-flex items-center gap-0.5 flex-shrink-0" title="Inspect unified diff in right panel">
                <span>Diff</span>
                <i data-lucide="arrow-up-right" class="w-2.5 h-2.5"></i>
              </button>
            `;
          }
        }

        const rawResult = typeof item.result === 'string' ? item.result : (typeof item.output === 'string' ? item.output : '');
        if (action.isBrowser && rawResult.includes('data:image/')) {
          const imgMatch = rawResult.match(/(data:image\/[a-zA-Z+]+;base64,[A-Za-z0-9+/=]+)/);
          if (imgMatch) {
            const textPart = rawResult.replace(imgMatch[0], '').trim();
            bodyHtml = `
              <div class="mt-1 ml-6 mr-1 p-2 rounded-lg bg-black/70 border border-white/10 space-y-2">
                ${textPart ? `<pre data-scroll-key="act_scroll_${turnIdx}_${item.id}" class="text-slate-300 font-mono whitespace-pre-wrap text-[10px] max-h-32 overflow-y-auto">${escapeHtml(textPart)}</pre>` : ''}
                <div class="rounded-lg overflow-hidden border border-white/10 bg-black/50 p-1">
                  <div class="text-[9.5px] text-zinc-400 font-mono mb-1 flex items-center justify-between">
                    <span>Browser Screenshot</span>
                    <span class="text-sky-400 text-[9px] hover:underline cursor-pointer" onclick="window.open('${imgMatch[0]}', '_blank')">Open Full Res &nearr;</span>
                  </div>
                  <img src="${imgMatch[0]}" alt="Browser Screenshot" class="max-h-60 w-auto rounded border border-white/5 object-contain cursor-pointer hover:opacity-95 transition" onclick="window.open('${imgMatch[0]}', '_blank')" />
                </div>
              </div>
            `;
          }
        }

        if (!bodyHtml) {
          const isCommand = (item.toolName === 'run_command' || item.toolName === 'bash' || item.toolName === 'cmd' || item.toolName === 'powershell');
          const safeOutput = rawResult || (itemRunning ? 'Executing...' : '(no output)');
          bodyHtml = `
            <div class="mt-1 ml-6 mr-1 rounded-lg bg-black/80 border border-white/10 overflow-hidden font-mono text-[10px]">
              ${isCommand ? `
                <div class="px-2.5 py-1 bg-white/[0.03] border-b border-white/5 flex items-center justify-between text-zinc-400 text-[9.5px]">
                  <span class="truncate text-zinc-300 font-mono">${escapeHtml(action.full || '')}</span>
                  <button type="button" onclick="event.stopPropagation(); copyTextToClipboard(this.closest('div')?.nextElementSibling?.textContent || ''); showToast('Output copied', 'info')" class="hover:text-white px-1.5 py-0.5 rounded hover:bg-white/10 text-[9px] transition">Copy</button>
                </div>
              ` : ''}
              <pre data-scroll-key="act_scroll_${turnIdx}_${item.id}" data-autoscroll-bottom="${itemRunning ? 'true' : 'false'}" class="p-2.5 text-zinc-300 whitespace-pre-wrap max-h-52 overflow-y-auto ${itemRunning ? 'animate-pulse text-sky-300/90' : ''}">${escapeHtml(safeOutput)}</pre>
            </div>
          `;
        }
      } else if (item.type === 'subagent') {
        const sub = item.subagent || {};
        iconHtml = `<i data-lucide="users" class="w-3.5 h-3.5 text-indigo-400 flex-shrink-0 mr-1.5"></i>`;
        titleHtml = `<span class="text-zinc-200 font-mono text-[11px]">Subagent: <strong class="text-white">${escapeHtml(sub.role || sub.id)}</strong> <span class="text-zinc-500">(${escapeHtml(sub.current_action || sub.status || 'done')})</span></span>`;
        bodyHtml = `
          <div class="mt-1 ml-6 mr-1 p-2.5 rounded-lg bg-black/70 border border-white/10 text-zinc-300 text-[10.5px]">
            <div class="flex items-center justify-between pb-1.5 border-b border-white/5 mb-1.5">
              <span class="text-zinc-400 text-[10px] font-mono">Subagent Trace</span>
              <button type="button" onclick="event.stopPropagation(); openSubagentPanel('${escapeHtml(sub.id)}');" class="text-sky-400 hover:text-sky-300 text-[10px] font-mono">Inspect Full Trace &rarr;</button>
            </div>
            <div class="markdown-body text-xs">${renderMarkdownText(sub.result || sub.text || '')}</div>
          </div>
        `;
      } else {
        iconHtml = `<i data-lucide="check-circle-2" class="w-3.5 h-3.5 text-zinc-400 flex-shrink-0 mr-1.5"></i>`;
        titleHtml = `<span class="text-slate-300 font-mono text-[11px]">${escapeHtml(item.title || 'Action')}</span>`;
        if (item.content) {
          bodyHtml = `<pre data-scroll-key="act_scroll_${turnIdx}_${item.id}" class="mt-1 ml-6 mr-1 p-2 rounded-lg bg-black/60 border border-white/5 text-slate-300 font-mono text-[10px] max-h-48 overflow-y-auto whitespace-pre-wrap">${escapeHtml(item.content)}</pre>`;
        }
      }

      const durBadgeHtml = item.durationText
        ? `<span class="text-[10px] font-mono text-zinc-500 ${itemRunning ? 'live-step-dur text-sky-400' : ''}">${escapeHtml(item.durationText)}</span>`
        : '';

      return `
        <details data-details-key="${itemKey}" ${isItemOpen ? 'open' : ''} class="group/actitem rounded-lg overflow-hidden text-[11px] font-mono transition">
          <summary class="px-2 py-1 cursor-pointer hover:bg-white/[0.04] flex items-center justify-between text-zinc-300 select-none list-none rounded-md">
            <div class="flex items-center min-w-0 pr-2 overflow-hidden">
              ${statusDotHtml}
              ${iconHtml}
              <span class="truncate font-mono text-[11px] text-zinc-200" title="${escapeHtml(tooltipText)}">${titleHtml}</span>
              ${diffBadgeHtml}
              ${diffButtonHtml}
            </div>
            <div class="flex items-center space-x-2 flex-shrink-0 ml-2">
              ${durBadgeHtml}
              <i data-lucide="chevron-right" class="w-3 h-3 text-zinc-500 transition-transform group-open/actitem:rotate-90"></i>
            </div>
          </summary>
          ${bodyHtml}
        </details>
      `;
    }).join('');

    activityHtml = `
      <details data-details-key="${activityKey}" ${isActivityOpen ? 'open' : ''} class="group/activity my-1.5 rounded-xl border border-white/5 bg-[#09090b] overflow-hidden select-none transition-all">
        <summary class="px-3 py-1.5 cursor-pointer hover:bg-white/[0.03] flex items-center justify-between text-[11px] font-mono text-zinc-400 hover:text-zinc-200 transition">
          <div class="flex items-center space-x-2 min-w-0 pr-2">
            ${isRunning 
              ? `<span class="relative flex h-2 w-2 flex-shrink-0 mr-1"><span class="animate-ping absolute inline-flex h-full w-full rounded-full bg-sky-400 opacity-75"></span><span class="relative inline-flex rounded-full h-2 w-2 bg-sky-400 shadow-[0_0_8px_rgba(56,189,248,0.8)]"></span></span><span class="live-working-title font-medium text-sky-300 whitespace-nowrap">Working${durText ? ' (' + durText + ')' : '...'}</span>` 
              : `<span class="w-2 h-2 rounded-full bg-emerald-400 flex-shrink-0 mr-1 shadow-[0_0_6px_rgba(52,211,153,0.4)]"></span><span class="font-medium text-zinc-300 whitespace-nowrap">${durText ? 'Worked for ' + durText : 'Agent Activity'}</span>`
            }
            ${subtitleText ? `<span class="text-zinc-600">•</span><span class="activity-subtitle truncate text-zinc-400 text-[10.5px]">${escapeHtml(subtitleText)}</span>` : ''}
          </div>
          <div class="flex items-center space-x-1.5 text-zinc-500 group-hover/activity:text-zinc-300 text-[10.5px] flex-shrink-0 ml-2">
            <span class="group-open/activity:hidden">Show details</span>
            <span class="hidden group-open/activity:inline">Hide details</span>
            <i data-lucide="chevron-down" class="w-3.5 h-3.5 transition-transform group-open/activity:rotate-180"></i>
          </div>
        </summary>
        <div class="p-1.5 border-t border-white/5 space-y-0.5 bg-black/40">
          ${unifiedTimelineHtml}
        </div>
      </details>
    `;
  }

  // 1b. Inline Sandboxed UI Widgets (render_ui_widget tool calls)
  let widgetsHtml = '';
  const rawWidgetCalls = (Array.isArray(turn.toolCalls) ? turn.toolCalls : []).filter(tc => tc && tc.name === 'render_ui_widget' && tc.arguments && tc.arguments.html);
  const widgetCalls = rawWidgetCalls.filter((tc, idx) => {
    const hStr = String((tc.arguments && tc.arguments.html) || '').trim();
    // Skip aborted <head>-only partial fragments when a fuller widget call exists
    if (/<head[\s>]/i.test(hStr) && !/<\/head>|<body[\s>]/i.test(hStr) && rawWidgetCalls.length > 1 && idx < rawWidgetCalls.length - 1) {
      return false;
    }
    return hStr.length > 0;
  });
  if (widgetCalls.length > 0) {
    widgetsHtml = widgetCalls.map((tc, wIdx) => {
      const args = tc.arguments || {};
      const wId = (tc.id || `tw_${turnIdx}_${wIdx}`).replace(/[^a-zA-Z0-9_-]/g, '');
      return buildWidgetCardHtml(args.title || 'Interactive UI', String(args.html || ''), args.height || 320, wId);
    }).join('');
  }

  // 2. Assistant Markdown Text
  let textHtml = '';
  if (turn.text) {
    textHtml = `<div class="pl-2 pt-1 text-slate-200 leading-relaxed text-[13px] markdown-body">${renderMarkdownText(turn.text)}</div>`;
  }

  return `
    <div class="flex items-center justify-between text-xs border-b border-unjessBorder/50 pb-2">
      <div class="flex items-center space-x-2">
        <div class="w-5 h-5 rounded-full bg-zinc-900 border border-zinc-700 flex items-center justify-center text-zinc-300">
          <i data-lucide="bot" class="w-3 h-3"></i>
        </div>
        <span class="font-semibold text-white">Unjess Agent</span>
        ${turn.model ? `<span class="text-[10px] font-mono bg-slate-800 text-slate-300 px-1.5 py-0.2 rounded">${escapeHtml(turn.model)}</span>` : ''}
        ${(turn.reasoning_effort && modelSupportsEffort(turn.model)) ? `<span class="text-[9px] font-mono bg-sky-950/70 text-sky-300 border border-sky-500/30 px-1.5 py-0.2 rounded uppercase" title="Reasoning Effort: ${escapeHtml(turn.reasoning_effort)}">Effort: ${escapeHtml(turn.reasoning_effort === 'medium' ? 'med' : turn.reasoning_effort)}</span>` : ''}
        ${turn.caveman_mode ? `<span class="text-[10px] font-mono bg-zinc-900 text-zinc-200 border border-zinc-600/80 px-1.5 py-0.2 rounded" title="Caveman Mode active on this turn">Caveman</span>` : ''}
        ${turn.ponytail_mode ? `<span class="text-[10px] font-mono bg-zinc-900 text-zinc-200 border border-zinc-600/80 px-1.5 py-0.2 rounded" title="Ponytail Lazy Senior Dev Mode active on this turn">Ponytail</span>` : ''}
      </div>
      <div class="flex items-center space-x-2">
        <button type="button"
          onclick="undoAgentTurn('${escapeHtml(turn.id || '')}', ${turnIdx})"
          title="Undo everything the agent did from this message onward (reverts file changes & rewinds chat)"
          class="inline-flex items-center space-x-1 px-2 py-0.5 rounded-md bg-zinc-900 hover:bg-zinc-800 text-zinc-400 hover:text-white border border-zinc-700/80 hover:border-zinc-500 transition text-[10px] font-mono">
          <i data-lucide="rotate-ccw" class="w-3 h-3"></i>
          <span>Undo</span>
        </button>
        <span class="turn-timestamp-label text-slate-500 font-mono text-[11px]">${escapeHtml(turn.timestamp || 'just now')}</span>
      </div>
    </div>
    ${activityHtml}
    <div class="turn-widgets-wrapper">${widgetsHtml}</div>
    <div class="turn-markdown-wrapper">${textHtml}</div>
  `;
}

const _innerScrollStateMap = new Map();

function captureInnerScrollStates(root) {
  if (!root) return;
  root.querySelectorAll('[data-scroll-key]').forEach(el => {
    const key = el.getAttribute('data-scroll-key');
    if (!key) return;
    const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
    if (maxScroll <= 0) return;
    const prev = _innerScrollStateMap.get(key);
    const isAtBottom = (maxScroll - el.scrollTop) <= 36;
    _innerScrollStateMap.set(key, {
      scrollTop: el.scrollTop,
      scrollLeft: el.scrollLeft,
      stickToBottom: prev ? prev.stickToBottom : isAtBottom,
      userTouched: prev ? prev.userTouched : false,
    });
  });
}

function restoreInnerScrollStates(root) {
  if (!root) return;
  root.querySelectorAll('[data-scroll-key]').forEach(el => {
    const key = el.getAttribute('data-scroll-key');
    if (!key) return;
    const autoBottom = el.getAttribute('data-autoscroll-bottom') === 'true';

    if (!el._scrollBound) {
      el._scrollBound = true;
      el.addEventListener('scroll', () => {
        if (el._programmaticScroll) return;
        const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
        const isAtBottom = maxScroll <= 0 || (maxScroll - el.scrollTop) <= 36;
        _innerScrollStateMap.set(key, {
          scrollTop: el.scrollTop,
          scrollLeft: el.scrollLeft,
          stickToBottom: isAtBottom,
          userTouched: true,
        });
      }, { passive: true });
    }

    const saved = _innerScrollStateMap.get(key);
    el._programmaticScroll = true;
    if (!saved) {
      if (autoBottom) {
        el.scrollTop = el.scrollHeight;
        _innerScrollStateMap.set(key, {
          scrollTop: el.scrollTop,
          scrollLeft: 0,
          stickToBottom: true,
          userTouched: false,
        });
      }
    } else {
      if (autoBottom && saved.stickToBottom) {
        el.scrollTop = el.scrollHeight;
        el.scrollLeft = saved.scrollLeft || 0;
        saved.scrollTop = el.scrollTop;
      } else {
        el.scrollTop = saved.scrollTop;
        el.scrollLeft = saved.scrollLeft || 0;
      }
    }
    requestAnimationFrame(() => { el._programmaticScroll = false; });
  });
}

function bindAgentCardEvents(agentCard) {
  if (!agentCard) return;
  agentCard.querySelectorAll('.file-item-clickable').forEach(el => {
    el.addEventListener('click', () => {
      const path = el.getAttribute('data-filepath');
      if (typeof openFileInSidebar === 'function') {
        openFileInSidebar(path);
      } else {
        openFileViewer(path);
      }
    });
  });

  const planningToggle = agentCard.querySelector('.planning-toggle');
  const planningBody = agentCard.querySelector('.planning-steps-body');
  if (planningToggle && planningBody) {
    planningToggle.addEventListener('click', () => {
      const currentlyHidden = planningBody.style.display === 'none';
      planningBody.style.display = currentlyHidden ? 'block' : 'none';
      const chevron = planningToggle.querySelector('[data-lucide="chevron-down"]');
      if (chevron) {
        chevron.classList.toggle('-rotate-90', !currentlyHidden);
      }
    });
  }
  restoreInnerScrollStates(agentCard);
}

const _showAllHistoryMap = new Set();
function showAllConversationHistory(convId) {
  if (convId) {
    _showAllHistoryMap.add(convId);
    lastRenderedTurnsFingerprint = '';
    renderMessages(false);
  }
}
window.showAllConversationHistory = showAllConversationHistory;

let _chatStickToBottom = true;
let _chatScrollProgrammatic = false;
let _chatScrollToken = 0;

function ensureMessagesScrollListener(container) {
  if (!container || container._chatScrollBound) return;
  container._chatScrollBound = true;
  container.addEventListener('scroll', () => {
    if (_chatScrollProgrammatic) return;
    const distFromBottom = container.scrollHeight - container.scrollTop - container.clientHeight;
    _chatStickToBottom = distFromBottom <= 120;
  }, { passive: true });
  container.addEventListener('wheel', (e) => {
    if (e.deltaY < 0) {
      _chatStickToBottom = false;
      _chatScrollProgrammatic = false;
    }
  }, { passive: true });
  container.addEventListener('touchstart', () => {
    _chatScrollProgrammatic = false;
  }, { passive: true });
}

function scrollMessagesToBottom(container) {
  if (!container) return;
  const token = ++_chatScrollToken;
  _chatStickToBottom = true;
  _chatScrollProgrammatic = true;
  container.scrollTop = container.scrollHeight;
  requestAnimationFrame(() => {
    if (token !== _chatScrollToken) return;
    if (_chatStickToBottom) {
      container.scrollTop = container.scrollHeight;
    }
    requestAnimationFrame(() => {
      if (token !== _chatScrollToken) return;
      if (_chatStickToBottom) {
        container.scrollTop = container.scrollHeight;
      }
      _chatScrollProgrammatic = false;
    });
  });
}

function restoreMessagesScrollTop(container, targetScrollTop) {
  if (!container) return;
  const token = ++_chatScrollToken;
  _chatScrollProgrammatic = true;
  const maxTop = Math.max(0, container.scrollHeight - container.clientHeight);
  container.scrollTop = Math.min(Math.max(0, targetScrollTop), maxTop);
  requestAnimationFrame(() => {
    if (token !== _chatScrollToken) return;
    const maxTop2 = Math.max(0, container.scrollHeight - container.clientHeight);
    container.scrollTop = Math.min(Math.max(0, targetScrollTop), maxTop2);
    _chatScrollProgrammatic = false;
  });
}

function renderMessages(forceScroll = false) {
  const container = document.getElementById('messages-container');
  if (!container) return;
  ensureMessagesScrollListener(container);

  const conv = getActiveConversation();
  if (conv) ensurePendingTurnAttached(conv);
  const currentConvId = conv ? conv.id : '';
  const turns = conv ? (conv.turns || []) : [];

  const ctxCountEl = document.getElementById('inspector-context-count');
  if (ctxCountEl) ctxCountEl.textContent = `${turns.length} turns`;
  if (typeof updateComposerContextIndicator === 'function') {
    updateComposerContextIndicator(conv);
  }

  // Change detection: avoid wiping innerHTML during live polling if nothing changed
  const currentFingerprint = computeTurnsFingerprint(turns);
  if (!forceScroll && currentConvId === lastRenderedConvId && currentFingerprint === lastRenderedTurnsFingerprint) {
    return;
  }

  // Smart scroll detection: preserve explicit stickiness or user-scrolled offset
  const prevScrollTop = container.scrollTop;
  const threshold = 120;
  const isNearBottom = (container.scrollHeight - container.scrollTop - container.clientHeight) <= threshold;
  const shouldStick = Boolean(forceScroll || _chatStickToBottom || isNearBottom);

  captureInnerScrollStates(container);

  // Preserve open/closed states of <details> elements across re-renders
  const openDetailsKeys = new Set();
  const closedDetailsKeys = new Set();
  container.querySelectorAll('details').forEach(el => {
    const key = el.getAttribute('data-details-key');
    if (key) {
      if (el.open) {
        openDetailsKeys.add(key);
      } else {
        closedDetailsKeys.add(key);
      }
    }
  });

  // Preserve open state of planning steps toggles
  const openPlanningKeys = new Set();
  container.querySelectorAll('.planning-steps-body').forEach(el => {
    const key = el.getAttribute('data-planning-key');
    if (key && el.style.display === 'block') {
      openPlanningKeys.add(key);
    }
  });

  _chatScrollProgrammatic = true;
  container.innerHTML = '';
  lastRenderedTurnsFingerprint = currentFingerprint;
  lastRenderedConvId = currentConvId;

  if (turns.length === 0) {
    const emptyState = document.createElement('div');
    emptyState.className = 'my-8 bg-unjessCard/70 border border-unjessBorder rounded-2xl p-6 space-y-5';
    emptyState.innerHTML = `
      <div class="flex items-start justify-between">
        <div class="space-y-1">
          <div class="inline-flex items-center space-x-1.5 text-unjessEmerald text-xs font-mono">
            <i data-lucide="terminal-square" class="w-4 h-4"></i>
            <span>Unjess Coding Harness Ready</span>
          </div>
          <h2 class="text-base font-bold text-white">Connected to <span class="font-mono text-unjessCyan">${escapeHtml(state.activeWorkspaceName)}</span></h2>
          <p class="text-xs text-slate-400 font-mono truncate max-w-xl">${escapeHtml(state.activeWorkspace)}</p>
        </div>
        <span class="px-2.5 py-1 rounded-lg bg-slate-900 border border-unjessBorder font-mono text-[11px] text-slate-300">
          ${state.workspaceFiles.length} disk files indexed
        </span>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5 pt-2">
        <button onclick="runQuickPrompt('Analyze the repository structure and summarize the key modules and architecture.')" class="text-left p-3 rounded-xl bg-unjessBg/80 hover:bg-unjessCardHover border border-unjessBorder transition space-y-1 group">
          <div class="flex items-center space-x-1.5 text-xs font-semibold text-slate-200 group-hover:text-unjessEmerald">
            <i data-lucide="compass" class="w-3.5 h-3.5 text-unjessEmerald"></i>
            <span>Explore Architecture</span>
          </div>
          <p class="text-[11px] text-slate-500">Read directory tree & summarize core modules</p>
        </button>

        <button onclick="runQuickPrompt('Run git status and pytest to check the current workspace state and test health.')" class="text-left p-3 rounded-xl bg-unjessBg/80 hover:bg-unjessCardHover border border-unjessBorder transition space-y-1 group">
          <div class="flex items-center space-x-1.5 text-xs font-semibold text-slate-200 group-hover:text-unjessCyan">
            <i data-lucide="check-circle-2" class="w-3.5 h-3.5 text-unjessCyan"></i>
            <span>Verify Tests & Git Status</span>
          </div>
          <p class="text-[11px] text-slate-500">Execute test suite & inspect uncommitted changes</p>
        </button>

        <button onclick="switchNavTab('files')" class="text-left p-3 rounded-xl bg-unjessBg/80 hover:bg-unjessCardHover border border-unjessBorder transition space-y-1 group">
          <div class="flex items-center space-x-1.5 text-xs font-semibold text-slate-200 group-hover:text-zinc-100">
            <i data-lucide="folder-open" class="w-3.5 h-3.5 text-zinc-400"></i>
            <span>Browse & Edit Files</span>
          </div>
          <p class="text-[11px] text-slate-500">Open real workspace files in the integrated editor</p>
        </button>
      </div>
    `;
    container.appendChild(emptyState);
    lucide.createIcons({ root: container });
    if (shouldStick) {
      scrollMessagesToBottom(container);
    } else {
      restoreMessagesScrollTop(container, prevScrollTop);
    }
    return;
  }

  const VIRTUAL_WINDOW_LIMIT = 25;
  let startIndex = 0;
  if (turns.length > VIRTUAL_WINDOW_LIMIT && !_showAllHistoryMap.has(currentConvId)) {
    startIndex = turns.length - VIRTUAL_WINDOW_LIMIT;
    const banner = document.createElement('div');
    banner.className = 'flex justify-center my-3';
    banner.innerHTML = `
      <button type="button" onclick="showAllConversationHistory('${currentConvId}')" class="px-3 py-1.5 rounded-xl bg-white/5 hover:bg-white/10 border border-white/10 text-[11px] text-zinc-400 hover:text-white transition font-mono flex items-center space-x-1.5 shadow">
        <i data-lucide="chevrons-up" class="w-3.5 h-3.5"></i>
        <span>Load earlier messages (${startIndex} hidden)</span>
      </button>
    `;
    container.appendChild(banner);
  }

  const frag = document.createDocumentFragment();
  for (let turnIdx = startIndex; turnIdx < turns.length; turnIdx++) {
    const turn = turns[turnIdx];
    if (turn.role === 'user') {
      const userBubble = document.createElement('div');
      userBubble.className = 'group flex flex-col items-end';
      userBubble.setAttribute('data-turn-idx', String(turnIdx));
      userBubble.setAttribute('data-turn-role', 'user');

      let attachmentsHtml = '';
      if (turn.images && turn.images.length > 0) {
        attachmentsHtml += `
          <div class="flex flex-wrap gap-2 mb-2.5">
            ${turn.images.map(img => `
              <a href="${img.data_url || '#'}" target="_blank" class="block group relative rounded-xl overflow-hidden border border-white/10 hover:border-zinc-400 transition shadow-md bg-slate-950">
                <img src="${img.data_url}" alt="${escapeHtml(img.name)}" class="w-24 h-24 object-cover" />
                <div class="absolute inset-0 bg-black/50 opacity-0 group-hover:opacity-100 flex items-center justify-center text-white text-[10px] transition font-mono">
                  <i data-lucide="external-link" class="w-4 h-4"></i>
                </div>
              </a>
            `).join('')}
          </div>
        `;
      }
      if (turn.attachments && turn.attachments.length > 0) {
        attachmentsHtml += `
          <div class="flex flex-wrap gap-2 mb-2.5">
            ${turn.attachments.map(att => `
              <div class="flex items-center space-x-1.5 px-2.5 py-1.5 rounded-lg bg-slate-900/90 border border-white/10 text-[11px] font-mono text-slate-200 shadow">
                <i data-lucide="file-text" class="w-3.5 h-3.5 text-cyan-400"></i>
                <span class="max-w-[180px] truncate" title="${escapeHtml(att.name)}">${escapeHtml(att.name)}</span>
                <span class="text-slate-500 text-[10px]">(${formatBytes(att.size)})</span>
              </div>
            `).join('')}
          </div>
        `;
      }

      const userTimeLabel = turn.timestamp ? formatRelativeTime(turn.timestamp) : 'just now';
      const rawUserText = String(turn.text || '');
      const USER_PREVIEW_LIMIT = 4000;
      const USER_EXPAND_MAX = 60000;
      const isHugeUserMsg = rawUserText.length > USER_PREVIEW_LIMIT;
      const previewText = isHugeUserMsg ? rawUserText.slice(0, 1200) : rawUserText;
      const sizeLabel = rawUserText.length >= 1024
        ? `${(rawUserText.length / 1024).toFixed(1)} KB`
        : `${rawUserText.length} chars`;
      userBubble.innerHTML = `
        <div class="max-w-2xl w-full sm:w-auto bg-unjessCard border border-unjessBorder rounded-2xl p-4 text-slate-100 text-xs leading-relaxed shadow-lg overflow-hidden">
          ${attachmentsHtml}
          <div class="user-msg-body whitespace-pre-wrap break-words select-text" style="overflow-wrap:anywhere;">${escapeHtml(previewText)}${isHugeUserMsg ? '…' : ''}</div>
          ${isHugeUserMsg ? `<div class="mt-2 pt-2 border-t flex items-center justify-between gap-2 text-[11px]" style="border-color:var(--divider);color:var(--fg-secondary);">
            <span class="font-mono">Large message (${escapeHtml(sizeLabel)})</span>
            <button type="button" class="btn-toggle-huge-user-msg px-2 py-0.5 text-[11px] font-mono cursor-pointer">Show more</button>
          </div>` : ''}
        </div>
        <div class="user-msg-actions flex items-center space-x-1.5 mt-1.5 pr-1 opacity-0 group-hover:opacity-100 focus-within:opacity-100 transition-opacity duration-150 select-none">
          <span class="text-[11px] mr-0.5" style="color:var(--fg-muted);">${escapeHtml(userTimeLabel)}</span>
          <button type="button" class="user-msg-action-btn btn-copy-user-msg" title="Copy message">
            <i data-lucide="copy" class="w-3.5 h-3.5"></i>
          </button>
          <button type="button" class="user-msg-action-btn btn-undo-user-msg" title="Undo / revert to this message">
            <i data-lucide="rotate-ccw" class="w-3.5 h-3.5"></i>
          </button>
        </div>
      `;
      if (isHugeUserMsg) {
        const toggleHugeBtn = userBubble.querySelector('.btn-toggle-huge-user-msg');
        const bodyEl = userBubble.querySelector('.user-msg-body');
        if (toggleHugeBtn && bodyEl) {
          let expanded = false;
          toggleHugeBtn.addEventListener('click', () => {
            expanded = !expanded;
            if (expanded) {
              const clipped = rawUserText.length > USER_EXPAND_MAX
                ? rawUserText.slice(0, USER_EXPAND_MAX) + `\n\n… (truncated display at 60 KB — use Copy for full ${sizeLabel})`
                : rawUserText;
              bodyEl.textContent = clipped;
              bodyEl.style.maxHeight = '24rem';
              bodyEl.style.overflowY = 'auto';
              toggleHugeBtn.textContent = 'Show less';
            } else {
              bodyEl.textContent = previewText + '…';
              bodyEl.style.maxHeight = '';
              bodyEl.style.overflowY = '';
              toggleHugeBtn.textContent = 'Show more';
            }
          });
        }
      }
      const copyBtn = userBubble.querySelector('.btn-copy-user-msg');
      if (copyBtn) {
        copyBtn.addEventListener('click', () => {
          if (typeof copyTextToClipboard === 'function') {
            copyTextToClipboard(turn.text || '');
          } else if (navigator.clipboard) {
            navigator.clipboard.writeText(turn.text || '');
          }
          if (typeof showToast === 'function') showToast('Copied message', 'info');
        });
      }
      const undoBtn = userBubble.querySelector('.btn-undo-user-msg');
      if (undoBtn) {
        undoBtn.addEventListener('click', () => {
          const targetIdx = (turns[turnIdx + 1] && turns[turnIdx + 1].role !== 'user') ? (turnIdx + 1) : turnIdx;
          const targetId = (turns[targetIdx] && turns[targetIdx].id) || turn.id || '';
          if (typeof undoAgentTurn === 'function') undoAgentTurn(targetId, targetIdx);
        });
      }
      frag.appendChild(userBubble);
    } else {
      const agentCard = document.createElement('div');
      agentCard.className = 'space-y-3 bg-unjessCard/30 border border-unjessBorder/60 rounded-2xl p-4';
      agentCard.setAttribute('data-turn-idx', String(turnIdx));
      agentCard.setAttribute('data-turn-role', 'agent');
      agentCard.innerHTML = buildAgentTurnInnerHtml(turn, turnIdx, openDetailsKeys, closedDetailsKeys, openPlanningKeys);
      bindAgentCardEvents(agentCard);
      frag.appendChild(agentCard);
    }
  }
  container.appendChild(frag);

  updateRunningSubagentsBar();
  lucide.createIcons({ root: container });
  // Defer syntax highlighting & Mermaid rendering to the next animation frame so chat switching paints instantly
  const renderedForConv = currentConvId;
  requestAnimationFrame(() => {
    if (state.activeConvId === renderedForConv) {
      hydrateRichContent(container);
    }
  });
  if (shouldStick) {
    scrollMessagesToBottom(container);
  } else {
    restoreMessagesScrollTop(container, prevScrollTop);
  }
  if (state.rightInspectorOpen && typeof renderRightInspector === 'function') {
    renderRightInspector();
  }
}

function updateLiveTurnDOM(pendingTurn) {
  if (!pendingTurn) return;
  const container = document.getElementById('messages-container');
  if (!container) return;
  ensureMessagesScrollListener(container);

  const conv = getActiveConversation();
  if (!conv || !conv.turns) return;
  if (pendingTurn._convId && conv.id !== pendingTurn._convId) {
    // User is currently viewing a different conversation while this turn runs in the background
    return;
  }
  ensurePendingTurnAttached(conv);
  const turnIdx = conv.turns.indexOf(pendingTurn);
  if (turnIdx === -1) {
    renderMessages();
    return;
  }

  let liveCard = container.querySelector(`[data-turn-idx="${turnIdx}"][data-turn-role="agent"]`);
  if (!liveCard) {
    renderMessages(true);
    return;
  }

  const toolsLen = (pendingTurn.toolCalls || []).length;
  const planLen = (pendingTurn.planningSteps || []).length;
  const diffsLen = (pendingTurn.diffs || []).length;
  const filesLen = (pendingTurn.filesCreated || []).length;
  const subLen = (pendingTurn.subagents || []).length;
  const textLen = (pendingTurn.text || '').length;
  const thinkLen = (pendingTurn.thinking || '').length;

  const lastTcObj = toolsLen > 0 ? pendingTurn.toolCalls[toolsLen - 1] : null;
  const lastTcStatus = lastTcObj ? `${lastTcObj.status || ''}:${lastTcObj.name || ''}` : '';
  const lastStep = planLen > 0 ? pendingTurn.planningSteps[planLen - 1] : null;
  // Do NOT include streaming step.text in structSig — otherwise every thinking/tool-stream chunk defeats the fast path and wipes liveCard.innerHTML!
  const lastStepStatus = lastStep
    ? `${lastStep.status || ''}:${lastStep.type || ''}:${lastStep.tool || ''}`
    : '';
  const lastStepText = lastStep ? String(lastStep.text || '') : '';
  const subStatus = subLen > 0 ? pendingTurn.subagents.map(s => `${s.id}:${s.status}`).join(';') : '';
  const textTail = (pendingTurn.text || '').slice(-16);
  const thinkTail = (pendingTurn.thinking || '').slice(-16);

  const structSig = `${planLen}:${lastStepStatus}|${toolsLen}:${lastTcStatus}|${diffsLen}|${filesLen}|${subLen}:${subStatus}|hasThink:${thinkLen > 0}`;
  const currentContentSig = `${structSig}|${lastStepText.slice(0, 48)}|${textLen}:${textTail}|${thinkLen}:${thinkTail}`;

  const turnElapsedBadge = (typeof pendingTurn.elapsed_s === 'number' && pendingTurn.elapsed_s > 0)
    ? ` • ${pendingTurn.elapsed_s < 60 ? pendingTurn.elapsed_s.toFixed(1) + 's' : Math.floor(pendingTurn.elapsed_s / 60) + 'm ' + Math.round(pendingTurn.elapsed_s % 60) + 's'}`
    : '';

  const tsEl = liveCard.querySelector('.turn-timestamp-label');
  if (tsEl) {
    tsEl.textContent = pendingTurn.timestamp || 'just now';
  }
  const elapsedBadgeEl = liveCard.querySelector('.turn-elapsed-badge');
  if (elapsedBadgeEl) {
    elapsedBadgeEl.textContent = turnElapsedBadge;
  }
  if (typeof pendingTurn.elapsed_s === 'number') {
    const durText = pendingTurn.elapsed_s < 60
      ? (pendingTurn.elapsed_s < 10 ? pendingTurn.elapsed_s.toFixed(1) + 's' : Math.round(pendingTurn.elapsed_s) + 's')
      : `${Math.floor(pendingTurn.elapsed_s / 60)}m ${Math.round(pendingTurn.elapsed_s % 60)}s`;
    const liveDurs = liveCard.querySelectorAll('.live-step-dur');
    liveDurs.forEach(el => { el.textContent = durText; });
    const liveWorkTitle = liveCard.querySelector('.live-working-title');
    if (liveWorkTitle) {
      liveWorkTitle.textContent = `Working (${durText})...`;
    }
    const liveThinkTitle = liveCard.querySelector('.live-thinking-title');
    if (liveThinkTitle) {
      const runThinkStep = (pendingTurn.planningSteps || []).slice().reverse().find(s => s && s.type === 'thinking' && s.status === 'running');
      const tDur = (runThinkStep && typeof runThinkStep.duration_s === 'number' && runThinkStep.duration_s > 0)
        ? (runThinkStep.duration_s < 10 ? runThinkStep.duration_s.toFixed(1) + 's' : Math.round(runThinkStep.duration_s) + 's')
        : durText;
      liveThinkTitle.textContent = `Thinking... (${tDur})`;
    }
  }

  if (liveCard._lastContentSig === currentContentSig) {
    return;
  }

  const prevScrollTop = container.scrollTop;
  const threshold = 120;
  const isNearBottom = (container.scrollHeight - container.scrollTop - container.clientHeight) <= threshold;
  const shouldStick = Boolean(_chatStickToBottom || isNearBottom);

  // Fast path: if only thinking, step label, or text tokens streamed in (structure unchanged), update in-place without rebuilding DOM!
  if (liveCard._lastStructSig === structSig) {
    const latestThinkStep = (pendingTurn.planningSteps || []).slice().reverse().find(s => s && s.type === 'thinking' && s.status === 'running');
    const liveThinkText = String(pendingTurn.thinking || (latestThinkStep && latestThinkStep.detail) || '').trim();
    if (liveThinkText && (liveCard._lastThinkLen !== liveThinkText.length || liveCard._lastThinkTail !== liveThinkText.slice(-16))) {
      const thinkPre = liveCard.querySelector('.thinking-stream-pre');
      if (thinkPre) {
        const key = thinkPre.getAttribute('data-scroll-key') || `think_scroll_${turnIdx}`;
        const saved = _innerScrollStateMap.get(key);
        const shouldStickBottom = !saved || saved.stickToBottom !== false;
        thinkPre.textContent = liveThinkText;
        if (shouldStickBottom) {
          thinkPre._programmaticScroll = true;
          thinkPre.scrollTop = thinkPre.scrollHeight;
          _innerScrollStateMap.set(key, {
            scrollTop: thinkPre.scrollTop,
            scrollLeft: thinkPre.scrollLeft || 0,
            stickToBottom: true,
            userTouched: saved ? saved.userTouched : false,
          });
          requestAnimationFrame(() => { thinkPre._programmaticScroll = false; });
        }
      }
      liveCard._lastThinkLen = liveThinkText.length;
      liveCard._lastThinkTail = liveThinkText.slice(-16);
    }
    // Only re-parse Markdown when pendingTurn.text actually changed, and defer Highlight.js/Mermaid until turn completion!
    if (liveCard._lastTextLen !== textLen || liveCard._lastTextTail !== textTail) {
      const mdWrapper = liveCard.querySelector('.turn-markdown-wrapper');
      if (mdWrapper) {
        mdWrapper.innerHTML = pendingTurn.text
          ? `<div class="pl-2 pt-1 text-slate-200 leading-relaxed text-[13px] markdown-body">${renderMarkdownText(pendingTurn.text)}</div>`
          : '';
      }
      liveCard._lastTextLen = textLen;
      liveCard._lastTextTail = textTail;
    }
    liveCard._lastContentSig = currentContentSig;
    if (shouldStick) {
      container.scrollTop = container.scrollHeight;
    }
    return;
  }

  captureInnerScrollStates(liveCard);

  const openDetailsKeys = new Set();
  const closedDetailsKeys = new Set();
  liveCard.querySelectorAll('details').forEach(el => {
    const key = el.getAttribute('data-details-key');
    if (key) {
      if (el.open) {
        openDetailsKeys.add(key);
      } else {
        closedDetailsKeys.add(key);
      }
    }
  });

  const openPlanningKeys = new Set();
  liveCard.querySelectorAll('.planning-steps-body').forEach(el => {
    const key = el.getAttribute('data-planning-key');
    if (key && el.style.display === 'block') {
      openPlanningKeys.add(key);
    }
  });

  _chatScrollProgrammatic = true;
  liveCard.innerHTML = buildAgentTurnInnerHtml(pendingTurn, turnIdx, openDetailsKeys, closedDetailsKeys, openPlanningKeys);
  bindAgentCardEvents(liveCard);
  liveCard._lastStructSig = structSig;
  liveCard._lastContentSig = currentContentSig;
  liveCard._lastTextLen = textLen;
  liveCard._lastTextTail = textTail;
  liveCard._lastThinkLen = thinkLen;
  liveCard._lastThinkTail = thinkTail;

  updateRunningSubagentsBar();

  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons({ root: liveCard });
  }
  // Do NOT run heavy Highlight.js / Mermaid / iframe hydration mid-stream — it runs once cleanly when the turn finishes!

  if (shouldStick) {
    container.scrollTop = container.scrollHeight;
    _chatScrollProgrammatic = false;
  } else {
    restoreMessagesScrollTop(container, prevScrollTop);
  }

  if (state.rightInspectorOpen && typeof renderRightInspector === 'function') {
    renderRightInspector();
  }
}

function renderLiveTurn(pendingTurn) {
  return updateLiveTurnDOM(pendingTurn);
}
window.renderLiveTurn = renderLiveTurn;

async function undoAgentTurn(turnId, turnIdx) {
  const activeConv = getActiveConversation();
  const convId = state.activeConvId || (activeConv ? activeConv.id : '');
  if (!convId) {
    showToast('No active conversation to undo', 'error');
    return;
  }

  if (!(await ceramicConfirm('Undo this agent turn? This will revert file changes created by the agent from this message onward and rewind the chat history.', { title: 'Undo Agent Turn', confirmText: 'Undo Turn', danger: true }))) {
    return;
  }

  showToast('Undoing agent turn & reverting file changes...', 'info');

  try {
    const resp = await fetch(`${API_BASE}/api/harness/undo`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        conv_id: convId,
        turn_id: turnId || '',
        turn_index: typeof turnIdx === 'number' ? turnIdx : 0
      })
    });

    if (!resp.ok) {
      const errData = await resp.json().catch(() => ({}));
      showToast(`Undo failed: ${errData.error || ('HTTP ' + resp.status)}`, 'error');
      return;
    }

    const data = await resp.json();
    if (data.status === 'ok') {
      // Update conversation in state
      if (data.conversation) {
        const idx = state.conversations.findIndex(c => c.id === convId);
        if (idx !== -1) {
          state.conversations[idx] = data.conversation;
        } else {
          state.conversations.unshift(data.conversation);
        }
      }

      // Update workspace files & git
      if (Array.isArray(data.workspace_files)) {
        state.workspaceFiles = data.workspace_files;
      } else if (data.workspace_files && Array.isArray(data.workspace_files.files)) {
        state.workspaceFiles = data.workspace_files.files;
        if (data.workspace_files.html_files) state.htmlFiles = data.workspace_files.html_files;
      }

      if (data.git_info && typeof updateGitBadge === 'function') {
        updateGitBadge(data.git_info);
      }

      const countBadge = document.getElementById('nav-files-count');
      if (countBadge) countBadge.textContent = String((state.workspaceFiles || []).length);

      // Re-render UI
      renderConversations();
      renderMessages(true);
      if (typeof refreshWorkspaceFiles === 'function') {
        await refreshWorkspaceFiles();
      }
      if (typeof renderRightInspector === 'function') {
        renderRightInspector();
      }

      const restoredCount = Array.isArray(data.restored_files) ? data.restored_files.length : 0;
      const deletedCount = Array.isArray(data.deleted_files) ? data.deleted_files.length : 0;
      showToast(`Undid agent turn • ${restoredCount} file(s) restored, ${deletedCount} created file(s) removed`, 'success');
    } else {
      showToast(`Undo error: ${data.error || 'Server rejected undo request'}`, 'error');
    }
  } catch (err) {
    console.error('Failed to undo agent turn:', err);
    showToast(`Undo request failed: ${err.message}`, 'error');
  }
}

async function revertDiffHunk(turnIdx, filePath, hunkIdx) {
  const activeConv = getActiveConversation();
  const convId = state.activeConversationId || state.activeConvId || (activeConv ? activeConv.id : '');
  const rawDiff = (window._turnDiffStore && window._turnDiffStore[`${turnIdx}::${filePath}`]) || '';

  showToast(`Reverting hunk #${hunkIdx + 1} in ${filePath}...`, 'info');

  try {
    const resp = await fetch(`${API_BASE}/api/harness/diff/revert-hunk`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        conv_id: convId,
        turn_index: typeof turnIdx === 'number' ? turnIdx : 0,
        path: filePath,
        hunk_index: typeof hunkIdx === 'number' ? hunkIdx : 0,
        diff: rawDiff
      })
    });

    if (!resp.ok) {
      const errData = await resp.json().catch(() => ({}));
      showToast(`Revert hunk failed: ${errData.error || ('HTTP ' + resp.status)}`, 'error');
      return;
    }

    const data = await resp.json();
    if (data.status === 'ok') {
      // Update turn in current conversation
      if (activeConv && Array.isArray(activeConv.turns) && activeConv.turns[turnIdx]) {
        const turn = activeConv.turns[turnIdx];
        if (Array.isArray(turn.diffs)) {
          const diffItem = turn.diffs.find(d => d.path === filePath);
          if (diffItem) {
            if (data.updated_diff && data.updated_diff.trim()) {
              diffItem.diff = data.updated_diff;
              if (window._turnDiffStore) {
                window._turnDiffStore[`${turnIdx}::${filePath}`] = data.updated_diff;
              }
            } else {
              turn.diffs = turn.diffs.filter(d => d.path !== filePath);
              if (window._turnDiffStore) {
                delete window._turnDiffStore[`${turnIdx}::${filePath}`];
              }
            }
          }
        }
      }

      // Update workspace files & git
      if (Array.isArray(data.workspace_files)) {
        state.workspaceFiles = data.workspace_files;
      } else if (data.workspace_files && Array.isArray(data.workspace_files.files)) {
        state.workspaceFiles = data.workspace_files.files;
        if (data.workspace_files.html_files) state.htmlFiles = data.workspace_files.html_files;
      }

      if (data.git_info && typeof updateGitBadge === 'function') {
        updateGitBadge(data.git_info);
      }

      const countBadge = document.getElementById('nav-files-count');
      if (countBadge) countBadge.textContent = String((state.workspaceFiles || []).length);

      // Re-render UI
      renderMessages(false);
      if (typeof renderRightInspector === 'function') {
        renderRightInspector();
      }

      showToast(`Reverted hunk #${hunkIdx + 1} in ${filePath}`, 'success');
    } else {
      showToast(`Revert hunk failed: ${data.error || 'Server rejected revert'}`, 'error');
    }
  } catch (err) {
    console.error('Failed to revert diff hunk:', err);
    showToast(`Revert hunk error: ${err.message}`, 'error');
  }
}
window.revertDiffHunk = revertDiffHunk;

async function compactActiveConversation() {
  const activeConv = getActiveConversation();
  const convId = state.activeConversationId || state.activeConvId || (activeConv ? activeConv.id : '');
  if (!convId) {
    showToast('No active conversation to compact', 'info');
    return;
  }

  showToast('Compacting conversation context...', 'info');

  try {
    const resp = await fetch(`${API_BASE}/api/harness/compact`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        conv_id: convId
      })
    });

    if (!resp.ok) {
      const errData = await resp.json().catch(() => ({}));
      showToast(`Compact failed: ${errData.error || ('HTTP ' + resp.status)}`, 'error');
      return;
    }

    const data = await resp.json();
    if (data.status === 'ok') {
      if (data.conversation) {
        const idx = state.conversations.findIndex(c => c.id === convId);
        if (idx !== -1) {
          state.conversations[idx] = data.conversation;
        } else {
          state.conversations.unshift(data.conversation);
        }
      }

      renderConversations();
      renderMessages(true);
      if (typeof renderRightInspector === 'function') {
        renderRightInspector();
      }
      if (typeof updateComposerContextIndicator === 'function') {
        updateComposerContextIndicator(getActiveConversation());
      }

      showToast('Conversation context compacted', 'success');
    } else {
      showToast(`Compact failed: ${data.error || 'Server error'}`, 'error');
    }
  } catch (err) {
    console.error('Failed to compact conversation:', err);
    showToast(`Compact error: ${err.message}`, 'error');
  }
}
window.compactActiveConversation = compactActiveConversation;

const _dismissedContextWarnByConv = new Set();

let _contextTelemetryInFlight = false;

function _fallbackAutoCompactAndCliff(activeModLower, modelLimit) {
  let autoBudget = Math.min(250000, Math.max(16000, Math.round(modelLimit * 0.65)));
  let cliffTokens = 0;

  if (activeModLower.includes('gpt-6') || activeModLower.includes('astra')) {
    autoBudget = Math.min(220000, modelLimit);
    cliffTokens = 272000;
  } else if (activeModLower.includes('deepseek-v4') || activeModLower.includes('deepseek-flash') || activeModLower.includes('dsflash')) {
    autoBudget = Math.min(280000, modelLimit);
  } else if (activeModLower.includes('claude-opus-5-6') || activeModLower.includes('claude-opus-5.6') || activeModLower.includes('claude-sonnet-5-6') || activeModLower.includes('claude-sonnet-5.6') || activeModLower.includes('claude-fable-5-2') || activeModLower.includes('claude-haiku-5-5') || activeModLower.includes('claude-opus-5-5') || activeModLower.includes('claude-opus-5.5') || activeModLower.includes('claude-sonnet-5-5') || activeModLower.includes('claude-sonnet-5.5')) {
    autoBudget = Math.min(360000, modelLimit);
  } else if (activeModLower.includes('gemini-4')) {
    autoBudget = Math.min(350000, modelLimit);
  }
  return { autoBudget, cliffTokens };
}

function computeComposerContextStats(conv) {
  const activeMod = state.selectedModel || '';
  const activeModLower = activeMod.toLowerCase();
  const ctxOverride = Number(state.settings?.context_window_override || 0);
  const modelMeta = Array.isArray(state.models) ? state.models.find(m => m && m.id === activeMod) : null;

  let modelLimit = 32768; // matches backend GetModelContextLimit() default for local/Ollama models
  if (ctxOverride > 0) {
    modelLimit = ctxOverride;
  } else if (modelMeta && Number(modelMeta.context_window) > 0) {
    modelLimit = Number(modelMeta.context_window);
  } else if (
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
    modelLimit = 1000000;
  } else if (activeModLower.includes('grok-4.7') || activeModLower.includes('grok-4.5')) {
    modelLimit = 500000;
  } else if (activeModLower.includes('deepseek-r1') || activeModLower.includes('qwen3') || activeModLower.includes('kimi') || activeModLower.includes('glm-5') || activeModLower.includes('grok-4') || activeModLower.endsWith(':cloud')) {
    modelLimit = 262144;
  } else if (activeModLower.includes('claude') || activeModLower.includes('gpt-5') || activeModLower.includes('o3') || activeModLower.includes('o4')) {
    modelLimit = 200000;
  } else if (activeModLower.includes('qwen')) {
    modelLimit = 131072;
  }

  const fb = _fallbackAutoCompactAndCliff(activeModLower, modelLimit);
  let autoBudget = (typeof getEffectiveAutoCompactBudget === 'function')
    ? getEffectiveAutoCompactBudget(activeMod)
    : ((modelMeta && Number(modelMeta.auto_compact_tokens) > 0) ? Number(modelMeta.auto_compact_tokens) : fb.autoBudget);
  let cliffTokens = (modelMeta && Number(modelMeta.cliff_tokens || modelMeta.pricing_cliff_tokens || 0) > 0)
    ? Number(modelMeta.cliff_tokens || modelMeta.pricing_cliff_tokens)
    : fb.cliffTokens;

  let tokens = 4780; // fallback base system prompt + tool schemas + memory
  const cached = state.contextTelemetry;
  const hasMatchingCached = cached && conv && cached.convId === conv.id && (!cached.model || cached.model === activeMod);
  const liveTok = Number(state.liveContextTokens || 0);
  const useLiveTokens = typeof isAgentRunning !== 'undefined' && isAgentRunning && liveTok > 0 && (!state.liveContextConvId || (conv && conv.id === state.liveContextConvId));

  if (useLiveTokens) {
    tokens = liveTok;
    if (Number(state.liveAutoCompactBudget || 0) > 0) autoBudget = Number(state.liveAutoCompactBudget);
    else if (hasMatchingCached && Number(cached.autoBudget || 0) > 0) autoBudget = Number(cached.autoBudget);
    if (Number(state.liveCliffTokens || 0) > 0) cliffTokens = Number(state.liveCliffTokens);
    else if (hasMatchingCached && Number(cached.cliffTokens || 0) > 0) cliffTokens = Number(cached.cliffTokens);
  } else if (hasMatchingCached && Number(cached.tokens || 0) > 0) {
    tokens = Number(cached.tokens);
    if (Number(cached.modelLimit || 0) > 0) modelLimit = Number(cached.modelLimit);
    if (Number(cached.autoBudget || 0) > 0) autoBudget = Number(cached.autoBudget);
    if (Number(cached.cliffTokens || 0) > 0) cliffTokens = Number(cached.cliffTokens);
  } else if (conv) {
    const turns = Array.isArray(conv.turns) ? conv.turns : [];
    const startIdx = Math.max(0, Number(conv.compacted_up_to || 0));
    if (conv.compacted_summary) {
      tokens += Math.max(1, Math.round(String(conv.compacted_summary).length / 3.8));
    }
    for (let i = startIdx; i < turns.length; i++) {
      const t = turns[i];
      if (!t) continue;
      tokens += Math.max(1, Math.round(String(t.text || '').length / 3.8));
      if (Array.isArray(t.images) && t.images.length) {
        tokens += t.images.length * 1024;
      }
      if (Array.isArray(t.toolCalls)) {
        for (const tc of t.toolCalls) {
          tokens += Math.max(1, Math.round(JSON.stringify(tc).length / 3.8));
        }
      }
    }
  }

  const windowPct = modelLimit > 0 ? Math.min(100, Math.max(0, Math.round((tokens / modelLimit) * 1000) / 10)) : 0;
  const effectivePct = autoBudget > 0 ? Math.min(100, Math.max(0, Math.round((tokens / autoBudget) * 100))) : 0;
  return { tokens, modelLimit, autoBudget, cliffTokens, windowPct, effectivePct };
}

function formatCompactTok(n) {
  if (n >= 1000000) return `${(n / 1000000).toFixed(1)}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}k`;
  return String(n);
}

function updateComposerContextIndicator(conv) {
  const stats = computeComposerContextStats(conv);
  const ring = document.getElementById('composer-context-ring');
  const miniPct = document.getElementById('composer-context-pct-mini');
  const badgePct = document.getElementById('composer-context-pct-badge');
  const barFill = document.getElementById('composer-context-bar-fill');
  const marker = document.getElementById('composer-context-threshold-marker');
  const tokLabel = document.getElementById('composer-context-tokens-label');
  const budgetLabel = document.getElementById('composer-context-budget-label');
  const cliffLabel = document.getElementById('composer-context-cliff-label');
  const btn = document.getElementById('btn-composer-context');

  const circ = 40.84;
  const offset = circ * (1 - stats.windowPct / 100);
  const color = stats.effectivePct >= 85 ? '#ef4444' : (stats.effectivePct >= 70 ? '#f59e0b' : '#94a3b8');

  if (ring) {
    ring.style.strokeDashoffset = String(offset.toFixed(2));
    ring.style.stroke = color;
  }
  if (miniPct) {
    miniPct.textContent = `${Math.round(stats.windowPct)}%`;
    miniPct.style.color = stats.effectivePct >= 70 ? color : '';
  }
  if (badgePct) {
    badgePct.textContent = `${stats.windowPct.toFixed(1)}%`;
    badgePct.style.color = stats.effectivePct >= 70 ? color : 'var(--fg)';
  }
  if (barFill) {
    barFill.style.width = `${stats.windowPct}%`;
    barFill.style.background = color;
  }
  if (marker) {
    if (stats.modelLimit > 0 && stats.autoBudget > 0 && stats.autoBudget < stats.modelLimit) {
      const markerPct = Math.min(99, Math.max(2, (stats.autoBudget / stats.modelLimit) * 100));
      marker.style.left = `${markerPct.toFixed(1)}%`;
      marker.title = `Auto-compact threshold: ${formatCompactTok(stats.autoBudget)}`;
      marker.classList.remove('hidden');
    } else {
      marker.classList.add('hidden');
    }
  }
  if (tokLabel) tokLabel.textContent = `${formatCompactTok(stats.tokens)} / ${formatCompactTok(stats.modelLimit)} tokens`;
  if (budgetLabel) budgetLabel.textContent = `Auto @ ${formatCompactTok(stats.autoBudget)} (${stats.effectivePct}%)`;
  if (cliffLabel) {
    if (stats.cliffTokens > 0) {
      const overCliff = stats.tokens >= stats.cliffTokens;
      cliffLabel.textContent = overCliff
        ? `Above ${formatCompactTok(stats.cliffTokens)} pricing/quality cliff`
        : `Safe below ${formatCompactTok(stats.cliffTokens)} cliff`;
      cliffLabel.style.color = overCliff ? '#ef4444' : '#f59e0b';
      cliffLabel.classList.remove('hidden');
    } else {
      cliffLabel.classList.add('hidden');
    }
  }
  if (btn) {
    const cliffPart = stats.cliffTokens > 0 ? ` • Cliff ${formatCompactTok(stats.cliffTokens)}` : '';
    btn.title = `Context: ${formatCompactTok(stats.tokens)} / ${formatCompactTok(stats.modelLimit)} (${stats.windowPct.toFixed(1)}%) • Auto @ ${formatCompactTok(stats.autoBudget)} (${stats.effectivePct}%)${cliffPart} — Click to compact`;
  }
}
window.updateComposerContextIndicator = updateComposerContextIndicator;

async function syncComposerContextFromServer(conv) {
  const targetConv = conv || getActiveConversation();
  if (!targetConv || !targetConv.id || _contextTelemetryInFlight) return;
  _contextTelemetryInFlight = true;
  try {
    const ctxUrl = `${API_BASE}/api/harness/context?conv_id=${encodeURIComponent(targetConv.id)}&model=${encodeURIComponent(state.selectedModel || '')}&workspace=${encodeURIComponent(state.activeWorkspace || '')}`;
    const fetches = [fetch(ctxUrl, { cache: 'no-store' })];
    if (typeof isAgentRunning !== 'undefined' && isAgentRunning) {
      fetches.push(fetch(`${API_BASE}/api/harness/live`, { cache: 'no-store' }));
    }
    const [ctxResp, liveResp] = await Promise.all(fetches);
    if (liveResp && liveResp.ok) {
      const live = await liveResp.json().catch(() => null);
      if (live && live.running) {
        if (typeof live.context_tokens === 'number' && live.context_tokens > 0) {
          state.liveContextTokens = live.context_tokens;
          state.liveContextConvId = live.conv_id || targetConv.id;
        }
        if (typeof live.auto_compact_budget === 'number' && live.auto_compact_budget > 0) {
          state.liveAutoCompactBudget = live.auto_compact_budget;
        }
        if (typeof live.cliff_tokens === 'number' && live.cliff_tokens > 0) {
          state.liveCliffTokens = live.cliff_tokens;
        }
      }
    }
    if (ctxResp && ctxResp.ok) {
      const data = await ctxResp.json().catch(() => null);
      if (data) {
        const srvTokens = Number(data.context_tokens ?? data.total_context_tokens ?? 0);
        const srvLimit = Number(data.context_limit ?? 0);
        const srvAutoBudget = Number(data.auto_compact_budget ?? data.auto_compact_tokens ?? 0);
        const srvCliff = Number(data.cliff_tokens ?? data.pricing_cliff_tokens ?? 0);
        state.contextTelemetry = {
          convId: targetConv.id,
          model: state.selectedModel || '',
          tokens: srvTokens,
          modelLimit: srvLimit,
          autoBudget: srvAutoBudget,
          cliffTokens: srvCliff,
          updatedAt: Date.now()
        };
      }
    }
    updateComposerContextIndicator(getActiveConversation());
  } catch (_) {
  } finally {
    _contextTelemetryInFlight = false;
  }
}
window.syncComposerContextFromServer = syncComposerContextFromServer;

function toggleComposerContextPopover(e) {
  if (e) e.stopPropagation();
  const pop = document.getElementById('composer-context-popover');
  if (!pop) return;
  const willOpen = pop.classList.contains('hidden');
  pop.classList.toggle('hidden', !willOpen);
  if (willOpen) {
    const activeConv = getActiveConversation();
    updateComposerContextIndicator(activeConv);
    syncComposerContextFromServer(activeConv);
    const mainChk = document.getElementById('settings-enable-compaction');
    const popChk = document.getElementById('composer-auto-compact-toggle');
    if (mainChk && popChk) popChk.checked = mainChk.checked;
    syncComposerAutoCompactUI();
  }
}
window.toggleComposerContextPopover = toggleComposerContextPopover;

function syncComposerAutoCompactUI() {
  const scopeEl = document.getElementById('composer-autocompact-scope');
  const scope = scopeEl ? scopeEl.value : 'model';
  const activeMod = String(state.selectedModel || '').trim().toLowerCase();
  const perModel = (activeMod && state.settings?.auto_compact_overrides)
    ? Number(state.settings.auto_compact_overrides[activeMod] || 0)
    : 0;
  const globalAc = Number(state.settings?.auto_compact_tokens || 0);
  const currentOv = scope === 'all' ? globalAc : (perModel > 0 ? perModel : 0);
  const limit = (typeof getEffectiveContextWindow === 'function')
    ? getEffectiveContextWindow(state.selectedModel || '')
    : 200000;
  const maxVal = Math.max(8000, Math.round(limit * 0.95));

  document.querySelectorAll('#composer-autocompact-presets .ac-preset-btn').forEach(btn => {
    const preset = btn.dataset.acPreset;
    let isActive = false;
    if (preset === 'default') isActive = currentOv === 0;
    else if (preset === '250k') isActive = currentOv === 250000;
    else if (preset === '400k') isActive = currentOv === 400000;
    else if (preset === 'max') isActive = currentOv > 0 && Math.abs(currentOv - maxVal) <= 5000;

    btn.style.background = isActive ? 'var(--primary-bg)' : 'var(--well)';
    btn.style.color = isActive ? 'var(--primary-fg)' : 'var(--fg-secondary)';
    btn.style.borderColor = isActive ? 'var(--primary-bg)' : 'var(--divider)';
    btn.style.fontWeight = isActive ? '600' : '400';
  });
}
window.syncComposerAutoCompactUI = syncComposerAutoCompactUI;

async function setAutoCompactThreshold(rawVal, explicitScope = null) {
  const scopeEl = document.getElementById('composer-autocompact-scope');
  const scope = explicitScope || (scopeEl ? scopeEl.value : 'model');
  const activeMod = String(state.selectedModel || '').trim();
  const activeModKey = activeMod.toLowerCase();
  const limit = (typeof getEffectiveContextWindow === 'function')
    ? getEffectiveContextWindow(activeMod)
    : 200000;

  let tokens = 0;
  const clean = String(rawVal || '').trim().toLowerCase();
  if (clean === 'default' || clean === '0' || clean === '') {
    tokens = 0;
  } else if (clean === 'max') {
    tokens = Math.max(8000, Math.round(limit * 0.95));
  } else if (clean.endsWith('m')) {
    tokens = Math.round(parseFloat(clean.slice(0, -1)) * 1000000);
  } else if (clean.endsWith('k')) {
    tokens = Math.round(parseFloat(clean.slice(0, -1)) * 1000);
  } else {
    tokens = parseInt(clean, 10) || 0;
  }

  if (tokens > 0) {
    const maxSafe = Math.max(8000, Math.round(limit * 0.95));
    tokens = Math.min(maxSafe, Math.max(8000, tokens));
  }

  const payload = {};
  if (scope === 'all') {
    payload.auto_compact_tokens = tokens;
  } else {
    const nextOverrides = Object.assign({}, state.settings?.auto_compact_overrides || {});
    if (tokens <= 0) {
      delete nextOverrides[activeModKey];
    } else {
      nextOverrides[activeModKey] = tokens;
    }
    payload.auto_compact_overrides = nextOverrides;
  }

  try {
    const resp = await fetch(`${API_BASE}/api/studio/settings`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    if (resp.ok) {
      const data = await resp.json().catch(() => ({}));
      if (data.settings) {
        state.settings = data.settings;
      } else {
        state.settings = Object.assign({}, state.settings || {}, payload);
      }
      const globalInput = document.getElementById('settings-auto-compact-tokens');
      if (globalInput && state.settings.auto_compact_tokens !== undefined) {
        globalInput.value = String(state.settings.auto_compact_tokens);
      }
      state.contextTelemetry = null;
      state.liveAutoCompactBudget = 0;
      syncComposerAutoCompactUI();
      updateComposerContextIndicator(getActiveConversation());
      syncComposerContextFromServer(getActiveConversation());
      const label = tokens > 0 ? formatCompactTok(tokens) : 'model default';
      showToast(
        scope === 'all'
          ? `Global auto-compact set to ${label}`
          : `Auto-compact for ${activeMod || 'model'} set to ${label}`,
        'success'
      );
    }
  } catch (err) {
    showToast('Failed to update auto-compact threshold', 'error');
  }
}
window.setAutoCompactThreshold = setAutoCompactThreshold;

function closeComposerContextPopover() {
  const pop = document.getElementById('composer-context-popover');
  if (pop) pop.classList.add('hidden');
}
window.closeComposerContextPopover = closeComposerContextPopover;

async function toggleComposerAutoCompact(enabled) {
  const mainChk = document.getElementById('settings-enable-compaction');
  if (mainChk) mainChk.checked = Boolean(enabled);
  if (typeof saveAllSettings === 'function') {
    await saveAllSettings();
  }
  showToast(enabled ? 'Auto-compact enabled' : 'Auto-compact disabled', 'info');
}
window.toggleComposerAutoCompact = toggleComposerAutoCompact;

document.addEventListener('click', (e) => {
  const pop = document.getElementById('composer-context-popover');
  const btn = document.getElementById('btn-composer-context');
  if (pop && !pop.classList.contains('hidden') && !pop.contains(e.target) && !(btn && btn.contains(e.target))) {
    pop.classList.add('hidden');
  }
  const epPop = document.getElementById('exec-policy-popover');
  const epBtn = document.getElementById('btn-exec-policy');
  if (epPop && !epPop.classList.contains('hidden') && !epPop.contains(e.target) && !(epBtn && epBtn.contains(e.target))) {
    epPop.classList.add('hidden');
  }
  const bgPop = document.getElementById('bg-tasks-popover');
  const bgBtn = document.getElementById('btn-bg-tasks');
  if (bgPop && !bgPop.classList.contains('hidden') && !bgPop.contains(e.target) && !(bgBtn && bgBtn.contains(e.target))) {
    bgPop.classList.add('hidden');
  }
});

let _bgTasksCache = [];
let _bgTasksPollInFlight = false;

function formatBgTaskDuration(sec) {
  const s = Math.max(0, Math.round(Number(sec || 0)));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

function renderBgTasksUI(tasks) {
  _bgTasksCache = Array.isArray(tasks) ? tasks : [];
  const wrap = document.getElementById('bg-tasks-wrapper');
  const label = document.getElementById('bg-tasks-count-label');
  const list = document.getElementById('bg-tasks-list');
  const sub = document.getElementById('bg-tasks-popover-sub');
  const pop = document.getElementById('bg-tasks-popover');
  const n = _bgTasksCache.length;
  if (wrap) wrap.classList.toggle('hidden', n === 0);
  if (n === 0) {
    if (pop) pop.classList.add('hidden');
    return;
  }
  if (label) label.textContent = n === 1 ? '1 task running' : `${n} tasks running`;
  if (sub) sub.textContent = `${n} active`;
  if (list) {
    list.innerHTML = _bgTasksCache.map(t => {
      const cmd = String(t.command || t.task_id || 'Background task').trim();
      const shortCmd = cmd.length > 56 ? cmd.slice(0, 53) + '...' : cmd;
      const dur = formatBgTaskDuration(t.duration_s);
      const tid = escapeHtml(String(t.task_id || ''));
      return `
        <div class="flex items-center justify-between gap-2 px-2 py-1.5 rounded-lg border" style="background:var(--well);border-color:var(--divider);">
          <div class="min-w-0 flex-1">
            <div class="font-mono text-[11px] truncate" style="color:var(--fg);" title="${escapeHtml(cmd)}">&gt;_ ${escapeHtml(shortCmd)}</div>
            <div class="font-mono text-[9.5px] mt-0.5" style="color:var(--fg-secondary);">PID ${escapeHtml(String(t.pid || '?'))} &middot; ${dur}</div>
          </div>
          <button type="button" onclick="cancelBackgroundTask('${tid}')" title="Cancel Task" class="w-7 h-7 rounded-lg flex items-center justify-center border transition flex-shrink-0 hover:bg-red-500/20 hover:text-red-400 hover:border-red-500/40 cursor-pointer" style="border-color:var(--divider);color:var(--fg-secondary);">
            <svg width="11" height="11" viewBox="0 0 12 12" fill="currentColor" aria-hidden="true"><rect x="2.2" y="2.2" width="7.6" height="7.6" rx="1.2"/></svg>
          </button>
        </div>
      `;
    }).join('');
  }
}

async function pollBackgroundTasks() {
  if (_bgTasksPollInFlight || document.hidden) return;
  _bgTasksPollInFlight = true;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/tasks`);
    if (resp.ok) {
      const data = await resp.json();
      renderBgTasksUI(data.tasks || []);
    }
  } catch (e) {}
  finally {
    _bgTasksPollInFlight = false;
  }
}
window.pollBackgroundTasks = pollBackgroundTasks;

function toggleBgTasksPopover(e) {
  if (e) e.stopPropagation();
  const pop = document.getElementById('bg-tasks-popover');
  if (!pop) return;
  const willOpen = pop.classList.contains('hidden');
  pop.classList.toggle('hidden', !willOpen);
  if (willOpen) pollBackgroundTasks();
}
window.toggleBgTasksPopover = toggleBgTasksPopover;

async function cancelBackgroundTask(taskId) {
  if (!taskId) return;
  try {
    const resp = await fetch(`${API_BASE}/api/harness/tasks/cancel`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ task_id: taskId })
    });
    const data = await resp.json();
    if (resp.ok) {
      renderBgTasksUI(data.tasks || []);
      showToast(data.message || 'Background task stopped', 'success');
    } else {
      showToast(data.error || 'Failed to stop task', 'error');
    }
  } catch (e) {
    showToast(`Stop task error: ${e.message}`, 'error');
  }
}
window.cancelBackgroundTask = cancelBackgroundTask;

setInterval(pollBackgroundTasks, 4000);
setTimeout(pollBackgroundTasks, 1200);

// Single delegated click listener for chat & subagent feeds:
//   - [data-unjess-file], file://, and mangled same-origin local file links -> Files Inspector tab
//   - genuine http(s):// links -> Sidebar Browser
document.addEventListener('click', (e) => {
  const anchor = e.target && e.target.closest
    ? e.target.closest('#messages-container a, #subagent-transcript-feed a')
    : null;
  if (!anchor) return;

  if (anchor.hasAttribute('data-unjess-file')) {
    e.preventDefault();
    e.stopPropagation();
    if (anchor.getAttribute('data-unjess-unc') === '1') {
      if (typeof showToast === 'function') {
        showToast('UNC network paths cannot be opened from Unjess.', 'error');
      }
      return;
    }
    const filePath = (anchor.getAttribute('data-unjess-file') || '').trim();
    if (!filePath) return;
    const line = parseInt(anchor.getAttribute('data-unjess-line') || '0', 10) || 0;
    const lineEnd = parseInt(anchor.getAttribute('data-unjess-line-end') || '0', 10) || line;
    if (typeof openFileInSidebar === 'function') {
      openFileInSidebar(filePath, { line, lineEnd });
    } else if (typeof openFileViewer === 'function') {
      openFileViewer(filePath, { line, lineEnd });
    }
    return;
  }

  const href = (anchor.getAttribute('href') || '').trim();
  if (!href || href === '#' || /^data:/i.test(href)) return;
  if (/^(javascript|vbscript):/i.test(href)) {
    e.preventDefault();
    return;
  }

  const localInfo = (typeof classifyLocalFileReference === 'function')
    ? classifyLocalFileReference(href, { allowRelative: true })
    : null;
  if (localInfo && localInfo.isLocal) {
    e.preventDefault();
    e.stopPropagation();
    if (localInfo.isUnc) {
      if (typeof showToast === 'function') {
        showToast('UNC network paths cannot be opened from Unjess.', 'error');
      }
      return;
    }
    if (typeof openFileInSidebar === 'function') {
      openFileInSidebar(localInfo.path, { line: localInfo.line, lineEnd: localInfo.lineEnd });
    } else if (typeof openFileViewer === 'function') {
      openFileViewer(localInfo.path, { line: localInfo.line, lineEnd: localInfo.lineEnd });
    }
    return;
  }

  if (!/^https?:\/\//i.test(href)) return;
  e.preventDefault();
  e.stopPropagation();
  if (typeof openSidebarBrowser === 'function') {
    openSidebarBrowser(false);
  }
  if (typeof navigateSidebarBrowser === 'function') {
    setTimeout(() => navigateSidebarBrowser(href, true), 60);
  }
});

// Middle-click on local file chips opens them in the Files inspector instead of an empty file:// tab
document.addEventListener('auxclick', (e) => {
  if (e.button !== 1) return;
  const anchor = e.target && e.target.closest
    ? e.target.closest('#messages-container a[data-unjess-file], #subagent-transcript-feed a[data-unjess-file]')
    : null;
  if (!anchor) return;
  e.preventDefault();
  e.stopPropagation();
  if (anchor.getAttribute('data-unjess-unc') === '1') {
    if (typeof showToast === 'function') showToast('UNC network paths cannot be opened from Unjess.', 'error');
    return;
  }
  const filePath = (anchor.getAttribute('data-unjess-file') || '').trim();
  if (!filePath) return;
  const line = parseInt(anchor.getAttribute('data-unjess-line') || '0', 10) || 0;
  const lineEnd = parseInt(anchor.getAttribute('data-unjess-line-end') || '0', 10) || line;
  if (typeof openFileInSidebar === 'function') openFileInSidebar(filePath, { line, lineEnd });
});

// Direct right-click context menu for local file chips (Shift+right-click preserves native menu)
let _activeFileChipMenu = null;
function closeFileChipContextMenu() {
  if (_activeFileChipMenu && _activeFileChipMenu.parentNode) {
    _activeFileChipMenu.parentNode.removeChild(_activeFileChipMenu);
  }
  _activeFileChipMenu = null;
}
function _formatOsCopyPath(rawPath) {
  let p = String(rawPath || '').trim();
  if (/^[a-zA-Z]:[\\/]/.test(p)) {
    return p.replace(/\//g, '\\');
  }
  return p;
}
function _copyTextSafe(text, toastMsg) {
  if (!text) return;
  if (typeof copyTextToClipboard === 'function') {
    copyTextToClipboard(text);
  } else if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).catch(() => {});
  }
  if (typeof showToast === 'function' && toastMsg) showToast(toastMsg, 'success');
}

document.addEventListener('contextmenu', (e) => {
  if (e.shiftKey) return;
  const anchor = e.target && e.target.closest
    ? e.target.closest('#messages-container a.unjess-file-chip, #subagent-transcript-feed a.unjess-file-chip')
    : null;
  if (!anchor) {
    closeFileChipContextMenu();
    return;
  }
  e.preventDefault();
  e.stopPropagation();
  closeFileChipContextMenu();

  const filePath = (anchor.getAttribute('data-unjess-file') || '').trim();
  if (!filePath) return;
  const isUnc = anchor.getAttribute('data-unjess-unc') === '1';
  const line = parseInt(anchor.getAttribute('data-unjess-line') || '0', 10) || 0;
  const lineEnd = parseInt(anchor.getAttribute('data-unjess-line-end') || '0', 10) || line;
  const fileHref = (anchor.getAttribute('href') || '').trim() ||
    ((typeof buildLocalFileHref === 'function') ? buildLocalFileHref(filePath, line, lineEnd, isUnc) : '');
  const osPath = _formatOsCopyPath(filePath);
  const absTarget = (/^[a-zA-Z]:[\\/]/.test(filePath) || filePath.startsWith('/'))
    ? osPath
    : (state.activeWorkspace ? _formatOsCopyPath(`${state.activeWorkspace.replace(/[\\/]+$/, '')}/${filePath.replace(/^[\\/]+/, '')}`) : osPath);
  const hasDesktopIpc = Boolean(window.ipc && typeof window.ipc.postMessage === 'function');

  const menu = document.createElement('div');
  menu.className = 'unjess-file-context-menu';
  menu.setAttribute('role', 'menu');

  const addItem = (label, onClick, disabled = false) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'unjess-file-context-item';
    btn.textContent = label;
    btn.disabled = disabled;
    btn.addEventListener('click', (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      closeFileChipContextMenu();
      onClick();
    });
    menu.appendChild(btn);
  };
  const addSep = () => {
    const sep = document.createElement('div');
    sep.className = 'unjess-file-context-sep';
    menu.appendChild(sep);
  };

  if (!isUnc) {
    addItem('Open in Files inspector', () => {
      if (typeof openFileInSidebar === 'function') openFileInSidebar(filePath, { line, lineEnd });
    });
    addSep();
  }
  addItem('Copy Path', () => _copyTextSafe(absTarget, 'Copied file path'));
  if (fileHref && /^file:\/\//i.test(fileHref)) {
    addItem('Copy file:// Link', () => _copyTextSafe(fileHref, 'Copied file:// link'));
  }
  if (!isUnc && hasDesktopIpc && (/^[a-zA-Z]:[\\/]/.test(absTarget) || absTarget.startsWith('/'))) {
    addSep();
    addItem('Reveal in Explorer', () => {
      if (typeof revealFileInExplorer === 'function') revealFileInExplorer(absTarget);
    });
    addItem('Open Externally', () => {
      if (typeof openFileExternally === 'function') openFileExternally(absTarget);
    });
  }

  document.body.appendChild(menu);
  _activeFileChipMenu = menu;
  const vw = window.innerWidth || 1280;
  const vh = window.innerHeight || 720;
  const rect = menu.getBoundingClientRect();
  const left = Math.max(8, Math.min(e.clientX, vw - rect.width - 8));
  const top = Math.max(8, Math.min(e.clientY, vh - rect.height - 8));
  menu.style.left = `${left}px`;
  menu.style.top = `${top}px`;
});
document.addEventListener('pointerdown', (e) => {
  if (_activeFileChipMenu && !_activeFileChipMenu.contains(e.target)) closeFileChipContextMenu();
});
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') closeFileChipContextMenu();
});
window.addEventListener('blur', closeFileChipContextMenu);
window.addEventListener('scroll', closeFileChipContextMenu, true);

function syncExecPolicyUI(isReview) {
  const review = Boolean(isReview);
  const btn = document.getElementById('btn-exec-policy');
  const label = document.getElementById('exec-policy-label');
  const iconTurbo = document.getElementById('exec-policy-icon-turbo');
  const iconReview = document.getElementById('exec-policy-icon-review');
  const chkTurbo = document.getElementById('exec-policy-check-turbo');
  const chkReview = document.getElementById('exec-policy-check-review');
  if (btn) btn.classList.toggle('is-review', review);
  if (label) label.textContent = review ? 'Review' : 'Turbo';
  if (iconTurbo) iconTurbo.classList.toggle('hidden', review);
  if (iconReview) iconReview.classList.toggle('hidden', !review);
  if (chkTurbo) chkTurbo.classList.toggle('hidden', review);
  if (chkReview) chkReview.classList.toggle('hidden', !review);
}
window.syncExecPolicyUI = syncExecPolicyUI;

function toggleExecPolicyPopover(e) {
  if (e) e.stopPropagation();
  const pop = document.getElementById('exec-policy-popover');
  if (!pop) return;
  pop.classList.toggle('hidden');
}
window.toggleExecPolicyPopover = toggleExecPolicyPopover;

async function setExecPolicy(policy) {
  const isReview = String(policy || '').toLowerCase() === 'review';
  syncExecPolicyUI(isReview);
  const pop = document.getElementById('exec-policy-popover');
  if (pop) pop.classList.add('hidden');
  const chk = document.getElementById('settings-confirm-commands');
  if (chk) chk.checked = isReview;
  if (state.settings) state.settings.confirm_commands = isReview;
  try { localStorage.setItem('unjess_exec_policy', isReview ? 'review' : 'turbo'); } catch (e) {}
  try {
    await fetch(`${API_BASE}/api/studio/settings`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ confirm_commands: isReview })
    });
  } catch (e) {}
  showToast(isReview ? 'Review mode — commands require approval' : 'Turbo mode — commands run automatically', 'info');
}
window.setExecPolicy = setExecPolicy;

(function initExecPolicyFromStorage() {
  try {
    const saved = localStorage.getItem('unjess_exec_policy');
    if (saved === 'review') syncExecPolicyUI(true);
  } catch (e) {}
})();

state.inspectorView = state.inspectorView || 'diffs';

function toggleInspectorView(forceView) {
  const diffsPanel = document.getElementById('inspector-diffs-panel');
  const browserPanel = document.getElementById('inspector-browser-panel');
  const filesPanel = document.getElementById('inspector-files-panel');
  const controlsPanel = document.getElementById('inspector-controls-panel');
  const tabDiffs = document.getElementById('inspector-tab-diffs');
  const tabBrowser = document.getElementById('inspector-tab-browser');
  const tabFiles = document.getElementById('inspector-tab-files');
  const headerTitle = document.getElementById('inspector-header-title');
  if (!diffsPanel) return;

  let nextView = forceView;
  if (!nextView || nextView === 'controls') {
    if (state.inspectorView === 'diffs' && !forceView) nextView = 'browser';
    else nextView = 'diffs';
  }
  if (nextView !== 'diffs' && nextView !== 'browser' && nextView !== 'files') {
    nextView = 'diffs';
  }
  state.inspectorView = nextView;

  diffsPanel.classList.toggle('hidden', nextView !== 'diffs');
  if (browserPanel) browserPanel.classList.toggle('hidden', nextView !== 'browser');
  if (filesPanel) filesPanel.classList.toggle('hidden', nextView !== 'files');
  if (controlsPanel) controlsPanel.classList.add('hidden');

  const activeCls = 'flex-1 min-w-0 px-1.5 py-1 rounded-md bg-unjessCard text-white font-semibold transition flex items-center justify-center space-x-1 truncate border border-white/10';
  const idleCls = 'flex-1 min-w-0 px-1.5 py-1 rounded-md text-zinc-400 hover:text-white transition flex items-center justify-center space-x-1 truncate';
  if (tabDiffs) tabDiffs.className = nextView === 'diffs' ? activeCls : idleCls;
  if (tabBrowser) tabBrowser.className = nextView === 'browser' ? activeCls : idleCls;
  if (tabFiles) tabFiles.className = nextView === 'files' ? activeCls : idleCls;

  if (headerTitle) {
    headerTitle.textContent = nextView === 'browser'
      ? 'Sidebar Browser'
      : (nextView === 'files' ? 'File Inspector' : 'Changes & Diffs');
  }

  // Widen right inspector comfortably when opening Sidebar Browser or File Inspector
  if ((nextView === 'browser' || nextView === 'files') && window.innerWidth >= 1024) {
    const minW = nextView === 'browser' ? 430 : 420;
    if (!state.rightInspectorWidth || state.rightInspectorWidth < minW) {
      state.rightInspectorWidth = Math.min(480, Math.floor(window.innerWidth * 0.42));
      const rightInspector = document.getElementById('right-inspector');
      if (rightInspector && state.rightInspectorOpen && !state.isSubagentSplitOpen) {
        rightInspector.style.width = state.rightInspectorWidth + 'px';
      }
    }
    if (nextView === 'browser' && typeof ensureInitialBrowserLoaded === 'function') {
      ensureInitialBrowserLoaded();
    }
  }

  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons();
  }
  if (typeof syncNativeBrowserBounds === 'function') {
    requestAnimationFrame(syncNativeBrowserBounds);
  }
}
window.toggleInspectorView = toggleInspectorView;

function openSidebarBrowser(toggleIfAlreadyOpen = true) {
  if (state.activeTab !== 'chat') {
    switchNavTab('chat');
  }
  if (state.isSubagentSplitOpen && typeof toggleSubagentSplitPanel === 'function') {
    toggleSubagentSplitPanel();
  }
  if (state.rightInspectorOpen && state.inspectorView === 'browser' && toggleIfAlreadyOpen) {
    toggleRightInspector(false);
    return;
  }
  if (!state.rightInspectorOpen) {
    toggleRightInspector(true);
  }
  toggleInspectorView('browser');
}
window.openSidebarBrowser = openSidebarBrowser;

function focusInspectorDiff(filePath) {
  if (!state.rightInspectorOpen && typeof toggleRightInspector === 'function') {
    toggleRightInspector();
  }
  toggleInspectorView('diffs');
  if (filePath) {
    const safeTargetId = `diff-card-${encodeURIComponent(filePath).replace(/%/g, '_')}`;
    const cardEl = document.getElementById(safeTargetId);
    if (cardEl) {
      cardEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      cardEl.classList.add('ring-2', 'ring-emerald-500/70');
      setTimeout(() => cardEl.classList.remove('ring-2', 'ring-emerald-500/70'), 2000);
      if (cardEl.tagName === 'DETAILS') {
        cardEl.open = true;
      }
    }
  }
}
window.focusInspectorDiff = focusInspectorDiff;

function getConversationDiffs(conv) {
  if (!conv || !Array.isArray(conv.turns)) return [];
  const diffs = [];
  window._turnDiffStore = window._turnDiffStore || {};

  conv.turns.forEach((turn, tIdx) => {
    if (Array.isArray(turn.diffs)) {
      turn.diffs.forEach((d, dIdx) => {
        if (!d || !d.path) return;
        window._turnDiffStore[`${tIdx}::${d.path}`] = d.diff || '';
        
        let additions = 0;
        let deletions = 0;
        const lines = String(d.diff || '').split('\n');
        for (const line of lines) {
          if (line.startsWith('+') && !line.startsWith('+++')) additions++;
          else if (line.startsWith('-') && !line.startsWith('---')) deletions++;
        }

        diffs.push({
          turnIdx: tIdx,
          diffIdx: dIdx,
          path: d.path,
          diff: d.diff || '',
          additions,
          deletions,
          turnTimestamp: turn.timestamp || ''
        });
      });
    }
  });

  return diffs;
}
window.getConversationDiffs = getConversationDiffs;

function renderRightInspector() {
  const conv = getActiveConversation();
  const diffs = getConversationDiffs(conv);
  const emptyEl = document.getElementById('inspector-diffs-empty');
  const listEl = document.getElementById('inspector-diffs-list');
  const badgeEl = document.getElementById('inspector-diffs-count-badge');

  if (badgeEl) {
    if (diffs.length > 0) {
      badgeEl.textContent = `${diffs.length} ${diffs.length === 1 ? 'diff' : 'diffs'}`;
      badgeEl.classList.remove('hidden');
    } else {
      badgeEl.classList.add('hidden');
    }
  }

  if (!listEl || !emptyEl) return;

  if (diffs.length === 0) {
    emptyEl.classList.remove('hidden');
    listEl.innerHTML = '';
    listEl._lastDiffsSig = '';
    return;
  }

  const diffsSig = diffs.map(d => `${d.turnIdx}:${d.path}:${d.additions}:${d.deletions}:${(d.diff || '').length}`).join('|');
  if (listEl._lastDiffsSig === diffsSig) {
    return;
  }
  listEl._lastDiffsSig = diffsSig;

  emptyEl.classList.add('hidden');

  const closedKeys = new Set();
  listEl.querySelectorAll('details').forEach(el => {
    const k = el.getAttribute('data-details-key');
    if (k && !el.open) closedKeys.add(k);
  });

  listEl.innerHTML = diffs.map((d) => {
    const cardId = `diff-card-${encodeURIComponent(d.path).replace(/%/g, '_')}`;
    const diffKey = `inspector_diff_${d.turnIdx}_${d.path}`;
    const isOpen = !closedKeys.has(diffKey);
    const safePath = (d.path || '').replace(/\\/g, '\\\\').replace(/'/g, "\\'");
    const fileBasename = d.path.split(/[/\\]/).pop() || d.path;
    const dirName = d.path.slice(0, d.path.length - fileBasename.length);

    let currentHunkIdx = -1;
    const diffLines = String(d.diff || '').split('\n').filter(line => !line.startsWith('--- ') && !line.startsWith('+++ ')).map(line => {
      if (line.startsWith('+') && !line.startsWith('+++')) {
        return `<div class="diff-line-add px-2.5 py-0.5 leading-snug font-mono whitespace-pre">${escapeHtml(line)}</div>`;
      } else if (line.startsWith('-') && !line.startsWith('---')) {
        return `<div class="diff-line-del px-2.5 py-0.5 leading-snug font-mono whitespace-pre">${escapeHtml(line)}</div>`;
      } else if (line.startsWith('@@')) {
        currentHunkIdx++;
        const hunkIdx = currentHunkIdx;
        return `
          <div class="diff-hunk-bar flex items-center justify-between font-mono text-[10px]">
            <span class="truncate">${escapeHtml(line)}</span>
            <button type="button" onclick="event.stopPropagation(); revertDiffHunk(${d.turnIdx}, '${safePath}', ${hunkIdx})" class="px-2 py-0.5 text-[10px] font-medium transition flex items-center space-x-1 flex-shrink-0 ml-2">
              <i data-lucide="rotate-ccw" class="w-2.5 h-2.5"></i>
              <span>Revert</span>
            </button>
          </div>
        `;
      }
      return `<div class="px-2.5 py-0.5 leading-snug font-mono whitespace-pre" style="color:var(--fg-muted);">${escapeHtml(line)}</div>`;
    }).join('');

    return `
      <details id="${cardId}" data-details-key="${diffKey}" ${isOpen ? 'open' : ''} class="group/diffcard rounded-2xl overflow-hidden text-[11px] transition">
        <summary class="px-3 py-2 cursor-pointer flex items-center justify-between select-none">
          <div class="flex items-center space-x-2 min-w-0">
            <i data-lucide="file-code" class="w-3.5 h-3.5 text-unjessEmerald flex-shrink-0"></i>
            <div class="truncate text-left" title="${escapeHtml(d.path)}">
              <span class="text-white font-medium">${escapeHtml(fileBasename)}</span>
              ${dirName ? `<span class="text-[9.5px] text-zinc-500 block truncate font-mono">${escapeHtml(dirName)}</span>` : ''}
            </div>
          </div>
          <div class="flex items-center space-x-1.5 flex-shrink-0 ml-2 font-mono text-[10px]">
            ${d.additions > 0 ? `<span class="text-emerald-400">+${d.additions}</span>` : ''}
            ${d.deletions > 0 ? `<span class="text-red-400">-${d.deletions}</span>` : ''}
            <i data-lucide="chevron-down" class="w-3.5 h-3.5 text-zinc-500 transition-transform group-open/diffcard:rotate-180"></i>
          </div>
        </summary>
        <div data-scroll-key="inspector_scroll_${d.turnIdx}_${d.path}" data-autoscroll-bottom="false" class="diff-body-well overflow-y-auto overflow-x-auto max-h-72 text-[11px]">${diffLines}</div>
      </details>
    `;
  }).join('');

  if (window.lucide && typeof lucide.createIcons === 'function') {
    lucide.createIcons({ root: listEl });
  }
}
window.renderRightInspector = renderRightInspector;

