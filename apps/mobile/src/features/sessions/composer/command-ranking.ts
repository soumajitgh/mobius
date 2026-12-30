export type SlashCommandItem = {
  name: string;
  description?: string;
  input_hint?: string;
};

export type CommandUsageStat = {
  harnessKind: string;
  projectId: string;
  commandName: string;
  count: number;
  frecency: number;
  lastUsedAt: number;
};

export type CommandRankingContext = {
  harnessKind: string;
  projectId: string;
  transcriptLength: number;
  changedFileCount: number;
  now?: number;
};

export type CommandBadge = "Suggested" | "Recent" | "Frequent";

export type RankedCommand = {
  command: SlashCommandItem;
  score: number;
  badge?: CommandBadge;
};

const HALF_LIFE_MS = 7 * 24 * 60 * 60 * 1000;
const RECENT_WINDOW_MS = 48 * 60 * 60 * 1000;

const COMPACT_NAMES = new Set([
  "compact",
  "condense",
  "summarize",
  "compress",
  "clear",
]);
const REVIEW_NAMES = new Set([
  "review",
  "diff",
  "commit",
  "pr",
  "test",
  "security-review",
  "code-review",
]);
const STARTUP_NAMES = new Set(["init", "plan", "help", "new", "doctor"]);

function decayedFrecency(stat: CommandUsageStat, now: number): number {
  const elapsed = Math.max(0, now - stat.lastUsedAt);
  return stat.frecency * Math.pow(0.5, elapsed / HALF_LIFE_MS);
}

/**
 * Computes a fuzzy match score for a query against a command's name,
 * description, and input hint. Returns 0 when the command does not match.
 */
export function matchCommandScore(
  command: SlashCommandItem,
  rawQuery: string,
): number {
  const query = rawQuery.trim().toLowerCase().replace(/^\/+/, "");
  if (!query) return 1;

  const name = command.name.toLowerCase();
  const desc = (command.description ?? "").toLowerCase();
  const hint = (command.input_hint ?? "").toLowerCase();

  if (name === query) return 1200;
  if (name.startsWith(query))
    return 800 - Math.min(200, name.length - query.length);

  const nameIdx = name.indexOf(query);
  if (nameIdx > 0) {
    const prev = name[nameIdx - 1];
    const boundary =
      prev === "-" || prev === "_" || prev === ":" || prev === " ";
    return (boundary ? 520 : 380) - nameIdx * 4;
  }

  // Fuzzy subsequence match on command name.
  let qi = 0;
  let consecutive = 0;
  let maxConsecutive = 0;
  let gaps = 0;
  for (let i = 0; i < name.length && qi < query.length; i++) {
    if (name[i] === query[qi]) {
      qi++;
      consecutive++;
      if (consecutive > maxConsecutive) maxConsecutive = consecutive;
    } else if (qi > 0) {
      gaps++;
      consecutive = 0;
    }
  }
  if (qi === query.length) {
    return Math.max(120, 240 + maxConsecutive * 20 - gaps * 8);
  }

  if (desc.includes(query)) return 90;
  if (hint.includes(query)) return 60;

  // Multi-token match across name + description.
  const tokens = query.split(/\s+/).filter(Boolean);
  if (tokens.length > 1) {
    const haystack = `${name} ${desc} ${hint}`;
    if (tokens.every((t) => haystack.includes(t))) {
      return 75;
    }
  }

  return 0;
}

function contextBoost(
  command: SlashCommandItem,
  ctx: CommandRankingContext,
): number {
  const lower = command.name.toLowerCase();
  const desc = (command.description ?? "").toLowerCase();
  let boost = 0;

  if (
    ctx.transcriptLength >= 16 &&
    (COMPACT_NAMES.has(lower) ||
      lower.includes("compact") ||
      desc.includes("compact") ||
      desc.includes("summariz"))
  ) {
    boost += 3.2;
  }

  if (
    ctx.changedFileCount > 0 &&
    (REVIEW_NAMES.has(lower) ||
      lower.includes("review") ||
      lower.includes("commit") ||
      lower.includes("diff"))
  ) {
    boost += 2.4;
  }

  if (ctx.transcriptLength === 0 && STARTUP_NAMES.has(lower)) {
    boost += 2.0;
  }

  return boost;
}

/**
 * Ranks available ACP slash commands using local frecency (project + harness
 * scoped with exponential decay), live session context boosts, and fuzzy
 * query matching.
 */
export function rankCommands(
  commands: readonly SlashCommandItem[],
  usage: readonly CommandUsageStat[],
  ctx: CommandRankingContext,
  query = "",
): RankedCommand[] {
  const now = ctx.now ?? Date.now();
  const projectScores = new Map<
    string,
    { score: number; lastUsedAt: number; count: number }
  >();
  const globalScores = new Map<
    string,
    { score: number; lastUsedAt: number; count: number }
  >();

  for (const stat of usage) {
    if (stat.harnessKind !== ctx.harnessKind) continue;
    const score = decayedFrecency(stat, now);
    const key = stat.commandName.toLowerCase();
    const prevGlobal = globalScores.get(key);
    globalScores.set(key, {
      score: (prevGlobal?.score ?? 0) + score,
      lastUsedAt: Math.max(prevGlobal?.lastUsedAt ?? 0, stat.lastUsedAt),
      count: (prevGlobal?.count ?? 0) + stat.count,
    });
    if (stat.projectId === ctx.projectId) {
      projectScores.set(key, {
        score,
        lastUsedAt: stat.lastUsedAt,
        count: stat.count,
      });
    }
  }

  const trimmed = query.trim();
  const ranked: RankedCommand[] = [];
  for (const command of commands) {
    const matchScore = matchCommandScore(command, trimmed);
    if (trimmed && matchScore === 0) continue;

    const key = command.name.toLowerCase();
    const proj = projectScores.get(key);
    const glob = globalScores.get(key);
    const frecencyScore = (proj?.score ?? 0) * 1.4 + (glob?.score ?? 0) * 0.5;
    const boost = contextBoost(command, ctx);

    const lastUsed = Math.max(proj?.lastUsedAt ?? 0, glob?.lastUsedAt ?? 0);
    const totalCount = glob?.count ?? 0;

    let badge: CommandBadge | undefined;
    if (!trimmed) {
      if (boost >= 2.0 && frecencyScore < boost) {
        badge = "Suggested";
      } else if (lastUsed > 0 && now - lastUsed <= RECENT_WINDOW_MS) {
        badge = "Recent";
      } else if (totalCount >= 3 && frecencyScore >= 1.2) {
        badge = "Frequent";
      } else if (boost >= 2.0) {
        badge = "Suggested";
      }
    }

    const totalScore = trimmed
      ? matchScore + Math.min(40, frecencyScore * 4 + boost * 2)
      : frecencyScore * 3 + boost;

    ranked.push({ command, score: totalScore, badge });
  }

  ranked.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score;
    return a.command.name.localeCompare(b.command.name);
  });
  return ranked;
}
