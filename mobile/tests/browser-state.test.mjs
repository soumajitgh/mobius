import assert from "node:assert/strict";
import test from "node:test";
import {
  EMPTY_BROWSER,
  activeTab,
  applyBrowserFrame,
  browserTool,
  browserViewerStatus,
  lastBrowserAction,
  pageHost,
} from "../src/features/sessions/browser/browser-state.ts";

const tab = (id, url, title = "") => ({ id, url, title });

test("frames fold into the tabs and the latest picture", () => {
  let s = applyBrowserFrame(EMPTY_BROWSER, {
    frame: "state",
    state: {
      running: true,
      tabs: [tab("a", "https://example.com/")],
      active: "a",
    },
  });
  assert.equal(activeTab(s)?.url, "https://example.com/");
  assert.equal(s.picture, undefined);

  s = applyBrowserFrame(s, {
    frame: "image",
    image: {
      tab: "a",
      width: 320,
      height: 180,
      time: "2026-12-15T10:00:00Z",
      data: "AAA",
    },
  });
  assert.deepEqual(s.picture, {
    uri: "data:image/jpeg;base64,AAA",
    tab: "a",
    width: 320,
    height: 180,
  });

  // A new tab keeps the old picture until the new tab draws.
  s = applyBrowserFrame(s, {
    frame: "state",
    state: {
      running: true,
      tabs: [tab("a", "https://example.com/"), tab("b", "about:blank")],
      active: "b",
    },
  });
  assert.equal(s.active, "b");
  assert.equal(s.picture?.tab, "a");

  // Closing the pictured tab drops its picture.
  s = applyBrowserFrame(s, {
    frame: "state",
    state: { running: true, tabs: [tab("b", "about:blank")], active: "b" },
  });
  assert.equal(s.picture, undefined);
});

test("a stopped browser or an ended stream clears the view", () => {
  const live = {
    running: true,
    tabs: [tab("a", "https://example.com/")],
    active: "a",
    picture: { uri: "x", tab: "a", width: 1, height: 1 },
    ended: false,
  };
  const stopped = applyBrowserFrame(live, {
    frame: "state",
    state: { running: false, tabs: [] },
  });
  assert.equal(stopped.running, false);
  assert.equal(stopped.picture, undefined);
  assert.equal(stopped.active, undefined);

  const ended = applyBrowserFrame(live, {
    frame: "ended",
    reason: "sandbox_stopped",
  });
  assert.equal(ended.ended, true);
  assert.equal(ended.tabs.length, 0);
});

test("a tab shows its host or the kind of page", () => {
  assert.equal(
    pageHost("https://www.Example.com:8443/path?q=1"),
    "example.com:8443",
  );
  assert.equal(pageHost("http://user:pw@localhost:3000/"), "localhost:3000");
  assert.equal(pageHost("about:blank"), "Blank page");
  assert.equal(pageHost(undefined), "Blank page");
  assert.equal(pageHost("data:text/html,<h1>hi</h1>"), "Inline page");
  assert.equal(pageHost("file:///tmp/a.html"), "Local file");
  assert.equal(pageHost("chrome://version"), "chrome://version");
});

test("browser tools are recognized under each harness's naming", () => {
  assert.equal(browserTool("browser_click"), "click");
  assert.equal(browserTool("browser_browser_navigate"), "navigate");
  assert.equal(
    browserTool("mcp__browser__browser_take_screenshot"),
    "take_screenshot",
  );
  assert.equal(browserTool("browser.browser_navigate_back"), "navigate_back");
  assert.equal(browserTool("Read file"), undefined);
  assert.equal(browserTool("mybrowser_click"), undefined);
  assert.equal(browserTool(undefined), undefined);
});

test("the dock names the agent's latest browser action", () => {
  const items = [
    { kind: "tool", tool: { title: "browser_navigate", status: "completed" } },
    { kind: "agent" },
    {
      kind: "tool",
      tool: { title: "mcp__browser__browser_click", status: "in_progress" },
    },
    { kind: "tool", tool: { title: "Edit", status: "completed" } },
  ];
  assert.deepEqual(lastBrowserAction(items), { label: "Clicking", live: true });
  assert.deepEqual(
    lastBrowserAction([
      {
        kind: "tool",
        tool: { title: "browser_install_extension", status: "completed" },
      },
    ]),
    { label: "Install extension", live: false },
  );
  assert.equal(
    lastBrowserAction([{ kind: "tool", tool: { title: "Bash" } }]),
    undefined,
  );
});

test("viewer status distinguishes reconnecting and initial open from stopped", () => {
  assert.equal(browserViewerStatus(EMPTY_BROWSER, "paused"), "");
  assert.equal(browserViewerStatus(EMPTY_BROWSER, "connecting"), "");
  assert.equal(
    browserViewerStatus(EMPTY_BROWSER, "reconnecting"),
    "Reconnecting…",
  );
  assert.equal(
    browserViewerStatus(EMPTY_BROWSER, "connected"),
    "The browser stopped.",
  );
  assert.equal(
    browserViewerStatus({ ...EMPTY_BROWSER, running: true }, "connected"),
    "",
  );
  assert.equal(
    browserViewerStatus({ ...EMPTY_BROWSER, running: true }, "reconnecting"),
    "Reconnecting…",
  );
  assert.equal(
    browserViewerStatus({ ...EMPTY_BROWSER, ended: true }, "ended"),
    "The browser stopped.",
  );
});
