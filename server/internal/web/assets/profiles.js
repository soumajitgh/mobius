(() => {
  function initialize(form) {
    if (!form || form.dataset.catalogReady) return;
    form.dataset.catalogReady = 'true';
    const { connection, model, thinking } = form.elements;
    const list = form.querySelector('[role="listbox"]');
    const status = form.querySelector('[data-catalog-status]');
    const slider = form.querySelector('[data-thinking-slider]');
    let levels = [''];
    let catalog = {};
    let request;
    let selected = model.value;
    let ids = [];
    let active = -1;
    let expanded = false;
    let loading = false;
    let unavailable = false;
    const control = form.querySelector('[data-thinking-control]');

    function closeList() {
      expanded = false;
      active = -1;
      list.hidden = true;
      model.setAttribute('aria-expanded', 'false');
      model.removeAttribute('aria-activedescendant');
    }

    function highlight(index) {
      list.children[active]?.removeAttribute('data-active');
      active = index;
      const row = list.children[index];
      if (row) {
        row.dataset.active = '';
        model.setAttribute('aria-activedescendant', row.id);
        row.scrollIntoView({ block: 'nearest' });
      }
    }

    function showList() {
      if (!connection.value) return;
      expanded = true;
      active = -1;
      model.removeAttribute('aria-activedescendant');
      const typed = model.value.trim();
      const query = typed === selected ? '' : typed.toLowerCase();
      const rows = document.createDocumentFragment();
      function add(id, label) {
        const row = document.createElement('li');
        row.setAttribute('role', 'option');
        row.setAttribute('aria-selected', String(id === selected));
        row.id = 'profile-option-' + rows.childElementCount;
        row.dataset.model = id;
        row.textContent = label;
        rows.append(row);
      }
      for (const id of ids) {
        if (id.toLowerCase().includes(query)) add(id, id);
      }
      if (typed && !Object.hasOwn(catalog, typed) && /^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,255}$/.test(typed)) {
        add(typed, 'Use “' + typed + '”');
      }
      list.replaceChildren(rows);
      list.hidden = !list.childElementCount;
      model.setAttribute('aria-expanded', String(!list.hidden));
      if (loading) status.textContent = 'Loading models…';
      else if (unavailable && !ids.length) status.textContent = 'Catalog unavailable. Enter a model ID.';
      else if (!list.childElementCount) status.textContent = query ? 'No matching models.' : 'Enter a model ID.';
      else status.textContent = '';
    }

    function choose(id) {
      selected = model.value = id;
      model.setCustomValidity('');
      closeList();
      status.textContent = '';
      updateSlider();
    }

    list.addEventListener('mousedown', event => event.preventDefault());
    list.addEventListener('click', event => {
      const option = event.target.closest('[role="option"]');
      if (option) choose(option.dataset.model);
    });
    model.addEventListener('focus', showList);
    model.addEventListener('click', showList);
    model.addEventListener('blur', closeList);
    model.addEventListener('keydown', event => {
      if (event.key === 'Escape' && expanded) {
        event.preventDefault();
        event.stopPropagation();
        closeList();
      } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        if (!expanded) showList();
        if (list.childElementCount) highlight(event.key === 'ArrowDown'
          ? Math.min(active + 1, list.childElementCount - 1)
          : active < 0 ? list.childElementCount - 1 : Math.max(0, active - 1));
      } else if (event.key === 'Enter' && expanded && list.childElementCount) {
        event.preventDefault();
        choose(list.children[Math.max(0, active)].dataset.model);
      }
    });

    function updateSlider() {
      control.hidden = !selected;
      levels = ['', ...(Object.hasOwn(catalog, selected) ? catalog[selected] ?? [] : [])];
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
      selected = model.value;
      ids = [];
      catalog = {};
      closeList();
      model.setCustomValidity('');
      model.disabled = !connection.value;
      slider.disabled = true;
      control.hidden = !selected;
      if (!selected) updateSlider();
      if (!connection.value) { status.textContent = ''; return; }
      loading = true;
      unavailable = false;
      status.textContent = 'Loading models…';
      if (reset) model.focus();
      try {
        const response = await fetch('/web/settings/providers/' + encodeURIComponent(connection.value) + '/models', { signal });
        if (!response.ok) throw new Error();
        const data = await response.json();
        if (signal.aborted) return;
        catalog = data.models;
        ids = Object.keys(catalog).sort();
        unavailable = data.partial;
        if (!unavailable || Object.hasOwn(catalog, selected)) updateSlider();
      } catch {
        if (signal.aborted) return;
        unavailable = true;
      }
      loading = false;
      status.textContent = unavailable ? 'Catalog unavailable. Enter a model ID.' : '';
      if (expanded || (reset && document.activeElement === model)) showList();
    }
    connection.addEventListener('change', () => load(true));
    model.addEventListener('input', () => {
      selected = '';
      model.setCustomValidity(model.value ? 'Select a model from the list.' : '');
      updateSlider();
      showList();
    });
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
