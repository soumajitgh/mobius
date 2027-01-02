import { useEffect, useReducer, useRef, useState } from "react";
import {
  createSessionStream,
  type SessionEvent,
  type SessionStreamFrame,
  type SessionStreamState,
} from "@mobius/api";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { navigationKeys } from "@/features/navigation";
import { api } from "@/lib/api-client";
import { env } from "@/lib/env";
import { sessionEventsQueryOptions, sessionsKeys } from "../queries";

export interface TranscriptEntry {
  key: string;
  event: SessionEvent;
  streaming?: boolean;
}

interface TranscriptState {
  sessionId: string;
  items: TranscriptEntry[];
  running: boolean;
  latestSeq: number;
}

type TranscriptAction =
  | {
      type: "hydrate";
      sessionId: string;
      events: SessionEvent[];
      running: boolean;
    }
  | { type: "event"; event: SessionEvent }
  | { type: "delta"; event: SessionEvent }
  | { type: "running"; running: boolean };

function eventKey(event: SessionEvent): string {
  if (event.item_id) return `item:${event.item_id}`;
  return `seq:${event.sequence}:${event.type}`;
}

function foldEvents(events: SessionEvent[]): {
  items: TranscriptEntry[];
  latestSeq: number;
} {
  const items: TranscriptEntry[] = [];
  const indexByKey = new Map<string, number>();
  let latestSeq = 0;

  for (const event of events) {
    if (event.sequence > latestSeq) latestSeq = event.sequence;
    const key = eventKey(event);
    const existing = indexByKey.get(key);
    if (existing !== undefined) {
      items[existing] = { key, event, streaming: false };
    } else {
      indexByKey.set(key, items.length);
      items.push({ key, event, streaming: false });
    }
  }

  return { items, latestSeq };
}

function reducer(
  state: TranscriptState,
  action: TranscriptAction,
): TranscriptState {
  switch (action.type) {
    case "hydrate": {
      const { items, latestSeq } = foldEvents(action.events);
      return {
        sessionId: action.sessionId,
        items,
        running: action.running,
        latestSeq,
      };
    }
    case "event": {
      const ev = action.event;
      const latestSeq = Math.max(state.latestSeq, ev.sequence);
      let running = state.running;
      if (ev.type === "turn_started") running = true;
      if (ev.type === "turn_ended" || ev.type === "error") running = false;

      const key = eventKey(ev);
      const idx = state.items.findIndex((item) => item.key === key);
      const nextItems = [...state.items];
      if (idx >= 0) {
        nextItems[idx] = { key, event: ev, streaming: false };
      } else {
        nextItems.push({ key, event: ev, streaming: false });
      }
      return { ...state, items: nextItems, running, latestSeq };
    }
    case "delta": {
      const ev = action.event;
      if (!ev.text) return state;
      const key = ev.item_id ? `item:${ev.item_id}` : `stream:${ev.type}`;
      const idx = state.items.findIndex((item) => item.key === key);
      const nextItems = [...state.items];
      if (idx >= 0) {
        const prev = nextItems[idx];
        nextItems[idx] = {
          key,
          streaming: true,
          event: {
            ...prev.event,
            text: (prev.event.text ?? "") + ev.text,
            time: ev.time,
          },
        };
      } else {
        nextItems.push({ key, event: ev, streaming: true });
      }
      return { ...state, items: nextItems, running: true };
    }
    case "running":
      return state.running === action.running
        ? state
        : { ...state, running: action.running };
  }
}

export function useSessionTranscript(sessionId: string, enabled: boolean) {
  const qc = useQueryClient();
  const eventsQuery = useQuery(sessionEventsQueryOptions(sessionId, enabled));
  const [streamState, setStreamState] = useState<SessionStreamState>("paused");

  const [state, dispatch] = useReducer(reducer, {
    sessionId,
    items: [],
    running: false,
    latestSeq: 0,
  });

  const latestSeqRef = useRef(0);

  useEffect(() => {
    if (!eventsQuery.data) return;
    dispatch({
      type: "hydrate",
      sessionId,
      events: eventsQuery.data.events,
      running: eventsQuery.data.lifecycle === "working",
    });
    const maxSeq = Math.max(
      eventsQuery.data.latest_sequence,
      eventsQuery.data.events.reduce(
        (max, ev) => Math.max(max, ev.sequence),
        0,
      ),
    );
    latestSeqRef.current = maxSeq;
  }, [eventsQuery.data, sessionId]);

  useEffect(() => {
    if (!enabled || !eventsQuery.isSuccess) return;

    const baseUrl =
      env.MOBIUS_WEB_API_BASE_URL ||
      (typeof window !== "undefined" ? window.location.origin : "");
    if (!baseUrl) return;

    const stream = createSessionStream(
      {
        baseUrl,
        sessionId,
        initialAfter: latestSeqRef.current,
        getAccessToken: (forceRefresh) => api.getAccessToken(forceRefresh),
      },
      {
        onState: setStreamState,
        onFrame(frame: SessionStreamFrame) {
          if (frame.session) {
            qc.setQueryData(sessionsKeys.detail(sessionId), frame.session);
            dispatch({
              type: "running",
              running: frame.session.lifecycle === "working",
            });
          }
          if (frame.frame === "event" && frame.event) {
            if (frame.event.sequence > latestSeqRef.current) {
              latestSeqRef.current = frame.event.sequence;
            }
            dispatch({ type: "event", event: frame.event });
            if (frame.event.type === "title_changed") {
              void qc.invalidateQueries({
                queryKey: sessionsKeys.detail(sessionId),
              });
              void qc.invalidateQueries({
                queryKey: navigationKeys.sessions(),
              });
            }
          } else if (frame.frame === "delta" && frame.event) {
            dispatch({ type: "delta", event: frame.event });
          } else if (frame.frame === "status" && frame.session) {
            void qc.invalidateQueries({ queryKey: navigationKeys.sessions() });
          }
        },
        async onResync() {
          const fresh = await api.sessions.listEvents(sessionId, {
            limit: 500,
          });
          dispatch({
            type: "hydrate",
            sessionId,
            events: fresh.events,
            running: fresh.lifecycle === "working",
          });
          const maxSeq = Math.max(
            fresh.latest_sequence,
            fresh.events.reduce((max, ev) => Math.max(max, ev.sequence), 0),
          );
          latestSeqRef.current = maxSeq;
          return maxSeq;
        },
      },
    );

    stream.start();
    return () => {
      stream.stop();
    };
  }, [enabled, eventsQuery.isSuccess, qc, sessionId]);

  const items = state.sessionId === sessionId ? state.items : [];
  const running = state.sessionId === sessionId ? state.running : false;

  return {
    items,
    running,
    streamState,
    isLoading: eventsQuery.isPending,
    isError: eventsQuery.isError,
    refetch: eventsQuery.refetch,
  };
}
