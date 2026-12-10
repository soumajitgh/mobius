// The session's Terminal tab (SessionTerminal in terminal.templ). Each shell
// gets a tab, an xterm.js terminal and a WebSocket to the server, which
// relays to the shell in the session's sandbox (terminalSocket in
// terminal.go). Binary messages carry the terminal's bytes; text messages
// carry resizes up and the reason a stream ended down. Every shell stays
// connected while the page is open, so none is closed as unwatched; the
// server replays a shell's recent output each time its socket opens.
(() => {
  const root = document.querySelector('[data-terminal]');
  if (!root || typeof window.Terminal !== 'function') {
    return;
  }
  const base = root.dataset.terminalUrl;
  const maxShells = Number(root.dataset.terminalMax) || 5;
  const tabList = root.querySelector('[data-terminal-tabs]');
  const screens = root.querySelector('[data-terminal-screens]');
  const statusText = root.querySelector('[data-terminal-status]');
  const empty = root.querySelector('[data-terminal-empty]');
  const errorText = root.querySelector('[data-terminal-error]');
  const newButtons = root.querySelectorAll('[data-terminal-new]');
  const activeKey = `mobius:terminal-active:${base}`;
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
  let active = null;

  const statusLabels = {
    connecting: 'Connecting…',
    live: 'Connected',
    reconnecting: 'Reconnecting…',
    exited: 'Exited',
    replaced: 'Open in another window',
    offline: 'Disconnected',
  };

  function setState(shell, state) {
    shell.state = state;
    shell.tab.dataset.state = state;
    if (shell === active) {
      showStatus();
    }
  }

  function showStatus() {
    if (!active) {
      statusText.textContent = '';
      return;
    }
    const label = statusLabels[active.state] ?? '';
    statusText.textContent = active.state === 'exited' ? `${label} with code ${active.exitCode}` : label;
    statusText.dataset.state = active.state;
  }

  function showError(message) {
    errorText.textContent = message;
    errorText.hidden = !message;
  }

  function updateControls() {
    const full = shells.size >= maxShells;
    newButtons.forEach(b => {
      b.disabled = full;
      b.title = full ? `A session can have at most ${maxShells} shells` : 'New shell';
    });
    empty.hidden = shells.size > 0;
    screens.hidden = shells.size === 0;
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
        if (msg.type === 'end') {
          ended = msg;
        }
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
    const select = document.createElement('button');
    select.type = 'button';
    select.className = 'terminal-tab-select';
    select.setAttribute('role', 'tab');
    select.setAttribute('aria-selected', 'false');
    select.id = `terminal-tab-${info.id}`;
    const dot = document.createElement('span');
    dot.className = 'terminal-tab-dot';
    dot.setAttribute('aria-hidden', 'true');
    const name = document.createElement('span');
    name.textContent = info.name;
    select.append(dot, name);
    const close = document.createElement('button');
    close.type = 'button';
    close.className = 'terminal-tab-close';
    close.setAttribute('aria-label', `Close ${info.name}`);
    close.title = 'Close shell';
    close.textContent = '×';
    tab.append(select, close);
    tabList.append(tab);

    const screen = document.createElement('div');
    screen.className = 'terminal-screen';
    screen.id = `terminal-screen-${info.id}`;
    screen.setAttribute('role', 'tabpanel');
    screen.setAttribute('aria-labelledby', select.id);
    screen.hidden = true;
    select.setAttribute('aria-controls', screen.id);
    screens.append(screen);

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
    const shell = { id: info.id, name: info.name, tab, select, screen, term, fit, opened: false, state: 'connecting', failures: 0 };
    term.onData(data => send(shell, encoder.encode(data)));
    term.onBinary(data => send(shell, Uint8Array.from(data, c => c.charCodeAt(0))));
    term.onResize(() => sendSize(shell));
    select.addEventListener('click', () => activate(shell));
    select.addEventListener('keydown', event => moveTab(shell, event));
    close.addEventListener('click', () => closeShell(shell));
    shells.set(info.id, shell);

    if (info.running === false) {
      shell.exitCode = info.exitCode;
    }
    connect(shell);
    updateControls();
    return shell;
  }

  // A terminal opens on its first showing, so xterm.js measures a visible
  // element.
  function open(shell) {
    if (shell.opened) {
      return;
    }
    shell.opened = true;
    shell.term.open(shell.screen);
    try {
      const webgl = new window.WebglAddon.WebglAddon();
      webgl.onContextLoss(() => webgl.dispose());
      shell.term.loadAddon(webgl);
    } catch {
      // Without WebGL, xterm.js draws with the DOM.
    }
  }

  function activate(shell) {
    if (!shell) {
      active = null;
      showStatus();
      return;
    }
    active = shell;
    for (const s of shells.values()) {
      const current = s === shell;
      s.screen.hidden = !current;
      s.select.setAttribute('aria-selected', String(current));
      s.select.tabIndex = current ? 0 : -1;
      s.tab.toggleAttribute('data-active', current);
    }
    try {
      sessionStorage.setItem(activeKey, shell.id);
    } catch {
      // Storage may be disabled.
    }
    fontReady.then(() => {
      open(shell);
      shell.fit.fit();
      shell.term.focus();
    });
    if (shell.state === 'replaced' || shell.state === 'offline') {
      shell.failures = 0;
      connect(shell);
    }
    showStatus();
  }

  function moveTab(shell, event) {
    const list = [...shells.values()];
    const at = list.indexOf(shell);
    let next = null;
    if (event.key === 'ArrowRight') next = list[(at + 1) % list.length];
    if (event.key === 'ArrowLeft') next = list[(at - 1 + list.length) % list.length];
    if (event.key === 'Home') next = list[0];
    if (event.key === 'End') next = list[list.length - 1];
    if (next) {
      event.preventDefault();
      activate(next);
      next.select.focus();
    }
  }

  function remove(shell) {
    const list = [...shells.values()];
    const at = list.indexOf(shell);
    shell.closing = true;
    clearTimeout(shell.retryTimer);
    shell.socket?.close();
    shell.term.dispose();
    shell.tab.remove();
    shell.screen.remove();
    shells.delete(shell.id);
    updateControls();
    if (active === shell) {
      const rest = [...shells.values()];
      activate(rest[Math.min(at, rest.length - 1)] ?? null);
    }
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
      showError(`${shell.name} could not be closed. Try again.`);
    }
  }

  async function newShell() {
    showError('');
    newButtons.forEach(b => { b.disabled = true; });
    try {
      const res = await fetch(base, { method: 'POST', headers: { Accept: 'application/json' } });
      const body = await res.json().catch(() => ({}));
      if (!res.ok) {
        showError(body.error || 'The shell could not be started.');
        return;
      }
      activate(add(body));
    } catch {
      showError('The shell could not be started. Check your connection and try again.');
    } finally {
      updateControls();
    }
  }

  newButtons.forEach(b => b.addEventListener('click', newShell));
  new ResizeObserver(() => {
    if (active?.opened && !active.screen.hidden) {
      active.fit.fit();
    }
  }).observe(screens);

  let initial = [];
  try {
    initial = JSON.parse(root.dataset.terminalShells || '[]');
  } catch {
    initial = [];
  }
  initial.forEach(add);
  updateControls();
  if (shells.size === 0) {
    // Opening the tab gives you a shell straight away.
    newShell();
  } else {
    let remembered = null;
    try {
      remembered = sessionStorage.getItem(activeKey);
    } catch {
      remembered = null;
    }
    activate(shells.get(remembered) ?? shells.values().next().value);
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
