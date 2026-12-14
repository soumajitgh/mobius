(() => {
  function initialize(form) {
    if (!form || form.dataset.catalogReady) return;
    form.dataset.catalogReady = 'true';
    const { connection, model } = form.elements;
    const list = form.querySelector('[role="listbox"]');
    const status = form.querySelector('[data-catalog-status]');
    const options = form.querySelector('[data-thinking-options]');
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
      updateLevels();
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

    function currentThinking() {
      return options.disabled ? '' : options.value;
    }

    // Offer the selected model's thinking levels, matching ThinkingOptions in
    // profiles.templ.
    function renderLevels(levels, current) {
      const rows = levels.length > 1
        ? levels.map(level => new Option(levelName(level), level, false, level === current))
        : [new Option('Not supported by this model', '')];
      options.replaceChildren(...rows);
      options.disabled = levels.length <= 1;
    }

    function updateLevels() {
      control.hidden = !selected;
      const levels = ['', ...(Object.hasOwn(catalog, selected) ? catalog[selected] ?? [] : [])];
      const current = currentThinking();
      renderLevels(levels, levels.includes(current) ? current : '');
    }
    async function load(reset) {
      request?.abort();
      request = new AbortController();
      const signal = request.signal;
      if (reset) { model.value = ''; renderLevels([''], ''); }
      selected = model.value;
      ids = [];
      catalog = {};
      closeList();
      model.setCustomValidity('');
      model.disabled = !connection.value;
      control.hidden = !selected;
      if (!selected) updateLevels();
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
        if (!unavailable || Object.hasOwn(catalog, selected)) updateLevels();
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
      updateLevels();
      showList();
    });
    form.addEventListener('reset', () => queueMicrotask(() => load(false)));
    load(false);
  }
  const init = () => initialize(document.querySelector('form#profile-form'));
  init();
  document.addEventListener('htmx:afterSwap', init);
})();

function levelName(level) {
  if (!level) return 'Provider default';
  if (level === 'xhigh') return 'Extra high';
  return level[0].toUpperCase() + level.slice(1);
}

// A profile's thinking level saves as soon as it changes. One save runs at a
// time per profile and the latest level wins, so quick changes cannot land
// out of order. The select reports thinking-saving, thinking-saved and
// thinking-failed for thinking-slider.js. Without JavaScript the Save button
// posts the form and the page reloads.
document.querySelectorAll('[data-thinking-save]').forEach(button => { button.hidden = true; });
const thinkingSaves = new WeakMap();
async function saveThinking(select) {
  const state = thinkingSaves.get(select) ?? { busy: false, again: false };
  thinkingSaves.set(select, state);
  if (state.busy) {
    state.again = true;
    return;
  }
  state.busy = true;
  select.dispatchEvent(new CustomEvent('thinking-saving'));
  try {
    do {
      state.again = false;
      const body = new URLSearchParams(new FormData(select.form));
      body.set('level', select.value);
      const response = await fetch(select.form.action, { method: 'POST', headers: { 'HX-Request': 'true' }, body });
      if (!response.ok) throw new Error();
    } while (state.again);
    select.dispatchEvent(new CustomEvent('thinking-saved'));
  } catch {
    select.dispatchEvent(new CustomEvent('thinking-failed'));
    setTimeout(() => location.reload(), 700);
  } finally {
    state.busy = false;
  }
}
document.addEventListener('change', event => {
  const select = event.target;
  if (select instanceof HTMLSelectElement && select.hasAttribute('data-thinking-select')) saveThinking(select);
});

// Search and filter the profiles in place. The toolbar stays hidden without
// JavaScript, which lists every profile.
(() => {
  const toolbar = document.querySelector('[data-profile-toolbar]');
  if (!toolbar) return;
  toolbar.hidden = false;
  const search = toolbar.querySelector('[data-profile-search]');
  const filters = Array.from(toolbar.querySelectorAll('[data-profile-filter]'));
  const count = toolbar.querySelector('[data-profile-count]');
  const none = document.querySelector('[data-profile-none]');
  const rows = Array.from(document.querySelectorAll('[data-profile]'));

  function apply() {
    const words = search.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
    let shown = 0;
    for (const row of rows) {
      const match = words.every(word => row.dataset.search.includes(word)) &&
        filters.every(filter => !filter.value || row.dataset[filter.dataset.profileFilter] === filter.value);
      row.hidden = !match;
      if (match) shown++;
    }
    for (const group of document.querySelectorAll('[data-profile-group]')) {
      const visible = group.querySelectorAll('[data-profile]:not([hidden])').length;
      group.hidden = visible === 0;
      group.querySelector('[data-profile-group-count]').textContent = String(visible);
    }
    const filtered = words.length > 0 || filters.some(filter => filter.value);
    count.textContent = filtered ? `${shown} of ${rows.length} profiles` : `${rows.length} profiles`;
    none.hidden = shown > 0;
  }

  search.addEventListener('input', apply);
  filters.forEach(filter => filter.addEventListener('change', apply));
  search.addEventListener('keydown', event => {
    if (event.key === 'Escape' && search.value) {
      search.value = '';
      apply();
    }
  });
  apply();
})();
