// Live charts for the monitoring page. The Content-Security-Policy forbids
// inline scripts and style attributes, so chart behaviour lives here. uPlot
// draws on canvas and positions its overlay through CSSOM, which the policy
// allows. The figures around the charts are server-rendered HTML that htmx
// refreshes whenever this script fires "monitor-refresh".
(() => {
  const root = document.querySelector('[data-monitor]');
  if (!root || typeof uPlot !== 'function' || !root.querySelector('[data-chart]')) return;

  const styles = getComputedStyle(document.documentElement);
  const token = name => styles.getPropertyValue(name).trim();
  const color = slot => token(`--series-${slot}`) || token('--series-0');
  const ink = token('--chart-ink-2');
  const gridColor = token('--chart-grid');
  const axisColor = token('--chart-axis');
  const surface = token('--card');
  const started = token('--status-ready');
  const font = '11px "Geist Mono", ui-monospace, monospace';

  // A wash of a series color for area fills.
  const wash = (hex, alpha) => {
    const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
    return m ? `rgba(${parseInt(m[1], 16)},${parseInt(m[2], 16)},${parseInt(m[3], 16)},${alpha})` : hex;
  };

  const number = v => (v < 10 ? v.toFixed(1) : String(Math.round(v)));
  const pct = v => (v == null ? '—' : `${number(v)}%`);
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  const bytes = v => {
    if (v == null) return '—';
    let i = 0;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i++;
    }
    return `${i === 0 ? Math.round(v) : number(v)} ${units[i]}`;
  };
  // Axis steps for byte scales: 1, 2, 4 … 512 of each binary unit.
  const binarySteps = [];
  for (let unit = 1; unit <= 1024 ** 5; unit *= 1024) {
    for (let m = 1; m < 1024; m *= 2) binarySteps.push(m * unit);
  }

  const clock = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' });
  const clockSeconds = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  const day = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' });
  const dayTime = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });

  const state = {
    url: root.dataset.seriesUrl,
    poll: Number(root.dataset.poll) || 2000,
    live: root.hasAttribute('data-live'),
    meta: null,
    t: [],
    cols: new Map(),
    sandboxKey: '',
    paused: false,
    failures: 0,
    timer: 0,
    hovered: null,
    selectedSandbox: null,
    sandboxFilter: 'running',
    sandboxQuery: '',
    sandboxSort: 'cpu',
  };

  // ---- Data ---------------------------------------------------------------

  const columnsOf = data => {
    const out = new Map(Object.entries(data.host));
    const n = data.t.length;
    const cpuPeak = new Array(n).fill(null);
    const cpuAvg = new Array(n).fill(null);
    const memTotal = new Array(n).fill(null);

    for (const s of data.sandboxes) {
      out.set(`cpu:${s.id}`, s.cpu);
      out.set(`mem:${s.id}`, s.mem);
    }

    for (let i = 0; i < n; i++) {
      let peak = null;
      let cpuSum = 0;
      let cpuCount = 0;
      let memSum = 0;
      let memCount = 0;
      for (const s of data.sandboxes) {
        const c = s.cpu?.[i];
        if (c != null) {
          peak = peak == null ? c : Math.max(peak, c);
          cpuSum += c;
          cpuCount++;
        }
        const m = s.mem?.[i];
        if (m != null) {
          memSum += m;
          memCount++;
        }
      }
      if (cpuCount > 0) {
        cpuPeak[i] = peak;
        cpuAvg[i] = Math.round((cpuSum / cpuCount) * 100) / 100;
      }
      if (memCount > 0) {
        memTotal[i] = memSum;
      }
    }

    out.set('sandbox:cpu:peak', cpuPeak);
    out.set('sandbox:cpu:avg', cpuAvg);
    out.set('sandbox:mem:total', memTotal);
    return out;
  };

  // apply merges a response. It returns false when the set of sandboxes
  // changed, in which case the caller asks for the whole range again.
  const apply = (data, full) => {
    const key = data.sandboxes.map(s => s.id).join(',');
    if (!full && key !== state.sandboxKey) return false;
    const incoming = columnsOf(data);
    if (full) {
      state.t = data.t.slice();
      state.cols = incoming;
    } else {
      data.t.forEach((t, i) => {
        const last = state.t.length - 1;
        let row;
        if (last >= 0 && t === state.t[last]) {
          row = last;
        } else if (last < 0 || t > state.t[last]) {
          state.t.push(t);
          row = last + 1;
          for (const col of state.cols.values()) col.push(null);
        } else {
          return;
        }
        for (const [name, col] of state.cols) col[row] = incoming.get(name)?.[i] ?? null;
      });
    }
    const from = data.now - data.span;
    let drop = 0;
    while (drop < state.t.length && state.t[drop] < from) drop++;
    if (drop) {
      state.t.splice(0, drop);
      for (const col of state.cols.values()) col.splice(0, drop);
    }
    state.meta = data;
    state.sandboxKey = key;
    return true;
  };

  // gapped returns uPlot data for the named columns, breaking lines where
  // samples are missing for longer than the range's gap.
  const gapped = names => {
    const cols = names.map(name => state.cols.get(name) || []);
    const xs = [];
    const out = names.map(() => []);
    for (let i = 0; i < state.t.length; i++) {
      if (i > 0 && state.t[i] - state.t[i - 1] > state.meta.gap) {
        xs.push(state.t[i - 1] + 1);
        for (const o of out) o.push(null);
      }
      xs.push(state.t[i]);
      cols.forEach((col, j) => out[j].push(col[i] ?? null));
    }
    return [xs, ...out];
  };

  const stack = arrays => {
    let below = null;
    return arrays.map(values => {
      const sums = values.map((v, i) => (v == null ? null : (below?.[i] ?? 0) + v));
      below = sums;
      return sums;
    });
  };

  // hasData reports whether a column holds any non-zero value, so a series the
  // host never reports (cache on macOS, steal outside VMs) is left out.
  const hasData = name => (state.cols.get(name) || []).some(v => v != null && v > 0);

  const latest = name => {
    const col = state.cols.get(name) || [];
    for (let i = col.length - 1; i >= 0; i--) if (col[i] != null) return col[i];
    return null;
  };

  // ---- Chart definitions --------------------------------------------------

  const sandboxes = () => state.meta.sandboxes;
  const defs = {
    'host-cpu': {
      series: () => [
        { key: 'user', label: 'User', slot: 1 },
        { key: 'system', label: 'System', slot: 2 },
        ...(hasData('other') ? [{ key: 'other', label: 'IRQ & steal', slot: 3 }] : []),
        ...(state.meta.live ? [] : [{ key: 'peak', label: 'Peak', dash: true }]),
      ],
      stacked: () => (hasData('other') ? 3 : 2),
      max: () => 100,
      format: pct,
      axis: v => `${v}%`,
      readout: () => [pct(latest('cpu')), 'busy'],
      empty: 'Collecting the first samples…',
    },
    'host-mem': {
      series: () => [
        { key: 'memUsed', label: 'In use', slot: 1 },
        ...(hasData('memCache') ? [{ key: 'memCache', label: 'Cache', slot: 2 }] : []),
      ],
      stacked: () => (hasData('memCache') ? 2 : 1),
      max: () => state.meta.memTotal,
      format: bytes,
      axis: bytes,
      incrs: binarySteps,
      readout: () => [bytes(latest('memUsed')), `of ${bytes(state.meta.memTotal)}`],
      empty: 'Collecting the first samples…',
    },
    'sandbox-cpu': {
      series: () => {
        const list = sandboxes();
        if (!list.length) return [];
        const focused = state.selectedSandbox ? list.find(s => s.id === state.selectedSandbox) : null;
        if (focused) {
          return [{ key: `cpu:${focused.id}`, label: focused.name, slot: focused.slot }];
        }
        return [
          { key: 'sandbox:cpu:avg', label: 'Average', slot: 1 },
          { key: 'sandbox:cpu:peak', label: 'Busiest', slot: 2, dash: true },
        ];
      },
      events: true,
      max: () => 100,
      format: pct,
      axis: v => `${v}%`,
      readout: () => {
        const list = sandboxes();
        const focused = state.selectedSandbox ? list.find(s => s.id === state.selectedSandbox) : null;
        if (focused) {
          const val = latest(`cpu:${focused.id}`);
          return val != null ? [pct(val), focused.name] : null;
        }
        const val = latest('sandbox:cpu:peak');
        return val != null ? [pct(val), 'busiest'] : null;
      },
      empty: 'No sandbox ran in this range.',
    },
    'sandbox-mem': {
      series: () => {
        const list = sandboxes();
        if (!list.length) return [];
        const focused = state.selectedSandbox ? list.find(s => s.id === state.selectedSandbox) : null;
        if (focused) {
          return [{ key: `mem:${focused.id}`, label: focused.name, slot: focused.slot }];
        }
        return [{ key: 'sandbox:mem:total', label: 'Total across sandboxes', slot: 1 }];
      },
      events: true,
      max: () => {
        const list = sandboxes();
        const focused = state.selectedSandbox ? list.find(s => s.id === state.selectedSandbox) : null;
        if (focused) return focused.memLimit || 0;
        const totalLimit = list.reduce((sum, s) => sum + (s.memLimit || 0), 0);
        return Math.min(state.meta?.memTotal || totalLimit, totalLimit);
      },
      format: bytes,
      axis: bytes,
      incrs: binarySteps,
      readout: () => {
        const list = sandboxes();
        const focused = state.selectedSandbox ? list.find(s => s.id === state.selectedSandbox) : null;
        if (focused) {
          const val = latest(`mem:${focused.id}`);
          return val != null ? [bytes(val), `of ${bytes(focused.memLimit)}`] : null;
        }
        const val = latest('sandbox:mem:total');
        return val != null ? [bytes(val), 'total'] : null;
      },
      empty: 'No sandbox ran in this range.',
    },
  };

  // ---- Rendering ----------------------------------------------------------

  const charts = new Map();

  const timeAxis = (u, splits) => {
    const span = state.meta.span;
    return splits.map(v => (span > 2 * 86400000 ? day.format(v) : clock.format(v)));
  };

  const tooltip = (u, chart) => {
    const tip = document.createElement('div');
    tip.className = 'chart-tooltip';
    tip.hidden = true;
    u.over.appendChild(tip);
    u.over.addEventListener('mouseenter', () => (state.hovered = u));
    u.over.addEventListener('mouseleave', () => {
      if (state.hovered === u) state.hovered = null;
      tip.hidden = true;
    });
    return () => {
      const i = u.cursor.idx;
      if (state.hovered !== u || i == null || u.data[0][i] == null) {
        tip.hidden = true;
        return;
      }
      const t = u.data[0][i];
      const title = document.createElement('div');
      title.className = 'chart-tooltip-title';
      title.textContent = state.meta.span > 6 * 3600000 ? dayTime.format(t) : clockSeconds.format(t);
      const rows = chart.series.map((s, j) => {
        const row = document.createElement('div');
        row.className = 'chart-tooltip-row';
        const swatch = document.createElement('span');
        swatch.className = 'series-swatch';
        if (s.dash) swatch.dataset.shape = 'dash';
        else swatch.dataset.slot = String(s.slot);
        const label = document.createElement('span');
        label.textContent = s.label;
        const value = document.createElement('span');
        value.textContent = chart.def.format(chart.raw[j + 1][i]);
        row.append(swatch, label, value);
        return row;
      });
      tip.replaceChildren(title, ...rows.reverse());
      tip.hidden = false;
      const left = u.cursor.left;
      const width = tip.offsetWidth;
      const x = left + 14 + width > u.over.clientWidth ? left - 14 - width : left + 14;
      const y = Math.max(0, Math.min(u.cursor.top - tip.offsetHeight / 2, u.over.clientHeight - tip.offsetHeight));
      tip.style.transform = `translate(${Math.max(0, x)}px, ${y}px)`;
    };
  };

  const drawEvents = u => {
    const events = state.meta?.events || [];
    if (!events.length) return;
    const { ctx, bbox } = u;
    const ratio = window.devicePixelRatio || 1;
    ctx.save();
    for (const e of events) {
      const x = Math.round(u.valToPos(e.t, 'x', true)) + 0.5;
      if (x < bbox.left || x > bbox.left + bbox.width) continue;
      ctx.strokeStyle = axisColor;
      ctx.lineWidth = ratio;
      ctx.beginPath();
      ctx.moveTo(x, bbox.top);
      ctx.lineTo(x, bbox.top + bbox.height);
      ctx.stroke();
      ctx.fillStyle = e.kind === 'started' ? started : ink;
      ctx.beginPath();
      ctx.arc(x, bbox.top + 3 * ratio, 3 * ratio, 0, 2 * Math.PI);
      ctx.fill();
    }
    ctx.restore();
  };

  const legendItem = (label, set) => {
    const li = document.createElement('li');
    const swatch = document.createElement('span');
    swatch.className = 'series-swatch';
    swatch.setAttribute('aria-hidden', 'true');
    set(swatch);
    li.append(swatch, label);
    return li;
  };

  const renderLegend = (figure, chart) => {
    const items = chart.series.map(s =>
      legendItem(s.label, swatch => (s.dash ? (swatch.dataset.shape = 'dash') : (swatch.dataset.slot = String(s.slot)))),
    );
    if (chart.def.events) items.push(legendItem('Start · stop', swatch => (swatch.dataset.shape = 'event')));
    figure.querySelector('[data-chart-key]').replaceChildren(...items);
  };

  const renderReadout = (figure, def) => {
    const readout = figure.querySelector('[data-chart-readout]');
    const value = state.t.length ? def.readout() : null;
    if (!value) {
      readout.replaceChildren();
      return;
    }
    const small = document.createElement('small');
    small.textContent = value[1];
    readout.replaceChildren(value[0], small);
  };

  const options = (plot, chart) => {
    const { def, series } = chart;
    const stacked = def.stacked?.() || 0;
    const colors = series.map(s => (s.dash ? ink : color(s.slot)));
    const fills = series.map((s, i) => (i < stacked || series.length === 1 ? wash(colors[i], 0.16) : undefined));
    const bands = [];
    for (let i = 1; i < stacked; i++) bands.push({ series: [i + 1, i], fill: fills[i] });
    let update = () => {};
    return {
      width: plot.clientWidth,
      height: plot.clientHeight,
      ms: 1,
      padding: [12, 8, 0, 0],
      legend: { show: false },
      cursor: {
        sync: { key: 'monitor' },
        drag: { x: false, y: false, setScale: false },
        points: { size: 8, width: 2, stroke: () => surface, fill: (u, i) => colors[i - 1] },
      },
      scales: {
        x: { time: true, range: () => [state.meta.now - state.meta.span, state.meta.now] },
        y: {
          range: (u, min, max) => {
            const ceiling = def.max() || 0;
            const top = Math.max(ceiling, (max || 0) * (ceiling ? 1 : 1.15));
            return [0, top > 0 ? top : 1];
          },
        },
      },
      axes: [
        { stroke: ink, font, size: 30, gap: 8, space: 84, grid: { show: false }, ticks: { show: false }, values: timeAxis },
        {
          stroke: ink,
          font,
          size: 64,
          gap: 8,
          space: 40,
          grid: { stroke: gridColor, width: 1 },
          ticks: { show: false },
          incrs: def.incrs,
          values: (u, splits) => splits.map(def.axis),
        },
      ],
      series: [
        {},
        ...series.map((s, i) => ({
          label: s.label,
          stroke: colors[i],
          width: s.dash ? 1.5 : 2,
          dash: s.dash ? [4, 4] : undefined,
          fill: fills[i],
          spanGaps: false,
          points: { show: false },
        })),
      ],
      bands,
      hooks: {
        init: [u => (update = tooltip(u, chart))],
        setCursor: [() => update()],
        draw: def.events ? [drawEvents] : [],
      },
    };
  };

  const render = () => {
    for (const figure of root.querySelectorAll('[data-chart]')) {
      const def = defs[figure.dataset.chart];
      if (!def) continue;
      const plot = figure.querySelector('[data-chart-plot]');
      const message = figure.querySelector('[data-chart-message]');
      const series = def.series();
      let chart = charts.get(figure);
      const signature = JSON.stringify(series);
      if (!chart || chart.signature !== signature) {
        chart?.u?.destroy();
        chart = { def, series, signature, u: null, raw: null };
        charts.set(figure, chart);
        renderLegend(figure, chart);
      }
      renderReadout(figure, def);
      if (!state.t.length || !series.length) {
        chart.u?.destroy();
        chart.u = null;
        message.textContent = state.t.length && !series.length ? def.empty : 'Collecting the first samples…';
        continue;
      }
      message.textContent = '';
      chart.raw = gapped(series.map(s => s.key));
      const stacked = def.stacked?.() || 0;
      const plotted = stacked
        ? [chart.raw[0], ...stack(chart.raw.slice(1, stacked + 1)), ...chart.raw.slice(stacked + 1)]
        : chart.raw;
      if (chart.u) chart.u.setData(plotted);
      else chart.u = new uPlot(options(plot, chart), plotted, plot);
    }
  };

  const resize = new ResizeObserver(entries => {
    for (const entry of entries) {
      const chart = charts.get(entry.target.closest('[data-chart]'));
      chart?.u?.setSize({ width: entry.target.clientWidth, height: entry.target.clientHeight });
    }
  });
  for (const plot of root.querySelectorAll('[data-chart-plot]')) resize.observe(plot);

  // ---- Polling ------------------------------------------------------------

  const indicator = document.querySelector('[data-live-indicator]');
  const indicatorLabel = document.querySelector('[data-live-label]');
  const labels = { live: 'Live', auto: 'Auto-refresh', offline: 'Reconnecting', connecting: 'Connecting' };
  const setIndicator = mode => {
    indicator.hidden = false;
    indicator.dataset.state = mode;
    indicatorLabel.textContent = labels[mode];
  };

  const fetchSeries = async full => {
    const url = new URL(state.url, location.href);
    if (!full && state.t.length) url.searchParams.set('after', String(state.t[state.t.length - 1]));
    const response = await fetch(url, {
      headers: { Accept: 'application/json' },
      cache: 'no-store',
      credentials: 'same-origin',
      redirect: 'error',
    });
    if (!response.ok) throw new Error(`series: ${response.status}`);
    return response.json();
  };

  const tick = async () => {
    clearTimeout(state.timer);
    if (state.paused || document.hidden) return;
    try {
      const full = !state.meta;
      if (!apply(await fetchSeries(full), full)) apply(await fetchSeries(true), true);
      state.failures = 0;
      setIndicator(state.live ? 'live' : 'auto');
      render();
    } catch {
      state.failures++;
      setIndicator('offline');
    }
    const delay = state.failures ? Math.min(30000, state.poll * 2 ** state.failures) : state.poll;
    state.timer = setTimeout(tick, delay);
  };

  // Server-rendered figures refresh every five seconds while visible.
  setInterval(() => {
    if (!document.hidden && window.htmx) window.htmx.trigger(document.body, 'monitor-refresh');
  }, 5000);

  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) tick();
  });

  // ---- Sandbox table filter, sort & focus inspector -----------------------

  const focusBar = root.querySelector('[data-sandbox-focus-bar]');
  const focusName = root.querySelector('[data-sandbox-focus-name]');
  const focusSwatch = root.querySelector('[data-sandbox-focus-swatch]');
  const focusClear = root.querySelector('[data-sandbox-focus-clear]');
  const filterButtons = Array.from(root.querySelectorAll('[data-sandbox-filter]'));
  const searchInput = root.querySelector('[data-sandbox-search]');
  const sortSelect = root.querySelector('[data-sandbox-sort]');

  const syncSandboxTable = () => {
    const tbody = root.querySelector('#monitor-sandboxes tbody');
    if (!tbody) return;
    const rows = Array.from(tbody.querySelectorAll('tr[data-sandbox-id]'));
    const runningCount = rows.filter(r => r.hasAttribute('data-running')).length;

    // Default to "all" when nothing is running so the table isn't empty.
    const effectiveFilter = state.sandboxFilter === 'running' && runningCount === 0 ? 'all' : state.sandboxFilter;
    filterButtons.forEach(btn => {
      const mode = btn.dataset.sandboxFilter;
      btn.setAttribute('aria-pressed', String(mode === effectiveFilter));
      if (mode === 'running') btn.textContent = `Running (${runningCount})`;
      if (mode === 'all') btn.textContent = `All (${rows.length})`;
    });

    const q = state.sandboxQuery.trim().toLowerCase();
    rows.sort((a, b) => {
      const aRun = a.hasAttribute('data-running') ? 1 : 0;
      const bRun = b.hasAttribute('data-running') ? 1 : 0;
      if (aRun !== bRun) return bRun - aRun;
      if (state.sandboxSort === 'mem') {
        return Number(b.dataset.sandboxMem || 0) - Number(a.dataset.sandboxMem || 0);
      }
      if (state.sandboxSort === 'name') {
        return (a.dataset.sandboxName || '').localeCompare(b.dataset.sandboxName || '');
      }
      return Number(b.dataset.sandboxCpu || 0) - Number(a.dataset.sandboxCpu || 0);
    });
    rows.forEach(r => tbody.appendChild(r));

    for (const row of rows) {
      const isRunning = row.hasAttribute('data-running');
      const matchesFilter = effectiveFilter === 'all' || isRunning;
      const hay = `${row.dataset.sandboxName || ''} ${row.dataset.sandboxProject || ''}`.toLowerCase();
      const matchesQuery = !q || hay.includes(q);
      row.hidden = !(matchesFilter && matchesQuery);
      row.dataset.selected = row.dataset.sandboxId === state.selectedSandbox ? 'true' : 'false';
    }

    if (focusBar) {
      const selectedRow = state.selectedSandbox
        ? rows.find(r => r.dataset.sandboxId === state.selectedSandbox)
        : null;
      if (selectedRow) {
        focusBar.hidden = false;
        if (focusName) focusName.textContent = selectedRow.dataset.sandboxName || state.selectedSandbox;
        if (focusSwatch) focusSwatch.dataset.slot = selectedRow.dataset.sandboxSlot || '0';
      } else {
        focusBar.hidden = true;
      }
    }
  };

  root.addEventListener('click', event => {
    if (event.target.closest('a, button, input, select')) return;
    const row = event.target.closest('#monitor-sandboxes tbody tr[data-sandbox-id]');
    if (!row) return;
    const id = row.dataset.sandboxId;
    state.selectedSandbox = state.selectedSandbox === id ? null : id;
    syncSandboxTable();
    render();
  });

  filterButtons.forEach(btn => {
    btn.addEventListener('click', () => {
      state.sandboxFilter = btn.dataset.sandboxFilter;
      syncSandboxTable();
    });
  });

  searchInput?.addEventListener('input', () => {
    state.sandboxQuery = searchInput.value;
    syncSandboxTable();
  });

  sortSelect?.addEventListener('change', () => {
    state.sandboxSort = sortSelect.value;
    syncSandboxTable();
  });

  focusClear?.addEventListener('click', () => {
    state.selectedSandbox = null;
    syncSandboxTable();
    render();
  });

  document.body.addEventListener('htmx:oobAfterSwap', syncSandboxTable);

  syncSandboxTable();
  setIndicator('connecting');
  tick();
})();
