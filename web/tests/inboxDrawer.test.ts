import assert from "node:assert/strict";
import test from "node:test";
import type { Approval, Topic } from "../src/lib/api.ts";
import { buildInboxPendingEntries } from "../src/lib/inbox.ts";

function makeTopic(overrides: Partial<Topic>): Topic {
  return {
    id: "t-1",
    title: "默认话题",
    status: "idle",
    projects: [],
    createdAt: "2026-12-17T06:00:00Z",
    updatedAt: "2026-12-17T06:00:00Z",
    ...overrides,
  };
}

function makeApproval(overrides: Partial<Approval>): Approval {
  return {
    id: "apr-1",
    topicId: "t-1",
    topicTitle: "默认话题",
    kind: "action",
    actionType: "schedule.create",
    title: "新建定时任务",
    allowNote: true,
    status: "pending",
    execStatus: "none",
    wakePolicy: "on_reject",
    createdAt: "2026-12-17T06:10:00Z",
    updatedAt: "2026-12-17T06:10:00Z",
    ...overrides,
  };
}

test("buildInboxPendingEntries deduplicates needs_reply topics that already have pending approvals", () => {
  const pending = [
    makeApproval({ id: "apr-1", topicId: "t-1", kind: "action", createdAt: "2026-12-17T06:10:00Z" }),
    makeApproval({ id: "apr-2", topicId: "t-2", kind: "decision", createdAt: "2026-12-17T06:15:00Z" }),
  ];
  const topics = [
    makeTopic({ id: "t-1", status: "needs_reply", needsReplyNote: "待审批", updatedAt: "2026-12-17T06:10:00Z" }),
    makeTopic({ id: "t-2", status: "error", statusNote: "额度耗尽", updatedAt: "2026-12-17T06:20:00Z" }),
    makeTopic({ id: "t-3", status: "needs_reply", needsReplyNote: "@了你：请确认密钥", updatedAt: "2026-12-17T06:12:00Z" }),
    makeTopic({ id: "t-4", status: "needs_reply", archived: true, updatedAt: "2026-12-17T06:25:00Z" }),
  ];

  const entries = buildInboxPendingEntries(pending, topics);
  assert.deepEqual(
    entries.map((e) => e.key),
    ["err:t-2", "apr:apr-2", "ping:t-3", "apr:apr-1"],
  );
  assert.equal(entries[0].kind, "error");
  assert.equal(entries[1].kind, "decision");
  assert.equal(entries[2].kind, "ping");
  assert.equal(entries[3].kind, "action");
});
