import {
  groupCatToAgent,
  parseGroupEventMeta,
  type Agent,
  type Attachment,
  type CatGroupMember,
  type Message,
  type Work,
} from "../lib/api";
import { useI18n } from "../lib/i18n";
import { AVATAR_SIZE, AgentAvatar } from "../ui/AgentAvatar";
import { HumanAvatar } from "../ui/HumanAvatar";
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
  groupMembers?: readonly CatGroupMember[];
  works?: readonly Work[];
  isHighlighted: boolean;
  onOpenFile: (fileRef: string) => void;
  onOpenWork: OpenWork;
  onOpenLightbox: (img: { src: string; alt?: string; fileRef?: string }) => void;
}

export function GroupMessageRow(props: GroupMessageRowProps) {
  const { m, topicId, agents, groupMembers, works, isHighlighted, onOpenFile, onOpenWork, onOpenLightbox } = props;
  const { L } = useI18n();
  const gm = parseGroupEventMeta(m.eventMeta?.title);
  const matchedMember = groupMembers?.find((mem) => gm.dev && mem.deviceId === gm.dev);
  const owner = matchedMember?.displayName?.trim() || gm.owner || m.senderName || L("群友", "Member");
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
    const matchedCat = matchedMember?.cats?.find(
      (c) => c.name.trim().toLowerCase() === catName.trim().toLowerCase(),
    );
    const remoteAgent = groupCatToAgent({
      id: matchedCat?.id || `remote-${gm.dev}-${catName}`,
      name: catName,
      avatar: matchedCat?.avatar || "",
      color: matchedCat?.color || gm.color || "#D97757",
      adapter: matchedCat?.adapter || gm.adapter || "mock",
    });
    return (
      <article
        className={`msg-agent-row${isHighlighted ? " is-jump-highlight" : ""}`}
        id={`msg-${m.id}`}
        data-scroll-anchor={m.id}
      >
        <AgentAvatar agent={remoteAgent} size={AVATAR_SIZE.message} showHarnessCorner />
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
      <HumanAvatar
        name={owner}
        avatar={matchedMember?.avatar}
        seed={gm.dev || owner}
        size={AVATAR_SIZE.message}
        className="grp-peer-ava-wrap"
        title={owner}
      />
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
