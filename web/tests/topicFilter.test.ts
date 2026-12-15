import assert from "node:assert/strict";
import test from "node:test";
import type { Topic } from "../src/lib/api.ts";
import {
  applyMainTopicOrder,
  collectFilterProjects,
  compareTopics,
  computeTopicStatusCounts,
  EMPTY_TOPIC_FILTER,
  filterTopics,
  getTopicAgentIds,
  hasActiveTopicFilter,
  moveTopicInMainList,
  NO_PROJECT_FILTER,
  upsertActiveTopic,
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
    sortOrder: overrides.sortOrder,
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

test("topic drag reorder helpers preserve pinned groups, urgent slots, and deterministic sorting", () => {
  const p1 = makeTopic({ id: "p1", pinned: true, sortOrder: 1 });
  const p2 = makeTopic({ id: "p2", pinned: true, sortOrder: 2 });
  const u1 = makeTopic({ id: "u1", pinned: false, sortOrder: 3 });
  const u2 = makeTopic({ id: "u2", pinned: false, sortOrder: 4 });
  const u3 = makeTopic({ id: "u3", pinned: false, sortOrder: 5 });
  const mainList = [p1, p2, u1, u2, u3];

  // Adjacent slots are no-ops.
  assert.equal(moveTopicInMainList(mainList, 2, 2), null);
  assert.equal(moveTopicInMainList(mainList, 2, 3), null);

  // Dragging unpinned u3 up above p1 clamps to start of unpinned group (slot 2).
  const clampedUp = moveTopicInMainList(mainList, 4, 0);
  assert.deepEqual(
    clampedUp?.map((t) => t.id),
    ["p1", "p2", "u3", "u1", "u2"],
  );

  // Dragging pinned p1 down past unpinned clamps to end of pinned group (slot 2).
  const clampedDown = moveTopicInMainList(mainList, 0, 5);
  assert.deepEqual(
    clampedDown?.map((t) => t.id),
    ["p2", "p1", "u1", "u2", "u3"],
  );

  // Dragging u1 down after u2 (slot 4) places u1 between u2 and u3.
  const movedDown = moveTopicInMainList(mainList, 2, 4);
  assert.deepEqual(
    movedDown?.map((t) => t.id),
    ["p1", "p2", "u2", "u1", "u3"],
  );

  // applyMainTopicOrder keeps urgent topics in their relative slots.
  const urg1 = makeTopic({ id: "urg1", status: "needs_reply", sortOrder: 1 });
  const urg2 = makeTopic({ id: "urg2", status: "error", sortOrder: 4 });
  const all = [urg1, u1, u2, urg2, u3];
  assert.deepEqual(applyMainTopicOrder(all, ["u3", "u1", "u2"]), [
    "urg1",
    "u3",
    "u1",
    "urg2",
    "u2",
  ]);

  // compareTopics & upsertActiveTopic honor pinned -> sortOrder -> updatedAt DESC.
  const newer = makeTopic({
    id: "u2",
    pinned: false,
    sortOrder: 4,
    updatedAt: "2026-12-15T12:00:00Z",
  });
  const afterUpdate = upsertActiveTopic([u1, u2, u3], newer);
  assert.deepEqual(
    afterUpdate.map((t) => t.id),
    ["u1", "u2", "u3"],
  );
  const newestCreated = makeTopic({ id: "u0", pinned: false, sortOrder: -1 });
  assert.deepEqual(
    upsertActiveTopic(afterUpdate, newestCreated).map((t) => t.id),
    ["u0", "u1", "u2", "u3"],
  );
  assert.ok(compareTopics(p1, newestCreated) < 0);
});
