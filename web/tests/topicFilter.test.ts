import assert from "node:assert/strict";
import test from "node:test";
import type { Topic } from "../src/lib/api.ts";
import {
  collectFilterProjects,
  computeTopicStatusCounts,
  EMPTY_TOPIC_FILTER,
  filterTopics,
  getTopicAgentIds,
  hasActiveTopicFilter,
  NO_PROJECT_FILTER,
} from "../src/lib/topicFilter.ts";

function makeTopic(overrides: Partial<Topic>): Topic {
  return {
    id: overrides.id ?? "t-default",
    title: overrides.title ?? "测试话题",
    status: overrides.status ?? "idle",
    statusNote: overrides.statusNote ?? "",
    needsReplyNote: overrides.needsReplyNote,
    lastReadSeq: overrides.lastReadSeq ?? 0,
    unreadCount: overrides.unreadCount ?? 0,
    leadAgentId: overrides.leadAgentId ?? "",
    projects: overrides.projects ?? [],
    preferredAgentIds: overrides.preferredAgentIds ?? [],
    participantAgentIds: overrides.participantAgentIds,
    pinned: overrides.pinned ?? false,
    archived: overrides.archived ?? false,
    createdAt: overrides.createdAt ?? "2026-12-15T00:00:00Z",
    updatedAt: overrides.updatedAt ?? "2026-12-15T00:00:00Z",
  };
}

const P_CLOWDER = { id: "p1", name: "clowder-ai", path: "/repos/clowder-ai", createdAt: "" };
const P_HEINOTE = { id: "p2", name: "heinote", path: "/repos/heinote", createdAt: "" };

const ACTIVE: Topic[] = [
  makeTopic({
    id: "t1",
    title: "筛选方案拍板",
    status: "needs_reply",
    needsReplyNote: "请选方案",
    projects: [P_CLOWDER],
    leadAgentId: "claude",
    participantAgentIds: ["claude", "antigravity"],
    pinned: true,
  }),
  makeTopic({
    id: "t2",
    title: "字体构建报错",
    status: "error",
    statusNote: "exit 1",
    projects: [P_HEINOTE],
    leadAgentId: "codex",
  }),
  makeTopic({
    id: "t3",
    title: "双仓联调",
    status: "working",
    projects: [P_CLOWDER, P_HEINOTE],
    participantAgentIds: ["codex", "deepseek"],
    unreadCount: 3,
  }),
  makeTopic({
    id: "t4",
    title: "自由闲聊",
    status: "idle",
    projects: [],
    preferredAgentIds: ["antigravity"],
    unreadCount: 1,
  }),
];

const ARCHIVED: Topic[] = [
  makeTopic({
    id: "t5",
    title: "旧架构归档",
    status: "idle",
    projects: [P_CLOWDER],
    participantAgentIds: ["claude"],
    archived: true,
  }),
];

test("hasActiveTopicFilter and getTopicAgentIds handle empty and duplicate inputs", () => {
  assert.equal(hasActiveTopicFilter(EMPTY_TOPIC_FILTER), false);
  assert.equal(hasActiveTopicFilter({ ...EMPTY_TOPIC_FILTER, status: "working" }), true);
  assert.equal(hasActiveTopicFilter({ ...EMPTY_TOPIC_FILTER, projectIds: [NO_PROJECT_FILTER] }), true);
  assert.equal(hasActiveTopicFilter({ ...EMPTY_TOPIC_FILTER, agentIds: ["claude"] }), true);

  const ids = getTopicAgentIds(
    makeTopic({
      leadAgentId: " claude ",
      preferredAgentIds: ["claude", "codex", ""],
      participantAgentIds: ["deepseek", "claude"],
    }),
  );
  assert.deepEqual(ids, ["deepseek", "claude", "codex"]);
});

test("filterTopics supports status, multi-project, unassigned, multi-agent, query and archived pool", () => {
  // Needs reply includes both needs_reply and error
  const urgent = filterTopics(ACTIVE, ARCHIVED, "", {
    ...EMPTY_TOPIC_FILTER,
    status: "needs_reply",
  });
  assert.deepEqual(urgent.items.map((t) => t.id), ["t1", "t2"]);

  // Working + clowder-ai + codex intersection
  const combo = filterTopics(ACTIVE, ARCHIVED, "", {
    status: "working",
    projectIds: ["p1"],
    agentIds: ["codex"],
  });
  assert.deepEqual(combo.items.map((t) => t.id), ["t3"]);

  // Unassigned projects + unread
  const unassigned = filterTopics(ACTIVE, ARCHIVED, "", {
    status: "unread",
    projectIds: [NO_PROJECT_FILTER],
    agentIds: [],
  });
  assert.deepEqual(unassigned.items.map((t) => t.id), ["t4"]);

  // Query matches needsReplyNote too
  const byNote = filterTopics(ACTIVE, ARCHIVED, "请选方案", EMPTY_TOPIC_FILTER);
  assert.deepEqual(byNote.items.map((t) => t.id), ["t1"]);

  // Archived switches pool cleanly and respects project/agent filters
  const archivedHit = filterTopics(ACTIVE, ARCHIVED, "", {
    status: "archived",
    projectIds: ["p1"],
    agentIds: ["claude"],
  });
  assert.equal(archivedHit.pool.length, 1);
  assert.deepEqual(archivedHit.items.map((t) => t.id), ["t5"]);

  const archivedMiss = filterTopics(ACTIVE, ARCHIVED, "", {
    status: "archived",
    projectIds: ["p2"],
    agentIds: [],
  });
  assert.deepEqual(archivedMiss.items, []);
});

test("collectFilterProjects and computeTopicStatusCounts report accurate counts", () => {
  const { projects, unassignedCount } = collectFilterProjects(ACTIVE);
  assert.equal(unassignedCount, 1);
  assert.deepEqual(projects, [
    { id: "p1", name: "clowder-ai", count: 2 },
    { id: "p2", name: "heinote", count: 2 },
  ]);

  const counts = computeTopicStatusCounts(ACTIVE, ARCHIVED);
  assert.deepEqual(counts, {
    working: 1,
    unread: 2,
    needsReply: 2,
    pinned: 1,
    archived: 1,
  });
});
