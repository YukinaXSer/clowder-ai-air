import { groupCatToAgent, type Agent, type CatGroupView } from "./api.ts";

export const GROUP_REMOTE_CAT_ID_PREFIX = "group-cat:";

export function isGroupRemoteCatAgent(agent: Pick<Agent, "id">): boolean {
  return agent.id.startsWith(GROUP_REMOTE_CAT_ID_PREFIX);
}

/**
 * Builds the scoped Agent list for a Cat Group composer:
 * - Includes ONLY local agents explicitly brought into this group (`group.myCatIds`).
 * - Includes remote group members' exposed cats using `@owner/cat` handles (with `customName: true`
 *   so they never hijack local preset aliases).
 * - Adds `@owner/cat` & `@owner·cat` aliases so both topbar clicks and manual `@` completion
 *   stay 100% aligned with backend `ParseGroupMentions`.
 */
export function buildGroupComposerAgents(
  group: CatGroupView,
  myDeviceId: string,
  localAgents: readonly Agent[],
): Agent[] {
  const myCatSet = new Set(group.myCatIds.map((id) => id.trim()).filter(Boolean));
  const localById = new Map(localAgents.map((a) => [a.id, a]));

  // Count cat names across all group members to detect cross-member ambiguity.
  const catFreq = new Map<string, number>();
  const countName = (raw: string) => {
    const key = raw.trim().toLowerCase();
    if (!key) return;
    catFreq.set(key, (catFreq.get(key) ?? 0) + 1);
  };

  const myMember = group.members.find((m) => m.deviceId === myDeviceId);
  const myOwner = (myMember?.displayName || "").trim();

  const localIncluded: Agent[] = [];
  for (const ag of localAgents) {
    if (!myCatSet.has(ag.id)) continue;
    localIncluded.push(ag);
    countName(ag.displayName || ag.name);
  }

  for (const m of group.members) {
    if (m.deviceId === myDeviceId) continue;
    for (const c of m.cats) {
      countName(c.name);
    }
  }

  const out: Agent[] = [];

  for (const ag of localIncluded) {
    const displayName = (ag.displayName || ag.name).trim();
    const isUnique = (catFreq.get(displayName.toLowerCase()) ?? 0) <= 1;
    const ownerSlash = myOwner ? `${myOwner}/${displayName}` : "";
    const ownerDot = myOwner ? `${myOwner}·${displayName}` : "";
    const aliases = new Set<string>(ag.aliases ?? []);
    if (ownerSlash) aliases.add(ownerSlash);
    if (ownerDot) aliases.add(ownerDot);
    if (isUnique && displayName) {
      aliases.add(displayName);
      if (displayName.includes(" ")) aliases.add(displayName.replace(/\s+/g, "-"));
    }
    const handle = !isUnique && ownerSlash ? ownerSlash : ag.name || displayName;
    out.push({
      ...ag,
      name: handle,
      displayName: !isUnique && myOwner ? `${myOwner} · ${displayName}` : ag.displayName,
      aliases: Array.from(aliases),
    });
  }

  for (const m of group.members) {
    if (m.deviceId === myDeviceId) continue;
    const owner = (m.displayName || m.deviceId.slice(0, 8)).trim();
    for (const c of m.cats) {
      const catName = c.name.trim();
      if (!catName) continue;
      // Avoid accidental duplicate if a remote cat somehow mirrors a local ID.
      const base = groupCatToAgent(c);
      const isUnique = (catFreq.get(catName.toLowerCase()) ?? 0) <= 1;
      const handle = owner ? `${owner}/${catName}` : catName;
      const aliases: string[] = [];
      if (owner) aliases.push(`${owner}·${catName}`);
      if (isUnique) {
        aliases.push(catName);
        if (catName.includes(" ")) aliases.push(catName.replace(/\s+/g, "-"));
      }
      const remoteId = `${GROUP_REMOTE_CAT_ID_PREFIX}${m.deviceId}:${c.id || catName}`;
      if (localById.has(remoteId)) continue;
      out.push({
        ...base,
        id: remoteId,
        name: handle,
        displayName: owner ? `${owner} · ${catName}` : catName,
        customName: true,
        aliases,
      });
    }
  }

  return out;
}
