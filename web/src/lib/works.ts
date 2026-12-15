import type { Message, Work, WorkCardRef } from "./api.ts";

function workTimestampMs(iso: string): number {
  if (!iso) return 0;
  const ms = Date.parse(iso);
  return Number.isFinite(ms) ? ms : 0;
}

/**
 * Return up to `limit` most recently updated works, falling back to original order on ties.
 */
export function pickRecentWorks(works: readonly Work[], limit = 3): Work[] {
  if (limit <= 0 || works.length === 0) return [];
  return [...works]
    .sort((a, b) => {
      const diff = workTimestampMs(b.updatedAt) - workTimestampMs(a.updatedAt);
      if (diff !== 0) return diff;
      return workTimestampMs(b.createdAt) - workTimestampMs(a.createdAt);
    })
    .slice(0, limit);
}

/**
 * Collect deduplicated work card refs attached to a message, preferring `workRefs`
 * while staying backward-compatible with legacy singular `workRef` system rows.
 */
export function collectMessageWorkRefs(
  msg: Pick<Message, "workRef" | "workRefs">,
): WorkCardRef[] {
  const out: WorkCardRef[] = [];
  const seen = new Set<string>();
  const push = (ref?: WorkCardRef) => {
    if (!ref || !ref.workId) return;
    if (seen.has(ref.workId)) return;
    seen.add(ref.workId);
    out.push(ref);
  };
  for (const r of msg.workRefs ?? []) {
    push(r);
  }
  push(msg.workRef);
  return out;
}
