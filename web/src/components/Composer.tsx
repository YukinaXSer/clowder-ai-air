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
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { api, type Agent, type Attachment, type TopicFileSearchHit } from "../lib/api";
import { AgentAvatar, formatHarnessModel } from "./AgentAvatar";
import { ImageLightbox } from "./markdown/FilePreviewModal";
import { MemberMentionPicker } from "./MemberMentionPicker";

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

interface ComposerProps {
  variant?: "chat" | "draft";
  topicId?: string;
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
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState("");
  const [mentionIdx, setMentionIdx] = useState(0);
  const [hashIdx, setHashIdx] = useState(0);
  const [fileHits, setFileHits] = useState<TopicFileSearchHit[]>([]);
  const [lightboxImg, setLightboxImg] = useState<{ src: string; alt?: string } | null>(null);

  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const pasteCounterRef = useRef(0);
  const draftRef = useRef(draft);
  draftRef.current = draft;

  const availAgents = useMemo(() => agents.filter((a) => a.available), [agents]);

  // Auto-resize textarea height to fit content smoothly.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    const maxH = variant === "draft" ? 240 : 200;
    const minH = variant === "draft" ? 68 : 42;
    const next = Math.max(minH, Math.min(el.scrollHeight, maxH));
    el.style.height = `${next}px`;
  }, [draft.text, variant]);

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

  // --- @ Member completion ---
  const mentionQuery = useMemo(() => {
    const m = draft.text.match(/(?:^|\s)@([^\s@]*)$/);
    return m ? m[1].toLowerCase() : null;
  }, [draft.text]);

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
      ...availAgents.map((a) => ({
        id: a.id,
        handle: a.name,
        label: a.displayName,
        aliases: a.aliases ?? [],
        sub: formatHarnessModel(a.adapter, a.model),
        agent: a as Agent | undefined,
      })),
      ...specials.map((s) => ({ ...s, aliases: [] as string[] })),
    ];
    if (!mentionQuery) return items;
    return items.filter(
      (i) =>
        i.handle.toLowerCase().includes(mentionQuery) ||
        i.label.toLowerCase().includes(mentionQuery) ||
        i.aliases.some((al) => al.toLowerCase().includes(mentionQuery)),
    );
  }, [mentionQuery, availAgents, variant]);

  useEffect(() => {
    setMentionIdx(0);
  }, [mentionQuery]);

  const applyMention = (handle: string) => {
    onDraftChange((prev) => ({
      ...prev,
      text: prev.text.replace(/(^|\s)@[^\s@]*$/, `$1@${handle} `),
    }));
    textareaRef.current?.focus();
  };

  // --- # File path & mode tag completion ---
  const hashQuery = useMemo(() => {
    if (mentionQuery !== null) return null;
    const m = draft.text.match(/(?:^|\s)#([^\s#]*)$/);
    return m ? m[1] : null;
  }, [draft.text, mentionQuery]);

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

  useEffect(() => {
    setHashIdx(0);
  }, [hashQuery, fileHits.length]);

  const applyHashCandidate = (cand: HashCandidate) => {
    const replacement =
      cand.kind === "file"
        ? `\`${cand.hit.projectName}/${cand.hit.relPath}\` `
        : `#${cand.tag} `;
    onDraftChange((prev) => ({
      ...prev,
      text: prev.text.replace(/(^|\s)#[^\s#]*$/, `$1${replacement}`),
    }));
    textareaRef.current?.focus();
  };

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
      ? "直接描述任务，或粘贴截图/文件、用 @ 呼叫成员，发送即创建话题…"
      : activeAgents.length > 0
        ? "成员干活中，直接输入或粘贴截图即可实时插话纠偏（@某人 指定对象）…"
        : hasProjects
          ? "直接说话、粘贴截图/文件，@ 呼叫成员，# 引用仓库文件…"
          : "直接说话、粘贴截图/文件，或用 @ 呼叫成员（Enter 发送，Shift+Enter 换行）…";

  const showPopoverUp = variant === "chat";
  const popClass = showPopoverUp ? "mention-pop" : "mention-pop is-down";

  const inner = (
    <div className={variant === "draft" ? "draft-composer" : "composer-box"}>
      {mentionCandidates.length > 0 && (
        <div className={popClass}>
          {mentionCandidates.map((item, idx) => (
            <button
              key={item.id}
              type="button"
              className={`mention-item${idx === mentionIdx ? " is-selected" : ""}`}
              onMouseDown={(e) => {
                e.preventDefault();
                applyMention(item.handle);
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
                  fontSize: 11,
                  color: "var(--ink-3)",
                  fontFamily: item.agent ? "var(--font-code)" : undefined,
                  whiteSpace: "nowrap",
                }}
              >
                {item.sub}
              </span>
            </button>
          ))}
        </div>
      )}

      {mentionCandidates.length === 0 && hashCandidates.length > 0 && (
        <div className={`${popClass} is-wide`}>
          {hashCandidates.map((cand, idx) => {
            if (cand.kind === "file") {
              const parts = cand.hit.relPath.split("/");
              const fileName = parts[parts.length - 1] ?? cand.hit.relPath;
              const dirPart = parts.length > 1 ? parts.slice(0, -1).join("/") : cand.hit.projectName;
              return (
                <button
                  key={cand.id}
                  type="button"
                  className={`mention-item${idx === hashIdx ? " is-selected" : ""}`}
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
                className={`mention-item${idx === hashIdx ? " is-selected" : ""}`}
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

      <textarea
        ref={textareaRef}
        autoFocus={autoFocus}
        className={variant === "draft" ? "draft-textarea" : "composer-textarea"}
        value={draft.text}
        rows={variant === "draft" ? 3 : 2}
        placeholder={placeholder}
        onChange={(e) => setText(e.target.value)}
        onPaste={handlePaste}
        onKeyDown={(e) => {
          if (mentionCandidates.length > 0) {
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setMentionIdx((i) => (i + 1) % mentionCandidates.length);
              return;
            }
            if (e.key === "ArrowUp") {
              e.preventDefault();
              setMentionIdx((i) => (i - 1 + mentionCandidates.length) % mentionCandidates.length);
              return;
            }
            if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
              e.preventDefault();
              applyMention(mentionCandidates[mentionIdx].handle);
              return;
            }
            if (e.key === "Escape") {
              e.preventDefault();
              onDraftChange((prev) => ({
                ...prev,
                text: prev.text.replace(/(^|\s)@[^\s@]*$/, "$1"),
              }));
              return;
            }
          } else if (hashCandidates.length > 0) {
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setHashIdx((i) => (i + 1) % hashCandidates.length);
              return;
            }
            if (e.key === "ArrowUp") {
              e.preventDefault();
              setHashIdx((i) => (i - 1 + hashCandidates.length) % hashCandidates.length);
              return;
            }
            if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
              e.preventDefault();
              applyHashCandidate(hashCandidates[hashIdx]);
              return;
            }
            if (e.key === "Escape") {
              e.preventDefault();
              setFileHits([]);
              return;
            }
          }
          if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
            e.preventDefault();
            void handleSubmit();
          }
        }}
      />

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
