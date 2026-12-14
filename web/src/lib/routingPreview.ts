import type { Agent, RoutingDecision } from "./api";

export interface RoutingPreviewSummary {
  kind: "explicit" | "steer" | "auto" | "fallback" | "empty";
  targets: Agent[];
  steered: boolean;
  allSelected: boolean;
  mode: "execute" | "ideate";
  shortTag: string;
  tooltip: string;
}

function stripNonMentionText(text: string): string {
  return text
    .replace(/```[\s\S]*?```/g, " ")
    .replace(/`[^`]+`/g, " ")
    .replace(/https?:\/\/\S+/g, " ")
    .replace(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, " ");
}

function isBoundaryBefore(text: string, idx: number): boolean {
  if (idx <= 0) return true;
  const ch = text[idx - 1];
  return !/[\p{L}\p{N}_.]/u.test(ch);
}

function isBoundaryAfter(text: string, idx: number): boolean {
  if (idx >= text.length) return true;
  const ch = text[idx];
  return !/[\p{L}\p{N}_-]/u.test(ch);
}

function hasHashTag(text: string, tag: string): boolean {
  const low = stripNonMentionText(text).toLowerCase();
  const target = `#${tag.toLowerCase()}`;
  let pos = 0;
  while (pos < low.length) {
    const i = low.indexOf(target, pos);
    if (i < 0) return false;
    const after = i + target.length;
    if (isBoundaryBefore(low, i) && isBoundaryAfter(low, after)) {
      return true;
    }
    pos = i + 1;
  }
  return false;
}

interface AliasEntry {
  aliasLower: string;
  agentId: string;
}

function buildAliasTable(availAgents: Agent[]): AliasEntry[] {
  const list: AliasEntry[] = [];
  const seen = new Set<string>();
  for (const a of availAgents) {
    const candidates = [a.name, a.displayName, ...(a.aliases ?? [])];
    for (const raw of candidates) {
      const clean = raw.trim().replace(/^@+/, "");
      if (!clean) continue;
      const low = clean.toLowerCase();
      const key = `${low}\0${a.id}`;
      if (seen.has(key)) continue;
      seen.add(key);
      list.push({ aliasLower: low, agentId: a.id });
    }
  }
  list.sort((a, b) => {
    if (b.aliasLower.length !== a.aliasLower.length) {
      return b.aliasLower.length - a.aliasLower.length;
    }
    return a.aliasLower.localeCompare(b.aliasLower);
  });
  return list;
}

/**
 * Mirrors internal/engine/mention.go ResolveExplicitOrFallback for a new-topic draft
 * (before a topicId exists on the backend).
 */
export function computeDraftRoutingPreview(
  text: string,
  agents: Agent[],
  leadAgentId = "",
): RoutingDecision {
  const availAgents = agents.filter((a) => a.available);
  const availOrder = availAgents.map((a) => a.id);
  const availSet = new Set(availOrder);
  const table = buildAliasTable(availAgents);

  const low = stripNonMentionText(text).toLowerCase();
  const matched: string[] = [];
  const added = new Set<string>();
  const add = (id: string) => {
    if (availSet.has(id) && !added.has(id)) {
      added.add(id);
      matched.push(id);
    }
  };

  for (let i = 0; i < low.length; i++) {
    if (low[i] !== "@" || !isBoundaryBefore(low, i)) continue;
    const rest = low.slice(i + 1);

    let consumed = 0;
    for (const grp of ["all", "全体", "topic", "thread", "本帖", "本话题"]) {
      if (rest.startsWith(grp) && isBoundaryAfter(rest, grp.length)) {
        for (const id of availOrder) add(id);
        consumed = grp.length;
        break;
      }
    }
    if (consumed > 0) {
      i += consumed;
      continue;
    }

    for (const entry of table) {
      if (rest.startsWith(entry.aliasLower) && isBoundaryAfter(rest, entry.aliasLower.length)) {
        add(entry.agentId);
        i += entry.aliasLower.length;
        break;
      }
    }
  }

  const ideateTag = hasHashTag(text, "ideate");
  const executeTag = hasHashTag(text, "execute");
  const critiqueTag = hasHashTag(text, "critique");
  const explicit = matched.length > 0;

  let targetAgentIds = matched;
  let layer = "layer1_explicit";
  let reason = "";

  if (!explicit) {
    layer = "fallback";
    const trimmedLead = leadAgentId.trim();
    if (trimmedLead && availSet.has(trimmedLead)) {
      targetAgentIds = [trimmedLead];
      reason = "默认交给话题统筹";
    } else if (availOrder.length > 0) {
      targetAgentIds = [availOrder[0]];
      reason = "默认交给可用成员";
    } else {
      targetAgentIds = [];
    }
  }

  let mode: "execute" | "ideate" = "execute";
  if (ideateTag) mode = "ideate";
  else if (executeTag) mode = "execute";
  else if (targetAgentIds.length >= 2) mode = "ideate";

  return {
    targetAgentIds,
    mode,
    critique: critiqueTag,
    explicit,
    layer,
    reason,
  };
}

function fallbackShortTag(reason: string | undefined, targetCount: number): string {
  const r = (reason ?? "").trim();
  if (r.includes("统筹")) return "统筹";
  if (r.includes("上次")) return "上次";
  if (r.includes("最近")) return "最近";
  if (r.includes("#ideate") || targetCount >= 2) return "并行";
  return "默认";
}

export function summarizeRoutingPreview(
  preview: RoutingDecision | null | undefined,
  agents: Agent[],
): RoutingPreviewSummary {
  if (!preview) {
    return {
      kind: "empty",
      targets: [],
      steered: false,
      allSelected: false,
      mode: "execute",
      shortTag: "",
      tooltip: "选择要呼叫的成员",
    };
  }

  const availAgents = agents.filter((a) => a.available);
  const agentMap = new Map(agents.map((a) => [a.id, a]));
  const targets = (preview.targetAgentIds ?? [])
    .map((id) => agentMap.get(id))
    .filter((a): a is Agent => Boolean(a));
  const steered = (preview.steeredAgentIds?.length ?? 0) > 0;
  const mode: "execute" | "ideate" = preview.mode === "ideate" ? "ideate" : "execute";
  const allSelected =
    preview.explicit && availAgents.length > 1 && targets.length === availAgents.length;
  const names = targets.map((a) => a.displayName).join("、");

  if (preview.explicit && targets.length > 0) {
    let shortTag = "";
    if (steered) {
      shortTag = "插话";
    } else if (targets.length >= 2) {
      shortTag = mode === "execute" ? "串行" : "并行";
    }
    const detail = steered
      ? `将实时插话给 ${names}`
      : allSelected
        ? `已呼叫全体成员（${mode === "execute" ? "串行" : "并行"}）`
        : targets.length >= 2
          ? `已呼叫 ${names}（${mode === "execute" ? "串行" : "并行"}）`
          : `已呼叫 ${names}`;
    return {
      kind: "explicit",
      targets,
      steered,
      allSelected,
      mode,
      shortTag,
      tooltip: `${detail} · 点击调整成员`,
    };
  }

  if (preview.layer === "layer1_steer" && targets.length > 0) {
    return {
      kind: "steer",
      targets,
      steered: true,
      allSelected: false,
      mode,
      shortTag: "",
      tooltip: `将实时插话给正在干活的 ${names} · 点击可改 @ 其他成员`,
    };
  }

  if (preview.layer === "layer2_decision_api") {
    return {
      kind: "auto",
      targets: [],
      steered: false,
      allSelected: false,
      mode,
      shortTag: "",
      tooltip: `${preview.reason || "发送后由 Decision API 自动判定"} · 点击可手动 @ 指定成员`,
    };
  }

  if (targets.length > 0) {
    const shortTag = fallbackShortTag(preview.reason, targets.length);
    const baseReason = preview.reason?.trim() || `默认发给 ${names}`;
    return {
      kind: "fallback",
      targets,
      steered: false,
      allSelected: false,
      mode,
      shortTag,
      tooltip: `将发给 ${names}（${baseReason}）· 点击切换或 @ 指定成员`,
    };
  }

  return {
    kind: "empty",
    targets: [],
    steered: false,
    allSelected: false,
    mode,
    shortTag: "",
    tooltip: preview.reason || "选择要呼叫的成员",
  };
}
