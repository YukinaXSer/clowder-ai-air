import { useEffect, useMemo, useRef, useState } from "react";
import type { Agent, ProjectWorktrees, Topic, WorktreeEntry } from "../lib/api";
import { useI18n } from "../lib/i18n";
import {
  resolveWorktreeAgent,
  WorktreeFallbackPill,
  WorktreePillTrigger,
  WorktreePopoverFooter,
  WorktreePopoverHeader,
  WorktreeRow,
  type BrowsingWorktree,
  type WorktreeFilter,
} from "./WorktreePopoverViews";
import "./WorktreePopover.css";

export type { BrowsingWorktree };

interface WorktreePopoverProps {
  topic: Topic;
  agents: Agent[];
  workingAgents: Agent[];
  isRouting: boolean;
  repos: ProjectWorktrees[];
  loading: boolean;
  onRefresh: () => void | Promise<void>;
  onSelectTopic: (topicId: string) => void;
  onBrowseWorktree: (wt: BrowsingWorktree) => void;
  onQuotePath: (refText: string) => void;
  onRemoveWorktrees: (projectId: string, paths: string[]) => Promise<string | null>;
  onJumpStreaming?: () => void;
}

function collectPeerWorkingAgents(
  worktrees: WorktreeEntry[],
  currentWtPath: string | undefined,
  agents: Agent[],
): { agent: Agent; branch: string }[] {
  const result: { agent: Agent; branch: string }[] = [];
  for (const wt of worktrees) {
    if (wt.path === currentWtPath) continue;
    for (const wa of wt.agents) {
      if (!wa.working) continue;
      if (result.some((x) => x.agent.id === wa.agentId && x.branch === wt.branch)) continue;
      result.push({ agent: resolveWorktreeAgent(agents, wa), branch: wt.branch });
    }
  }
  return result;
}

function useWorktreePopoverState(topicId: string, repos: ProjectWorktrees[]) {
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState<WorktreeFilter>("all");
  const [selectedRepoId, setSelectedRepoId] = useState<string>("");
  const [confirmPath, setConfirmPath] = useState<string | null>(null);
  const [confirmCleanAll, setConfirmCleanAll] = useState(false);
  const [busyPath, setBusyPath] = useState<string | null>(null);
  const [removeErr, setRemoveErr] = useState<string | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);

  const gitRepos = useMemo(
    () => repos.filter((r) => r.isGitRepo && r.worktrees.length > 0),
    [repos],
  );

  const activeRepo = useMemo(() => {
    if (gitRepos.length === 0) return null;
    if (selectedRepoId) {
      const hit = gitRepos.find((r) => r.projectId === selectedRepoId);
      if (hit) return hit;
    }
    return gitRepos[0];
  }, [gitRepos, selectedRepoId]);

  useEffect(() => {
    setOpen(false);
    setFilter("all");
    setConfirmPath(null);
    setConfirmCleanAll(false);
    setRemoveErr(null);
  }, [topicId]);

  useEffect(() => {
    if (!open) return;
    const closeAll = () => {
      setOpen(false);
      setConfirmPath(null);
      setConfirmCleanAll(false);
    };
    const onPointerDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) closeAll();
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") closeAll();
    };
    document.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  return {
    open,
    setOpen,
    filter,
    setFilter,
    setSelectedRepoId,
    confirmPath,
    setConfirmPath,
    confirmCleanAll,
    setConfirmCleanAll,
    busyPath,
    setBusyPath,
    removeErr,
    setRemoveErr,
    wrapRef,
    gitRepos,
    activeRepo,
  };
}

interface WorktreePopoverDialogProps {
  activeRepo: ProjectWorktrees;
  gitRepos: ProjectWorktrees[];
  mainWt: WorktreeEntry | undefined;
  derived: WorktreeEntry[];
  filteredDerived: WorktreeEntry[];
  activeCount: number;
  removableList: WorktreeEntry[];
  loading: boolean;
  s: ReturnType<typeof useWorktreePopoverState>;
  onRefresh: () => void;
  onRemove: (paths: string[]) => void;
  renderWorktreeRow: (wt: WorktreeEntry) => React.ReactNode;
}

function WorktreePopoverDialog({
  activeRepo,
  gitRepos,
  mainWt,
  derived,
  filteredDerived,
  activeCount,
  removableList,
  loading,
  s,
  onRefresh,
  onRemove,
  renderWorktreeRow,
}: WorktreePopoverDialogProps) {
  const { L } = useI18n();
  return (
    <div className="wt-popover" role="dialog" aria-label={L("Worktree 分布", "Worktrees")}>
      <WorktreePopoverHeader
        activeRepo={activeRepo}
        derivedCount={derived.length}
        activeCount={activeCount}
        removableCount={removableList.length}
        filter={s.filter}
        loading={loading}
        onSetFilter={s.setFilter}
        onRefresh={onRefresh}
      />

      {gitRepos.length > 1 && (
        <div className="wt-repo-tabs">
          {gitRepos.map((r) => (
            <button
              key={r.projectId}
              type="button"
              className={`wt-filter-btn${r.projectId === activeRepo.projectId ? " is-active" : ""}`}
              onClick={() => {
                s.setSelectedRepoId(r.projectId);
                s.setFilter("all");
                s.setConfirmPath(null);
                s.setConfirmCleanAll(false);
              }}
            >
              {r.projectName}
            </button>
          ))}
        </div>
      )}

      {s.removeErr && <div className="wt-pop-error">{s.removeErr}</div>}

      <div className="wt-pop-body">
        {derived.length === 0 ? (
          <>
            {mainWt && renderWorktreeRow(mainWt)}
            <div className="wt-pop-empty">
              {L(
                `暂无派生 Worktree，当前仅主仓 ${activeRepo.mainBranch || "HEAD"}`,
                `No derived worktrees — only main (${activeRepo.mainBranch || "HEAD"})`,
              )}
            </div>
          </>
        ) : (
          <>
            {filteredDerived.length === 0 ? (
              <div className="wt-pop-empty">
                {L("当前筛选下暂无 Worktree", "No worktrees match this filter")}
              </div>
            ) : (
              filteredDerived.map(renderWorktreeRow)
            )}
            {s.filter === "all" && mainWt && (
              <>
                <div className="wt-section-sep" />
                {renderWorktreeRow(mainWt)}
              </>
            )}
          </>
        )}
      </div>

      {removableList.length > 0 && (
        <WorktreePopoverFooter
          removableList={removableList}
          confirmCleanAll={s.confirmCleanAll}
          busyPath={s.busyPath}
          onStartCleanAll={() => {
            s.setConfirmPath(null);
            s.setConfirmCleanAll(true);
          }}
          onCancelCleanAll={() => s.setConfirmCleanAll(false)}
          onConfirmCleanAll={() => onRemove(removableList.map((w) => w.path))}
        />
      )}
    </div>
  );
}

function deriveRepoWorktreeSlices(
  activeRepo: ProjectWorktrees,
  filter: WorktreeFilter,
  agents: Agent[],
) {
  const mainWt = activeRepo.worktrees.find((w) => w.isMain) ?? activeRepo.worktrees[0];
  const derived = activeRepo.worktrees.filter((w) => !w.isMain);
  const currentTopicWt = derived.find((w) => w.isCurrentTopic) ?? mainWt;
  const activeCount = derived.filter((w) => w.agents.some((a) => a.working)).length;
  const removableList = derived.filter((w) => w.removable);
  const peerWorkingAgents = collectPeerWorkingAgents(
    activeRepo.worktrees,
    currentTopicWt?.path,
    agents,
  );
  const filteredDerived = derived.filter((w) => {
    if (filter === "active") return w.agents.some((a) => a.working);
    if (filter === "removable") return w.removable;
    return true;
  });
  return { mainWt, derived, currentTopicWt, activeCount, removableList, peerWorkingAgents, filteredDerived };
}

export function WorktreePopover(props: WorktreePopoverProps) {
  const { topic, agents, workingAgents, isRouting, repos, loading, onRefresh, onRemoveWorktrees } = props;
  const s = useWorktreePopoverState(topic.id, repos);
  const { activeRepo } = s;

  if (!activeRepo) {
    return (
      <WorktreeFallbackPill
        workingAgents={workingAgents}
        isRouting={isRouting}
        onJumpStreaming={props.onJumpStreaming}
      />
    );
  }

  const slices = deriveRepoWorktreeSlices(activeRepo, s.filter, agents);

  const handleToggle = () => {
    const next = !s.open;
    s.setOpen(next);
    s.setConfirmPath(null);
    s.setConfirmCleanAll(false);
    s.setRemoveErr(null);
    if (next) void onRefresh();
  };

  const handleRemove = async (paths: string[]) => {
    if (paths.length === 0 || s.busyPath) return;
    s.setBusyPath(paths.length === 1 ? paths[0] : "__all__");
    s.setRemoveErr(null);
    try {
      const errMsg = await onRemoveWorktrees(activeRepo.projectId, paths);
      if (errMsg) s.setRemoveErr(errMsg);
      else {
        s.setConfirmPath(null);
        s.setConfirmCleanAll(false);
      }
    } finally {
      s.setBusyPath(null);
    }
  };

  const renderWorktreeRow = (wt: WorktreeEntry) => (
    <WorktreeRow
      key={wt.path}
      wt={wt}
      projectId={activeRepo.projectId}
      currentTopicId={topic.id}
      agents={agents}
      confirmPath={s.confirmPath}
      busyPath={s.busyPath}
      onClose={() => s.setOpen(false)}
      onSelectTopic={props.onSelectTopic}
      onBrowseWorktree={props.onBrowseWorktree}
      onQuotePath={props.onQuotePath}
      onSetConfirmPath={s.setConfirmPath}
      onCancelCleanAll={() => s.setConfirmCleanAll(false)}
      onRemove={(paths) => void handleRemove(paths)}
    />
  );

  return (
    <div className="live-wt-wrap" ref={s.wrapRef}>
      <WorktreePillTrigger
        activeRepo={activeRepo}
        currentTopicWt={slices.currentTopicWt}
        derivedCount={slices.derived.length}
        isTopicWorking={workingAgents.length > 0 || isRouting}
        workingAgents={workingAgents}
        peerWorkingAgents={slices.peerWorkingAgents}
        open={s.open}
        onToggle={handleToggle}
      />
      {s.open && (
        <WorktreePopoverDialog
          activeRepo={activeRepo}
          gitRepos={s.gitRepos}
          mainWt={slices.mainWt}
          derived={slices.derived}
          filteredDerived={slices.filteredDerived}
          activeCount={slices.activeCount}
          removableList={slices.removableList}
          loading={loading}
          s={s}
          onRefresh={() => void onRefresh()}
          onRemove={(paths) => void handleRemove(paths)}
          renderWorktreeRow={renderWorktreeRow}
        />
      )}
    </div>
  );
}
