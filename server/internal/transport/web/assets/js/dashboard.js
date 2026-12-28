(() => {
  const date = document.querySelector('.dash-date');
  const greeting = document.querySelector('#dash-greeting');
  const gsap = window.gsap;
  const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)');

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
    const replaced = pairingCard !== null;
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
    if (replaced && manualOpen) decode(card.querySelector('.pair-code'));
  }

  // A new code resolves out of random characters. The QR stays still.
  function decode(code) {
    if (!gsap || !code || reduceMotion.matches) return;
    const target = code.textContent;
    const glyphs = 'ABCDEFGHJKMNPQRSTUVWXYZ23456789';
    const state = { progress: 0 };
    // Screen readers wait for the final code instead of reading each frame.
    code.setAttribute('aria-busy', 'true');
    gsap.to(state, {
      progress: 1,
      duration: 0.7,
      ease: 'power2.out',
      onUpdate() {
        const settled = Math.floor(state.progress * target.length);
        code.textContent = [...target].map((ch, i) =>
          i < settled || ch === '-' ? ch : glyphs[Math.floor(Math.random() * glyphs.length)]).join('');
      },
      onComplete() {
        code.textContent = target;
        code.removeAttribute('aria-busy');
      },
    });
    gsap.fromTo(code, { opacity: 0.4 }, { opacity: 1, duration: 0.7, ease: 'power2.out' });
  }

  // The polling response replaces the welcome text. Only animate on entry,
  // and keep the pairing code stationary throughout the sequence.
  if (gsap) {
    const motion = gsap.matchMedia();
    let welcoming = false;
    function syncWelcome() {
      const welcome = document.querySelector('.dash-welcome');
      if (welcoming === Boolean(welcome)) return;
      welcoming = Boolean(welcome);
      motion.revert();
      if (!welcome) return;
      motion.add('(prefers-reduced-motion: no-preference)', () => {
        const showcase = document.querySelector('.dash-showcase');
        const wide = showcase && getComputedStyle(showcase).display !== 'none';
        const intro = gsap.timeline({ defaults: { ease: 'power3.out' } })
          .from('.dash-welcome h2', { y: 16, opacity: 0, duration: 0.8 }, 0)
          .from('.dash-welcome p', { y: 8, opacity: 0, duration: 0.7 }, 0.1)
          .from('.dash-steps li', { y: 24, opacity: 0, duration: 0.7, stagger: 0.09 }, 0.35);
        if (!wide) return;

        intro
          .from('.dash-orbit circle:not(.dash-orbit-dot)', {
            transformOrigin: '50% 50%', scale: 0.6, opacity: 0, duration: 1.4, stagger: 0.12, ease: 'expo.out',
          }, 0.1)
          .from('.dash-phone-back .dash-phone-frame', {
            y: 140, rotation: -14, opacity: 0, duration: 1.2, ease: 'expo.out',
          }, 0.25)
          .from('.dash-phone-front .dash-phone-frame', {
            y: 180, rotation: 10, opacity: 0, duration: 1.3, ease: 'expo.out',
          }, 0.38);

        // Idle motion: the phones drift out of step and the rings turn.
        gsap.to('.dash-phone-front .dash-phone-frame', {
          y: -12, duration: 3.2, ease: 'sine.inOut', yoyo: true, repeat: -1, delay: 1.6,
        });
        gsap.to('.dash-phone-back .dash-phone-frame', {
          y: 10, duration: 3.8, ease: 'sine.inOut', yoyo: true, repeat: -1, delay: 1.4,
        });
        gsap.to('.dash-orbit', { rotation: 360, duration: 120, ease: 'none', repeat: -1 });

        // The stage leans toward the pointer.
        const stage = document.querySelector('.dash-stage');
        const layout = document.querySelector('.dash-layout');
        const tiltX = gsap.quickTo(stage, 'rotationX', { duration: 0.9, ease: 'power3.out' });
        const tiltY = gsap.quickTo(stage, 'rotationY', { duration: 0.9, ease: 'power3.out' });
        function lean(event) {
          const box = layout.getBoundingClientRect();
          const x = (event.clientX - box.left) / box.width - 0.5;
          const y = (event.clientY - box.top) / box.height - 0.5;
          tiltY(x * 12);
          tiltX(y * -8);
        }
        function settle() { tiltX(0); tiltY(0); }
        layout.addEventListener('pointermove', lean);
        layout.addEventListener('pointerleave', settle);
        return () => {
          layout.removeEventListener('pointermove', lean);
          layout.removeEventListener('pointerleave', settle);
        };
      });
    }
    syncWelcome();
    document.addEventListener('htmx:afterSwap', syncWelcome);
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
