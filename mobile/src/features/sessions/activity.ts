import type { ChatItem, SessionToolCall } from "./transcript";

export type ActivityRow =
  | ChatItem
  | {
      kind: "group";
      id: string;
      tools: SessionToolCall[];
    };

export function activityRows(
  items: readonly ChatItem[],
  search: string,
  compact: boolean,
) {
  const query = search.trim().toLowerCase();
  const rows: ActivityRow[] = [];
  for (const item of items) {
    if (item.permissionPending && item.itemId) continue;
    if (
      query &&
      ![
        item.text,
        item.tool?.title,
        item.tool?.kind,
        ...(item.tool?.locations ?? []),
        ...(item.plan?.map((step) => step.content) ?? []),
        ...(item.tool?.content?.flatMap((c) => [
          c.path,
          c.text,
          c.old_text,
          c.new_text,
        ]) ?? []),
      ].some((value) => value?.toLowerCase().includes(query))
    )
      continue;

    // Keep running and failed calls visible, even during long tool sequences.
    if (
      compact &&
      !query &&
      item.kind === "tool" &&
      item.tool?.status === "completed"
    ) {
      const previous = rows.at(-1);
      if (previous?.kind === "group") {
        previous.tools.push(item.tool);
        continue;
      }
      if (previous?.kind === "tool" && previous.tool?.status === "completed") {
        rows[rows.length - 1] = {
          kind: "group",
          id: "group-" + previous.id,
          tools: [previous.tool, item.tool],
        };
        continue;
      }
    }
    rows.push(item);
  }
  return rows;
}
