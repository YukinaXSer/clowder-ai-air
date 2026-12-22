import assert from "node:assert/strict";
import test from "node:test";
import {
  extractFriendOutboundBody,
  isFriendOutboundAlreadyResent,
  parseFriendEventTopicKey,
  resolveFriendOutboundResendInfo,
} from "../src/lib/friendDm.ts";
import { isFriendTopic, type Message } from "../src/lib/api/topicsTypes.ts";

function makeFriendDM(overrides: Partial<Message> = {}): Message {
  return {
    id: "m1",
    topicId: "t1",
    seq: 1,
    channel: "dm",
    senderType: "agent",
    senderName: "斑斑",
    agentId: "banban",
    peerTopicId: "friend:dev-peer-1",
    peerTopicTitle: "泽丰 · 砚砚 (当前离线)",
    peerDirection: "out",
    content: "【未送达 · 泽丰 当前离线，消息未送达】\n帮我看下 PR #248 的细节\n第二行内容",
    status: "complete",
    eventMeta: {
      sourceId: "friend:dev-peer-1",
      sourceName: "泽丰",
      eventType: "friend_message",
      topicKey: "ft_thread_1|via=offline|cat=砚砚",
    },
    createdAt: "2026-12-22T12:00:00Z",
    ...overrides,
  };
}

test("parseFriendEventTopicKey extracts threadId, via, and catName", () => {
  assert.deepEqual(parseFriendEventTopicKey("ft_123|via=offline|cat=砚砚"), {
    threadId: "ft_123",
    via: "offline",
    catName: "砚砚",
  });
  assert.deepEqual(parseFriendEventTopicKey("ft_456|via=RELAY|cat="), {
    threadId: "ft_456",
    via: "relay",
    catName: "",
  });
  assert.deepEqual(parseFriendEventTopicKey(undefined), {
    threadId: "",
    via: "",
    catName: "",
  });
});

test("extractFriendOutboundBody strips leading failure header while preserving multiline body", () => {
  assert.equal(
    extractFriendOutboundBody("【未送达 · 泽丰 当前离线，消息未送达】\n第一行\n第二行"),
    "第一行\n第二行",
  );
  assert.equal(extractFriendOutboundBody("普通消息内容"), "普通消息内容");
  assert.equal(extractFriendOutboundBody("【仅标题无正文】\n   "), "");
});

test("resolveFriendOutboundResendInfo only returns payload for undelivered outgoing friend DMs", () => {
  const undelivered = makeFriendDM();
  assert.deepEqual(resolveFriendOutboundResendInfo(undelivered), {
    friendDeviceId: "dev-peer-1",
    threadId: "ft_thread_1",
    targetCat: "砚砚",
    text: "帮我看下 PR #248 的细节\n第二行内容",
    agentId: "banban",
  });

  // Delivered outgoing friend DM must not show resend.
  assert.equal(
    resolveFriendOutboundResendInfo(
      makeFriendDM({
        content: "已送达正文",
        eventMeta: {
          sourceId: "friend:dev-peer-1",
          eventType: "friend_message",
          topicKey: "ft_thread_1|via=relay|cat=砚砚",
        },
      }),
    ),
    null,
  );

  // Incoming friend DM must not show resend.
  assert.equal(
    resolveFriendOutboundResendInfo(makeFriendDM({ peerDirection: "in" })),
    null,
  );

  // Non-friend cross-topic DM must not show resend.
  assert.equal(
    resolveFriendOutboundResendInfo(
      makeFriendDM({
        peerTopicId: "topic-other",
        eventMeta: undefined,
      }),
    ),
    null,
  );
});

test("isFriendOutboundAlreadyResent detects a subsequent delivered resend in the same group", () => {
  const failed = makeFriendDM({ id: "m1" });
  const info = resolveFriendOutboundResendInfo(failed)!;

  const failedAgain = makeFriendDM({ id: "m2" });
  assert.equal(isFriendOutboundAlreadyResent([failed, failedAgain], 0, info), false);

  const deliveredOtherText = makeFriendDM({
    id: "m3",
    content: "别的消息",
    eventMeta: {
      sourceId: "friend:dev-peer-1",
      eventType: "friend_message",
      topicKey: "ft_thread_1|via=relay|cat=砚砚",
    },
  });
  assert.equal(isFriendOutboundAlreadyResent([failed, deliveredOtherText], 0, info), false);

  const deliveredSame = makeFriendDM({
    id: "m4",
    content: "帮我看下 PR #248 的细节\n第二行内容",
    eventMeta: {
      sourceId: "friend:dev-peer-1",
      eventType: "friend_message",
      topicKey: "ft_thread_1|via=relay|cat=砚砚",
    },
  });
  assert.equal(isFriendOutboundAlreadyResent([failed, deliveredSame], 0, info), true);
});

test("isFriendTopic identifies dedicated friend topics cleanly", () => {
  assert.equal(isFriendTopic({ externalKey: "clowder:friend:dev-123" }), true);
  assert.equal(isFriendTopic({ externalKey: "friend:dev-123" }), true);
  assert.equal(isFriendTopic({ externalKey: "clowder:companion:daily" }), false);
  assert.equal(isFriendTopic({ externalKey: "" }), false);
  assert.equal(isFriendTopic(null), false);
});
