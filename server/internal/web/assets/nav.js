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
})();
