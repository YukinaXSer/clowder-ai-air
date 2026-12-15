import type { Agent } from "./api";

export interface MemberSavePayload {
  name: string;
  displayName: string;
  avatar: string;
  color: string;
  adapter: Agent["adapter"];
  accountId: string;
  model: string;
  reasoningEffort: string;
  aliases: string[];
  available: boolean;
}

export function deriveMentionHandle(displayName: string): string {
  return displayName.trim().replace(/\s+/g, "-");
}

export function parseMemberAliases(aliasesText: string): string[] {
  return aliasesText
    .split(/[,，\s]+/)
    .map((s) => s.trim().replace(/^@/, ""))
    .filter(Boolean);
}

export function buildMemberUpdatePayload(
  draft: Agent,
  aliasesText: string,
): { ok: true; payload: MemberSavePayload } | { ok: false; error: string } {
  const displayName = draft.displayName.trim();
  const rawName = draft.name.trim();
  if (!displayName && !rawName) {
    return { ok: false, error: "请填写成员名称" };
  }
  const name = rawName || deriveMentionHandle(displayName);
  return {
    ok: true,
    payload: {
      name,
      displayName: displayName || name,
      avatar: draft.avatar,
      color: draft.color,
      adapter: draft.adapter,
      accountId: (draft.accountId ?? "").trim(),
      model: draft.model,
      reasoningEffort: draft.reasoningEffort ?? "",
      aliases: parseMemberAliases(aliasesText),
      available: draft.available,
    },
  };
}

export function hasMemberChanges(payload: MemberSavePayload, saved: Agent): boolean {
  if (
    payload.displayName !== saved.displayName ||
    payload.name !== saved.name ||
    payload.avatar !== saved.avatar ||
    payload.color !== saved.color ||
    payload.adapter !== saved.adapter ||
    payload.accountId !== (saved.accountId ?? "") ||
    payload.model !== saved.model ||
    payload.reasoningEffort !== (saved.reasoningEffort ?? "") ||
    payload.available !== saved.available
  ) {
    return true;
  }
  if (payload.aliases.length !== saved.aliases.length) {
    return true;
  }
  return payload.aliases.some((alias, idx) => alias !== saved.aliases[idx]);
}
