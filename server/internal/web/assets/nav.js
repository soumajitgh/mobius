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
