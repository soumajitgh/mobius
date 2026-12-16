// Connected devices page: rename dialog, pair dialog, and polling pause while
// the tab is hidden or a dialog is open.
(() => {
  const renameDialog = document.getElementById('rename-device-dialog');
  const pairDialog = document.getElementById('pair-device-dialog');

  if (renameDialog instanceof HTMLDialogElement) {
    const form = renameDialog.querySelector('[data-device-rename-form]');
    const input = renameDialog.querySelector('[data-device-rename-input]');

    document.addEventListener('click', event => {
      const trigger = event.target.closest?.('[data-device-rename-action]');
      if (trigger) {
        const action = trigger.dataset.deviceRenameAction;
        form.action = action;
        form.setAttribute('hx-post', action);
        form.setAttribute('hx-target', '#devices-content');
        form.setAttribute('hx-swap', 'outerHTML');
        if (window.htmx) window.htmx.process(form);
        input.value = trigger.dataset.deviceRenameName ?? '';
        input.placeholder = trigger.dataset.deviceRenamePlaceholder ?? "e.g. Soumajit's iPhone";
        renameDialog.showModal();
        input.focus();
        input.select();
        return;
      }
      if (event.target.closest?.('[data-device-rename-cancel]') || event.target === renameDialog) {
        renameDialog.close();
      }
    });

    form?.addEventListener('htmx:afterRequest', event => {
      if (event.detail?.successful) {
        renameDialog.close();
      }
    });
  }

  if (pairDialog instanceof HTMLDialogElement) {
    document.addEventListener('click', event => {
      if (event.target.closest?.('[data-device-pair-open]')) {
        pairDialog.showModal();
        return;
      }
      if (event.target.closest?.('[data-device-pair-cancel]') || event.target === pairDialog) {
        pairDialog.close();
      }
    });
  }

  // Pause background activity polling when the tab is hidden or a modal dialog is open.
  document.addEventListener('htmx:beforeRequest', event => {
    const elt = event.detail?.elt;
    if (!(elt instanceof HTMLElement) || !elt.hasAttribute('data-devices-poll')) return;
    if (document.hidden || renameDialog?.open || pairDialog?.open) {
      event.preventDefault();
    }
  });
})();
