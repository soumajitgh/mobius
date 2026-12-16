import { useCallback, useMemo, useRef, useState } from "react";
import type { FlatList } from "react-native";
import { activityRows, type ActivityRow } from "./activity";
import type { ChatItem } from "./transcript";

export function useTimeline(
  items: ChatItem[],
  search: string | null,
  compact: boolean,
) {
  const listRef = useRef<FlatList<ActivityRow>>(null);
  const [lastRead, setLastRead] = useState<number | null>(null);
  const searchOpen = search !== null;
  const rows = useMemo(
    () => activityRows(items, search ?? "", compact),
    [items, search, compact],
  );
  // Anchor live chat to the newest item without estimating variable markdown heights.
  const inverted = !searchOpen && rows.length > 0;
  const displayedRows = useMemo(
    () => (inverted ? [...rows].reverse() : rows),
    [rows, inverted],
  );
  const itemCount = items.length;
  const jumpToLatest = useCallback(() => {
    setLastRead(null);
    listRef.current?.scrollToOffset({ offset: 0, animated: false });
  }, []);
  return {
    listRef,
    inverted,
    displayedRows,
    lastRead,
    setLastRead,
    itemCount,
    jumpToLatest,
    searchOpen,
    hasQuery: Boolean(search?.trim()),
  };
}
