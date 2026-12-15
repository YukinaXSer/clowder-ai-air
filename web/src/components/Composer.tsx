import {
  ArrowUp,
  FileCode2,
  FileText,
  Hash,
  Loader2,
  Maximize2,
  Paperclip,
  Pause,
  X,
} from "lucide-react";
import {
  forwardRef,
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import {
  api,
  type Agent,
  type Attachment,
  type RoutingDecision,
  type TopicFileSearchHit,
} from "../lib/api";
import { computeDraftRoutingPreview } from "../lib/routingPreview";
import {
  tokenizeComposerHighlights,
  type HighlightKind,
} from "../lib/composerHighlight";
import {
  applyCompletionReplacement,
  detectCompletionTrigger,
  filterAndRankMentions,
  type CompletionKind,
} from "../lib/composerCompletion";
import { isImeComposing } from "../lib/ime";
import { findCatCafePreset, getStyleCopy, useUIStyle } from "../lib/uiStyle";
import { AgentAvatar, formatHarnessModel } from "./AgentAvatar";
import { ImageLightbox } from "./markdown/FilePreviewModal";
import { MemberMentionPicker } from "./MemberMentionPicker";
import "./Composer.css";

export const CLOWDER_FILE_REF_MIME = "application/x-clowder-file-ref";

const MAX_ATTACHMENTS_PER_MSG = 16;
const MAX_ATTACHMENT_BYTES = 32 * 1024 * 1024;
const LONG_PASTE_LINE_THRESHOLD = 150;
const LONG_PASTE_CHAR_THRESHOLD = 8000;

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

export interface ComposerHandle {
  addFiles: (files: File[]) => void;
  focus: () => void;
}

export function extractDroppedFiles(dt: DataTransfer): { files: File[]; skippedDirs: number } {
  const files: File[] = [];
  let skippedDirs = 0;

  if (dt.items && dt.items.length > 0) {
    for (let i = 0; i < dt.items.length; i++) {
      const item = dt.items[i];
      if (item.kind !== "file") continue;
      const entry = (item as DataTransferItem & { webkitGetAsEntry?: () => { isDirectory?: boolean } | null }).webkitGetAsEntry?.();
      if (entry?.isDirectory) {
        skippedDirs++;
        continue;
      }
      const f = item.getAsFile();
      if (f) files.push(f);
    }
    return { files, skippedDirs };
  }

  for (let i = 0; i < dt.files.length; i++) {
    const f = dt.files[i];
    if (f) files.push(f);
  }
  return { files, skippedDirs };
}

function formatSizeShort(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

function makeLocalId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `att-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

function normalizePastedFile(file: File): File {
  const rawName = (file.name || "").trim();
  const isGenericImage =
    file.type.startsWith("image/") &&
    (!rawName || rawName === "image.png" || rawName === "image.jpg" || rawName === "image.jpeg" || rawName === "blob");
  if (!isGenericImage) return file;

  const now = new Date();
  const pad = (v: number) => String(v).padStart(2, "0");
  const stamp = `${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
  const ext =
    file.type === "image/jpeg"
      ? ".jpg"
      : file.type === "image/webp"
        ? ".webp"
        : file.type === "image/gif"
          ? ".gif"
          : ".png";
  return new File([file], `screenshot-${stamp}${ext}`, {
    type: file.type || "image/png",
    lastModified: file.lastModified || Date.now(),
  });
}

const MODE_TAGS = [
  { tag: "critique", label: "尖锐审校", sub: "直指漏洞与反例" },
  { tag: "ideate", label: "并行发散", sub: "多成员同时出思路" },
  { tag: "execute", label: "串行执行", sub: "按顺序逐步推进" },
];

const HIGHLIGHT_KIND_CLASS: Record<HighlightKind, string> = {
  plain: "",
  mention: "composer-hl-mention",
  group: "composer-hl-group",
  mode: "composer-hl-mode",
  file: "composer-hl-file",
};

interface ComposerProps {
  variant?: "chat" | "draft";
  topicId?: string;
  leadAgentId?: string;
  routingRefreshKey?: string;
  hasProjects?: boolean;
  agents: Agent[];
  activeAgents?: string[];
  draft: TopicDraft;
  onDraftChange: (updater: TopicDraft | ((prev: TopicDraft) => TopicDraft)) => void;
  onSend: (content: string, attachmentIds: string[]) => Promise<void>;
  onCancel?: () => Promise<void>;
  leftSlot?: ReactNode;
  autoFocus?: boolean;
  notice?: string;
  onClearNotice?: () => void;
}

export const Composer = forwardRef<ComposerHandle, ComposerProps>(function Composer(
  {
    variant = "chat",
    topicId,
    leadAgentId = "",
    routingRefreshKey = "",
    hasProjects = false,
    agents,
    activeAgents = [],
    draft,
    onDraftChange,
    onSend,
    onCancel,
    leftSlot,
    autoFocus = false,
    notice,
    onClearNotice,
  },
  ref,
) {
  const { uiStyle, presets } = useUIStyle();
  const styleCopy = getStyleCopy(uiStyle);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState("");
  const [activeIdx, setActiveIdx] = useState(0);
  const [selection, setSelection] = useState<{ start: number; end: number }>({ start: 0, end: 0 });
  const [isFocused, setIsFocused] = useState(false);
  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const [fileHits, setFileHits] = useState<TopicFileSearchHit[]>([]);
  const [lightboxImg, setLightboxImg] = useState<{ src: string; alt?: string } | null>(null);
  const [remoteRoutingPreview, setRemoteRoutingPreview] = useState<RoutingDecision | null>(null);

  const previewSeqRef = useRef(0);
  const lastPreviewTopicRef = useRef<string | undefined>(undefined);
  const lastPreviewRefreshKeyRef = useRef<string>("");

  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const backdropRef = useRef<HTMLDivElement>(null);
  const popoverRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const pasteCounterRef = useRef(0);
  const draftRef = useRef(draft);
  draftRef.current = draft;

  const composingRef = useRef(false);
  const justEndedCompositionRef = useRef(false);
  const justEndedTimerRef = useRef<number | null>(null);
  const pendingCaretRef = useRef<{ expectedText: string; caret: number } | null>(null);
  const pendingComposeCommitRef = useRef<{
    kind: CompletionKind;
    triggerStart: number;
    needsLeadingSpace: boolean;
    replacement: string;
    matchStrings: string[];
  } | null>(null);
  const pendingComposeTimerRef = useRef<number | null>(null);

  const availAgents = useMemo(() => agents.filter((a) => a.available), [agents]);

  useEffect(() => {
    if (variant !== "chat" || !topicId) {
      lastPreviewTopicRef.current = undefined;
      setRemoteRoutingPreview(null);
      return;
    }
    const topicChanged = lastPreviewTopicRef.current !== topicId;
    const keyChanged = lastPreviewRefreshKeyRef.current !== routingRefreshKey;
    lastPreviewTopicRef.current = topicId;
    lastPreviewRefreshKeyRef.current = routingRefreshKey;
    if (topicChanged) {
      setRemoteRoutingPreview(null);
    }

    const seq = ++previewSeqRef.current;
    const delayMs = topicChanged || keyChanged || draft.text.trim() === "" ? 0 : 80;
    const timer = window.setTimeout(() => {
      void api
        .previewRouting(topicId, draft.text)
        .then((res) => {
          if (previewSeqRef.current === seq) {
            setRemoteRoutingPreview(res);
          }
        })
        .catch(() => {
          // Keep last preview silently on transient error.
        });
    }, delayMs);

    return () => {
      window.clearTimeout(timer);
    };
  }, [variant, topicId, draft.text, routingRefreshKey]);

  const draftRoutingPreview = useMemo(
    () =>
      variant === "draft"
        ? computeDraftRoutingPreview(draft.text, availAgents, leadAgentId)
        : null,
    [variant, draft.text, availAgents, leadAgentId],
  );
  const effectiveRoutingPreview =
    variant === "draft" ? draftRoutingPreview : remoteRoutingPreview;

  useEffect(() => {
    const el = textareaRef.current;
    if (el && document.activeElement === el) {
      setIsFocused(true);
      setSelection({
        start: el.selectionStart ?? el.value.length,
        end: el.selectionEnd ?? el.value.length,
      });
    }
    return () => {
      if (justEndedTimerRef.current !== null) {
        window.clearTimeout(justEndedTimerRef.current);
      }
      if (pendingComposeTimerRef.current !== null) {
        window.clearTimeout(pendingComposeTimerRef.current);
      }
    };
  }, []);

  // Restore caret synchronously right after React commits a completion replacement.
  useLayoutEffect(() => {
    const pending = pendingCaretRef.current;
    if (!pending) return;
    pendingCaretRef.current = null;
    const el = textareaRef.current;
    if (!el || el.value !== pending.expectedText) return;
    const clamped = Math.max(0, Math.min(pending.caret, el.value.length));
    el.focus();
    el.setSelectionRange(clamped, clamped);
    setSelection({ start: clamped, end: clamped });
    setIsFocused(true);
  }, [draft.text]);

  const syncBackdropLayout = useCallback(() => {
    const el = textareaRef.current;
    const bd = backdropRef.current;
    if (!el || !bd) return;
    bd.style.width = `${el.clientWidth}px`;
    bd.style.height = `${el.clientHeight}px`;
    bd.scrollTop = el.scrollTop;
    bd.scrollLeft = el.scrollLeft;
  }, []);

  // Auto-resize textarea height to fit content smoothly and keep highlight backdrop aligned.
  useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    const maxH = variant === "draft" ? 240 : 200;
    const minH = variant === "draft" ? 68 : 42;
    const next = Math.max(minH, Math.min(el.scrollHeight, maxH));
    el.style.height = `${next}px`;
    syncBackdropLayout();
  }, [draft.text, variant, syncBackdropLayout]);

  useEffect(() => {
    const el = textareaRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => syncBackdropLayout());
    ro.observe(el);
    return () => ro.disconnect();
  }, [syncBackdropLayout]);

  useEffect(() => {
    setSendError("");
  }, [topicId]);

  const setText = useCallback(
    (nextText: string) => {
      setSendError("");
      onDraftChange((prev) => ({ ...prev, text: nextText }));
    },
    [onDraftChange],
  );

  const enqueueFiles = useCallback(
    (rawFiles: File[], pastedTextMap?: Map<File, string>) => {
      if (rawFiles.length === 0) return;
      setSendError("");
      onClearNotice?.();

      const existingCount = draftRef.current.attachments.length;
      const room = Math.max(0, MAX_ATTACHMENTS_PER_MSG - existingCount);
      if (room === 0) {
        setSendError(`单条消息最多附加 ${MAX_ATTACHMENTS_PER_MSG} 个文件`);
        return;
      }

      const accepted = rawFiles.slice(0, room);
      if (rawFiles.length > room) {
        setSendError(`已截取前 ${room} 个文件（单条消息上限 ${MAX_ATTACHMENTS_PER_MSG} 个）`);
      }

      for (const rawFile of accepted) {
        const pastedText = pastedTextMap?.get(rawFile);
        const file = pastedText ? rawFile : normalizePastedFile(rawFile);
        const localId = makeLocalId();
        const isImage = file.type.startsWith("image/");
        const isText = Boolean(pastedText) || file.type.startsWith("text/");
        const lines = pastedText ? pastedText.split(/\r?\n/).length : undefined;

        if (file.size > MAX_ATTACHMENT_BYTES) {
          onDraftChange((prev) => ({
            ...prev,
            attachments: [
              ...prev.attachments,
              {
                localId,
                name: file.name || "文件",
                size: file.size,
                mimeType: file.type || "application/octet-stream",
                isImage,
                isText,
                lines,
                status: "error",
                error: "超过 32 MB 限制",
                pastedText,
              },
            ],
          }));
          continue;
        }

        const localPreviewUrl = isImage ? URL.createObjectURL(file) : undefined;
        onDraftChange((prev) => ({
          ...prev,
          attachments: [
            ...prev.attachments,
            {
              localId,
              name: file.name || "文件",
              size: file.size,
              mimeType: file.type || "application/octet-stream",
              isImage,
              isText,
              lines,
              status: "uploading",
              previewUrl: localPreviewUrl,
              pastedText,
            },
          ],
        }));

        void api
          .uploadAttachment(file, topicId)
          .then((serverAtt) => {
            onDraftChange((prev) => ({
              ...prev,
              attachments: prev.attachments.map((item) => {
                if (item.localId !== localId) return item;
                if (localPreviewUrl) URL.revokeObjectURL(localPreviewUrl);
                return {
                  ...item,
                  name: serverAtt.name,
                  size: serverAtt.size,
                  mimeType: serverAtt.mimeType,
                  isImage: Boolean(serverAtt.isImage),
                  isText: Boolean(serverAtt.isText),
                  lines: serverAtt.lines || item.lines,
                  status: "ready",
                  previewUrl: serverAtt.isImage ? serverAtt.url : undefined,
                  server: serverAtt,
                };
              }),
            }));
          })
          .catch((e) => {
            const msg = e instanceof Error ? e.message : String(e);
            onDraftChange((prev) => ({
              ...prev,
              attachments: prev.attachments.map((item) =>
                item.localId === localId ? { ...item, status: "error", error: msg } : item,
              ),
            }));
          });
      }
    },
    [topicId, onDraftChange, onClearNotice],
  );

  useImperativeHandle(
    ref,
    () => ({
      addFiles: (files: File[]) => enqueueFiles(files),
      focus: () => textareaRef.current?.focus(),
    }),
    [enqueueFiles],
  );

  const removeAttachment = useCallback(
    (att: DraftAttachment) => {
      if (att.previewUrl?.startsWith("blob:")) {
        URL.revokeObjectURL(att.previewUrl);
      }
      onDraftChange((prev) => ({
        ...prev,
        attachments: prev.attachments.filter((x) => x.localId !== att.localId),
      }));
      if (att.server?.id) {
        void api.deleteAttachment(att.server.id, topicId).catch(() => {
          // ignore cleanup failure
        });
      }
    },
    [onDraftChange, topicId],
  );

  const expandPastedAttachment = useCallback(
    (att: DraftAttachment) => {
      if (!att.pastedText) return;
      const textToInsert = att.pastedText;
      onDraftChange((prev) => {
        const sep = prev.text && !prev.text.endsWith("\n") ? "\n" : "";
        return {
          text: `${prev.text}${sep}${textToInsert}`,
          attachments: prev.attachments.filter((x) => x.localId !== att.localId),
        };
      });
      if (att.server?.id) {
        void api.deleteAttachment(att.server.id, topicId).catch(() => {
          // ignore
        });
      }
      textareaRef.current?.focus();
    },
    [onDraftChange, topicId],
  );

  const handlePaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const dt = e.clipboardData;
    if (!dt) return;

    const files: File[] = [];
    if (dt.files && dt.files.length > 0) {
      for (let i = 0; i < dt.files.length; i++) {
        const f = dt.files[i];
        if (f) files.push(f);
      }
    } else if (dt.items && dt.items.length > 0) {
      for (let i = 0; i < dt.items.length; i++) {
        if (dt.items[i].kind === "file") {
          const f = dt.items[i].getAsFile();
          if (f) files.push(f);
        }
      }
    }

    if (files.length > 0) {
      e.preventDefault();
      enqueueFiles(files);
      return;
    }

    const plain = dt.getData("text/plain");
    if (plain) {
      const lineCount = plain.split(/\r?\n/).length;
      if (lineCount >= LONG_PASTE_LINE_THRESHOLD || plain.length >= LONG_PASTE_CHAR_THRESHOLD) {
        e.preventDefault();
        pasteCounterRef.current += 1;
        const f = new File([plain], `pasted-${pasteCounterRef.current}.txt`, {
          type: "text/plain",
        });
        const map = new Map<File, string>([[f, plain]]);
        enqueueFiles([f], map);
      }
    }
  };

  // --- Unified caret-aware @ / # completion ---
  const syncSelectionFromEl = useCallback((el: HTMLTextAreaElement | null) => {
    if (!el) return;
    const start = el.selectionStart ?? el.value.length;
    const end = el.selectionEnd ?? start;
    setSelection((prev) => (prev.start === start && prev.end === end ? prev : { start, end }));
  }, []);

  const activeTrigger = useMemo(() => {
    if (!isFocused) return null;
    return detectCompletionTrigger(draft.text, selection.start, selection.end);
  }, [isFocused, draft.text, selection.start, selection.end]);

  const triggerKey = activeTrigger ? `${activeTrigger.kind}:${activeTrigger.start}` : null;
  const effectiveTrigger =
    activeTrigger && triggerKey !== dismissedKey ? activeTrigger : null;

  useEffect(() => {
    if (triggerKey === null || (dismissedKey !== null && dismissedKey !== triggerKey)) {
      setDismissedKey(null);
    }
  }, [triggerKey, dismissedKey]);

  const mentionQuery = effectiveTrigger?.kind === "mention" ? effectiveTrigger.query : null;
  const hashQuery = effectiveTrigger?.kind === "hash" ? effectiveTrigger.query : null;

  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null) return [];
    const specials =
      variant === "chat"
        ? [
            { id: "__all__", handle: "all", label: "全体可用成员", sub: "并行响应", agent: undefined as Agent | undefined },
            { id: "__topic__", handle: "topic", label: "本话题参与者", sub: "帖内协作", agent: undefined as Agent | undefined },
          ]
        : [
            { id: "__all__", handle: "all", label: "全体可用成员", sub: "并行响应", agent: undefined as Agent | undefined },
          ];
    const items = [
      ...availAgents.map((a) => {
        const extraAliases: string[] = [];
        if (!a.customName) {
          const preset = findCatCafePreset(presets, a.adapter);
          if (preset) {
            extraAliases.push(preset.nickname, preset.minimalName, preset.adapter);
          }
        }
        return {
          id: a.id,
          handle: a.name,
          label: a.displayName,
          aliases: [...(a.aliases ?? []), ...extraAliases],
          sub: formatHarnessModel(a.adapter, a.model),
          agent: a as Agent | undefined,
        };
      }),
      ...specials.map((s) => ({ ...s, aliases: [] as string[] })),
    ];
    return filterAndRankMentions(items, mentionQuery);
  }, [mentionQuery, availAgents, variant, presets]);

  useEffect(() => {
    if (hashQuery === null || !topicId || !hasProjects) {
      setFileHits([]);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      void api
        .searchTopicFiles(topicId, hashQuery, 14)
        .then((hits) => {
          if (!cancelled) setFileHits(hits);
        })
        .catch(() => {
          if (!cancelled) setFileHits([]);
        });
    }, 110);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [hashQuery, topicId, hasProjects]);

  type HashCandidate =
    | { kind: "file"; id: string; hit: TopicFileSearchHit }
    | { kind: "tag"; id: string; tag: string; label: string; sub: string };

  const hashCandidates = useMemo<HashCandidate[]>(() => {
    if (hashQuery === null) return [];
    const qLower = hashQuery.toLowerCase();
    const out: HashCandidate[] = fileHits.map((hit) => ({
      kind: "file",
      id: `f:${hit.path}`,
      hit,
    }));
    for (const t of MODE_TAGS) {
      if (!qLower || t.tag.includes(qLower) || t.label.includes(qLower)) {
        out.push({ kind: "tag", id: `t:${t.tag}`, ...t });
      }
    }
    return out;
  }, [hashQuery, fileHits]);

  const activeKind: CompletionKind | null =
    mentionCandidates.length > 0
      ? "mention"
      : hashCandidates.length > 0
        ? "hash"
        : null;
  const activeCount =
    activeKind === "mention"
      ? mentionCandidates.length
      : activeKind === "hash"
        ? hashCandidates.length
        : 0;
  const safeActiveIdx = activeCount > 0 ? Math.min(activeIdx, activeCount - 1) : 0;
  const showUnmatchedMentionHint =
    effectiveTrigger?.kind === "mention" &&
    mentionQuery !== null &&
    mentionQuery.trim().length > 0 &&
    mentionCandidates.length === 0;

  const highlightSegments = useMemo(
    () => tokenizeComposerHighlights(draft.text, availAgents, presets),
    [draft.text, availAgents, presets],
  );

  useEffect(() => {
    setActiveIdx(0);
  }, [effectiveTrigger?.kind, effectiveTrigger?.start, effectiveTrigger?.query]);

  useEffect(() => {
    const pop = popoverRef.current;
    if (!pop || !activeKind) return;
    const selected = pop.querySelector<HTMLElement>(".mention-item.is-selected");
    selected?.scrollIntoView({ block: "nearest" });
  }, [safeActiveIdx, activeKind]);

  const applyReplacementToText = useCallback(
    (
      liveText: string,
      liveStart: number,
      liveEnd: number,
      opts: {
        kind: CompletionKind;
        triggerStart: number;
        needsLeadingSpace: boolean;
        replacement: string;
        matchStrings: string[];
      },
    ) => {
      let trig = detectCompletionTrigger(liveText, liveStart, liveEnd);
      if (!trig || trig.kind !== opts.kind) {
        const triggerChar = opts.kind === "mention" ? "@" : "#";
        if (
          opts.triggerStart >= 0 &&
          opts.triggerStart < liveText.length &&
          liveText[opts.triggerStart] === triggerChar &&
          liveStart >= opts.triggerStart + 1
        ) {
          trig = {
            kind: opts.kind,
            start: opts.triggerStart,
            end: liveStart,
            query: liveText.slice(opts.triggerStart + 1, liveStart),
            tail: "",
            needsLeadingSpace: opts.needsLeadingSpace,
          };
        }
      }
      if (!trig) return;

      const { text: nextText, caret: nextCaret } = applyCompletionReplacement(
        liveText,
        trig,
        opts.replacement,
        opts.matchStrings,
      );
      pendingCaretRef.current = { expectedText: nextText, caret: nextCaret };
      setSendError("");
      onDraftChange((prev) => ({ ...prev, text: nextText }));
    },
    [onDraftChange],
  );

  const commitCompletion = useCallback(
    (kind: CompletionKind, replacement: string, matchStrings: string[]) => {
      if (!effectiveTrigger || effectiveTrigger.kind !== kind) return;
      const opts = {
        kind,
        triggerStart: effectiveTrigger.start,
        needsLeadingSpace: effectiveTrigger.needsLeadingSpace,
        replacement,
        matchStrings,
      };
      const el = textareaRef.current;

      // If the user clicked a suggestion while an IME composition is still active
      // (e.g. typing `@cla` in Chinese IME), force-end composition via blur() first
      // so the IME cannot flush residual `cla` after we replace the text.
      if (composingRef.current && el) {
        pendingComposeCommitRef.current = opts;
        el.blur();
        if (pendingComposeTimerRef.current !== null) {
          window.clearTimeout(pendingComposeTimerRef.current);
        }
        pendingComposeTimerRef.current = window.setTimeout(() => {
          pendingComposeTimerRef.current = null;
          const pending = pendingComposeCommitRef.current;
          if (!pending) return;
          pendingComposeCommitRef.current = null;
          composingRef.current = false;
          const target = textareaRef.current;
          if (!target) return;
          const liveStart = target.selectionStart ?? target.value.length;
          const liveEnd = target.selectionEnd ?? liveStart;
          applyReplacementToText(target.value, liveStart, liveEnd, pending);
        }, 0);
        return;
      }

      const liveText = el ? el.value : draftRef.current.text;
      const liveStart = el ? (el.selectionStart ?? liveText.length) : selection.start;
      const liveEnd = el ? (el.selectionEnd ?? liveStart) : selection.end;
      applyReplacementToText(liveText, liveStart, liveEnd, opts);
    },
    [effectiveTrigger, selection.start, selection.end, applyReplacementToText],
  );

  const applyMentionCandidate = useCallback(
    (item: (typeof mentionCandidates)[number]) => {
      commitCompletion("mention", `@${item.handle}`, [item.handle, item.label, ...item.aliases]);
    },
    [commitCompletion],
  );

  const applyHashCandidate = useCallback(
    (cand: HashCandidate) => {
      if (cand.kind === "file") {
        const parts = cand.hit.relPath.split("/");
        const fileName = parts[parts.length - 1] ?? cand.hit.relPath;
        commitCompletion(
          "hash",
          `\`${cand.hit.projectName}/${cand.hit.relPath}\``,
          [cand.hit.relPath, fileName, `${cand.hit.projectName}/${cand.hit.relPath}`],
        );
      } else {
        commitCompletion("hash", `#${cand.tag}`, [cand.tag, cand.label]);
      }
    },
    [commitCompletion],
  );

  // --- Submit ---
  const readyAttachments = useMemo(
    () => draft.attachments.filter((a) => a.status === "ready" && a.server?.id),
    [draft.attachments],
  );
  const hasUploading = draft.attachments.some((a) => a.status === "uploading");
  const hasErrorAttachment = draft.attachments.some((a) => a.status === "error");
  const canSend =
    !sending &&
    !hasUploading &&
    !hasErrorAttachment &&
    (draft.text.trim().length > 0 || readyAttachments.length > 0);

  const handleSubmit = async () => {
    if (!canSend) return;
    const trimmed = draft.text.trim();
    const attIds = readyAttachments.map((a) => a.server!.id);
    setSending(true);
    setSendError("");
    try {
      await onSend(trimmed, attIds);
      // Clear draft only after server confirms success so failed sends never lose content.
      onDraftChange({ text: "", attachments: [] });
    } catch (e) {
      setSendError(e instanceof Error ? e.message : String(e));
    } finally {
      setSending(false);
    }
  };

  const sendLabel =
    variant === "draft"
      ? sending
        ? "创建中…"
        : "发送"
      : activeAgents.length > 0
        ? "实时插话"
        : "发送";

  const placeholder =
    variant === "draft"
      ? styleCopy.composerDraftPlaceholder
      : activeAgents.length > 0
        ? styleCopy.composerWorkingPlaceholder
        : hasProjects
          ? styleCopy.composerProjectPlaceholder
          : styleCopy.composerDefaultPlaceholder;

  const showPopoverUp = variant === "chat";
  const popClass = showPopoverUp ? "mention-pop" : "mention-pop is-down";
  const hasExplicitMentionToken = highlightSegments.some(
    (seg) => seg.kind === "mention" || seg.kind === "group",
  );
  const isSteerable =
    variant === "chat" &&
    (Boolean(effectiveRoutingPreview?.steeredAgentIds?.length) ||
      (activeAgents.length > 0 && !hasExplicitMentionToken && !effectiveRoutingPreview?.explicit));
  const isMultiTarget = Boolean(
    effectiveRoutingPreview?.explicit &&
      (effectiveRoutingPreview?.targetAgentIds?.length ?? 0) >= 2,
  );
  const boxClassName = [
    variant === "draft" ? "draft-composer" : "composer-box",
    isSteerable ? "is-steerable" : "",
    !isSteerable && isMultiTarget ? "is-multi-target" : "",
  ]
    .filter(Boolean)
    .join(" ");

  const inner = (
    <div className={boxClassName}>
      {showUnmatchedMentionHint && (
        <div ref={popoverRef} className={`${popClass} is-empty-hint`} role="status">
          未匹配到可用成员，将作为普通文本发送
        </div>
      )}

      {activeKind === "mention" && (
        <div ref={popoverRef} className={popClass}>
          {mentionCandidates.map((item, idx) => (
            <button
              key={item.id}
              type="button"
              className={`mention-item${idx === safeActiveIdx ? " is-selected" : ""}`}
              onMouseEnter={() => setActiveIdx(idx)}
              onMouseDown={(e) => {
                e.preventDefault();
                applyMentionCandidate(item);
              }}
            >
              <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                {item.agent ? (
                  <AgentAvatar agent={item.agent} size={22} showHarnessCorner />
                ) : (
                  <span className="dot" style={{ background: "var(--blue)" }} />
                )}
                <strong>@{item.handle}</strong>
                {item.label !== item.handle && (
                  <span style={{ color: "var(--ink-2)" }}>{item.label}</span>
                )}
              </span>
              <span
                style={{
                  fontSize: 11.5,
                  color: "var(--ink-3)",
                  whiteSpace: "nowrap",
                }}
              >
                {item.sub}
              </span>
            </button>
          ))}
        </div>
      )}

      {activeKind === "hash" && (
        <div ref={popoverRef} className={`${popClass} is-wide`}>
          {hashCandidates.map((cand, idx) => {
            if (cand.kind === "file") {
              const parts = cand.hit.relPath.split("/");
              const fileName = parts[parts.length - 1] ?? cand.hit.relPath;
              const dirPart = parts.length > 1 ? parts.slice(0, -1).join("/") : cand.hit.projectName;
              return (
                <button
                  key={cand.id}
                  type="button"
                  className={`mention-item${idx === safeActiveIdx ? " is-selected" : ""}`}
                  onMouseEnter={() => setActiveIdx(idx)}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    applyHashCandidate(cand);
                  }}
                >
                  <span className="hash-file-left">
                    <FileCode2 size={13} style={{ color: "var(--ink-3)", flexShrink: 0 }} />
                    <span className="hash-file-name">{fileName}</span>
                    <span className="hash-file-dir">{dirPart}</span>
                  </span>
                  <span className="hash-file-proj">{cand.hit.projectName}</span>
                </button>
              );
            }
            return (
              <button
                key={cand.id}
                type="button"
                className={`mention-item${idx === safeActiveIdx ? " is-selected" : ""}`}
                onMouseEnter={() => setActiveIdx(idx)}
                onMouseDown={(e) => {
                  e.preventDefault();
                  applyHashCandidate(cand);
                }}
              >
                <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                  <Hash size={13} style={{ color: "var(--blue)", flexShrink: 0 }} />
                  <strong>#{cand.tag}</strong>
                  <span style={{ color: "var(--ink-2)" }}>{cand.label}</span>
                </span>
                <span style={{ fontSize: 11, color: "var(--ink-3)", whiteSpace: "nowrap" }}>
                  {cand.sub}
                </span>
              </button>
            );
          })}
        </div>
      )}

      {draft.attachments.length > 0 && (
        <div className="composer-attachments">
          {draft.attachments.map((att) =>
            att.isImage ? (
              <div
                key={att.localId}
                className={`att-thumb${att.status === "error" ? " is-error" : ""}`}
                title={att.error ? `${att.name}：${att.error}` : `${att.name} (${formatSizeShort(att.size)})`}
              >
                {att.previewUrl ? (
                  <button
                    type="button"
                    className="att-thumb-btn"
                    onClick={() =>
                      setLightboxImg({ src: att.previewUrl!, alt: att.name })
                    }
                  >
                    <img src={att.previewUrl} alt={att.name} />
                  </button>
                ) : (
                  <div className="att-thumb-fallback">IMG</div>
                )}
                {att.status === "uploading" && (
                  <span className="att-thumb-busy">
                    <Loader2 size={14} className="spin" />
                  </span>
                )}
                <button
                  type="button"
                  className="att-remove-btn"
                  title="移除图片"
                  onClick={() => removeAttachment(att)}
                >
                  <X size={11} />
                </button>
              </div>
            ) : (
              <div
                key={att.localId}
                className={`att-chip${att.status === "error" ? " is-error" : ""}`}
                title={att.error ? `${att.name}：${att.error}` : `${att.name} (${formatSizeShort(att.size)})`}
              >
                {att.status === "uploading" ? (
                  <Loader2 size={13} className="spin att-chip-ico" />
                ) : (
                  <FileText size={13} className="att-chip-ico" />
                )}
                <span className="att-chip-name">{att.name}</span>
                <span className="att-chip-meta">
                  {att.error
                    ? att.error
                    : att.lines && att.lines > 0
                      ? `${att.lines} 行`
                      : formatSizeShort(att.size)}
                </span>
                {att.pastedText && (
                  <button
                    type="button"
                    className="att-chip-act"
                    title="展开为正文"
                    onClick={() => expandPastedAttachment(att)}
                  >
                    <Maximize2 size={11} />
                  </button>
                )}
                <button
                  type="button"
                  className="att-chip-act"
                  title="移除附件"
                  onClick={() => removeAttachment(att)}
                >
                  <X size={11} />
                </button>
              </div>
            ),
          )}
        </div>
      )}

      <div className="composer-editor-wrap">
        <div
          ref={backdropRef}
          aria-hidden="true"
          className={`composer-highlight-backdrop${variant === "draft" ? " is-draft" : ""}`}
        >
          {highlightSegments.map((seg, idx) =>
            seg.kind === "plain" ? (
              <span key={idx}>{seg.text}</span>
            ) : (
              <mark
                key={idx}
                className={`composer-hl ${HIGHLIGHT_KIND_CLASS[seg.kind]}`}
                style={
                  seg.color
                    ? ({ "--hl-color": seg.color } as CSSProperties)
                    : undefined
                }
              >
                {seg.text}
              </mark>
            ),
          )}
          <span className="composer-hl-tail">{"\u200b"}</span>
        </div>

        <textarea
          ref={textareaRef}
          autoFocus={autoFocus}
          className={variant === "draft" ? "draft-textarea" : "composer-textarea"}
          value={draft.text}
          rows={variant === "draft" ? 3 : 2}
          placeholder={placeholder}
          onScroll={syncBackdropLayout}
        onFocus={(e) => {
          setIsFocused(true);
          syncSelectionFromEl(e.currentTarget);
        }}
        onBlur={() => {
          setIsFocused(false);
        }}
        onCompositionStart={() => {
          setIsFocused(true);
          composingRef.current = true;
          justEndedCompositionRef.current = false;
        }}
        onCompositionEnd={(e) => {
          setIsFocused(true);
          composingRef.current = false;
          justEndedCompositionRef.current = true;
          if (justEndedTimerRef.current !== null) {
            window.clearTimeout(justEndedTimerRef.current);
          }
          justEndedTimerRef.current = window.setTimeout(() => {
            justEndedTimerRef.current = null;
            justEndedCompositionRef.current = false;
          }, 0);
          syncSelectionFromEl(e.currentTarget);
        }}
        onChange={(e) => {
          setIsFocused(true);
          setText(e.target.value);
          syncSelectionFromEl(e.currentTarget);
        }}
        onSelect={(e) => syncSelectionFromEl(e.currentTarget)}
        onClick={(e) => {
          setIsFocused(true);
          syncSelectionFromEl(e.currentTarget);
        }}
        onKeyUp={(e) => {
          setIsFocused(true);
          syncSelectionFromEl(e.currentTarget);
        }}
        onPaste={handlePaste}
        onKeyDown={(e) => {
          if (isImeComposing(e, composingRef.current, justEndedCompositionRef.current)) {
            return;
          }
          if (activeKind && activeCount > 0) {
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setActiveIdx((i) => (i + 1) % activeCount);
              return;
            }
            if (e.key === "ArrowUp") {
              e.preventDefault();
              setActiveIdx((i) => (i - 1 + activeCount) % activeCount);
              return;
            }
            if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
              e.preventDefault();
              if (activeKind === "mention") {
                const picked = mentionCandidates[safeActiveIdx];
                if (picked) applyMentionCandidate(picked);
              } else {
                const picked = hashCandidates[safeActiveIdx];
                if (picked) applyHashCandidate(picked);
              }
              return;
            }
            if (e.key === "Escape") {
              e.preventDefault();
              if (triggerKey) setDismissedKey(triggerKey);
              return;
            }
          } else if (showUnmatchedMentionHint && e.key === "Escape") {
            e.preventDefault();
            if (triggerKey) setDismissedKey(triggerKey);
            return;
          }
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            void handleSubmit();
          }
        }}
      />
      </div>

      <input
        ref={fileInputRef}
        type="file"
        multiple
        style={{ display: "none" }}
        onChange={(e) => {
          const picked = e.target.files ? Array.from(e.target.files) : [];
          if (picked.length > 0) enqueueFiles(picked);
          e.target.value = "";
        }}
      />

      <div className={variant === "draft" ? "draft-composer-foot" : "composer-bar"}>
        <div className="composer-left-tools">
          {leftSlot}
          <MemberMentionPicker
            agents={availAgents}
            draft={draft.text}
            onDraftChange={setText}
            onFocusInput={() => textareaRef.current?.focus()}
            placement={variant === "draft" ? "down" : "up"}
            routingPreview={effectiveRoutingPreview}
          />
          <button
            type="button"
            className="composer-tool-btn"
            title="添加文件或图片（也支持直接粘贴或拖拽）"
            aria-label="添加文件或图片"
            onClick={() => fileInputRef.current?.click()}
          >
            <Paperclip size={14} />
          </button>
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
          {variant === "chat" && activeAgents.length > 0 && onCancel && (
            <button
              type="button"
              className="btn danger btn-icon"
              onClick={() => void onCancel()}
              title={`停止 (${activeAgents.length})`}
              aria-label={`停止 (${activeAgents.length})`}
            >
              <Pause size={14} fill="currentColor" strokeWidth={0} />
            </button>
          )}
          <button
            type="button"
            className="btn primary btn-icon"
            disabled={!canSend}
            onClick={() => void handleSubmit()}
            title={hasUploading ? "附件上传中…" : sendLabel}
            aria-label={hasUploading ? "附件上传中…" : sendLabel}
          >
            {sending || hasUploading ? (
              <Loader2 size={14} className="spin" />
            ) : (
              <ArrowUp size={15} strokeWidth={2.2} />
            )}
          </button>
        </div>
      </div>

      {(sendError || notice) && (
        <div className="composer-feedback">
          <span>{sendError || notice}</span>
          <button
            type="button"
            className="composer-feedback-close"
            onClick={() => {
              setSendError("");
              onClearNotice?.();
            }}
          >
            <X size={12} />
          </button>
        </div>
      )}

      {lightboxImg && (
        <ImageLightbox
          src={lightboxImg.src}
          alt={lightboxImg.alt}
          onClose={() => setLightboxImg(null)}
        />
      )}
    </div>
  );

  if (variant === "draft") {
    return inner;
  }
  return <div className="composer-wrap">{inner}</div>;
});
