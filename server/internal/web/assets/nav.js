// Sidebar menus and confirmations. The admin Content-Security-Policy forbids
// inline handlers, so behaviour attaches here by delegation. Without
// JavaScript, menus still open as centred popovers and deletes go through
// without a confirmation.
(() => {
  const edge = 8;
  const gap = 4;

  // Place a menu under the button that opened it, right-aligned with it.
  // Setting the right edge needs no measurement, so the menu never flashes in
  // the wrong place; it flips above the button once it is shown, if needed.
  document.addEventListener('beforetoggle', event => {
    const menu = event.target;
    if (!(menu instanceof HTMLElement) || !menu.classList.contains('admin-nav-menu') || event.newState !== 'open') return;
    const button = document.querySelector(`[popovertarget="${CSS.escape(menu.id)}"]`);
    if (!button) return;
    const anchor = button.getBoundingClientRect();
    Object.assign(menu.style, {
      margin: '0',
      inset: 'auto',
      top: `${anchor.bottom + gap}px`,
      right: `${Math.max(edge, document.documentElement.clientWidth - anchor.right)}px`,
    });
    menu.dataset.anchorTop = String(anchor.top);
  }, true);

  document.addEventListener('toggle', event => {
    const menu = event.target;
    if (!(menu instanceof HTMLElement) || !menu.classList.contains('admin-nav-menu') || event.newState !== 'open') return;
    const bottom = menu.getBoundingClientRect().bottom;
    if (bottom > window.innerHeight - edge) {
      const top = Number(menu.dataset.anchorTop) - gap - menu.offsetHeight;
      menu.style.top = `${Math.max(edge, top)}px`;
    }
    menu.querySelector('[role="menuitem"]')?.focus();
  }, true);

  // Fold a project's sessions. The folded projects go in a cookie, so the
  // server renders the next page the same way without a flash.
  const foldedCookie = 'mobius_nav_folded';
  document.addEventListener('click', event => {
    const toggle = event.target.closest?.('[data-fold]');
    if (!toggle) return;
    const list = document.getElementById(toggle.getAttribute('aria-controls'));
    if (!list) return;
    const open = toggle.getAttribute('aria-expanded') !== 'true';
    toggle.setAttribute('aria-expanded', String(open));
    toggle.title = open ? 'Hide sessions' : 'Show sessions';
    list.hidden = !open;
    const folded = Array.from(document.querySelectorAll('[data-fold][aria-expanded="false"]'), t => t.dataset.fold);
    document.cookie = folded.length
      ? `${foldedCookie}=${folded.join('.')}; path=/web; max-age=31536000; samesite=lax`
      : `${foldedCookie}=; path=/web; max-age=0; samesite=lax`;
  });

  // Fold the sidebar to a rail of icons on wide screens. The state goes in a
  // cookie, so the server renders the next page the same way.
  const sidebarCookie = 'mobius_sidebar';
  function toggleSidebar() {
    const shell = document.querySelector('.admin-shell');
    const toggle = document.querySelector('[data-sidebar-toggle]');
    if (!shell || !toggle) return;
    const collapsed = shell.dataset.sidebar !== 'collapsed';
    if (collapsed) {
      shell.dataset.sidebar = 'collapsed';
    } else {
      delete shell.dataset.sidebar;
    }
    const label = collapsed ? 'Expand sidebar' : 'Collapse sidebar';
    toggle.setAttribute('aria-expanded', String(!collapsed));
    toggle.setAttribute('aria-label', label);
    toggle.title = `${label} (Ctrl+B)`;
    document.cookie = collapsed
      ? `${sidebarCookie}=collapsed; path=/web; max-age=31536000; samesite=lax`
      : `${sidebarCookie}=; path=/web; max-age=0; samesite=lax`;
  }

  document.addEventListener('click', event => {
    if (event.target.closest?.('[data-sidebar-toggle]')) toggleSidebar();
  });

  // Ctrl+B or Cmd+B, except while typing: the terminal and text fields keep
  // the shortcut for themselves.
  document.addEventListener('keydown', event => {
    if (event.key.toLowerCase() !== 'b' || !(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) return;
    const target = event.target;
    if (target instanceof HTMLElement && target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), .xterm')) return;
    if (!window.matchMedia('(min-width: 48rem)').matches) return;
    event.preventDefault();
    toggleSidebar();
  });

  // Rename a session in the shared dialog. Each rename button carries its
  // form action and the current title.
  const renameDialog = document.getElementById('rename-session-dialog');
  if (renameDialog instanceof HTMLDialogElement) {
    const form = renameDialog.querySelector('[data-rename-form]');
    const input = renameDialog.querySelector('[data-rename-input]');
    document.addEventListener('click', event => {
      const button = event.target.closest?.('[data-rename-action]');
      if (button) {
        form.action = button.dataset.renameAction;
        input.value = button.dataset.renameTitle ?? '';
        renameDialog.showModal();
        input.select();
        return;
      }
      if (event.target.closest?.('[data-rename-cancel]') || event.target === renameDialog) {
        renameDialog.close();
      }
    });
  }

  // Ask before a destructive action.
  document.addEventListener('submit', event => {
    const form = event.target;
    const message = form instanceof HTMLFormElement ? form.dataset.confirm : undefined;
    if (message && !window.confirm(message)) event.preventDefault();
  });

  // Star or unstar a session in place and pin/unpin it in the sidebar.
  // Without JavaScript, the same form submits normally and redirects back.
  function syncStarUI(sessionID, projectID, starred) {
    const state = String(starred);
    const next = String(!starred);
    const selector = `[data-star-form][data-session-id="${CSS.escape(sessionID)}"]`;
    document.querySelectorAll(selector).forEach(form => {
      const input = form.querySelector('input[name="starred"]');
      if (input) input.value = next;
      const headerBtn = form.querySelector('.session-star-button');
      if (headerBtn) {
        headerBtn.dataset.starred = state;
        headerBtn.setAttribute('aria-pressed', state);
        headerBtn.setAttribute('aria-label', starred ? 'Unstar session' : 'Star session');
        headerBtn.title = starred ? 'Unpin from project' : 'Pin to top of project';
      }
      const menuBtn = form.querySelector('.admin-nav-star-item');
      if (menuBtn) {
        menuBtn.dataset.starred = state;
        const label = menuBtn.querySelector('[data-star-menu-label]');
        if (label) label.textContent = starred ? 'Unstar session' : 'Star session';
      }
      const popover = form.closest('[popover]');
      if (popover && typeof popover.hidePopover === 'function') {
        try {
          popover.hidePopover();
        } catch {
          // Ignore if already closed.
        }
      }
    });

    const row = document.querySelector(`.admin-nav-session-row[data-session-id="${CSS.escape(sessionID)}"]`);
    if (!row) return;
    row.dataset.starred = state;
    const badge = row.querySelector('[data-session-star]');
    if (badge) badge.hidden = !starred;
    const sr = row.querySelector('[data-session-sr-star]');
    if (sr) sr.textContent = starred ? ', Pinned' : '';

    const list = projectID ? document.getElementById(`nav-sessions-${projectID}`) : row.parentElement;
    if (!list || row.parentElement !== list) return;
    if (starred) {
      list.prepend(row);
    } else {
      const firstUnstarred = Array.from(list.children).find(
        el => el !== row && el.dataset.starred !== 'true',
      );
      if (firstUnstarred) {
        list.insertBefore(row, firstUnstarred);
      } else {
        list.append(row);
      }
    }
  }

  document.addEventListener('submit', async event => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement) || !form.hasAttribute('data-star-form')) return;
    event.preventDefault();
    const button = form.querySelector('button[type="submit"]');
    if (button) button.disabled = true;
    try {
      const response = await fetch(form.action, {
        method: 'POST',
        headers: {
          'Mobius-Nav': '1',
          Accept: 'application/json',
        },
        body: new URLSearchParams(new FormData(form)),
      });
      if (!response.ok) {
        form.submit();
        return;
      }
      const data = await response.json();
      syncStarUI(form.dataset.sessionId || '', form.dataset.projectId || '', Boolean(data.starred));
    } catch {
      form.submit();
    } finally {
      if (button) button.disabled = false;
    }
  });

  // Keep sidebar session status dots and titles up to date without reloading.
  const statusIntervalMs = 2000;
  let statusTimer = null;
  let statusInFlight = false;

  function hasSidebarSessions() {
    return document.querySelector('.admin-nav-session-row[data-session-id]') !== null;
  }

  function applySidebarStatuses(states) {
    if (!states || typeof states !== 'object') return;
    document.querySelectorAll('.admin-nav-session-row[data-session-id]').forEach(row => {
      const id = row.dataset.sessionId;
      const state = id ? states[id] : null;
      if (!state) return;
      const dot = row.querySelector('.admin-nav-session-dot');
      if (dot && state.status) {
        if (dot.dataset.status !== state.status) dot.dataset.status = state.status;
        if (state.label && dot.title !== state.label) dot.title = state.label;
      }
      const sr = row.querySelector('[data-session-sr-status]');
      if (sr && state.label) {
        const nextSR = `, ${state.label}`;
        if (sr.textContent !== nextSR) sr.textContent = nextSR;
      }
      if (state.title) {
        const label = row.querySelector('.admin-nav-session .truncate');
        if (label && label.textContent !== state.title) label.textContent = state.title;
        const rename = row.querySelector('[data-rename-action]');
        if (rename && rename.dataset.renameTitle !== state.title) {
          rename.dataset.renameTitle = state.title;
          rename.setAttribute('aria-label', `Rename ${state.title}`);
        }
      }
    });
  }

  async function pollSidebarStatuses() {
    if (statusInFlight || document.visibilityState !== 'visible' || !hasSidebarSessions()) return;
    statusInFlight = true;
    try {
      const response = await fetch('/web/sessions/status', { cache: 'no-store' });
      if (response.ok) {
        applySidebarStatuses(await response.json());
      }
    } catch {
      // Ignore transient network errors and retry on the next tick.
    } finally {
      statusInFlight = false;
    }
  }

  function scheduleSidebarPoll() {
    if (statusTimer !== null) {
      clearInterval(statusTimer);
      statusTimer = null;
    }
    if (document.visibilityState === 'visible' && hasSidebarSessions()) {
      statusTimer = setInterval(pollSidebarStatuses, statusIntervalMs);
    }
  }

  if (hasSidebarSessions()) {
    scheduleSidebarPoll();
    document.addEventListener('visibilitychange', () => {
      scheduleSidebarPoll();
      if (document.visibilityState === 'visible') {
        pollSidebarStatuses();
      }
    });
  }
})();
