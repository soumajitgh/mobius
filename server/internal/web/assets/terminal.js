// The session's Terminal tab (SessionTerminal in terminal.templ).
//
// Each shell has a tab named after the program in its foreground, as the
// runner reports it, an xterm.js terminal and a WebSocket to the server,
// which relays to the shell in the session's sandbox (terminalSocket in
// terminal.go). Binary messages carry the terminal's bytes; text messages
// carry resizes up, and titles and the reason a stream ended down.
//
// Shells show side by side in panes. Tabs drag to reorder; a tab or a pane's
// header dropped on a pane's left or right edge opens that shell beside it,
// and dropped in its middle swaps it in. Dividers between panes resize them.
// The tab order and the panes last for the browser tab's session.
//
// Every shell stays connected while the page is open, so none is closed as
// unwatched; the server replays a shell's recent output each time its
// socket opens.
(() => {
  const root = document.querySelector('[data-terminal]');
  if (!root || typeof window.Terminal !== 'function') {
    return;
  }
  const base = root.dataset.terminalUrl;
  const maxShells = Number(root.dataset.terminalMax) || 5;
  const maxPanes = 4;
  const tabList = root.querySelector('[data-terminal-tabs]');
  const panesEl = root.querySelector('[data-terminal-panes]');
  const parking = root.querySelector('[data-terminal-parking]');
  const statusText = root.querySelector('[data-terminal-status]');
  const empty = root.querySelector('[data-terminal-empty]');
  const errorText = root.querySelector('[data-terminal-error]');
  const newButtons = root.querySelectorAll('[data-terminal-new]');
  const splitButton = root.querySelector('[data-terminal-split]');
  const layoutKey = `mobius:terminal-layout:${base}`;
  const dragType = 'application/x-mobius-shell';
  const encoder = new TextEncoder();

  // The dashboard's dark palette, with chart series colours for ANSI.
  const theme = {
    background: '#0a0a0a',
    foreground: '#e5e5e5',
    cursor: '#fafafa',
    cursorAccent: '#0a0a0a',
    selectionBackground: 'rgba(250, 250, 250, 0.2)',
    black: '#262626',
    red: '#eb6263',
    green: '#3fb27f',
    yellow: '#d28e05',
    blue: '#338ced',
    magenta: '#9887ef',
    cyan: '#00a888',
    white: '#d4d4d4',
    brightBlack: '#737373',
    brightRed: '#f28b8c',
    brightGreen: '#6fd3a3',
    brightYellow: '#f0b43c',
    brightBlue: '#6aaef5',
    brightMagenta: '#b9adf5',
    brightCyan: '#3fd1b4',
    brightWhite: '#fafafa',
  };
  const fontReady = document.fonts?.load('13px "Geist Mono"').catch(() => {}) ?? Promise.resolve();

  const shells = new Map();
  // order is the tabs' order; panes are the shells on screen, left to right,
  // each with its share of the width; focused is the shell typed into.
  let order = [];
  let panes = [];
  let focused = null;

  const statusLabels = {
    connecting: 'Connecting…',
    live: 'Connected',
    reconnecting: 'Reconnecting…',
    exited: 'Exited',
    replaced: 'Open in another window',
    offline: 'Disconnected',
  };

  // Layout

  function saveLayout() {
    try {
      sessionStorage.setItem(layoutKey, JSON.stringify({ order, panes, focused }));
    } catch {
      // Storage may be full or disabled; the layout lasts for this visit.
    }
  }

  function loadLayout() {
    try {
      return JSON.parse(sessionStorage.getItem(layoutKey)) || {};
    } catch {
      return {};
    }
  }

  const label = shell => shell.title || shell.name;
  const paneIndex = id => panes.findIndex(p => p.id === id);

  // Keep the layout to shells that exist, with at least one pane while any
  // shell is open.
  function normalize() {
    order = order.filter(id => shells.has(id));
    for (const id of shells.keys()) {
      if (!order.includes(id)) order.push(id);
    }
    const seen = new Set();
    panes = panes.filter(p => shells.has(p.id) && !seen.has(p.id) && seen.add(p.id)).slice(0, maxPanes);
    panes.forEach(p => {
      p.size = Number.isFinite(p.size) && p.size > 0 ? p.size : 1;
    });
    if (panes.length === 0 && order.length > 0) {
      panes = [{ id: order[0], size: 1 }];
    }
    if (!focused || paneIndex(focused) < 0) {
      focused = panes[0]?.id ?? null;
    }
  }

  function render() {
    normalize();
    for (const id of order) {
      const shell = shells.get(id);
      tabList.append(shell.tab);
      const shown = paneIndex(id) >= 0;
      shell.tab.toggleAttribute('data-shown', shown);
      shell.tab.toggleAttribute('data-active', id === focused);
      shell.select.setAttribute('aria-selected', String(id === focused));
      shell.select.tabIndex = id === focused ? 0 : -1;
    }
    // Rebuild the panes around the shells' screens, which move rather than
    // redraw.
    for (const shell of shells.values()) {
      parking.append(shell.screen);
    }
    panesEl.replaceChildren();
    panesEl.dataset.count = String(panes.length);
    panes.forEach((p, i) => {
      if (i > 0) {
        panesEl.append(divider(i - 1));
      }
      panesEl.append(paneElement(shells.get(p.id), p));
    });
    updateControls();
    showStatus();
    saveLayout();
    fontReady.then(() => {
      for (const p of panes) {
        const shell = shells.get(p.id);
        if (shell) {
          openTerminal(shell);
          shell.fit.fit();
        }
      }
      shells.get(focused)?.term.focus();
    });
  }

  function paneElement(shell, pane) {
    const el = document.createElement('section');
    el.className = 'terminal-pane';
    el.dataset.pane = shell.id;
    el.style.flexGrow = String(pane.size);
    el.toggleAttribute('data-focused', shell.id === focused);
    el.setAttribute('aria-label', label(shell));

    const header = document.createElement('header');
    header.className = 'terminal-pane-header';
    header.draggable = true;
    header.title = 'Drag beside another pane to rearrange';
    const dot = document.createElement('span');
    dot.className = 'terminal-tab-dot';
    dot.setAttribute('aria-hidden', 'true');
    const name = document.createElement('span');
    name.className = 'terminal-pane-name';
    name.textContent = label(shell);
    shell.paneName = name;
    header.append(dot, name);
    if (panes.length > 1) {
      const close = document.createElement('button');
      close.type = 'button';
      close.className = 'terminal-pane-close';
      close.title = 'Hide this pane; the shell keeps running';
      close.setAttribute('aria-label', `Hide ${label(shell)} pane`);
      close.textContent = '×';
      close.addEventListener('click', () => {
        panes.splice(paneIndex(shell.id), 1);
        render();
      });
      header.append(close);
    }
    header.addEventListener('dragstart', event => startDrag(event, shell));
    header.addEventListener('dragend', endDrag);

    const body = document.createElement('div');
    body.className = 'terminal-pane-body';
    body.append(shell.screen);
    el.append(header, body);
    el.dataset.state = shell.state;

    el.addEventListener('pointerdown', () => focus(shell));
    el.addEventListener('dragover', event => overPane(event, el));
    el.addEventListener('dragleave', event => {
      if (!el.contains(event.relatedTarget)) delete el.dataset.drop;
    });
    el.addEventListener('drop', event => dropOnPane(event, el));
    return el;
  }

  function divider(i) {
    const el = document.createElement('div');
    el.className = 'terminal-divider';
    el.setAttribute('role', 'separator');
    el.setAttribute('aria-orientation', 'vertical');
    el.setAttribute('aria-label', 'Resize panes');
    el.tabIndex = 0;
    el.addEventListener('pointerdown', event => startResize(event, el, i));
    el.addEventListener('keydown', event => {
      const step = event.key === 'ArrowLeft' ? -0.05 : event.key === 'ArrowRight' ? 0.05 : 0;
      if (step) {
        event.preventDefault();
        resize(i, step * total());
      }
    });
    el.addEventListener('dblclick', () => {
      const even = (panes[i].size + panes[i + 1].size) / 2;
      panes[i].size = even;
      panes[i + 1].size = even;
      applySizes();
    });
    return el;
  }

  const total = () => panes.reduce((sum, p) => sum + p.size, 0);

  // resize moves the divider after pane i by delta, in size units.
  function resize(i, delta) {
    const min = total() * 0.12;
    const a = panes[i];
    const b = panes[i + 1];
    const d = Math.max(min - a.size, Math.min(b.size - min, delta));
    a.size += d;
    b.size -= d;
    applySizes();
  }

  let fitFrame = 0;
  function applySizes() {
    panesEl.querySelectorAll('.terminal-pane').forEach(el => {
      const p = panes[paneIndex(el.dataset.pane)];
      if (p) el.style.flexGrow = String(p.size);
    });
    saveLayout();
    cancelAnimationFrame(fitFrame);
    fitFrame = requestAnimationFrame(fitAll);
  }

  function fitAll() {
    for (const p of panes) {
      const shell = shells.get(p.id);
      if (shell?.opened) shell.fit.fit();
    }
  }

  function startResize(event, el, i) {
    event.preventDefault();
    el.setPointerCapture(event.pointerId);
    root.dataset.resizing = '';
    let last = event.clientX;
    const perPixel = total() / panesEl.clientWidth;
    const move = e => {
      resize(i, (e.clientX - last) * perPixel);
      last = e.clientX;
    };
    const up = () => {
      el.removeEventListener('pointermove', move);
      el.removeEventListener('pointerup', up);
      el.removeEventListener('pointercancel', up);
      delete root.dataset.resizing;
    };
    el.addEventListener('pointermove', move);
    el.addEventListener('pointerup', up);
    el.addEventListener('pointercancel', up);
  }

  // Dragging

  function startDrag(event, shell) {
    event.dataTransfer.setData(dragType, shell.id);
    event.dataTransfer.effectAllowed = 'move';
    root.dataset.dragging = '';
  }

  function endDrag() {
    delete root.dataset.dragging;
    root.querySelectorAll('[data-drop]').forEach(el => delete el.dataset.drop);
  }

  const dragged = event => event.dataTransfer.types.includes(dragType);

  function dropZone(event, el) {
    const box = el.getBoundingClientRect();
    const x = (event.clientX - box.left) / box.width;
    return x < 0.3 ? 'left' : x > 0.7 ? 'right' : 'center';
  }

  function overPane(event, el) {
    if (!dragged(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'move';
    el.dataset.drop = dropZone(event, el);
  }

  function dropOnPane(event, el) {
    if (!dragged(event)) return;
    event.preventDefault();
    const id = event.dataTransfer.getData(dragType);
    const zone = dropZone(event, el);
    endDrag();
    place(id, paneIndex(el.dataset.pane), zone);
  }

  // place shows shell id at pane index: beside it on the left or right, or
  // in it, where the shell it held moves to id's old pane, if any.
  function place(id, index, zone) {
    if (!shells.has(id) || index < 0) return;
    const target = panes[index];
    const from = paneIndex(id);
    if (zone === 'center') {
      if (from === index) return;
      if (from >= 0) {
        panes[from].id = target.id;
      }
      target.id = id;
    } else {
      if (from === index && panes.length === 1) return;
      const size = target.size;
      if (from >= 0) {
        panes.splice(from, 1);
        if (from < index) index--;
      } else if (panes.length >= maxPanes) {
        showError(`At most ${maxPanes} shells fit side by side.`);
        return;
      }
      // The new pane takes half of the one it splits.
      const pane = { id, size: size / 2 };
      if (panes[index]) panes[index].size = Math.max(panes[index].size - size / 2, size / 2);
      panes.splice(zone === 'left' ? index : index + 1, 0, pane);
    }
    focused = id;
    render();
  }

  function overTab(event, shell) {
    if (!dragged(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'move';
    const box = shell.tab.getBoundingClientRect();
    shell.tab.dataset.drop = event.clientX < box.left + box.width / 2 ? 'before' : 'after';
  }

  function dropOnTab(event, shell) {
    if (!dragged(event)) return;
    event.preventDefault();
    const id = event.dataTransfer.getData(dragType);
    const after = shell.tab.dataset.drop === 'after';
    endDrag();
    if (id === shell.id || !shells.has(id)) return;
    order = order.filter(o => o !== id);
    order.splice(order.indexOf(shell.id) + (after ? 1 : 0), 0, id);
    render();
  }

  // Shells

  function focus(shell) {
    if (focused === shell.id) return;
    focused = shell.id;
    panesEl.querySelectorAll('.terminal-pane').forEach(el => el.toggleAttribute('data-focused', el.dataset.pane === focused));
    for (const s of shells.values()) {
      s.tab.toggleAttribute('data-active', s.id === focused);
      s.select.setAttribute('aria-selected', String(s.id === focused));
      s.select.tabIndex = s.id === focused ? 0 : -1;
    }
    showStatus();
    saveLayout();
  }

  // show brings a shell on screen: its pane if it has one, otherwise in
  // place of the focused pane's shell.
  function show(shell) {
    if (paneIndex(shell.id) < 0) {
      const at = Math.max(0, paneIndex(focused));
      if (panes[at]) panes[at].id = shell.id;
      else panes.push({ id: shell.id, size: 1 });
    }
    focused = shell.id;
    if (shell.state === 'replaced' || shell.state === 'offline') {
      shell.failures = 0;
      connect(shell);
    }
    render();
  }

  function setState(shell, state) {
    shell.state = state;
    shell.tab.dataset.state = state;
    const pane = panesEl.querySelector(`[data-pane="${CSS.escape(shell.id)}"]`);
    if (pane) pane.dataset.state = state;
    if (shell.id === focused) showStatus();
  }

  function setTitle(shell, title) {
    shell.title = title;
    shell.label.textContent = label(shell);
    shell.select.title = `${shell.name} · ${title}`;
    if (shell.paneName) shell.paneName.textContent = label(shell);
    shell.tab.querySelector('.terminal-tab-close').setAttribute('aria-label', `Close ${label(shell)}`);
  }

  function showStatus() {
    const shell = shells.get(focused);
    if (!shell) {
      statusText.textContent = '';
      return;
    }
    const text = statusLabels[shell.state] ?? '';
    statusText.textContent = shell.state === 'exited' ? `${text} with code ${shell.exitCode}` : text;
    statusText.dataset.state = shell.state;
  }

  function showError(message) {
    errorText.textContent = message;
    errorText.hidden = !message;
    clearTimeout(showError.timer);
    if (message) showError.timer = setTimeout(() => showError(''), 6000);
  }

  function updateControls() {
    const full = shells.size >= maxShells;
    newButtons.forEach(b => {
      b.disabled = full;
      b.title = full ? `A session can have at most ${maxShells} shells` : 'New shell';
    });
    splitButton.disabled = full || panes.length >= maxPanes || shells.size === 0;
    empty.hidden = shells.size > 0;
    panesEl.hidden = shells.size === 0;
  }

  function socketURL(shell) {
    const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
    return `${scheme}://${location.host}${base}/${encodeURIComponent(shell.id)}/socket`;
  }

  function send(shell, data) {
    if (shell.socket?.readyState === WebSocket.OPEN) {
      shell.socket.send(data);
    }
  }

  function sendSize(shell) {
    if (shell.opened) {
      send(shell, JSON.stringify({ type: 'resize', cols: shell.term.cols, rows: shell.term.rows }));
    }
  }

  function connect(shell) {
    clearTimeout(shell.retryTimer);
    setState(shell, shell.failures ? 'reconnecting' : 'connecting');
    const socket = new WebSocket(socketURL(shell));
    socket.binaryType = 'arraybuffer';
    shell.socket = socket;
    let ended = null;
    socket.addEventListener('open', () => {
      shell.failures = 0;
      // The server replays the shell's recent output from the start.
      shell.term.reset();
      setState(shell, 'live');
      sendSize(shell);
    });
    socket.addEventListener('message', event => {
      if (event.data instanceof ArrayBuffer) {
        shell.term.write(new Uint8Array(event.data));
        return;
      }
      try {
        const msg = JSON.parse(event.data);
        if (msg.type === 'title' && msg.title) setTitle(shell, msg.title);
        if (msg.type === 'end') ended = msg;
      } catch {
        // Ignore what this page does not understand.
      }
    });
    socket.addEventListener('close', () => {
      if (shell.socket !== socket || shell.closing) {
        return;
      }
      shell.socket = null;
      switch (ended?.reason) {
        case 'exited':
          shell.exitCode = ended.code ?? 0;
          shell.term.write(`\r\n\x1b[2m[shell exited with code ${shell.exitCode}]\x1b[0m\r\n`);
          setState(shell, 'exited');
          return;
        case 'replaced':
          // Another window took the shell; take it back only when asked.
          setState(shell, 'replaced');
          return;
        case 'closed':
          remove(shell);
          return;
      }
      // Lost or dropped for falling behind: try again, backing off.
      shell.failures = (shell.failures ?? 0) + 1;
      if (shell.failures > 6) {
        setState(shell, 'offline');
        return;
      }
      setState(shell, 'reconnecting');
      shell.retryTimer = setTimeout(() => connect(shell), Math.min(10000, 500 * 2 ** shell.failures));
    });
  }

  function add(info) {
    const tab = document.createElement('div');
    tab.className = 'terminal-tab';
    tab.draggable = true;
    const select = document.createElement('button');
    select.type = 'button';
    select.className = 'terminal-tab-select';
    select.setAttribute('role', 'tab');
    select.id = `terminal-tab-${info.id}`;
    const dot = document.createElement('span');
    dot.className = 'terminal-tab-dot';
    dot.setAttribute('aria-hidden', 'true');
    const name = document.createElement('span');
    name.className = 'terminal-tab-label';
    select.append(dot, name);
    const close = document.createElement('button');
    close.type = 'button';
    close.className = 'terminal-tab-close';
    close.title = 'Close shell';
    close.textContent = '×';
    tab.append(select, close);

    const screen = document.createElement('div');
    screen.className = 'terminal-screen';
    screen.id = `terminal-screen-${info.id}`;
    screen.setAttribute('role', 'tabpanel');
    screen.setAttribute('aria-labelledby', select.id);
    select.setAttribute('aria-controls', screen.id);
    parking.append(screen);

    const term = new window.Terminal({
      fontFamily: '"Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace',
      fontSize: 13,
      lineHeight: 1.2,
      cursorBlink: true,
      scrollback: 5000,
      theme,
    });
    const fit = new window.FitAddon.FitAddon();
    term.loadAddon(fit);
    const shell = {
      id: info.id, name: info.name, title: '', tab, select, label: name, screen, term, fit,
      opened: false, state: 'connecting', failures: 0, exitCode: info.exitCode ?? 0,
    };
    setTitle(shell, info.title || '');
    term.onData(data => send(shell, encoder.encode(data)));
    term.onBinary(data => send(shell, Uint8Array.from(data, c => c.charCodeAt(0))));
    term.onResize(() => sendSize(shell));
    term.textarea?.addEventListener('focus', () => focus(shell));
    select.addEventListener('click', () => show(shell));
    select.addEventListener('keydown', event => moveTab(shell, event));
    close.addEventListener('click', () => closeShell(shell));
    tab.addEventListener('dragstart', event => startDrag(event, shell));
    tab.addEventListener('dragend', endDrag);
    tab.addEventListener('dragover', event => overTab(event, shell));
    tab.addEventListener('dragleave', () => delete tab.dataset.drop);
    tab.addEventListener('drop', event => dropOnTab(event, shell));
    shells.set(info.id, shell);
    connect(shell);
    return shell;
  }

  // A terminal opens on its first showing, so xterm.js measures a visible
  // element.
  function openTerminal(shell) {
    if (shell.opened) {
      return;
    }
    shell.opened = true;
    shell.term.open(shell.screen);
    shell.term.textarea?.addEventListener('focus', () => focus(shell));
    try {
      const webgl = new window.WebglAddon.WebglAddon();
      webgl.onContextLoss(() => webgl.dispose());
      shell.term.loadAddon(webgl);
    } catch {
      // Without WebGL, xterm.js draws with the DOM.
    }
  }

  // Arrow keys move between tabs; with Alt they move the tab itself.
  function moveTab(shell, event) {
    const at = order.indexOf(shell.id);
    let to = -1;
    if (event.key === 'ArrowRight') to = (at + 1) % order.length;
    if (event.key === 'ArrowLeft') to = (at - 1 + order.length) % order.length;
    if (event.key === 'Home') to = 0;
    if (event.key === 'End') to = order.length - 1;
    if (to < 0) return;
    event.preventDefault();
    if (event.altKey) {
      order.splice(at, 1);
      order.splice(to, 0, shell.id);
      render();
      shell.select.focus();
      return;
    }
    const next = shells.get(order[to]);
    show(next);
    next.select.focus();
  }

  function remove(shell) {
    shell.closing = true;
    clearTimeout(shell.retryTimer);
    shell.socket?.close();
    shell.term.dispose();
    shell.tab.remove();
    shell.screen.remove();
    shells.delete(shell.id);
    const at = paneIndex(shell.id);
    if (at >= 0) {
      // Another shell not on screen takes the pane, if there is one.
      const spare = order.find(id => id !== shell.id && paneIndex(id) < 0);
      if (spare) panes[at].id = spare;
      else panes.splice(at, 1);
    }
    if (focused === shell.id) focused = null;
    render();
  }

  async function closeShell(shell) {
    showError('');
    try {
      const res = await fetch(`${base}/${encodeURIComponent(shell.id)}/close`, { method: 'POST' });
      if (!res.ok && res.status !== 404) {
        throw new Error(String(res.status));
      }
      remove(shell);
    } catch {
      showError(`${label(shell)} could not be closed. Try again.`);
    }
  }

  // newShell opens a shell in the focused pane, or beside it to split.
  async function newShell(split) {
    showError('');
    newButtons.forEach(b => { b.disabled = true; });
    splitButton.disabled = true;
    try {
      const res = await fetch(base, { method: 'POST', headers: { Accept: 'application/json' } });
      const body = await res.json().catch(() => ({}));
      if (!res.ok) {
        showError(body.error || 'The shell could not be started.');
        return;
      }
      const shell = add(body);
      order.push(shell.id);
      const at = paneIndex(focused);
      if (split && at >= 0 && panes.length < maxPanes) {
        const half = panes[at].size / 2;
        panes[at].size = half;
        panes.splice(at + 1, 0, { id: shell.id, size: half });
        focused = shell.id;
        render();
      } else {
        show(shell);
      }
    } catch {
      showError('The shell could not be started. Check your connection and try again.');
    } finally {
      updateControls();
    }
  }

  newButtons.forEach(b => b.addEventListener('click', () => newShell(false)));
  splitButton.addEventListener('click', () => newShell(true));
  new ResizeObserver(() => {
    cancelAnimationFrame(fitFrame);
    fitFrame = requestAnimationFrame(fitAll);
  }).observe(panesEl);

  let initial = [];
  try {
    initial = JSON.parse(root.dataset.terminalShells || '[]');
  } catch {
    initial = [];
  }
  initial.forEach(add);
  const saved = loadLayout();
  order = Array.isArray(saved.order) ? saved.order : [];
  panes = Array.isArray(saved.panes) ? saved.panes.filter(p => p && typeof p.id === 'string') : [];
  focused = typeof saved.focused === 'string' ? saved.focused : null;
  render();
  if (shells.size === 0) {
    // Opening the tab gives you a shell straight away.
    newShell(false);
  }

  // Closing the page leaves the shells running on the server.
  window.addEventListener('pagehide', () => {
    for (const shell of shells.values()) {
      shell.closing = true;
      shell.socket?.close();
    }
  });
  // A page restored from the back-forward cache has closed sockets: load it
  // afresh to reconnect.
  window.addEventListener('pageshow', event => {
    if (event.persisted) {
      location.reload();
    }
  });
})();
