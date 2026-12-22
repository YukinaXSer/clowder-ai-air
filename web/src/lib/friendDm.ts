import type { Message } from "./api/topicsTypes.ts";

export interface FriendOutboundResendInfo {
  friendDeviceId: string;
  threadId?: string;
  targetCat?: string;
  text: string;
  agentId?: string;
}

/** Parses backend encodeFriendEventTopicKey format: "<threadId>|via=<via>|cat=<catName>". */
export function parseFriendEventTopicKey(raw?: string): {
  threadId: string;
  via: string;
  catName: string;
} {
  const parts = (raw ?? "").split("|");
  const threadId = (parts[0] ?? "").trim();
  let via = "";
  let catName = "";
  for (const part of parts.slice(1)) {
    if (part.startsWith("via=")) {
      via = part.slice(4).trim().toLowerCase();
    } else if (part.startsWith("cat=")) {
      catName = part.slice(4).trim();
    }
  }
  return { threadId, via, catName };
}

/** Extracts the original outbound text, stripping the leading "【...】\n" failure header when present. */
export function extractFriendOutboundBody(content: string): string {
  const leading = content.trimStart();
  if (!leading) return "";
  if (leading.startsWith("\u3010")) {
    const nl = leading.indexOf("\n");
    if (nl > 0) {
      const firstLine = leading.slice(0, nl).trim();
      if (firstLine.endsWith("\u3011")) {
        return leading.slice(nl + 1).trim();
      }
    } else if (leading.trim().endsWith("\u3011")) {
      return "";
    }
  }
  return leading.trim();
}

/** Extracts the friend device ID from a cross-machine friend DM message. */
export function extractFriendDeviceId(dm: Pick<Message, "peerTopicId" | "eventMeta">): string {
  for (const raw of [dm.peerTopicId, dm.eventMeta?.sourceId]) {
    const s = (raw ?? "").trim();
    if (s.startsWith("friend:")) {
      const id = s.slice("friend:".length).trim();
      if (id) return id;
    }
  }
  return "";
}

/** Returns resend payload info when dm is an outgoing undelivered cross-machine friend DM, else null. */
export function resolveFriendOutboundResendInfo(dm: Message): FriendOutboundResendInfo | null {
  if (dm.peerDirection !== "out") return null;
  const isFriend =
    Boolean(dm.peerTopicId?.startsWith("friend:")) ||
    dm.eventMeta?.eventType === "friend_message";
  if (!isFriend) return null;

  const friendDeviceId = extractFriendDeviceId(dm);
  if (!friendDeviceId) return null;

  const { threadId, via, catName } = parseFriendEventTopicKey(dm.eventMeta?.topicKey);
  if (via !== "offline") return null;

  const text = extractFriendOutboundBody(dm.content);
  if (!text) return null;

  return {
    friendDeviceId,
    threadId: threadId || undefined,
    targetCat: catName || undefined,
    text,
    agentId: dm.agentId?.trim() || undefined,
  };
}

/** True when a later outgoing DM in the same group already delivered the same payload. */
export function isFriendOutboundAlreadyResent(
  messages: readonly Message[],
  index: number,
  info: FriendOutboundResendInfo,
): boolean {
  for (let i = index + 1; i < messages.length; i += 1) {
    const later = messages[i];
    if (later.peerDirection !== "out") continue;
    if (extractFriendDeviceId(later) !== info.friendDeviceId) continue;
    const meta = parseFriendEventTopicKey(later.eventMeta?.topicKey);
    if (meta.via === "offline") continue;
    if (info.threadId && meta.threadId && meta.threadId !== info.threadId) continue;
    if (later.content.trim() === info.text) return true;
  }
  return false;
}
