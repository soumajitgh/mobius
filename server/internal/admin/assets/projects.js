// Keyboard support for the repository picker and a self-scrolling build log.
// The admin Content-Security-Policy forbids inline handlers, so behaviour
// attaches here by delegation. Without JavaScript the picker's options are
// ordinary submit buttons and the log is a scrollable region.
(() => {
  const options = () => Array.from(document.querySelectorAll('#repository-options [role="option"]'));

  const activate = (input, next) => {
    for (const option of options()) {
      const active = option === next;
      option.setAttribute('aria-selected', String(active));
      option.toggleAttribute('data-active', active);
    }
    if (next) {
      input.setAttribute('aria-activedescendant', next.id);
      next.scrollIntoView({ block: 'nearest' });
    } else {
      input.removeAttribute('aria-activedescendant');
    }
  };

  document.addEventListener('keydown', event => {
    const input = event.target;
    if (!(input instanceof HTMLInputElement) || input.getAttribute('role') !== 'combobox') return;
    const list = options();
    const current = list.findIndex(option => option.hasAttribute('data-active'));
    switch (event.key) {
      case 'ArrowDown':
      case 'ArrowUp': {
        if (list.length === 0) return;
        event.preventDefault();
        const step = event.key === 'ArrowDown' ? 1 : -1;
        const start = current === -1 ? (step === 1 ? -1 : list.length) : current;
        activate(input, list[(start + step + list.length) % list.length]);
        break;
      }
      case 'Enter': {
        // Enter picks a repository instead of submitting the form.
        event.preventDefault();
        const choice = current >= 0 ? list[current] : list.length === 1 ? list[0] : null;
        choice?.click();
        break;
      }
      case 'Escape':
        if (current >= 0) {
          event.preventDefault();
          activate(input, null);
        }
        break;
    }
  });

  // Searching replaces the options, so the active one no longer exists.
  document.addEventListener('htmx:afterSwap', event => {
    if (event.detail.target?.id === 'repository-options') {
      const input = document.getElementById('repository-query');
      if (input) activate(input, null);
    }
  });

  // Keep focus in a sensible place after the form re-renders around a choice.
  let trigger = null;
  document.addEventListener('htmx:beforeRequest', event => {
    const elt = event.detail.elt;
    trigger = elt instanceof HTMLButtonElement ? { name: elt.name, value: elt.value } : null;
  });
  document.addEventListener('htmx:afterSettle', event => {
    if (event.detail.target?.id !== 'project-form' || !trigger) return;
    const form = document.getElementById('project-form');
    let focus = null;
    if (trigger.name === 'pick') {
      focus = trigger.value ? form.querySelector('[name="name"]') : form.querySelector('#repository-query');
    } else if (trigger.name === 'switch') {
      focus = form.querySelector('#repository-query, [name="repository_url"]') ??
        form.querySelector('.source-tab[aria-pressed="true"]');
    } else {
      focus = form.querySelector('[aria-invalid="true"]');
    }
    focus?.focus();
    trigger = null;
  });

  // Follow the build log while the reader is at its end. Scrolling up pauses it.
  const log = document.querySelector('[data-autoscroll]');
  if (log) {
    let following = true;
    const end = () => { log.scrollTop = log.scrollHeight; };
    log.addEventListener('scroll', () => {
      following = log.scrollTop + log.clientHeight >= log.scrollHeight - 24;
    }, { passive: true });
    new MutationObserver(() => { if (following) end(); }).observe(log, { childList: true });
    log.closest('details')?.addEventListener('toggle', () => { following = true; end(); });
    end();
  }
})();
