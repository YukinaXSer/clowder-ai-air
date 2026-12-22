import { ChevronRight, MessageSquare, Users } from "lucide-react";
import { memo, useState } from "react";
import { api, type Agent, type Message, type Work } from "../lib/api";
import {
  isFriendOutboundAlreadyResent,
  resolveFriendOutboundResendInfo,
  type FriendOutboundResendInfo,
} from "../lib/friendDm";
import { useI18n } from "../lib/i18n";
import type { OpenWork } from "../ui/MessageWorkCard";
import { RefreshSpinner } from "../ui/WorkingIndicator";
import { formatTime, summarizeDMPreview } from "./ChatTimelineRowParts";
import { MarkdownContent } from "./markdown/MarkdownContent";

export interface TimelineDmGroupRowProps {
  groupId: string;
  messages: Message[];
  topicId: string;
  agents: Agent[];
  agentMap: Map<string, Agent>;
  works?: readonly Work[];
  highlightedDmId: string | null;
  onOpenFile: (fileRef: string) => void;
  onOpenWork?: OpenWork;
  onFillComposer: (text: string) => void;
  onSelectTopic?: (topicId: string) => void;
}

function areDmMessagesEqual(a: readonly Message[], b: readonly Message[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

function resolveDmGroupSummary(
  messages: Message[],
  agentMap: Map<string, Agent>,
  L: (zh: string, en: string) => string,
) {
  const pairNames: string[] = [];
  const seenIds = new Set<string>();
  const peerTopicLabels: string[] = [];
  const seenPeerTopics = new Set<string>();
  for (const dm of messages) {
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
  const streaming = messages.some((dm) => dm.status === "streaming");
  const lastDM = messages[messages.length - 1];
  const preview = lastDM?.content ? summarizeDMPreview(lastDM.content) : "";
  const hasCrossTopic = peerTopicLabels.length > 0;
  const isFriendGroup = messages.some(
    (dm) => dm.peerTopicId?.startsWith("friend:") || dm.eventMeta?.eventType === "friend_message",
  );
  const foldTitle = isFriendGroup
    ? peerTopicLabels.length === 1
      ? L(
          `猫猫好友串门 · ${peerTopicLabels[0]} · ${messages.length} 条`,
          `Cat Friend · ${peerTopicLabels[0]} · ${messages.length}`,
        )
      : L(`猫猫好友串门 · ${messages.length} 条`, `Cat Friends · ${messages.length}`)
    : hasCrossTopic
      ? peerTopicLabels.length === 1
        ? L(
            `跨话题私聊 · ${peerTopicLabels[0]} · ${messages.length} 条`,
            `Cross-topic DM · ${peerTopicLabels[0]} · ${messages.length}`,
          )
        : L(`跨话题私聊了 ${messages.length} 条`, `${messages.length} cross-topic DMs`)
      : L(
          `${pairNames.length > 0 ? pairNames.join(" ↔ ") : "同伴"} 私聊了 ${messages.length} 条`,
          `${pairNames.length > 0 ? pairNames.join(" ↔ ") : "Peers"} · ${messages.length} DMs`,
        );
  return { streaming, preview, isFriendGroup, foldTitle };
}

function TimelineDmItem({
  dm,
  topicId,
  agents,
  agentMap,
  works,
  highlightedDmId,
  resendInfo,
  alreadyResent,
  onOpenFile,
  onOpenWork,
  onFillComposer,
  onSelectTopic,
}: {
  dm: Message;
  topicId: string;
  agents: Agent[];
  agentMap: Map<string, Agent>;
  works?: readonly Work[];
  highlightedDmId: string | null;
  resendInfo: FriendOutboundResendInfo | null;
  alreadyResent: boolean;
  onOpenFile: (fileRef: string) => void;
  onOpenWork?: OpenWork;
  onFillComposer: (text: string) => void;
  onSelectTopic?: (topicId: string) => void;
}) {
  const { L } = useI18n();
  const [resendState, setResendState] = useState<"idle" | "sending" | "sent">("idle");
  const [resendError, setResendError] = useState("");
  const fromName =
    (dm.agentId ? agentMap.get(dm.agentId)?.displayName : undefined) ??
    dm.senderName ??
    dm.agentId ??
    L("成员", "Member");
  const toName = dm.recipientAgentId
    ? agentMap.get(dm.recipientAgentId)?.displayName ?? dm.recipientAgentId
    : "";
  const peerLabel = dm.peerTopicTitle || dm.peerTopicId || "";
  const isFriendDM =
    dm.peerTopicId?.startsWith("friend:") || dm.eventMeta?.eventType === "friend_message";
  const peerChip =
    dm.peerTopicId && peerLabel ? (
      onSelectTopic && !isFriendDM ? (
        <button
          type="button"
          className="dm-peer-topic"
          title={L(`跳转到话题「${peerLabel}」`, `Open topic "${peerLabel}"`)}
          onClick={() => onSelectTopic(dm.peerTopicId!)}
        >
          {peerLabel}
        </button>
      ) : (
        <span className="dm-peer-topic">{peerLabel}</span>
      )
    ) : null;

  const isResent = alreadyResent || resendState === "sent";
  const handleResend = async () => {
    if (!resendInfo || resendState === "sending" || isResent) return;
    setResendState("sending");
    setResendError("");
    try {
      const res = await api.sendFriendMessage({
        friend: resendInfo.friendDeviceId,
        cat: resendInfo.targetCat,
        text: resendInfo.text,
        threadId: resendInfo.threadId,
        topicId,
        agentId: resendInfo.agentId,
      });
      if (res.delivered) {
        setResendState("sent");
      } else {
        setResendState("idle");
        setResendError(res.error || L("对方当前仍离线，消息未送达", "Friend is still offline"));
      }
    } catch (err) {
      setResendState("idle");
      setResendError(
        err instanceof Error && err.message.trim()
          ? err.message.trim()
          : L("重发失败，请稍后重试", "Resend failed, please try again"),
      );
    }
  };

  return (
    <div
      className={`dm-item${highlightedDmId === dm.id ? " is-jump-highlight" : ""}`}
      id={`msg-${dm.id}`}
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
            {L("回复中…", "Replying…")}
          </span>
        )}
        {resendInfo &&
          (isResent ? (
            <span className="dm-resend-done">{L("已重发", "Resent")}</span>
          ) : (
            <button
              type="button"
              className="dm-resend-btn"
              disabled={resendState === "sending"}
              title={L("重新发送这条未送达的好友消息", "Resend this undelivered friend message")}
              onClick={() => void handleResend()}
            >
              <RefreshSpinner active={resendState === "sending"} size={11.5} />
              <span>{resendState === "sending" ? L("重发中…", "Resending…") : L("重发", "Resend")}</span>
            </button>
          ))}
      </div>
      {dm.content && (
        <div className="dm-item-body">
          <MarkdownContent
            content={dm.content}
            topicId={topicId}
            agents={agents}
            works={works}
            streaming={dm.status === "streaming"}
            compact
            onOpenFile={onOpenFile}
            onOpenWork={onOpenWork}
            onFillComposer={onFillComposer}
          />
        </div>
      )}
      {resendError && (
        <div className="dm-resend-error" role="status">
          {resendError}
        </div>
      )}
      {dm.errorText && <div className="msg-error">{dm.errorText}</div>}
    </div>
  );
}

export const TimelineDmGroupRow = memo(
  function TimelineDmGroupRow(props: TimelineDmGroupRowProps) {
    const { L } = useI18n();
    const { streaming, preview, isFriendGroup, foldTitle } = resolveDmGroupSummary(
      props.messages,
      props.agentMap,
      L,
    );

    return (
      <details className="dm-fold" data-scroll-anchor={props.groupId}>
        <summary>
          <ChevronRight size={13} className="dm-chevron" />
          {isFriendGroup ? (
            <Users size={12.5} className="dm-icon" />
          ) : (
            <MessageSquare size={12.5} className="dm-icon" />
          )}
          <span className="dm-title">{foldTitle}</span>
          {streaming && <span className="dm-live">{L("沟通中…", "Chatting…")}</span>}
          {preview && <span className="dm-preview">· {preview}</span>}
        </summary>
        <div className="dm-list">
          {props.messages.map((dm, idx) => {
            const resendInfo = resolveFriendOutboundResendInfo(dm);
            const alreadyResent = resendInfo
              ? isFriendOutboundAlreadyResent(props.messages, idx, resendInfo)
              : false;
            return (
              <TimelineDmItem
                key={dm.id}
                dm={dm}
                topicId={props.topicId}
                agents={props.agents}
                agentMap={props.agentMap}
                works={props.works}
                highlightedDmId={props.highlightedDmId}
                resendInfo={resendInfo}
                alreadyResent={alreadyResent}
                onOpenFile={props.onOpenFile}
                onOpenWork={props.onOpenWork}
                onFillComposer={props.onFillComposer}
                onSelectTopic={props.onSelectTopic}
              />
            );
          })}
        </div>
      </details>
    );
  },
  (prev, next) =>
    prev.groupId === next.groupId &&
    prev.topicId === next.topicId &&
    prev.agents === next.agents &&
    prev.agentMap === next.agentMap &&
    prev.works === next.works &&
    prev.highlightedDmId === next.highlightedDmId &&
    prev.onOpenFile === next.onOpenFile &&
    prev.onOpenWork === next.onOpenWork &&
    prev.onFillComposer === next.onFillComposer &&
    prev.onSelectTopic === next.onSelectTopic &&
    areDmMessagesEqual(prev.messages, next.messages),
);
