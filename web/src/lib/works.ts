import type { Work } from "./api.ts";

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
