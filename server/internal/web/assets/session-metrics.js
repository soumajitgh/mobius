// The session header's CPU and memory graphs. It polls the session's metrics
// route (sessionMetrics in session_metrics.go), keeps the last few minutes of
// samples and draws each as a small line in its SVG. Paths and text are set
// as attributes and textContent, which the Content-Security-Policy allows.
(() => {
  const root = document.querySelector('[data-metrics-url]');
  if (!root) {
    return;
  }
  const url = root.dataset.metricsUrl;
  const width = 64;
  const height = 20;
  // Breathing room so a flat line at 0 or 100% stays visible.
  const pad = 1.5;
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];

  const graphs = {};
  root.querySelectorAll('[data-metric]').forEach(el => {
    graphs[el.dataset.metric] = {
      el,
      line: el.querySelector('[data-metric-line]'),
      area: el.querySelector('[data-metric-area]'),
      value: el.querySelector('[data-metric-value]'),
      title: el.title,
    };
  });

  let points = [];
  let after = 0;
  let state = { span: 300000, poll: 2000, gap: 25000, memLimit: 0, cpuLimit: 0, now: Date.now() };
  let timer = null;
  let polling = false;

  function formatBytes(n) {
    let v = n;
    let unit = 0;
    while (v >= 1024 && unit < units.length - 1) {
      v /= 1024;
      unit++;
    }
    const digits = unit > 0 && v < 10 ? 1 : 0;
    return v.toFixed(digits) + ' ' + units[unit];
  }

  function formatPercent(v) {
    return (v < 10 ? v.toFixed(1) : Math.round(v).toString()) + '%';
  }

  // path draws one series, breaking the line across gaps and missing values.
  function path(key, top) {
    const from = state.now - state.span;
    const x = t => ((t - from) / state.span) * width;
    const y = v => height - pad - (Math.min(v, top) / top) * (height - 2 * pad);
    const runs = [];
    let run = null;
    let last = null;
    for (const p of points) {
      const v = p[key];
      if (v === null || v === undefined || (last !== null && p.t - last > state.gap)) {
        run = null;
      }
      if (v !== null && v !== undefined) {
        if (!run) {
          run = [];
          runs.push(run);
        }
        run.push([x(p.t), y(v)]);
        last = p.t;
      }
    }
    const fmt = ([px, py]) => px.toFixed(2) + ' ' + py.toFixed(2);
    const line = runs.map(r => 'M' + r.map(fmt).join('L')).join('');
    const area = runs
      .filter(r => r.length > 1)
      .map(r => 'M' + fmt([r[0][0], height]) + 'L' + r.map(fmt).join('L') + 'L' + fmt([r[r.length - 1][0], height]) + 'Z')
      .join('');
    return { line, area };
  }

  function latest(key) {
    for (let i = points.length - 1; i >= 0; i--) {
      const v = points[i][key];
      if (v !== null && v !== undefined) {
        return state.now - points[i].t <= state.gap ? v : null;
      }
    }
    return null;
  }

  function draw(key, top, label, detail) {
    const g = graphs[key];
    if (!g) {
      return;
    }
    const d = path(key, top);
    g.line.setAttribute('d', d.line);
    g.area.setAttribute('d', d.area);
    const v = latest(key);
    g.value.textContent = v === null ? '—' : label(v);
    g.el.title = v === null ? g.title : g.title + ' · ' + detail(v);
    g.el.toggleAttribute('data-high', v !== null && v / top >= 0.8);
  }

  function render() {
    draw('cpu', 100, formatPercent, v => {
      const limit = state.cpuLimit;
      return limit > 0 ? ((v / 100) * limit).toFixed(2) + ' of ' + limit + ' cores' : formatPercent(v);
    });
    const memMax = state.memLimit || Math.max(1, ...points.map(p => p.mem || 0));
    draw('mem', memMax, formatBytes, v => (state.memLimit ? formatBytes(v) + ' of ' + formatBytes(state.memLimit) : formatBytes(v)));
  }

  async function poll() {
    timer = null;
    polling = true;
    try {
      const response = await fetch(url + (after ? '?after=' + after : ''), { headers: { Accept: 'application/json' }, cache: 'no-store' });
      if (response.ok) {
        const data = await response.json();
        state = { span: data.span, poll: data.poll, gap: data.gap, memLimit: data.memLimit, cpuLimit: data.cpuLimit, now: data.now };
        // A point may be resent while its sample is still open; the newer copy wins.
        const fresh = data.t.map((t, i) => ({ t, cpu: data.cpu[i], mem: data.mem[i] }));
        if (fresh.length > 0) {
          const first = fresh[0].t;
          points = points.filter(p => p.t < first).concat(fresh);
          after = fresh[fresh.length - 1].t;
        }
        points = points.filter(p => p.t >= state.now - state.span);
        root.removeAttribute('data-stale');
        render();
      } else {
        root.setAttribute('data-stale', '');
      }
    } catch {
      root.setAttribute('data-stale', '');
    }
    polling = false;
    schedule();
  }

  function schedule() {
    if (timer === null && !document.hidden) {
      timer = setTimeout(poll, state.poll);
    }
  }

  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && timer === null && !polling) {
      poll();
    }
  });
  poll();
})();
