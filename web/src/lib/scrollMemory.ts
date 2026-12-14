export interface TopicScrollSnapshot {
  atBottom: boolean;
  scrollTop: number;
  anchorId?: string;
  anchorOffset?: number;
  updatedAt: number;
}

const SCROLL_STORAGE_KEY = "clowder-topic-scroll-v1";
const ACTIVE_TOPIC_STORAGE_KEY = "clowder-active-topic-v1";
const MAX_SAVED_TOPICS = 60;

let cache: Map<string, TopicScrollSnapshot> | null = null;

function ensureCache(): Map<string, TopicScrollSnapshot> {
  if (cache) return cache;
  cache = new Map();
  if (typeof window === "undefined") return cache;
  try {
    const raw = sessionStorage.getItem(SCROLL_STORAGE_KEY);
    if (!raw) return cache;
    const parsed = JSON.parse(raw) as Record<string, Partial<TopicScrollSnapshot>>;
    if (!parsed || typeof parsed !== "object") return cache;
    for (const [topicId, entry] of Object.entries(parsed)) {
      if (!topicId || !entry || typeof entry !== "object") continue;
      const atBottom = Boolean(entry.atBottom);
      const scrollTop =
        typeof entry.scrollTop === "number" && Number.isFinite(entry.scrollTop)
          ? Math.max(0, entry.scrollTop)
          : 0;
      const anchorId =
        typeof entry.anchorId === "string" && entry.anchorId ? entry.anchorId : undefined;
      const anchorOffset =
        typeof entry.anchorOffset === "number" && Number.isFinite(entry.anchorOffset)
          ? entry.anchorOffset
          : undefined;
      const updatedAt =
        typeof entry.updatedAt === "number" && Number.isFinite(entry.updatedAt)
          ? entry.updatedAt
          : 0;
      cache.set(topicId, { atBottom, scrollTop, anchorId, anchorOffset, updatedAt });
    }
  } catch {
    // ignore corrupt storage
  }
  return cache;
}

function flushCacheToStorage(): void {
  if (typeof window === "undefined" || !cache) return;
  try {
    if (cache.size > MAX_SAVED_TOPICS) {
      const entries = Array.from(cache.entries()).sort((a, b) => b[1].updatedAt - a[1].updatedAt);
      cache = new Map(entries.slice(0, MAX_SAVED_TOPICS));
    }
    const obj: Record<string, TopicScrollSnapshot> = {};
    for (const [k, v] of cache.entries()) {
      obj[k] = v;
    }
    sessionStorage.setItem(SCROLL_STORAGE_KEY, JSON.stringify(obj));
  } catch {
    // ignore storage quota errors
  }
}

export function getTopicScrollSnapshot(topicId: string): TopicScrollSnapshot | null {
  if (!topicId) return null;
  return ensureCache().get(topicId) ?? null;
}

export function setTopicScrollSnapshot(
  topicId: string,
  snapshot: Omit<TopicScrollSnapshot, "updatedAt">,
  persist = true,
): void {
  if (!topicId) return;
  const map = ensureCache();
  map.set(topicId, { ...snapshot, updatedAt: Date.now() });
  if (persist) {
    flushCacheToStorage();
  }
}

export function flushTopicScrollSnapshots(): void {
  flushCacheToStorage();
}

export function deleteTopicScrollSnapshot(topicId: string): void {
  if (!topicId) return;
  const map = ensureCache();
  if (map.delete(topicId)) {
    flushCacheToStorage();
  }
}

export function readInitialActiveTopicId(): string | null {
  if (typeof window === "undefined") return null;
  try {
    const params = new URLSearchParams(window.location.search);
    const fromUrl = params.get("topic")?.trim();
    if (fromUrl) return fromUrl;
  } catch {
    // ignore URL parse errors
  }
  try {
    const saved = sessionStorage.getItem(ACTIVE_TOPIC_STORAGE_KEY)?.trim();
    if (saved) return saved;
  } catch {
    // ignore storage errors
  }
  return null;
}

export function persistActiveTopicId(topicId: string | null): void {
  if (typeof window === "undefined") return;
  try {
    if (topicId) {
      sessionStorage.setItem(ACTIVE_TOPIC_STORAGE_KEY, topicId);
    } else {
      sessionStorage.removeItem(ACTIVE_TOPIC_STORAGE_KEY);
    }
  } catch {
    // ignore storage errors
  }
  try {
    const url = new URL(window.location.href);
    const current = url.searchParams.get("topic");
    if (topicId) {
      if (current === topicId) return;
      url.searchParams.set("topic", topicId);
    } else {
      if (current === null) return;
      url.searchParams.delete("topic");
    }
    window.history.replaceState(null, "", `${url.pathname}${url.search}${url.hash}`);
  } catch {
    // ignore history errors
  }
}
