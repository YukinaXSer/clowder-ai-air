import {
  Archive,
  ArchiveRestore,
  ArrowDown,
  ArrowRight,
  Check,
  ChevronRight,
  Clock,
  Compass,
  Copy,
  CornerDownRight,
  Download,
  ExternalLink,
  FileDiff,
  FileText,
  Folder,
  FolderPlus,
  Info,
  LogIn,
  MessageSquare,
  PanelRight,
  Trash2,
  Upload,
  Webhook,
  X,
} from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  STATUS_META,
  type Agent,
  type Attachment,
  type Message,
  type Project,
  type ProjectWorktrees,
  type Topic,
  type Work,
} from "../lib/api";
import { isImeComposing } from "../lib/ime";
import { buildMessageTimeline } from "../lib/messageTimeline";
import { sortTimelineMessages } from "../lib/topicStream";
import { getStyleCopy, useUIStyle } from "../lib/uiStyle";
import { collectMessageWorkRefs } from "../lib/works";
import {
  flushTopicScrollSnapshots,
  getTopicScrollSnapshot,
  setTopicScrollSnapshot,
  type TopicScrollSnapshot,
} from "../lib/scrollMemory";
import { AgentAvatar, getHarnessInfo } from "./AgentAvatar";
import { CenterTabViewer, type TopicCenterTabs } from "./CenterTabViewer";
import {
  CLOWDER_FILE_REF_MIME,
  Composer,
  extractDroppedFiles,
  type ComposerHandle,
  type TopicDraft,
} from "./Composer";
import { FileTypeIcon } from "./FileTypeIcon";
import { FolderPickerPopover, shortenHomePath } from "./FolderPickerPopover";
import type { HarnessLoginRequest } from "./HarnessLoginModal";
import { LeadRoster } from "./LeadRoster";
import { MessageWorkCard } from "./MessageWorkCard";
import { ProcessSteps } from "./ProcessSteps";
import { WorktreePopover, type BrowsingWorktree } from "./WorktreePopover";
import { ImageLightbox } from "./markdown/FilePreviewModal";
import { MarkdownContent } from "./markdown/MarkdownContent";
import "./ChatPane.css";

interface ChatPaneProps {
  topic: Topic;
  projects: Project[];
  messages: Message[];
  messagesLoaded: boolean;
  agents: Agent[];
  activeAgents: string[];
  sceneOpen: boolean;
  draft: TopicDraft;
  centerTabs: TopicCenterTabs;
  onSelectCenterTab: (tabId: string) => void;
  onCloseCenterTab: (tabId: string) => void;
  onOpenFileTab: (fileRef: string) => void;
  onDraftChange: (updater: TopicDraft | ((prev: TopicDraft) => TopicDraft)) => void;
  onToggleScene: () => void;
  onOpenFilesPanel: (openAttachPicker?: boolean) => void;
  onAttachRefProject: (projectId: string) => Promise<void>;
  onAttachRefPath: (dirPath: string) => Promise<void>;
  onRemoveProject: (projectId: string) => Promise<void>;
  onSetPrimaryProject: (projectId: string) => Promise<void>;
  onRenameTopic: (title: string) => void;
  onSetLeadAgent: (agentId: string) => Promise<void>;
  onSend: (content: string, attachmentIds: string[]) => Promise<void>;
  onResolveDecision: (msgId: string, option: string) => Promise<void>;
  onCancel: () => Promise<void>;
  onDismissStatus: () => Promise<void>;
  onUnarchiveTopic?: () => Promise<void>;
  onDeleteTopicPermanently?: () => Promise<void>;
  focusMessageId?: string | null;
  onFocusMessageHandled?: () => void;
  onSelectTopic?: (topicId: string) => void;
  works?: Work[];
  onOpenWork?: (workId: string, version?: number) => void;
  worktreeRepos: ProjectWorktrees[];
  worktreesLoading: boolean;
  onRefreshWorktrees: () => void | Promise<void>;
  onBrowseWorktree: (wt: BrowsingWorktree) => void;
  onRemoveWorktrees: (projectId: string, paths: string[]) => Promise<string | null>;
  onRequestHarnessLogin?: (req: HarnessLoginRequest) => void;
}

function isAuthErrorText(text: string): boolean {
  const lower = text.toLowerCase();
  return (
    text.includes("登录或鉴权失效") ||
    lower.includes("not signed in") ||
    lower.includes("not logged in") ||
    lower.includes("not authenticated") ||
    lower.includes("authentication required") ||
    lower.includes("authentication failed") ||
    lower.includes("auth token is invalid") ||
    lower.includes("unauthorized")
  );
}

function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
}

type TimelineItem =
  | { kind: "message"; message: Message }
  | { kind: "dm_group"; id: string; messages: Message[] };

function groupTimelineItems(messages: Message[]): TimelineItem[] {
  const items: TimelineItem[] = [];
  for (const m of messages) {
    if (m.channel === "dm") {
      const prev = items[items.length - 1];
      if (prev && prev.kind === "dm_group") {
        prev.messages.push(m);
      } else {
        items.push({ kind: "dm_group", id: `dm-${m.id}`, messages: [m] });
      }
    } else {
      items.push({ kind: "message", message: m });
    }
  }
  return items;
}

function summarizeDMPreview(text: string): string {
  const first = text.replace(/\s+/g, " ").trim();
  if (first.length <= 36) return first;
  return `${first.slice(0, 36)}…`;
}

function summarizeReplySnippet(m: Message): string {
  const compact = m.content.replace(/\s+/g, " ").trim();
  if (compact) {
    if (compact.length <= 44) return compact;
    return `${compact.slice(0, 44)}…`;
  }
  const atts = m.attachments ?? [];
  if (atts.length > 0) {
    const names = atts.map((a) => a.name).join("、");
    const label = `[附件: ${names}]`;
    return label.length <= 44 ? label : `${label.slice(0, 44)}…`;
  }
  return "";
}

function formatAttSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

const BOTTOM_PIN_THRESHOLD = 48;
const JUMP_BTN_THRESHOLD = 160;
const ANCHOR_SETTLE_MS = 800;

function distanceFromBottom(el: HTMLElement): number {
  return Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight);
}

function captureTimelineSnapshot(
  el: HTMLElement,
  inner: HTMLElement | null,
): Omit<TopicScrollSnapshot, "updatedAt"> {
  const atBottom = distanceFromBottom(el) <= BOTTOM_PIN_THRESHOLD;
  const scrollTop = Math.max(0, Math.round(el.scrollTop));
  if (atBottom) {
    return { atBottom: true, scrollTop };
  }
  let anchorId: string | undefined;
  let anchorOffset: number | undefined;
  if (inner) {
    const containerTop = el.getBoundingClientRect().top;
    for (let i = 0; i < inner.children.length; i += 1) {
      const child = inner.children[i] as HTMLElement;
      const id = child.dataset.scrollAnchor;
      if (!id) continue;
      const rect = child.getBoundingClientRect();
      if (rect.bottom > containerTop + 4) {
        anchorId = id;
        anchorOffset = Math.round(rect.top - containerTop);
        break;
      }
    }
  }
  return { atBottom: false, scrollTop, anchorId, anchorOffset };
}

function applyTimelineAnchor(
  el: HTMLElement,
  inner: HTMLElement | null,
  anchorId: string,
  anchorOffset: number,
): boolean {
  if (!inner) return false;
  let target: HTMLElement | null = null;
  for (let i = 0; i < inner.children.length; i += 1) {
    const child = inner.children[i] as HTMLElement;
    if (child.dataset.scrollAnchor === anchorId) {
      target = child;
      break;
    }
  }
  if (!target) return false;
  const containerTop = el.getBoundingClientRect().top;
  const delta = target.getBoundingClientRect().top - containerTop - anchorOffset;
  if (Math.abs(delta) >= 1) {
    el.scrollTop = Math.max(0, el.scrollTop + delta);
  }
  return true;
}

export function ChatPane({
  topic,
  projects,
  messages,
  messagesLoaded,
  agents,
  activeAgents,
  sceneOpen,
  draft,
  centerTabs,
  onSelectCenterTab,
  onCloseCenterTab,
  onOpenFileTab,
  onDraftChange,
  onToggleScene,
  onOpenFilesPanel,
  onAttachRefProject,
  onAttachRefPath,
  onRemoveProject,
  onSetPrimaryProject,
  onRenameTopic,
  onSetLeadAgent,
  onSend,
  onResolveDecision,
  onCancel,
  onDismissStatus,
  onUnarchiveTopic,
  onDeleteTopicPermanently,
  focusMessageId,
  onFocusMessageHandled,
  onSelectTopic,
  works = [],
  onOpenWork,
  worktreeRepos,
  worktreesLoading,
  onRefreshWorktrees,
  onBrowseWorktree,
  onRemoveWorktrees,
  onRequestHarnessLogin,
}: ChatPaneProps) {
  const { uiStyle } = useUIStyle();
  const styleCopy = getStyleCopy(uiStyle);
  const [titleDraft, setTitleDraft] = useState(topic.title);
  const [editingTitle, setEditingTitle] = useState(false);
  const [repoMenuMode, setRepoMenuMode] = useState<"closed" | "summary" | "picker">("closed");
  const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null);
  const [highlightedMsgId, setHighlightedMsgId] = useState<string | null>(null);
  const [lightboxImg, setLightboxImg] = useState<{ src: string; alt?: string } | null>(null);
  const centerTabsRef = useRef<HTMLDivElement>(null);
  const [dragMode, setDragMode] = useState<"none" | "files" | "ref">("none");
  const [dropNotice, setDropNotice] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [showJumpToBottom, setShowJumpToBottom] = useState(false);
  const [hasUnreadBelow, setHasUnreadBelow] = useState(false);
  const dragDepthRef = useRef(0);
  const composerRef = useRef<ComposerHandle>(null);
  const copyTimerRef = useRef<number | null>(null);
  const highlightTimerRef = useRef<number | null>(null);
  const titleInputRef = useRef<HTMLInputElement>(null);
  const repoMenuRef = useRef<HTMLDivElement>(null);
  const timelineRef = useRef<HTMLDivElement>(null);
  const timelineInnerRef = useRef<HTMLDivElement>(null);
  const restoredTopicIdRef = useRef<string | null>(null);
  const isPinnedBottomRef = useRef(true);
  const pendingAnchorRef = useRef<{
    topicId: string;
    anchorId: string;
    anchorOffset: number;
    until: number;
  } | null>(null);
  const ignoreScrollUntilRef = useRef(0);
  const smoothToBottomUntilRef = useRef(0);
  const persistScrollTimerRef = useRef<number | null>(null);
  const prevMessageCountRef = useRef(0);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
      if (persistScrollTimerRef.current !== null) window.clearTimeout(persistScrollTimerRef.current);
    };
  }, []);

  useEffect(() => {
    if (editingTitle) {
      titleInputRef.current?.focus();
      titleInputRef.current?.select();
    }
  }, [editingTitle]);

  useEffect(() => {
    setEditingTitle(false);
    setRepoMenuMode("closed");
    setDropNotice("");
    setDragMode("none");
    setConfirmDelete(false);
    setShowJumpToBottom(false);
    setHasUnreadBelow(false);
    dragDepthRef.current = 0;
  }, [topic.id]);

  const hasCenterTabs = centerTabs.tabs.length > 0;
  const activeCenterTab = useMemo(
    () =>
      centerTabs.activeTabId !== "chat"
        ? centerTabs.tabs.find((t) => t.id === centerTabs.activeTabId) ?? null
        : null,
    [centerTabs.activeTabId, centerTabs.tabs],
  );

  // Scroll newly activated center tab into view smoothly.
  useEffect(() => {
    if (!hasCenterTabs || !centerTabsRef.current) return;
    const activeEl = centerTabsRef.current.querySelector(".center-tab.is-active") as HTMLElement | null;
    activeEl?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [hasCenterTabs, centerTabs.activeTabId, centerTabs.tabs.length]);

  // Escape returns from an open file/diff tab back to chat (unless a lightbox or input handles it).
  useEffect(() => {
    if (!activeCenterTab || lightboxImg) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return;
      if (document.querySelector(".modal-backdrop, .md-lightbox-backdrop")) return;
      onSelectCenterTab("chat");
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [activeCenterTab, lightboxImg, onSelectCenterTab]);

  useEffect(() => {
    if (!topic.archived) setConfirmDelete(false);
  }, [topic.archived]);

  const handleOpenFile = useCallback(
    (ref: string) => {
      onOpenFileTab(ref);
    },
    [onOpenFileTab],
  );

  const handleFillComposer = useCallback(
    (text: string) => {
      onDraftChange((prev) => {
        const curr = prev.text;
        const next = curr && !curr.endsWith("\n") && !curr.endsWith(" ") ? `${curr}\n${text}` : `${curr}${text}`;
        return { ...prev, text: next };
      });
    },
    [onDraftChange],
  );

  const handleQuoteFile = useCallback(
    (refText: string) => {
      onDraftChange((prev) => {
        const curr = prev.text;
        const sep = curr && !curr.endsWith(" ") && !curr.endsWith("\n") ? " " : "";
        return { ...prev, text: `${curr}${sep}${refText} ` };
      });
      if (activeCenterTab) {
        onSelectCenterTab("chat");
      }
      window.requestAnimationFrame(() => {
        composerRef.current?.focus();
      });
    },
    [activeCenterTab, onDraftChange, onSelectCenterTab],
  );

  const pinToBottomInstant = useCallback(() => {
    const el = timelineRef.current;
    if (!el) return;
    ignoreScrollUntilRef.current = performance.now() + 80;
    el.scrollTop = el.scrollHeight;
  }, []);

  const handleSendWithScroll = useCallback(
    async (content: string, attachmentIds: string[]) => {
      pendingAnchorRef.current = null;
      isPinnedBottomRef.current = true;
      setShowJumpToBottom(false);
      setHasUnreadBelow(false);
      pinToBottomInstant();
      setTopicScrollSnapshot(
        topic.id,
        { atBottom: true, scrollTop: timelineRef.current?.scrollHeight ?? 0 },
        true,
      );
      await onSend(content, attachmentIds);
    },
    [onSend, pinToBottomInstant, topic.id],
  );

  const handleSendFromVisual = useCallback(
    (text: string) => {
      void handleSendWithScroll(text, []);
    },
    [handleSendWithScroll],
  );

  const detectDragMode = (dt: DataTransfer): "none" | "files" | "ref" => {
    const types = Array.from(dt.types);
    if (types.includes(CLOWDER_FILE_REF_MIME)) return "ref";
    if (types.includes("Files")) return "files";
    return "none";
  };

  useEffect(() => {
    if (repoMenuMode !== "summary") return;
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (repoMenuRef.current && !repoMenuRef.current.contains(target)) {
        setRepoMenuMode("closed");
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setRepoMenuMode("closed");
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [repoMenuMode]);

  const commitTitle = () => {
    const trimmed = titleDraft.trim();
    if (trimmed && trimmed !== topic.title) {
      onRenameTopic(trimmed);
    } else {
      setTitleDraft(topic.title);
    }
    setEditingTitle(false);
  };

  const handleCopyContent = (msgId: string, text: string) => {
    void navigator.clipboard?.writeText(text);
    setCopiedMsgId(msgId);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => {
      setCopiedMsgId((curr) => (curr === msgId ? null : curr));
    }, 1200);
  };

  const handleJumpToMessage = useCallback(
    (targetId: string, behavior: ScrollBehavior = "smooth") => {
      if (activeCenterTab) {
        onSelectCenterTab("chat");
      }
      window.requestAnimationFrame(() => {
        const el = document.getElementById(`msg-${targetId}`);
        if (!el) return;
        const parentDetails = el.closest("details");
        if (parentDetails && !parentDetails.open) {
          parentDetails.open = true;
        }
        pendingAnchorRef.current = null;
        isPinnedBottomRef.current = false;
        el.scrollIntoView({ behavior, block: "center" });
        setHighlightedMsgId(null);
        window.requestAnimationFrame(() => {
          setHighlightedMsgId(targetId);
        });
        if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
        highlightTimerRef.current = window.setTimeout(() => {
          setHighlightedMsgId((curr) => (curr === targetId ? null : curr));
        }, 1600);
      });
    },
    [activeCenterTab, onSelectCenterTab],
  );

  const handleJumpToBottom = useCallback(() => {
    const el = timelineRef.current;
    if (!el) return;
    pendingAnchorRef.current = null;
    isPinnedBottomRef.current = true;
    setShowJumpToBottom(false);
    setHasUnreadBelow(false);
    smoothToBottomUntilRef.current = performance.now() + 1500;
    el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
    setTopicScrollSnapshot(topic.id, { atBottom: true, scrollTop: el.scrollHeight }, true);
  }, [topic.id]);

  const handleUserScrollIntent = useCallback(() => {
    pendingAnchorRef.current = null;
    ignoreScrollUntilRef.current = 0;
    smoothToBottomUntilRef.current = 0;
  }, []);

  const handleTimelineScroll = useCallback(() => {
    const el = timelineRef.current;
    if (!el) return;
    if (restoredTopicIdRef.current !== topic.id) return;
    const now = performance.now();
    if (now < ignoreScrollUntilRef.current) return;

    const dist = distanceFromBottom(el);
    const nearBottom = dist <= BOTTOM_PIN_THRESHOLD;
    if (smoothToBottomUntilRef.current > 0) {
      if (nearBottom || now >= smoothToBottomUntilRef.current) {
        smoothToBottomUntilRef.current = 0;
      } else {
        return;
      }
    }

    isPinnedBottomRef.current = nearBottom;
    setShowJumpToBottom(dist > JUMP_BTN_THRESHOLD);
    if (nearBottom) {
      setHasUnreadBelow(false);
    }

    const snap = captureTimelineSnapshot(el, timelineInnerRef.current);
    setTopicScrollSnapshot(topic.id, snap, false);
    if (persistScrollTimerRef.current === null) {
      persistScrollTimerRef.current = window.setTimeout(() => {
        persistScrollTimerRef.current = null;
        flushTopicScrollSnapshots();
      }, 150);
    }
  }, [topic.id]);

  useEffect(() => {
    setTitleDraft(topic.title);
  }, [topic.id, topic.title]);

  const orderedMessages = useMemo(() => sortTimelineMessages(messages), [messages]);
  const lastOrderedMessage = orderedMessages[orderedMessages.length - 1];

  // Flush the outgoing topic's already-captured scroll snapshot (DOM has already committed
  // the incoming topic by the time layout cleanup runs, so never re-read DOM here).
  useLayoutEffect(() => {
    return () => {
      if (persistScrollTimerRef.current !== null) {
        window.clearTimeout(persistScrollTimerRef.current);
        persistScrollTimerRef.current = null;
      }
      flushTopicScrollSnapshots();
      restoredTopicIdRef.current = null;
      pendingAnchorRef.current = null;
      smoothToBottomUntilRef.current = 0;
    };
  }, [topic.id]);

  // Flush the active topic's reading position before reload/tab close/backgrounding.
  useEffect(() => {
    const persistCurrent = () => {
      const el = timelineRef.current;
      if (!el || restoredTopicIdRef.current !== topic.id) return;
      const snap = captureTimelineSnapshot(el, timelineInnerRef.current);
      setTopicScrollSnapshot(topic.id, snap, true);
    };
    const onVisChange = () => {
      if (document.visibilityState === "hidden") persistCurrent();
    };
    window.addEventListener("pagehide", persistCurrent);
    document.addEventListener("visibilitychange", onVisChange);
    return () => {
      window.removeEventListener("pagehide", persistCurrent);
      document.removeEventListener("visibilitychange", onVisChange);
    };
  }, [topic.id]);

  // Restore saved scroll position (or jump straight to bottom on first visit) before paint.
  useLayoutEffect(() => {
    if (!messagesLoaded) return;
    if (restoredTopicIdRef.current === topic.id) return;
    const el = timelineRef.current;
    if (!el) return;

    restoredTopicIdRef.current = topic.id;
    prevMessageCountRef.current = orderedMessages.length;

    if (focusMessageId) {
      isPinnedBottomRef.current = false;
      pendingAnchorRef.current = null;
      return;
    }

    const saved = getTopicScrollSnapshot(topic.id);
    if (!saved || saved.atBottom) {
      isPinnedBottomRef.current = true;
      pendingAnchorRef.current = null;
      pinToBottomInstant();
      setShowJumpToBottom(false);
      setHasUnreadBelow(false);
      return;
    }

    isPinnedBottomRef.current = false;
    ignoreScrollUntilRef.current = performance.now() + 100;
    let anchored = false;
    if (saved.anchorId !== undefined && saved.anchorOffset !== undefined) {
      anchored = applyTimelineAnchor(el, timelineInnerRef.current, saved.anchorId, saved.anchorOffset);
      if (anchored) {
        pendingAnchorRef.current = {
          topicId: topic.id,
          anchorId: saved.anchorId,
          anchorOffset: saved.anchorOffset,
          until: performance.now() + ANCHOR_SETTLE_MS,
        };
      }
    }
    if (!anchored) {
      const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
      el.scrollTop = Math.min(saved.scrollTop, maxTop);
      pendingAnchorRef.current = null;
    }

    const dist = distanceFromBottom(el);
    if (dist <= BOTTOM_PIN_THRESHOLD) {
      isPinnedBottomRef.current = true;
      setShowJumpToBottom(false);
    } else {
      setShowJumpToBottom(dist > JUMP_BTN_THRESHOLD);
    }
    setHasUnreadBelow(false);
  }, [topic.id, messagesLoaded, focusMessageId, orderedMessages.length, pinToBottomInstant]);

  // Keep pinned to bottom (or stabilize restored anchor during async media/diagram layout).
  useEffect(() => {
    const inner = timelineInnerRef.current;
    if (!inner || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      const el = timelineRef.current;
      if (!el || restoredTopicIdRef.current !== topic.id) return;

      if (isPinnedBottomRef.current) {
        pinToBottomInstant();
        return;
      }

      const anchor = pendingAnchorRef.current;
      if (anchor && anchor.topicId === topic.id) {
        if (performance.now() <= anchor.until) {
          ignoreScrollUntilRef.current = performance.now() + 80;
          applyTimelineAnchor(el, inner, anchor.anchorId, anchor.anchorOffset);
        } else {
          pendingAnchorRef.current = null;
        }
      }
    });
    ro.observe(inner);
    return () => ro.disconnect();
  }, [topic.id, pinToBottomInstant]);

  // Handle explicit search/work jump target.
  useEffect(() => {
    if (!focusMessageId || !messagesLoaded) return;
    if (!orderedMessages.some((m) => m.id === focusMessageId)) return;
    const raf = window.requestAnimationFrame(() => {
      handleJumpToMessage(focusMessageId, "auto");
      onFocusMessageHandled?.();
    });
    return () => window.cancelAnimationFrame(raf);
  }, [focusMessageId, messagesLoaded, orderedMessages, handleJumpToMessage, onFocusMessageHandled]);

  // Follow newly arriving messages only when already pinned to bottom; otherwise surface a quiet indicator.
  useEffect(() => {
    if (!messagesLoaded || restoredTopicIdRef.current !== topic.id) return;
    if (orderedMessages.length > prevMessageCountRef.current) {
      if (isPinnedBottomRef.current) {
        pinToBottomInstant();
      } else if (lastOrderedMessage && lastOrderedMessage.channel !== "dm") {
        setHasUnreadBelow(true);
      }
    }
    prevMessageCountRef.current = orderedMessages.length;
  }, [
    orderedMessages.length,
    lastOrderedMessage?.id,
    lastOrderedMessage?.channel,
    topic.id,
    messagesLoaded,
    pinToBottomInstant,
  ]);

  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);
  const worksById = useMemo(() => new Map(works.map((w) => [w.id, w])), [works]);
  const messageById = useMemo(
    () => new Map(orderedMessages.map((m) => [m.id, m])),
    [orderedMessages],
  );
  const timelineItems = useMemo(() => groupTimelineItems(orderedMessages), [orderedMessages]);
  const st = STATUS_META[topic.status] ?? STATUS_META.idle;
  const statusDismissible = topic.status === "needs_reply" || topic.status === "error";
  const workingAgents = useMemo<Agent[]>(() => {
    const ids: string[] = [];
    const seen = new Set<string>();
    const add = (id: string | undefined) => {
      if (!id || seen.has(id)) return;
      seen.add(id);
      ids.push(id);
    };
    for (const id of activeAgents) add(id);
    for (const m of orderedMessages) {
      if (m.status === "streaming" && m.agentId) add(m.agentId);
    }
    return ids.map((id) => {
      const found = agentMap.get(id);
      if (found) return found;
      const streamMsg = orderedMessages.find((m) => m.status === "streaming" && m.agentId === id);
      return {
        id,
        displayName: streamMsg?.senderName ?? id,
        name: id,
        avatar: "",
        color: "#2383e2",
        adapter: "claude",
        model: "",
        reasoningEffort: "",
        aliases: [],
        available: true,
        createdAt: "",
        updatedAt: "",
      };
    });
  }, [activeAgents, orderedMessages, agentMap]);
  const lastStreamingPublicMsg = useMemo(() => {
    for (let i = orderedMessages.length - 1; i >= 0; i -= 1) {
      const m = orderedMessages[i];
      if (m.status === "streaming" && m.channel !== "dm") return m;
    }
    return null;
  }, [orderedMessages]);
  const hasGitWorktrees = useMemo(
    () => worktreeRepos.some((r) => r.isGitRepo && r.worktrees.length > 0),
    [worktreeRepos],
  );
  const showLiveCapsule = hasGitWorktrees || topic.status === "working" || workingAgents.length > 0;
  const primaryProject = topic.projects[0] ?? null;
  const extraRepoCount = Math.max(0, topic.projects.length - 1);
  const attachedPaths = useMemo(() => topic.projects.map((p) => p.path), [topic.projects]);

  return (
    <section
      className="chat-col"
      onDragEnter={(e) => {
        const mode = detectDragMode(e.dataTransfer);
        if (mode === "none") return;
        e.preventDefault();
        dragDepthRef.current += 1;
        setDragMode(mode);
      }}
      onDragOver={(e) => {
        const mode = detectDragMode(e.dataTransfer);
        if (mode === "none") return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
      }}
      onDragLeave={(e) => {
        const mode = detectDragMode(e.dataTransfer);
        if (mode === "none") return;
        dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
        if (dragDepthRef.current === 0) setDragMode("none");
      }}
      onDrop={(e) => {
        const mode = detectDragMode(e.dataTransfer);
        if (mode === "none") return;
        e.preventDefault();
        dragDepthRef.current = 0;
        setDragMode("none");
        if (mode === "ref") {
          const refText = e.dataTransfer.getData(CLOWDER_FILE_REF_MIME);
          if (refText) handleQuoteFile(refText);
          return;
        }
        const { files, skippedDirs } = extractDroppedFiles(e.dataTransfer);
        if (skippedDirs > 0) {
          setDropNotice("暂不支持直接拖入文件夹，请点击顶部目录按钮附挂参考目录");
        }
        if (files.length > 0) {
          composerRef.current?.addFiles(files);
        }
      }}
    >
      <header className={`chat-topbar${!sceneOpen ? " is-scene-closed" : ""}`}>
        <div className="chat-topbar-left">
          {hasCenterTabs ? (
            <div className="center-tabs" ref={centerTabsRef} role="tablist" aria-label="主区视图标签">
              <button
                type="button"
                role="tab"
                aria-selected={centerTabs.activeTabId === "chat"}
                className={`center-tab${centerTabs.activeTabId === "chat" ? " is-active" : ""}`}
                title={
                  primaryProject
                    ? `${primaryProject.name} / ${topic.title}`
                    : topic.title
                }
                onClick={() => onSelectCenterTab("chat")}
              >
                <MessageSquare size={13.5} strokeWidth={1.85} className="center-tab-ico" />
                <span className="center-tab-name">对话</span>
              </button>

              {centerTabs.tabs.map((tab) => {
                const isActive = centerTabs.activeTabId === tab.id;
                const fullTooltip =
                  tab.kind === "diff"
                    ? `${tab.repoName}/${tab.relPath}（Git 更改）`
                    : tab.fileRef;
                return (
                  <div
                    key={tab.id}
                    role="tab"
                    tabIndex={0}
                    aria-selected={isActive}
                    className={`center-tab${isActive ? " is-active" : ""}`}
                    title={fullTooltip}
                    onClick={() => onSelectCenterTab(tab.id)}
                    onAuxClick={(e) => {
                      if (e.button === 1) {
                        e.preventDefault();
                        onCloseCenterTab(tab.id);
                      }
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        onSelectCenterTab(tab.id);
                      }
                    }}
                  >
                    {tab.kind === "diff" ? (
                      <FileDiff size={13.5} strokeWidth={1.85} className="center-tab-ico is-diff" />
                    ) : (
                      <FileTypeIcon name={tab.title} size={14} />
                    )}
                    <span className="center-tab-name">{tab.title}</span>
                    <button
                      type="button"
                      className="center-tab-close"
                      title="关闭标签"
                      aria-label={`关闭 ${tab.title}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        onCloseCenterTab(tab.id);
                      }}
                    >
                      <X size={12} />
                    </button>
                  </div>
                );
              })}
            </div>
          ) : (
            <div className="crumb-wrap">
            <div className="crumb-repo-wrap" ref={repoMenuRef}>
              <button
                type="button"
                className={`crumb-repo-btn${repoMenuMode !== "closed" ? " is-open" : ""}`}
                title={
                  primaryProject
                    ? `主目录：${primaryProject.path}（点击查看或附挂参考目录）`
                    : "当前未关联目录（点击挂载工作目录）"
                }
                onClick={() => {
                  setRepoMenuMode((m) => (m === "closed" ? "summary" : "closed"));
                }}
              >
                <Folder
                  size={13}
                  color={primaryProject ? "var(--blue)" : "var(--ink-3)"}
                  style={{ flexShrink: 0 }}
                />
                {primaryProject ? (
                  <>
                    <span className="crumb-repo-name">{primaryProject.name}</span>
                    {extraRepoCount > 0 && (
                      <span className="crumb-extra">+{extraRepoCount}</span>
                    )}
                  </>
                ) : (
                  <span className="crumb-extra">纯讨论</span>
                )}
              </button>

              {repoMenuMode === "summary" && (
                <div className="crumb-popover">
                  <div className="crumb-pop-head">
                    <span>工作目录 ({topic.projects.length})</span>
                    <button
                      type="button"
                      className="crumb-pop-link"
                      onClick={() => {
                        setRepoMenuMode("closed");
                        onOpenFilesPanel(false);
                      }}
                    >
                      打开文件树
                    </button>
                  </div>

                  {topic.projects.length === 0 ? (
                    <div className="crumb-pop-empty">
                      当前为纯讨论话题，尚未关联本地目录
                    </div>
                  ) : (
                    topic.projects.map((repo, idx) => {
                      const isPrimary = idx === 0;
                      return (
                        <div
                          key={repo.id}
                          className="crumb-pop-row"
                          onClick={() => {
                            setRepoMenuMode("closed");
                            onOpenFilesPanel(false);
                          }}
                        >
                          <Folder
                            size={14}
                            style={{
                              color: isPrimary ? "var(--blue)" : "var(--ink-2)",
                              flexShrink: 0,
                            }}
                          />
                          <div className="crumb-pop-main">
                            <span className="crumb-pop-name">{repo.name}</span>
                            <span className="crumb-pop-path" title={repo.path}>
                              {shortenHomePath(repo.path)}
                            </span>
                          </div>
                          {isPrimary ? (
                            <span
                              className="repo-role-badge is-primary"
                              title="主工作目录（Agent 默认在此目录运行）"
                            >
                              主目录
                            </span>
                          ) : (
                            <button
                              type="button"
                              className="repo-role-badge is-ref is-clickable"
                              title="点击设为主目录"
                              onClick={(e) => {
                                e.stopPropagation();
                                void onSetPrimaryProject(repo.id);
                              }}
                            >
                              参考
                            </button>
                          )}
                          {!isPrimary && (
                            <button
                              type="button"
                              className="crumb-pop-rm"
                              title="卸载此参考目录"
                              onClick={(e) => {
                                e.stopPropagation();
                                void onRemoveProject(repo.id);
                              }}
                            >
                              <X size={12} />
                            </button>
                          )}
                        </div>
                      );
                    })
                  )}

                  <div className="crumb-pop-divider" />
                  <button
                    type="button"
                    className="crumb-pop-action"
                    onClick={() => setRepoMenuMode("picker")}
                  >
                    <FolderPlus size={14} />
                    <span>{topic.projects.length === 0 ? "挂载工作目录…" : "附挂参考目录…"}</span>
                  </button>
                </div>
              )}

              {repoMenuMode === "picker" && (
                <FolderPickerPopover
                  projects={projects}
                  selectedPaths={attachedPaths}
                  disabledPaths={attachedPaths}
                  onSelectProject={async (p) => {
                    await onAttachRefProject(p.id);
                  }}
                  onSelectPath={async (dirPath) => {
                    await onAttachRefPath(dirPath);
                  }}
                  onClose={() => setRepoMenuMode("closed")}
                />
              )}
            </div>

            <span className="crumb-sep" aria-hidden="true">/</span>

            {editingTitle ? (
              <input
                ref={titleInputRef}
                className="title-input is-editing"
                value={titleDraft}
                aria-label="话题标题"
                onChange={(e) => setTitleDraft(e.target.value)}
                onBlur={commitTitle}
                onKeyDown={(e) => {
                  if (isImeComposing(e)) return;
                  if (e.key === "Enter") {
                    e.preventDefault();
                    commitTitle();
                  } else if (e.key === "Escape") {
                    e.preventDefault();
                    setTitleDraft(topic.title);
                    setEditingTitle(false);
                  }
                }}
              />
            ) : (
              <button
                type="button"
                className="title-btn"
                title="点击重命名话题"
                onClick={() => {
                  setTitleDraft(topic.title);
                  setEditingTitle(true);
                }}
              >
                {topic.title}
              </button>
            )}
          </div>
          )}
        </div>

        <div className="chat-topbar-right">
          <LeadRoster
            agents={agents}
            leadAgentId={topic.leadAgentId}
            placement="topbar"
            onSelect={onSetLeadAgent}
          />
          {(agents.some((a) => a.available) || Boolean(topic.leadAgentId)) &&
            (statusDismissible || showLiveCapsule || !sceneOpen) && (
              <span className="topbar-divider" aria-hidden="true" />
            )}
          {statusDismissible && (
            <button
              type="button"
              className="status-tag is-dismissible"
              style={{ background: st.tint, color: st.ink }}
              title={`${topic.needsReplyNote || topic.statusNote || st.label}（点击标记已知晓，移出待我回复）`}
              onClick={() => void onDismissStatus()}
            >
              <span className="dot" style={{ background: st.color }} />
              <span>{st.label}</span>
              <X size={11} className="status-tag-dismiss" />
            </button>
          )}
          <WorktreePopover
            topic={topic}
            agents={agents}
            workingAgents={workingAgents}
            isRouting={topic.status === "working" && workingAgents.length === 0}
            repos={worktreeRepos}
            loading={worktreesLoading}
            onRefresh={onRefreshWorktrees}
            onSelectTopic={(tid) => onSelectTopic?.(tid)}
            onBrowseWorktree={onBrowseWorktree}
            onQuotePath={handleQuoteFile}
            onRemoveWorktrees={onRemoveWorktrees}
            onJumpStreaming={
              lastStreamingPublicMsg
                ? () => handleJumpToMessage(lastStreamingPublicMsg.id)
                : undefined
            }
          />
          {!sceneOpen && (
            <button
              type="button"
              className="icon-btn"
              title="展开文件面板"
              aria-label="展开文件面板"
              onClick={onToggleScene}
            >
              <PanelRight size={15} strokeWidth={1.7} />
            </button>
          )}
        </div>
      </header>

      {activeCenterTab && (
        <CenterTabViewer
          key={activeCenterTab.id}
          topicId={topic.id}
          tab={activeCenterTab}
          agents={agents}
          onOpenFile={handleOpenFile}
          onQuoteFile={handleQuoteFile}
        />
      )}

      {topic.archived && (
        <div className={`archived-banner${activeCenterTab ? " is-hidden-by-tab" : ""}`} role="status">
          <div className="archived-banner-text">
            <Archive size={13} className="archived-banner-icon" />
            <span>此话题已归档，仅隐藏于侧边栏；发送消息会自动恢复</span>
          </div>
          <div className="archived-banner-actions">
            {confirmDelete ? (
              <>
                <span className="archived-delete-warn">彻底删除后无法恢复？</span>
                <button
                  type="button"
                  className="archived-banner-btn is-danger"
                  onClick={() => void onDeleteTopicPermanently?.()}
                >
                  确认删除
                </button>
                <button
                  type="button"
                  className="archived-banner-btn"
                  onClick={() => setConfirmDelete(false)}
                >
                  取消
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  className="archived-banner-btn is-primary"
                  onClick={() => void onUnarchiveTopic?.()}
                >
                  <ArchiveRestore size={12.5} />
                  <span>恢复到列表</span>
                </button>
                <button
                  type="button"
                  className="archived-banner-btn is-muted-danger"
                  onClick={() => setConfirmDelete(true)}
                >
                  <Trash2 size={12} />
                  <span>彻底删除</span>
                </button>
              </>
            )}
          </div>
        </div>
      )}

      <div className={`timeline-stage${activeCenterTab ? " is-hidden-by-tab" : ""}`}>
        <div
          className="timeline"
          ref={timelineRef}
          onScroll={handleTimelineScroll}
          onWheel={handleUserScrollIntent}
          onTouchStart={handleUserScrollIntent}
          onPointerDown={handleUserScrollIntent}
          onKeyDown={handleUserScrollIntent}
        >
          <div className="timeline-inner" ref={timelineInnerRef}>
            {messagesLoaded && messages.length === 0 && (
              <div className="empty-state">
              <h2>{styleCopy.emptyTopicTitle}</h2>
              <p>
                直接描述需求，或用{" "}
                {agents
                  .filter((a) => a.available)
                  .slice(0, 3)
                  .map((a, idx) => (
                    <span key={a.id}>
                      {idx > 0 ? " / " : ""}
                      <code>@{a.name}</code>
                    </span>
                  ))}{" "}
                {styleCopy.emptyTopicHintSuffix}
              </p>
            </div>
          )}

          {timelineItems.map((item, itemIdx) => {
            if (item.kind === "dm_group") {
              const pairNames: string[] = [];
              const seenIds = new Set<string>();
              const peerTopicLabels: string[] = [];
              const seenPeerTopics = new Set<string>();
              for (const dm of item.messages) {
                for (const id of [dm.agentId, dm.recipientAgentId]) {
                  if (id && !seenIds.has(id)) {
                    seenIds.add(id);
                    pairNames.push(agentMap.get(id)?.displayName ?? id);
                  }
                }
                if (dm.peerTopicId && !seenPeerTopics.has(dm.peerTopicId)) {
                  seenPeerTopics.add(dm.peerTopicId);
                  peerTopicLabels.push(dm.peerTopicTitle || dm.peerTopicId);
                }
              }
              const streaming = item.messages.some((dm) => dm.status === "streaming");
              const lastDM = item.messages[item.messages.length - 1];
              const preview = lastDM?.content ? summarizeDMPreview(lastDM.content) : "";
              const hasCrossTopic = peerTopicLabels.length > 0;
              const foldTitle = hasCrossTopic
                ? peerTopicLabels.length === 1
                  ? `跨话题私聊 · ${peerTopicLabels[0]} · ${item.messages.length} 条`
                  : `跨话题私聊了 ${item.messages.length} 条`
                : `${pairNames.length > 0 ? pairNames.join(" ↔ ") : "同伴"} 私聊了 ${item.messages.length} 条`;

              return (
                <details className="dm-fold" key={item.id} data-scroll-anchor={item.id}>
                  <summary>
                    <ChevronRight size={13} className="dm-chevron" />
                    <MessageSquare size={12.5} className="dm-icon" />
                    <span className="dm-title">{foldTitle}</span>
                    {streaming && <span className="dm-live">沟通中…</span>}
                    {preview && <span className="dm-preview">· {preview}</span>}
                  </summary>
                  <div className="dm-list">
                    {item.messages.map((dm) => {
                      const fromName =
                        (dm.agentId ? agentMap.get(dm.agentId)?.displayName : undefined) ??
                        dm.senderName ??
                        dm.agentId ??
                        "成员";
                      const toName = dm.recipientAgentId
                        ? agentMap.get(dm.recipientAgentId)?.displayName ?? dm.recipientAgentId
                        : "";
                      const peerLabel = dm.peerTopicTitle || dm.peerTopicId || "";
                      const peerChip =
                        dm.peerTopicId && peerLabel ? (
                          onSelectTopic ? (
                            <button
                              type="button"
                              className="dm-peer-topic"
                              title={`跳转到话题「${peerLabel}」`}
                              onClick={() => onSelectTopic(dm.peerTopicId!)}
                            >
                              {peerLabel}
                            </button>
                          ) : (
                            <span className="dm-peer-topic">{peerLabel}</span>
                          )
                        ) : null;
                      return (
                        <div
                          className={`dm-item${highlightedMsgId === dm.id ? " is-jump-highlight" : ""}`}
                          id={`msg-${dm.id}`}
                          key={dm.id}
                        >
                          <div className="dm-item-head">
                            <span className="dm-item-who">
                              {dm.peerDirection === "in" && peerChip}
                              {fromName}
                              {toName ? " → " : ""}
                              {dm.peerDirection === "out" && peerChip}
                              {toName}
                            </span>
                            <span className="msg-meta">{formatTime(dm.createdAt)}</span>
                            {dm.status === "streaming" && (
                              <span className="msg-meta" style={{ color: "var(--blue)" }}>
                                回复中…
                              </span>
                            )}
                          </div>
                          {dm.content && (
                            <div className="dm-item-body">
                              <MarkdownContent
                                content={dm.content}
                                topicId={topic.id}
                                agents={agents}
                                streaming={dm.status === "streaming"}
                                compact
                                onOpenFile={handleOpenFile}
                                onFillComposer={handleFillComposer}
                              />
                            </div>
                          )}
                          {dm.errorText && <div className="msg-error">{dm.errorText}</div>}
                        </div>
                      );
                    })}
                  </div>
                </details>
              );
            }

            const m = item.message;
            if (m.senderType === "user") {
              const atts: Attachment[] = m.attachments ?? [];
              const imgAtts = atts.filter((a) => a.isImage && a.url);
              const fileAtts = atts.filter((a) => !a.isImage || !a.url);
              return (
                <div
                  className={`msg-block${highlightedMsgId === m.id ? " is-jump-highlight" : ""}`}
                  id={`msg-${m.id}`}
                  data-scroll-anchor={m.id}
                  key={m.id}
                >
                  <div className="msg-user">
                    {imgAtts.length > 0 && (
                      <div className={`msg-att-imgs${imgAtts.length === 1 ? " is-single" : ""}`}>
                        {imgAtts.map((a) => (
                          <button
                            key={a.id}
                            type="button"
                            className="msg-att-img-btn"
                            title={`${a.name} (${formatAttSize(a.size)})`}
                            onClick={() => setLightboxImg({ src: a.url!, alt: a.name })}
                          >
                            <img src={a.url} alt={a.name} loading="lazy" />
                          </button>
                        ))}
                      </div>
                    )}
                    {fileAtts.length > 0 && (
                      <div className="msg-att-files">
                        {fileAtts.map((a) => {
                          const canPreviewText = Boolean(a.isText && a.path);
                          const downloadHref = a.url
                            ? `${a.url}${a.url.includes("?") ? "&" : "?"}download=1`
                            : undefined;
                          return (
                            <div key={a.id} className="msg-att-chip">
                              <button
                                type="button"
                                className="msg-att-chip-main"
                                title={
                                  canPreviewText
                                    ? `点击预览 ${a.name}`
                                    : `${a.name} (${formatAttSize(a.size)})`
                                }
                                onClick={() => {
                                  if (canPreviewText && a.path) {
                                    handleOpenFile(a.path);
                                  } else if (a.url) {
                                    window.open(a.url, "_blank", "noopener,noreferrer");
                                  }
                                }}
                              >
                                <FileText size={13} className="msg-att-chip-ico" />
                                <span className="msg-att-chip-name">{a.name}</span>
                                <span className="msg-att-chip-meta">
                                  {a.lines && a.lines > 0 ? `${a.lines} 行` : formatAttSize(a.size)}
                                </span>
                              </button>
                              {downloadHref && (
                                <a
                                  href={downloadHref}
                                  download={a.name}
                                  className="msg-att-chip-dl"
                                  title="下载文件"
                                >
                                  <Download size={12} />
                                </a>
                              )}
                            </div>
                          );
                        })}
                      </div>
                    )}
                    {m.content && (
                      <MarkdownContent
                        content={m.content}
                        topicId={topic.id}
                        agents={agents}
                        compact
                        onOpenFile={handleOpenFile}
                      />
                    )}
                  </div>
                  {m.routingNote && <div className="msg-user-note">{m.routingNote}</div>}
                </div>
              );
            }

            if (m.senderType === "event") {
              const srcLabel =
                m.eventMeta?.sourceName || m.eventMeta?.sourceId || m.senderName || "外部事件";
              const evType = m.eventMeta?.eventType;
              const evUrl = m.eventMeta?.url;
              return (
                <article
                  className={`msg-event${highlightedMsgId === m.id ? " is-jump-highlight" : ""}`}
                  id={`msg-${m.id}`}
                  data-scroll-anchor={m.id}
                  key={m.id}
                >
                  <div className="msg-event-head">
                    <span className="msg-event-badge">
                      <Webhook size={12} />
                      <span>{srcLabel}</span>
                    </span>
                    {evType && <span className="msg-event-type">{evType}</span>}
                    {m.eventMeta?.local && <span className="msg-event-tag">本机</span>}
                    {evUrl && (
                      <a
                        className="msg-event-link"
                        href={evUrl}
                        target="_blank"
                        rel="noreferrer"
                        title={evUrl}
                      >
                        <span>来源链接</span>
                        <ExternalLink size={11} />
                      </a>
                    )}
                    <span className="msg-event-time">{formatTime(m.createdAt)}</span>
                  </div>
                  {m.content && (
                    <div className="msg-event-body">
                      <MarkdownContent
                        content={m.content}
                        topicId={topic.id}
                        agents={agents}
                        compact
                        onOpenFile={handleOpenFile}
                      />
                    </div>
                  )}
                  {m.routingNote && <div className="msg-event-note">{m.routingNote}</div>}
                </article>
              );
            }

            if (m.senderType === "schedule") {
              const schedName = m.scheduleMeta?.scheduleName || m.senderName || "定时任务";
              return (
                <article
                  className={`msg-event${highlightedMsgId === m.id ? " is-jump-highlight" : ""}`}
                  id={`msg-${m.id}`}
                  data-scroll-anchor={m.id}
                  key={m.id}
                >
                  <div className="msg-event-head">
                    <span className="msg-event-badge">
                      <Clock size={12} />
                      <span>定时任务 · {schedName}</span>
                    </span>
                    {m.scheduleMeta?.cronExpr && (
                      <span className="msg-event-type">{m.scheduleMeta.cronExpr}</span>
                    )}
                    {m.scheduleMeta?.manual && <span className="msg-event-tag">手动触发</span>}
                    <span className="msg-event-time">{formatTime(m.createdAt)}</span>
                  </div>
                  {m.content && (
                    <div className="msg-event-body">
                      <MarkdownContent
                        content={m.content}
                        topicId={topic.id}
                        agents={agents}
                        compact
                        onOpenFile={handleOpenFile}
                      />
                    </div>
                  )}
                  {m.routingNote && <div className="msg-event-note">{m.routingNote}</div>}
                </article>
              );
            }

            if (m.senderType === "system") {
              const sysWorks = collectMessageWorkRefs(m);
              const publisherName =
                (m.agentId ? agentMap.get(m.agentId)?.displayName : undefined) ||
                m.senderName ||
                "";
              return (
                <div
                  className={`msg-block${highlightedMsgId === m.id ? " is-jump-highlight" : ""}`}
                  id={`msg-${m.id}`}
                  data-scroll-anchor={m.id}
                  key={m.id}
                >
                  {m.content && <div className="msg-system">{m.content}</div>}
                  {sysWorks.length > 0 && (
                    <div className="msg-work-list" style={{ marginTop: m.content ? 6 : 0 }}>
                      {sysWorks.map((wr) => (
                        <MessageWorkCard
                          key={wr.workId}
                          workRef={wr}
                          work={worksById.get(wr.workId)}
                          topicId={topic.id}
                          agents={agents}
                          publisherName={publisherName || "已发布作品"}
                          onOpenWork={onOpenWork}
                        />
                      ))}
                    </div>
                  )}
                  {m.decision && (
                    <div
                      className={`decision-box${m.decision.resolved ? " is-done" : ""}`}
                      style={{ marginLeft: 0 }}
                    >
                      <div className="decision-q">
                        {m.decision.resolved
                          ? `已拍板：${m.decision.resolved}`
                          : m.decision.question}
                      </div>
                      {!m.decision.resolved && (
                        <div className="decision-opts">
                          {m.decision.options.map((opt, idx) => (
                            <button
                              key={opt}
                              type="button"
                              className={`btn${idx === 0 ? " primary" : ""}`}
                              onClick={() => void onResolveDecision(m.id, opt)}
                            >
                              {opt}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            }

            const ag = m.agentId ? agentMap.get(m.agentId) : undefined;
            const timelineBlocks = buildMessageTimeline(m);
            const isWaitingFirstToken =
              m.status === "streaming" && timelineBlocks.length === 0;
            const isLead = Boolean(ag && topic.leadAgentId && ag.id === topic.leadAgentId);
            const explicitModel = ag?.model?.trim() ?? "";
            const inTok = m.usage?.inputTokens ?? 0;
            const outTok = m.usage?.outputTokens ?? 0;
            const hasUsage = Boolean(m.usage && (inTok || outTok));
            const harnessLabel = ag ? getHarnessInfo(ag.adapter).label : "";
            const modelLine = explicitModel
              ? `${harnessLabel ? `${harnessLabel} · ` : ""}${explicitModel}`
              : harnessLabel
                ? `${harnessLabel}（默认模型）`
                : "";
            const drawerModelLine = explicitModel
              ? `${harnessLabel ? `${harnessLabel} · ` : ""}${explicitModel}`
              : harnessLabel;
            const hasMetaInfo = Boolean(modelLine || hasUsage);
            const triggerMsg = m.triggerMessageId ? messageById.get(m.triggerMessageId) : undefined;
            const prevTimelineItem = itemIdx > 0 ? timelineItems[itemIdx - 1] : undefined;
            const directlyFollowsTrigger =
              Boolean(
                triggerMsg &&
                  prevTimelineItem &&
                  prevTimelineItem.kind === "message" &&
                  prevTimelineItem.message.id === triggerMsg.id,
              );
            const isSelfContinuation = Boolean(
              triggerMsg &&
                triggerMsg.senderType === "agent" &&
                m.agentId &&
                triggerMsg.agentId === m.agentId,
            );
            const showReplyRef = Boolean(
              triggerMsg &&
                !directlyFollowsTrigger &&
                triggerMsg.channel !== "dm" &&
                (triggerMsg.senderType === "user" ||
                  triggerMsg.senderType === "agent" ||
                  triggerMsg.senderType === "event" ||
                  triggerMsg.senderType === "schedule") &&
                (isSelfContinuation ||
                  triggerMsg.content.trim().length > 0 ||
                  (triggerMsg.attachments?.length ?? 0) > 0),
            );
            const replyRefPrefix =
              triggerMsg?.senderType === "agent"
                ? isSelfContinuation
                  ? "接续前段"
                  : `回复 ${
                      (triggerMsg.agentId ? agentMap.get(triggerMsg.agentId)?.displayName : undefined) ??
                      triggerMsg.senderName ??
                      triggerMsg.agentId ??
                      "成员"
                    }`
                : triggerMsg?.senderType === "event"
                  ? `响应 ${
                      triggerMsg.eventMeta?.sourceName ||
                      triggerMsg.eventMeta?.sourceId ||
                      triggerMsg.senderName ||
                      "外部事件"
                    }`
                  : triggerMsg?.senderType === "schedule"
                    ? `执行 ${triggerMsg.scheduleMeta?.scheduleName || triggerMsg.senderName || "定时任务"}`
                    : "回复";
            const replyRefSnippet = triggerMsg ? summarizeReplySnippet(triggerMsg) : "";
            const replyRefLabel = replyRefSnippet
              ? `${replyRefPrefix}「${replyRefSnippet}」`
              : isSelfContinuation && triggerMsg
                ? `接续 ${formatTime(triggerMsg.createdAt)} 的执行`
                : replyRefPrefix;

            const agentWorkRefs = collectMessageWorkRefs(m);

            return (
              <article
                className={`msg-agent-row${highlightedMsgId === m.id ? " is-jump-highlight" : ""}`}
                id={`msg-${m.id}`}
                data-scroll-anchor={m.id}
                key={m.id}
              >
                <AgentAvatar
                  agent={
                    ag ?? {
                      displayName: m.senderName ?? m.agentId ?? "Agent",
                      name: m.agentId ?? "agent",
                      avatar: "",
                      color: "#2383e2",
                      adapter: "claude",
                    }
                  }
                  size={36}
                  showHarnessCorner
                />

                <div className="msg-agent-col">
                  <div className="msg-agent-head">
                    <div className="msg-agent-head-left">
                      <span className="msg-sender">{ag?.displayName ?? m.senderName ?? m.agentId}</span>
                      {isLead && (
                        <span
                          className="msg-lead-icon"
                          title="本话题统筹"
                          aria-label="本话题统筹"
                        >
                          <Compass size={12} />
                        </span>
                      )}
                      {explicitModel && <span className="msg-model">{explicitModel}</span>}
                      <span className="msg-meta">{formatTime(m.createdAt)}</span>
                      {m.status === "interrupted" && (
                        <span className="msg-meta" style={{ color: "var(--amber)" }}>
                          已中断
                        </span>
                      )}
                    </div>

                    {(hasMetaInfo || Boolean(m.content)) && (
                      <div className="msg-agent-head-right">
                        {hasMetaInfo && (
                          <span className="msg-info-wrap">
                            <button
                              type="button"
                              className="msg-icon-btn"
                              aria-label="查看模型与用量"
                            >
                              <Info size={13} />
                            </button>
                            <span className="msg-info-pop" role="tooltip">
                              {modelLine && <span>{modelLine}</span>}
                              {hasUsage && (
                                <span>
                                  输入 {inTok.toLocaleString()} · 输出 {outTok.toLocaleString()} tokens
                                </span>
                              )}
                            </span>
                          </span>
                        )}
                        {m.content && (
                          <button
                            type="button"
                            className={`msg-icon-btn${copiedMsgId === m.id ? " is-copied" : ""}`}
                            title={copiedMsgId === m.id ? "已复制" : "复制回复"}
                            aria-label={copiedMsgId === m.id ? "已复制" : "复制回复"}
                            onClick={() => handleCopyContent(m.id, m.content)}
                          >
                            {copiedMsgId === m.id ? <Check size={13} /> : <Copy size={13} />}
                          </button>
                        )}
                      </div>
                    )}
                  </div>

                  {showReplyRef && triggerMsg && (
                    <button
                      type="button"
                      className="msg-reply-ref"
                      title={triggerMsg.content}
                      onClick={() => handleJumpToMessage(triggerMsg.id)}
                    >
                      <CornerDownRight size={11.5} className="msg-reply-ref-icon" />
                      <span className="msg-reply-ref-text">{replyRefLabel}</span>
                    </button>
                  )}

                  {m.routingNote && <div className="msg-route-note">{m.routingNote}</div>}

                  {timelineBlocks.map((block, blockIdx) => {
                    const isTrailingBlock = blockIdx === timelineBlocks.length - 1;
                    if (block.kind === "steps") {
                      return (
                        <ProcessSteps
                          key={block.id}
                          message={m}
                          topicId={topic.id}
                          agents={agents}
                          drawerModelLine={drawerModelLine}
                          onOpenFile={handleOpenFile}
                          eventsOverride={block.events}
                          includeLegacyThinking={block.includeLegacyThinking}
                          streamingOverride={m.status === "streaming" && isTrailingBlock}
                          hasBodyAfter={block.hasTrailingContent}
                          showFooterMeta={block.isLastSteps}
                        />
                      );
                    }
                    if (block.kind === "steer") {
                      const steerLabel = block.senderName
                        ? `${block.senderName} 插话`
                        : "中途插话";
                      return (
                        <div key={block.id} className="msg-steer-break">
                          <span className="msg-steer-rule" aria-hidden="true" />
                          {block.refMessageId ? (
                            <button
                              type="button"
                              className="msg-steer-chip is-clickable"
                              title={block.preview || steerLabel}
                              onClick={() => handleJumpToMessage(block.refMessageId!)}
                            >
                              <CornerDownRight size={11.5} className="msg-steer-ico" />
                              <span className="msg-steer-label">{steerLabel}</span>
                              {block.preview && (
                                <span className="msg-steer-preview">「{block.preview}」</span>
                              )}
                            </button>
                          ) : (
                            <span className="msg-steer-chip" title={block.preview || steerLabel}>
                              <CornerDownRight size={11.5} className="msg-steer-ico" />
                              <span className="msg-steer-label">{steerLabel}</span>
                              {block.preview && (
                                <span className="msg-steer-preview">「{block.preview}」</span>
                              )}
                            </span>
                          )}
                          <span className="msg-steer-rule" aria-hidden="true" />
                        </div>
                      );
                    }
                    const showCaret = m.status === "streaming" && isTrailingBlock;
                    return (
                      <div
                        key={block.id}
                        className={`msg-body${showCaret ? " is-streaming" : ""}`}
                      >
                        <MarkdownContent
                          content={block.text}
                          topicId={topic.id}
                          agents={agents}
                          streaming={showCaret}
                          onOpenFile={handleOpenFile}
                          onFillComposer={handleFillComposer}
                          onSendPrompt={handleSendFromVisual}
                        />
                      </div>
                    );
                  })}

                  {isWaitingFirstToken && (
                    <div className="msg-wait-dots" role="status" aria-label="正在生成回复">
                      <i />
                      <i />
                      <i />
                    </div>
                  )}

                  {agentWorkRefs.length > 0 && (
                    <div className="msg-work-list">
                      {agentWorkRefs.map((wr) => (
                        <MessageWorkCard
                          key={wr.workId}
                          workRef={wr}
                          work={worksById.get(wr.workId)}
                          topicId={topic.id}
                          agents={agents}
                          onOpenWork={onOpenWork}
                        />
                      ))}
                    </div>
                  )}

                  {m.decision && (
                    <div className={`decision-box${m.decision.resolved ? " is-done" : ""}`}>
                      <div className="decision-q">
                        {m.decision.resolved
                          ? `已拍板：${m.decision.resolved}`
                          : m.decision.question}
                      </div>
                      {!m.decision.resolved && (
                        <div className="decision-opts">
                          {m.decision.options.map((opt, idx) => (
                            <button
                              key={opt}
                              type="button"
                              className={`btn${idx === 0 ? " primary" : ""}`}
                              onClick={() => void onResolveDecision(m.id, opt)}
                            >
                              {opt}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {m.pingReason && (
                    <div className="ping-note">
                      <span>@了你：{m.pingReason}</span>
                    </div>
                  )}

                  {m.action && (m.action.action === "handoff" || m.action.action === "parallel") && m.action.targets && m.action.targets.length > 0 && (
                    <div className="handoff-note">
                      <ArrowRight size={12} />
                      <span>
                        已交给{" "}
                        {m.action.targets.map((id) => agentMap.get(id)?.displayName ?? id).join("、")}
                        {m.action.goal ? `：${m.action.goal}` : ""}
                      </span>
                    </div>
                  )}

                  {m.errorText && (
                    <div className="msg-error">
                      <span className="msg-error-text">{m.errorText}</span>
                      {onRequestHarnessLogin &&
                        ag &&
                        isAuthErrorText(m.errorText) && (
                          <button
                            type="button"
                            className="msg-error-login-btn"
                            onClick={() =>
                              onRequestHarnessLogin({
                                adapter: ag.adapter,
                                topicId: topic.id,
                                agentId: ag.id,
                                agentName: ag.displayName,
                                reason: `${ag.displayName} 未登录或登录已过期`,
                              })
                            }
                          >
                            <LogIn size={12} />
                            <span>去登录 {getHarnessInfo(ag.adapter).label}</span>
                          </button>
                        )}
                    </div>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      </div>

      {(showJumpToBottom || hasUnreadBelow) && (
        <button
          type="button"
          className={`jump-bottom-btn${hasUnreadBelow ? " has-new" : ""}`}
          title="回到底部"
          aria-label={hasUnreadBelow ? "有新消息，点击回到底部" : "回到底部"}
          onClick={handleJumpToBottom}
        >
          {hasUnreadBelow && <span className="jump-bottom-dot" aria-hidden="true" />}
          <ArrowDown size={14} strokeWidth={2} />
          {hasUnreadBelow && <span>新消息</span>}
        </button>
      )}
      </div>

      <div className={activeCenterTab ? "is-hidden-by-tab" : undefined}>
        <Composer
          ref={composerRef}
          variant="chat"
          topicId={topic.id}
          leadAgentId={topic.leadAgentId}
          routingRefreshKey={`${topic.leadAgentId}|${(topic.preferredAgentIds ?? []).join(",")}|${activeAgents.join(",")}|${(() => {
            for (let i = messages.length - 1; i >= 0; i--) {
              const m = messages[i];
              if (m.channel !== "dm") return `${m.id}:${m.status}:${messages.length}`;
            }
            return `0:${messages.length}`;
          })()}|${agents.map((a) => `${a.id}:${a.available ? 1 : 0}:${a.name}`).join(",")}`}
          hasProjects={topic.projects.length > 0}
          agents={agents}
          activeAgents={activeAgents}
          draft={draft}
          onDraftChange={onDraftChange}
          onSend={handleSendWithScroll}
          onCancel={onCancel}
          notice={dropNotice}
          onClearNotice={() => setDropNotice("")}
        />
      </div>

      {dragMode !== "none" && (
        <div className="drop-overlay">
          <div className="drop-overlay-card">
            <Upload size={22} />
            <span>
              {dragMode === "ref"
                ? "松手引用文件路径到输入框"
                : "松手添加图片或文件到消息"}
            </span>
          </div>
        </div>
      )}

      {lightboxImg && (
        <ImageLightbox
          src={lightboxImg.src}
          alt={lightboxImg.alt}
          onClose={() => setLightboxImg(null)}
        />
      )}
    </section>
  );
}
