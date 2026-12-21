function normalizeInlineLabel(value: string): string {
  return value.replace(/\s+/g, " ").trim();
}

export interface CompanionSidebarStatusInput {
  organizing?: boolean;
  working?: boolean;
  pendingLoops: number;
  unread?: boolean;
  isEn: boolean;
}

export function buildCompanionSidebarStatus({
  organizing,
  working,
  pendingLoops,
  unread,
  isEn,
}: CompanionSidebarStatusInput): string {
  if (organizing) {
    return isEn ? "Organizing memories…" : "正在整理记忆…";
  }
  if (working) {
    return isEn ? "Working…" : "回复中…";
  }
  if (pendingLoops > 0) {
    return isEn ? `${pendingLoops} follow-ups pending` : `${pendingLoops} 条挂念待跟进`;
  }
  if (unread) {
    return isEn ? "Unread messages" : "有未读消息";
  }
  return isEn ? "Living memory & follow-ups" : "活记忆与主动挂念";
}

export function buildCompanionSidebarTooltip({
  displayName,
  statusText,
  isEn,
}: {
  displayName?: string | null;
  statusText?: string;
  isEn: boolean;
}): string {
  const title = isEn ? "Daily" : "日常";
  const cleanName = normalizeInlineLabel(displayName ?? "");
  if (!cleanName) {
    return isEn
      ? `${title}\nNo Main Cat yet · Set up a member to start`
      : `${title}\n尚未配置主猫 · 点击去配置添加成员`;
  }
  const cleanStatus = normalizeInlineLabel(statusText ?? "") || (isEn ? "Living memory & follow-ups" : "活记忆与主动挂念");
  return isEn
    ? `${title}\nMain Cat: ${cleanName} · ${cleanStatus}`
    : `${title}\n主猫：${cleanName} · ${cleanStatus}`;
}

export function buildCompanionTopbarTooltip(displayName: string, isEn: boolean): string {
  const cleanName = normalizeInlineLabel(displayName) || (isEn ? "Main Cat" : "主猫");
  return isEn
    ? `Main Cat: ${cleanName}\nClick to switch daily Main Cat`
    : `主猫：${cleanName}\n点击切换日常主猫`;
}
