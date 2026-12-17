import type { Topic, TopicRelation } from "./api";

export const MAX_VISUAL_TREE_DEPTH = 3;

export function normalizeTagPath(raw: string): string {
  const trimmed = raw
    .trim()
    .replace(/^[#\s]+/, "")
    .replace(/\\/g, "/");
  if (!trimmed) return "";
  const parts = trimmed
    .split("/")
    .map((seg) => seg.trim().replace(/^#+/, "").replace(/\s+/g, " "))
    .filter(Boolean)
    .slice(0, 8);
  return parts.join("/");
}

export function tagAncestors(tag: string): string[] {
  const norm = normalizeTagPath(tag);
  if (!norm) return [];
  const parts = norm.split("/");
  if (parts.length <= 1) return [];
  const out: string[] = [];
  for (let i = 1; i < parts.length; i++) {
    out.push(parts.slice(0, i).join("/"));
  }
  return out;
}

export function tagMatchesPrefix(tag: string, prefix: string): boolean {
  const t = normalizeTagPath(tag);
  const p = normalizeTagPath(prefix);
  if (!t || !p) return false;
  return t === p || t.startsWith(`${p}/`);
}

export interface TagTreeNode {
  name: string;
  path: string;
  directTopics: Topic[];
  children: TagTreeNode[];
  allTopicIds: Set<string>;
}

export interface SidebarTagRow {
  key: string;
  kind: "topic" | "group";
  depth: number;
  visualDepth: number;
  tagPath: string;
  groupName?: string;
  topic?: Topic;
  hasChildren: boolean;
  collapsed: boolean;
  descendantCount: number;
  descendantWorking: boolean;
  descendantUrgent: boolean;
  descendantUnread: number;
}

export interface BuiltSidebarTree {
  hasTaggedTopics: boolean;
  rows: SidebarTagRow[];
  untaggedTopics: Topic[];
}

export function buildTagPrefixTree(topics: Topic[]): TagTreeNode {
  const root: TagTreeNode & { childMap: Map<string, TagTreeNode & { childMap: Map<string, any> }> } =
    {
      name: "",
      path: "",
      directTopics: [],
      children: [],
      allTopicIds: new Set<string>(),
      childMap: new Map(),
    };

  for (const t of topics) {
    const tags = Array.isArray(t.tags) ? t.tags : [];
    for (const raw of tags) {
      const clean = normalizeTagPath(raw);
      if (!clean) continue;
      const parts = clean.split("/");
      let node = root;
      let curPath = "";
      for (let i = 0; i < parts.length; i++) {
        const seg = parts[i];
        curPath = curPath ? `${curPath}/${seg}` : seg;
        let next = node.childMap.get(seg);
        if (!next) {
          next = {
            name: seg,
            path: curPath,
            directTopics: [],
            children: [],
            allTopicIds: new Set<string>(),
            childMap: new Map(),
          };
          node.childMap.set(seg, next);
          node.children.push(next);
        }
        node = next;
        node.allTopicIds.add(t.id);
        if (i === parts.length - 1) {
          if (!node.directTopics.some((existing) => existing.id === t.id)) {
            node.directTopics.push(t);
          }
        }
      }
    }
  }
  return root;
}

/**
 * Refined-B sidebar tree builder:
 * - Underlying model is 100% flomo multi-level tags (supporting multi-mount & virtual groups).
 * - Whenever a tag path has EXACTLY 1 direct topic, that topic row itself acts as the
 *   collapsible parent node (eliminating double "folder + same-name topic" clutter).
 * - When a tag path has 0 or >=2 direct topics, it renders a quiet borderless group row.
 * - Untagged topics stay flat below, untouched.
 */
export function buildSidebarTreeRows(
  topics: Topic[],
  collapsedPaths: Record<string, boolean>,
  activeTopicId?: string | null,
): BuiltSidebarTree {
  const byId = new Map<string, Topic>();
  const untaggedTopics: Topic[] = [];
  let hasTaggedTopics = false;

  for (const t of topics) {
    byId.set(t.id, t);
    if (Array.isArray(t.tags) && t.tags.some((tg) => normalizeTagPath(tg) !== "")) {
      hasTaggedTopics = true;
    } else {
      untaggedTopics.push(t);
    }
  }

  if (!hasTaggedTopics) {
    return { hasTaggedTopics: false, rows: [], untaggedTopics: topics };
  }

  const root = buildTagPrefixTree(topics);
  const rows: SidebarTagRow[] = [];

  const computeAgg = (node: TagTreeNode, excludeTopicId?: string) => {
    let working = false;
    let urgent = false;
    let unread = 0;
    let count = 0;
    for (const id of node.allTopicIds) {
      if (excludeTopicId && id === excludeTopicId) continue;
      const tp = byId.get(id);
      if (!tp) continue;
      count++;
      if (tp.status === "working") working = true;
      if (tp.status === "needs_reply" || tp.status === "error") urgent = true;
      if (!tp.archived && tp.id !== activeTopicId) {
        unread += tp.unreadCount ?? 0;
      }
    }
    return { count, working, urgent, unread };
  };

  const walk = (node: TagTreeNode, depth: number) => {
    for (const child of node.children) {
      const visualDepth = Math.min(depth, MAX_VISUAL_TREE_DEPTH);
      const isCol = Boolean(collapsedPaths[child.path]);
      const hasSubTags = child.children.length > 0;

      if (child.directTopics.length === 1) {
        // Refined-B auto-merge: single direct topic absorbs the tag node cleanly.
        const mergedTopic = child.directTopics[0];
        const agg = computeAgg(child, mergedTopic.id);
        rows.push({
          key: `topic:${child.path}:${mergedTopic.id}`,
          kind: "topic",
          depth,
          visualDepth,
          tagPath: child.path,
          topic: mergedTopic,
          hasChildren: hasSubTags,
          collapsed: isCol,
          descendantCount: agg.count,
          descendantWorking: agg.working,
          descendantUrgent: agg.urgent,
          descendantUnread: agg.unread,
        });
        if (hasSubTags && !isCol) {
          walk(child, depth + 1);
        }
      } else {
        // Pure virtual group (0 direct) or multi-sibling group (>=2 direct).
        const agg = computeAgg(child);
        const hasInside = hasSubTags || child.directTopics.length > 0;
        rows.push({
          key: `group:${child.path}`,
          kind: "group",
          depth,
          visualDepth,
          tagPath: child.path,
          groupName: child.name,
          hasChildren: hasInside,
          collapsed: isCol,
          descendantCount: agg.count,
          descendantWorking: agg.working,
          descendantUrgent: agg.urgent,
          descendantUnread: agg.unread,
        });
        if (!isCol) {
          const tDepth = depth + 1;
          const tVisual = Math.min(tDepth, MAX_VISUAL_TREE_DEPTH);
          for (const t of child.directTopics) {
            rows.push({
              key: `topic:${child.path}:${t.id}`,
              kind: "topic",
              depth: tDepth,
              visualDepth: tVisual,
              tagPath: child.path,
              topic: t,
              hasChildren: false,
              collapsed: false,
              descendantCount: 0,
              descendantWorking: false,
              descendantUrgent: false,
              descendantUnread: 0,
            });
          }
          walk(child, depth + 1);
        }
      }
    }
  };

  walk(root, 0);
  return { hasTaggedTopics: true, rows, untaggedTopics };
}

/**
 * Computes parent / child / sibling topic relations via multi-level tag paths + spawn provenance.
 * Priority when multiple rules match: parent > child > sibling.
 */
export function computeTopicRelations(cur: Topic, allTopics: Topic[]): TopicRelation[] {
  const rank = (r: TopicRelation["role"]) => (r === "parent" ? 3 : r === "child" ? 2 : 1);
  const best = new Map<string, TopicRelation>();

  const record = (other: Topic, role: TopicRelation["role"], tag?: string) => {
    if (other.id === cur.id || other.archived) return;
    const prev = best.get(other.id);
    if (prev && rank(prev.role) >= rank(role)) return;
    best.set(other.id, { topic: other, role, tag });
  };

  const myTags = (cur.tags ?? []).map(normalizeTagPath).filter(Boolean);

  for (const other of allTopics) {
    if (other.id === cur.id || other.archived) continue;
    if (cur.sourceTopicId && other.id === cur.sourceTopicId) {
      record(other, "parent", other.tags?.[0]);
    }
    if (other.sourceTopicId && other.sourceTopicId === cur.id) {
      record(other, "child", other.tags?.[0]);
    }
    const otherTags = (other.tags ?? []).map(normalizeTagPath).filter(Boolean);
    for (const mt of myTags) {
      const ancs = tagAncestors(mt);
      const ancSet = new Set(ancs);
      const parentPrefix = ancs.length > 0 ? ancs[ancs.length - 1] : "";
      for (const ot of otherTags) {
        if (ancSet.has(ot)) {
          record(other, "parent", ot);
        } else if (ot.startsWith(`${mt}/`)) {
          record(other, "child", ot);
        } else if (
          ot === mt ||
          (parentPrefix && ot.startsWith(`${parentPrefix}/`) && !ot.startsWith(`${mt}/`))
        ) {
          record(other, "sibling", ot);
        }
      }
    }
  }

  const parents: TopicRelation[] = [];
  const children: TopicRelation[] = [];
  const siblings: TopicRelation[] = [];
  for (const other of allTopics) {
    const rel = best.get(other.id);
    if (!rel) continue;
    if (rel.role === "parent") parents.push(rel);
    else if (rel.role === "child") children.push(rel);
    else siblings.push(rel);
  }
  return [...parents, ...children, ...siblings];
}

export function collectAllTagPaths(topics: Topic[]): string[] {
  const set = new Set<string>();
  for (const t of topics) {
    for (const raw of t.tags ?? []) {
      const norm = normalizeTagPath(raw);
      if (!norm) continue;
      set.add(norm);
      for (const anc of tagAncestors(norm)) {
        set.add(anc);
      }
    }
  }
  return Array.from(set).sort((a, b) => a.localeCompare(b, "zh-CN"));
}

/**
 * Returns all tag paths (including ancestor prefixes) that need to be expanded
 * so that topicId becomes visible in the sidebar tree.
 */
export function ancestorTagPathsForTopic(topic: Topic): string[] {
  const out = new Set<string>();
  for (const raw of topic.tags ?? []) {
    const norm = normalizeTagPath(raw);
    if (!norm) continue;
    for (const anc of tagAncestors(norm)) {
      out.add(anc);
    }
    out.add(norm);
  }
  return Array.from(out);
}
