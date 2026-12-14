// -------------------------------------------------------------------------
// ATTACHMENT PROCESSING (Images scaled to <= 2048px + Document extraction)
// -------------------------------------------------------------------------
async function processAndAttachFiles(fileList) {
  if (!fileList || fileList.length === 0) return;
  if (!state.pendingAttachments) state.pendingAttachments = [];

  for (let i = 0; i < fileList.length; i++) {
    const file = fileList[i];
    const isImg = (file.type && file.type.startsWith('image/')) || /\.(png|jpe?g|webp|gif|bmp|ico)$/i.test(file.name || '');
    if (isImg) {
      await new Promise((resolve) => {
        const reader = new FileReader();
        reader.onload = (e) => {
          const origDataUrl = e.target.result;
          const img = new Image();
          img.onload = () => {
            const MAX_DIM = 2048;
            let finalDataUrl = origDataUrl;
            if (img.width > MAX_DIM || img.height > MAX_DIM) {
              let w = img.width;
              let h = img.height;
              if (w > h) {
                h = Math.round((h * MAX_DIM) / w);
                w = MAX_DIM;
              } else {
                w = Math.round((w * MAX_DIM) / h);
                h = MAX_DIM;
              }
              const canvas = document.createElement('canvas');
              canvas.width = w;
              canvas.height = h;
              const ctx = canvas.getContext('2d');
              ctx.drawImage(img, 0, 0, w, h);
              finalDataUrl = canvas.toDataURL('image/jpeg', 0.88);
            }
            const b64 = finalDataUrl.includes('base64,') ? finalDataUrl.split('base64,')[1] : '';
            state.pendingAttachments.push({
              id: 'att_' + Date.now() + '_' + Math.random().toString(36).slice(2, 7),
              kind: 'image',
              name: file.name || 'image.png',
              mime_type: file.type || 'image/jpeg',
              size: Math.round(b64.length * 0.75),
              data_base64: b64,
              preview_url: finalDataUrl,
              text_content: '',
            });
            resolve();
          };
          img.onerror = () => {
            const b64 = origDataUrl.includes('base64,') ? origDataUrl.split('base64,')[1] : '';
            state.pendingAttachments.push({
              id: 'att_' + Date.now() + '_' + Math.random().toString(36).slice(2, 7),
              kind: 'image',
              name: file.name || 'image.png',
              mime_type: file.type || 'image/png',
              size: file.size,
              data_base64: b64,
              preview_url: origDataUrl,
              text_content: '',
            });
            resolve();
          };
          img.src = origDataUrl;
        };
        reader.readAsDataURL(file);
      });
    } else {
      // Document / file
      let b64 = '';
      await new Promise((resolve) => {
        const r = new FileReader();
        r.onload = (e) => {
          const res = e.target.result;
          b64 = res.includes('base64,') ? res.split('base64,')[1] : '';
          resolve();
        };
        r.onerror = () => resolve();
        r.readAsDataURL(file);
      });

      let textContent = '';
      const isTextExtension = /\.(txt|md|py|js|jsx|ts|tsx|json|csv|html|htm|css|rs|toml|yaml|yml|sh|bat|ps1|go|java|c|cpp|h|hpp|sql|env|ini|log|xml|svg)$/i.test(file.name || '');
      if (isTextExtension || file.size < 2 * 1024 * 1024) {
        try {
          textContent = await file.text();
        } catch (err) {
          textContent = '';
        }
      }

      state.pendingAttachments.push({
        id: 'att_' + Date.now() + '_' + Math.random().toString(36).slice(2, 7),
        kind: 'document',
        name: file.name || 'document.txt',
        mime_type: file.type || 'application/octet-stream',
        size: file.size,
        data_base64: b64,
        preview_url: '',
        text_content: textContent,
      });
    }
  }
  renderPendingAttachments();
}

function renderPendingAttachments() {
  const strip = document.getElementById('chat-attachments-strip');
  if (!strip) return;
  if (!state.pendingAttachments || state.pendingAttachments.length === 0) {
    strip.className = 'hidden flex-wrap gap-2 pb-2 mb-2 border-b border-white/5';
    strip.innerHTML = '';
    return;
  }
  strip.className = 'flex flex-wrap gap-2 pb-2 mb-2 border-b border-white/5';
  strip.innerHTML = state.pendingAttachments.map(att => {
    if (att.kind === 'image') {
      return `
        <div class="relative group rounded-lg overflow-hidden border border-white/10 bg-slate-900 w-14 h-14 flex items-center justify-center flex-shrink-0 shadow">
          <img src="${att.preview_url}" alt="${escapeHtml(att.name)}" class="w-full h-full object-cover" />
          <button onclick="removePendingAttachment('${att.id}')" type="button" class="absolute top-0.5 right-0.5 w-4 h-4 rounded-full bg-black/80 hover:bg-red-600 text-white flex items-center justify-center text-[10px] transition shadow" title="Remove image">
            &times;
          </button>
          <span class="absolute bottom-0 inset-x-0 bg-black/70 text-[9px] text-slate-300 truncate px-1 text-center font-mono">${escapeHtml(att.name.slice(0, 10))}</span>
        </div>
      `;
    } else {
      return `
        <div class="flex items-center space-x-1.5 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-white/10 text-xs font-mono text-slate-200 flex-shrink-0 group shadow">
          <i data-lucide="file-text" class="w-3.5 h-3.5 text-cyan-400"></i>
          <span class="max-w-[140px] truncate" title="${escapeHtml(att.name)}">${escapeHtml(att.name)}</span>
          <span class="text-slate-500 text-[10px]">(${formatBytes(att.size)})</span>
          <button onclick="removePendingAttachment('${att.id}')" type="button" class="ml-1 text-slate-400 hover:text-red-400 text-sm leading-none font-bold" title="Remove attachment">
            &times;
          </button>
        </div>
      `;
    }
  }).join('');
  lucide.createIcons();
}

function removePendingAttachment(id) {
  state.pendingAttachments = (state.pendingAttachments || []).filter(a => a.id !== id);
  renderPendingAttachments();
}

// Helper: Rich GitHub-Flavored Markdown renderer for Agent responses (tables, lists, code, links, blockquotes)
function formatInlineMarkdown(escapedLine) {
  let s = escapedLine;
  // Inline code spans (`code`)
  const codeSpans = [];
  s = s.replace(/`([^`\n]+)`/g, (_, code) => {
    const token = `\x00CODE_${codeSpans.length}\x00`;
    codeSpans.push(`<code class="px-1.5 py-0.5 rounded bg-zinc-900/90 text-sky-300 border border-white/10 font-mono text-[11px]">${code}</code>`);
    return token;
  });
  // Markdown links [label](url)
  s = s.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, label, rawUrl) => {
    const cleanUrl = rawUrl.replace(/&amp;/g, '&');
    if (cleanUrl.startsWith('file://')) {
      const localPath = decodeURIComponent(cleanUrl.replace(/^file:\/\/\/?/, '')).replace(/#L\d+(?:-L?\d+)?$/, '');
      return `<a href="javascript:void(0)" onclick="openFileInViewer('${localPath.replace(/\\/g, '/').replace(/'/g, "\\'")}')" class="inline-flex items-center space-x-1 px-1.5 py-0.2 rounded bg-sky-950/60 hover:bg-sky-900/70 text-sky-300 border border-sky-500/30 font-mono text-[11px] transition" title="${escapeHtml(localPath)}"><span>${label}</span></a>`;
    }
    if (/^https?:\/\//i.test(cleanUrl)) {
      return `<a href="${escapeHtml(cleanUrl)}" target="_blank" rel="noopener noreferrer" class="text-sky-400 hover:text-sky-300 underline underline-offset-2">${label}</a>`;
    }
    return `<span class="text-sky-300 font-mono">${label}</span>`;
  });
  // Bold + Italic
  s = s.replace(/\*\*\*([^*]+)\*\*\*/g, '<strong class="text-white font-semibold"><em>$1</em></strong>');
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong class="text-white font-semibold">$1</strong>');
  s = s.replace(/(^|[\s(])\*([^*\n]+)\*(?=[\s.,!?:;)]|$)/g, '$1<em class="text-slate-200 italic">$2</em>');
  // Restore inline code spans
  s = s.replace(/\x00CODE_(\d+)\x00/g, (_, idx) => codeSpans[Number(idx)] || '');
  return s;
}

function renderMarkdownBlockSegment(escapedSegment) {
  const lines = escapedSegment.replace(/\r\n/g, '\n').split('\n');
  const out = [];
  let i = 0;

  const isTableSeparator = (ln) => /^\s*\|?(?:\s*:?-{2,}:?\s*\|)+\s*(?::?-{2,}:?\s*\|?)?\s*$/.test(ln);
  const splitTableRow = (ln) => {
    let trimmed = ln.trim();
    if (trimmed.startsWith('|')) trimmed = trimmed.slice(1);
    if (trimmed.endsWith('|')) trimmed = trimmed.slice(0, -1);
    return trimmed.split('|').map(c => formatInlineMarkdown(c.trim()));
  };

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    // Blank line
    if (!trimmed) {
      i++;
      continue;
    }

    // Horizontal rule
    if (/^(?:---+|___+|\*\*\*+)$/.test(trimmed)) {
      out.push('<hr class="my-3 border-white/10" />');
      i++;
      continue;
    }

    // Headings (# to ####)
    const hMatch = line.match(/^\s*(#{1,4})\s+(.*)$/);
    if (hMatch) {
      const level = hMatch[1].length;
      const content = formatInlineMarkdown(hMatch[2].trim());
      if (level === 1) {
        out.push(`<h2 class="text-white font-bold text-base mt-3.5 mb-1.5">${content}</h2>`);
      } else if (level === 2) {
        out.push(`<h3 class="text-white font-bold text-sm mt-3.5 mb-1.5">${content}</h3>`);
      } else if (level === 3) {
        out.push(`<h4 class="text-white font-semibold text-xs mt-3 mb-1">${content}</h4>`);
      } else {
        out.push(`<h5 class="text-slate-200 font-semibold text-xs mt-2.5 mb-1">${content}</h5>`);
      }
      i++;
      continue;
    }

    // GitHub-Flavored Markdown Table
    if (trimmed.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(line);
      i += 2; // skip header + separator
      const rows = [];
      while (i < lines.length && lines[i].trim().includes('|') && lines[i].trim() !== '') {
        if (!isTableSeparator(lines[i])) {
          rows.push(splitTableRow(lines[i]));
        }
        i++;
      }
      const thHtml = headers.map(h => `<th class="px-2.5 py-1.5 font-semibold text-zinc-200 bg-zinc-900/90 border-b border-white/10">${h}</th>`).join('');
      const trHtml = rows.map(r => {
        const cells = headers.map((_, colIdx) => `<td class="px-2.5 py-1.5 text-slate-300 border-t border-white/5 align-top">${r[colIdx] !== undefined ? r[colIdx] : ''}</td>`).join('');
        return `<tr class="hover:bg-white/[0.02]">${cells}</tr>`;
      }).join('');
      out.push(`<div class="my-2.5 overflow-x-auto rounded-lg border border-white/10 bg-zinc-950/60"><table class="w-full text-left text-xs border-collapse"><thead><tr>${thHtml}</tr></thead><tbody>${trHtml}</tbody></table></div>`);
      continue;
    }

    // Blockquote (> ...)
    if (/^\s*&gt;\s?/.test(line)) {
      const qLines = [];
      while (i < lines.length && /^\s*&gt;\s?/.test(lines[i])) {
        qLines.push(formatInlineMarkdown(lines[i].replace(/^\s*&gt;\s?/, '')));
        i++;
      }
      out.push(`<blockquote class="my-2 pl-3 border-l-2 border-sky-500/50 text-slate-300 bg-sky-950/15 py-1.5 pr-2 rounded-r">${qLines.join('<br>')}</blockquote>`);
      continue;
    }

    // Unordered list (- or *)
    if (/^\s*[-*]\s+/.test(line)) {
      const items = [];
      while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
        const indent = (lines[i].match(/^(\s*)/)?.[1]?.length || 0) >= 2;
        const itemText = formatInlineMarkdown(lines[i].replace(/^\s*[-*]\s+/, ''));
        items.push(`<li class="${indent ? 'ml-8 list-[circle]' : 'ml-4 list-disc'} my-0.5 leading-relaxed">${itemText}</li>`);
        i++;
      }
      out.push(`<ul class="my-1.5 space-y-0.5">${items.join('')}</ul>`);
      continue;
    }

    // Ordered list (1. 2. ...)
    if (/^\s*\d+\.\s+/.test(line)) {
      const items = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        const m = lines[i].match(/^\s*(\d+)\.\s+(.*)$/);
        if (m) {
          items.push(`<li value="${m[1]}" class="ml-5 list-decimal my-1 leading-relaxed">${formatInlineMarkdown(m[2])}</li>`);
        }
        i++;
      }
      out.push(`<ol class="my-1.5 space-y-0.5">${items.join('')}</ol>`);
      continue;
    }

    // Standard paragraph (collect consecutive non-special lines)
    const pLines = [];
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !/^(?:---+|___+|\*\*\*+)$/.test(lines[i].trim()) &&
      !/^\s*#{1,4}\s+/.test(lines[i]) &&
      !/^\s*&gt;\s?/.test(lines[i]) &&
      !/^\s*[-*]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i]) &&
      !(lines[i].trim().includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1]))
    ) {
      pLines.push(formatInlineMarkdown(lines[i]));
      i++;
    }
    if (pLines.length > 0) {
      out.push(`<p class="my-1.5 leading-relaxed">${pLines.join('<br>')}</p>`);
    }
  }

  return out.join('');
}

window._unjessWidgetStore = window._unjessWidgetStore || new Map();

if (!window._unjessWidgetResizeBound) {
  window._unjessWidgetResizeBound = true;
  window.addEventListener('message', (ev) => {
    const data = ev && ev.data;
    if (!data || data.type !== 'unjess-widget-resize' || !data.id) return;
    const iframe = document.querySelector(`iframe[data-widget-id="${CSS.escape(String(data.id))}"]`);
    if (!iframe) return;
    const nextH = Math.max(120, Math.min(760, Number(data.height) || 320));
    if (Math.abs((parseInt(iframe.style.height, 10) || 0) - nextH) > 4) {
      iframe.style.height = nextH + 'px';
    }
  });
}

function hashWidgetString(str) {
  let h = 2166136261;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return (h >>> 0).toString(36);
}

function buildWidgetSrcdoc(rawHtml, widgetId) {
  const safeId = String(widgetId || '').replace(/[^a-zA-Z0-9_-]/g, '');
  const hasFullDoc = /<\s*html[\s>]/i.test(rawHtml) || /<!doctype\s+html/i.test(rawHtml);
  const baseStyles = `
    <style>
      *, *::before, *::after { box-sizing: border-box; }
      :root { color-scheme: dark; }
      html, body {
        margin: 0;
        padding: 14px;
        background: #09090b;
        color: #e4e4e7;
        font-family: Inter, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
        font-size: 13px;
        line-height: 1.55;
        overflow-x: auto;
      }
      a { color: #7dd3fc; }
      table { width: 100%; border-collapse: collapse; font-size: 12px; }
      th, td { padding: 7px 10px; border-bottom: 1px solid rgba(255,255,255,0.08); text-align: left; }
      th { background: rgba(255,255,255,0.04); color: #fafafa; font-weight: 600; }
      tr:hover td { background: rgba(255,255,255,0.025); }
      button, input, select {
        font-family: inherit;
        background: #18181b;
        color: #f4f4f5;
        border: 1px solid rgba(255,255,255,0.14);
        border-radius: 6px;
        padding: 5px 10px;
        font-size: 12px;
      }
      button { cursor: pointer; }
      button:hover { background: #27272a; border-color: rgba(125,211,252,0.45); }
      ::-webkit-scrollbar { width: 5px; height: 5px; }
      ::-webkit-scrollbar-thumb { background: rgba(255,255,255,0.15); border-radius: 9999px; }
    </style>
  `;
  const resizeScript = `
    <script>
      (function(){
        var id = "${safeId}";
        function notify(){
          try {
            var h = Math.max(document.body ? document.body.scrollHeight : 0, document.documentElement ? document.documentElement.scrollHeight : 0);
            if (h > 0 && window.parent) {
              window.parent.postMessage({ type: "unjess-widget-resize", id: id, height: h + 8 }, "*");
            }
          } catch(e){}
        }
        window.addEventListener("load", notify);
        if (typeof ResizeObserver !== "undefined") {
          new ResizeObserver(notify).observe(document.documentElement);
        }
        setTimeout(notify, 60);
        setTimeout(notify, 300);
      })();
    <\/script>
  `;
  if (hasFullDoc) {
    if (/<\/body>/i.test(rawHtml)) {
      return rawHtml.replace(/<\/body>/i, resizeScript + '</body>');
    }
    return rawHtml + resizeScript;
  }
  return `<!DOCTYPE html><html lang="en" class="dark"><head><meta charset="UTF-8">${baseStyles}</head><body>${rawHtml}${resizeScript}</body></html>`;
}

function buildWidgetCardHtml(title, rawHtml, initialHeight, widgetId) {
  const cleanTitle = String(title || 'Interactive UI').trim() || 'Interactive UI';
  const id = widgetId || ('w_' + hashWidgetString(cleanTitle + '\n' + rawHtml));
  const existing = window._unjessWidgetStore.get(id);
  if (!existing || !existing.rawLen || rawHtml.length >= existing.rawLen) {
    const srcdoc = buildWidgetSrcdoc(rawHtml, id);
    if (existing && existing.blobUrl) {
      try { URL.revokeObjectURL(existing.blobUrl); } catch (_) {}
    }
    window._unjessWidgetStore.set(id, { title: cleanTitle, srcdoc, rawLen: rawHtml.length });
  }
  const h = Math.max(140, Math.min(720, Number(initialHeight) || 300));
  return `
    <div class="my-2.5 rounded-xl border border-sky-500/20 bg-[#0b0b0e] overflow-hidden shadow-lg" data-widget-card="${escapeHtml(id)}">
      <div class="px-3 py-1.5 bg-zinc-900/90 border-b border-white/10 flex items-center justify-between text-[11px] font-mono">
        <div class="flex items-center space-x-2 min-w-0">
          <span class="w-2 h-2 rounded-full bg-sky-400 flex-shrink-0"></span>
          <span class="text-zinc-100 font-semibold truncate">${escapeHtml(cleanTitle)}</span>
          <span class="px-1.5 py-0.2 rounded bg-sky-950/70 text-sky-300 border border-sky-500/30 text-[9.5px]">UI Widget</span>
        </div>
        <div class="flex items-center space-x-1.5 flex-shrink-0">
          <button type="button" onclick="openWidgetPopout('${escapeHtml(id)}')" class="px-1.5 py-0.5 rounded text-zinc-400 hover:text-white hover:bg-white/10 transition text-[10px]" title="Open widget in new window">Popout</button>
        </div>
      </div>
      <iframe
        data-widget-id="${escapeHtml(id)}"
        sandbox="allow-scripts"
        class="w-full border-0 bg-[#09090b] block"
        style="height: ${h}px;"
      ></iframe>
    </div>
  `;
}

function openWidgetPopout(widgetId) {
  const entry = window._unjessWidgetStore && window._unjessWidgetStore.get(widgetId);
  if (!entry) return;
  const win = window.open('', '_blank', 'width=960,height=720');
  if (win) {
    win.document.open();
    win.document.write(entry.srcdoc);
    win.document.close();
  }
}

function toggleCodeBlockCollapse(btn) {
  const card = btn.closest('.md-code-card');
  if (!card) return;
  const pre = card.querySelector('pre');
  if (!pre) return;
  const collapsed = pre.classList.toggle('max-h-40');
  pre.classList.toggle('overflow-y-hidden', collapsed);
  btn.textContent = collapsed ? 'Expand' : 'Collapse';
}

function copyCodeCardText(btn) {
  const card = btn.closest('.md-code-card');
  const codeEl = card && card.querySelector('pre code');
  if (!codeEl) return;
  copyTextToClipboard(codeEl.textContent || '');
  const prev = btn.textContent;
  btn.textContent = 'Copied!';
  setTimeout(() => { btn.textContent = prev || 'Copy'; }, 1400);
}

function hydrateRichContent(rootEl) {
  if (!rootEl) return;
  rootEl.querySelectorAll('iframe[data-widget-id]').forEach((iframe) => {
    const id = iframe.getAttribute('data-widget-id');
    if (!id || iframe.dataset.widgetHydrated === id) return;
    const entry = window._unjessWidgetStore && window._unjessWidgetStore.get(id);
    if (entry && entry.srcdoc) {
      iframe.dataset.widgetHydrated = id;
      if (!entry.blobUrl) {
        entry.blobUrl = URL.createObjectURL(new Blob([entry.srcdoc], { type: 'text/html;charset=utf-8' }));
      }
      requestAnimationFrame(() => {
        if (iframe.isConnected) {
          iframe.src = entry.blobUrl;
        }
      });
    }
  });
  if (typeof mermaid !== 'undefined') {
    const pending = rootEl.querySelectorAll('.mermaid-pending');
    if (pending.length > 0) {
      try {
        if (!window._unjessMermaidInit) {
          window._unjessMermaidInit = true;
          mermaid.initialize({ startOnLoad: false, theme: 'dark', securityLevel: 'strict' });
        }
        pending.forEach((el) => { el.classList.remove('mermaid-pending'); el.classList.add('mermaid'); });
        mermaid.run({ nodes: pending }).catch(() => {});
      } catch (e) {}
    }
  }
}

function enhanceMarkdownHtml(rawHtml) {
  const container = document.createElement('div');
  container.innerHTML = rawHtml;

  // 1. Links: file:// opens in viewer, http(s):// opens in new tab
  container.querySelectorAll('a').forEach((a) => {
    const href = a.getAttribute('href') || '';
    if (href.startsWith('file://')) {
      const localPath = decodeURIComponent(href.replace(/^file:\/\/\/?/, '')).replace(/#L\d+(?:-L?\d+)?$/, '');
      a.setAttribute('href', 'javascript:void(0)');
      a.setAttribute('onclick', `openFileInViewer('${localPath.replace(/\\/g, '/').replace(/'/g, "\\'")}')`);
      a.className = 'inline-flex items-center space-x-1 px-1.5 py-0.2 rounded bg-sky-950/60 hover:bg-sky-900/70 text-sky-300 border border-sky-500/30 font-mono text-[11px] transition no-underline';
      a.title = localPath;
    } else if (/^https?:\/\//i.test(href)) {
      a.setAttribute('target', '_blank');
      a.setAttribute('rel', 'noopener noreferrer');
      a.className = 'text-sky-400 hover:text-sky-300 underline underline-offset-2';
    }
  });

  // 2. GitHub-style Callout Alerts (> [!NOTE], [!TIP], [!IMPORTANT], [!WARNING], [!CAUTION])
  const alertStyles = {
    NOTE: { border: 'border-sky-500/50', bg: 'bg-sky-950/20', text: 'text-sky-300', label: 'Note' },
    TIP: { border: 'border-emerald-500/50', bg: 'bg-emerald-950/20', text: 'text-emerald-300', label: 'Tip' },
    IMPORTANT: { border: 'border-purple-500/50', bg: 'bg-purple-950/20', text: 'text-purple-300', label: 'Important' },
    WARNING: { border: 'border-amber-500/50', bg: 'bg-amber-950/20', text: 'text-amber-300', label: 'Warning' },
    CAUTION: { border: 'border-red-500/50', bg: 'bg-red-950/20', text: 'text-red-300', label: 'Caution' },
  };
  container.querySelectorAll('blockquote').forEach((bq) => {
    const firstP = bq.querySelector('p');
    if (!firstP) return;
    const m = (firstP.innerHTML || '').match(/^\s*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(?:<br\s*\/?>)?\s*/i);
    if (!m) return;
    const kind = m[1].toUpperCase();
    const st = alertStyles[kind] || alertStyles.NOTE;
    firstP.innerHTML = firstP.innerHTML.slice(m[0].length);
    bq.className = `my-2.5 px-3.5 py-2.5 rounded-r-lg border-l-[3px] ${st.border} ${st.bg} text-slate-200`;
    const badge = document.createElement('div');
    badge.className = `text-[11px] font-semibold uppercase tracking-wider mb-1 ${st.text}`;
    badge.textContent = st.label;
    bq.insertBefore(badge, bq.firstChild);
  });

  // 3. Wrap tables in responsive scroll card
  container.querySelectorAll('table').forEach((tbl) => {
    if (tbl.parentElement && tbl.parentElement.classList.contains('md-table-wrap')) return;
    const wrap = document.createElement('div');
    wrap.className = 'md-table-wrap my-2.5 overflow-x-auto rounded-lg border border-white/10 bg-zinc-950/70';
    tbl.parentNode.insertBefore(wrap, tbl);
    wrap.appendChild(tbl);
  });

  // 4. Upgrade <pre><code> with highlight.js, Copy button, and Collapse for long blocks
  container.querySelectorAll('pre').forEach((pre) => {
    const codeEl = pre.querySelector('code');
    const rawCode = codeEl ? codeEl.textContent || '' : pre.textContent || '';
    const langClass = codeEl ? (codeEl.className.match(/language-([a-zA-Z0-9_+-]+)/) || [])[1] || '' : '';
    if (codeEl && typeof hljs !== 'undefined') {
      try { hljs.highlightElement(codeEl); } catch (e) {}
    }
    const lineCount = rawCode.split('\n').length;
    const isLong = lineCount > 16;
    const card = document.createElement('div');
    card.className = 'md-code-card my-2.5 rounded-lg overflow-hidden border border-white/10 bg-[#09090b]';
    const header = document.createElement('div');
    header.className = 'px-3 py-1 bg-zinc-900/90 border-b border-white/5 flex items-center justify-between text-[10px] font-mono text-zinc-400';
    header.innerHTML = `
      <span>${escapeHtml(langClass || 'code')}${isLong ? ` <span class="text-zinc-600">(${lineCount} lines)</span>` : ''}</span>
      <div class="flex items-center space-x-1.5">
        ${isLong ? `<button type="button" onclick="toggleCodeBlockCollapse(this)" class="hover:text-white px-1.5 py-0.5 rounded hover:bg-white/10 transition">Collapse</button>` : ''}
        <button type="button" onclick="copyCodeCardText(this)" class="hover:text-white px-1.5 py-0.5 rounded hover:bg-white/10 transition">Copy</button>
      </div>
    `;
    pre.className = '!my-0 !border-0 !rounded-none p-3 overflow-x-auto text-[11.5px] font-mono text-zinc-200';
    pre.parentNode.insertBefore(card, pre);
    card.appendChild(header);
    card.appendChild(pre);
  });

  return container.innerHTML;
}

function renderMarkdownText(md) {
  if (!md) return '';
  const raw = String(md);
  const specialBlocks = [];

  // Extract ```widget / ```html-widget / ```ui and ```mermaid blocks before Markdown parsing
  const tokenized = raw.replace(/```(widget|html-widget|ui|mermaid)\r?\n([\s\S]*?)```/gi, (_, kind, body) => {
    const idx = specialBlocks.length;
    const k = kind.toLowerCase();
    if (k === 'mermaid') {
      specialBlocks.push(`<div class="my-2.5 p-3 rounded-xl border border-white/10 bg-[#09090b] overflow-x-auto"><div class="mermaid-pending">${escapeHtml(body.trim())}</div></div>`);
    } else {
      specialBlocks.push(buildWidgetCardHtml('Interactive UI', body.trim(), 300));
    }
    return `\n\nUNJESS_SPECIAL_BLOCK_${idx}_END\n\n`;
  });

  let renderedHtml = '';
  if (typeof marked !== 'undefined' && typeof DOMPurify !== 'undefined') {
    try {
      const parsed = marked.parse(tokenized, { gfm: true, breaks: true });
      const clean = DOMPurify.sanitize(parsed, {
        ADD_ATTR: ['target', 'rel'],
        FORBID_TAGS: ['style', 'script', 'iframe', 'object', 'embed'],
      });
      renderedHtml = enhanceMarkdownHtml(clean);
    } catch (e) {
      renderedHtml = '';
    }
  }

  if (!renderedHtml) {
    // Offline / fallback path using built-in safe renderer
    let html = escapeHtml(tokenized);
    const codeBlocks = [];
    html = html.replace(/```([a-zA-Z0-9_+-]*)\r?\n([\s\S]*?)```/g, (_, lang, code) => {
      const token = `\x00PRE_${codeBlocks.length}\x00`;
      const langBadge = `<div class="px-2.5 py-1 text-[10px] font-mono text-zinc-400 bg-zinc-900/90 border-b border-white/5 flex items-center justify-between"><span>${lang || 'code'}</span><button type="button" onclick="copyCodeCardText(this)" class="hover:text-white px-1.5 py-0.5 rounded hover:bg-white/10 transition">Copy</button></div>`;
      codeBlocks.push(`<div class="md-code-card my-2 rounded-lg overflow-hidden border border-white/10 bg-zinc-950/90">${langBadge}<pre class="!my-0 !border-0 !rounded-none p-2.5 overflow-x-auto text-[11px] font-mono text-zinc-200"><code>${code.trim()}</code></pre></div>`);
      return token;
    });
    const segments = html.split(/(\x00PRE_\d+\x00)/g);
    renderedHtml = segments.map(seg => {
      const m = seg.match(/^\x00PRE_(\d+)\x00$/);
      if (m) return codeBlocks[Number(m[1])] || '';
      return renderMarkdownBlockSegment(seg);
    }).join('');
  }

  // Restore special widget / mermaid blocks
  renderedHtml = renderedHtml.replace(/(?:<p>\s*)?UNJESS_SPECIAL_BLOCK_(\d+)_END(?:\s*<\/p>)?/g, (_, idx) => {
    return specialBlocks[Number(idx)] || '';
  });

  return renderedHtml;
}

function formatRelativeTime(ts) {
  if (!ts) return 'now';
  let sec = typeof ts === 'number' ? ts : (Date.parse(ts) / 1000);
  if (sec > 1e11) sec = sec / 1000;
  const diff = Math.max(0, Math.floor(Date.now() / 1000 - sec));
  if (isNaN(diff)) return 'now';
  if (diff < 60) return 'now';
  if (diff < 3600) return `${Math.floor(diff / 60)}m`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h`;
  if (diff < 2592000) return `${Math.floor(diff / 86400)}d`;
  return `${Math.floor(diff / 2592000)}mo`;
}

function getActiveConversation() {
  let conv = state.conversations.find(c => c.id === state.activeConvId);
  if (!conv && state.conversations.length > 0) {
    conv = state.conversations[0];
    state.activeConvId = conv.id;
  }
  return conv;
}

