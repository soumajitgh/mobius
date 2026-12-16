// Keep the native selects for ordinary GET forms and use the same options
// for the searchable popovers. The filter form survives HTMX result swaps.
(() => {
  const filters = document.querySelector('.session-filters');
  if (!filters) return;

  function picker(select) {
    const trigger = document.createElement('button');
    trigger.type = 'button';
    const label = document.createElement('span');
    trigger.append(label);
    const panel = document.createElement('div');
    panel.id = 'filter-' + select.name;
    panel.className = 'admin-nav-menu filter-picker';
    panel.popover = 'auto';
    trigger.setAttribute('popovertarget', panel.id);
    const search = document.createElement('input');
    search.type = 'search';
    search.placeholder = select.name === 'project' ? 'Find a project' : 'Find a sort order';
    search.setAttribute('aria-label', search.placeholder);
    const list = document.createElement('div');
    const empty = document.createElement('p');
    empty.className = 'admin-nav-menu-label';
    empty.textContent = 'No matches';
    panel.append(search, list, empty);
    const choices = Array.from(select.options, option => {
      const item = document.createElement('button');
      item.type = 'button';
      item.className = 'admin-nav-menu-item';
      const text = document.createElement('span');
      text.className = 'truncate';
      text.textContent = option.text;
      item.append(text);
      item.addEventListener('click', () => {
        select.value = option.value;
        sync();
        panel.hidePopover();
        trigger.focus();
        filters.requestSubmit();
      });
      list.append(item);
      return item;
    });
    function sync() {
      label.textContent = select.selectedOptions[0].text;
      trigger.setAttribute('aria-label', select.getAttribute('aria-label') + ', ' + label.textContent);
      choices.forEach((item, i) => item.setAttribute('aria-pressed', String(i === select.selectedIndex)));
    }
    function narrow() {
      const q = search.value.trim().toLowerCase();
      for (const item of choices) item.hidden = !item.textContent.toLowerCase().includes(q);
      empty.hidden = choices.some(item => !item.hidden);
    }
    panel.addEventListener('beforetoggle', () => {
      search.value = '';
      narrow();
      list.scrollTop = 0;
    });
    // Searching the picker must not change the page query.
    search.addEventListener('input', event => {
      event.stopPropagation();
      narrow();
    });
    panel.addEventListener('keydown', event => {
      const visible = choices.filter(item => !item.hidden);
      if (event.key === 'Enter' && event.target === search) {
        event.preventDefault();
        visible[0]?.click();
      } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        const index = visible.indexOf(event.target);
        const next = event.key === 'ArrowDown' ? index + 1 : index - 1;
        (visible[next] || search).focus();
      }
    });
    select.hidden = true;
    select.after(trigger, panel);
    sync();
    window.addEventListener('pageshow', sync);
  }
  if ('showPopover' in HTMLElement.prototype) filters.querySelectorAll('select').forEach(picker);

  const page = document.querySelector('.projects-page');
  const checks = () => Array.from(page.querySelectorAll('[data-check-session]'));
  const selected = () => checks().filter(box => box.checked).map(box => box.closest('li'));
  let pending = false;

  function update() {
    const all = page.querySelector('[data-check-all]');
    if (!all) return;
    const boxes = checks();
    const rows = selected();
    for (const box of [all, ...boxes]) {
      box.hidden = false;
      box.disabled = pending;
    }
    all.checked = boxes.length > 0 && rows.length === boxes.length;
    all.indeterminate = rows.length > 0 && !all.checked;
    const bar = page.querySelector('[data-selection]');
    bar.hidden = !rows.length;
    bar.querySelector('span').textContent = rows.length + ' selected';
    for (const button of bar.querySelectorAll('button')) {
      button.disabled = pending || !rows.some(row => eligible(row, button.dataset.bulk));
    }
  }

  function eligible(row, action) {
    if (action === 'start') return !!row.querySelector('[data-start] button:enabled');
    if (action === 'star' || action === 'unstar') {
      return row.querySelector('[data-star-form] [name=starred]')?.value === String(action === 'star');
    }
    return true;
  }

  page.addEventListener('change', event => {
    if (event.target.matches('[data-check-all]')) {
      for (const box of checks()) box.checked = event.target.checked;
    }
    update();
  });
  document.addEventListener('htmx:afterSwap', update);
  // Row availability changes when the sidebar polls or a star is toggled.
  new MutationObserver(update).observe(page, { subtree: true, attributes: true, attributeFilter: ['data-status', 'data-starred'] });
  update();

  async function apply(row, action) {
    const star = action === 'star' || action === 'unstar';
    const path = row.querySelector('.session-list-row').pathname;
    const response = await fetch(path + '/' + (star ? 'star' : action), {
      method: 'POST',
      headers: { 'Mobius-Nav': '1' },
      body: new URLSearchParams(star ? { starred: String(action === 'star') } : {}),
      redirect: 'error',
    });
    if (!response.ok) throw new Error('Session action failed');
    if (star) {
      const { starred } = await response.json();
      document.dispatchEvent(new CustomEvent('mobius:star', { detail: { id: row.dataset.sessionId, starred } }));
    } else if (action === 'start') {
      row.querySelector('[data-start] button').disabled = true;
      const dot = row.querySelector('.admin-nav-session-dot');
      dot.dataset.status = 'starting';
      dot.title = 'Starting';
    } else {
      document.querySelector('.admin-nav-session-row[data-session-id="' + CSS.escape(row.dataset.sessionId) + '"]')?.remove();
      row.remove();
    }
  }

  async function run(rows, action) {
    if (pending) return;
    if (action === 'clear') {
      for (const box of checks()) box.checked = false;
      update();
      return;
    }
    const targets = rows.filter(row => eligible(row, action));
    if (!targets.length) return;
    if (action === 'delete' && !confirm('Delete ' + targets.length + ' selected session(s)? Their sandboxes and workspaces will be removed.')) return;
    pending = true;
    const error = page.querySelector('[data-list-error]');
    error.textContent = '';
    update();
    let failed = 0;
    try {
      for (const row of targets) {
        try {
          await apply(row, action);
          row.querySelector('[data-check-session]').checked = false;
        } catch {
          failed++;
        }
      }
    } finally {
      pending = false;
      update();
    }
    if (failed) {
      error.textContent = 'Could not ' + action + ' ' + failed + ' session(s). Refresh and try again.';
    } else if (action === 'delete') {
      filters.requestSubmit();
    }
  }

  page.addEventListener('click', event => {
    const button = event.target.closest('[data-bulk]');
    if (button) run(selected(), button.dataset.bulk);
  });
  page.addEventListener('submit', event => {
    if (!event.target.matches('[data-start]')) return;
    event.preventDefault();
    run([event.target.closest('li')], 'start');
  });
  // Filters and pagination change the URL after the original forms rendered.
  document.addEventListener('submit', event => {
    const back = event.target.querySelector('input[name="return"]');
    if (back && !event.target.closest('.repository-line')) back.value = location.pathname + location.search;
  }, true);
})();
