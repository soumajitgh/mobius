// Opens and closes Basecoat dialogs without inline handlers, which the admin
// Content-Security-Policy forbids. Triggers are ordinary links, so without
// JavaScript they navigate to a page that renders the dialog open.
(() => {
  const showModal = dialog => {
    if (dialog.open && !dialog.matches(':modal')) dialog.close();
    if (!dialog.open) dialog.showModal();
  };

  const focusField = dialog => {
    const field = dialog.querySelector('[aria-invalid="true"]') ??
      dialog.querySelector('input:not([type="hidden"]):not([disabled]):not(.sr-only), textarea, select');
    field?.focus();
  };

  // A press must start and end on the backdrop, so a text selection that
  // drifts outside the panel does not close it.
  let backdropPress = null;
  document.addEventListener('pointerdown', event => {
    backdropPress = event.target instanceof HTMLDialogElement ? event.target : null;
  });

  document.addEventListener('click', event => {
    const target = event.target;
    if (target instanceof HTMLDialogElement) {
      if (target === backdropPress && target.classList.contains('dialog')) target.close();
      backdropPress = null;
      return;
    }
    const opener = target.closest?.('[data-dialog-open]');
    if (opener) {
      const dialog = document.getElementById(opener.dataset.dialogOpen);
      if (dialog instanceof HTMLDialogElement) {
        event.preventDefault();
        showModal(dialog);
      }
      return;
    }
    const closer = target.closest?.('[data-dialog-close]');
    const dialog = closer?.closest('dialog');
    if (dialog) {
      event.preventDefault();
      dialog.close();
    }
  });

  // Clear typed secrets on close, and drop a fallback URL such as /settings/git/new.
  document.addEventListener('close', event => {
    const dialog = event.target;
    if (!(dialog instanceof HTMLDialogElement) || dialog.open) return;
    for (const form of dialog.querySelectorAll('form')) form.reset();
    const destination = dialog.dataset.dialogReturn;
    if (destination && location.pathname + location.hash !== destination) {
      history.replaceState(null, '', destination);
    }
  }, true);

  // Focus the first invalid field after HTMX swaps a form into an open dialog.
  document.addEventListener('htmx:afterSwap', event => {
    const dialog = event.detail.target?.closest?.('dialog') ??
      document.getElementById(event.detail.target?.id)?.closest('dialog');
    if (dialog?.open) focusField(dialog);
  });

  // Upgrade a dialog the server rendered open into a modal.
  for (const dialog of document.querySelectorAll('dialog.dialog[open]')) {
    showModal(dialog);
    focusField(dialog);
  }
})();
