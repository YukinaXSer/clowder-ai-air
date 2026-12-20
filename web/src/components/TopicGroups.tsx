import { useCallback, useEffect, useRef, useState } from "react";
import {
  api,
  subscribeGlobalEvents,
  type GroupChanges,
  type GroupResult,
  type Project,
  type SuggestTask,
  type Topic,
} from "../lib/api";
import { useI18n } from "../lib/i18n";
import { selectedGroupTopics } from "../lib/sidebarView";
import {
  createSuggestTaskRefreshController,
  type SuggestTaskRefreshController,
} from "../lib/smartGroups";
import type { SmartContext } from "./SmartGroups";
import {
  TopicGroupActionsButton,
  TopicGroupBatchList,
  TopicGroupNameForm,
  TopicGroupProgressButton,
  TopicGroupSectionView,
  TopicGroupsOverlay,
  type TopicGroupBatch,
  type TopicGroupPanel,
} from "./TopicGroupsViews";
import "./TopicGroups.css";

function applySuggestTaskState(
  prev: Record<string, SuggestTask>,
  id: string,
  v?: SuggestTask,
): Record<string, SuggestTask> {
  const next = { ...prev };
  if (!v || v.status === "canceled" || v.status === "idle") delete next[id];
  else next[id] = v;
  return next;
}

function useSuggestTaskTracker(onError: (msg: string) => void) {
  const [smart, setSmart] = useState<Project>();
  const [tasks, setTasks] = useState<Record<string, SuggestTask>>({});
  const controllerRef = useRef<SuggestTaskRefreshController<SuggestTask> | null>(null);
  if (controllerRef.current === null) {
    controllerRef.current = createSuggestTaskRefreshController(
      (id) => api.getSuggestGroupsStatus(id),
      (id, v) => setTasks((prev) => applySuggestTaskState(prev, id, v)),
    );
  }
  const controller = controllerRef.current;

  useEffect(() => {
    controller.activate();
    const off = subscribeGlobalEvents({
      onSuggestUpdated: (v) => {
        void controller.refresh(v.projectId).catch(() => {});
      },
    });
    return () => {
      off();
      controller.dispose();
    };
  }, [controller]);

  const advance = useCallback((id: string) => controller.markMutation(id), [controller]);

  const update = useCallback(
    (id: string, v?: SuggestTask) => {
      controller.markMutation(id);
      setTasks((prev) => applySuggestTaskState(prev, id, v));
    },
    [controller],
  );

  async function openSmart(project: Project) {
    try {
      await controller.refresh(project.id);
      setSmart(project);
    } catch (e) {
      onError(String(e));
    }
  }

  const active = Object.keys(tasks)
    .filter((id) => tasks[id].status === "running")
    .join(",");

  useEffect(() => {
    const ids = active ? active.split(",") : [];
    controller.syncPolling(ids, 3000);
  }, [active, controller]);

  return { smart, setSmart, tasks, advance, update, openSmart };
}

interface TopicGroupsMutationDeps {
  smart?: Project;
  setSmart: (p?: Project) => void;
  batch?: TopicGroupBatch;
  setBatch: (b?: TopicGroupBatch) => void;
  open: (next?: TopicGroupPanel) => void;
  updateTask: (id: string, v?: SuggestTask) => void;
  sync: (result: Project | GroupResult) => void;
  expand: (id: string, name: string) => void;
  onDeleteProject?: (project: Project) => Promise<void>;
  setToast: (t?: { text: string; undo?: () => void }) => void;
  setError: (e: string) => void;
}

function useTopicGroupsMutations(deps: TopicGroupsMutationDeps) {
  const { smart, setSmart, batch, setBatch, open, updateTask, sync, expand, onDeleteProject, setToast, setError } = deps;
  const { L } = useI18n();
  const [busy, setBusy] = useState(false);

  async function deleteProject(project: Project) {
    if (busy || !onDeleteProject) return;
    setBusy(true);
    setError("");
    setToast(undefined);
    try {
      await onDeleteProject(project);
      open();
      if (smart?.id === project.id) setSmart(undefined);
      if (batch?.project.id === project.id) setBatch(undefined);
      updateTask(project.id);
      setToast({
        text: L(`已移除项目「${project.name}」登记`, `Removed "${project.name}" from project list`),
      });
    } catch {
      setError(L("移除失败，请重试", "Remove failed. Retry."));
    } finally {
      setBusy(false);
    }
  }

  async function save(
    project: Project,
    method: string,
    data: GroupChanges | { name: string } | { fromName: string; toName: string },
    target = "",
    undo = false,
  ) {
    if (busy) return;
    setBusy(true);
    setError("");
    setToast(undefined);
    try {
      const result = await api.changeGroups(project.id, method, data);
      sync(result);
      if (!undo) {
        open();
        if (smart) updateTask(smart.id);
        setSmart(undefined);
        setBatch(undefined);
        expand(project.id, target);
      }
      setToast({
        text: undo ? L("已撤销", "Undone") : L("已更新分组", "Groups updated"),
        undo:
          !undo && "previous" in result && Object.keys(result.previous).length > 0
            ? () => save(project, "apply", result.previous, "", true)
            : undefined,
      });
    } catch (e) {
      const message = String(e).includes("Group changed")
        ? L("分组重名或归属已变化，请检查后重试", "Name taken or membership changed. Check and retry.")
        : L("保存失败，请重试", "Save failed. Retry.");
      if (undo) setToast({ text: message });
      else setError(message);
    } finally {
      setBusy(false);
    }
  }

  function move(project: Project, topics: Topic[], name: string, create = false) {
    void save(
      project,
      "apply",
      {
        addGroups: create ? [name] : [],
        assignments: topics.map((t) => ({
          topicId: t.id,
          groupName: name,
          expectedGroupName: t.groupName ?? "",
        })),
      },
      name,
    );
  }

  return { busy, deleteProject, save, move };
}

function useTopicGroupsPanelEffects() {
  const [panel, setPanel] = useState<TopicGroupPanel>();
  const [batch, setBatch] = useState<TopicGroupBatch>();
  const [toast, setToast] = useState<{ text: string; undo?: () => void }>();
  const [error, setError] = useState("");

  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(undefined), 8000);
    return () => clearTimeout(timer);
  }, [toast]);

  function open(next?: TopicGroupPanel) {
    setPanel(next);
    setError("");
  }

  useEffect(() => {
    if (panel?.mode !== "edit" || !panel.name) return;
    const cancel = (e: KeyboardEvent) => {
      if (e.key === "Escape") setPanel(undefined);
    };
    window.addEventListener("keydown", cancel);
    return () => window.removeEventListener("keydown", cancel);
  }, [panel]);

  return { panel, open, batch, setBatch, toast, setToast, error, setError };
}

interface TopicGroupRendererDeps {
  items: Topic[];
  pool: Topic[];
  projects: Project[];
  context: SmartContext;
  newTopic: (id: string) => void;
  onDeleteProject?: (project: Project) => Promise<void>;
  ui: ReturnType<typeof useTopicGroupsPanelEffects>;
  tracker: ReturnType<typeof useSuggestTaskTracker>;
  busy: boolean;
  deleteProject: (project: Project) => Promise<void>;
  save: (
    project: Project,
    method: string,
    data: GroupChanges | { name: string } | { fromName: string; toName: string },
    target?: string,
    undo?: boolean,
  ) => Promise<void>;
  move: (project: Project, topics: Topic[], name: string, create?: boolean) => void;
}

function buildTopicGroupOverlay(
  deps: TopicGroupRendererDeps,
  latest: (p: Project) => Project,
  hasTopics: (p: Project) => boolean,
  organize: (p: Project, target?: string, ids?: string[]) => void,
  renderNameForm: (p: TopicGroupPanel) => React.ReactNode,
) {
  const { pool, context, newTopic, onDeleteProject, ui, tracker, busy, deleteProject, save, move } = deps;
  return (
    <TopicGroupsOverlay
      smart={tracker.smart}
      tasks={tracker.tasks}
      context={context}
      panel={ui.panel}
      pool={pool}
      busy={busy}
      error={ui.error}
      toast={ui.toast}
      canDeleteProject={Boolean(onDeleteProject)}
      latest={latest}
      hasTopics={hasTopics}
      advance={tracker.advance}
      updateTask={tracker.update}
      clearError={() => ui.setError("")}
      closeSmart={() => {
        tracker.setSmart(undefined);
        ui.setError("");
      }}
      newTopic={newTopic}
      onApplySmart={(proj, changes) =>
        save(proj, "apply", changes, changes.assignments?.[0]?.groupName)
      }
      onOpenPanel={ui.open}
      onOrganize={organize}
      onOpenSmart={(proj) => void tracker.openSmart(proj)}
      onDeleteProject={(proj) => void deleteProject(proj)}
      onDissolveGroup={(proj, groupName) => void save(proj, "DELETE", { name: groupName })}
      onMove={move}
      renderNameForm={renderNameForm}
    />
  );
}

function buildTopicGroupRenderers(deps: TopicGroupRendererDeps) {
  const { items, pool, projects, newTopic, ui, tracker, busy, save, move } = deps;
  const latest = (project: Project) => projects.find((p) => p.id === project.id) ?? project;
  const hasTopics = (project: Project) => pool.some((t) => t.projects[0]?.id === project.id);

  function organize(project: Project, target?: string, ids: string[] = []) {
    ui.open();
    ui.setToast(undefined);
    if (!hasTopics(project)) {
      newTopic(project.id);
      return;
    }
    ui.setBatch({ project, target, ids });
  }

  const rows = items.filter((t) => t.projects[0]?.id === ui.batch?.project.id);
  const selected = ui.batch ? selectedGroupTopics(pool, ui.batch.project.id, ui.batch.ids) : [];
  const allVisible = rows.length > 0 && rows.every((t) => ui.batch?.ids.includes(t.id));

  const renderNameForm = (p: TopicGroupPanel) => (
    <TopicGroupNameForm
      panel={p}
      busy={busy}
      onClose={() => ui.open()}
      onMoveCreate={(proj, topics, n) => move(proj, topics, n, true)}
      onRename={(proj, fromName, toName) => void save(proj, "PATCH", { fromName, toName }, toName)}
      onCreate={(proj, n) => void save(proj, "POST", { name: n }, n)}
    />
  );

  return {
    progress: (project: Project) => {
      const task = tracker.tasks[project.id];
      return task ? (
        <TopicGroupProgressButton task={task} onOpen={() => void tracker.openSmart(project)} />
      ) : null;
    },
    actions: (project: Project, name?: string) => (
      <TopicGroupActionsButton project={project} name={name} onOpen={ui.open} />
    ),
    section: (
      project: Project,
      name: string,
      topics: Topic[],
      closed: boolean,
      toggle: () => void,
      children: React.ReactNode,
    ) => (
      <TopicGroupSectionView
        key={name}
        project={project}
        name={name}
        topics={topics}
        closed={closed}
        toggle={toggle}
        panel={ui.panel}
        error={ui.error}
        hasProjectTopics={hasTopics(project)}
        renderNameForm={renderNameForm}
        onOpen={ui.open}
        onOrganize={(proj, target) => organize(proj, target)}
      >
        {children}
      </TopicGroupSectionView>
    ),
    batchList: ui.batch && (
      <TopicGroupBatchList
        batch={ui.batch}
        rows={rows}
        selected={selected}
        allVisible={allVisible}
        panel={ui.panel}
        error={ui.error}
        busy={busy}
        setBatch={ui.setBatch}
        onEnd={() => {
          ui.setBatch(undefined);
          ui.open();
        }}
        onMove={(proj, topics, name) => move(proj, topics, name)}
        onOpenMovePanel={(x, y) =>
          ui.open({ project: ui.batch!.project, topics: selected, mode: "move", x, y })
        }
      />
    ),
    context: (t: Topic, organizeAll: boolean) => {
      const project = latest(t.projects[0]);
      if (organizeAll) organize(project, undefined, [t.id]);
      else ui.open({ project, topics: [t], mode: "move", x: 16, y: innerHeight / 3 });
    },
    overlay: buildTopicGroupOverlay(deps, latest, hasTopics, organize, renderNameForm),
  };
}

export function useTopicGroups(
  items: Topic[],
  pool: Topic[],
  projects: Project[],
  context: SmartContext,
  sync: (result: Project | GroupResult) => void,
  newTopic: (id: string) => void,
  expand: (id: string, name: string) => void,
  onDeleteProject?: (project: Project) => Promise<void>,
) {
  const ui = useTopicGroupsPanelEffects();
  const tracker = useSuggestTaskTracker((text) => ui.setToast({ text }));
  const mutations = useTopicGroupsMutations({
    smart: tracker.smart,
    setSmart: tracker.setSmart,
    batch: ui.batch,
    setBatch: ui.setBatch,
    open: ui.open,
    updateTask: tracker.update,
    sync,
    expand,
    onDeleteProject,
    setToast: ui.setToast,
    setError: ui.setError,
  });

  return buildTopicGroupRenderers({
    items,
    pool,
    projects,
    context,
    newTopic,
    onDeleteProject,
    ui,
    tracker,
    ...mutations,
  });
}
