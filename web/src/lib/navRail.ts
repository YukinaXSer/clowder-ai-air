/**
 * Determines whether the top-level Shared DB ("共享库" / "Shared DB") navigation
 * button should be rendered in the left NavRail.
 *
 * Plan A (Issue #60): hide the primary nav entry by default when the shared
 * workspace has no tables, while keeping it visible if the user is currently
 * viewing DataView so the active destination never vanishes mid-session.
 */
export function shouldShowDataNav(
  dataCount = 0,
  dataActive = false,
): boolean {
  return dataCount > 0 || dataActive;
}

export interface FriendsNavStatus {
  friendsCount?: number;
  friendsOnlineCount?: number;
  friendsPendingCount?: number;
}

/**
 * Determines whether the Cat Friends NavRail icon should show its top-right
 * notification dot.
 *
 * Issue #249: only actionable/consumable events (pending friend requests)
 * trigger a navigation badge; persistent online presence stays in the hover
 * tooltip and inside the Friends view rather than a permanent dot.
 */
export function shouldShowFriendsNavDot(
  status: Pick<FriendsNavStatus, "friendsPendingCount" | "friendsOnlineCount">,
): boolean {
  return (status.friendsPendingCount ?? 0) > 0;
}

export function buildFriendsNavTitle(
  status: FriendsNavStatus,
  isEn: boolean,
): string {
  const friendsCount = status.friendsCount ?? 0;
  const friendsOnlineCount = status.friendsOnlineCount ?? 0;
  const friendsPendingCount = status.friendsPendingCount ?? 0;

  return isEn
    ? friendsPendingCount > 0
      ? `Cat Friends · ${friendsPendingCount} pending request${friendsPendingCount > 1 ? "s" : ""}`
      : friendsOnlineCount > 0
        ? `Cat Friends · ${friendsOnlineCount}/${friendsCount} online`
        : friendsCount > 0
          ? `Cat Friends · ${friendsCount}`
          : "Cat Friends"
    : friendsPendingCount > 0
      ? `猫猫好友 · ${friendsPendingCount} 条待同意申请`
      : friendsOnlineCount > 0
        ? `猫猫好友 · ${friendsOnlineCount}/${friendsCount} 在线`
        : friendsCount > 0
          ? `猫猫好友 · ${friendsCount}`
          : "猫猫好友（跨机互联与联系人清单）";
}
