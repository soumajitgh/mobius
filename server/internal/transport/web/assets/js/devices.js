// Connected devices page: rename dialog and polling pause while
// the tab is hidden or a dialog is open.
(() => {
  const renameDialog = document.getElementById('rename-device-dialog');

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

  // Pause background activity polling while someone is inspecting or editing a device.
  document.addEventListener('htmx:beforeRequest', event => {
    const elt = event.detail?.elt;
    if (!(elt instanceof HTMLElement) || !elt.hasAttribute('data-devices-poll')) return;
    if (document.hidden || document.querySelector("dialog[open]") || elt.matches(":focus-within")) {
      event.preventDefault();
    }
  });
})();
