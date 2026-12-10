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
    let after = '0';

    return {
      running: false,
      sending: false,
      switching: false,
      connected: false,
      detached: false,
      error: '',

      get idle() {
        return !this.running;
      },

      get hint() {
        if (this.$root.dataset.stream && !this.connected) {
          return 'Reconnecting to the session…';
        }
        return this.running ? 'The agent is working. Stop it to send a new message.' : 'Enter sends · Shift+Enter adds a line';
      },

      init() {
        const root = this.$root;
        this.running = root.dataset.running === 'true';
        after = root.dataset.after || '0';
        this.$refs.log.addEventListener('scroll', () => {
          const log = this.$refs.log;
          this.detached = log.scrollHeight - log.scrollTop - log.clientHeight > followSlack;
        }, { passive: true });
        this.scrollToEnd();
        if (root.dataset.stream) {
          this.connect(root.dataset.stream);
        }
      },

      destroy() {
        if (source) {
          source.close();
          source = null;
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
        });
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
        event.target.form.requestSubmit();
      },

      async send(event) {
        const form = event.target;
        const input = this.$refs.input;
        if (this.sending || this.running || this.switching || input.disabled || !input.value.trim()) {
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
          select.value = select.dataset.current;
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
            select.value = select.dataset.current;
            this.error = settingProblem(select.name, response.status);
          }
        } catch {
          select.value = select.dataset.current;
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
});
