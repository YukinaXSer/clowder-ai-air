import type { Approval, Topic } from "./api";

export interface InboxPendingEntry {
  key: string;
  kind: "action" | "decision" | "ping" | "error";
  topicId: string;
  topicTitle: string;
  focusMessageId?: string;
  agentId?: string;
  title: string;
  badgeLabel: string;
  timestamp: string;
  approval?: Approval;
  topic?: Topic;
}

/**
 * Merges pending structured approvals with non-archived `needs_reply` / `error` topics.
 * Topics that already have a pending approval are not duplicated as generic `ping` rows,
 * while explicit `error` topics always remain surfaced.
 */
export function buildInboxPendingEntries(
  pendingApprovals: Approval[],
  topics: Topic[],
): InboxPendingEntry[] {
  const entries: InboxPendingEntry[] = [];
  const topicsWithPendingApprovals = new Set<string>();

  for (const a of pendingApprovals) {
    if (a.status !== "pending") continue;
    topicsWithPendingApprovals.add(a.topicId);
    entries.push({
      key: `apr:${a.id}`,
      kind: a.kind === "decision" ? "decision" : "action",
      topicId: a.topicId,
      topicTitle: a.topicTitle || "未命名话题",
      focusMessageId: a.cardMessageId || a.sourceMessageId || undefined,
      agentId: a.agentId || undefined,
      title: a.title,
      badgeLabel: a.actionLabel || (a.kind === "decision" ? "方案拍板" : "系统审批"),
      timestamp: a.createdAt,
      approval: a,
    });
  }

  for (const tp of topics) {
    if (tp.archived) continue;
    if (tp.status === "error") {
      entries.push({
        key: `err:${tp.id}`,
        kind: "error",
        topicId: tp.id,
        topicTitle: tp.title || "未命名话题",
        agentId: tp.leadAgentId || undefined,
        title: tp.statusNote || tp.needsReplyNote || "话题运行异常，需要处理",
        badgeLabel: "出错",
        timestamp: tp.updatedAt,
        topic: tp,
      });
    } else if (tp.status === "needs_reply" && !topicsWithPendingApprovals.has(tp.id)) {
      entries.push({
        key: `ping:${tp.id}`,
        kind: "ping",
        topicId: tp.id,
        topicTitle: tp.title || "未命名话题",
        agentId: tp.leadAgentId || undefined,
        title: tp.needsReplyNote || tp.statusNote || "需要你回复",
        badgeLabel: "@ 我",
        timestamp: tp.updatedAt,
        topic: tp,
      });
    }
  }

  entries.sort((a, b) => Date.parse(b.timestamp || "") - Date.parse(a.timestamp || ""));
  return entries;
}
