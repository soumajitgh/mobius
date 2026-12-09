(() => {
  function initialize(form) {
    if (!form || form.dataset.catalogReady) return;
    form.dataset.catalogReady = 'true';
    const { connection, model, thinking } = form.elements;
    const list = form.querySelector('datalist');
    const status = form.querySelector('[data-catalog-status]');
    const slider = form.querySelector('[data-thinking-slider]');
    let levels = [''];
    let catalog = {};
    let request;

    function updateSlider() {
      levels = ['', ...(Object.hasOwn(catalog, model.value) ? catalog[model.value] ?? [] : [])];
      if (!levels.includes(thinking.value)) thinking.value = '';
      slider.disabled = levels.length === 1;
      slider.max = Math.max(1, levels.length - 1);
      slider.value = levels.indexOf(thinking.value);
      const label = thinking.value || 'Provider default';
      slider.setAttribute('aria-valuetext', label);
      form.querySelector('output').textContent = label;
    }
    async function load(reset) {
      request?.abort();
      request = new AbortController();
      const signal = request.signal;
      if (reset) { model.value = ''; thinking.value = ''; }
      catalog = {};
      list.replaceChildren();
      model.disabled = !connection.value;
      slider.disabled = true;
      if (reset || !connection.value) updateSlider();
      if (!connection.value) { status.textContent = ''; return; }
      status.textContent = 'Loading models…';
      try {
        const response = await fetch('/web/settings/providers/' + encodeURIComponent(connection.value) + '/models', { signal });
        if (!response.ok) throw new Error();
        const data = await response.json();
        if (signal.aborted) return;
        catalog = data.models;
        for (const id of Object.keys(catalog).sort()) list.append(new Option(id, id));
        status.textContent = data.partial || !list.children.length ? 'Enter a model ID if yours is missing.' : '';
        if (!data.partial || Object.hasOwn(catalog,model.value)) updateSlider();
      } catch {
        if (!signal.aborted) status.textContent = 'Model list unavailable. Enter a model ID.';
      }
    }
    connection.addEventListener('change', () => load(true));
    model.addEventListener('input', updateSlider);
    slider.addEventListener('input', () => { thinking.value = levels[Number(slider.value)]; updateSlider(); });
    form.addEventListener('reset', () => queueMicrotask(() => load(false)));
    load(false);
  }
  const init = () => initialize(document.querySelector('form#profile-form'));
  init();
  document.addEventListener('htmx:afterSwap', init);
})();

document.addEventListener('input', event => {
  const slider = event.target;
  if (!slider.matches('input[data-levels]')) return;
  const level = slider.dataset.levels.split(',')[Number(slider.value)] || 'Provider default';
  slider.form.querySelector('output').textContent = level;
  slider.setAttribute('aria-valuetext', level);
});
