import {
  groupCatToAgent,
  parseGroupEventMeta,
  type Agent,
  type Attachment,
  type Message,
  type Work,
} from "../lib/api";
import { useI18n } from "../lib/i18n";
import { AVATAR_SIZE, AgentAvatar } from "../ui/AgentAvatar";
import { formatTime } from "./ChatTimelineRowParts";
import { MarkdownContent } from "./markdown/MarkdownContent";
import type { OpenWork } from "../ui/MessageWorkCard";
import "./GroupMessageRow.css";

function GroupAttachmentsStrip({
  attachments,
  onOpenLightbox,
}: {
  attachments: Attachment[];
  onOpenLightbox: (img: { src: string; alt?: string; fileRef?: string }) => void;
}) {
  const { L } = useI18n();
  if (attachments.length === 0) return null;
  return (
    <div className="msg-atts grp-msg-atts">
      {attachments.map((att) =>
        att.isImage && att.url ? (
          <button
            key={att.id}
            type="button"
            className="msg-att-img-btn"
            onClick={() => onOpenLightbox({ src: att.url!, alt: att.name })}
          >
            <img className="msg-att-img" src={att.url} alt={att.name} loading="lazy" />
          </button>
        ) : (
          <a
            key={att.id}
            className="msg-att-chip"
            href={att.url ? `${att.url}?download=1` : undefined}
            download={att.name}
            title={L(`点击下载并解密：${att.name}`, `Download & decrypt: ${att.name}`)}
          >
            <span>{att.name}</span>
          </a>
        ),
      )}
    </div>
  );
}

export interface GroupMessageRowProps {
  m: Message;
  topicId: string;
  agents: Agent[];
  works?: readonly Work[];
  isHighlighted: boolean;
  onOpenFile: (fileRef: string) => void;
  onOpenWork: OpenWork;
  onOpenLightbox: (img: { src: string; alt?: string; fileRef?: string }) => void;
}

export function GroupMessageRow(props: GroupMessageRowProps) {
  const { m, topicId, agents, works, isHighlighted, onOpenFile, onOpenWork, onOpenLightbox } = props;
  const { L } = useI18n();
  const gm = parseGroupEventMeta(m.eventMeta?.title);
  const owner = gm.owner || m.senderName || L("群友", "Member");
  const atts = m.attachments ?? [];

  const bodyEl = m.content ? (
    <MarkdownContent
      content={m.content}
      topicId={topicId}
      agents={agents}
      works={works}
      compact={gm.kind !== "cat"}
      onOpenFile={onOpenFile}
      onOpenWork={onOpenWork}
      onOpenLightbox={onOpenLightbox}
    />
  ) : null;

  if (gm.kind === "cat") {
    const catName = gm.cat || m.senderName || L("群友猫", "Group Cat");
    const remoteAgent = groupCatToAgent({
      id: `remote-${gm.dev}-${catName}`,
      name: catName,
      color: gm.color || "#D97757",
      adapter: gm.adapter || "mock",
    });
    return (
      <article
        className={`msg-agent-row${isHighlighted ? " is-jump-highlight" : ""}`}
        id={`msg-${m.id}`}
        data-scroll-anchor={m.id}
      >
        <span className="agent-avatar-wrap">
          <AgentAvatar agent={remoteAgent} size={AVATAR_SIZE.message} />
        </span>
        <div className="msg-agent-col">
          <div className="msg-agent-head">
            <div className="msg-agent-head-left">
              <span className="msg-sender">{catName}</span>
              <span className="msg-meta">
                {L(`${owner}的猫`, `${owner}'s cat`)}
                {gm.replyTo ? ` · ${L("回复", "re:")} ${gm.replyTo}` : ""}
                {" · "}
                {formatTime(m.createdAt)}
              </span>
            </div>
          </div>
          {bodyEl && <div className="msg-body">{bodyEl}</div>}
          <GroupAttachmentsStrip attachments={atts} onOpenLightbox={onOpenLightbox} />
        </div>
      </article>
    );
  }

  return (
    <article
      className={`grp-peer-human${isHighlighted ? " is-jump-highlight" : ""}`}
      id={`msg-${m.id}`}
      data-scroll-anchor={m.id}
    >
      <span className="grp-peer-ava">{owner.slice(0, 1)}</span>
      <div className="grp-peer-human-col">
        <div className="grp-peer-human-head">
          <span className="grp-peer-human-name">{owner}</span>
          <span className="msg-meta">{formatTime(m.createdAt)}</span>
        </div>
        {bodyEl && <div className="grp-peer-human-bubble">{bodyEl}</div>}
        <GroupAttachmentsStrip attachments={atts} onOpenLightbox={onOpenLightbox} />
      </div>
    </article>
  );
}
