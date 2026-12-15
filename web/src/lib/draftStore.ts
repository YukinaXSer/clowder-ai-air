import { useCallback, useSyncExternalStore } from "react";
import type { Attachment } from "./api.ts";

export interface DraftAttachment {
  localId: string;
  name: string;
  size: number;
  mimeType: string;
  isImage: boolean;
  isText: boolean;
  lines?: number;
  status: "uploading" | "ready" | "error";
  error?: string;
  previewUrl?: string;
  server?: Attachment;
  pastedText?: string;
}

export interface TopicDraft {
  text: string;
  attachments: DraftAttachment[];
}

export const EMPTY_DRAFT: TopicDraft = { text: "", attachments: [] };
export const NEW_TOPIC_DRAFT_KEY = "__new__";

const DRAFTS_STORAGE_KEY = "clowder-drafts-v1";
const PERSIST_DEBOUNCE_MS = 350;

let draftsMap: Record<string, TopicDraft> | null = null;
const listenersByKey = new Map<string, Set<() => void>>();
let persistTimer: number | null = null;
let flushListenersInstalled = false;

function loadPersistedDrafts(): Record<string, TopicDraft> {
  if (typeof window === "undefined") return {};
  try {
    const raw = sessionStorage.getItem(DRAFTS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<
      string,
      { text?: string; attachments?: DraftAttachment[] }
    >;
    if (!parsed || typeof parsed !== "object") return {};
    const out: Record<string, TopicDraft> = {};
    for (const [key, val] of Object.entries(parsed)) {
      const text = typeof val?.text === "string" ? val.text : "";
      const atts: DraftAttachment[] = Array.isArray(val?.attachments)
        ? val.attachments
            .filter((a) => a && a.status === "ready" && a.server?.id)
            .map((a) => ({
              ...a,
              previewUrl: a.server?.isImage ? a.server.url : undefined,
            }))
        : [];
      if (text || atts.length > 0) {
        out[key] = { text, attachments: atts };
      }
    }
    return out;
  } catch {
    return {};
  }
}

function flushPersistedDrafts(): void {
  if (persistTimer !== null && typeof window !== "undefined") {
    window.clearTimeout(persistTimer);
    persistTimer = null;
  }
  if (typeof window === "undefined" || !draftsMap) return;
  try {
    const compact: Record<string, TopicDraft> = {};
    for (const [key, d] of Object.entries(draftsMap)) {
      const readyAtts = d.attachments
        .filter((a) => a.status === "ready" && a.server?.id)
        .map(({ pastedText: _omit, ...rest }) => rest);
      if (d.text || readyAtts.length > 0) {
        compact[key] = { text: d.text, attachments: readyAtts };
      }
    }
    sessionStorage.setItem(DRAFTS_STORAGE_KEY, JSON.stringify(compact));
  } catch {
    // ignore storage quota errors
  }
}

function schedulePersistDrafts(): void {
  if (typeof window === "undefined") return;
  if (!flushListenersInstalled) {
    flushListenersInstalled = true;
    window.addEventListener("pagehide", flushPersistedDrafts);
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") {
        flushPersistedDrafts();
      }
    });
  }
  if (persistTimer !== null) {
    window.clearTimeout(persistTimer);
  }
  persistTimer = window.setTimeout(() => {
    persistTimer = null;
    flushPersistedDrafts();
  }, PERSIST_DEBOUNCE_MS);
}

function ensureDraftsMap(): Record<string, TopicDraft> {
  if (!draftsMap) {
    draftsMap = loadPersistedDrafts();
  }
  return draftsMap;
}

function notifyKey(key: string): void {
  const subs = listenersByKey.get(key);
  if (!subs) return;
  for (const listener of subs) {
    listener();
  }
}

export function getTopicDraft(key: string): TopicDraft {
  if (!key) return EMPTY_DRAFT;
  return ensureDraftsMap()[key] ?? EMPTY_DRAFT;
}

export function updateTopicDraft(
  key: string,
  updater: TopicDraft | ((prev: TopicDraft) => TopicDraft),
): void {
  if (!key) return;
  const map = ensureDraftsMap();
  const current = map[key] ?? EMPTY_DRAFT;
  const next = typeof updater === "function" ? updater(current) : updater;
  if (!next.text && next.attachments.length === 0) {
    if (!(key in map)) return;
    delete map[key];
  } else {
    if (next === current) return;
    map[key] = next;
  }
  notifyKey(key);
  schedulePersistDrafts();
}

export function deleteTopicDraft(key: string): void {
  if (!key) return;
  const map = ensureDraftsMap();
  if (!(key in map)) return;
  delete map[key];
  notifyKey(key);
  schedulePersistDrafts();
}

export function subscribeTopicDraft(key: string, listener: () => void): () => void {
  if (!key) return () => {};
  let subs = listenersByKey.get(key);
  if (!subs) {
    subs = new Set();
    listenersByKey.set(key, subs);
  }
  subs.add(listener);
  return () => {
    const cur = listenersByKey.get(key);
    if (!cur) return;
    cur.delete(listener);
    if (cur.size === 0) {
      listenersByKey.delete(key);
    }
  };
}

export function useTopicDraft(
  key: string,
): [TopicDraft, (updater: TopicDraft | ((prev: TopicDraft) => TopicDraft)) => void] {
  const subscribe = useCallback(
    (onStoreChange: () => void) => subscribeTopicDraft(key, onStoreChange),
    [key],
  );
  const getSnapshot = useCallback(() => getTopicDraft(key), [key]);
  const draft = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  const setDraft = useCallback(
    (updater: TopicDraft | ((prev: TopicDraft) => TopicDraft)) => {
      updateTopicDraft(key, updater);
    },
    [key],
  );
  return [draft, setDraft];
}
