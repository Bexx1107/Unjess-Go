// -------------------------------------------------------------------------
// 10. REAL WORKSPACE TERMINAL ENGINE (/api/harness/exec)
// -------------------------------------------------------------------------
function initTerminal() {
  const drawer = document.getElementById('terminal-drawer');
  const input = document.getElementById('terminal-input');
  const output = document.getElementById('terminal-output');
  const btnToggle = document.getElementById('header-terminal-btn');
  const btnDockTerm = document.getElementById('btn-dock-terminal');
  const btnClose = document.getElementById('terminal-close-btn');

  function toggleTerm() {
    drawer.classList.toggle('hidden');
    if (!drawer.classList.contains('hidden')) {
      input.focus();
    }
  }

  btnToggle?.addEventListener('click', toggleTerm);
  btnDockTerm?.addEventListener('click', toggleTerm);
  btnClose?.addEventListener('click', () => drawer.classList.add('hidden'));

  input?.addEventListener('keydown', async (e) => {
    if (e.key === 'Enter') {
      const cmd = input.value.trim();
      input.value = '';
      if (!cmd) return;

      if (cmd === 'clear' || cmd === 'cls') {
        output.innerHTML = '';
        return;
      }

      const line = document.createElement('div');
      line.className = 'text-slate-200 font-semibold';
      line.innerHTML = `<span class="text-unjessEmerald font-bold">$</span> ${escapeHtml(cmd)}`;
      output.appendChild(line);

      const outDiv = document.createElement('div');
      outDiv.className = 'text-slate-400 whitespace-pre-wrap pl-3 border-l border-slate-700 my-1';
      outDiv.textContent = 'Running...';
      output.appendChild(outDiv);
      output.scrollTop = output.scrollHeight;

      try {
        const res = await fetch(`${API_BASE}/api/harness/exec`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ command: cmd, workspace: state.activeWorkspace })
        });
        if (res.ok) {
          const data = await res.json();
          outDiv.textContent = data.output || '(Completed with no output)';
          if (data.returncode && data.returncode !== 0) {
            outDiv.classList.add('text-red-300');
          }
          refreshWorkspaceFiles();
        } else {
          outDiv.textContent = `Error: HTTP ${res.status}`;
        }
      } catch (err) {
        outDiv.textContent = `Error: ${err.message}`;
      }
      output.scrollTop = output.scrollHeight;
    }
  });
}

// -------------------------------------------------------------------------
// 10b. DYNAMIC PROMPT INPUT AUTO-RESIZE (RAISES SMOOTHLY UP TO 240px)
// -------------------------------------------------------------------------
function autoResizeChatInput(el) {
  const textarea = el || document.getElementById('chat-input-textarea');
  if (!textarea) return;
  textarea.style.height = 'auto';
  const minHeight = 32;
  const maxHeight = 240;
  const scrollH = textarea.scrollHeight;
  const targetHeight = Math.min(Math.max(scrollH, minHeight), maxHeight);
  textarea.style.height = `${targetHeight}px`;
  textarea.style.overflowY = scrollH > maxHeight ? 'auto' : 'hidden';
}
window.autoResizeChatInput = autoResizeChatInput;

