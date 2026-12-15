import type { Topic } from "./api";

export type TopicStatusFilter =
  | ""
  | "working"
  | "unread"
  | "needs_reply"
  | "pinned"
  | "archived";

export const NO_PROJECT_FILTER = "__none__";

export interface TopicFilterState {
  status: TopicStatusFilter;
  projectIds: string[];
  agentIds: string[];
}

export const EMPTY_TOPIC_FILTER: TopicFilterState = {
  status: "",
  projectIds: [],
  agentIds: [],
};

export interface FilterProjectOption {
  id: string;
  name: string;
  count: number;
}

export function hasActiveTopicFilter(filter: TopicFilterState): boolean {
  return (
    filter.status !== "" ||
    filter.projectIds.length > 0 ||
    filter.agentIds.length > 0
  );
}

export function getTopicAgentIds(topic: Topic): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const add = (id?: string) => {
    const trimmed = (id ?? "").trim();
    if (!trimmed || seen.has(trimmed)) return;
    seen.add(trimmed);
    out.push(trimmed);
  };
  if (Array.isArray(topic.participantAgentIds)) {
    for (const id of topic.participantAgentIds) add(id);
  }
  add(topic.leadAgentId);
  if (Array.isArray(topic.preferredAgentIds)) {
    for (const id of topic.preferredAgentIds) add(id);
  }
  return out;
}

export function matchesTopicQuery(topic: Topic, rawQuery: string): boolean {
  const q = rawQuery.trim().toLowerCase();
  if (!q) return true;
  if (topic.title.toLowerCase().includes(q)) return true;
  if ((topic.statusNote ?? "").toLowerCase().includes(q)) return true;
  if ((topic.needsReplyNote ?? "").toLowerCase().includes(q)) return true;
  return topic.projects.some((p) => p.name.toLowerCase().includes(q));
}

export function filterTopics(
  activeTopics: Topic[],
  archivedTopics: Topic[],
  query: string,
  filter: TopicFilterState,
): { pool: Topic[]; items: Topic[] } {
  const pool = filter.status === "archived" ? archivedTopics : activeTopics;
  const items = pool.filter((t) => {
    if (!matchesTopicQuery(t, query)) return false;

    if (filter.status === "working" && t.status !== "working") return false;
    if (filter.status === "unread" && (t.unreadCount ?? 0) <= 0) return false;
    if (
      filter.status === "needs_reply" &&
      t.status !== "needs_reply" &&
      t.status !== "error"
    ) {
      return false;
    }
    if (filter.status === "pinned" && !t.pinned) return false;

    if (filter.projectIds.length > 0) {
      const matchedProject = filter.projectIds.some((pid) =>
        pid === NO_PROJECT_FILTER
          ? t.projects.length === 0
          : t.projects.some((p) => p.id === pid),
      );
      if (!matchedProject) return false;
    }

    if (filter.agentIds.length > 0) {
      const topicAgents = getTopicAgentIds(t);
      const matchedAgent = filter.agentIds.some((aid) =>
        topicAgents.includes(aid),
      );
      if (!matchedAgent) return false;
    }

    return true;
  });

  return { pool, items };
}

export function collectFilterProjects(pool: Topic[]): {
  projects: FilterProjectOption[];
  unassignedCount: number;
} {
  const counts = new Map<string, FilterProjectOption>();
  let unassignedCount = 0;

  for (const t of pool) {
    if (t.projects.length === 0) {
      unassignedCount++;
      continue;
    }
    const seenInTopic = new Set<string>();
    for (const p of t.projects) {
      if (seenInTopic.has(p.id)) continue;
      seenInTopic.add(p.id);
      const existing = counts.get(p.id);
      if (existing) {
        existing.count++;
      } else {
        counts.set(p.id, { id: p.id, name: p.name, count: 1 });
      }
    }
  }

  const projects = Array.from(counts.values()).sort((a, b) => {
    if (b.count !== a.count) return b.count - a.count;
    return a.name.localeCompare(b.name);
  });

  return { projects, unassignedCount };
}

export function computeTopicStatusCounts(
  activeTopics: Topic[],
  archivedTopics: Topic[],
) {
  let working = 0;
  let unread = 0;
  let needsReply = 0;
  let pinned = 0;

  for (const t of activeTopics) {
    if (t.status === "working") working++;
    if ((t.unreadCount ?? 0) > 0) unread++;
    if (t.status === "needs_reply" || t.status === "error") needsReply++;
    if (t.pinned) pinned++;
  }

  return {
    working,
    unread,
    needsReply,
    pinned,
    archived: archivedTopics.length,
  };
}
