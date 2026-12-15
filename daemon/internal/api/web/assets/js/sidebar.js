// -------------------------------------------------------------------------
// 1b. RESPONSIVE SIDEBAR & DRAWER MANAGEMENT (Mobile + Desktop Collapsible)
// -------------------------------------------------------------------------
function toggleLeftSidebar(forceState) {
  if (typeof forceState === 'boolean') {
    state.leftSidebarOpen = forceState;
  } else {
    state.leftSidebarOpen = !state.leftSidebarOpen;
  }
  if (window.innerWidth < 1024 && state.leftSidebarOpen) {
    state.rightInspectorOpen = false;
  }
  syncResponsiveSidebars();
}

function toggleRightInspector(forceState) {
  if (typeof forceState === 'boolean') {
    state.rightInspectorOpen = forceState;
  } else {
    state.rightInspectorOpen = !state.rightInspectorOpen;
  }
  if (window.innerWidth < 1024 && state.rightInspectorOpen) {
    state.leftSidebarOpen = false;
  }
  syncResponsiveSidebars();
}

function closeMobileDrawers() {
  if (window.innerWidth < 1024) {
    state.leftSidebarOpen = false;
    state.rightInspectorOpen = false;
    syncResponsiveSidebars();
  }
}

function syncResponsiveSidebars() {
  syncViewportHeight();
  const isMobile = window.innerWidth < 1024;
  const leftSidebar = document.getElementById('left-sidebar');
  const rightInspector = document.getElementById('right-inspector');
  const backdrop = document.getElementById('mobile-sidebar-backdrop');
  const subagentPanel = document.getElementById('subagent-split-panel');
  const chatMain = document.getElementById('chat-main-column');

  const btnLeft = document.getElementById('btn-toggle-left-sidebar');
  const btnRight = document.getElementById('btn-toggle-right-inspector');

  const leftResizer = document.getElementById('left-sidebar-resizer');
  const rightResizer = document.getElementById('right-inspector-resizer');

  if (btnLeft) {
    btnLeft.classList.toggle('text-white', !!state.leftSidebarOpen);
    btnLeft.classList.toggle('bg-white/10', !!state.leftSidebarOpen);
    btnLeft.classList.toggle('border-white/15', !!state.leftSidebarOpen);
  }
  if (btnRight) {
    btnRight.classList.toggle('text-white', !!state.rightInspectorOpen);
    btnRight.classList.toggle('bg-white/10', !!state.rightInspectorOpen);
    btnRight.classList.toggle('border-white/15', !!state.rightInspectorOpen);
  }

  if (isMobile) {
    // Mobile Mode (< 1024px)
    if (leftSidebar) {
      leftSidebar.style.width = '';
      if (state.leftSidebarOpen) {
        leftSidebar.className = 'fixed inset-y-0 left-0 z-50 w-72 max-w-[85vw] bg-unjessSidebar border-r border-unjessBorder shadow-2xl flex flex-col select-none';
      } else {
        leftSidebar.className = 'hidden';
      }
    }

    if (rightInspector) {
      rightInspector.style.width = '';
      if (state.rightInspectorOpen) {
        rightInspector.className = 'fixed inset-y-0 right-0 z-50 w-80 max-w-[90vw] bg-unjessSidebar border-l border-unjessBorder shadow-2xl flex flex-col overflow-hidden text-xs';
      } else {
        rightInspector.className = 'hidden';
      }
    }

    if (leftResizer) leftResizer.style.display = 'none';
    if (rightResizer) rightResizer.style.display = 'none';

    if (backdrop) {
      if (state.leftSidebarOpen || state.rightInspectorOpen) {
        backdrop.classList.remove('hidden');
      } else {
        backdrop.classList.add('hidden');
      }
    }

    if (subagentPanel) {
      if (state.isSubagentSplitOpen) {
        subagentPanel.className = 'fixed inset-0 z-50 w-full bg-[#080809] flex flex-row overflow-hidden select-none';
      } else {
        subagentPanel.className = 'hidden';
      }
    }
  } else {
    // Desktop Mode (>= 1024px)
    if (backdrop) {
      backdrop.classList.add('hidden');
    }

    if (leftSidebar) {
      if (state.leftSidebarOpen) {
        leftSidebar.className = 'bg-unjessSidebar border-r border-unjessBorder flex flex-col flex-shrink-0 select-none';
        leftSidebar.style.width = (state.leftSidebarWidth || 245) + 'px';
      } else {
        leftSidebar.className = 'hidden';
        leftSidebar.style.width = '';
      }
    }

    if (rightInspector) {
      if (state.isSubagentSplitOpen || !state.rightInspectorOpen) {
        rightInspector.className = 'hidden';
        rightInspector.style.width = '';
      } else {
        rightInspector.className = 'bg-unjessSidebar border-l border-unjessBorder flex flex-col flex-shrink-0 overflow-hidden text-xs';
        const leftW = state.leftSidebarOpen ? (state.leftSidebarWidth || 245) : 0;
        const maxRightWidth = Math.max(550, Math.min(window.innerWidth - leftW - 300, Math.floor(window.innerWidth * 0.85)));
        const clampedRight = Math.max(220, Math.min(state.rightInspectorWidth || 340, maxRightWidth));
        rightInspector.style.width = clampedRight + 'px';
      }
    }

    if (leftResizer) {
      leftResizer.style.display = state.leftSidebarOpen ? 'block' : 'none';
    }
    if (rightResizer) {
      rightResizer.style.display = (state.rightInspectorOpen && !state.isSubagentSplitOpen) ? 'block' : 'none';
    }

    if (subagentPanel) {
      if (state.isSubagentSplitOpen) {
        subagentPanel.className = 'flex-1 border-l border-unjessBorder bg-[#080809] flex flex-row overflow-hidden select-none z-10';
        if (chatMain) {
          if (state.isSubagentFullView) {
            chatMain.classList.add('hidden');
          } else {
            chatMain.classList.remove('hidden');
          }
        }
      } else {
        subagentPanel.className = 'hidden';
        if (chatMain) chatMain.classList.remove('hidden');
      }
    }
  }

  if (window.lucide && typeof window.lucide.createIcons === 'function') {
    if (!window.lucide.__unjessOptimized) {
      const _origCreateIcons = window.lucide.createIcons.bind(window.lucide);
      window.lucide.createIcons = function(opts) {
        const root = (opts && opts.root) ? opts.root : document;
        // Short-circuit in <0.1ms when there are no unrendered [data-lucide] icons in scope
        if (root && typeof root.querySelector === 'function' && !root.querySelector('[data-lucide]')) {
          return;
        }
        return _origCreateIcons(opts);
      };
      window.lucide.__unjessOptimized = true;
    }
    window.lucide.createIcons();
  }
  if (typeof syncNativeBrowserBounds === 'function') {
    requestAnimationFrame(syncNativeBrowserBounds);
  }
}

// Draggable sidepanel resizers for left sidebar and right inspector
function initSidepanelResizers() {
  const leftResizer = document.getElementById('left-sidebar-resizer');
  const rightResizer = document.getElementById('right-inspector-resizer');
  const leftSidebar = document.getElementById('left-sidebar');
  const rightInspector = document.getElementById('right-inspector');

  if (leftResizer && leftSidebar) {
    let isDragging = false;
    let startX = 0;
    let startWidth = 0;

    leftResizer.addEventListener('mousedown', (e) => {
      if (window.innerWidth < 1024) return;
      isDragging = true;
      startX = e.clientX;
      startWidth = leftSidebar.getBoundingClientRect().width;
      document.body.style.userSelect = 'none';
      document.body.style.cursor = 'col-resize';
      leftResizer.classList.add('bg-zinc-500');
      e.preventDefault();
    });

    window.addEventListener('mousemove', (e) => {
      if (!isDragging) return;
      const deltaX = e.clientX - startX;
      let newWidth = Math.round(startWidth + deltaX);
      if (newWidth < 160) newWidth = 160;
      if (newWidth > 480) newWidth = 480;
      state.leftSidebarWidth = newWidth;
      leftSidebar.style.width = newWidth + 'px';
    });

    window.addEventListener('mouseup', () => {
      if (isDragging) {
        isDragging = false;
        document.body.style.userSelect = '';
        document.body.style.cursor = '';
        leftResizer.classList.remove('bg-zinc-500');
        localStorage.setItem('unjess_left_sidebar_width', state.leftSidebarWidth);
      }
    });
  }

  if (rightResizer && rightInspector) {
    let isDragging = false;
    let startX = 0;
    let startWidth = 0;

    const onPointerDown = (e) => {
      if (window.innerWidth < 1024) return;
      isDragging = true;
      startX = e.clientX;
      startWidth = rightInspector.getBoundingClientRect().width;
      document.body.style.userSelect = 'none';
      document.body.style.cursor = 'col-resize';
      rightResizer.classList.add('bg-zinc-500');
      if (typeof rightResizer.setPointerCapture === 'function' && e.pointerId !== undefined) {
        try { rightResizer.setPointerCapture(e.pointerId); } catch (_) {}
      }
      e.preventDefault();
    };

    const onPointerMove = (e) => {
      if (!isDragging) return;
      const deltaX = e.clientX - startX;
      let newWidth = Math.round(startWidth - deltaX);
      const leftW = (state.leftSidebarOpen && leftSidebar) ? leftSidebar.getBoundingClientRect().width : 0;
      const maxRightWidth = Math.max(550, Math.min(window.innerWidth - leftW - 300, Math.floor(window.innerWidth * 0.85)));
      if (newWidth < 220) newWidth = 220;
      if (newWidth > maxRightWidth) newWidth = maxRightWidth;
      state.rightInspectorWidth = newWidth;
      rightInspector.style.width = newWidth + 'px';
      if (typeof syncNativeBrowserBounds === 'function') {
        syncNativeBrowserBounds();
      }
    };

    const onPointerUp = (e) => {
      if (isDragging) {
        isDragging = false;
        document.body.style.userSelect = '';
        document.body.style.cursor = '';
        rightResizer.classList.remove('bg-zinc-500');
        if (typeof rightResizer.releasePointerCapture === 'function' && e && e.pointerId !== undefined) {
          try { rightResizer.releasePointerCapture(e.pointerId); } catch (_) {}
        }
        localStorage.setItem('unjess_right_inspector_width', state.rightInspectorWidth);
        if (typeof syncNativeBrowserBounds === 'function') {
          syncNativeBrowserBounds();
        }
      }
    };

    rightResizer.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('pointermove', onPointerMove);
    window.addEventListener('pointerup', onPointerUp);
    window.addEventListener('pointercancel', onPointerUp);
  }
}

window.toggleLeftSidebar = toggleLeftSidebar;
window.toggleRightInspector = toggleRightInspector;
window.closeMobileDrawers = closeMobileDrawers;
window.syncResponsiveSidebars = syncResponsiveSidebars;

// Helper: Escape HTML safely
function escapeHtml(str) {
  return String(str || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

// Helper: Format byte counts cleanly
function formatBytes(bytes) {
  if (!bytes || bytes === 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB'];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  return parseFloat((bytes / Math.pow(k, i)).toFixed(1)) + ' ' + sizes[i];
}

