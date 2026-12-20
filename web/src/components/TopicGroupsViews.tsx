import { Check, ChevronRight, Ellipsis, FolderOpen, Plus, X } from "lucide-react";
import { createPortal } from "react-dom";
import type { GroupChanges, Project, SuggestTask, Topic } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { SmartGroups, type SmartContext } from "./SmartGroups";

export type TopicGroupPanel = {
  project: Project;
  mode: "actions" | "edit" | "move" | "remove" | "deleteProject";
  name?: string;
  topics?: Topic[];
  x: number;
  y: number;
};

export type TopicGroupBatch = {
  project: Project;
  target?: string;
  ids: string[];
};

export function TopicGroupNameForm({
  panel,
  busy,
  onClose,
  onMoveCreate,
  onRename,
  onCreate,
}: {
  panel: TopicGroupPanel;
  busy: boolean;
  onClose: () => void;
  onMoveCreate: (project: Project, topics: Topic[], name: string) => void;
  onRename: (project: Project, fromName: string, toName: string) => void;
  onCreate: (project: Project, name: string) => void;
}) {
  const { L } = useI18n();
  const { project, name, topics = [], mode } = panel;
  return (
    <form
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          onClose();
        }
      }}
      onSubmit={(e) => {
        e.preventDefault();
        const n = String(new FormData(e.currentTarget).get("name")).trim();
        if (!n) return;
        if (name === n) {
          onClose();
          return;
        }
        if (mode === "move") onMoveCreate(project, topics, n);
        else if (name) onRename(project, name, n);
        else onCreate(project, n);
      }}
    >
      <input
        name="name"
        autoFocus
        onFocus={(e) => e.target.select()}
        required
        maxLength={60}
        defaultValue={name}
        placeholder={L("分组名称", "Group name")}
      />
      {name && (
        <button type="button" onClick={onClose}>
          {L("取消", "Cancel")}
        </button>
      )}
      <button type="submit" disabled={busy}>
        {mode === "move" ? L("新建并移入", "Create & move") : L("保存", "Save")}
      </button>
    </form>
  );
}

interface TopicGroupPanelPopupProps {
  panel: TopicGroupPanel;
  project: Project;
  linkedTopicCount: number;
  hasProjectTopics: boolean;
  canDeleteProject: boolean;
  busy: boolean;
  error: string;
  onOpen: (next?: TopicGroupPanel) => void;
  onOrganize: (project: Project) => void;
  onOpenSmart: (project: Project) => void;
  onDeleteProject: (project: Project) => void;
  onDissolveGroup: (project: Project, name: string) => void;
  onMove: (project: Project, topics: Topic[], name: string) => void;
  renderNameForm: (p: TopicGroupPanel) => React.ReactNode;
}

function formatRemoveProjectCopy(
  projectName: string,
  linkedTopicCount: number,
  L: (zh: string, en: string) => string,
) {
  if (linkedTopicCount > 0) {
    return L(
      `移除项目「${projectName}」登记？将解绑关联的 ${linkedTopicCount} 个话题，本地目录与历史话题均会保留。`,
      `Remove "${projectName}"? ${linkedTopicCount} linked ${linkedTopicCount === 1 ? "topic" : "topics"} will be detached. Local files and topic history stay intact.`,
    );
  }
  return L(
    `移除项目「${projectName}」登记？仅从列表移除，本地目录与历史话题均会保留。`,
    `Remove "${projectName}" from the project list? Local files and topic history stay intact.`,
  );
}

function TopicGroupPanelBody({
  panel: p,
  project,
  linkedTopicCount,
  hasProjectTopics,
  canDeleteProject,
  busy,
  onOpen,
  onOrganize,
  onOpenSmart,
  onDeleteProject,
  onDissolveGroup,
  onMove,
}: Omit<TopicGroupPanelPopupProps, "error" | "renderNameForm">) {
  const { L } = useI18n();
  const { name, mode, topics = [] } = p;
  const button = (label: string, click: () => void, checked = false, danger = false) => (
    <button
      type="button"
      key={label}
      className="topic-ctx-item"
      data-danger={danger || undefined}
      disabled={busy || checked}
      onClick={click}
    >
      {checked && <Check size={14} />}
      <span>{label}</span>
    </button>
  );

  if (mode === "actions") {
    return (
      <>
        {button(name ? L("重命名", "Rename") : L("新建分组", "New group"), () =>
          onOpen({ ...p, mode: "edit" }),
        )}
        {name
          ? button(L("解散分组", "Dissolve group"), () => onOpen({ ...p, mode: "remove" }))
          : button(
              hasProjectTopics ? L("整理会话", "Organize topics") : L("新建话题", "New topic"),
              () => onOrganize(project),
            )}
        {!name &&
          button(L("智能分组", "Smart groups"), () => {
            onOpen();
            onOpenSmart(project);
          })}
        {!name && canDeleteProject && (
          <>
            <div className="topic-ctx-sep" />
            {button(L("移除项目登记", "Remove project"), () => onOpen({ ...p, mode: "deleteProject" }), false, true)}
          </>
        )}
      </>
    );
  }
  if (mode === "deleteProject") {
    return (
      <>
        <p>{formatRemoveProjectCopy(project.name, linkedTopicCount, L)}</p>
        {button(L("确认移除", "Remove"), () => onDeleteProject(project), false, true)}
        {button(L("取消", "Cancel"), () => onOpen())}
      </>
    );
  }
  if (mode === "remove") {
    return (
      <>
        <p>
          {L(
            "解散「" + name + "」？所有会话（含已归档）都会保留。",
            "Dissolve " + name + "? All topics, including archived ones, will stay.",
          )}
        </p>
        {button(L("确认解散", "Dissolve"), () => onDissolveGroup(project, name!), false, true)}
        {button(L("取消", "Cancel"), () => onOpen())}
      </>
    );
  }
  if (mode === "move") {
    return (
      <>
        {project.topicGroups?.map((n) =>
          button(n, () => onMove(project, topics, n), topics.every((t) => t.groupName === n)),
        )}
        {topics.some((t) => t.groupName) &&
          button(L("移出分组", "Remove from group"), () => onMove(project, topics, ""))}
      </>
    );
  }
  return null;
}

export function TopicGroupPanelPopup(props: TopicGroupPanelPopupProps) {
  const { panel: p, error, onOpen, renderNameForm } = props;
  return createPortal(
    <div
      className="tg-mask"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onOpen();
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") onOpen();
      }}
    >
      <div
        className="topic-ctx-menu tg-panel"
        ref={(el) => {
          if (el && !el.contains(document.activeElement)) el.focus();
        }}
        tabIndex={-1}
        style={{
          left: Math.max(6, Math.min(p.x, innerWidth - 254)),
          top: Math.max(6, Math.min(p.y, innerHeight - 320)),
        }}
      >
        <TopicGroupPanelBody {...props} />
        {(p.mode === "edit" || p.mode === "move") && renderNameForm(p)}
        {error && <small role="alert">{error}</small>}
      </div>
    </div>,
    document.body,
  );
}

export function TopicGroupActionsButton({
  project,
  name,
  onOpen,
}: {
  project: Project;
  name?: string;
  onOpen: (next: TopicGroupPanel) => void;
}) {
  const { L } = useI18n();
  function show(e: React.MouseEvent) {
    e.preventDefault();
    e.stopPropagation();
    const rect = e.currentTarget.getBoundingClientRect();
    const keyboard = !e.clientX && !e.clientY;
    onOpen({
      project,
      name,
      mode: "actions",
      x: keyboard ? rect.left : e.clientX,
      y: keyboard ? rect.bottom : e.clientY,
    });
  }
  return (
    <button
      type="button"
      className="tg-more"
      aria-label={L("分组操作", "Group actions")}
      onPointerDown={(e) => e.stopPropagation()}
      onClick={show}
      onContextMenu={show}
    >
      <Ellipsis size={15} />
    </button>
  );
}

export function TopicGroupSectionView({
  project,
  name,
  topics,
  closed,
  toggle,
  children,
  panel,
  error,
  hasProjectTopics,
  renderNameForm,
  onOpen,
  onOrganize,
}: {
  project: Project;
  name: string;
  topics: Topic[];
  closed: boolean;
  toggle: () => void;
  children: React.ReactNode;
  panel?: TopicGroupPanel;
  error: string;
  hasProjectTopics: boolean;
  renderNameForm: (p: TopicGroupPanel) => React.ReactNode;
  onOpen: (next: TopicGroupPanel) => void;
  onOrganize: (project: Project, target: string) => void;
}) {
  const { L } = useI18n();
  const isEditingInline =
    panel?.mode === "edit" && panel.name === name && panel.project.id === project.id;

  return (
    <div className="tg-section">
      {isEditingInline ? (
        <div className="tg-inline">
          {renderNameForm(panel)}
          {error && <small role="alert">{error}</small>}
        </div>
      ) : (
        <div
          className="tg-head"
          onContextMenu={(e) => {
            e.preventDefault();
            onOpen({
              project,
              name,
              mode: "actions",
              x: e.clientX,
              y: e.clientY,
            });
          }}
        >
          <button type="button" onClick={toggle} aria-expanded={!closed}>
            <ChevronRight size={13} style={{ transform: closed ? "" : "rotate(90deg)" }} />
            <FolderOpen size={14} />
            <span title={name}>{name}</span>
            {topics.length}
          </button>
          <TopicGroupActionsButton project={project} name={name} onOpen={onOpen} />
        </div>
      )}
      {!closed &&
        (topics.length ? (
          <div className="tg-members">{children}</div>
        ) : (
          <button
            type="button"
            className="tg-empty"
            onClick={() => onOrganize(project, name)}
          >
            <Plus size={13} />
            {hasProjectTopics ? L("选择会话移入", "Choose topics") : L("新建话题", "New topic")}
          </button>
        ))}
    </div>
  );
}

interface TopicGroupBatchListProps {
  batch: TopicGroupBatch;
  rows: Topic[];
  selected: Topic[];
  allVisible: boolean;
  panel?: TopicGroupPanel;
  error: string;
  busy: boolean;
  setBatch: (next: TopicGroupBatch) => void;
  onEnd: () => void;
  onMove: (project: Project, topics: Topic[], name: string) => void;
  onOpenMovePanel: (x: number, y: number) => void;
}

export function TopicGroupBatchList({
  batch,
  rows,
  selected,
  allVisible,
  panel,
  error,
  busy,
  setBatch,
  onEnd,
  onMove,
  onOpenMovePanel,
}: TopicGroupBatchListProps) {
  const { L } = useI18n();
  return (
    <>
      <div className="tg-tip">
        <span>
          {batch.target
            ? L("移入「" + batch.target + "」· 勾选下方会话", "Move to " + batch.target)
            : batch.project.name}
        </span>
        <button type="button" onClick={onEnd}>
          <X size={14} />
        </button>
      </div>
      <div className="topic-list tg-rows">
        {rows.map((t) => (
          <label key={t.id}>
            <input
              type="checkbox"
              checked={batch.ids.includes(t.id)}
              onChange={(e) =>
                setBatch({
                  ...batch,
                  ids: e.target.checked
                    ? [...batch.ids, t.id]
                    : batch.ids.filter((id) => id !== t.id),
                })
              }
            />
            <span>{t.title}</span>
          </label>
        ))}
        {!rows.length && L("当前没有可选会话", "No topics available")}
      </div>
      <div className="tg-bar">
        {!panel && error && <small role="alert">{error}</small>}
        <div>
          <strong>{L("已选 " + selected.length + " 项", selected.length + " selected")}</strong>
          <button
            type="button"
            onClick={() =>
              setBatch({
                ...batch,
                ids: allVisible
                  ? batch.ids.filter((id) => !rows.some((t) => t.id === id))
                  : [...new Set([...batch.ids, ...rows.map((t) => t.id)])],
              })
            }
          >
            {allVisible ? L("清空", "Clear") : L("全选", "All")}
          </button>
          <button type="button" onClick={onEnd}>
            {L("取消", "Cancel")}
          </button>
        </div>
        <div>
          <button
            type="button"
            disabled={!selected.length || busy}
            onClick={(e) =>
              batch.target
                ? onMove(batch.project, selected, batch.target)
                : onOpenMovePanel(e.clientX, e.clientY)
            }
          >
            {batch.target
              ? L("确认移入", "Move") + " (" + selected.length + ")"
              : L("移动到分组…", "Move to…")}
          </button>
          {!batch.target && (
            <button
              type="button"
              disabled={busy || !selected.some((t) => t.groupName)}
              onClick={() => onMove(batch.project, selected, "")}
            >
              {L("移出", "Remove")}
            </button>
          )}
        </div>
      </div>
    </>
  );
}

export function TopicGroupProgressButton({
  task,
  onOpen,
}: {
  task: SuggestTask;
  onOpen: () => void;
}) {
  const { L } = useI18n();
  return (
    <button type="button" className="sg-reopen" onClick={onOpen}>
      <span
        className={task.status === "running" ? "dot is-breathing" : "dot"}
        style={{
          background:
            task.status === "done"
              ? "var(--green)"
              : task.status === "running"
                ? "var(--blue)"
                : "var(--amber)",
        }}
      />
      {task.status === "running"
        ? L("智能分组中", "Grouping") + " " + task.processedTopics + "/" + task.totalTopics
        : task.status === "done"
          ? L("分组建议已就绪", "Suggestions ready")
          : L("智能分组 · 查看进度", "Review grouping")}
    </button>
  );
}

interface TopicGroupsOverlayProps {
  smart?: Project;
  tasks: Record<string, SuggestTask>;
  context: SmartContext;
  panel?: TopicGroupPanel;
  pool: Topic[];
  busy: boolean;
  error: string;
  toast?: { text: string; undo?: () => void };
  canDeleteProject: boolean;
  latest: (project: Project) => Project;
  hasTopics: (project: Project) => boolean;
  advance: (id: string) => void;
  updateTask: (id: string, v?: SuggestTask) => void;
  clearError: () => void;
  closeSmart: () => void;
  newTopic: (id: string) => void;
  onApplySmart: (project: Project, changes: GroupChanges) => void;
  onOpenPanel: (next?: TopicGroupPanel) => void;
  onOrganize: (project: Project) => void;
  onOpenSmart: (project: Project) => void;
  onDeleteProject: (project: Project) => void;
  onDissolveGroup: (project: Project, groupName: string) => void;
  onMove: (project: Project, topics: Topic[], name: string) => void;
  renderNameForm: (p: TopicGroupPanel) => React.ReactNode;
}

export function TopicGroupsOverlay(props: TopicGroupsOverlayProps) {
  const { smart, tasks, context, panel, pool, busy, error, toast, latest, hasTopics } = props;
  const { L } = useI18n();
  return (
    <>
      {smart && (
        <SmartGroups
          {...context}
          project={latest(smart)}
          task={tasks[smart.id]}
          beginTask={() => props.advance(smart.id)}
          updateTask={(v) => props.updateTask(smart.id, v)}
          busy={busy}
          error={error}
          clearError={props.clearError}
          close={props.closeSmart}
          newTopic={() => props.newTopic(smart.id)}
          apply={(changes) => props.onApplySmart(latest(smart), changes)}
        />
      )}
      {panel && !(panel.mode === "edit" && panel.name) && (
        <TopicGroupPanelPopup
          panel={panel}
          project={latest(panel.project)}
          linkedTopicCount={
            pool.filter((t) => t.projects.some((pr) => pr.id === panel.project.id)).length
          }
          hasProjectTopics={hasTopics(latest(panel.project))}
          canDeleteProject={props.canDeleteProject}
          busy={busy}
          error={error}
          onOpen={props.onOpenPanel}
          onOrganize={props.onOrganize}
          onOpenSmart={props.onOpenSmart}
          onDeleteProject={props.onDeleteProject}
          onDissolveGroup={props.onDissolveGroup}
          onMove={props.onMove}
          renderNameForm={props.renderNameForm}
        />
      )}
      {toast && (
        <div className="archive-toast" role="status">
          {toast.text}
          {toast.undo && (
            <button type="button" className="archive-toast-undo" onClick={toast.undo}>
              {L("撤销", "Undo")}
            </button>
          )}
        </div>
      )}
    </>
  );
}
