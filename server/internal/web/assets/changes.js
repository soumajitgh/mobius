// The session's Changes tab. HTMX swaps the panel in (ChangesPanel in
// changes.templ); this script links its file list to the diffs, filters both,
// folds files and remembers which ones the reader marked as viewed. A viewed
// mark lasts until the file's diff changes. Keys: j and k move between files,
// v marks the current one viewed and / focuses the filter.
(() => {
  const storageKey = id => `mobius:changes-viewed:${id}`;
  // stopTracking removes the previous panel's window listener after a
  // refresh swaps the panel.
  let stopTracking = () => {};

  const panel = () => document.querySelector('[data-changes]');
  const files = root => [...root.querySelectorAll('[data-changes-file]')];
  const shown = root => files(root).filter(f => !f.hidden);

  function loadViewed(root) {
    try {
      return JSON.parse(localStorage.getItem(storageKey(root.dataset.changes))) || {};
    } catch {
      return {};
    }
  }

  // Only marks for files that still exist, unchanged, are kept.
  function saveViewed(root) {
    const marks = {};
    files(root).forEach(f => {
      if (f.querySelector('[data-changes-viewed]').checked) {
        marks[f.dataset.path] = f.dataset.fingerprint;
      }
    });
    try {
      localStorage.setItem(storageKey(root.dataset.changes), JSON.stringify(marks));
    } catch {
      // Storage may be full or disabled; the marks last for this visit.
    }
  }

  function setOpen(file, open) {
    file.toggleAttribute('data-folded', !open);
    file.querySelector('[data-changes-toggle]').setAttribute('aria-expanded', String(open));
  }

  function setViewed(root, file, viewed) {
    file.querySelector('[data-changes-viewed]').checked = viewed;
    file.toggleAttribute('data-viewed', viewed);
    const item = root.querySelector(`[data-changes-item="${file.id}"]`);
    if (item) {
      item.toggleAttribute('data-viewed', viewed);
    }
    setOpen(file, !viewed);
  }

  function updateProgress(root) {
    const all = files(root);
    const viewed = all.filter(f => f.hasAttribute('data-viewed')).length;
    const progress = root.querySelector('[data-changes-progress]');
    if (progress) {
      progress.textContent = `${viewed} / ${all.length} viewed`;
    }
    const bar = root.querySelector('[data-changes-bar]');
    if (bar) {
      bar.style.width = `${all.length ? (100 * viewed) / all.length : 0}%`;
    }
    const fold = root.querySelector('[data-changes-fold]');
    if (fold) {
      fold.textContent = all.some(f => !f.hasAttribute('data-folded')) ? 'Collapse all' : 'Expand all';
    }
  }

  function setCurrent(root, file) {
    root.querySelectorAll('[data-changes-link][aria-current]').forEach(a => a.removeAttribute('aria-current'));
    const link = file && root.querySelector(`[data-changes-link="${file.id}"]`);
    if (link) {
      link.setAttribute('aria-current', 'true');
      link.scrollIntoView({ block: 'nearest' });
    }
  }

  // The current file is the last one whose header has reached the top of
  // the diffs.
  function current(root) {
    const pane = root.querySelector('[data-changes-diffs]');
    const top = scrolls(pane) ? pane.getBoundingClientRect().top : 0;
    let found = null;
    for (const f of shown(root)) {
      if (f.getBoundingClientRect().top - top > 8) {
        break;
      }
      found = f;
    }
    return found || shown(root)[0] || null;
  }

  // On narrow screens the page scrolls, not the diffs pane.
  function scrolls(pane) {
    return pane.scrollHeight > pane.clientHeight && getComputedStyle(pane).overflowY !== 'visible';
  }

  function goTo(root, file) {
    if (!file) {
      return;
    }
    file.scrollIntoView({ block: 'start' });
    setCurrent(root, file);
    file.querySelector('[data-changes-toggle]').focus({ preventScroll: true });
  }

  function filter(root, query) {
    const q = query.trim().toLowerCase();
    let any = false;
    root.querySelectorAll('[data-changes-item]').forEach(item => {
      const match = !q || item.dataset.path.toLowerCase().includes(q);
      item.hidden = !match;
      const file = root.querySelector(`#${item.dataset.changesItem}`);
      if (file) {
        file.hidden = !match;
      }
      any = any || match;
    });
    root.querySelectorAll('[data-changes-dir]').forEach(dir => {
      dir.hidden = ![...dir.querySelectorAll('[data-changes-item]')].some(i => !i.hidden);
    });
    const none = root.querySelector('[data-changes-none]');
    if (none) {
      none.hidden = any;
    }
  }

  function init(root) {
    if (root.dataset.ready) {
      return;
    }
    root.dataset.ready = 'true';
    const marks = loadViewed(root);
    files(root).forEach(f => {
      if (marks[f.dataset.path] === f.dataset.fingerprint) {
        setViewed(root, f, true);
      }
    });
    updateProgress(root);

    root.addEventListener('click', e => {
      const toggle = e.target.closest('[data-changes-toggle]');
      if (toggle) {
        const file = toggle.closest('[data-changes-file]');
        setOpen(file, file.hasAttribute('data-folded'));
        updateProgress(root);
        return;
      }
      const show = e.target.closest('[data-changes-show]');
      if (show) {
        show.closest('[data-changes-file]').removeAttribute('data-hidden');
        return;
      }
      if (e.target.closest('[data-changes-fold]')) {
        const open = files(root).every(f => f.hasAttribute('data-folded'));
        files(root).forEach(f => setOpen(f, open));
        updateProgress(root);
        return;
      }
      const link = e.target.closest('[data-changes-link]');
      if (link && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
        e.preventDefault();
        goTo(root, root.querySelector(`#${link.dataset.changesLink}`));
      }
    });

    root.addEventListener('change', e => {
      if (e.target.matches('[data-changes-viewed]')) {
        const file = e.target.closest('[data-changes-file]');
        setViewed(root, file, e.target.checked);
        if (e.target.checked && file.getBoundingClientRect().top < 0) {
          file.scrollIntoView({ block: 'start' });
        }
        saveViewed(root);
        updateProgress(root);
      }
    });

    const input = root.querySelector('[data-changes-filter]');
    if (input) {
      input.addEventListener('input', () => filter(root, input.value));
      input.addEventListener('keydown', e => {
        if (e.key === 'Escape') {
          input.value = '';
          filter(root, '');
          input.blur();
        } else if (e.key === 'Enter') {
          e.preventDefault();
          goTo(root, shown(root)[0]);
        }
      });
    }

    // Keep the file list's highlight on the file being read.
    stopTracking();
    const pane = root.querySelector('[data-changes-diffs]');
    if (pane) {
      let pending = false;
      const track = () => {
        if (!pending) {
          pending = true;
          requestAnimationFrame(() => {
            pending = false;
            setCurrent(root, current(root));
          });
        }
      };
      pane.addEventListener('scroll', track, { passive: true });
      window.addEventListener('scroll', track, { passive: true });
      stopTracking = () => window.removeEventListener('scroll', track);
      setCurrent(root, current(root));
    }
  }

  document.addEventListener('keydown', e => {
    const root = panel();
    if (!root || e.metaKey || e.ctrlKey || e.altKey || e.target.closest('input, textarea, select, [contenteditable="true"]')) {
      return;
    }
    const list = shown(root);
    const at = list.indexOf(current(root));
    switch (e.key) {
      case 'j':
        goTo(root, list[Math.min(at + 1, list.length - 1)]);
        break;
      case 'k':
        goTo(root, list[Math.max(at - 1, 0)]);
        break;
      case 'v': {
        const file = list[at];
        if (!file) {
          return;
        }
        const box = file.querySelector('[data-changes-viewed]');
        box.checked = !box.checked;
        box.dispatchEvent(new Event('change', { bubbles: true }));
        if (box.checked && list[at + 1]) {
          goTo(root, list[at + 1]);
        }
        break;
      }
      case '/':
        root.querySelector('[data-changes-filter]')?.focus();
        break;
      default:
        return;
    }
    e.preventDefault();
  });

  document.addEventListener('htmx:load', e => {
    const root = e.target.closest?.('[data-changes]');
    if (root) {
      init(root);
    }
  });
  const root = panel();
  if (root) {
    init(root);
  }
})();
