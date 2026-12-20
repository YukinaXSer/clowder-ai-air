import { ChevronRight } from "lucide-react";
import { Fragment } from "react";
import { STATUS_META, type Topic } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import {
  canDragUnitInZone,
  collectReorderedTopicIdsForZone,
} from "../../lib/sidebarView";
import { movePinnedUnit } from "../../lib/topicFilter";
import type { SidebarTopUnit, SidebarTreeRow } from "../../lib/topicTree";
import { WorkingIndicator } from "../WorkingIndicator";
import {
  SidebarTopicBadges,
  SidebarTopicRow,
  SidebarTopicRowActions,
  SidebarTopicTitle,
  type SidebarRowContext,
  type UnitDragMeta,
} from "./SidebarTopicRows";

function SidebarTreeCollapsedHints({
  row,
  isUrgentStatus,
  isWorking,
}: {
  row: SidebarTreeRow;
  isUrgentStatus: boolean;
  isWorking: boolean;
}) {
  const { L } = useI18n();
  if (!row.collapsed) return null;
  return (
    <>
      {row.descendantUrgent && !isUrgentStatus && (
        <span
          className="dot sb-tree-agg-dot topic-row-status-trail"
          style={{ background: "var(--amber)" }}
          title={L("包含待回复子话题", "Contains subtopics awaiting reply")}
        />
      )}
      {!row.descendantUrgent && row.descendantWorking && !isWorking && (
        <WorkingIndicator
          size={11}
          className="sb-tree-agg-dot topic-row-status-trail"
          title={L("包含干活中子话题", "Contains working subtopics")}
        />
      )}
      {row.descendantCount > 0 && (
        <span
          className={`sb-tree-sub-count${row.descendantWorking ? " is-working" : ""}`}
          title={L(`已折叠 ${row.descendantCount} 个子话题`, `${row.descendantCount} collapsed subtopics`)}
        >
          {row.descendantCount}
        </span>
      )}
    </>
  );
}

function SidebarTreeTopicRow({
  row,
  showMultiProjectHint,
  ctx,
}: {
  row: SidebarTreeRow;
  showMultiProjectHint: boolean;
  ctx: SidebarRowContext;
}) {
  const { L } = useI18n();
  const renderTopicTitleContent = (topic: Topic) => <SidebarTopicTitle topic={topic} ctx={ctx} />;
  const padLeft = 8 + row.visualDepth * 14;
  const guides = Array.from({ length: row.visualDepth }, (_, i) => 8 + i * 14 + 6);

  const t = row.topic;
  const st = STATUS_META[t.status] ?? STATUS_META.idle;
  const isSelected = ctx.isTopicSelectionAllowed && t.id === ctx.activeTopicId;
  const unread =
    (!isSelected || t.id === ctx.manuallyUnreadTopicId) && !t.archived && (t.unreadCount ?? 0) > 0;
  const isWorking = t.status === "working";
  const isUrgentStatus = t.status === "needs_reply" || t.status === "error";
  const extraProjectCount =
    showMultiProjectHint && t.projects.length > 1 ? t.projects.length - 1 : 0;
  const hasActiveCollapsed =
    row.collapsed && ctx.isTopicSelectionAllowed && row.descendantActive && !isSelected;

  return (
    <div
      className={`topic-row is-compact sb-tree-topic-row${isSelected ? " is-selected" : ""}${ctx.ctxMenuTopicId === t.id ? " is-ctx-open" : ""}${hasActiveCollapsed ? " has-active-collapsed" : ""}${unread ? " is-unread" : ""}${t.archived ? " is-archived" : ""}`}
      style={{ paddingLeft: `${padLeft}px` }}
      onClick={() => {
        if (ctx.suppressClickRef.current) {
          ctx.suppressClickRef.current = false;
          return;
        }
        ctx.onSelectTopic(t.id);
      }}
      onContextMenu={(e) => ctx.onOpenContextMenu(e, t)}
    >
      {guides.map((left) => (
        <span key={left} className="sb-tree-guide" style={{ left: `${left}px` }} aria-hidden="true" />
      ))}
      <div className="topic-row-top">
        {row.hasChildren && (
          <button
            type="button"
            className={`sb-tree-twisty${row.collapsed ? "" : " is-open"}`}
            title={row.collapsed ? L("展开子话题", "Expand subtopics") : L("折叠子话题", "Collapse subtopics")}
            aria-label={row.collapsed ? L("展开子话题", "Expand subtopics") : L("折叠子话题", "Collapse subtopics")}
            onClick={(e) => {
              e.stopPropagation();
              ctx.onToggleParentCollapsed(t.id);
            }}
          >
            <ChevronRight size={11} />
          </button>
        )}
        {isWorking && <WorkingIndicator size={13} title={L("干活中", "Working")} />}
        {!isWorking && isUrgentStatus && (
          <span className="dot" style={{ background: st.color }} title={st.label} aria-label={st.label} />
        )}
        {renderTopicTitleContent(t)}
        {extraProjectCount > 0 && (
          <span
            className="topic-row-multi-proj"
            title={L(
              `关联多个项目（归属主项目下显示）：${t.projects.map((p) => p.name).join(" + ")}`,
              `Linked to multiple projects (shown under primary): ${t.projects.map((p) => p.name).join(" + ")}`,
            )}
          >
            +{extraProjectCount}
          </span>
        )}
        <SidebarTreeCollapsedHints row={row} isUrgentStatus={isUrgentStatus} isWorking={isWorking} />
        <SidebarTopicBadges
          topic={t}
          hasActiveSchedule={Boolean(ctx.activeScheduleTopicIds?.has(t.id))}
          unread={unread}
          ctx={ctx}
        />
        <SidebarTopicRowActions
          topic={t}
          ctx={ctx}
          archiveTitle={
            row.hasChildren
              ? L("归档本话题及子话题", "Archive topic and subtopics")
              : L("归档话题（隐藏但可搜索）", "Archive topic (hidden but searchable)")
          }
        />
      </div>
    </div>
  );
}

function SidebarUnitItem({
  unit,
  zoneUnits,
  groupId,
  showMultiProjectHint,
  ctx,
}: {
  unit: SidebarTopUnit;
  zoneUnits: SidebarTopUnit[];
  groupId: string;
  showMultiProjectHint: boolean;
  ctx: SidebarRowContext;
}) {
  const zoneId = `unit:${groupId}:${unit.pinned ? "pin" : "unpin"}`;
  const zoneDraggable =
    canDragUnitInZone(unit.pinned, ctx.viewPrefs, ctx.dragGuard) &&
    zoneUnits.length > 1 &&
    Boolean(ctx.onReorderTopics);
  const zoneIdx = zoneDraggable ? zoneUnits.findIndex((x) => x.key === unit.key) : -1;
  const unitDrag: UnitDragMeta | undefined =
    zoneIdx >= 0
      ? {
          zoneId,
          key: `${groupId}::${unit.key}`,
          index: zoneIdx,
          zoneUnits,
          pinnedZone: unit.pinned,
        }
      : undefined;

  if (unit.kind === "topic" && unit.topic) {
    return (
      <SidebarTopicRow
        topic={unit.topic}
        urgentStyle={false}
        unitDrag={unitDrag}
        showMultiProjectHint={showMultiProjectHint}
        ctx={ctx}
      />
    );
  }

  const renderedRows = unit.rows.map((row) => (
    <SidebarTreeTopicRow
      key={`${groupId}:${row.key}`}
      row={row}
      showMultiProjectHint={showMultiProjectHint}
      ctx={ctx}
    />
  ));

  if (!unitDrag) {
    return <Fragment>{renderedRows}</Fragment>;
  }

  const dragCur = ctx.dragStateRef.current;
  const inActiveZone = ctx.draggingZone === unitDrag.zoneId && dragCur !== null;
  const isUnitDragging = inActiveZone && ctx.draggingKey === unitDrag.key;
  const showUnitDropBefore =
    inActiveZone &&
    ctx.dropSlot !== null &&
    ctx.dropSlot <= dragCur.groupEnd &&
    ctx.dropSlot === unitDrag.index;
  const showUnitDropAfter =
    inActiveZone &&
    ctx.dropSlot !== null &&
    ctx.dropSlot === dragCur.groupEnd + 1 &&
    unitDrag.index === dragCur.groupEnd;

  return (
    <div
      data-drag-zone={unitDrag.zoneId}
      className={`sb-drag-unit${isUnitDragging ? " is-dragging" : ""}${showUnitDropBefore ? " is-drop-before" : ""}${showUnitDropAfter ? " is-drop-after" : ""}`}
      onPointerDown={(e) =>
        ctx.startZonePointerDrag(e, {
          kind: "unit",
          zoneId: unitDrag.zoneId,
          key: unitDrag.key,
          fromIndex: unitDrag.index,
          totalInZone: unitDrag.zoneUnits.length,
          onCommit: (slot) => {
            const reordered = movePinnedUnit(unitDrag.zoneUnits, unitDrag.index, slot);
            if (!reordered) return;
            const orderedIds = collectReorderedTopicIdsForZone(reordered, unitDrag.pinnedZone);
            if (orderedIds.length > 0) {
              ctx.onReorderTopicsRef.current?.(orderedIds);
            }
          },
        })
      }
    >
      {renderedRows}
    </div>
  );
}

export function SidebarUnitsList({
  units,
  hasTreeBranches,
  groupId,
  showMultiProjectHint,
  ctx,
}: {
  units: SidebarTopUnit[];
  hasTreeBranches: boolean;
  groupId: string;
  showMultiProjectHint: boolean;
  ctx: SidebarRowContext;
}) {
  const pinnedZone = units.filter((u) => u.pinned);
  const unpinnedZone = units.filter((u) => !u.pinned);

  return (
    <div className={hasTreeBranches ? "sb-tag-tree" : "sb-unit-list"}>
      {units.map((unit) => (
        <SidebarUnitItem
          key={unit.kind === "topic" && unit.topic ? unit.topic.id : `${groupId}:${unit.key}`}
          unit={unit}
          zoneUnits={unit.pinned ? pinnedZone : unpinnedZone}
          groupId={groupId}
          showMultiProjectHint={showMultiProjectHint}
          ctx={ctx}
        />
      ))}
    </div>
  );
}
