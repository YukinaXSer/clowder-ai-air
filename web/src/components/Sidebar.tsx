import { Inbox, Plus } from "lucide-react";
import { type RefObject, useCallback, useMemo, useRef, useState } from "react";
import type { Agent, CompanionSnapshot, GroupResult, Project, Topic } from "../lib/api";
import { useI18n } from "../lib/i18n";
import {
  DEFAULT_NEW_TOPIC_BUTTON_POSITION,
  type NewTopicButtonPosition,
} from "../lib/newTopicPrefs";
import { getStyleCopy, useUIStyle } from "../lib/uiStyle";
import { AVATAR_SIZE, AgentAvatar } from "./AgentAvatar";
import { SidebarSearchStrip } from "./sidebar/SidebarFilterChips";
import { useSidebarDrag } from "./sidebar/useSidebarDrag";
import { useSidebarState } from "./sidebar/useSidebarState";
import { useSidebarViewMenu } from "./sidebar/useSidebarViewMenu";
import {
  buildSidebarRowContext,
  SidebarArchiveToast,
  SidebarMainSection,
  SidebarOverlays,
  useScrollActiveTopicIntoView,
  useSidebarContextToast,
  useSidebarTopicRename,
} from "./SidebarParts";
import type { TopicContextMenuState } from "./TopicContextMenu";
import { useTopicGroups } from "./TopicGroups";
import { WorkingIndicator } from "./WorkingIndicator";
import "./Sidebar.css";

export interface SidebarProps {
  onOpenMemberSettings: (id?: string) => void;
  onGroupsChanged: (result: Project | GroupResult) => void;
  projects?: Project[];
  topics: Topic[];
  archivedTopics?: Topic[];
  agents?: Agent[];
  activeTopicId: string | null;
  chatViewActive?: boolean;
  newTopicActive?: boolean;
  inboxActive?: boolean;
  inboxPendingCount?: number;
  inboxButtonRef?: RefObject<HTMLButtonElement | null>;
  companion?: CompanionSnapshot | null;
  companionTopic?: Topic | null;
  onOpenCompanion?: () => void;
  topicPendingCounts?: Map<string, number>;
  activeScheduleTopicIds?: Set<string>;
  notificationsMuted?: boolean;
  onToggleMute?: () => void;
  onSelectTopic: (id: string) => void;
  onToggleInbox: () => void;
  onNewTopic: () => void;
  onTogglePin: (t: Topic) => void;
  onRenameTopic?: (t: Topic, nextTitle: string) => void | Promise<void>;
  onInsertTopicRef?: (t: Topic) => void;
  onMarkTopicUnread?: (t: Topic) => void;
  onMarkTopicRead?: (t: Topic) => void;
  manuallyUnreadTopicId?: string | null;
  onReorderTopics?: (orderedMainIds: string[]) => void;
  onArchiveTopic: (t: Topic) => void;
  onUnarchiveTopic?: (t: Topic) => void;
  onDeleteTopic?: (t: Topic) => void;
  onSpawnSubtopic?: (sourceTopic: Topic) => void;
  onDetachTopic?: (topic: Topic) => void;
  onNewTopicWithProject?: (projectId: string | null) => void;
  onDeleteProject?: (project: Project) => Promise<void>;
  onOpenSearch: (initialQuery?: string) => void;
  archiveToast?: { topicIds: string[]; label: string } | null;
  onUndoArchive?: (topicIds: string[]) => void;
  hideTopSearchBar?: boolean;
  newTopicButtonPosition?: NewTopicButtonPosition;
  width?: number;
}

function SidebarCompanionItem({
  agent,
  companion,
  companionTopic,
  active,
  onOpenCompanion,
}: {
  agent: Agent;
  companion: CompanionSnapshot | null;
  companionTopic: Topic | null;
  active: boolean;
  onOpenCompanion: () => void;
}) {
  const { isEn, L } = useI18n();
  const unread = Boolean((companionTopic?.unreadCount ?? 0) > 0 && !active);
  const pendingLoops = companion ? companion.loops.filter((l) => l.status !== "done").length : 0;
  const subText = companion?.organizing
    ? L("正在整理记忆…", "Organizing memories…")
    : pendingLoops > 0
      ? L(`${pendingLoops} 条挂念待跟进`, `${pendingLoops} follow-ups pending`)
      : companion?.config.lastOrganizeSummary || L("平时聊聊天，我来记住你", "Chat anytime — I'll remember");

  return (
    <button
      type="button"
      className={`sb-companion-item${active ? " is-selected" : ""}`}
      onClick={onOpenCompanion}
      title={
        isEn
          ? `${agent.displayName} · Daily (Main Cat living memory & follow-ups)`
          : `${agent.displayName} · 日常（主猫活记忆与主动挂念）`
      }
    >
      <span className="sb-companion-ava-wrap">
        <AgentAvatar agent={agent} size={AVATAR_SIZE.control} />
        {(unread || companion?.organizing) && (
          <span
            className={`sb-companion-dot${companion?.organizing ? " is-breathing" : ""}`}
            aria-hidden="true"
          />
        )}
      </span>
      <span className="sb-companion-body">
        <span className="sb-companion-top">
          <span className="sb-companion-name">
            {agent.displayName} · {isEn ? "Daily" : "日常"}
          </span>
          {companionTopic?.status === "working" && <WorkingIndicator size={11} />}
        </span>
        <span className="sb-companion-sub">{subText}</span>
      </span>
    </button>
  );
}

function SidebarNav({
  agents,
  companion,
  companionTopic,
  companionTopicId,
  activeTopicId,
  isTopicSelectionAllowed,
  onOpenCompanion,
  inboxButtonRef,
  inboxActive,
  inboxPendingCount,
  onToggleInbox,
}: {
  agents: Agent[];
  companion: CompanionSnapshot | null;
  companionTopic: Topic | null;
  companionTopicId: string;
  activeTopicId: string | null;
  isTopicSelectionAllowed: boolean;
  onOpenCompanion?: () => void;
  inboxButtonRef?: RefObject<HTMLButtonElement | null>;
  inboxActive: boolean;
  inboxPendingCount: number;
  onToggleInbox: () => void;
}) {
  const { isEn, t } = useI18n();
  const companionMainAgent = useMemo(
    () =>
      agents.find((a) => a.id === companion?.config.mainAgentId) ??
      agents.find((a) => a.id === companionTopic?.leadAgentId) ??
      agents[0] ??
      null,
    [agents, companion?.config.mainAgentId, companionTopic?.leadAgentId],
  );
  const companionActive = Boolean(
    isTopicSelectionAllowed && companionTopicId && activeTopicId === companionTopicId,
  );

  return (
    <div className="sb-nav">
      {onOpenCompanion && companionMainAgent && (
        <SidebarCompanionItem
          agent={companionMainAgent}
          companion={companion}
          companionTopic={companionTopic}
          active={companionActive}
          onOpenCompanion={onOpenCompanion}
        />
      )}
      <button
        ref={inboxButtonRef}
        type="button"
        className={`sb-nav-item${inboxActive ? " is-selected" : ""}`}
        onClick={onToggleInbox}
        aria-expanded={inboxActive}
        aria-haspopup="dialog"
        title={
          isEn
            ? "Inbox (approvals · decisions · @mentions · errors)"
            : "收件箱（待审批 · 方案拍板 · @ 我 · 报错）"
        }
      >
        <Inbox size={15} strokeWidth={1.8} />
        <span>{t("nav.inbox")}</span>
        <span className={`sb-inbox-badge${inboxPendingCount === 0 ? " is-zero" : ""}`}>
          {inboxPendingCount > 99 ? "99+" : inboxPendingCount}
        </span>
      </button>
    </div>
  );
}

function SidebarNewTopicButton({
  newTopicActive,
  onNewTopic,
}: {
  newTopicActive: boolean;
  onNewTopic: () => void;
}) {
  const { t } = useI18n();
  return (
    <button
      type="button"
      className={`sb-new-topic-btn${newTopicActive ? " is-active" : ""}`}
      title={t("nav.newTopic")}
      onClick={onNewTopic}
    >
      <Plus size={15} strokeWidth={2} />
      <span>{t("nav.newTopic")}</span>
    </button>
  );
}

function useSidebarController(props: SidebarProps) {
  const {
    projects = [],
    topics,
    archivedTopics = [],
    agents = [],
    activeTopicId,
    chatViewActive = true,
    newTopicActive = false,
    companion = null,
    companionTopic = null,
    width,
  } = props;

  const [ctxMenu, setCtxMenu] = useState<TopicContextMenuState | null>(null);
  const { ctxToast, showCtxToast } = useSidebarContextToast();
  const rename = useSidebarTopicRename(props.onRenameTopic);

  const sidebarRef = useRef<HTMLElement | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);
  const filterBtnRef = useRef<HTMLButtonElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);
  const onReorderTopicsRef = useRef(props.onReorderTopics);
  onReorderTopicsRef.current = props.onReorderTopics;

  const isTopicSelectionAllowed = !newTopicActive && chatViewActive;
  const companionTopicId = companion?.config.topicId || companionTopic?.id || "";

  const state = useSidebarState({ projects, topics, archivedTopics, agents, activeTopicId, companionTopicId });
  const drag = useSidebarDrag(listRef);
  const { filterOpen, setFilterOpen, popPos } = useSidebarViewMenu({
    sidebarRef,
    listRef,
    filterBtnRef,
    popRef,
    width,
    filter: state.filter,
    filterProjectsCount: state.filterProjects.length,
    agentsCount: agents.length,
  });

  useScrollActiveTopicIntoView(listRef, activeTopicId, isTopicSelectionAllowed, state.useProjectGroups);

  const openTopicContextMenu = useCallback((e: React.MouseEvent, topic: Topic) => {
    e.preventDefault();
    e.stopPropagation();
    setCtxMenu({ topic, x: e.clientX, y: e.clientY });
  }, []);
  const closeTopicContextMenu = useCallback(() => setCtxMenu(null), []);

  const manual = useTopicGroups(
    state.mainList,
    state.pool,
    projects,
    { agents, topics: topics.filter((x) => x.id !== companionTopicId), onOpenMemberSettings: props.onOpenMemberSettings },
    props.onGroupsChanged,
    (id) => (props.onNewTopicWithProject ? props.onNewTopicWithProject(id) : props.onNewTopic()),
    state.expandProjectSection,
    props.onDeleteProject,
  );

  const rowCtx = buildSidebarRowContext({
    props,
    state,
    drag,
    rename,
    isTopicSelectionAllowed,
    ctxMenuTopicId: ctxMenu?.topic.id ?? null,
    onReorderTopicsRef,
    onOpenContextMenu: openTopicContextMenu,
  });

  return {
    sidebarRef, listRef, filterBtnRef, popRef, isTopicSelectionAllowed, companionTopicId,
    state, manual, rowCtx, filterOpen, setFilterOpen, popPos, ctxMenu, ctxToast,
    showCtxToast, closeTopicContextMenu, startRenameTopic: rename.startRenameTopic,
  };
}

export function Sidebar(props: SidebarProps) {
  const {
    topics,
    archivedTopics = [],
    agents = [],
    newTopicActive = false,
    hideTopSearchBar = false,
    newTopicButtonPosition = DEFAULT_NEW_TOPIC_BUTTON_POSITION,
    width,
  } = props;
  const { uiStyle } = useUIStyle();
  const { resolvedLocale, L } = useI18n();
  const styleCopy = getStyleCopy(uiStyle, resolvedLocale);
  const ctrl = useSidebarController(props);
  const { state, manual } = ctrl;

  const hasAnyTopics = state.projectGroups.length > 0 || topics.length > 0 || archivedTopics.length > 0;
  const showMainSection = state.filterActive || state.mainList.length > 0 || hasAnyTopics;

  return (
    <aside className="sidebar" ref={ctrl.sidebarRef} style={width !== undefined ? { width } : undefined}>
      {!hideTopSearchBar && (
        <SidebarSearchStrip
          query={state.query}
          onQueryChange={state.setQuery}
          onOpenSearch={props.onOpenSearch}
          notificationsMuted={props.notificationsMuted ?? false}
          onToggleMute={props.onToggleMute}
        />
      )}
      {newTopicButtonPosition === "top" && (
        <div className="sb-top-action">
          <SidebarNewTopicButton newTopicActive={newTopicActive} onNewTopic={props.onNewTopic} />
        </div>
      )}
      <SidebarNav
        agents={agents}
        companion={props.companion ?? null}
        companionTopic={props.companionTopic ?? null}
        companionTopicId={ctrl.companionTopicId}
        activeTopicId={props.activeTopicId}
        isTopicSelectionAllowed={ctrl.isTopicSelectionAllowed}
        onOpenCompanion={props.onOpenCompanion}
        inboxButtonRef={props.inboxButtonRef}
        inboxActive={props.inboxActive ?? false}
        inboxPendingCount={props.inboxPendingCount ?? 0}
        onToggleInbox={props.onToggleInbox}
      />
      <div className="sb-topic-list-wrap">
        {manual.overlay}
        {manual.batchList || (
          <div className="topic-list" ref={ctrl.listRef}>
            {!hasAnyTopics && !state.filterActive && (
              <div className="sb-empty">
                {state.query.trim() ? L("没有匹配的话题", "No matching topics") : styleCopy.emptyTopicsLabel}
              </div>
            )}
            {showMainSection && (
              <SidebarMainSection
                state={state}
                manual={manual}
                rowCtx={ctrl.rowCtx}
                filterBtnRef={ctrl.filterBtnRef}
                filterOpen={ctrl.filterOpen}
                onToggleFilterOpen={() => ctrl.setFilterOpen((v) => !v)}
                onNewTopicWithProject={props.onNewTopicWithProject}
              />
            )}
          </div>
        )}
        {props.archiveToast && (
          <SidebarArchiveToast archiveToast={props.archiveToast} onUndoArchive={props.onUndoArchive} />
        )}
      </div>
      {newTopicButtonPosition === "bottom" && (
        <div className="sb-footer">
          <SidebarNewTopicButton newTopicActive={newTopicActive} onNewTopic={props.onNewTopic} />
        </div>
      )}
      <SidebarOverlays
        props={props}
        state={state}
        manual={manual}
        filterOpen={ctrl.filterOpen}
        popRef={ctrl.popRef}
        popPos={ctrl.popPos}
        ctxMenu={ctrl.ctxMenu}
        ctxToast={ctrl.ctxToast}
        closeTopicContextMenu={ctrl.closeTopicContextMenu}
        startRenameTopic={ctrl.startRenameTopic}
        showCtxToast={ctrl.showCtxToast}
      />
    </aside>
  );
}
