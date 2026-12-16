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

  // The polling response replaces the welcome text. Only animate on entry,
  // and keep the pairing code stationary throughout the sequence.
  if (window.gsap) {
    const motion = window.gsap.matchMedia();
    let welcoming = false;
    function syncWelcome() {
      const welcome = document.querySelector('.dash-welcome');
      if (welcoming === Boolean(welcome)) return;
      welcoming = Boolean(welcome);
      motion.revert();
      if (!welcome) return;
      motion.add('(prefers-reduced-motion: no-preference)', () => {
        window.gsap.timeline({ defaults: { ease: 'power3.out' } })
          .from('.dash-glow', { scale: 1.18, rotation: -5, opacity: 0.35, duration: 4 }, 0)
          .from('.dash-sparks svg > *', {
            transformOrigin: 'center',
            scale: 0, rotation: -70, duration: 0.8, stagger: { amount: 0.55, from: 'center' }, ease: 'back.out(1.7)',
          }, 0.3)
          .from('.dash-welcome h2', { y: 12, opacity: 0, duration: 0.75 }, 0)
          .from('.dash-welcome p', { y: 6, opacity: 0, duration: 0.65 }, 0.1)
          .from('.dash-next', { opacity: 0, duration: 0.7 }, 0.25);
      });
    }
    syncWelcome();
    document.addEventListener('htmx:afterSwap', syncWelcome);
  }

  function refresh() {
    if (document.hidden) return;
    updateClock();
    const content = document.getElementById('dash-content');
    if (content && !content.matches(':focus-within')) {
      content.dispatchEvent(new Event('dashboard-refresh'));
    }
  }
  setInterval(refresh, 15000);
  document.addEventListener('visibilitychange', refresh);
})();
