import {
  FolderOpen,
  GitBranch,
  GitFork,
  MessageSquareQuote,
  Trash2,
} from "lucide-react";
import type { Agent, ProjectWorktrees, WorktreeAgent, WorktreeEntry } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { AVATAR_SIZE, AgentAvatar } from "./AgentAvatar";
import { shortenHomePath } from "./FolderPickerPopover";
import { RefreshSpinner, WaitingDots, WorkingIndicator } from "./WorkingIndicator";

export type WorktreeFilter = "all" | "active" | "removable";

export interface BrowsingWorktree {
  projectId: string;
  path: string;
  branch: string;
  dirName: string;
}

export function resolveWorktreeAgent(agents: Agent[], wa: WorktreeAgent): Agent {
  const existing = agents.find((a) => a.id === wa.agentId);
  if (existing) return existing;
  return {
    id: wa.agentId,
    name: wa.agentId,
    displayName: wa.displayName || wa.agentId,
    avatar: "",
    color: "#2383e2",
    adapter: wa.adapter || "mock",
    model: "",
    reasoningEffort: "",
    aliases: [],
    available: true,
    createdAt: "",
    updatedAt: "",
  };
}

export function WorktreeFallbackPill({
  workingAgents,
  isRouting,
  onJumpStreaming,
}: {
  workingAgents: Agent[];
  isRouting: boolean;
  onJumpStreaming?: () => void;
}) {
  const { L } = useI18n();
  const visibleWorkingAgents = workingAgents.slice(0, 3);
  const extraWorkingCount = Math.max(0, workingAgents.length - visibleWorkingAgents.length);
  const isTopicWorking = workingAgents.length > 0 || isRouting;
  const workingNamesLabel = workingAgents.map((a) => a.displayName).join(L("、", ", "));

  if (!isTopicWorking) return null;
  if (visibleWorkingAgents.length > 0) {
    const inner = (
      <>
        <WorkingIndicator size={12} />
        <span className="working-avatar-stack">
          {visibleWorkingAgents.map((a) => (
            <span key={a.id} className="working-avatar-item">
              <AgentAvatar agent={a} size={AVATAR_SIZE.compact} />
            </span>
          ))}
        </span>
        {extraWorkingCount > 0 && (
          <span className="working-avatar-more">+{extraWorkingCount}</span>
        )}
      </>
    );
    if (onJumpStreaming) {
      return (
        <button
          type="button"
          className="status-tag is-working-avatars is-clickable"
          title={L(`${workingNamesLabel} 正在处理（点击定位）`, `${workingNamesLabel} working (click to jump)`)}
          aria-label={L(`${workingNamesLabel} 正在处理`, `${workingNamesLabel} working`)}
          onClick={onJumpStreaming}
        >
          {inner}
        </button>
      );
    }
    return (
      <span
        className="status-tag is-working-avatars"
        title={L(`${workingNamesLabel} 正在处理`, `${workingNamesLabel} working`)}
        aria-label={L(`${workingNamesLabel} 正在处理`, `${workingNamesLabel} working`)}
      >
        {inner}
      </span>
    );
  }
  return (
    <span
      className="status-tag is-working-routing"
      title={L("正在分派成员", "Assigning member")}
      aria-label={L("正在分派成员", "Assigning member")}
    >
      <WorkingIndicator size={12} />
      <WaitingDots />
    </span>
  );
}

interface WorktreePillTriggerProps {
  activeRepo: ProjectWorktrees;
  currentTopicWt?: WorktreeEntry;
  derivedCount: number;
  isTopicWorking: boolean;
  workingAgents: Agent[];
  peerWorkingAgents: { agent: Agent; branch: string }[];
  open: boolean;
  onToggle: () => void;
}

export function WorktreePillTrigger({
  activeRepo,
  currentTopicWt,
  derivedCount,
  isTopicWorking,
  workingAgents,
  peerWorkingAgents,
  open,
  onToggle,
}: WorktreePillTriggerProps) {
  const { L } = useI18n();
  const visibleWorkingAgents = workingAgents.slice(0, 3);
  const extraWorkingCount = Math.max(0, workingAgents.length - visibleWorkingAgents.length);
  const workingNamesLabel = workingAgents.map((a) => a.displayName).join(L("、", ", "));
  const branchLabel = currentTopicWt?.branch ?? activeRepo.mainBranch ?? "HEAD";

  return (
    <button
      type="button"
      className={`live-wt-pill${isTopicWorking ? " is-working" : ""}${open ? " is-open" : ""}`}
      aria-expanded={open}
      aria-haspopup="dialog"
      title={
        isTopicWorking
          ? L(`${workingNamesLabel || "成员"}活跃中 · 点击查看 Worktree`, `${workingNamesLabel || "Members"} active · View worktrees`)
          : L(`查看 ${activeRepo.projectName} 的 Worktree 与成员分布`, `View worktrees and active members for ${activeRepo.projectName}`)
      }
      onClick={onToggle}
    >
      {isTopicWorking ? (
        <>
          <WorkingIndicator size={12} />
          {visibleWorkingAgents.length > 0 ? (
            <span className="working-avatar-stack">
              {visibleWorkingAgents.map((a) => (
                <span key={a.id} className="working-avatar-item">
                  <AgentAvatar agent={a} size={AVATAR_SIZE.compact} />
                </span>
              ))}
            </span>
          ) : (
            <WaitingDots />
          )}
          {extraWorkingCount > 0 && <span className="working-avatar-more">+{extraWorkingCount}</span>}
          <span className="live-wt-sep" aria-hidden="true" />
          <span className="live-wt-ico is-blue" aria-hidden="true">
            <GitFork size={13} strokeWidth={1.9} />
          </span>
          <span className="live-wt-branch">{branchLabel}</span>
          {derivedCount > 0 && <span className="live-wt-count">{derivedCount}</span>}
        </>
      ) : (
        <>
          <span
            className={`live-wt-ico${currentTopicWt && !currentTopicWt.isMain ? " is-active" : ""}`}
            aria-hidden="true"
          >
            <GitFork size={13} strokeWidth={1.9} />
          </span>
          <span className="live-wt-branch">{branchLabel}</span>
          {derivedCount > 0 && (
            <>
              <span className="live-wt-sep" aria-hidden="true" />
              {peerWorkingAgents.length > 0 && (
                <span className="wt-pill-peers">
                  {peerWorkingAgents.slice(0, 2).map((p) => (
                    <span
                      key={`${p.agent.id}:${p.branch}`}
                      className="wt-pill-peer-av"
                      title={L(`${p.agent.displayName} 活跃于 ${p.branch}`, `${p.agent.displayName} active on ${p.branch}`)}
                    >
                      <AgentAvatar agent={p.agent} size={AVATAR_SIZE.compact} />
                      <span className="wt-agent-working-dot is-sm" />
                    </span>
                  ))}
                </span>
              )}
              <span className="live-wt-count">{derivedCount}</span>
            </>
          )}
        </>
      )}
    </button>
  );
}

interface WorktreeRowRightControlsProps {
  wt: WorktreeEntry;
  agents: Agent[];
  isConfirming: boolean;
  isBusy: boolean;
  onBrowse: () => void;
  onQuote: () => void;
  onRequestConfirm: (toggle: boolean) => void;
}

function WorktreeRowRightControls({
  wt,
  agents,
  isConfirming,
  isBusy,
  onBrowse,
  onQuote,
  onRequestConfirm,
}: WorktreeRowRightControlsProps) {
  const { L } = useI18n();
  return (
    <span className="wt-item-right">
      <span className="wt-item-acts">
        {!wt.prunable && (
          <button
            type="button"
            className="wt-ico-btn"
            title={L("在右侧文件树查看此目录", "Browse folder in files panel")}
            aria-label={L(`在文件树查看 ${wt.branch}`, `Browse ${wt.branch}`)}
            onClick={(e) => { e.stopPropagation(); onBrowse(); }}
          >
            <FolderOpen size={13} strokeWidth={1.85} />
          </button>
        )}
        <button
          type="button"
          className="wt-ico-btn"
          title={L("引用路径到输入框", "Quote path in composer")}
          aria-label={L(`引用 ${wt.branch} 路径`, `Quote ${wt.branch} path`)}
          onClick={(e) => { e.stopPropagation(); onQuote(); }}
        >
          <MessageSquareQuote size={13} strokeWidth={1.85} />
        </button>
        {wt.removable && (
          <button
            type="button"
            className="wt-ico-btn is-danger"
            disabled={isBusy}
            title={L("移除已合并的 worktree", "Remove merged worktree")}
            aria-label={L(`移除 ${wt.branch}`, `Remove ${wt.branch}`)}
            onClick={(e) => { e.stopPropagation(); onRequestConfirm(true); }}
          >
            <Trash2 size={13} strokeWidth={1.85} />
          </button>
        )}
      </span>
      {wt.removable && !isConfirming && (
        <button
          type="button"
          className="wt-orphan-btn"
          disabled={isBusy}
          title={L("移除已合并的 worktree", "Remove merged worktree")}
          aria-label={L(`移除 ${wt.branch}`, `Remove ${wt.branch}`)}
          onClick={(e) => { e.stopPropagation(); onRequestConfirm(false); }}
        >
          <Trash2 size={13} strokeWidth={1.85} />
        </button>
      )}
      {wt.agents.length > 0 && (
        <span className="wt-agents">
          {wt.agents.slice(0, 3).map((wa) => {
            const ag = resolveWorktreeAgent(agents, wa);
            const tip = wa.working
              ? L(`${ag.displayName}（活跃）${wa.activity ? ` · ${wa.activity}` : ""}`, `${ag.displayName} (active)${wa.activity ? ` · ${wa.activity}` : ""}`)
              : ag.displayName;
            return (
              <span key={wa.agentId} className="wt-agent-av" title={tip}>
                <AgentAvatar agent={ag} size={AVATAR_SIZE.control} />
                {wa.working && <span className="wt-agent-working-dot" />}
              </span>
            );
          })}
        </span>
      )}
    </span>
  );
}

function WorktreeRowTag({ wt }: { wt: WorktreeEntry }) {
  const { L } = useI18n();
  if (wt.isMain) return <span className="wt-tag is-main">{L("主仓", "Main")}</span>;
  if (wt.lifecycle === "merged") return <span className="wt-tag is-merged">{L("已合并", "Merged")}</span>;
  if (wt.lifecycle === "locked" || wt.lifecycle === "check_failed") {
    return (
      <span className="wt-tag is-pending">
        {wt.lifecycle === "locked" ? L("Git 已锁定", "Git locked") : L("无法核实状态", "Check failed")}
      </span>
    );
  }
  if (wt.lifecycle === "pending") return <span className="wt-tag is-pending">{L("待合并", "Pending")}</span>;
  return null;
}

function WorktreeRowConfirm({
  dirName,
  isBusy,
  onConfirm,
  onCancel,
}: {
  dirName: string;
  isBusy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const { L } = useI18n();
  return (
    <div className="wt-confirm-row" onClick={(e) => e.stopPropagation()}>
      <span className="wt-confirm-text">
        {L("移除 ", "Remove ")}
        <code>{dirName}</code>
        {L("？", "?")}
      </span>
      <span className="wt-confirm-btns">
        <button
          type="button"
          className="wt-mini-btn is-danger"
          disabled={isBusy}
          onClick={onConfirm}
        >
          {isBusy ? L("移除中…", "Removing…") : L("移除", "Remove")}
        </button>
        <button type="button" className="wt-mini-btn" disabled={isBusy} onClick={onCancel}>
          {L("取消", "Cancel")}
        </button>
      </span>
    </div>
  );
}

function WorktreeRowSubline({ wt, isCurrent }: { wt: WorktreeEntry; isCurrent: boolean }) {
  const { L } = useI18n();
  return (
    <div className="wt-item-sub">
      {wt.isMain ? (
        <span className="wt-sub-main is-muted is-mono">{shortenHomePath(wt.path)}</span>
      ) : wt.activity ? (
        <>
          <WorkingIndicator size={11} />
          <span className="wt-sub-main">{wt.activity}</span>
          {isCurrent ? (
            <span className="wt-sub-where is-here">{L("当前话题", "This topic")}</span>
          ) : wt.topicTitle ? (
            <span className="wt-sub-where">{wt.topicTitle}</span>
          ) : null}
        </>
      ) : (
        <>
          <span className="wt-sub-main is-muted">{wt.topicTitle || wt.dirName}</span>
          {isCurrent && <span className="wt-sub-where is-here">{L("当前话题", "This topic")}</span>}
        </>
      )}
    </div>
  );
}

interface WorktreeRowProps {
  wt: WorktreeEntry;
  projectId: string;
  currentTopicId: string;
  agents: Agent[];
  confirmPath: string | null;
  busyPath: string | null;
  onClose: () => void;
  onSelectTopic: (topicId: string) => void;
  onBrowseWorktree: (wt: BrowsingWorktree) => void;
  onQuotePath: (refText: string) => void;
  onSetConfirmPath: (path: string | null) => void;
  onCancelCleanAll: () => void;
  onRemove: (paths: string[]) => void;
}

export function WorktreeRow(props: WorktreeRowProps) {
  const { wt, projectId, currentTopicId, agents, confirmPath, busyPath, onClose } = props;
  const isWorking = wt.agents.some((a) => a.working);
  const isCurrent = !wt.isMain && Boolean(wt.isCurrentTopic);
  const isConfirming = confirmPath === wt.path;
  const isBusy = busyPath === wt.path || busyPath === "__all__";

  const openBrowse = () => {
    onClose();
    props.onBrowseWorktree({ projectId, path: wt.path, branch: wt.branch, dirName: wt.dirName });
  };

  const handleRowClick = () => {
    if (isConfirming) return;
    if (wt.topicId && wt.topicId !== currentTopicId) {
      onClose();
      props.onSelectTopic(wt.topicId);
      return;
    }
    if (!wt.prunable) openBrowse();
  };

  return (
    <div
      className={`wt-item${isWorking ? " is-working" : ""}${wt.lifecycle === "merged" ? " is-merged" : ""}${isCurrent ? " is-current-topic" : ""}${isConfirming ? " is-confirming" : ""}`}
      title={shortenHomePath(wt.path)}
      role="button"
      tabIndex={0}
      onClick={handleRowClick}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          handleRowClick();
        }
      }}
    >
      <div className="wt-item-top">
        <span className="wt-branch-ico" aria-hidden="true">
          <GitBranch size={13} strokeWidth={1.9} />
        </span>
        <span className="wt-branch-name">{wt.branch}</span>
        <WorktreeRowTag wt={wt} />
        <WorktreeRowRightControls
          wt={wt}
          agents={agents}
          isConfirming={isConfirming}
          isBusy={isBusy}
          onBrowse={openBrowse}
          onQuote={() => {
            onClose();
            const shortPath = shortenHomePath(wt.path);
            const sep = shortPath.includes("\\") && !shortPath.includes("/") ? "\\" : "/";
            const dirPath =
              shortPath.endsWith("/") || shortPath.endsWith("\\") ? shortPath : `${shortPath}${sep}`;
            props.onQuotePath(`\`${dirPath}\``);
          }}
          onRequestConfirm={(toggle) => {
            props.onCancelCleanAll();
            props.onSetConfirmPath(toggle && isConfirming ? null : wt.path);
          }}
        />
      </div>

      <WorktreeRowSubline wt={wt} isCurrent={isCurrent} />

      {isConfirming && (
        <WorktreeRowConfirm
          dirName={wt.dirName}
          isBusy={isBusy}
          onConfirm={() => props.onRemove([wt.path])}
          onCancel={() => props.onSetConfirmPath(null)}
        />
      )}
    </div>
  );
}

export function WorktreePopoverHeader({
  activeRepo,
  derivedCount,
  activeCount,
  removableCount,
  filter,
  loading,
  onSetFilter,
  onRefresh,
}: {
  activeRepo: ProjectWorktrees;
  derivedCount: number;
  activeCount: number;
  removableCount: number;
  filter: WorktreeFilter;
  loading: boolean;
  onSetFilter: (f: WorktreeFilter) => void;
  onRefresh: () => void;
}) {
  const { L } = useI18n();
  return (
    <div className="wt-pop-head">
      <span className="wt-pop-title">
        <GitFork size={13.5} strokeWidth={1.9} />
        <span className="wt-pop-repo-name">{activeRepo.projectName}</span>
        <span className="wt-pop-dot">·</span>
        <span>Worktree</span>
      </span>
      <div className="wt-pop-head-right">
        {derivedCount > 0 && (
          <div className="wt-filter-pills" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={filter === "all"}
              className={`wt-filter-btn${filter === "all" ? " is-active" : ""}`}
              onClick={() => onSetFilter("all")}
            >
              {L("全部", "All")} {derivedCount}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={filter === "active"}
              className={`wt-filter-btn${filter === "active" ? " is-active" : ""}`}
              onClick={() => onSetFilter("active")}
            >
              {L("活跃", "Active")}
              {activeCount > 0 ? ` ${activeCount}` : ""}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={filter === "removable"}
              className={`wt-filter-btn${filter === "removable" ? " is-active" : ""}`}
              onClick={() => onSetFilter("removable")}
            >
              {L("可清理", "Removable")}
              {removableCount > 0 ? ` ${removableCount}` : ""}
            </button>
          </div>
        )}
        <button
          type="button"
          className="wt-ico-btn"
          title={L("刷新 Worktree", "Refresh worktrees")}
          aria-label={L("刷新 Worktree", "Refresh worktrees")}
          onClick={onRefresh}
        >
          <RefreshSpinner active={loading} size={12.5} strokeWidth={1.9} />
        </button>
      </div>
    </div>
  );
}

export function WorktreePopoverFooter({
  removableList,
  confirmCleanAll,
  busyPath,
  onStartCleanAll,
  onCancelCleanAll,
  onConfirmCleanAll,
}: {
  removableList: WorktreeEntry[];
  confirmCleanAll: boolean;
  busyPath: string | null;
  onStartCleanAll: () => void;
  onCancelCleanAll: () => void;
  onConfirmCleanAll: () => void;
}) {
  const { L } = useI18n();
  const removableCount = removableList.length;
  return (
    <div className="wt-pop-foot">
      {confirmCleanAll ? (
        <>
          <span>
            {L(
              `确认移除这 ${removableCount} 棵已合并 worktree？`,
              `Remove ${removableCount} merged ${removableCount === 1 ? "worktree" : "worktrees"}?`,
            )}
          </span>
          <span className="wt-confirm-btns">
            <button
              type="button"
              className="wt-mini-btn is-danger"
              disabled={busyPath !== null}
              onClick={onConfirmCleanAll}
            >
              {busyPath === "__all__" ? L("清理中…", "Cleaning…") : L("确认清理", "Clean up")}
            </button>
            <button
              type="button"
              className="wt-mini-btn"
              disabled={busyPath !== null}
              onClick={onCancelCleanAll}
            >
              {L("取消", "Cancel")}
            </button>
          </span>
        </>
      ) : (
        <>
          <span>
            {L(
              `${removableCount} 棵已合并可安全移除`,
              `${removableCount} merged ${removableCount === 1 ? "worktree" : "worktrees"} safe to remove`,
            )}
          </span>
          <button
            type="button"
            className="wt-clean-all"
            disabled={busyPath !== null}
            onClick={onStartCleanAll}
          >
            {L("全部清理", "Clean all")}
          </button>
        </>
      )}
    </div>
  );
}
