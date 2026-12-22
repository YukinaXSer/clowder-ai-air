import { Plus, Users } from "lucide-react";
import {
  groupCatToAgent,
  type CatGroupView,
  type Topic,
} from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { AVATAR_SIZE, AgentAvatar } from "../../ui/AgentAvatar";
import { WorkingIndicator } from "../../ui/WorkingIndicator";
import "./SidebarCatGroups.css";

interface SidebarCatGroupsSectionProps {
  groups: CatGroupView[];
  topicsById: Map<string, Topic>;
  activeTopicId: string | null;
  isTopicSelectionAllowed: boolean;
  onSelectTopic: (topicId: string) => void;
  onOpenCreateGroup: () => void;
}

export function SidebarCatGroupsSection({
  groups,
  topicsById,
  activeTopicId,
  isTopicSelectionAllowed,
  onSelectTopic,
  onOpenCreateGroup,
}: SidebarCatGroupsSectionProps) {
  const { L } = useI18n();

  return (
    <div className="sb-section sb-groups-section">
      <div className="sb-section-head">
        <span className="sb-section-head-left">
          <span className="sb-section-head-title">{L("猫猫群", "Cat Groups")}</span>
          {groups.length > 0 && <span className="sb-count">{groups.length}</span>}
        </span>
        <span className="sb-section-head-right">
          <button
            type="button"
            className="sb-filter-btn"
            title={L("拉一个猫猫群", "Start a Cat Group")}
            aria-label={L("拉一个猫猫群", "Start a Cat Group")}
            onClick={onOpenCreateGroup}
          >
            <Plus size={13.5} strokeWidth={2} />
          </button>
        </span>
      </div>

      {groups.length === 0 ? (
        <button
          type="button"
          className="sb-group-empty-row"
          onClick={onOpenCreateGroup}
        >
          <Users size={13.5} strokeWidth={1.8} />
          <span>{L("拉个猫猫群一起聊…", "Start a Cat Group…")}</span>
        </button>
      ) : (
        groups.map((g) => {
          const tp = g.topicId ? topicsById.get(g.topicId) : undefined;
          const isSelected = Boolean(isTopicSelectionAllowed && g.topicId && activeTopicId === g.topicId);
          const unread = tp?.unreadCount ?? 0;
          const isWorking = Boolean((g.working && g.working.length > 0) || tp?.status === "working");
          const cats = g.members.flatMap((m) => m.cats).slice(0, 2);
          return (
            <button
              key={g.id}
              type="button"
              className={`topic-row is-compact sb-group-row${isSelected ? " is-selected" : ""}${unread > 0 ? " has-unread" : ""}`}
              onClick={() => {
                if (g.topicId) onSelectTopic(g.topicId);
              }}
              title={L(
                `${g.name} · ${g.members.length} 人`,
                `${g.name} · ${g.members.length} members`,
              )}
            >
              <span className="sb-group-row-inner">
                {isWorking ? (
                  <span className="sb-group-working-wrap">
                    <WorkingIndicator size={12} />
                  </span>
                ) : cats.length > 0 ? (
                  <span className="sb-group-avas">
                    {cats.map((c) => (
                      <span key={c.id || c.name}>
                        <AgentAvatar agent={groupCatToAgent(c)} size={AVATAR_SIZE.chip} />
                      </span>
                    ))}
                  </span>
                ) : (
                  <Users size={13.5} strokeWidth={1.8} className="sb-group-fallback-ico" />
                )}
                <span className="sb-group-name">{g.name}</span>
                {unread > 0 ? (
                  <span className="sb-group-unread">{unread > 99 ? "99+" : unread}</span>
                ) : (
                  <span className="sb-count">{g.members.length}</span>
                )}
              </span>
            </button>
          );
        })
      )}
    </div>
  );
}
