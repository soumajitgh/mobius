// Turns each thinking level <select> into a stepped slider. The select stays
// in the form, hidden, and holds the value: the slider sets its selected
// option and fires change, so saving and form posts work as before. Without
// JavaScript the select shows as it is.
//
// The thumb follows the pointer while dragged and springs to the nearest stop
// on release. Ticks up to the level light in a ripple, the track takes the
// level's colour, and the level name slides in from the side it moved
// towards. thinking-saved from profiles.js draws a check beside the name.
(() => {
  const selector = 'select[data-thinking-select], select[data-thinking-options]';
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
  const levelKeys = { 'Provider default': 'default', Default: 'default', Low: 'low', Medium: 'medium', High: 'high', 'Extra high': 'xhigh' };
  const svg = 'http://www.w3.org/2000/svg';
  let ids = 0;

  function element(tag, className, attributes = {}) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, value);
    return node;
  }

  function checkIcon() {
    const icon = document.createElementNS(svg, 'svg');
    icon.setAttribute('viewBox', '0 0 24 24');
    icon.setAttribute('class', 'tslider-check');
    icon.setAttribute('aria-hidden', 'true');
    const path = document.createElementNS(svg, 'path');
    path.setAttribute('d', 'm5 12.5 4.5 4.5L19 7.5');
    path.setAttribute('pathLength', '1');
    icon.append(path);
    return icon;
  }

  function enhance(select) {
    if (select.dataset.sliderReady) return;
    select.dataset.sliderReady = 'true';

    const field = select.parentElement;
    const id = `tslider-${++ids}`;
    const root = element('div', 'tslider');
    const head = element('div', 'tslider-head');
    const labelText = select.dataset.sliderLabel ?? '';
    if (labelText) head.append(element('span', 'tslider-label', { id: `${id}-label` }));
    if (labelText) head.firstChild.textContent = labelText;
    const valueBox = element('span', 'tslider-value', { 'aria-hidden': 'true' });
    const check = checkIcon();
    head.append(valueBox, check);

    const control = element('div', 'tslider-control', {
      role: 'slider',
      tabindex: '0',
      'aria-label': select.getAttribute('aria-label') ?? (labelText || 'Thinking level'),
      'aria-orientation': 'horizontal',
    });
    const track = element('div', 'tslider-track');
    const fill = element('div', 'tslider-fill');
    const ticks = element('div', 'tslider-ticks');
    const thumb = element('div', 'tslider-thumb');
    track.append(element('div', 'tslider-rail'), fill, ticks, thumb);
    control.append(track);
    root.append(head, control);
    field.classList.add('tslider-field');
    select.after(root);
    select.hidden = true;
    select.tabIndex = -1;

    let options = [];
    let index = 0;
    let dragging = false;
    let commitTimer = 0;

    const supported = () => options.length > 1;
    const key = i => levelKeys[options[i]?.text] ?? 'custom';

    function setPosition(fraction) {
      root.style.setProperty('--pos', String(Math.min(1, Math.max(0, fraction))));
    }

    function showValue(text, direction) {
      const next = element('span', 'tslider-value-text');
      next.textContent = text;
      const previous = valueBox.lastElementChild;
      valueBox.append(next);
      if (!previous) return;
      if (reduced.matches || !direction) {
        previous.remove();
        return;
      }
      const offset = direction > 0 ? 70 : -70;
      const timing = { duration: 260, easing: 'cubic-bezier(.2, .8, .2, 1)' };
      previous.classList.add('is-leaving');
      previous.animate([{ transform: 'translateY(0)', opacity: 1 }, { transform: `translateY(${-offset}%)`, opacity: 0 }], timing)
        .finished.then(() => previous.remove(), () => previous.remove());
      next.animate([{ transform: `translateY(${offset}%)`, opacity: 0 }, { transform: 'translateY(0)', opacity: 1 }], timing);
    }

    // Light the ticks up to the level, each a little after the last, so the
    // change ripples out from where the thumb was.
    function paintTicks(from) {
      Array.from(ticks.children).forEach((tick, i) => {
        tick.style.setProperty('--delay', `${reduced.matches ? 0 : Math.abs(i - from) * 45}ms`);
        tick.classList.toggle('is-on', i <= index);
        tick.classList.toggle('is-current', i === index);
      });
    }

    function render(next, { animate = true } = {}) {
      const from = index;
      index = Math.min(Math.max(next, 0), options.length - 1);
      root.dataset.level = key(index);
      setPosition(supported() ? index / (options.length - 1) : 0);
      paintTicks(from);
      control.setAttribute('aria-valuenow', String(index));
      control.setAttribute('aria-valuetext', options[index]?.text ?? '');
      if (from !== index || !valueBox.childElementCount) showValue(options[index]?.text ?? '', animate ? Math.sign(index - from) : 0);
    }

    // Read the options again; the profile form replaces them when its model
    // changes.
    function rebuild() {
      options = Array.from(select.options);
      ticks.replaceChildren(...options.map((option, i) => {
        const tick = element('span', 'tslider-tick', { 'aria-hidden': 'true', title: option.text });
        tick.style.setProperty('--at', String(options.length > 1 ? i / (options.length - 1) : 0));
        return tick;
      }));
      root.classList.toggle('is-unsupported', !supported());
      control.setAttribute('aria-disabled', String(!supported()));
      control.tabIndex = supported() ? 0 : -1;
      control.setAttribute('aria-valuemin', '0');
      control.setAttribute('aria-valuemax', String(Math.max(0, options.length - 1)));
      valueBox.replaceChildren();
      index = Math.max(0, select.selectedIndex);
      render(index, { animate: false });
    }

    function commit(next, { delay = 0 } = {}) {
      if (!supported()) return;
      const changed = next !== select.selectedIndex;
      render(next);
      pulse();
      clearTimeout(commitTimer);
      if (!changed) return;
      select.selectedIndex = index;
      commitTimer = setTimeout(() => {
        select.dispatchEvent(new Event('input', { bubbles: true }));
        select.dispatchEvent(new Event('change', { bubbles: true }));
      }, delay);
    }

    function pulse() {
      if (reduced.matches) return;
      thumb.classList.remove('is-pulsing');
      void thumb.offsetWidth;
      thumb.classList.add('is-pulsing');
    }

    function fractionAt(event) {
      const box = track.getBoundingClientRect();
      return box.width ? (event.clientX - box.left) / box.width : 0;
    }

    const nearest = fraction => Math.round(Math.min(1, Math.max(0, fraction)) * (options.length - 1));

    control.addEventListener('pointerdown', event => {
      if (!supported() || event.button !== 0) return;
      event.preventDefault();
      control.focus({ preventScroll: true });
      control.setPointerCapture(event.pointerId);
      dragging = true;
      root.classList.add('is-dragging');
      const fraction = fractionAt(event);
      setPosition(fraction);
      render(nearest(fraction));
      setPosition(fraction);
    });

    control.addEventListener('pointermove', event => {
      if (!dragging) return;
      const fraction = fractionAt(event);
      const next = nearest(fraction);
      if (next !== index) render(next);
      setPosition(fraction);
    });

    const release = event => {
      if (!dragging) return;
      dragging = false;
      root.classList.remove('is-dragging');
      if (control.hasPointerCapture(event.pointerId)) control.releasePointerCapture(event.pointerId);
      commit(nearest(fractionAt(event)));
    };
    control.addEventListener('pointerup', release);
    control.addEventListener('pointercancel', event => {
      if (!dragging) return;
      dragging = false;
      root.classList.remove('is-dragging');
      render(select.selectedIndex);
    });

    // Keys change the level at once and save after a pause, so holding an
    // arrow does not post every step.
    control.addEventListener('keydown', event => {
      if (!supported()) return;
      const last = options.length - 1;
      const next = {
        ArrowRight: index + 1, ArrowUp: index + 1, ArrowLeft: index - 1, ArrowDown: index - 1,
        PageUp: last, PageDown: 0, Home: 0, End: last,
      }[event.key];
      if (next === undefined) return;
      event.preventDefault();
      commit(Math.min(Math.max(next, 0), last), { delay: 400 });
    });

    select.addEventListener('thinking-saving', () => {
      root.classList.remove('is-saved', 'is-failed');
      root.classList.add('is-saving');
    });
    select.addEventListener('thinking-saved', () => {
      root.classList.remove('is-saving');
      root.classList.remove('is-saved');
      void root.offsetWidth;
      root.classList.add('is-saved');
    });
    select.addEventListener('thinking-failed', () => {
      root.classList.remove('is-saving');
      root.classList.add('is-failed');
    });
    check.addEventListener('animationend', event => {
      if (event.animationName === 'tslider-check-out') root.classList.remove('is-saved');
    });
    thumb.addEventListener('animationend', () => thumb.classList.remove('is-pulsing'));

    new MutationObserver(rebuild).observe(select, { childList: true });
    rebuild();
  }

  const init = () => document.querySelectorAll(selector).forEach(enhance);
  init();
  document.addEventListener('htmx:afterSwap', init);
})();
