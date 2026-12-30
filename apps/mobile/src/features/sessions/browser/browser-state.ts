import type { BrowserStreamState } from "../../../core/api/streams/browser-stream";
import type { components } from "../../../core/api/generated";

type BrowserStreamFrame = components["schemas"]["BrowserStreamFrame"];
type BrowserTab = components["schemas"]["BrowserTab"];

export type BrowserPicture = {
  uri: string;
  tab: string;
  width: number;
  height: number;
};

export type BrowserViewState = {
  running: boolean;
  tabs: BrowserTab[];
  active?: string;
  picture?: BrowserPicture;
  ended: boolean;
};

export const EMPTY_BROWSER: BrowserViewState = {
  running: false,
  tabs: [],
  ended: false,
};

/** Folds one stream frame into what the dock and the viewer show. */
export function applyBrowserFrame(
  state: BrowserViewState,
  frame: BrowserStreamFrame,
): BrowserViewState {
  switch (frame.frame) {
    case "state": {
      if (!frame.state) return state;
      const { running, tabs, active } = frame.state;
      // A picture of a closed tab or a stopped browser is stale.
      const keep =
        running &&
        state.picture &&
        tabs.some((t) => t.id === state.picture?.tab);
      return {
        running,
        tabs,
        active: active ?? undefined,
        picture: keep ? state.picture : undefined,
        ended: false,
      };
    }
    case "image": {
      const img = frame.image;
      if (!img || !img.data) return state;
      return {
        ...state,
        picture: {
          uri: `data:image/jpeg;base64,${img.data}`,
          tab: img.tab,
          width: img.width,
          height: img.height,
        },
      };
    }
    case "ended":
      return { ...EMPTY_BROWSER, ended: true };
    default:
      return state;
  }
}

export function activeTab(state: BrowserViewState): BrowserTab | undefined {
  return state.tabs.find((t) => t.id === state.active);
}

/** Status message shown below the full-screen browser viewer, if any. */
export function browserViewerStatus(
  view: BrowserViewState,
  streamState: BrowserStreamState,
): string {
  if (view.ended) return "The browser stopped.";
  if (streamState === "reconnecting") return "Reconnecting…";
  if (!view.running && streamState === "connected") {
    return "The browser stopped.";
  }
  return "";
}

/** The short place name a tab shows: its host, or what kind of page it is. */
export function pageHost(url: string | undefined): string {
  if (!url || url === "about:blank") return "Blank page";
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(url)?.[1]?.toLowerCase();
  if (scheme === "data") return "Inline page";
  if (scheme === "file") return "Local file";
  if (scheme !== "http" && scheme !== "https") return url;
  const host = /^[a-z]+:\/\/(?:[^@/?#]*@)?([^/?#]+)/i.exec(url)?.[1] ?? url;
  return host.replace(/^www\./i, "").toLowerCase();
}

const browserVerbs: Record<string, string> = {
  navigate: "Opening a page",
  navigate_back: "Going back",
  click: "Clicking",
  type: "Typing",
  fill_form: "Filling a form",
  select_option: "Choosing an option",
  hover: "Hovering",
  drag: "Dragging",
  press_key: "Pressing a key",
  snapshot: "Reading the page",
  take_screenshot: "Taking a screenshot",
  evaluate: "Running a script",
  run_code: "Running a script",
  wait_for: "Waiting",
  tabs: "Switching tabs",
  close: "Closing the page",
  resize: "Resizing the window",
  console_messages: "Reading the console",
  network_requests: "Reading network requests",
  handle_dialog: "Answering a dialog",
  file_upload: "Uploading a file",
};

/**
 * The browser tool a tool call's title names, such as "click" for
 * "browser_click", "browser_browser_click" or "mcp__browser__browser_click".
 */
export function browserTool(title: string | undefined): string | undefined {
  if (!title) return undefined;
  const at = title.lastIndexOf("browser_");
  if (at < 0) return undefined;
  if (at > 0 && /[a-z0-9]/i.test(title[at - 1] ?? "")) return undefined;
  const name = /^browser_([a-z_]+)/.exec(title.slice(at))?.[1];
  return name ? name.replace(/_+$/, "") : undefined;
}

export type BrowserAction = { label: string; live: boolean };

type ToolItem = {
  kind: string;
  tool?: { title?: string; status?: string };
};

/** What the agent last did in the browser, newest tool call first. */
export function lastBrowserAction(
  items: readonly ToolItem[],
): BrowserAction | undefined {
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i];
    if (item?.kind !== "tool") continue;
    const name = browserTool(item.tool?.title);
    if (!name) continue;
    const label =
      browserVerbs[name] ??
      name.charAt(0).toUpperCase() + name.slice(1).replace(/_/g, " ");
    const status = item.tool?.status;
    return { label, live: status === "pending" || status === "in_progress" };
  }
  return undefined;
}
