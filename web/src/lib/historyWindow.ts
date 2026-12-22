export const HISTORY_WINDOW_INITIAL = 16;
export const HISTORY_WINDOW_STEP = 40;
export const HISTORY_WINDOW_CONTEXT = 10;
export const DESKTOP_MESSAGES_PAGE_LIMIT = 60;

export interface SeqMessageLike {
  id: string;
  seq: number;
}

export function mergePrependedMessages<T extends SeqMessageLike>(
  older: readonly T[],
  current: readonly T[],
): T[] {
  if (older.length === 0) return current as T[];
  if (current.length === 0) return [...older];
  const seen = new Set<string>();
  const out: T[] = [];
  for (const m of older) {
    if (seen.has(m.id)) continue;
    seen.add(m.id);
    out.push(m);
  }
  for (const m of current) {
    if (seen.has(m.id)) continue;
    seen.add(m.id);
    out.push(m);
  }
  out.sort((a, b) => a.seq - b.seq);
  return out;
}

export function reconcilePagedSnapshot<T extends SeqMessageLike>(
  prevItems: readonly T[],
  prevHasMore: boolean,
  latestItems: readonly T[],
  latestHasMore: boolean,
): { items: T[]; hasMore: boolean; oldestSeq: number } {
  if (latestItems.length === 0) {
    return { items: [], hasMore: false, oldestSeq: 0 };
  }
  const latestOldestSeq = latestItems[0].seq;
  const keptOlder = prevItems.filter((m) => m.seq > 0 && m.seq < latestOldestSeq);
  if (keptOlder.length === 0) {
    return {
      items: latestItems as T[],
      hasMore: latestHasMore,
      oldestSeq: latestOldestSeq,
    };
  }
  const merged = mergePrependedMessages(keptOlder, latestItems);
  return {
    items: merged,
    hasMore: prevHasMore,
    oldestSeq: merged[0]?.seq ?? latestOldestSeq,
  };
}

export interface WindowableItem {
  kind: "message" | "dm_group";
  id?: string;
  message?: { id: string };
  messages?: readonly { id: string }[];
}

export function findTimelineItemIndex(
  items: readonly WindowableItem[],
  targetId: string,
): number {
  for (let i = 0; i < items.length; i += 1) {
    const item = items[i];
    if (item.kind === "message") {
      if (item.message?.id === targetId) return i;
    } else if (
      item.id === targetId ||
      Boolean(item.messages?.some((dm) => dm.id === targetId))
    ) {
      return i;
    }
  }
  return -1;
}

export function computeWindowBounds(
  totalCount: number,
  windowCount: number,
): { startIndex: number; hiddenCount: number } {
  const safeTotal = Math.max(0, totalCount);
  const safeWindow = Math.max(0, windowCount);
  const startIndex = Math.max(0, safeTotal - safeWindow);
  return { startIndex, hiddenCount: startIndex };
}

export function computeExpandedWindowCount(
  totalCount: number,
  currentWindowCount: number,
  targetIndex: number,
): number | null {
  if (targetIndex < 0 || targetIndex >= totalCount) return null;
  const { startIndex } = computeWindowBounds(totalCount, currentWindowCount);
  if (targetIndex >= startIndex) return null;
  return totalCount - Math.max(0, targetIndex - HISTORY_WINDOW_CONTEXT);
}

export function focusWindow(
  items: readonly WindowableItem[], count: number, id: string, redirects: ReadonlyMap<string, string>,
) {
  const target = redirects.get(id) ?? id;
  const index = findTimelineItemIndex(items, target);
  return { target, expandTo: computeExpandedWindowCount(items.length, count, index) };
}
