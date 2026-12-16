import { useCallback, useEffect, useMemo, useState } from "react";

import {
  loadCommandUsage,
  recordCommandUsage,
  type CommandUsageRecord,
} from "@/core/settings/db";

import {
  rankCommands,
  type CommandRankingContext,
} from "../composer/command-ranking";
import type { TranscriptToolSignal } from "../files/file-tree-model";
import type {
  SessionCommand,
  TranscriptState,
  Session,
} from "../conversation/transcript";
import { useSessionCommands } from "../hooks/use-session";

export function useCommandSuggestions(
  session: Session | undefined,
  commandsQuery: ReturnType<typeof useSessionCommands>,
  transcript: TranscriptState,
  changedFileCount: number,
  draft: string,
) {
  const [commandUsage, setCommandUsage] = useState<CommandUsageRecord[]>([]);
  const sessionHarnessKind = session?.harness_kind;
  const sessionProjectId = session?.project_id;
  useEffect(() => {
    if (!sessionHarnessKind) return;
    let mounted = true;
    void loadCommandUsage(sessionHarnessKind).then((rows) => {
      if (mounted) setCommandUsage(rows);
    });
    return () => {
      mounted = false;
    };
  }, [sessionHarnessKind]);

  const commands = useMemo<readonly SessionCommand[]>(
    () => commandsQuery.data?.commands ?? [],
    [commandsQuery.data?.commands],
  );

  const transcriptLength = transcript.items.length;

  const rankingContext = useMemo<CommandRankingContext | null>(
    () =>
      sessionHarnessKind !== undefined
        ? {
            harnessKind: sessionHarnessKind,
            projectId: sessionProjectId ?? "",
            transcriptLength,
            changedFileCount,
          }
        : null,
    [sessionHarnessKind, sessionProjectId, transcriptLength, changedFileCount],
  );
  // A draft that is only `/query` filters commands inline above the composer.
  const slashQuery = /^\/(\S*)$/.exec(draft)?.[1];
  const commandSuggestions = useMemo(
    () =>
      slashQuery === undefined || !rankingContext
        ? null
        : rankCommands(commands, commandUsage, rankingContext, slashQuery),
    [slashQuery, commands, commandUsage, rankingContext],
  );

  const transcriptTools = useMemo<TranscriptToolSignal[]>(() => {
    const out: TranscriptToolSignal[] = [];
    for (const item of transcript.items) {
      if (item.kind === "tool" && item.tool?.locations?.length) {
        out.push({ kind: item.tool.kind, locations: item.tool.locations });
      }
    }
    return out;
  }, [transcript.items]);

  const trackCommandUsage = useCallback(
    (commandName: string) => {
      if (!sessionHarnessKind || !sessionProjectId) return;
      void recordCommandUsage(
        sessionHarnessKind,
        sessionProjectId,
        commandName,
      ).then((updated) => {
        setCommandUsage((prev) => {
          const rest = prev.filter(
            (r) =>
              !(
                r.harnessKind === updated.harnessKind &&
                r.projectId === updated.projectId &&
                r.commandName === updated.commandName
              ),
          );
          return [...rest, updated];
        });
      });
    },
    [sessionHarnessKind, sessionProjectId],
  );

  return {
    commandUsage,
    commands,
    rankingContext,
    commandSuggestions,
    trackCommandUsage,
    transcriptTools,
  };
}
