(() => {
  const date = document.querySelector('.dash-date');
  const greeting = document.querySelector('#dash-greeting');
  function updateClock() {
    const now = new Date();
    const hour = now.getHours();
    const salutation = hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening';
    greeting.textContent = greeting.dataset.name ? salutation + ', ' + greeting.dataset.name : salutation;
    date.textContent = now.toLocaleDateString(undefined, { weekday: 'long', month: 'long', day: 'numeric' });
  }
  updateClock();

  // Pairing codes expire. Swap in a fresh code when the old one runs out so
  // the QR on screen always works, and keep the manual details open across
  // the swap if they were open.
  let pairingCard = null;
  let pairingTimer = 0;
  let manualOpen = false;
  function watchPairing() {
    const card = document.getElementById('device-pairing');
    if (card === pairingCard) return;
    pairingCard = card;
    clearTimeout(pairingTimer);
    if (!card || !card.dataset.expiresIn) return;
    const manual = card.querySelector('[data-pair-manual]');
    if (manual) {
      manual.open = manualOpen;
      manual.addEventListener('toggle', () => { manualOpen = manual.open; });
    }
    const form = card.querySelector('form');
    pairingTimer = setTimeout(() => {
      // A hidden tab refreshes when it's shown again.
      if (document.hidden) card.setAttribute('data-expired', '');
      else form.requestSubmit();
    }, Number(card.dataset.expiresIn) * 1000);
  }

  watchPairing();
  document.addEventListener('htmx:afterSettle', watchPairing);

  function refresh() {
    if (document.hidden) return;
    updateClock();
    if (pairingCard && pairingCard.hasAttribute('data-expired')) {
      pairingCard.querySelector('form').requestSubmit();
    }
    const content = document.getElementById('dash-content');
    if (content && !content.matches(':focus-within')) {
      content.dispatchEvent(new Event('dashboard-refresh'));
    }
  }
  setInterval(refresh, 15000);
  document.addEventListener('visibilitychange', refresh);
})();
