// The click that starts a provider sign-in opens the provider's page in a new
// tab, while this tab moves on to the next step.
document.addEventListener('submit', async (event) => {
  const form = event.target;
  if (!form.closest('[data-sign-in]') || form.dataset.submitHere) return;
  const tab = window.open('', '_blank');
  // Without a new tab, the next page has a button that opens it.
  if (!tab) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  tab.opener = null;
  const button = form.querySelector('button[type=submit]');
  button.disabled = true;
  try {
    const response = await fetch(form.getAttribute('action'), {
      method: 'POST',
      headers: { 'HX-Request': 'true' },
      body: new URLSearchParams(new FormData(form)),
    });
    const next = response.headers.get('HX-Redirect');
    if (response.ok && next?.includes('/oauth/')) {
      tab.location.replace(`${next}/open`);
      window.location.assign(next);
      return;
    }
  } catch {
    // Submitting again below shows what went wrong.
  }
  tab.close();
  button.disabled = false;
  form.dataset.submitHere = 'true';
  form.requestSubmit();
}, true);

// The provider's tab ends here. Closing it reveals the tab that started the
// sign-in; a browser that refuses follows the link instead.
const back = document.querySelector('[data-sign-in-return]');
if (back) {
  window.close();
  setTimeout(() => window.location.replace(back.href), 300);
}
