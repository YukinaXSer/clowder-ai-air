import { useCallback, useEffect, useMemo, useState } from "react";
import type { Agent, Project, Topic } from "../../lib/api";
import {
  buildSidebarProjectGroups,
  canDragProjectGroups,
  getPrimaryProjectId,
  NO_PROJECT_GROUP_ID,
  readCollapsedProjectIds,
  readSidebarProjectOrder,
  readSidebarViewPrefs,
  writeCollapsedProjectIds,
  writeSidebarViewPrefs,
  type SidebarViewPrefs,
  type TopicGroupBy,
} from "../../lib/sidebarView";
import {
  collectFilterProjects,
  compareTopicsBySort,
  computeTopicStatusCounts,
  EMPTY_TOPIC_FILTER,
  filterTopics,
  hasActiveTopicFilter,
  type TopicFilterState,
  type TopicSortBy,
  type TopicStatusFilter,
} from "../../lib/topicFilter";
import {
  ancestorTopicIdsForTopic,
  buildSidebarTreeRows,
  type SidebarTopUnit,
  type SidebarTreeRow,
} from "../../lib/topicTree";

const COLLAPSED_PARENTS_STORAGE_KEY = "clowder.collapsedParentIds.v1";

function readCollapsedParentIds(): Record<string, boolean> {
  try {
    const raw = window.localStorage.getItem(COLLAPSED_PARENTS_STORAGE_KEY);
    return raw ? (JSON.parse(raw) as Record<string, boolean>) : {};
  } catch {
    return {};
  }
}

function writeCollapsedParentIds(next: Record<string, boolean>) {
  try {
    window.localStorage.setItem(COLLAPSED_PARENTS_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // ignore storage quota errors
  }
}

function useAutoExpandActiveTopic({
  activeTopicId,
  useProjectGroups,
  topics,
  archivedTopics,
  setCollapsedProjectIds,
  setCollapsedParentIds,
}: {
  activeTopicId: string | null;
  useProjectGroups: boolean;
  topics: Topic[];
  archivedTopics: Topic[];
  setCollapsedProjectIds: React.Dispatch<React.SetStateAction<Record<string, boolean>>>;
  setCollapsedParentIds: React.Dispatch<React.SetStateAction<Record<string, boolean>>>;
}) {
  useEffect(() => {
    if (!activeTopicId) return;
    const active =
      topics.find((t) => t.id === activeTopicId) ??
      archivedTopics.find((t) => t.id === activeTopicId);
    if (!active) return;

    if (useProjectGroups) {
      const pid = getPrimaryProjectId(active);
      setCollapsedProjectIds((prev) => {
        const key = pid + "::" + (active.groupName ?? "");
        if (!prev[pid] && !prev[key]) return prev;
        const next = { ...prev, [pid]: false, [key]: false };
        writeCollapsedProjectIds(next);
        return next;
      });
    }

    if (!active.sourceTopicId) return;
    const toExpand = ancestorTopicIdsForTopic(active, topics);
    if (toExpand.length === 0) return;
    setCollapsedParentIds((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const id of toExpand) {
        if (next[id]) {
          next[id] = false;
          changed = true;
        }
      }
      if (!changed) return prev;
      writeCollapsedParentIds(next);
      return next;
    });
  }, [activeTopicId, useProjectGroups, topics, archivedTopics, setCollapsedProjectIds, setCollapsedParentIds]);
}

function useSidebarFilterState({
  topics,
  archivedTopics,
  agents,
  companionTopicId,
  sortBy,
}: {
  topics: Topic[];
  archivedTopics: Topic[];
  agents: Agent[];
  companionTopicId: string;
  sortBy: TopicSortBy;
}) {
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<TopicFilterState>(EMPTY_TOPIC_FILTER);

  const filterActive = hasActiveTopicFilter(filter);
  const archivedOnly = filter.status === "archived";
  const dragGuard = useMemo(
    () => ({ filterActive, query, archivedOnly }),
    [filterActive, query, archivedOnly],
  );

  const { pool, items: filteredItems } = useMemo(
    () => filterTopics(topics, archivedTopics, query, filter, companionTopicId),
    [topics, archivedTopics, query, filter, companionTopicId],
  );

  const mainList = useMemo(
    () => [...filteredItems].sort((a, b) => compareTopicsBySort(a, b, sortBy)),
    [filteredItems, sortBy],
  );

  const statusCounts = useMemo(
    () => computeTopicStatusCounts(topics, archivedTopics),
    [topics, archivedTopics],
  );
  const { projects: filterProjects, unassignedCount } = useMemo(
    () => collectFilterProjects(pool),
    [pool],
  );
  const projectNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const topic of topics) {
      for (const p of topic.projects) map.set(p.id, p.name);
    }
    for (const topic of archivedTopics) {
      for (const p of topic.projects) {
        if (!map.has(p.id)) map.set(p.id, p.name);
      }
    }
    return map;
  }, [topics, archivedTopics]);

  const agentById = useMemo(() => new Map(agents.map((ag) => [ag.id, ag])), [agents]);

  const toggleStatus = (next: Exclude<TopicStatusFilter, "">) => {
    setFilter((prev) => ({ ...prev, status: prev.status === next ? "" : next }));
  };
  const toggleProject = (projectId: string) => {
    setFilter((prev) => ({
      ...prev,
      projectIds: prev.projectIds.includes(projectId)
        ? prev.projectIds.filter((id) => id !== projectId)
        : [...prev.projectIds, projectId],
    }));
  };
  const toggleAgent = (agentId: string) => {
    setFilter((prev) => ({
      ...prev,
      agentIds: prev.agentIds.includes(agentId)
        ? prev.agentIds.filter((id) => id !== agentId)
        : [...prev.agentIds, agentId],
    }));
  };
  const resetFilters = () => setFilter(EMPTY_TOPIC_FILTER);

  return {
    query,
    setQuery,
    filter,
    filterActive,
    archivedOnly,
    dragGuard,
    pool,
    filteredItems,
    mainList,
    statusCounts,
    filterProjects,
    unassignedCount,
    projectNameById,
    agentById,
    toggleStatus,
    toggleProject,
    toggleAgent,
    resetFilters,
  };
}

function useSidebarPrefsState() {
  const [viewPrefs, setViewPrefs] = useState<SidebarViewPrefs>(() => readSidebarViewPrefs());
  const [projectOrder, setProjectOrder] = useState<string[]>(() => readSidebarProjectOrder());
  const [collapsedProjectIds, setCollapsedProjectIds] = useState<Record<string, boolean>>(() =>
    readCollapsedProjectIds(),
  );
  const [collapsedParentIds, setCollapsedParentIds] = useState<Record<string, boolean>>(() =>
    readCollapsedParentIds(),
  );

  const handleChangeGroupBy = useCallback((groupBy: TopicGroupBy) => {
    setViewPrefs((prev) => {
      if (prev.groupBy === groupBy) return prev;
      const next = { ...prev, groupBy };
      writeSidebarViewPrefs(next);
      return next;
    });
  }, []);

  const handleChangeSortBy = useCallback((sortBy: TopicSortBy) => {
    setViewPrefs((prev) => {
      if (prev.sortBy === sortBy) return prev;
      const next = { ...prev, sortBy };
      writeSidebarViewPrefs(next);
      return next;
    });
  }, []);

  const toggleProjectCollapsed = useCallback((projectId: string) => {
    setCollapsedProjectIds((prev) => {
      const next = { ...prev, [projectId]: !prev[projectId] };
      writeCollapsedProjectIds(next);
      return next;
    });
  }, []);

  const expandProjectSection = useCallback((projectId: string, sectionName: string) => {
    setCollapsedProjectIds((prev) => {
      const next = { ...prev, [projectId]: false, [projectId + "::" + sectionName]: false };
      writeCollapsedProjectIds(next);
      return next;
    });
  }, []);

  const toggleParentCollapsed = useCallback((parentId: string) => {
    setCollapsedParentIds((prev) => {
      const next = { ...prev, [parentId]: !prev[parentId] };
      writeCollapsedParentIds(next);
      return next;
    });
  }, []);

  return {
    viewPrefs,
    projectOrder,
    setProjectOrder,
    collapsedProjectIds,
    setCollapsedProjectIds,
    collapsedParentIds,
    setCollapsedParentIds,
    handleChangeGroupBy,
    handleChangeSortBy,
    toggleProjectCollapsed,
    expandProjectSection,
    toggleParentCollapsed,
  };
}

export function useSidebarState({
  projects,
  topics,
  archivedTopics,
  agents,
  activeTopicId,
  companionTopicId,
}: {
  projects: Project[];
  topics: Topic[];
  archivedTopics: Topic[];
  agents: Agent[];
  activeTopicId: string | null;
  companionTopicId: string;
}) {
  const prefs = useSidebarPrefsState();
  const filterState = useSidebarFilterState({
    topics,
    archivedTopics,
    agents,
    companionTopicId,
    sortBy: prefs.viewPrefs.sortBy,
  });

  const useProjectGroups = prefs.viewPrefs.groupBy === "project";
  const projectGroups = useMemo(
    () =>
      useProjectGroups
        ? buildSidebarProjectGroups(filterState.filteredItems, {
            projects,
            hideEmpty: filterState.filterActive || !!filterState.query.trim(),
            sortBy: prefs.viewPrefs.sortBy,
            projectOrder: prefs.projectOrder,
            collapsedProjectIds: prefs.collapsedProjectIds,
            collapsedParentIds: prefs.collapsedParentIds,
            activeTopicId,
          })
        : [],
    [useProjectGroups, projects, filterState.filterActive, filterState.query, filterState.filteredItems, prefs.viewPrefs.sortBy, prefs.projectOrder, prefs.collapsedProjectIds, prefs.collapsedParentIds, activeTopicId],
  );

  const useTopicTree = !useProjectGroups && !filterState.filterActive && !filterState.query.trim();
  const builtTree = useMemo(
    () =>
      useTopicTree
        ? buildSidebarTreeRows(filterState.filteredItems, prefs.collapsedParentIds, activeTopicId, {
            sortBy: prefs.viewPrefs.sortBy,
          })
        : { hasTreeBranches: false, units: [] as SidebarTopUnit[], rows: [] as SidebarTreeRow[] },
    [useTopicTree, filterState.filteredItems, prefs.collapsedParentIds, activeTopicId, prefs.viewPrefs.sortBy],
  );

  useAutoExpandActiveTopic({
    activeTopicId,
    useProjectGroups,
    topics,
    archivedTopics,
    setCollapsedProjectIds: prefs.setCollapsedProjectIds,
    setCollapsedParentIds: prefs.setCollapsedParentIds,
  });

  const draggableProjectIds = useMemo(
    () =>
      canDragProjectGroups(prefs.viewPrefs, filterState.dragGuard)
        ? projectGroups.filter((g) => g.id !== NO_PROJECT_GROUP_ID).map((g) => g.id)
        : [],
    [prefs.viewPrefs, filterState.dragGuard, projectGroups],
  );

  return {
    ...filterState,
    viewPrefs: prefs.viewPrefs,
    setProjectOrder: prefs.setProjectOrder,
    collapsedProjectIds: prefs.collapsedProjectIds,
    handleChangeGroupBy: prefs.handleChangeGroupBy,
    handleChangeSortBy: prefs.handleChangeSortBy,
    toggleProjectCollapsed: prefs.toggleProjectCollapsed,
    expandProjectSection: prefs.expandProjectSection,
    toggleParentCollapsed: prefs.toggleParentCollapsed,
    useProjectGroups,
    projectGroups,
    useTopicTree,
    builtTree,
    draggableProjectIds,
    canDragProjectsNow: draggableProjectIds.length > 1,
  };
}
