import type { components } from "@/core/api";

export type Session = components["schemas"]["Session"];
export type SessionEvent = components["schemas"]["SessionEvent"];
export type SessionToolCall = components["schemas"]["SessionToolCall"];
export type SessionPlanEntry = components["schemas"]["SessionPlanEntry"];
export type SessionPermission = components["schemas"]["SessionPermission"];
export type LLMProfile = components["schemas"]["LLMProfile"];
export type SessionChanges = components["schemas"]["SessionChanges"];
export type SessionChangeFile = components["schemas"]["SessionChangeFile"];
export type SessionPullRequestView =
  components["schemas"]["SessionPullRequestView"];
export type SessionPRDraft = components["schemas"]["SessionPRDraft"];
export type SessionCommand = components["schemas"]["SessionCommand"];
export type SessionWorkspaceFile =
  components["schemas"]["SessionWorkspaceFile"];
export type SessionFileReference =
  components["schemas"]["SessionFileReference"];
export type SessionAttachment = components["schemas"]["SessionAttachment"];

export type ChatItemKind =
  | "user"
  | "agent"
  | "thought"
  | "tool"
  | "plan"
  | "permission"
  | "error"
  | "note";

export type ChatItem = {
  id: string;
  itemId?: string;
  seq: number;
  kind: ChatItemKind;
  text: string;
  time: string;
  streaming?: boolean;
  truncated?: boolean;
  tool?: SessionToolCall;
  plan?: SessionPlanEntry[];
  references?: SessionFileReference[];
  images?: SessionAttachment[];
  permission?: SessionPermission;
  permissionPending?: boolean;
};

export type TranscriptState = {
  items: ChatItem[];
  indexById: Record<string, number>;
  finalizedItemIds: Record<string, true>;
  latestSeq: number;
  running: boolean;
  turnStartedAt?: string;
  activeTurnId?: string;
};

export const EMPTY_TRANSCRIPT: TranscriptState = {
  items: [],
  indexById: {},
  finalizedItemIds: {},
  latestSeq: 0,
  running: false,
};

function turnNote(reason?: string): string {
  switch (reason) {
    case undefined:
    case "":
    case "end_turn":
    case "error":
      return "";
    case "cancelled":
      return "Stopped.";
    case "max_tokens":
      return "Reached the model's output limit.";
    case "max_turn_requests":
      return "Reached the step limit for one message.";
    case "refusal":
      return "The model refused to continue.";
    default:
      return `Turn ended: ${reason}.`;
  }
}

function eventToChatItem(e: SessionEvent): ChatItem | null {
  const id = e.item_id ? `item-${e.item_id}` : `seq-${e.sequence}`;
  const text = e.text ?? "";
  const base = {
    id,
    itemId: e.item_id,
    seq: e.sequence,
    text,
    time: e.time,
    truncated: e.truncated,
  };

  switch (e.type) {
    case "user_message":
      return {
        ...base,
        kind: "user",
        references: e.references,
        images: e.images,
      };
    case "agent_message":
      return { ...base, kind: "agent", streaming: Boolean(e.delta) };
    case "agent_thought":
      return { ...base, kind: "thought", streaming: Boolean(e.delta) };
    case "tool_call":
      if (!e.tool) return null;
      return { ...base, kind: "tool", tool: e.tool };
    case "plan":
      if (!e.plan?.length) return null;
      return { ...base, kind: "plan", plan: e.plan };
    case "permission_requested":
    case "permission_resolved":
      if (!e.permission) return null;
      return {
        ...base,
        kind: "permission",
        tool: e.tool,
        permission: e.permission,
        permissionPending: e.type === "permission_requested",
        text: e.tool?.title
          ? `Permission requested: ${e.tool.title}`
          : "Permission requested before continuing",
      };
    case "error":
      return {
        ...base,
        kind: "error",
        text: text || "The harness stopped without reporting an error.",
      };
    case "profile_changed":
      return {
        ...base,
        kind: "note",
        text: e.profile?.name
          ? `Switched model to ${e.profile.name}${e.profile.model && e.profile.model !== e.profile.name ? ` · ${e.profile.model}` : ""}.`
          : "Switched models.",
      };
    case "approval_changed":
      return {
        ...base,
        kind: "note",
        text:
          text === "ask"
            ? "Approval mode: ask before running commands or editing files."
            : "Approval mode: run commands and edits automatically.",
      };
    case "turn_ended": {
      const note = turnNote(e.stop_reason);
      if (!note) return null;
      return { ...base, kind: "note", text: note };
    }
    default:
      return null;
  }
}

export function foldTranscriptEvents(
  initial: TranscriptState,
  events: readonly SessionEvent[],
): TranscriptState {
  if (events.length === 0) return initial;
  let items = initial.items;
  let indexById = initial.indexById;
  let finalizedItemIds = initial.finalizedItemIds;
  let latestSeq = initial.latestSeq;
  let running = initial.running;
  let turnStartedAt = initial.turnStartedAt;
  let activeTurnId = initial.activeTurnId;
  let cloned = false;

  const ensureClone = () => {
    if (cloned) return;
    items = [...items];
    indexById = { ...indexById };
    finalizedItemIds = { ...finalizedItemIds };
    cloned = true;
  };

  for (const e of events) {
    const isPersisted = !e.delta && !e.transient && e.sequence > 0;
    if (isPersisted && e.sequence <= latestSeq) {
      continue;
    }

    if (e.type === "turn_started") {
      running = true;
      turnStartedAt = e.time;
      if (e.item_id) {
        activeTurnId = e.item_id;
      }
    } else if (e.type === "turn_ended" || e.type === "error") {
      running = false;
      turnStartedAt = undefined;
      activeTurnId = undefined;
    }

    if (isPersisted) {
      latestSeq = Math.max(latestSeq, e.sequence);
    }

    if (e.delta && e.item_id) {
      if (finalizedItemIds[e.item_id]) {
        continue;
      }
      const id = `item-${e.item_id}`;
      const existingIdx = indexById[id];
      if (existingIdx !== undefined) {
        ensureClone();
        const prev = items[existingIdx];
        items[existingIdx] = {
          ...prev,
          text: prev.text + (e.text ?? ""),
          time: e.time,
          streaming: true,
        };
        continue;
      }
      const created = eventToChatItem(e);
      if (created) {
        ensureClone();
        indexById[created.id] = items.length;
        items.push(created);
      }
      continue;
    }

    if (e.transient && e.item_id && finalizedItemIds[e.item_id]) {
      continue;
    }

    const item = eventToChatItem(e);
    if (item) {
      ensureClone();
      if (isPersisted && e.item_id) {
        finalizedItemIds[e.item_id] = true;
      }
      const existingIdx = indexById[item.id];
      if (existingIdx !== undefined) {
        items[existingIdx] = item;
      } else {
        indexById[item.id] = items.length;
        items.push(item);
      }
    }
  }

  if (
    !cloned &&
    latestSeq === initial.latestSeq &&
    turnStartedAt === initial.turnStartedAt &&
    activeTurnId === initial.activeTurnId &&
    running === initial.running
  ) {
    return initial;
  }

  return {
    items,
    indexById,
    finalizedItemIds,
    latestSeq,
    running,
    turnStartedAt,
    activeTurnId,
  };
}
