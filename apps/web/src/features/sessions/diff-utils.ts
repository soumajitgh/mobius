import { diffLines } from "diff";

export function computeDiffStats(
  oldText: string | undefined,
  newText: string | undefined,
): { added: number; removed: number } {
  const parts = diffLines(oldText ?? "", newText ?? "");
  let added = 0;
  let removed = 0;
  for (const part of parts) {
    const count = part.count ?? part.value.split("\n").length - 1;
    if (part.added) added += count;
    else if (part.removed) removed += count;
  }
  return { added, removed };
}
