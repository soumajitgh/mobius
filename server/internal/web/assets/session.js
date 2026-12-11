// The session conversation. The page renders the stored transcript; this
// component follows the session's event stream (see sessionStream in
// chat.go) and keeps the composer in step with the running turn.
//
// The Content-Security-Policy forbids eval, so the page loads Alpine's CSP
// build: markup refers only to the properties and methods defined here.
// Stream payloads are server-rendered, escaped HTML for whole entries and
// plain text for streaming deltas, which only ever lands in textContent.
document.addEventListener('alpine:init', () => {
  // Pixels from the bottom within which the log keeps following new output.
  const followSlack = 48;

  window.Alpine.data('sessionChat', () => {
    // Browser objects stay outside Alpine's reactive proxy.
    let source = null;
    let statusTimer = null;
    let after = '0';

    return {
      starting: false,
      running: false,
      sending: false,
      switching: false,
      connected: false,
      detached: false,
      error: '',

      get idle() {
        return !this.running;
      },

      get notStarting() {
        return !this.starting;
      },

      get hint() {
        if (this.starting) {
          return 'Starting session… You can type now and send once it is ready.';
        }
        if (this.$root.dataset.stream && !this.connected) {
          return 'Reconnecting to the session…';
        }
        return this.running ? 'The agent is working. Stop it to send a new message.' : '';
      },

      init() {
        const root = this.$root;
        this.starting = root.dataset.starting === 'true';
        this.running = root.dataset.running === 'true';
        after = root.dataset.after || '0';
        this.$refs.log.addEventListener('scroll', () => {
          const log = this.$refs.log;
          this.detached = log.scrollHeight - log.scrollTop - log.clientHeight > followSlack;
        }, { passive: true });
        this.scrollToEnd();
        root.querySelectorAll('[data-picker]').forEach(setUpPicker);
        if (this.starting) {
          this.pollStatus();
        } else if (root.dataset.stream) {
          this.connect(root.dataset.stream);
        }
      },

      destroy() {
        if (statusTimer) {
          clearTimeout(statusTimer);
          statusTimer = null;
        }
        if (source) {
          source.close();
          source = null;
        }
      },

      async pollStatus() {
        const url = this.$root.dataset.statusUrl;
        if (!url || !this.starting) {
          return;
        }
        try {
          const response = await fetch(url, { cache: 'no-store' });
          const state = response.headers.get('X-Session-Status');
          if (state === 'ready') {
            this.starting = false;
            this.$root.closest('.session-page')?.setAttribute('data-state', 'ready');
            this.$refs.items.querySelectorAll('[data-chat-skeleton]').forEach(el => el.remove());
            const activeRow = document.querySelector('.admin-nav-session[aria-current="page"]')?.closest('.admin-nav-session-row');
            const activeDot = activeRow?.querySelector('.admin-nav-session-dot');
            if (activeDot) {
              activeDot.dataset.status = 'live';
              activeDot.title = 'Sandbox running';
            }
            const activeSR = activeRow?.querySelector('[data-session-sr-status]');
            if (activeSR) {
              activeSR.textContent = ', Sandbox running';
            }
            if (this.$root.dataset.stream) {
              this.connect(this.$root.dataset.stream);
            }
            return;
          }
          if (state && state !== 'starting') {
            window.location.reload();
            return;
          }
        } catch {
          // Retry on transient network errors while starting.
        }
        if (this.starting) {
          statusTimer = setTimeout(() => this.pollStatus(), 1000);
        }
      },

      connect(url) {
        // After a drop the browser reconnects by itself and sends the last
        // event ID, which the server prefers to ?after.
        source = new EventSource(url + '?after=' + encodeURIComponent(after));
        source.addEventListener('open', () => {
          this.connected = true;
          // Deltas are never replayed: a message that was streaming when the
          // connection dropped arrives whole from the transcript instead.
          this.$refs.items.querySelectorAll('[data-streaming]').forEach(el => el.remove());
        });
        source.addEventListener('error', () => {
          this.connected = false;
        });
        source.addEventListener('item', event => {
          // Transient entries carry no ID; the last event ID then stays put.
          after = event.lastEventId || after;
          this.upsert(event.data);
        });
        source.addEventListener('delta', event => this.appendDelta(event.data));
        source.addEventListener('state', event => {
          this.running = event.data === 'running';
          this.updateSidebarStatus(this.running ? 'working' : 'live', this.running ? 'Agent working' : 'Sandbox running');
        });
        source.addEventListener('title', event => this.updateTitle(event.data));
      },

      updateSidebarStatus(status, label) {
        const activeRow = document.querySelector('.admin-nav-session[aria-current="page"]')?.closest('.admin-nav-session-row');
        if (!activeRow) {
          return;
        }
        const dot = activeRow.querySelector('.admin-nav-session-dot');
        if (dot) {
          dot.dataset.status = status;
          dot.title = label;
        }
        const sr = activeRow.querySelector('[data-session-sr-status]');
        if (sr) {
          sr.textContent = `, ${label}`;
        }
      },

      updateTitle(title) {
        const next = (title || '').trim();
        if (!next) {
          return;
        }
        document.title = `Mobius · ${next}`;
        const heading = document.querySelector('.admin-header-title h1');
        if (heading) {
          heading.textContent = next;
        }
        const activeLink = document.querySelector('.admin-nav-session[aria-current="page"]');
        if (activeLink) {
          const label = activeLink.querySelector('.truncate');
          if (label) {
            label.textContent = next;
          }
          const rename = activeLink.closest('.admin-nav-session-row')?.querySelector('[data-rename-action]');
          if (rename) {
            rename.dataset.renameTitle = next;
            rename.setAttribute('aria-label', `Rename ${next}`);
          }
        }
      },

      // upsert places an entry, replacing the element with the same ID.
      upsert(html) {
        if (!html.trim()) {
          return;
        }
        const template = document.createElement('template');
        template.innerHTML = html;
        const follow = !this.detached;
        for (const entry of Array.from(template.content.children)) {
          const current = entry.id ? document.getElementById(entry.id) : null;
          if (current) {
            // Keep a tool call the user opened open while it updates.
            const wasOpen = current.querySelector(':scope > details[open]');
            const next = entry.querySelector(':scope > details');
            if (wasOpen && next && !current.hasAttribute('data-streaming')) {
              next.open = true;
            }
            current.replaceWith(entry);
          } else {
            this.clearEmpty();
            this.$refs.items.append(entry);
          }
        }
        if (follow) {
          this.scrollToEnd();
        }
      },

      appendDelta(data) {
        let delta;
        try {
          delta = JSON.parse(data);
        } catch {
          return;
        }
        let entry = document.getElementById(delta.item);
        if (!entry) {
          const template = this.$root.querySelector(`template[data-chat-stream="${delta.kind}"]`);
          if (!template) {
            return;
          }
          entry = template.content.firstElementChild.cloneNode(true);
          entry.id = delta.item;
          this.clearEmpty();
          this.$refs.items.append(entry);
        }
        const text = entry.querySelector('.chat-text');
        if (text) {
          const follow = !this.detached;
          text.textContent += delta.text;
          if (follow) {
            this.scrollToEnd();
          }
        }
      },

      clearEmpty() {
        this.$refs.items.querySelectorAll('[data-chat-empty]').forEach(el => el.remove());
      },

      scrollToEnd() {
        const log = this.$refs.log;
        log.scrollTop = log.scrollHeight;
        this.detached = false;
      },

      jumpToEnd() {
        this.scrollToEnd();
        this.$refs.input.focus();
      },

      // autosize grows the message box with its text, up to the CSS
      // max-height, after which it scrolls.
      autosize() {
        const input = this.$refs.input;
        input.style.height = 'auto';
        input.style.height = `${input.scrollHeight}px`;
      },

      submitOnEnter(event) {
        if (event.shiftKey || event.isComposing) {
          return;
        }
        event.preventDefault();
        if (this.starting) {
          return;
        }
        event.target.form.requestSubmit();
      },

      async send(event) {
        const form = event.target;
        const input = this.$refs.input;
        if (this.starting || this.sending || this.running || this.switching || input.disabled || !input.value.trim()) {
          return;
        }
        this.sending = true;
        this.error = '';
        form.querySelectorAll('[data-chat-notice]').forEach(el => el.remove());
        try {
          const response = await fetch(form.action, {
            method: 'POST',
            headers: { 'Mobius-Chat': '1' },
            body: new URLSearchParams(new FormData(form)),
          });
          if (response.ok) {
            // The message comes back on the stream as a stored event.
            input.value = '';
            this.autosize();
            this.running = true;
            this.scrollToEnd();
          } else {
            this.error = sendProblem(response.status);
          }
        } catch {
          this.error = 'The message could not be sent. Check your connection and try again.';
        } finally {
          this.sending = false;
        }
      },

      // changeSetting applies a session setting chosen in a select: the LLM
      // profile or the approval policy. The select names its form, and
      // data-current holds the value to restore if the change is refused.
      // The change comes back on the stream as a note in the transcript.
      async changeSetting(event) {
        const select = event.target;
        const form = select.form;
        if (!form || this.switching || select.value === select.dataset.current) {
          return;
        }
        if (this.running) {
          restoreSetting(select);
          return;
        }
        this.switching = true;
        this.error = '';
        try {
          const response = await fetch(form.action, {
            method: 'POST',
            headers: { 'Mobius-Chat': '1' },
            body: new URLSearchParams(new FormData(form)),
          });
          if (response.ok) {
            select.dataset.current = select.value;
          } else {
            restoreSetting(select);
            this.error = settingProblem(select.name, response.status);
          }
        } catch {
          restoreSetting(select);
          this.error = 'The change could not be saved. Check your connection and try again.';
        } finally {
          this.switching = false;
        }
      },

      // answer sends the user's answer to a permission request. The answered
      // request comes back on the stream and replaces the buttons.
      async answer(event) {
        const form = event.target;
        const button = event.submitter;
        if (!button) {
          return;
        }
        const actions = button.parentElement;
        actions.querySelectorAll('button').forEach(b => { b.disabled = true; });
        this.error = '';
        try {
          const response = await fetch(form.action, {
            method: 'POST',
            headers: { 'Mobius-Chat': '1' },
            body: new URLSearchParams(new FormData(form, button)),
          });
          if (!response.ok) {
            this.error = response.status === 409 ? 'That request was already answered.' : 'The answer could not be sent. Try again.';
            if (response.status !== 409) {
              actions.querySelectorAll('button').forEach(b => { b.disabled = false; });
            }
          }
        } catch {
          actions.querySelectorAll('button').forEach(b => { b.disabled = false; });
          this.error = 'The answer could not be sent. Check your connection and try again.';
        }
      },

      async stop(event) {
        const button = event.currentTarget;
        this.error = '';
        try {
          const response = await fetch(button.formAction, { method: 'POST', headers: { 'Mobius-Chat': '1' } });
          if (!response.ok) {
            this.error = 'The agent could not be stopped. Try again.';
          }
        } catch {
          this.error = 'The agent could not be stopped. Check your connection and try again.';
        }
      },
    };
  });

  // restoreSetting puts a setting's select back to its saved value and tells
  // its picker, which a programmatic change doesn't reach otherwise.
  function restoreSetting(select) {
    select.value = select.dataset.current;
    select.dispatchEvent(new Event('picker:sync'));
  }

  // setUpPicker replaces a setting chip's native select with a menu: a pill
  // that opens a list above the composer, searchable when the chip asks for
  // it. The select stays the source of truth: choosing an option sets it and
  // fires its change event, which saves the setting as before. Options are
  // built from the select's own, with textContent only.
  let pickerCount = 0;
  function setUpPicker(chip) {
    const select = chip.querySelector('select');
    const trigger = chip.querySelector('[data-picker-trigger]');
    const panel = chip.querySelector('[data-picker-panel]');
    const list = chip.querySelector('[data-picker-list]');
    const empty = chip.querySelector('[data-picker-empty]');
    const search = chip.querySelector('[data-picker-search]');
    const valueLabel = chip.querySelector('[data-picker-value]');
    if (!select || !trigger || !panel || !list) {
      return;
    }
    const prefix = `chat-picker-${++pickerCount}`;
    list.id = `${prefix}-list`;
    trigger.setAttribute('aria-controls', list.id);
    if (search) {
      search.setAttribute('aria-controls', list.id);
    }
    const keys = search || list;
    let shown = [];
    let active = -1;

    const options = () => Array.from(select.options).filter(o => !o.disabled);
    const nameOf = o => o.dataset.name || o.textContent.trim();

    function renderValue() {
      const current = select.selectedOptions[0];
      valueLabel.replaceChildren();
      if (!current || current.disabled) {
        valueLabel.textContent = current ? current.textContent.trim() : 'Choose';
        return;
      }
      const name = document.createElement('span');
      name.textContent = nameOf(current);
      valueLabel.append(name);
      if (current.dataset.name && current.dataset.detail) {
        const detail = document.createElement('span');
        detail.className = 'chat-picker-value-detail';
        detail.textContent = current.dataset.detail;
        valueLabel.append(detail);
      }
    }

    function renderList() {
      const query = search ? search.value.trim().toLowerCase() : '';
      shown = options().filter(o => !query || `${nameOf(o)} ${o.dataset.detail || ''}`.toLowerCase().includes(query));
      list.replaceChildren(...shown.map((o, i) => {
        const row = document.createElement('li');
        row.id = `${prefix}-option-${i}`;
        row.className = 'chat-picker-option';
        row.setAttribute('role', 'option');
        row.setAttribute('aria-selected', String(o.value === select.value));
        if (o.dataset.tone) {
          const dot = document.createElement('span');
          dot.className = 'chat-picker-dot';
          dot.dataset.tone = o.dataset.tone;
          row.append(dot);
        }
        const text = document.createElement('span');
        text.className = 'chat-picker-option-text';
        const name = document.createElement('span');
        name.className = 'chat-picker-option-name';
        name.textContent = nameOf(o);
        text.append(name);
        if (o.dataset.detail) {
          const detail = document.createElement('span');
          detail.className = 'chat-picker-option-detail';
          detail.textContent = o.dataset.detail;
          text.append(detail);
        }
        row.append(text, checkIcon());
        row.addEventListener('pointermove', () => highlight(i));
        row.addEventListener('click', () => choose(o));
        return row;
      }));
      if (empty) {
        empty.hidden = shown.length > 0;
      }
      highlight(Math.max(0, shown.findIndex(o => o.value === select.value)));
    }

    function highlight(index) {
      list.children[active]?.removeAttribute('data-active');
      active = shown.length ? Math.min(Math.max(index, 0), shown.length - 1) : -1;
      const row = list.children[active];
      if (row) {
        row.dataset.active = '';
        keys.setAttribute('aria-activedescendant', row.id);
        row.scrollIntoView({ block: 'nearest' });
      } else {
        keys.removeAttribute('aria-activedescendant');
      }
    }

    function open() {
      if (trigger.disabled || !panel.hidden) {
        return;
      }
      panel.hidden = false;
      panel.removeAttribute('data-align');
      trigger.setAttribute('aria-expanded', 'true');
      if (search) {
        search.value = '';
      }
      renderList();
      // Keep the panel on screen when the chip sits near the right edge.
      if (panel.getBoundingClientRect().right > window.innerWidth - 8) {
        panel.dataset.align = 'end';
      }
      keys.focus();
      document.addEventListener('pointerdown', outside, true);
    }

    function close(focusTrigger) {
      if (panel.hidden) {
        return;
      }
      panel.hidden = true;
      trigger.setAttribute('aria-expanded', 'false');
      document.removeEventListener('pointerdown', outside, true);
      if (focusTrigger) {
        trigger.focus();
      }
    }

    function outside(event) {
      if (!chip.contains(event.target)) {
        close(false);
      }
    }

    function choose(option) {
      close(true);
      if (option.value === select.value) {
        return;
      }
      select.value = option.value;
      renderValue();
      select.dispatchEvent(new Event('change', { bubbles: true }));
    }

    trigger.addEventListener('click', () => (panel.hidden ? open() : close(true)));
    trigger.addEventListener('keydown', event => {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        open();
      }
    });
    keys.addEventListener('keydown', event => {
      switch (event.key) {
        case 'ArrowDown':
          highlight(active + 1);
          break;
        case 'ArrowUp':
          highlight(active - 1);
          break;
        case 'Home':
          if (search) return;
          highlight(0);
          break;
        case 'End':
          if (search) return;
          highlight(shown.length - 1);
          break;
        case 'Enter':
        case ' ':
          if (event.key === ' ' && search) return;
          if (shown[active]) choose(shown[active]);
          break;
        case 'Escape':
          close(true);
          break;
        case 'Tab':
          close(false);
          return;
        default:
          return;
      }
      event.preventDefault();
      // Enter in the search box must not reach the composer's form.
      event.stopPropagation();
    });
    if (search) {
      search.addEventListener('input', renderList);
    }
    select.addEventListener('picker:sync', renderValue);

    // The chip's tooltip belongs to the pill, not to the open list.
    if (chip.title) {
      trigger.title = chip.title;
      chip.removeAttribute('title');
    }
    renderValue();
    trigger.hidden = false;
    chip.dataset.enhanced = '';
  }

  function checkIcon() {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('class', 'chat-picker-check');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('width', '14');
    svg.setAttribute('height', '14');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2.25');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', 'M5 12.5l4.5 4.5L19 7.5');
    svg.append(path);
    return svg;
  }

  function settingProblem(name, status) {
    if (status === 409) {
      return 'Wait for the agent to finish, or stop it, before changing this.';
    }
    if (name === 'profile' && status === 400) {
      return "That LLM profile can't run this session. Choose another one.";
    }
    return 'The change could not be saved. Try again.';
  }

  function sendProblem(status) {
    switch (status) {
      case 400:
        return 'Write a message first.';
      case 409:
        return 'The agent is still working. Stop it or wait for it to finish.';
      case 413:
        return 'The message is too long.';
      case 404:
        return 'This session no longer exists.';
    }
    return 'The message could not be sent. Try again.';
  }

  // Right-side flush Git & PR panel on the Chat tab: collapses to an icon-only
  // rail and remembers the preference in localStorage.
  const gitPanel = document.querySelector('[data-git-panel]');
  if (gitPanel) {
    const storageKey = 'mobius.gitPanel.collapsed';
    const setCollapsed = collapsed => {
      gitPanel.dataset.collapsed = collapsed ? 'true' : 'false';
      for (const btn of gitPanel.querySelectorAll('[data-git-panel-toggle]')) {
        btn.setAttribute('aria-expanded', String(!collapsed));
      }
      try {
        localStorage.setItem(storageKey, collapsed ? '1' : '0');
      } catch {
        // Ignore storage errors in restricted contexts.
      }
    };
    try {
      if (localStorage.getItem(storageKey) === '1') {
        setCollapsed(true);
      }
    } catch {
      // Ignore storage errors.
    }
    gitPanel.addEventListener('click', event => {
      if (event.target.closest('[data-git-panel-toggle]')) {
        setCollapsed(gitPanel.dataset.collapsed !== 'true');
        return;
      }
      if (event.target.closest('[data-git-panel-expand]') && gitPanel.dataset.collapsed === 'true') {
        setCollapsed(false);
      }
    });
  }
});
