import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { touchActiveAgentEvent } from "../../lib/agentSilence";
import {
  api,
  subscribeTopicEvents,
  type ActiveAgentState,
  type Approval,
  type DeliveryMode,
  type Message,
  type Topic,
  type TopicQueueSnapshot,
  type Work,
} from "../../lib/api";
import { relayClient } from "../../lib/relayClient";
import { applyTopicStreamEvent, reconcileTopicMessagesSnapshot, type TopicStreamEvent } from "../../lib/topicStream";
import {
  MOBILE_PAGE_LIMIT,
  TOPIC_CACHE_MAX,
  type CachedTopicView,
} from "./mobileTypes";

interface PageMetaState {
  hasMore: boolean;
  oldestSeq: number;
  loadingOlder: boolean;
  messagesLoading: boolean;
}

const EMPTY_PAGE_META: PageMetaState = {
  hasMore: false,
  oldestSeq: 0,
  loadingOlder: false,
  messagesLoading: false,
};

export interface UseMobileTopicSessionOptions {
  activeHostId: string;
  activeHostSessionReady: boolean;
  topics: Topic[];
  setTopics: React.Dispatch<React.SetStateAction<Topic[]>>;
  refreshAllHostsInbox: () => Promise<void>;
  showToast: (msg: string) => void;
  L: (zh: string, en: string) => string;
  onCapturePrependAnchor: () => void;
  onClearPrependAnchor: () => void;
  onPinToBottomNext: () => void;
  onResetScrollForTopic: () => void;
  onCloseSheet: () => void;
}

interface TopicViewSetters {
  setMessages: React.Dispatch<React.SetStateAction<Message[]>>;
  setMessagesTopicId: React.Dispatch<React.SetStateAction<string>>;
  setTopicApprovals: React.Dispatch<React.SetStateAction<Record<string, Approval>>>;
  setActiveAgents: React.Dispatch<React.SetStateAction<string[]>>;
  setActiveAgentStates: React.Dispatch<React.SetStateAction<Record<string, ActiveAgentState>>>;
  setTopicQueue: React.Dispatch<React.SetStateAction<TopicQueueSnapshot | null>>;
  setTopicWorks: React.Dispatch<React.SetStateAction<Work[]>>;
  setPageMeta: React.Dispatch<React.SetStateAction<PageMetaState>>;
  setTopics: React.Dispatch<React.SetStateAction<Topic[]>>;
}

function restoreOrResetTopicView(
  tid: string,
  cached: CachedTopicView | undefined,
  loadingIfEmpty: boolean,
  setters: TopicViewSetters,
) {
  if (cached) {
    setters.setMessages(cached.messages);
    setters.setMessagesTopicId(tid);
    setters.setTopicApprovals(cached.approvals);
    setters.setActiveAgents(cached.activeAgents);
    setters.setActiveAgentStates({});
    setters.setTopicQueue(cached.queue);
    setters.setTopicWorks(cached.works);
    setters.setPageMeta({
      hasMore: cached.hasMore,
      oldestSeq: cached.oldestSeq,
      loadingOlder: false,
      messagesLoading: false,
    });
    return;
  }
  setters.setMessages([]);
  setters.setMessagesTopicId("");
  setters.setActiveAgents([]);
  setters.setActiveAgentStates({});
  setters.setTopicQueue(null);
  setters.setTopicWorks([]);
  setters.setPageMeta({ ...EMPTY_PAGE_META, messagesLoading: loadingIfEmpty });
}

function createTopicStreamHandlers(
  tid: string,
  isAlive: () => boolean,
  setters: TopicViewSetters,
  dispatchStreamEvent: (ev: TopicStreamEvent) => void,
  onSyncSnapshot: () => void,
  refreshAllHostsInbox: () => Promise<void>,
): Parameters<typeof subscribeTopicEvents>[1] {
  return {
    onReconnect: () => {
      if (isAlive()) onSyncSnapshot();
    },
    onResync: () => {
      if (isAlive()) onSyncSnapshot();
    },
    onMessageCreated: (m) => {
      setters.setMessagesTopicId(tid);
      dispatchStreamEvent({ type: "message_created", message: m });
    },
    onDelta: (d) => {
      dispatchStreamEvent({ type: "delta", delta: d });
      setters.setActiveAgentStates((prev) =>
        touchActiveAgentEvent(prev, d.agentId, d.timestamp, d.messageId),
      );
    },
    onToolEvent: (ev) => {
      dispatchStreamEvent({ type: "tool_event", data: ev });
      setters.setActiveAgentStates((prev) =>
        touchActiveAgentEvent(prev, ev.agentId, ev.event.timestamp, ev.messageId),
      );
    },
    onToolProgress: (ev) => {
      dispatchStreamEvent({ type: "tool_progress", data: ev });
      setters.setActiveAgentStates((prev) =>
        touchActiveAgentEvent(prev, ev.agentId, ev.timestamp, ev.messageId),
      );
    },
    onMessageWorksUpdated: (d) => {
      dispatchStreamEvent({ type: "message_works_updated", data: d });
      void api
        .listWorks({ topicId: tid, limit: 30 })
        .then((r) => {
          if (isAlive()) setters.setTopicWorks(r.works ?? []);
        })
        .catch(() => {});
    },
    onMessageUsageUpdated: (d) => {
      dispatchStreamEvent({ type: "message_usage_updated", data: d });
    },
    onMessageDone: (m) => {
      dispatchStreamEvent({ type: "message_done", message: m });
      if (m.seq > 0) void api.markTopicRead(tid, m.seq).catch(() => {});
    },
    onMessageDeleted: ({ messageId }) => {
      dispatchStreamEvent({ type: "message_deleted", messageId });
    },
    onAgentStatus: (st) => {
      const { agentId, status } = st;
      setters.setActiveAgents((prev) =>
        status === "working"
          ? prev.includes(agentId) ? prev : [...prev, agentId]
          : prev.filter((id) => id !== agentId),
      );
      setters.setActiveAgentStates((prev) => {
        if (status !== "working") {
          if (!(agentId in prev)) return prev;
          const next = { ...prev };
          delete next[agentId];
          return next;
        }
        const cur = prev[agentId];
        return {
          ...prev,
          [agentId]: {
            agentId,
            messageId: st.messageId ?? cur?.messageId,
            activity: cur?.activity,
            startedAt: st.startedAt ?? cur?.startedAt,
            lastEventAt: st.lastEventAt ?? cur?.lastEventAt,
          },
        };
      });
    },
    onQueueUpdated: (nextQueue) => setters.setTopicQueue(nextQueue),
    onTopicUpdated: (tp) => setters.setTopics((prev) => prev.map((t) => (t.id === tp.id ? tp : t))),
    onApprovalUpdated: (apr) => {
      setters.setTopicApprovals((prev) => ({ ...prev, [apr.id]: apr }));
      void refreshAllHostsInbox();
    },
  };
}

export function mergeMobileReconciledSnapshot(
  prev: Message[],
  tid: string,
  reconciledLatest: Message[],
  preserveOlder: boolean,
): { merged: Message[]; keptOlder: boolean } {
  if (!preserveOlder) return { merged: reconciledLatest, keptOlder: false };
  const oldestSnapshotSeq = reconciledLatest[0]?.seq ?? 0;
  if (oldestSnapshotSeq <= 0) return { merged: reconciledLatest, keptOlder: false };
  const seen = new Set(reconciledLatest.map((m) => m.id));
  const retainedOlder = prev.filter(
    (m) => m.topicId === tid && m.seq < oldestSnapshotSeq && !seen.has(m.id),
  );
  if (retainedOlder.length === 0) return { merged: reconciledLatest, keptOlder: false };
  return { merged: [...retainedOlder, ...reconciledLatest], keptOlder: true };
}

function createMobileTopicSyncController(params: {
  tid: string;
  cacheKey: string;
  isAlive: () => boolean;
  messagesRef: React.RefObject<Message[]>;
  setters: TopicViewSetters;
  saveTopicCache: (key: string, view: CachedTopicView) => void;
}) {
  const { tid, cacheKey, isAlive, messagesRef, setters, saveTopicCache } = params;
  let syncToken = 0;
  let activeSync: { token: number; events: TopicStreamEvent[] } | null = { token: 0, events: [] };

  const dispatchStreamEvent = (ev: TopicStreamEvent) => {
    if (activeSync) activeSync.events.push(ev);
    setters.setMessages((prev) => applyTopicStreamEvent(prev, ev));
  };

  const syncTopicSnapshot = (preserveOlder: boolean) => {
    const token = ++syncToken;
    const priorEvents = activeSync && activeSync.token === 0 ? activeSync.events : [];
    activeSync = { token, events: priorEvents };
    void Promise.all([
      api.listMessages(tid, { compact: true, limit: MOBILE_PAGE_LIMIT }),
      api.listApprovals({ topicId: tid, limit: 50 }).catch(() => ({ approvals: [] as Approval[] })),
      api.listWorks({ topicId: tid, limit: 30 }).catch(() => ({ works: [] as Work[] })),
    ])
      .then(([res, aprRes, worksRes]) => {
        if (!isAlive() || syncToken !== token) return;
        const buffered = activeSync && activeSync.token === token ? activeSync.events : [];
        if (activeSync && activeSync.token === token) activeSync = null;
        const reconciledLatest = reconcileTopicMessagesSnapshot(res.messages ?? [], buffered);
        const aprMap: Record<string, Approval> = {};
        for (const a of aprRes.approvals ?? []) aprMap[a.id] = a;
        const nextActive = res.activeAgents ?? [];
        const nextStates = res.activeAgentStates ?? {};
        const nextQueue = res.queue ?? null;
        const nextWorks = worksRes.works ?? [];
        const nextHasMore = Boolean(res.hasMore);
        const nextOldest = res.oldestSeq ?? reconciledLatest[0]?.seq ?? 0;

        const { merged: mergedList, keptOlder } = mergeMobileReconciledSnapshot(
          messagesRef.current,
          tid,
          reconciledLatest,
          preserveOlder,
        );
        setters.setMessages((prev) =>
          mergeMobileReconciledSnapshot(prev, tid, reconciledLatest, preserveOlder).merged,
        );
        setters.setMessagesTopicId(tid);
        setters.setTopicApprovals(aprMap);
        setters.setActiveAgents(nextActive);
        setters.setActiveAgentStates(nextStates);
        setters.setTopicQueue(nextQueue);
        setters.setTopicWorks(nextWorks);
        setters.setPageMeta((prev) => {
          const hasMore = keptOlder ? prev.hasMore : nextHasMore;
          const oldestSeq = keptOlder ? (mergedList[0]?.seq ?? prev.oldestSeq) : nextOldest;
          saveTopicCache(cacheKey, {
            messages: mergedList,
            approvals: aprMap,
            activeAgents: nextActive,
            queue: nextQueue,
            works: nextWorks,
            hasMore,
            oldestSeq,
          });
          return {
            hasMore,
            oldestSeq,
            loadingOlder: false,
            messagesLoading: false,
          };
        });
        const lastSeq = reconciledLatest[reconciledLatest.length - 1]?.seq ?? 0;
        if (lastSeq > 0) void api.markTopicRead(tid, lastSeq).catch(() => {});
      })
      .catch(() => {
        if (activeSync && activeSync.token === token) activeSync = null;
      })
      .finally(() => {
        if (isAlive() && syncToken === token) {
          setters.setPageMeta((prev) => ({ ...prev, messagesLoading: false }));
        }
      });
  };

  return { dispatchStreamEvent, syncTopicSnapshot };
}

function useTopicSessionSubscription({
  activeTopicId,
  activeHostId,
  activeHostSessionReady,
  messagesRef,
  topicCacheRef,
  sessionEpochRef,
  activeSessionKeyRef,
  loadingOlderEpochRef,
  setters,
  saveTopicCache,
  refreshAllHostsInbox,
}: {
  activeTopicId: string | undefined;
  activeHostId: string;
  activeHostSessionReady: boolean;
  messagesRef: React.RefObject<Message[]>;
  topicCacheRef: React.MutableRefObject<Map<string, CachedTopicView>>;
  sessionEpochRef: React.MutableRefObject<number>;
  activeSessionKeyRef: React.MutableRefObject<string>;
  loadingOlderEpochRef: React.MutableRefObject<number | null>;
  setters: TopicViewSetters;
  saveTopicCache: (cacheKey: string, view: CachedTopicView) => void;
  refreshAllHostsInbox: () => Promise<void>;
}) {
  useEffect(() => {
    const tid = activeTopicId;
    const epoch = sessionEpochRef.current + 1;
    sessionEpochRef.current = epoch;
    loadingOlderEpochRef.current = null;
    if (!tid || !activeHostId) {
      activeSessionKeyRef.current = "";
      restoreOrResetTopicView("", undefined, false, setters);
      return;
    }
    const cacheKey = `${activeHostId}:${tid}`;
    activeSessionKeyRef.current = cacheKey;
    let cancelled = false;
    const isAlive = () =>
      !cancelled && sessionEpochRef.current === epoch && activeSessionKeyRef.current === cacheKey;

    const cached = topicCacheRef.current.get(cacheKey);
    restoreOrResetTopicView(tid, cached, activeHostSessionReady, setters);
    if (!activeHostSessionReady) return;

    setters.setPageMeta((prev) => ({ ...prev, messagesLoading: !cached }));
    const { dispatchStreamEvent, syncTopicSnapshot } = createMobileTopicSyncController({
      tid, cacheKey, isAlive, messagesRef, setters, saveTopicCache,
    });
    const unsub = subscribeTopicEvents(
      tid,
      createTopicStreamHandlers(
        tid,
        isAlive,
        setters,
        dispatchStreamEvent,
        () => syncTopicSnapshot(true),
        refreshAllHostsInbox,
      ),
    );
    syncTopicSnapshot(false);
    return () => {
      cancelled = true;
      sessionEpochRef.current += 1;
      loadingOlderEpochRef.current = null;
      unsub();
    };
  }, [
    activeTopicId, activeHostId, activeHostSessionReady, messagesRef, topicCacheRef, sessionEpochRef,
    activeSessionKeyRef, loadingOlderEpochRef, setters, saveTopicCache, refreshAllHostsInbox,
  ]);
}

function useTopicSessionDerived(
  topicWorks: Work[],
  activeAgents: string[],
  messages: Message[],
  preferredAgentIds: string[] | undefined,
) {
  const worksById = useMemo(() => new Map(topicWorks.map((w) => [w.id, w])), [topicWorks]);
  const effectiveActiveAgents = useMemo(() => {
    const ids = new Set<string>(activeAgents);
    for (const m of messages) {
      if (m.status === "streaming" && m.agentId) ids.add(m.agentId);
    }
    return Array.from(ids);
  }, [activeAgents, messages]);
  const recentResponderId = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      const m = messages[i];
      if (m.channel !== "dm" && m.senderType === "agent" && m.agentId) return m.agentId;
    }
    return preferredAgentIds?.[0] ?? "";
  }, [messages, preferredAgentIds]);
  return { worksById, effectiveActiveAgents, recentResponderId };
}

function upsertTopicCache(
  cache: Map<string, CachedTopicView>,
  cacheKey: string,
  view: CachedTopicView,
) {
  cache.delete(cacheKey);
  cache.set(cacheKey, view);
  if (cache.size > TOPIC_CACHE_MAX) {
    const oldestKey = cache.keys().next().value;
    if (oldestKey) cache.delete(oldestKey);
  }
}

interface UseLoadOlderMessagesOptions {
  activeTopicId: string | undefined;
  activeHostId: string;
  pageMeta: PageMetaState;
  sessionEpochRef: React.MutableRefObject<number>;
  activeSessionKeyRef: React.MutableRefObject<string>;
  loadingOlderEpochRef: React.MutableRefObject<number | null>;
  topicApprovals: Record<string, Approval>;
  activeAgents: string[];
  topicQueue: TopicQueueSnapshot | null;
  topicWorks: Work[];
  setMessages: React.Dispatch<React.SetStateAction<Message[]>>;
  setPageMeta: React.Dispatch<React.SetStateAction<PageMetaState>>;
  saveTopicCache: (cacheKey: string, view: CachedTopicView) => void;
  showToast: (msg: string) => void;
  L: (zh: string, en: string) => string;
  onCapturePrependAnchor: () => void;
  onClearPrependAnchor: () => void;
}

function useLoadOlderTopicMessages({
  activeTopicId,
  activeHostId,
  pageMeta,
  sessionEpochRef,
  activeSessionKeyRef,
  loadingOlderEpochRef,
  topicApprovals,
  activeAgents,
  topicQueue,
  topicWorks,
  setMessages,
  setPageMeta,
  saveTopicCache,
  showToast,
  L,
  onCapturePrependAnchor,
  onClearPrependAnchor,
}: UseLoadOlderMessagesOptions) {
  const handleLoadOlderMessages = useCallback(async () => {
    const tid = activeTopicId;
    const reqEpoch = sessionEpochRef.current;
    const reqKey = tid && activeHostId ? `${activeHostId}:${tid}` : "";
    if (
      !tid || !activeHostId || !pageMeta.hasMore || pageMeta.loadingOlder ||
      pageMeta.oldestSeq <= 0 || activeSessionKeyRef.current !== reqKey ||
      loadingOlderEpochRef.current === reqEpoch
    ) {
      return;
    }
    const isStale = () =>
      sessionEpochRef.current !== reqEpoch || activeSessionKeyRef.current !== reqKey;
    loadingOlderEpochRef.current = reqEpoch;
    setPageMeta((prev) => ({ ...prev, loadingOlder: true }));
    try {
      const res = await api.listMessages(tid, {
        compact: true, limit: MOBILE_PAGE_LIMIT, beforeSeq: pageMeta.oldestSeq,
      });
      if (isStale()) return;
      const older = res.messages ?? [];
      const nextHasMore = Boolean(res.hasMore);
      const nextOldest = res.oldestSeq ?? older[0]?.seq ?? pageMeta.oldestSeq;
      onCapturePrependAnchor();
      setMessages((prev) => {
        if (isStale()) return prev;
        const seen = new Set(prev.map((m) => m.id));
        const merged = [...older.filter((m) => !seen.has(m.id)), ...prev];
        saveTopicCache(reqKey, {
          messages: merged, approvals: topicApprovals, activeAgents, queue: topicQueue,
          works: topicWorks, hasMore: nextHasMore, oldestSeq: nextOldest,
        });
        return merged;
      });
      if (isStale()) return;
      setPageMeta((prev) => ({ ...prev, hasMore: nextHasMore, oldestSeq: nextOldest }));
    } catch {
      if (isStale()) return;
      onClearPrependAnchor();
      showToast(L("加载更早消息失败", "Failed to load earlier messages"));
    } finally {
      if (loadingOlderEpochRef.current === reqEpoch) loadingOlderEpochRef.current = null;
      if (!isStale()) setPageMeta((prev) => ({ ...prev, loadingOlder: false }));
    }
  }, [
    activeTopicId, activeHostId, pageMeta.hasMore, pageMeta.loadingOlder, pageMeta.oldestSeq,
    sessionEpochRef, activeSessionKeyRef, loadingOlderEpochRef, saveTopicCache, topicApprovals,
    activeAgents, topicQueue, topicWorks, setMessages, setPageMeta, showToast, L,
    onCapturePrependAnchor, onClearPrependAnchor,
  ]);
  return handleLoadOlderMessages;
}

export function useMobileTopicSession(opts: UseMobileTopicSessionOptions) {
  const {
    activeHostId, activeHostSessionReady, topics, setTopics, refreshAllHostsInbox,
    showToast, L, onCapturePrependAnchor, onClearPrependAnchor, onPinToBottomNext,
    onResetScrollForTopic, onCloseSheet,
  } = opts;
  const [activeTopicId, setActiveTopicId] = useState("");
  const [messages, setMessages] = useState<Message[]>([]);
  const [messagesTopicId, setMessagesTopicId] = useState("");
  const [activeAgents, setActiveAgents] = useState<string[]>([]);
  const [activeAgentStates, setActiveAgentStates] = useState<Record<string, ActiveAgentState>>({});
  const [topicQueue, setTopicQueue] = useState<TopicQueueSnapshot | null>(null);
  const [topicWorks, setTopicWorks] = useState<Work[]>([]);
  const [topicApprovals, setTopicApprovals] = useState<Record<string, Approval>>({});
  const [pageMeta, setPageMeta] = useState<PageMetaState>(EMPTY_PAGE_META);

  const messagesRef = useRef<Message[]>(messages);
  messagesRef.current = messages;
  const topicCacheRef = useRef<Map<string, CachedTopicView>>(new Map());
  const sessionEpochRef = useRef(0);
  const activeSessionKeyRef = useRef("");
  const loadingOlderEpochRef = useRef<number | null>(null);

  const setters = useMemo<TopicViewSetters>(
    () => ({
      setMessages, setMessagesTopicId, setTopicApprovals, setActiveAgents,
      setActiveAgentStates, setTopicQueue, setTopicWorks, setPageMeta, setTopics,
    }),
    [setTopics],
  );
  const activeTopic = useMemo(
    () => topics.find((t) => t.id === activeTopicId) ?? topics[0],
    [topics, activeTopicId],
  );
  const saveTopicCache = useCallback(
    (cacheKey: string, view: CachedTopicView) => upsertTopicCache(topicCacheRef.current, cacheKey, view),
    [],
  );
  const resetForEmptyHost = useCallback(() => {
    sessionEpochRef.current += 1;
    activeSessionKeyRef.current = "";
    loadingOlderEpochRef.current = null;
    setMessages([]);
    setActiveTopicId("");
    setPageMeta(EMPTY_PAGE_META);
  }, []);
  const ensureDefaultTopic = useCallback((tpList: Topic[]) => {
    setActiveTopicId((prev) => (prev && tpList.some((t) => t.id === prev) ? prev : (tpList[0]?.id ?? "")));
  }, []);

  useTopicSessionSubscription({
    activeTopicId: activeTopic?.id, activeHostId, activeHostSessionReady, messagesRef, topicCacheRef,
    sessionEpochRef, activeSessionKeyRef, loadingOlderEpochRef, setters, saveTopicCache,
    refreshAllHostsInbox,
  });

  const loadOlderMessages = useLoadOlderTopicMessages({
    activeTopicId: activeTopic?.id, activeHostId, pageMeta, sessionEpochRef,
    activeSessionKeyRef, loadingOlderEpochRef, topicApprovals, activeAgents, topicQueue,
    topicWorks, setMessages, setPageMeta, saveTopicCache, showToast, L,
    onCapturePrependAnchor, onClearPrependAnchor,
  });

  const selectTopic = useCallback(
    (tid: string, targetHostId?: string) => {
      const nextHostId = targetHostId || activeHostId;
      if (targetHostId && targetHostId !== activeHostId) relayClient.setActiveHost(targetHostId);
      if (tid !== activeTopicId || (targetHostId && targetHostId !== activeHostId)) {
        sessionEpochRef.current += 1;
        activeSessionKeyRef.current = nextHostId && tid ? `${nextHostId}:${tid}` : "";
        loadingOlderEpochRef.current = null;
        onResetScrollForTopic();
        const cached = nextHostId ? topicCacheRef.current.get(`${nextHostId}:${tid}`) : undefined;
        restoreOrResetTopicView(tid, cached, true, setters);
        setActiveTopicId(tid);
      }
      onCloseSheet();
    },
    [activeHostId, activeTopicId, onResetScrollForTopic, onCloseSheet, setters],
  );

  const actions = useMobileTopicActions({
    activeTopic, setTopics, setMessages, setTopicQueue, setTopicApprovals,
    refreshAllHostsInbox, showToast, L, onPinToBottomNext,
  });
  const derived = useTopicSessionDerived(topicWorks, activeAgents, messages, activeTopic?.preferredAgentIds);
  const markTopicCreatedOpen = useCallback((tid: string) => {
    setMessagesTopicId(tid);
    setPageMeta((prev) => ({ ...prev, messagesLoading: false }));
  }, []);

  return {
    activeTopic, activeTopicId, setActiveTopicId, messages, messagesTopicId, activeAgentStates,
    topicQueue, setTopicQueue, topicApprovals, setTopicApprovals, ...derived,
    hasMoreMessages: pageMeta.hasMore, loadingOlder: pageMeta.loadingOlder,
    messagesLoading: pageMeta.messagesLoading, resetForEmptyHost, ensureDefaultTopic,
    markTopicCreatedOpen, handleLoadOlderMessages: loadOlderMessages, selectTopic, ...actions,
  };
}

interface UseMobileTopicActionsOptions {
  activeTopic: Topic | undefined;
  setTopics: React.Dispatch<React.SetStateAction<Topic[]>>;
  setMessages: React.Dispatch<React.SetStateAction<Message[]>>;
  setTopicQueue: React.Dispatch<React.SetStateAction<TopicQueueSnapshot | null>>;
  setTopicApprovals: React.Dispatch<React.SetStateAction<Record<string, Approval>>>;
  refreshAllHostsInbox: () => Promise<void>;
  showToast: (msg: string) => void;
  L: (zh: string, en: string) => string;
  onPinToBottomNext: () => void;
}

function useTopicResolutionActions({
  activeTopic,
  setMessages,
  setTopicApprovals,
  refreshAllHostsInbox,
  showToast,
  L,
}: Pick<
  UseMobileTopicActionsOptions,
  "activeTopic" | "setMessages" | "setTopicApprovals" | "refreshAllHostsInbox" | "showToast" | "L"
>) {
  const handleResolveApproval = useCallback(
    async (
      approvalId: string,
      body: { decision: "approve" | "reject" | "choose"; option?: string; reason?: string },
    ) => {
      const updated = await api.resolveApproval(approvalId, {
        ...body,
        decidedBy: L("手机端", "Mobile"),
      });
      setTopicApprovals((prev) => ({ ...prev, [updated.id]: updated }));
      showToast(L("已回执", "Submitted"));
      void refreshAllHostsInbox();
    },
    [refreshAllHostsInbox, showToast, L, setTopicApprovals],
  );

  const handleResolveDecision = useCallback(
    async (msgId: string, option: string) => {
      if (!activeTopic) return;
      try {
        const updated = await api.resolveDecision(
          activeTopic.id,
          msgId,
          option,
          L("手机端", "Mobile"),
        );
        setMessages((prev) => prev.map((m) => (m.id === updated.id ? updated : m)));
        showToast(L(`已拍板：${option}`, `Decided: ${option}`));
      } catch (e) {
        showToast(e instanceof Error ? e.message : L("拍板失败", "Decision failed"));
      }
    },
    [activeTopic, showToast, L, setMessages],
  );

  return { handleResolveApproval, handleResolveDecision };
}

function useMobileTopicActions(opts: UseMobileTopicActionsOptions) {
  const {
    activeTopic, setTopics, setTopicQueue, refreshAllHostsInbox, showToast, L, onPinToBottomNext,
  } = opts;

  const handleSendMessage = useCallback(
    async (content: string, attachmentIds: string[], delivery?: DeliveryMode) => {
      if (!activeTopic) throw new Error(L("当前没有选中的话题", "No topic selected"));
      onPinToBottomNext();
      const res = await api.postMessage(activeTopic.id, content, {
        attachmentIds: attachmentIds.length > 0 ? attachmentIds : undefined,
        delivery,
      });
      if (res.queue) setTopicQueue(res.queue);
      return { queued: Boolean(res.queued) };
    },
    [activeTopic, L, onPinToBottomNext, setTopicQueue],
  );

  const handleCancelTopic = useCallback(
    async (keepQueue = true, agentId?: string) => {
      if (!activeTopic) return;
      try {
        const res = await api.cancelTopic(activeTopic.id, { keepQueue, agentId });
        if (res.queue) setTopicQueue(res.queue);
        showToast(agentId ? L("已停止该成员", "Member stopped") : L("已停止当前运行", "Stopped"));
      } catch (e) {
        showToast(e instanceof Error ? e.message : L("停止失败", "Failed to stop"));
      }
    },
    [activeTopic, showToast, L, setTopicQueue],
  );

  const handleDismissStatus = useCallback(async () => {
    if (!activeTopic) return;
    try {
      const updated = await api.dismissNeedsReply(activeTopic.id);
      setTopics((prev) => prev.map((t) => (t.id === updated.id ? updated : t)));
      showToast(L("已标为已知晓", "Marked as acknowledged"));
      void refreshAllHostsInbox();
    } catch (e) {
      showToast(e instanceof Error ? e.message : L("操作失败", "Action failed"));
    }
  }, [activeTopic, setTopics, showToast, refreshAllHostsInbox, L]);

  const handleChangeAgentEfforts = useCallback(
    async (nextEfforts: Record<string, string>) => {
      if (!activeTopic) return;
      try {
        const updated = await api.updateTopic(activeTopic.id, { agentEfforts: nextEfforts });
        setTopics((prev) => prev.map((t) => (t.id === updated.id ? updated : t)));
      } catch (e) {
        showToast(
          e instanceof Error ? e.message : L("调整思考强度失败", "Failed to update reasoning effort"),
        );
      }
    },
    [activeTopic, setTopics, showToast, L],
  );

  const resolutionActions = useTopicResolutionActions(opts);

  return {
    handleSendMessage,
    handleCancelTopic,
    handleDismissStatus,
    handleChangeAgentEfforts,
    ...resolutionActions,
  };
}
