import {
  Archive,
  ArchiveRestore,
  BarChart3,
  Bell,
  BellOff,
  BookMarked,
  Check,
  Clock,
  Database,
  Folder,
  Inbox,
  Layers,
  ListFilter,
  Pin,
  Plus,
  Search,
  Settings,
  X,
} from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { STATUS_META, type Agent, type Topic } from "../lib/api";
import { isImeComposing } from "../lib/ime";
import { getStyleCopy, useUIStyle } from "../lib/uiStyle";
import {
  collectFilterProjects,
  computeTopicStatusCounts,
  EMPTY_TOPIC_FILTER,
  filterTopics,
  hasActiveTopicFilter,
  NO_PROJECT_FILTER,
  type TopicFilterState,
  type TopicStatusFilter,
} from "../lib/topicFilter";
import { AgentAvatar } from "./AgentAvatar";
import "./Sidebar.css";

interface SidebarProps {
  topics: Topic[];
  archivedTopics?: Topic[];
  agents?: Agent[];
  activeTopicId: string | null;
  newTopicActive?: boolean;
  worksActive?: boolean;
  worksCount?: number;
  libraryActive?: boolean;
  libraryCount?: number;
  usageActive?: boolean;
  dataActive?: boolean;
  dataCount?: number;
  dataLivePulse?: boolean;
  schedulesActive?: boolean;
  schedulesCount?: number;
  schedulesRunning?: boolean;
  boundScheduleTopicIds?: Set<string>;
  notificationsMuted?: boolean;
  onToggleMute?: () => void;
  onSelectTopic: (id: string) => void;
  onOpenWorks: () => void;
  onOpenLibrary: () => void;
  onOpenUsage: () => void;
  onOpenData: () => void;
  onOpenSchedules: () => void;
  onNewTopic: () => void;
  onTogglePin: (t: Topic) => void;
  onArchiveTopic: (t: Topic) => void;
  onUnarchiveTopic?: (t: Topic) => void;
  onOpenSettings: () => void;
  onOpenSearch: (initialQuery?: string) => void;
}

const STATUS_CHIP_META: Record<
  Exclude<TopicStatusFilter, "">,
  { label: string; dot?: string; icon?: "pin" | "archive" }
> = {
  working: { label: "干活中", dot: "var(--blue)" },
  unread: { label: "未读", dot: "var(--blue)" },
  needs_reply: { label: "待我回复", dot: "var(--amber)" },
  pinned: { label: "已置顶", icon: "pin" },
  archived: { label: "已归档", icon: "archive" },
};

export function Sidebar({
  topics,
  archivedTopics = [],
  agents = [],
  activeTopicId,
  newTopicActive = false,
  worksActive = false,
  worksCount = 0,
  libraryActive = false,
  libraryCount = 0,
  usageActive = false,
  dataActive = false,
  dataCount = 0,
  dataLivePulse = false,
  schedulesActive = false,
  schedulesCount = 0,
  schedulesRunning = false,
  boundScheduleTopicIds,
  notificationsMuted = false,
  onToggleMute,
  onSelectTopic,
  onOpenWorks,
  onOpenLibrary,
  onOpenUsage,
  onOpenData,
  onOpenSchedules,
  onNewTopic,
  onTogglePin,
  onArchiveTopic,
  onUnarchiveTopic,
  onOpenSettings,
  onOpenSearch,
}: SidebarProps) {
  const { uiStyle } = useUIStyle();
  const styleCopy = getStyleCopy(uiStyle);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<TopicFilterState>(EMPTY_TOPIC_FILTER);
  const [filterOpen, setFilterOpen] = useState(false);
  const [popPos, setPopPos] = useState<{ left: number; top: number } | null>(null);

  const sidebarRef = useRef<HTMLElement | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);
  const filterBtnRef = useRef<HTMLButtonElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);

  const filterActive = hasActiveTopicFilter(filter);
  const isTopicSelectionAllowed =
    !newTopicActive && !worksActive && !libraryActive && !usageActive && !dataActive && !schedulesActive;

  const { pool, items: filteredItems } = useMemo(
    () => filterTopics(topics, archivedTopics, query, filter),
    [topics, archivedTopics, query, filter],
  );

  const { urgentList, mainList } = useMemo(() => {
    if (filterActive) {
      return { urgentList: [] as Topic[], mainList: filteredItems };
    }
    const urgent: Topic[] = [];
    const other: Topic[] = [];
    for (const t of filteredItems) {
      if (t.status === "needs_reply" || t.status === "error") {
        urgent.push(t);
      } else {
        other.push(t);
      }
    }
    return { urgentList: urgent, mainList: other };
  }, [filteredItems, filterActive]);

  const statusCounts = useMemo(
    () => computeTopicStatusCounts(topics, archivedTopics),
    [topics, archivedTopics],
  );

  const projectScopePool = filter.status === "archived" ? archivedTopics : topics;
  const { projects: filterProjects, unassignedCount } = useMemo(
    () => collectFilterProjects(projectScopePool),
    [projectScopePool],
  );

  const projectNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const t of topics) {
      for (const p of t.projects) map.set(p.id, p.name);
    }
    for (const t of archivedTopics) {
      for (const p of t.projects) {
        if (!map.has(p.id)) map.set(p.id, p.name);
      }
    }
    return map;
  }, [topics, archivedTopics]);

  const agentById = useMemo(() => {
    const map = new Map<string, Agent>();
    for (const ag of agents) map.set(ag.id, ag);
    return map;
  }, [agents]);

  const updatePopoverPosition = useCallback(() => {
    const btn = filterBtnRef.current;
    if (!btn) return;
    const btnRect = btn.getBoundingClientRect();
    const sbRect = sidebarRef.current?.getBoundingClientRect();
    const popWidth = 240;
    const popHeight = popRef.current?.offsetHeight ?? 360;
    const left = sbRect
      ? Math.max(8, Math.min(sbRect.left + 2, window.innerWidth - popWidth - 8))
      : Math.max(8, Math.min(btnRect.right - popWidth, window.innerWidth - popWidth - 8));
    const top = Math.min(
      btnRect.bottom + 6,
      Math.max(12, window.innerHeight - popHeight - 12),
    );
    setPopPos({ left, top });
  }, []);

  useLayoutEffect(() => {
    if (!filterOpen) return;
    updatePopoverPosition();
  }, [filterOpen, updatePopoverPosition, filter, filterProjects.length, agents.length]);

  useEffect(() => {
    if (!filterOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (filterBtnRef.current?.contains(target)) return;
      if (popRef.current?.contains(target)) return;
      setFilterOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setFilterOpen(false);
        filterBtnRef.current?.focus();
      }
    };
    const onScrollOrResize = () => updatePopoverPosition();
    const listEl = listRef.current;

    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    window.addEventListener("resize", onScrollOrResize);
    listEl?.addEventListener("scroll", onScrollOrResize, { passive: true });
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("resize", onScrollOrResize);
      listEl?.removeEventListener("scroll", onScrollOrResize);
    };
  }, [filterOpen, updatePopoverPosition]);

  const toggleStatus = (next: Exclude<TopicStatusFilter, "">) => {
    setFilter((prev) => ({
      ...prev,
      status: prev.status === next ? "" : next,
    }));
  };

  const toggleProject = (projectId: string) => {
    setFilter((prev) => {
      const exists = prev.projectIds.includes(projectId);
      return {
        ...prev,
        projectIds: exists
          ? prev.projectIds.filter((id) => id !== projectId)
          : [...prev.projectIds, projectId],
      };
    });
  };

  const toggleAgent = (agentId: string) => {
    setFilter((prev) => {
      const exists = prev.agentIds.includes(agentId);
      return {
        ...prev,
        agentIds: exists
          ? prev.agentIds.filter((id) => id !== agentId)
          : [...prev.agentIds, agentId],
      };
    });
  };

  const resetFilters = () => {
    setFilter(EMPTY_TOPIC_FILTER);
  };

  const showMainSection =
    filterActive ||
    mainList.length > 0 ||
    topics.length > 0 ||
    archivedTopics.length > 0;
  const hasAnyTopicsInWorkspace = topics.length > 0 || archivedTopics.length > 0;

  const mainSectionTitle =
    filter.status === "archived"
      ? "已归档话题"
      : filterActive
        ? "筛选结果"
        : "全部话题";
  const mainSectionCount = filterActive
    ? `${mainList.length}/${pool.length}`
    : `${mainList.length}`;

  const renderTopicRow = (t: Topic, urgentStyle: boolean) => {
    const st = STATUS_META[t.status] ?? (urgentStyle ? STATUS_META.needs_reply : STATUS_META.idle);
    const isSelected = isTopicSelectionAllowed && t.id === activeTopicId;
    const unread = !isSelected && !t.archived && (t.unreadCount ?? 0) > 0;
    const isWorking = t.status === "working";
    const isUrgentStatus = t.status === "needs_reply" || t.status === "error";

    const isScheduledTopic = Boolean(t.scheduleId) || Boolean(boundScheduleTopicIds?.has(t.id));

    if (urgentStyle && isUrgentStatus) {
      return (
        <div
          key={t.id}
          className={`topic-row${isSelected ? " is-selected" : ""}`}
          onClick={() => onSelectTopic(t.id)}
        >
          <div className="topic-row-top">
            <span className="dot" style={{ background: st.color }} />
            <span className="topic-row-title">{t.title}</span>
            {isScheduledTopic && <Clock size={11} className="topic-row-clock" aria-label="定时任务话题" />}
            {t.pinned && <Pin size={11} className="topic-row-pin" aria-label="已置顶" />}
            <div className="topic-row-actions" onClick={(e) => e.stopPropagation()}>
              <button
                type="button"
                className="icon-btn sb-row-act"
                title={t.pinned ? "取消置顶" : "置顶"}
                onClick={() => onTogglePin(t)}
              >
                <Pin size={12} />
              </button>
              <button
                type="button"
                className="icon-btn sb-row-act"
                title="归档话题（隐藏但可搜索）"
                aria-label="归档话题"
                onClick={() => onArchiveTopic(t)}
              >
                <Archive size={12} />
              </button>
            </div>
          </div>
          <div
            className={`topic-row-sub${t.status === "error" ? " is-error" : " is-urgent"}`}
          >
            {t.needsReplyNote || t.statusNote || st.label}
          </div>
        </div>
      );
    }

    return (
      <div
        key={t.id}
        className={`topic-row is-compact${isSelected ? " is-selected" : ""}${unread ? " is-unread" : ""}${t.archived ? " is-archived" : ""}`}
        onClick={() => onSelectTopic(t.id)}
      >
        <div className="topic-row-top">
          {isWorking && (
            <span className="dot is-breathing" style={{ background: st.color }} />
          )}
          {!isWorking && isUrgentStatus && (
            <span className="dot" style={{ background: st.color }} />
          )}
          <span className="topic-row-title">{t.title}</span>
          {isScheduledTopic && (
            <Clock size={11} className="topic-row-clock" aria-label="定时任务话题" />
          )}
          {t.archived && (
            <Archive size={11} className="topic-row-archived-ico" aria-label="已归档" />
          )}
          {t.pinned && !t.archived && (
            <Pin size={11} className="topic-row-pin" aria-label="已置顶" />
          )}
          {unread && (
            <span className="topic-row-unread" title={`${t.unreadCount} 条未读消息`}>
              {t.unreadCount > 99 ? "99+" : t.unreadCount}
            </span>
          )}
          <div className="topic-row-actions" onClick={(e) => e.stopPropagation()}>
            {!t.archived && (
              <button
                type="button"
                className="icon-btn sb-row-act"
                title={t.pinned ? "取消置顶" : "置顶"}
                onClick={() => onTogglePin(t)}
              >
                <Pin size={12} />
              </button>
            )}
            {t.archived ? (
              onUnarchiveTopic && (
                <button
                  type="button"
                  className="icon-btn sb-row-act"
                  title="恢复到活跃话题"
                  aria-label="取消归档"
                  onClick={() => onUnarchiveTopic(t)}
                >
                  <ArchiveRestore size={12} />
                </button>
              )
            ) : (
              <button
                type="button"
                className="icon-btn sb-row-act"
                title="归档话题（隐藏但可搜索）"
                aria-label="归档话题"
                onClick={() => onArchiveTopic(t)}
              >
                <Archive size={12} />
              </button>
            )}
          </div>
        </div>
      </div>
    );
  };

  const showProjectSection =
    filterProjects.length > 0 ||
    unassignedCount > 0 ||
    filter.projectIds.length > 0;
  const showAgentSection = agents.length > 0;

  return (
    <aside className="sidebar" ref={sidebarRef}>
      <div className="sb-search-strip">
        <div className="sb-search-box">
          <Search size={13} className="sb-search-icon" />
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (isImeComposing(e)) return;
              if (e.key === "Enter" && query.trim()) {
                e.preventDefault();
                onOpenSearch(query.trim());
              }
            }}
            placeholder="查找话题..."
            aria-label="查找话题"
          />
          {query ? (
            <button
              type="button"
              className="sb-search-clear"
              title="清空搜索"
              onClick={() => setQuery("")}
            >
              <X size={12} />
            </button>
          ) : (
            <button
              type="button"
              className="sb-search-kbd"
              title="全局搜索消息（⌘K）"
              onClick={() => onOpenSearch("")}
            >
              ⌘K
            </button>
          )}
        </div>
        {onToggleMute && (
          <button
            type="button"
            className={`icon-btn sb-mute-btn${notificationsMuted ? " is-muted" : ""}`}
            title={
              notificationsMuted
                ? "提醒已静音 · 点击恢复桌面通知与提示音"
                : "临时静音（暂停桌面通知与提示音）"
            }
            aria-label={notificationsMuted ? "恢复提醒" : "临时静音"}
            aria-pressed={notificationsMuted}
            onClick={onToggleMute}
          >
            {notificationsMuted ? <BellOff size={15} /> : <Bell size={15} />}
          </button>
        )}
      </div>

      <div className="sb-nav">
        <button
          type="button"
          className={`sb-nav-item${worksActive ? " is-selected" : ""}`}
          onClick={onOpenWorks}
          title="全局作品库"
        >
          <Layers size={15} strokeWidth={1.8} />
          <span>作品</span>
          {worksCount > 0 && <span className="sb-nav-count">{worksCount}</span>}
        </button>
        <button
          type="button"
          className={`sb-nav-item${libraryActive ? " is-selected" : ""}`}
          onClick={onOpenLibrary}
          title="指令集 · Skills · MCP · 项目配置"
        >
          <BookMarked size={15} strokeWidth={1.8} />
          <span>资源库</span>
          {libraryCount > 0 && <span className="sb-nav-count">{libraryCount}</span>}
        </button>
        <button
          type="button"
          className={`sb-nav-item${usageActive ? " is-selected" : ""}`}
          onClick={onOpenUsage}
          title="用量、花费与本机订阅额度"
        >
          <BarChart3 size={15} strokeWidth={1.8} />
          <span>用量</span>
        </button>
        <button
          type="button"
          className={`sb-nav-item${dataActive ? " is-selected" : ""}`}
          onClick={onOpenData}
          title="猫猫共享 SQLite 数据（只读）"
        >
          <Database size={15} strokeWidth={1.8} />
          <span>数据</span>
          {dataLivePulse && <span className="sb-nav-live-dot" aria-hidden="true" />}
          {dataCount > 0 && <span className="sb-nav-count">{dataCount}</span>}
        </button>
        <button
          type="button"
          className={`sb-nav-item${schedulesActive ? " is-selected" : ""}`}
          onClick={onOpenSchedules}
          title="定时任务（自动唤醒话题与执行记录）"
        >
          <Clock size={15} strokeWidth={1.8} />
          <span>定时任务</span>
          {schedulesRunning && <span className="sb-nav-live-dot is-breathing" aria-hidden="true" />}
          {schedulesCount > 0 && <span className="sb-nav-count">{schedulesCount}</span>}
        </button>
      </div>

      <div className="topic-list" ref={listRef}>
        {!hasAnyTopicsInWorkspace && !filterActive && (
          <div className="sb-empty">
            {query.trim() ? "没有匹配的话题" : styleCopy.emptyTopicsLabel}
          </div>
        )}

        {urgentList.length > 0 && (
          <div className="sb-section">
            <div className="sb-section-head">
              <span>待我回复</span>
              <span>{urgentList.length}</span>
            </div>
            {urgentList.map((t) => renderTopicRow(t, true))}
          </div>
        )}

        {showMainSection && (
          <div className="sb-section">
            <div className="sb-section-head">
              <span>{mainSectionTitle}</span>
              <span className="sb-section-head-right">
                <span>{mainSectionCount}</span>
                <button
                  ref={filterBtnRef}
                  type="button"
                  className={`sb-filter-btn${filterOpen ? " is-open" : ""}${filterActive ? " has-filter" : ""}`}
                  title="筛选话题（状态 · 项目 · 成员）"
                  aria-label="筛选话题"
                  aria-expanded={filterOpen}
                  aria-haspopup="dialog"
                  onClick={() => setFilterOpen((v) => !v)}
                >
                  <ListFilter size={13} />
                </button>
              </span>
            </div>

            {filterActive && (
              <div className="sb-active-chips">
                {filter.status && (() => {
                  const m = STATUS_CHIP_META[filter.status];
                  return (
                    <button
                      type="button"
                      className="sb-filter-chip"
                      title="点击移除状态筛选"
                      onClick={() => toggleStatus(filter.status as Exclude<TopicStatusFilter, "">)}
                    >
                      {m.dot && (
                        <span
                          className="dot sb-chip-dot"
                          style={{ background: m.dot }}
                        />
                      )}
                      {m.icon === "pin" && <Pin size={10} />}
                      {m.icon === "archive" && <Archive size={10} />}
                      <span className="sb-filter-chip-txt">{m.label}</span>
                      <span className="sb-filter-chip-x">
                        <X size={10} />
                      </span>
                    </button>
                  );
                })()}

                {filter.projectIds.map((pid) => {
                  const label =
                    pid === NO_PROJECT_FILTER
                      ? "未关联项目"
                      : (projectNameById.get(pid) ?? pid);
                  return (
                    <button
                      key={pid}
                      type="button"
                      className="sb-filter-chip"
                      title="点击移除项目筛选"
                      onClick={() => toggleProject(pid)}
                    >
                      {pid === NO_PROJECT_FILTER ? (
                        <Inbox size={11} />
                      ) : (
                        <Folder size={11} />
                      )}
                      <span className="sb-filter-chip-txt">{label}</span>
                      <span className="sb-filter-chip-x">
                        <X size={10} />
                      </span>
                    </button>
                  );
                })}

                {filter.agentIds.map((aid) => {
                  const ag = agentById.get(aid);
                  const label = ag?.displayName || ag?.name || aid;
                  return (
                    <button
                      key={aid}
                      type="button"
                      className="sb-filter-chip"
                      title="点击移除成员筛选"
                      onClick={() => toggleAgent(aid)}
                    >
                      <AgentAvatar agent={ag} size={14} />
                      <span className="sb-filter-chip-txt">{label}</span>
                      <span className="sb-filter-chip-x">
                        <X size={10} />
                      </span>
                    </button>
                  );
                })}

                <button
                  type="button"
                  className="sb-chips-clear"
                  onClick={resetFilters}
                >
                  清除
                </button>
              </div>
            )}

            {mainList.length > 0 ? (
              mainList.map((t) => renderTopicRow(t, filterActive))
            ) : filterActive || query.trim() ? (
              <div className="sb-empty">
                <span>当前条件下没有匹配的话题</span>
                {filterActive && (
                  <button
                    type="button"
                    className="sb-empty-reset"
                    onClick={resetFilters}
                  >
                    清空筛选
                  </button>
                )}
              </div>
            ) : urgentList.length === 0 ? (
              <div className="sb-empty">
                <span>暂无活跃话题</span>
              </div>
            ) : null}
          </div>
        )}
      </div>

      <div className="sb-footer">
        <button
          type="button"
          className={`sb-new-topic-btn${newTopicActive ? " is-active" : ""}`}
          title="新建话题"
          onClick={onNewTopic}
        >
          <Plus size={15} strokeWidth={2} />
          <span>新话题</span>
        </button>
        <button
          type="button"
          className="icon-btn sb-settings-btn"
          title="设置（通用 · 成员 · 账号 · 外部事件）"
          aria-label="设置"
          onClick={onOpenSettings}
        >
          <Settings size={15} />
        </button>
      </div>

      {filterOpen &&
        createPortal(
          <div
            ref={popRef}
            className="custom-pop sb-filter-pop"
            role="dialog"
            aria-label="筛选话题"
            style={
              popPos
                ? { left: `${popPos.left}px`, top: `${popPos.top}px` }
                : { left: "14px", top: "240px", visibility: "hidden" }
            }
          >
            <div className="custom-pop-sec">状态</div>
            <div className="sb-filter-status-grid">
              <button
                type="button"
                className={`sb-filter-status-opt${filter.status === "working" ? " is-active" : ""}`}
                onClick={() => toggleStatus("working")}
              >
                <span className="dot" style={{ background: "var(--blue)" }} />
                <span>干活中</span>
                <span className="sb-filter-cnt">{statusCounts.working}</span>
              </button>
              <button
                type="button"
                className={`sb-filter-status-opt${filter.status === "unread" ? " is-active" : ""}`}
                onClick={() => toggleStatus("unread")}
              >
                <span
                  className="dot"
                  style={{ background: "var(--blue)", opacity: 0.55 }}
                />
                <span>未读</span>
                <span className="sb-filter-cnt">{statusCounts.unread}</span>
              </button>
              <button
                type="button"
                className={`sb-filter-status-opt${filter.status === "needs_reply" ? " is-active" : ""}`}
                onClick={() => toggleStatus("needs_reply")}
              >
                <span className="dot" style={{ background: "var(--amber)" }} />
                <span>待回复</span>
                <span className="sb-filter-cnt">{statusCounts.needsReply}</span>
              </button>
              <button
                type="button"
                className={`sb-filter-status-opt${filter.status === "pinned" ? " is-active" : ""}`}
                onClick={() => toggleStatus("pinned")}
              >
                <Pin size={11} />
                <span>已置顶</span>
                <span className="sb-filter-cnt">{statusCounts.pinned}</span>
              </button>
              <button
                type="button"
                className={`sb-filter-status-opt is-full${filter.status === "archived" ? " is-active" : ""}`}
                onClick={() => toggleStatus("archived")}
              >
                <Archive size={11} />
                <span>已归档</span>
                <span className="sb-filter-cnt">{statusCounts.archived}</span>
              </button>
            </div>

            {showProjectSection && (
              <>
                <div className="custom-pop-div" />
                <div className="custom-pop-sec">项目</div>
                <div className="sb-filter-proj-list thin-scroll">
                  {filterProjects.map((p) => {
                    const active = filter.projectIds.includes(p.id);
                    return (
                      <button
                        key={p.id}
                        type="button"
                        className={`custom-pop-item sb-filter-proj-row${active ? " is-active" : ""}`}
                        onClick={() => toggleProject(p.id)}
                      >
                        <Folder size={13} className="sb-filter-row-ico" />
                        <span className="sb-filter-row-label">{p.name}</span>
                        <span className="sb-filter-cnt">{p.count}</span>
                        <span className="sb-filter-check">
                          {active && <Check size={12} />}
                        </span>
                      </button>
                    );
                  })}
                  {(unassignedCount > 0 ||
                    filter.projectIds.includes(NO_PROJECT_FILTER)) && (
                    <button
                      type="button"
                      className={`custom-pop-item sb-filter-proj-row${filter.projectIds.includes(NO_PROJECT_FILTER) ? " is-active" : ""}`}
                      onClick={() => toggleProject(NO_PROJECT_FILTER)}
                    >
                      <Inbox size={13} className="sb-filter-row-ico" />
                      <span className="sb-filter-row-label">未关联项目</span>
                      <span className="sb-filter-cnt">{unassignedCount}</span>
                      <span className="sb-filter-check">
                        {filter.projectIds.includes(NO_PROJECT_FILTER) && (
                          <Check size={12} />
                        )}
                      </span>
                    </button>
                  )}
                </div>
              </>
            )}

            {showAgentSection && (
              <>
                <div className="custom-pop-div" />
                <div className="custom-pop-sec">成员 / 统筹</div>
                <div className="sb-filter-avatar-row">
                  {agents.map((ag) => {
                    const active = filter.agentIds.includes(ag.id);
                    const name = ag.displayName || ag.name;
                    return (
                      <button
                        key={ag.id}
                        type="button"
                        className={`sb-filter-avatar-btn${active ? " is-active" : ""}`}
                        title={active ? `取消筛选 ${name}` : `按 ${name} 筛选`}
                        aria-label={name}
                        aria-pressed={active}
                        onClick={() => toggleAgent(ag.id)}
                      >
                        <AgentAvatar agent={ag} size={24} />
                        {active && (
                          <span className="sb-filter-avatar-badge" aria-hidden="true">
                            <Check size={8} strokeWidth={2.8} />
                          </span>
                        )}
                      </button>
                    );
                  })}
                </div>
              </>
            )}

            {filterActive && (
              <>
                <div className="custom-pop-div" />
                <div className="sb-filter-pop-foot">
                  <span>匹配 {mainList.length} 个话题</span>
                  <button
                    type="button"
                    className="sb-filter-reset-link"
                    onClick={resetFilters}
                  >
                    重置筛选
                  </button>
                </div>
              </>
            )}
          </div>,
          document.body,
        )}
    </aside>
  );
}
