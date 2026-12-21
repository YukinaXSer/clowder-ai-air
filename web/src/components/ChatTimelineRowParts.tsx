import {
  Check,
  Copy,
  CornerDownRight,
  CornerUpLeft,
  Download,
  FileText,
  GitBranch,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  api,
  STATUS_META,
  type Agent,
  type Attachment,
  type Message,
  type Topic,
  type Work,
} from "../lib/api";
import { formatLocaleTag, tr, useI18n } from "../lib/i18n";
import {
  copyImageUrlToClipboard,
  getAttachmentCopyText,
  getUserPrimaryCopyMode,
  rememberCopiedUserMessage,
  writeTextToClipboard,
} from "../lib/messageCopy";
import { openWebLink } from "../lib/openRouter";
import { useFileActions } from "../ui/FileContextMenu";
import { MarkdownContent } from "./markdown/MarkdownContent";
import type { OpenWork } from "../ui/MessageWorkCard";
import { WorkingIndicator } from "../ui/WorkingIndicator";

export function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString(formatLocaleTag(), { hour: "2-digit", minute: "2-digit" });
}

export function summarizeDMPreview(text: string): string {
  const first = text.replace(/\s+/g, " ").trim();
  if (first.length <= 36) return first;
  return `${first.slice(0, 36)}…`;
}

export function summarizeReplySnippet(m: Message): string {
  const compact = m.content.replace(/\s+/g, " ").trim();
  if (compact) {
    if (compact.length <= 44) return compact;
    return `${compact.slice(0, 44)}…`;
  }
  const atts = m.attachments ?? [];
  if (atts.length > 0) {
    const names = atts.map((a) => a.name).join(tr("、", ", "));
    const label = tr(`[附件: ${names}]`, `[Attachments: ${names}]`);
    return label.length <= 44 ? label : `${label.slice(0, 44)}…`;
  }
  return "";
}

export function formatAttSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

export function resolveReplyRefInfo(
  m: Message,
  triggerMsg: Message | undefined,
  directlyFollowsTrigger: boolean,
  agentMap: Map<string, Agent>,
  L: (zh: string, en: string) => string,
): { showReplyRef: boolean; replyRefLabel: string } {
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
  if (!showReplyRef || !triggerMsg) {
    return { showReplyRef: false, replyRefLabel: "" };
  }
  const replyRefPrefix =
    triggerMsg.senderType === "agent"
      ? isSelfContinuation
        ? L("接续前段", "Continuing")
        : L(
            `回复 ${
              (triggerMsg.agentId ? agentMap.get(triggerMsg.agentId)?.displayName : undefined) ??
              triggerMsg.senderName ??
              triggerMsg.agentId ??
              "成员"
            }`,
            `Replying to ${
              (triggerMsg.agentId ? agentMap.get(triggerMsg.agentId)?.displayName : undefined) ??
              triggerMsg.senderName ??
              triggerMsg.agentId ??
              "Member"
            }`,
          )
      : triggerMsg.senderType === "event"
        ? L(
            `响应 ${
              triggerMsg.eventMeta?.sourceName ||
              triggerMsg.eventMeta?.sourceId ||
              triggerMsg.senderName ||
              "外部事件"
            }`,
            `Responding to ${
              triggerMsg.eventMeta?.sourceName ||
              triggerMsg.eventMeta?.sourceId ||
              triggerMsg.senderName ||
              "External Event"
            }`,
          )
        : triggerMsg.senderType === "schedule"
          ? L(
              `执行 ${triggerMsg.scheduleMeta?.scheduleName || triggerMsg.senderName || "定时任务"}`,
              `Running ${triggerMsg.scheduleMeta?.scheduleName || triggerMsg.senderName || "Schedule"}`,
            )
          : L("回复", "Replying to");
  const replyRefSnippet = summarizeReplySnippet(triggerMsg);
  const replyRefLabel = replyRefSnippet
    ? L(`${replyRefPrefix}「${replyRefSnippet}」`, `${replyRefPrefix} "${replyRefSnippet}"`)
    : isSelfContinuation
      ? L(`接续 ${formatTime(triggerMsg.createdAt)} 的执行`, `Continuing run from ${formatTime(triggerMsg.createdAt)}`)
      : replyRefPrefix;
  return { showReplyRef: true, replyRefLabel };
}

export function SpawnedTopicLinks({
  topics,
  isUser = false,
  onSelectTopic,
}: {
  topics?: Topic[];
  isUser?: boolean;
  onSelectTopic?: (topicId: string) => void;
}) {
  const { L } = useI18n();
  if (!topics || topics.length === 0) return null;
  return (
    <div className={isUser ? "msg-spawned-links is-user" : "msg-spawned-links"}>
      {topics.map((st) => {
        const meta = STATUS_META[st.status] ?? STATUS_META.idle;
        return (
          <button
            key={st.id}
            type="button"
            className="msg-spawned-link"
            title={L(`进入子话题「${st.title}」`, `Open subtopic "${st.title}"`)}
            onClick={() => onSelectTopic?.(st.id)}
          >
            <CornerDownRight size={11.5} className="msg-spawned-ico" />
            {st.status === "working" ? (
              <WorkingIndicator size={11} />
            ) : (
              <span className="dot" style={{ background: meta.color }} />
            )}
            <span className="msg-spawned-title">{st.title}</span>
          </button>
        );
      })}
    </div>
  );
}

export function DecisionBox({
  messageId,
  decision,
  flushLeft = false,
  onResolveDecision,
}: {
  messageId: string;
  decision: NonNullable<Message["decision"]>;
  flushLeft?: boolean;
  onResolveDecision: (msgId: string, option: string) => Promise<void>;
}) {
  const { L } = useI18n();
  return (
    <div
      className={`decision-box${decision.resolved ? " is-done" : ""}`}
      style={flushLeft ? { marginLeft: 0 } : undefined}
    >
      <div className="decision-q">
        {decision.resolved
          ? L(`已拍板：${decision.resolved}`, `Decided: ${decision.resolved}`)
          : decision.question}
      </div>
      {!decision.resolved && (
        <div className="decision-opts">
          {decision.options.map((opt, idx) => (
            <button
              key={opt}
              type="button"
              className={`btn${idx === 0 ? " primary" : ""}`}
              onClick={() => void onResolveDecision(messageId, opt)}
            >
              {opt}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

function useAttachmentCopyFeedback() {
  const [copiedAttId, setCopiedAttId] = useState<string | null>(null);
  const attCopyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (attCopyTimerRef.current !== null) {
        window.clearTimeout(attCopyTimerRef.current);
      }
    };
  }, []);

  const flashAttachmentCopied = useCallback((attId: string) => {
    setCopiedAttId(attId);
    if (attCopyTimerRef.current !== null) {
      window.clearTimeout(attCopyTimerRef.current);
    }
    attCopyTimerRef.current = window.setTimeout(() => {
      setCopiedAttId((curr) => (curr === attId ? null : curr));
    }, 1200);
  }, []);

  const handleCopyImageAttachment = useCallback(
    async (att: Attachment) => {
      let copied = false;
      if (att.url) {
        try {
          copied = await copyImageUrlToClipboard(att.url, api.fetchAttachment);
        } catch {
          copied = false;
        }
      }
      if (!copied) {
        const fallbackText = getAttachmentCopyText(att);
        copied = await writeTextToClipboard(fallbackText);
        if (copied) {
          rememberCopiedUserMessage(fallbackText, "", [att]);
        }
      }
      if (copied) {
        flashAttachmentCopied(att.id);
      }
    },
    [flashAttachmentCopied],
  );

  const handleCopyFileAttachment = useCallback(
    async (att: Attachment) => {
      const copied = await writeTextToClipboard(getAttachmentCopyText(att));
      if (copied) {
        flashAttachmentCopied(att.id);
      }
    },
    [flashAttachmentCopied],
  );

  return { copiedAttId, handleCopyImageAttachment, handleCopyFileAttachment };
}

function UserAttachmentImages({
  imgAtts,
  copiedAttId,
  onOpenLightbox,
  onCopyImage,
}: {
  imgAtts: Attachment[];
  copiedAttId: string | null;
  onOpenLightbox: (img: { src: string; alt?: string; fileRef?: string }) => void;
  onCopyImage: (att: Attachment) => Promise<void>;
}) {
  const { L } = useI18n();
  const fileActions = useFileActions();
  if (imgAtts.length === 0) return null;
  return (
    <div className={`msg-att-imgs${imgAtts.length === 1 ? " is-single" : ""}`}>
      {imgAtts.map((a) => {
        const isAttCopied = copiedAttId === a.id;
        return (
          <div key={a.id} className="msg-att-img-wrap">
            <button
              type="button"
              className="msg-att-img-btn"
              title={`${a.name} (${formatAttSize(a.size)})`}
              onClick={() => onOpenLightbox({ src: a.url!, alt: a.name, fileRef: a.path })}
              onContextMenu={(e) => {
                if (!a.path || !fileActions) return;
                const downloadHref = a.url
                  ? `${a.url}${a.url.includes("?") ? "&" : "?"}download=1`
                  : undefined;
                fileActions.openContextMenu(e, {
                  fileRef: a.path,
                  label: a.name,
                  imageSrc: a.url,
                  downloadUrl: downloadHref,
                  onOpenLightbox: () =>
                    onOpenLightbox({ src: a.url!, alt: a.name, fileRef: a.path }),
                });
              }}
            >
              <img src={a.url} alt={a.name} loading="lazy" />
            </button>
            <button
              type="button"
              className={`msg-att-img-copy${isAttCopied ? " is-copied" : ""}`}
              title={
                isAttCopied
                  ? L("已复制图片", "Image copied")
                  : L(`复制图片 ${a.name}`, `Copy image ${a.name}`)
              }
              aria-label={
                isAttCopied
                  ? L("已复制图片", "Image copied")
                  : L(`复制图片 ${a.name}`, `Copy image ${a.name}`)
              }
              onClick={(e) => {
                e.stopPropagation();
                void onCopyImage(a);
              }}
            >
              {isAttCopied ? <Check size={12.5} /> : <Copy size={12.5} />}
            </button>
          </div>
        );
      })}
    </div>
  );
}

function UserAttachmentFiles({
  fileAtts,
  copiedAttId,
  onOpenFile,
  onCopyFile,
}: {
  fileAtts: Attachment[];
  copiedAttId: string | null;
  onOpenFile: (fileRef: string) => void;
  onCopyFile: (att: Attachment) => Promise<void>;
}) {
  const { L } = useI18n();
  const fileActions = useFileActions();
  if (fileAtts.length === 0) return null;
  return (
    <div className="msg-att-files">
      {fileAtts.map((a) => {
        const canOpenInViewer = Boolean(a.path);
        const isAttCopied = copiedAttId === a.id;
        const downloadHref = a.url
          ? `${a.url}${a.url.includes("?") ? "&" : "?"}download=1`
          : undefined;
        const copyLabel = isAttCopied
          ? L("已复制路径", "Path copied")
          : a.path
            ? L("复制文件路径", "Copy file path")
            : L("复制文件名", "Copy file name");
        return (
          <div
            key={a.id}
            className="msg-att-chip"
            onContextMenu={(e) => {
              if (!a.path || !fileActions) return;
              fileActions.openContextMenu(e, {
                fileRef: a.path,
                label: a.name,
                downloadUrl: downloadHref,
              });
            }}
          >
            <button
              type="button"
              className="msg-att-chip-main"
              title={
                canOpenInViewer
                  ? L(`点击打开 ${a.name}（右键更多操作）`, `Open ${a.name} (right-click for more)`)
                  : `${a.name} (${formatAttSize(a.size)})`
              }
              onClick={() => {
                if (canOpenInViewer && a.path) {
                  onOpenFile(a.path);
                } else if (a.url) {
                  void openWebLink(a.url, { allowLocalPath: true });
                }
              }}
            >
              <FileText size={13} className="msg-att-chip-ico" />
              <span className="msg-att-chip-name">{a.name}</span>
              <span className="msg-att-chip-meta">
                {a.lines && a.lines > 0 ? L(`${a.lines} 行`, `${a.lines} lines`) : formatAttSize(a.size)}
              </span>
            </button>
            <button
              type="button"
              className={`msg-att-chip-copy${isAttCopied ? " is-copied" : ""}`}
              title={copyLabel}
              aria-label={copyLabel}
              onClick={() => void onCopyFile(a)}
            >
              {isAttCopied ? <Check size={12} /> : <Copy size={12} />}
            </button>
            {downloadHref && (
              <a
                href={downloadHref}
                download={a.name}
                className="msg-att-chip-dl"
                title={L("下载文件", "Download file")}
              >
                <Download size={12} />
              </a>
            )}
          </div>
        );
      })}
    </div>
  );
}

function UserMessageActions({
  m,
  copyMode,
  hasAttachments,
  isCopied,
  primaryCopyTitle,
  onCopyContent,
  onCopyUserMessage,
  onReuseUserMessage,
  onSpawnFromMessage,
}: {
  m: Message;
  copyMode: ReturnType<typeof getUserPrimaryCopyMode>;
  hasAttachments: boolean;
  isCopied: boolean;
  primaryCopyTitle: string;
  onCopyContent: (msgId: string, text: string) => void;
  onCopyUserMessage?: (message: Message) => void;
  onReuseUserMessage?: (message: Message) => void;
  onSpawnFromMessage?: (message: Message) => void;
}) {
  const { L } = useI18n();
  const showActions =
    copyMode !== "none" ||
    (hasAttachments && Boolean(onReuseUserMessage)) ||
    Boolean(onSpawnFromMessage);
  if (!showActions) return null;

  return (
    <div className={`msg-user-actions${isCopied ? " is-copied" : ""}`}>
      {onSpawnFromMessage && (
        <button
          type="button"
          className="msg-icon-btn"
          title={L("从此消息开子话题", "Spawn subtopic from this message")}
          aria-label={L("从此消息开子话题", "Spawn subtopic from this message")}
          onClick={() => onSpawnFromMessage(m)}
        >
          <GitBranch size={13} />
        </button>
      )}
      {hasAttachments && onReuseUserMessage && (
        <button
          type="button"
          className="msg-icon-btn"
          title={L("带附件装入输入框", "Load message & attachments into composer")}
          aria-label={L("带附件装入输入框", "Load message & attachments into composer")}
          onClick={() => onReuseUserMessage(m)}
        >
          <CornerUpLeft size={13} />
        </button>
      )}
      {copyMode !== "none" && (
        <button
          type="button"
          className={`msg-icon-btn${isCopied ? " is-copied" : ""}`}
          title={isCopied ? L("已复制", "Copied") : primaryCopyTitle}
          aria-label={isCopied ? L("已复制", "Copied") : primaryCopyTitle}
          onClick={() => {
            if (onCopyUserMessage) {
              onCopyUserMessage(m);
            } else {
              onCopyContent(m.id, m.content);
            }
          }}
        >
          {isCopied ? <Check size={13} /> : <Copy size={13} />}
        </button>
      )}
    </div>
  );
}

export interface UserMessageRowProps {
  m: Message;
  topicId: string;
  agents: Agent[];
  works?: readonly Work[];
  isHighlighted: boolean;
  isCopied: boolean;
  onOpenFile: (fileRef: string) => void;
  onOpenWork: OpenWork;
  onOpenLightbox: (img: { src: string; alt?: string; fileRef?: string }) => void;
  onCopyContent: (msgId: string, text: string) => void;
  onCopyUserMessage?: (message: Message) => void;
  onReuseUserMessage?: (message: Message) => void;
  spawnedTopics?: Topic[];
  onSpawnFromMessage?: (message: Message) => void;
  onSelectTopic?: (topicId: string) => void;
}

export function UserMessageRow(props: UserMessageRowProps) {
  const { m, topicId, agents, works, isHighlighted, isCopied } = props;
  const { L } = useI18n();
  const { copiedAttId, handleCopyImageAttachment, handleCopyFileAttachment } =
    useAttachmentCopyFeedback();
  const atts: Attachment[] = m.attachments ?? [];
  const imgAtts = atts.filter((a) => a.isImage && a.url);
  const fileAtts = atts.filter((a) => !a.isImage || !a.url);
  const copyMode = getUserPrimaryCopyMode(m.content, atts);
  const primaryCopyTitle =
    copyMode === "single-image"
      ? L("复制图片", "Copy image")
      : copyMode === "composite"
        ? L("复制消息（含附件）", "Copy message & attachments")
        : L("复制消息", "Copy message");

  return (
    <div
      className={`msg-block${isHighlighted ? " is-jump-highlight" : ""}`}
      id={`msg-${m.id}`}
      data-scroll-anchor={m.id}
    >
      <div className="msg-user-row">
        <UserMessageActions
          m={m}
          copyMode={copyMode}
          hasAttachments={atts.length > 0}
          isCopied={isCopied}
          primaryCopyTitle={primaryCopyTitle}
          onCopyContent={props.onCopyContent}
          onCopyUserMessage={props.onCopyUserMessage}
          onReuseUserMessage={props.onReuseUserMessage}
          onSpawnFromMessage={props.onSpawnFromMessage}
        />
        <div className="msg-user">
          <UserAttachmentImages
            imgAtts={imgAtts}
            copiedAttId={copiedAttId}
            onOpenLightbox={props.onOpenLightbox}
            onCopyImage={handleCopyImageAttachment}
          />
          <UserAttachmentFiles
            fileAtts={fileAtts}
            copiedAttId={copiedAttId}
            onOpenFile={props.onOpenFile}
            onCopyFile={handleCopyFileAttachment}
          />
          {m.content && (
            <MarkdownContent
              content={m.content}
              topicId={topicId}
              agents={agents}
              works={works}
              compact
              onOpenFile={props.onOpenFile}
              onOpenWork={props.onOpenWork}
              onOpenLightbox={props.onOpenLightbox}
            />
          )}
        </div>
      </div>
      {m.routingNote && <div className="msg-user-note">{m.routingNote}</div>}
      <SpawnedTopicLinks topics={props.spawnedTopics} isUser onSelectTopic={props.onSelectTopic} />
    </div>
  );
}
