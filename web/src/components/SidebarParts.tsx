import { SlidersHorizontal } from "lucide-react";
import { type MutableRefObject, type RefObject, useCallback, useEffect, useRef, useState } from "react";
import type { Topic } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { SidebarFilterChips } from "./sidebar/SidebarFilterChips";
import { SidebarProjectGroups } from "./sidebar/SidebarProjectGroups";
import { SidebarTopicRow, type SidebarRowContext } from "./sidebar/SidebarTopicRows";
import { SidebarUnitsList } from "./sidebar/SidebarUnitsList";
import type { useSidebarDrag } from "./sidebar/useSidebarDrag";
import type { useSidebarState } from "./sidebar/useSidebarState";
import type { useSidebarViewMenu } from "./sidebar/useSidebarViewMenu";
import { SidebarViewMenu, getSortLabel } from "./SidebarViewMenu";
import {
  TopicContextMenu,
  TopicContextToast,
  type TopicContextMenuState,
} from "./TopicContextMenu";
import type { useTopicGroups } from "./TopicGroups";
import type { SidebarProps } from "./Sidebar";

export function useSidebarContextToast() {
  const [ctxToast, setCtxToast] = useState<{ text: string; isError?: boolean } | null>(null);
  const ctxToastTimerRef = useRef<number | null>(null);

  const showCtxToast = useCallback((text: string, isError = false) => {
    if (ctxToastTimerRef.current !== null) {
      window.clearTimeout(ctxToastTimerRef.current);
    }
    setCtxToast({ text, isError });
    ctxToastTimerRef.current = window.setTimeout(() => {
      setCtxToast(null);
      ctxToastTimerRef.current = null;
    }, 2200);
  }, []);

  useEffect(() => {
    return () => {
      if (ctxToastTimerRef.current !== null) window.clearTimeout(ctxToastTimerRef.current);
    };
  }, []);

  return { ctxToast, showCtxToast };
}

export function useSidebarTopicRename(
  onRenameTopic?: (t: Topic, nextTitle: string) => void | Promise<void>,
) {
  const [renamingTopicId, setRenamingTopicId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState("");
  const renameInputRef = useRef<HTMLInputElement>(null);
  const renameCommittedRef = useRef(false);

  useEffect(() => {
    if (!renamingTopicId) return;
    const el = renameInputRef.current;
    if (el) {
      el.focus();
      el.select();
    }
  }, [renamingTopicId]);

  const startRenameTopic = useCallback((topic: Topic) => {
    renameCommittedRef.current = false;
    setRenamingTopicId(topic.id);
    setRenameDraft(topic.title);
  }, []);

  const cancelRenameTopic = useCallback(() => {
    renameCommittedRef.current = true;
    setRenamingTopicId(null);
  }, []);

  const commitRenameTopic = useCallback(
    (topic: Topic) => {
      if (renameCommittedRef.current) return;
      renameCommittedRef.current = true;
      const next = renameDraft.trim();
      setRenamingTopicId(null);
      if (next && next !== topic.title && onRenameTopic) {
        void onRenameTopic(topic, next);
      }
    },
    [renameDraft, onRenameTopic],
  );

  return {
    renamingTopicId,
    renameDraft,
    setRenameDraft,
    renameInputRef,
    startRenameTopic,
    cancelRenameTopic,
    commitRenameTopic,
  };
}

export function useScrollActiveTopicIntoView(
  listRef: RefObject<HTMLDivElement | null>,
  activeTopicId: string | null,
  isTopicSelectionAllowed: boolean,
  useProjectGroups: boolean,
) {
  useEffect(() => {
    if (!isTopicSelectionAllowed || !activeTopicId) return;
    const raf = window.requestAnimationFrame(() => {
      const container = listRef.current;
      if (!container) return;
      const selected = container.querySelector<HTMLElement>(".topic-row.is-selected");
      if (selected && typeof selected.scrollIntoView === "function") {
        selected.scrollIntoView({ block: "nearest", behavior: "auto" });
      }
    });
    return () => window.cancelAnimationFrame(raf);
  }, [listRef, activeTopicId, isTopicSelectionAllowed, useProjectGroups]);
}

export function buildSidebarRowContext({
  props,
  state,
  drag,
  rename,
  isTopicSelectionAllowed,
  ctxMenuTopicId,
  onReorderTopicsRef,
  onOpenContextMenu,
}: {
  props: SidebarProps;
  state: ReturnType<typeof useSidebarState>;
  drag: ReturnType<typeof useSidebarDrag>;
  rename: ReturnType<typeof useSidebarTopicRename>;
  isTopicSelectionAllowed: boolean;
  ctxMenuTopicId: string | null;
  onReorderTopicsRef: MutableRefObject<((orderedMainIds: string[]) => void) | undefined>;
  onOpenContextMenu: (e: React.MouseEvent, topic: Topic) => void;
}): SidebarRowContext {
  return {
    activeTopicId: props.activeTopicId,
    isTopicSelectionAllowed,
    manuallyUnreadTopicId: props.manuallyUnreadTopicId ?? null,
    ctxMenuTopicId,
    activeScheduleTopicIds: props.activeScheduleTopicIds,
    topicPendingCounts: props.topicPendingCounts,
    renamingTopicId: rename.renamingTopicId,
    renameDraft: rename.renameDraft,
    renameInputRef: rename.renameInputRef,
    onRenameDraftChange: rename.setRenameDraft,
    onCommitRename: rename.commitRenameTopic,
    onCancelRename: rename.cancelRenameTopic,
    draggingKey: drag.draggingKey,
    draggingZone: drag.draggingZone,
    dropSlot: drag.dropSlot,
    dragStateRef: drag.dragStateRef,
    suppressClickRef: drag.suppressClickRef,
    startZonePointerDrag: drag.startZonePointerDrag,
    onReorderTopics: props.onReorderTopics,
    onReorderTopicsRef,
    viewPrefs: state.viewPrefs,
    dragGuard: state.dragGuard,
    onSelectTopic: props.onSelectTopic,
    onOpenContextMenu,
    onTogglePin: props.onTogglePin,
    onArchiveTopic: props.onArchiveTopic,
    onUnarchiveTopic: props.onUnarchiveTopic,
    onSpawnSubtopic: props.onSpawnSubtopic,
    onToggleParentCollapsed: state.toggleParentCollapsed,
  };
}

function SidebarMainSectionBody({
  state,
  manual,
  rowCtx,
  onNewTopicWithProject,
}: {
  state: ReturnType<typeof useSidebarState>;
  manual: ReturnType<typeof useTopicGroups>;
  rowCtx: SidebarRowContext;
  onNewTopicWithProject?: (projectId: string | null) => void;
}) {
  const { L } = useI18n();
  if (state.useProjectGroups && state.projectGroups.length > 0) {
    return (
      <SidebarProjectGroups
        projectGroups={state.projectGroups}
        draggableProjectIds={state.draggableProjectIds}
        canDragProjectsNow={state.canDragProjectsNow}
        archivedOnly={state.archivedOnly}
        filterActive={state.filterActive}
        collapsedProjectIds={state.collapsedProjectIds}
        onToggleProjectCollapsed={state.toggleProjectCollapsed}
        onReorderProjectOrder={state.setProjectOrder}
        onNewTopicWithProject={onNewTopicWithProject}
        manual={manual}
        rowCtx={rowCtx}
      />
    );
  }
  if (state.useTopicTree && state.builtTree.units.length > 0) {
    return (
      <SidebarUnitsList
        units={state.builtTree.units}
        hasTreeBranches={state.builtTree.hasTreeBranches}
        groupId="__all__"
        showMultiProjectHint={false}
        ctx={rowCtx}
      />
    );
  }
  if (state.mainList.length > 0) {
    return (
      <>
        {state.mainList.map((topic) => (
          <SidebarTopicRow
            key={topic.id}
            topic={topic}
            urgentStyle={state.filterActive}
            ctx={rowCtx}
          />
        ))}
      </>
    );
  }
  if (state.filterActive || state.query.trim()) {
    return (
      <div className="sb-empty">
        <span>{L("当前条件下没有匹配的话题", "No topics match current filters")}</span>
        {state.filterActive && (
          <button type="button" className="sb-empty-reset" onClick={state.resetFilters}>
            {L("清空筛选", "Clear filters")}
          </button>
        )}
      </div>
    );
  }
  return (
    <div className="sb-empty">
      <span>{L("暂无活跃话题", "No active topics")}</span>
    </div>
  );
}

export function SidebarMainSection({
  state,
  manual,
  rowCtx,
  filterBtnRef,
  filterOpen,
  onToggleFilterOpen,
  onNewTopicWithProject,
}: {
  state: ReturnType<typeof useSidebarState>;
  manual: ReturnType<typeof useTopicGroups>;
  rowCtx: SidebarRowContext;
  filterBtnRef: RefObject<HTMLButtonElement | null>;
  filterOpen: boolean;
  onToggleFilterOpen: () => void;
  onNewTopicWithProject?: (projectId: string | null) => void;
}) {
  const { resolvedLocale, L } = useI18n();
  const mainSectionTitle = state.archivedOnly
    ? L("已归档话题", "Archived topics")
    : state.filterActive
      ? L("筛选结果", "Filtered")
      : state.useProjectGroups
        ? L("项目", "Projects")
        : L("全部话题", "All topics");
  const mainSectionCount = state.filterActive
    ? `${state.mainList.length}/${state.pool.length}`
    : `${state.mainList.length}`;

  return (
    <div className="sb-section">
      <div className="sb-section-head">
        <span className="sb-section-head-left">
          <span>{mainSectionTitle}</span>
          {state.viewPrefs.sortBy !== "activity" && (
            <span className="sb-sort-hint">
              {getSortLabel(state.viewPrefs.sortBy, resolvedLocale)}
            </span>
          )}
        </span>
        <span className="sb-section-head-right">
          <span>{mainSectionCount}</span>
          <button
            ref={filterBtnRef}
            type="button"
            className={`sb-filter-btn${filterOpen ? " is-open" : ""}${state.filterActive ? " has-filter" : ""}`}
            title={filterOpen ? undefined : L("分组、排序与筛选", "Group, sort & filter")}
            aria-label={L("分组、排序与筛选", "Group, sort & filter")}
            aria-expanded={filterOpen}
            aria-haspopup="dialog"
            onClick={onToggleFilterOpen}
          >
            <SlidersHorizontal size={13} />
          </button>
        </span>
      </div>

      {state.filterActive && (
        <SidebarFilterChips
          filter={state.filter}
          projectNameById={state.projectNameById}
          agentById={state.agentById}
          onToggleStatus={state.toggleStatus}
          onToggleProject={state.toggleProject}
          onToggleAgent={state.toggleAgent}
          onResetFilters={state.resetFilters}
        />
      )}

      <SidebarMainSectionBody
        state={state}
        manual={manual}
        rowCtx={rowCtx}
        onNewTopicWithProject={onNewTopicWithProject}
      />
    </div>
  );
}

export function SidebarArchiveToast({
  archiveToast,
  onUndoArchive,
}: {
  archiveToast: { topicIds: string[]; label: string };
  onUndoArchive?: (topicIds: string[]) => void;
}) {
  const { L } = useI18n();
  return (
    <div className="archive-toast" role="status" aria-live="polite">
      <span className="archive-toast-text" title={archiveToast.label}>
        {archiveToast.label}
      </span>
      <button
        type="button"
        className="archive-toast-undo"
        onClick={() => onUndoArchive?.(archiveToast.topicIds)}
      >
        {L("撤销", "Undo")}
      </button>
    </div>
  );
}

export function SidebarOverlays({
  props,
  state,
  manual,
  filterOpen,
  popRef,
  popPos,
  ctxMenu,
  ctxToast,
  closeTopicContextMenu,
  startRenameTopic,
  showCtxToast,
}: {
  props: SidebarProps;
  state: ReturnType<typeof useSidebarState>;
  manual: ReturnType<typeof useTopicGroups>;
  filterOpen: boolean;
  popRef: RefObject<HTMLDivElement | null>;
  popPos: ReturnType<typeof useSidebarViewMenu>["popPos"];
  ctxMenu: TopicContextMenuState | null;
  ctxToast: { text: string; isError?: boolean } | null;
  closeTopicContextMenu: () => void;
  startRenameTopic: (t: Topic) => void;
  showCtxToast: (text: string, isError?: boolean) => void;
}) {
  const { activeTopicId, chatViewActive = true, newTopicActive = false } = props;
  return (
    <>
      {filterOpen && (
        <SidebarViewMenu
          popRef={popRef}
          popPos={popPos}
          viewPrefs={state.viewPrefs}
          onChangeGroupBy={state.handleChangeGroupBy}
          onChangeSortBy={state.handleChangeSortBy}
          filter={state.filter}
          filterActive={state.filterActive}
          matchedCount={state.mainList.length}
          statusCounts={state.statusCounts}
          filterProjects={state.filterProjects}
          unassignedCount={state.unassignedCount}
          agents={props.agents ?? []}
          onToggleStatus={state.toggleStatus}
          onToggleProject={state.toggleProject}
          onToggleAgent={state.toggleAgent}
          onResetFilters={state.resetFilters}
        />
      )}
      <TopicContextMenu
        onGroup={manual.context}
        menu={ctxMenu}
        canInsertToComposer={Boolean(
          props.onInsertTopicRef &&
            ctxMenu &&
            (newTopicActive ||
              (chatViewActive && activeTopicId && ctxMenu.topic.id !== activeTopicId)),
        )}
        isManuallyUnread={Boolean(ctxMenu && ctxMenu.topic.id === (props.manuallyUnreadTopicId ?? null))}
        onClose={closeTopicContextMenu}
        onTogglePin={props.onTogglePin}
        onStartRename={startRenameTopic}
        onSpawnSubtopic={props.onSpawnSubtopic}
        onDetachTopic={props.onDetachTopic}
        onInsertTopicRef={props.onInsertTopicRef}
        onMarkTopicUnread={props.onMarkTopicUnread}
        onMarkTopicRead={props.onMarkTopicRead}
        onArchiveTopic={props.onArchiveTopic}
        onUnarchiveTopic={props.onUnarchiveTopic}
        onDeleteTopic={props.onDeleteTopic}
        onNotify={showCtxToast}
      />
      <TopicContextToast toast={ctxToast} />
    </>
  );
}
