// -------------------------------------------------------------------------
// 11. INTERACTIVE @FILE & @GIT MENTION AUTOCOMPLETE POPOVER
// -------------------------------------------------------------------------
function initMentionAutocomplete() {
  const textarea = document.getElementById('chat-input-textarea');
  const atPopover = document.getElementById('at-mention-popover');
  const atListEl = document.getElementById('at-mention-list');
  const slashPopover = document.getElementById('slash-command-popover');
  const slashListEl = document.getElementById('slash-command-list');
  const attachBtn = document.getElementById('btn-dock-attach');
  if (!textarea) return;

  let isAtOpen = false;
  let atSelectedIdx = 0;
  let atQuery = '';
  let atItems = [];

  let isSlashOpen = false;
  let slashSelectedIdx = 0;
  let slashQuery = '';
  let slashItems = [];

  const SLASH_COMMANDS = [
    {
      cmd: '/budget',
      title: '/budget',
      desc: 'View token & cost (USD) usage for Session, Today, Week, Month, and Year',
      badge: 'budget',
      icon: 'dollar-sign',
      insertText: '/budget'
    },
    {
      cmd: '/price',
      title: '/price',
      desc: 'Alias for /budget — view token & cost breakdown across time periods and models',
      badge: 'pricing',
      icon: 'credit-card',
      insertText: '/price'
    },
    {
      cmd: '/context',
      title: '/context',
      desc: 'Inspect context window usage for current session and across all sessions',
      badge: 'context',
      icon: 'layers',
      insertText: '/context'
    },
    {
      cmd: '/caveman',
      title: '/caveman',
      desc: 'Toggle Caveman mode: ultra-terse responses, zero fluff, ~75% fewer output tokens',
      badge: 'style',
      icon: 'terminal',
      insertText: '/caveman'
    },
    {
      cmd: '/ponytail',
      title: '/ponytail',
      desc: 'Toggle Ponytail mode: Lazy Senior Dev (strict YAGNI, minimal code, zero over-engineering)',
      badge: 'seniority',
      icon: 'scissors',
      insertText: '/ponytail'
    },
    {
      cmd: '/compact',
      title: '/compact',
      desc: 'Summarize and compact conversation history to free context window',
      badge: 'context',
      icon: 'minimize-2',
      insertText: '/compact '
    },
    {
      cmd: '/autocompact',
      title: '/autocompact [400k|1m|default] [--all]',
      desc: 'Set auto-compaction token threshold for this model or all models',
      badge: 'context',
      icon: 'sliders',
      insertText: '/autocompact '
    },
    {
      cmd: '/goal',
      title: '/goal <task>',
      desc: 'Autonomous mode: run tools until the goal is 100% achieved and verified',
      badge: 'autonomous',
      icon: 'target',
      insertText: '/goal '
    },
    {
      cmd: '/plan',
      title: '/plan <task>',
      desc: 'Architectural planning mode: create a step-by-step plan before editing files',
      badge: 'planning',
      icon: 'map',
      insertText: '/plan '
    },
    {
      cmd: '/duel',
      title: '/duel <target>',
      desc: 'Red vs. White Team autonomous pentesting, AST taint audit & auto-remediation',
      badge: 'frontier duel',
      icon: 'shield-alert',
      insertText: '/duel '
    },
    {
      cmd: '/subagent',
      title: '/subagent <task>',
      desc: 'Launch parallel subagents to tackle concurrent tasks',
      badge: 'multi-agent',
      icon: 'bot',
      insertText: '/subagent '
    },
    {
      cmd: '/skill',
      title: '/skill <name>',
      desc: 'Activate an installed skill (e.g. /skill reverse-engineer-anything)',
      badge: 'skills',
      icon: 'sparkles',
      insertText: '/skill '
    },
    {
      cmd: '/web',
      title: '/web <query>',
      desc: 'Search the live web and analyze online documentation',
      badge: 'live search',
      icon: 'globe',
      insertText: '/web '
    },
    {
      cmd: '/browser',
      label: 'Interactive Browser-Use Agent',
      title: '/browser <task>',
      desc: 'Launch stateful Browser-Use session with Set-of-Mark [1..N] DOM indexing & Vision screenshots',
      badge: 'browser-use',
      icon: 'globe',
      template: 'Use the `browser_use` tool to interactively navigate, inspect numbered [1..N] interactive elements with Set-of-Mark Vision screenshots, click/type as needed, and complete this task: ',
      insertText: 'Use the `browser_use` tool to interactively navigate, inspect numbered [1..N] interactive elements with Set-of-Mark Vision screenshots, click/type as needed, and complete this task: '
    },
    {
      cmd: '/clear',
      title: '/clear',
      desc: 'Clear the current conversation context',
      badge: 'reset',
      icon: 'trash-2',
      insertText: '/clear'
    },
    {
      cmd: '/mcp',
      title: '/mcp',
      desc: 'Check connected MCP servers and their available tools',
      badge: 'mcp protocol',
      icon: 'server',
      insertText: '/mcp'
    },
    {
      cmd: '/memory',
      title: '/memory <query>',
      desc: 'Search and inspect persistent cross-session memories',
      badge: 'memory',
      icon: 'brain',
      insertText: '/memory '
    },
    {
      cmd: '/help',
      title: '/help',
      desc: 'Show all available slash commands, keyboard shortcuts, and features',
      badge: 'help',
      icon: 'help-circle',
      insertText: '/help'
    }
  ];

  function formatSize(bytes) {
    if (!bytes || bytes <= 0) return '0 B';
    if (bytes > 1024 * 1024) return (bytes / (1024 * 1024)).toFixed(1) + ' MB';
    if (bytes > 1024) return (bytes / 1024).toFixed(1) + ' KB';
    return bytes + ' B';
  }

  // --- @ Mentions ---
  function getMatchingAtItems(query) {
    const q = (query || '').toLowerCase().trim();
    const items = [];
    if (!q || 'git'.includes(q) || 'diff'.includes(q) || 'status'.includes(q)) {
      items.push({
        type: 'git',
        name: '@git',
        desc: 'Workspace git status & uncommitted diff',
        badge: 'git context',
        insertText: '@git ',
      });
    }
    const files = state.workspaceFiles || [];
    const matched = files.filter(f => !q || f.path.toLowerCase().includes(q)).slice(0, 50);
    matched.forEach(f => {
      items.push({
        type: 'file',
        name: `@${f.path}`,
        desc: formatSize(f.size || 0),
        badge: f.path.split('.').pop() || 'file',
        insertText: `@${f.path} `,
      });
    });
    return items;
  }

  function renderAtItems() {
    if (!atListEl) return;
    atListEl.innerHTML = '';
    if (atItems.length === 0) {
      atListEl.innerHTML = `
        <div class="px-4 py-3 text-slate-500 text-center font-sans text-xs">
          No matching workspace files found for "${escapeHtml(atQuery)}"
        </div>
      `;
      return;
    }

    atItems.forEach((item, idx) => {
      const isSelected = idx === atSelectedIdx;
      const row = document.createElement('div');
      row.className = `mention-item flex items-center justify-between px-3 py-1.5 cursor-pointer select-none transition ${
        isSelected ? 'bg-slate-800 text-white' : 'hover:bg-unjessCardHover text-slate-300'
      }`;
      row.setAttribute('data-idx', String(idx));

      if (item.type === 'git') {
        row.innerHTML = `
          <div class="flex items-center space-x-2 truncate pr-2">
            <i data-lucide="git-commit" class="w-3.5 h-3.5 text-unjessEmerald flex-shrink-0"></i>
            <span class="font-bold text-unjessEmerald font-mono">${escapeHtml(item.name)}</span>
            <span class="text-[11px] text-slate-400 font-sans truncate">${escapeHtml(item.desc)}</span>
          </div>
          <span class="text-[10px] text-zinc-300 bg-zinc-900 border border-zinc-700 px-1.5 py-0.2 rounded font-sans flex-shrink-0">${escapeHtml(item.badge)}</span>
        `;
      } else {
        row.innerHTML = `
          <div class="flex items-center space-x-2 truncate pr-2">
            <i data-lucide="file-code" class="w-3.5 h-3.5 text-unjessCyan flex-shrink-0"></i>
            <span class="text-slate-200 truncate font-mono text-[11px]">${escapeHtml(item.name)}</span>
          </div>
          <span class="text-[10px] text-slate-500 font-sans flex-shrink-0">${escapeHtml(item.desc)}</span>
        `;
      }

      row.addEventListener('click', (e) => {
        e.stopPropagation();
        insertSelectedAtItem(item);
      });
      atListEl.appendChild(row);
    });

    lucide.createIcons();
  }

  function openAtPopover(query = '') {
    closeSlashPopover();
    atQuery = query;
    atItems = getMatchingAtItems(query);
    atSelectedIdx = 0;
    if (atPopover) {
      atPopover.classList.remove('hidden');
      atPopover.classList.add('flex');
    }
    isAtOpen = true;
    renderAtItems();
  }

  function closeAtPopover() {
    if (atPopover) {
      atPopover.classList.add('hidden');
      atPopover.classList.remove('flex');
    }
    isAtOpen = false;
    atItems = [];
  }

  function insertSelectedAtItem(item) {
    if (!item) return;
    const text = textarea.value;
    const cursorPos = textarea.selectionStart;
    const textBefore = text.slice(0, cursorPos);
    const textAfter = text.slice(cursorPos);

    const lastAt = textBefore.lastIndexOf('@');
    let newText = '';
    let newCursorPos = 0;

    if (lastAt !== -1) {
      const beforeAt = textBefore.slice(0, lastAt);
      newText = beforeAt + item.insertText + textAfter;
      newCursorPos = beforeAt.length + item.insertText.length;
    } else {
      const prefix = text && !text.endsWith(' ') ? text + ' ' : text;
      newText = prefix + item.insertText + textAfter;
      newCursorPos = prefix.length + item.insertText.length;
    }

    textarea.value = newText;
    textarea.selectionStart = textarea.selectionEnd = newCursorPos;
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(textarea);
    closeAtPopover();
    textarea.focus();
  }

  // --- / Slash Commands ---
  function getMatchingSlashItems(query) {
    const q = (query || '').toLowerCase().trim();
    return SLASH_COMMANDS.filter(cmd => {
      if (!q) return true;
      const cleanCmd = cmd.cmd.replace('/', '').toLowerCase();
      const cleanQ = q.replace('/', '').toLowerCase();
      const labelMatch = (cmd.label || '').toLowerCase().includes(cleanQ);
      return cleanCmd.includes(cleanQ) || cmd.desc.toLowerCase().includes(cleanQ) || labelMatch;
    });
  }

  function renderSlashItems() {
    if (!slashListEl) return;
    slashListEl.innerHTML = '';
    if (slashItems.length === 0) {
      slashListEl.innerHTML = `
        <div class="px-4 py-3 text-slate-500 text-center font-sans text-xs">
          No matching slash command found for "/${escapeHtml(slashQuery)}"
        </div>
      `;
      return;
    }

    slashItems.forEach((item, idx) => {
      const isSelected = idx === slashSelectedIdx;
      const row = document.createElement('div');
      row.className = `slash-item flex items-center justify-between px-3 py-2 cursor-pointer select-none transition ${
        isSelected ? 'bg-slate-800 text-white' : 'hover:bg-unjessCardHover text-slate-300'
      }`;
      row.setAttribute('data-idx', String(idx));

      const itemTitle = item.title || item.label || item.cmd;
      const itemBadge = item.badge || 'command';
      row.innerHTML = `
        <div class="flex items-center space-x-2.5 truncate pr-2">
          <i data-lucide="${escapeHtml(item.icon)}" class="w-3.5 h-3.5 text-unjessCyan flex-shrink-0"></i>
          <span class="font-bold text-unjessCyan font-mono text-[12px]">${escapeHtml(itemTitle)}</span>
          <span class="text-[11px] text-slate-400 font-sans truncate">${escapeHtml(item.desc)}</span>
        </div>
        <span class="text-[10px] text-zinc-300 bg-zinc-900 border border-zinc-700 px-1.5 py-0.5 rounded font-sans flex-shrink-0">${escapeHtml(itemBadge)}</span>
      `;

      row.addEventListener('click', (e) => {
        e.stopPropagation();
        insertSelectedSlashItem(item);
      });
      slashListEl.appendChild(row);
    });

    lucide.createIcons();
  }

  function openSlashPopover(query = '') {
    closeAtPopover();
    slashQuery = query;
    slashItems = getMatchingSlashItems(query);
    slashSelectedIdx = 0;
    if (slashPopover) {
      slashPopover.classList.remove('hidden');
      slashPopover.classList.add('flex');
    }
    isSlashOpen = true;
    renderSlashItems();
  }

  function closeSlashPopover() {
    if (slashPopover) {
      slashPopover.classList.add('hidden');
      slashPopover.classList.remove('flex');
    }
    isSlashOpen = false;
    slashItems = [];
  }

  function insertSelectedSlashItem(item) {
    if (!item) return;
    const text = textarea.value;
    const cursorPos = textarea.selectionStart;
    const textBefore = text.slice(0, cursorPos);
    const textAfter = text.slice(cursorPos);

    const lastSlash = textBefore.lastIndexOf('/');
    let newText = '';
    let newCursorPos = 0;
    const toInsert = item.insertText || item.template || (item.cmd + ' ');

    if (lastSlash !== -1) {
      const beforeSlash = textBefore.slice(0, lastSlash);
      newText = beforeSlash + toInsert + textAfter;
      newCursorPos = beforeSlash.length + toInsert.length;
    } else {
      newText = toInsert + textAfter;
      newCursorPos = toInsert.length;
    }

    textarea.value = newText;
    textarea.selectionStart = textarea.selectionEnd = newCursorPos;
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(textarea);
    closeSlashPopover();
    textarea.focus();
  }

  // Input typing detection & auto-resize (instant auto-raise at 120 FPS)
  let _typingRafId = null;
  textarea.addEventListener('input', () => {
    if (typeof autoResizeChatInput === 'function') autoResizeChatInput(textarea);
    if (_typingRafId) cancelAnimationFrame(_typingRafId);
    _typingRafId = requestAnimationFrame(() => {
      const cursorPos = textarea.selectionStart;
      const textBefore = textarea.value.slice(0, cursorPos);

      // Check for slash command at start or after whitespace
      const slashMatch = textBefore.match(/(?:^|\s)\/([a-zA-Z0-9_\-]*)$/);
      // Check for @ mention
      const atMatch = textBefore.match(/(?:^|\s)@([^\s]*)$/);

      if (slashMatch) {
        openSlashPopover(slashMatch[1]);
      } else if (atMatch) {
        openAtPopover(atMatch[1]);
      } else {
        closeSlashPopover();
        closeAtPopover();
      }
    });
  });

  // Keyboard navigation & Enter selection
  textarea.addEventListener('keydown', (e) => {
    if (isSlashOpen) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (slashItems.length > 0) {
          slashSelectedIdx = (slashSelectedIdx + 1) % slashItems.length;
          renderSlashItems();
          const sel = slashListEl.querySelector(`[data-idx="${slashSelectedIdx}"]`);
          if (sel) sel.scrollIntoView({ block: 'nearest' });
        }
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        if (slashItems.length > 0) {
          slashSelectedIdx = (slashSelectedIdx - 1 + slashItems.length) % slashItems.length;
          renderSlashItems();
          const sel = slashListEl.querySelector(`[data-idx="${slashSelectedIdx}"]`);
          if (sel) sel.scrollIntoView({ block: 'nearest' });
        }
        return;
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        if (slashItems.length > 0 && slashSelectedIdx >= 0 && slashSelectedIdx < slashItems.length) {
          e.preventDefault();
          insertSelectedSlashItem(slashItems[slashSelectedIdx]);
          return;
        }
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        closeSlashPopover();
        return;
      }
    }

    if (isAtOpen) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (atItems.length > 0) {
          atSelectedIdx = (atSelectedIdx + 1) % atItems.length;
          renderAtItems();
          const sel = atListEl.querySelector(`[data-idx="${atSelectedIdx}"]`);
          if (sel) sel.scrollIntoView({ block: 'nearest' });
        }
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        if (atItems.length > 0) {
          atSelectedIdx = (atSelectedIdx - 1 + atItems.length) % atItems.length;
          renderAtItems();
          const sel = atListEl.querySelector(`[data-idx="${atSelectedIdx}"]`);
          if (sel) sel.scrollIntoView({ block: 'nearest' });
        }
        return;
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        if (atItems.length > 0 && atSelectedIdx >= 0 && atSelectedIdx < atItems.length) {
          e.preventDefault();
          insertSelectedAtItem(atItems[atSelectedIdx]);
          return;
        }
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        closeAtPopover();
        return;
      }
    }

    // Send message on Enter without shift when popovers are closed
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendUserPrompt();
    }
  });

  // Click #btn-dock-attach button
  attachBtn?.addEventListener('click', (e) => {
    e.stopPropagation();
    textarea.focus();
    const cursorPos = textarea.selectionStart;
    const textBefore = textarea.value.slice(0, cursorPos);
    const match = textBefore.match(/(?:^|\s)@([^\s]*)$/);
    if (!match) {
      const needsSpace = textarea.value.length > 0 && !textarea.value.endsWith(' ');
      textarea.value = textarea.value + (needsSpace ? ' @' : '@');
      textarea.selectionStart = textarea.selectionEnd = textarea.value.length;
      openAtPopover('');
    } else {
      openAtPopover(match[1]);
    }
  });

  // Close popover when clicking outside
  document.addEventListener('click', (e) => {
    if (isAtOpen) {
      if (!atPopover?.contains(e.target) && !attachBtn?.contains(e.target)) {
        closeAtPopover();
      }
    }
    if (isSlashOpen) {
      if (!slashPopover?.contains(e.target)) {
        closeSlashPopover();
      }
    }
  });
}

