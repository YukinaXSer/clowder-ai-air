import { ChevronDown, PanelRight, Pin, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  STATUS_META,
  isAgentReady,
  type Agent,
  type CompanionSnapshot,
  type DetectedHarness,
  type Project,
  type ProjectWorktrees,
  type Topic,
  type TopicRelation,
} from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { isImeComposing } from "../../lib/ime";
import { AVATAR_SIZE, AgentAvatar } from "../AgentAvatar";
import { LeadRoster } from "../LeadRoster";
import { TopicLineagePopover } from "../TopicLineagePopover";
import { WorkingIndicator } from "../WorkingIndicator";
import { WorktreePopover, type BrowsingWorktree } from "../WorktreePopover";
import { ChatTopbarRepoMenu } from "./ChatTopbarRepoMenu";

interface ChatTopbarProps {
  topic: Topic;
  projects: Project[];
  agents: Agent[];
  harnesses: DetectedHarness[];
  workingAgents: Agent[];
  endlessRetrying: boolean;
  isCompanionTopic: boolean;
  companionSnapshot: CompanionSnapshot | null;
  companionMainAgent: Agent | null;
  onSwitchCompanionMainCat?: (agentId: string) => Promise<void>;
  sceneOpen: boolean;
  chatRightInset: number;
  openWorkbenchTabCount: number;
  onToggleScene: () => void;
  onOpenFilesPanel: (openAttachPicker?: boolean) => void;
  onAttachRefProject: (projectId: string) => Promise<void>;
  onAttachRefPath: (dirPath: string) => Promise<void>;
  onRemoveProject: (projectId: string) => Promise<void>;
  onDeleteProject?: (project: Project) => Promise<void>;
  onSetPrimaryProject: (projectId: string) => Promise<void>;
  onRenameTopic: (title: string) => void;
  onTogglePin?: () => Promise<void>;
  onSetLeadAgent: (agentId: string) => Promise<void>;
  onToggleEndless?: (enabled: boolean) => Promise<void>;
  onSaveEndlessGoal?: (goal: string) => Promise<void>;
  onDismissStatus: () => Promise<void>;
  topicRelations: TopicRelation[];
  parentRelation: TopicRelation | null;
  onSpawnSubtopic?: (opts?: { parentTopic?: Topic; title?: string; sourceMessageId?: string }) => Promise<void>;
  onDetachTopic?: () => Promise<void>;
  onSelectTopic?: (topicId: string) => void;
  worktreeRepos: ProjectWorktrees[];
  worktreesLoading: boolean;
  onRefreshWorktrees: () => void | Promise<void>;
  onBrowseWorktree: (wt: BrowsingWorktree) => void;
  onQuoteFile: (refText: string) => void;
  onRemoveWorktrees: (projectId: string, paths: string[]) => Promise<string | null>;
  onJumpStreaming?: () => void;
}

function CompanionTopbarLeft({
  topicId,
  agents,
  companionSnapshot,
  companionMainAgent,
  onSwitchCompanionMainCat,
}: {
  topicId: string;
  agents: Agent[];
  companionSnapshot: CompanionSnapshot | null;
  companionMainAgent: Agent;
  onSwitchCompanionMainCat?: (agentId: string) => Promise<void>;
}) {
  const { L } = useI18n();
  const [mainCatPopOpen, setMainCatPopOpen] = useState(false);
  const mainCatPopRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setMainCatPopOpen(false);
  }, [topicId]);

  useEffect(() => {
    if (!mainCatPopOpen) return;
    const onDown = (e: MouseEvent) => {
      if (mainCatPopRef.current && !mainCatPopRef.current.contains(e.target as Node)) {
        setMainCatPopOpen(false);
      }
    };
    window.addEventListener("mousedown", onDown);
    return () => window.removeEventListener("mousedown", onDown);
  }, [mainCatPopOpen]);

  return (
    <div className="comp-topbar-left" ref={mainCatPopRef}>
      <button
        type="button"
        className="comp-maincat-btn"
        title={L("点击切换日常主猫", "Switch daily Main Cat")}
        onClick={() => setMainCatPopOpen((v) => !v)}
      >
        <AgentAvatar agent={companionMainAgent} size={AVATAR_SIZE.control} />
        <span className="comp-maincat-title">
          {companionMainAgent.displayName} · {L("日常", "Daily")}
        </span>
        <ChevronDown size={13} />
      </button>
      <span className="comp-topbar-status">
        {companionSnapshot?.organizing ? (
          <WorkingIndicator size={11} />
        ) : (
          <span className="comp-topbar-dot" aria-hidden="true" />
        )}
        <span>
          {companionSnapshot?.organizing
            ? L("正在整理…", "Organizing…")
            : companionSnapshot?.config.lastOrganizedAt
              ? L("已整理", "Organized")
              : L("自动整理已开启", "Auto-organize on")}
        </span>
      </span>
      {mainCatPopOpen && onSwitchCompanionMainCat && (
        <div
          className="comp-maincat-pop"
          role="menu"
          aria-label={L("选择日常主猫", "Choose Main Cat")}
        >
          <div className="comp-maincat-pop-title">{L("选择日常主猫", "Choose Main Cat")}</div>
          {agents.map((ag) => {
            const active = ag.id === companionMainAgent.id;
            return (
              <button
                key={ag.id}
                type="button"
                className={`comp-maincat-pop-row${active ? " is-active" : ""}`}
                onClick={() => {
                  setMainCatPopOpen(false);
                  if (!active) void onSwitchCompanionMainCat(ag.id);
                }}
              >
                <AgentAvatar agent={ag} size={AVATAR_SIZE.control} />
                <span>{ag.displayName}</span>
                <span className="comp-maincat-pop-role">
                  {active ? L("当前主猫", "Active") : ag.adapter}
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

function TopicTitleEditor({
  topicId,
  title,
  editing,
  onEditingChange,
  onRenameTopic,
}: {
  topicId: string;
  title: string;
  editing: boolean;
  onEditingChange: (editing: boolean) => void;
  onRenameTopic: (title: string) => void;
}) {
  const { L } = useI18n();
  const [titleDraft, setTitleDraft] = useState(title);
  const titleInputRef = useRef<HTMLInputElement>(null);
  const initializedTopicIdRef = useRef(topicId);

  useEffect(() => {
    if (initializedTopicIdRef.current !== topicId) {
      initializedTopicIdRef.current = topicId;
      onEditingChange(false);
      setTitleDraft(title);
      return;
    }
    if (!editing) setTitleDraft(title);
  }, [topicId, title, editing, onEditingChange]);

  useEffect(() => {
    if (editing) {
      titleInputRef.current?.focus();
      titleInputRef.current?.select();
    }
  }, [editing]);

  const commitTitle = () => {
    const trimmed = titleDraft.trim();
    if (trimmed && trimmed !== title) onRenameTopic(trimmed);
    else setTitleDraft(title);
    onEditingChange(false);
  };

  if (editing) {
    return (
      <input
        ref={titleInputRef}
        className="title-input is-editing"
        value={titleDraft}
        aria-label={L("话题标题", "Topic title")}
        onChange={(e) => setTitleDraft(e.target.value)}
        onBlur={commitTitle}
        onKeyDown={(e) => {
          if (isImeComposing(e)) return;
          if (e.key === "Enter") {
            e.preventDefault();
            commitTitle();
          } else if (e.key === "Escape") {
            e.preventDefault();
            setTitleDraft(title);
            onEditingChange(false);
          }
        }}
      />
    );
  }
  return (
    <button
      type="button"
      className="title-btn"
      title={L("点击重命名话题", "Click to rename topic")}
      onClick={() => {
        setTitleDraft(title);
        onEditingChange(true);
      }}
    >
      {title}
    </button>
  );
}

function TopicBreadcrumbTitle({
  topic,
  projects,
  topicRelations,
  parentRelation,
  onOpenFilesPanel,
  onAttachRefProject,
  onAttachRefPath,
  onRemoveProject,
  onDeleteProject,
  onSetPrimaryProject,
  onRenameTopic,
  onSpawnSubtopic,
  onDetachTopic,
  onSelectTopic,
}: Pick<
  ChatTopbarProps,
  | "topic"
  | "projects"
  | "topicRelations"
  | "parentRelation"
  | "onOpenFilesPanel"
  | "onAttachRefProject"
  | "onAttachRefPath"
  | "onRemoveProject"
  | "onDeleteProject"
  | "onSetPrimaryProject"
  | "onRenameTopic"
  | "onSpawnSubtopic"
  | "onDetachTopic"
  | "onSelectTopic"
>) {
  const { L } = useI18n();
  const [editingTitle, setEditingTitle] = useState(false);

  return (
    <div className="crumb-wrap">
      <ChatTopbarRepoMenu
        topic={topic}
        projects={projects}
        onOpenFilesPanel={onOpenFilesPanel}
        onAttachRefProject={onAttachRefProject}
        onAttachRefPath={onAttachRefPath}
        onRemoveProject={onRemoveProject}
        onDeleteProject={onDeleteProject}
        onSetPrimaryProject={onSetPrimaryProject}
      />
      <span className="crumb-sep" aria-hidden="true">/</span>
      {parentRelation && onSelectTopic && (
        <>
          <button
            type="button"
            className="crumb-parent-btn"
            title={L(
              `回到上级话题「${parentRelation.topic.title}」`,
              `Back to parent topic "${parentRelation.topic.title}"`,
            )}
            onClick={() => onSelectTopic(parentRelation.topic.id)}
          >
            {parentRelation.topic.title}
          </button>
          <span className="crumb-sep" aria-hidden="true">/</span>
        </>
      )}
      <TopicTitleEditor
        topicId={topic.id}
        title={topic.title}
        editing={editingTitle}
        onEditingChange={setEditingTitle}
        onRenameTopic={onRenameTopic}
      />
      {!editingTitle && onSelectTopic && (
        <TopicLineagePopover
          topic={topic}
          relations={topicRelations}
          onSelectTopic={onSelectTopic}
          onSpawnSubtopic={onSpawnSubtopic}
          onDetachTopic={onDetachTopic}
        />
      )}
    </div>
  );
}

function TopicPinButton({
  pinned,
  onTogglePin,
}: {
  pinned: boolean;
  onTogglePin: () => Promise<void>;
}) {
  const { L } = useI18n();
  const [pinBusy, setPinBusy] = useState(false);
  const label = pinned ? L("取消置顶此话题", "Unpin topic") : L("置顶此话题", "Pin topic");
  return (
    <button
      type="button"
      className={`chat-pin-btn${pinned ? " is-pinned" : ""}`}
      title={label}
      aria-label={label}
      aria-pressed={pinned}
      disabled={pinBusy}
      onClick={async () => {
        if (pinBusy) return;
        setPinBusy(true);
        try {
          await onTogglePin();
        } finally {
          setPinBusy(false);
        }
      }}
    >
      <Pin size={13.5} strokeWidth={1.8} fill={pinned ? "currentColor" : "none"} />
    </button>
  );
}

function ChatTopbarActions(props: ChatTopbarProps) {
  const { L } = useI18n();
  const { topic, agents, workingAgents, worktreeRepos, sceneOpen, openWorkbenchTabCount } = props;
  const st = STATUS_META[topic.status] ?? STATUS_META.idle;
  const statusDismissible = topic.status === "needs_reply" || topic.status === "error";
  const hasGitWorktrees = useMemo(
    () => worktreeRepos.some((r) => r.isGitRepo && r.worktrees.length > 0),
    [worktreeRepos],
  );
  const showLiveCapsule = hasGitWorktrees || topic.status === "working" || workingAgents.length > 0;
  const showDivider =
    (agents.some((a) => isAgentReady(a)) || Boolean(topic.leadAgentId)) &&
    (statusDismissible ||
      showLiveCapsule ||
      Boolean(props.onTogglePin && !topic.archived) ||
      !sceneOpen);
  const workbenchToggleLabel =
    openWorkbenchTabCount > 0
      ? L(
          `展开工作台（${openWorkbenchTabCount} 个已打开标签）`,
          `Open workbench (${openWorkbenchTabCount} open tabs)`,
        )
      : L("展开右侧工作台", "Open right workbench");

  return (
    <>
      <LeadRoster
        topicId={topic.id}
        agents={agents}
        harnesses={props.harnesses}
        agentEfforts={topic.agentEfforts}
        leadAgentId={topic.leadAgentId}
        endlessMode={Boolean(topic.endlessMode)}
        endlessRounds={topic.endlessRounds ?? 0}
        endlessRetrying={props.endlessRetrying}
        endlessGoal={topic.endlessGoal ?? ""}
        endlessGoalSource={topic.endlessGoalSource ?? ""}
        placement="topbar"
        onSelect={props.onSetLeadAgent}
        onToggleEndless={props.onToggleEndless}
        onSaveEndlessGoal={props.onSaveEndlessGoal}
      />
      {showDivider && <span className="topbar-divider" aria-hidden="true" />}
      {statusDismissible && (
        <button
          type="button"
          className="status-tag is-dismissible"
          style={{ background: st.tint, color: st.ink }}
          title={L(
            `${topic.needsReplyNote || topic.statusNote || st.label}（点击标记已知晓，移出待我回复）`,
            `${topic.needsReplyNote || topic.statusNote || st.label} (click to mark acknowledged)`,
          )}
          onClick={() => void props.onDismissStatus()}
        >
          <span className="dot" style={{ background: st.color }} />
          <span>{st.label}</span>
          <X size={11} className="status-tag-dismiss" />
        </button>
      )}
      {props.onTogglePin && !topic.archived && (
        <TopicPinButton pinned={Boolean(topic.pinned)} onTogglePin={props.onTogglePin} />
      )}
      <WorktreePopover
        topic={topic}
        agents={agents}
        workingAgents={workingAgents}
        isRouting={topic.status === "working" && workingAgents.length === 0}
        repos={worktreeRepos}
        loading={props.worktreesLoading}
        onRefresh={props.onRefreshWorktrees}
        onSelectTopic={(tid) => props.onSelectTopic?.(tid)}
        onBrowseWorktree={props.onBrowseWorktree}
        onQuotePath={props.onQuoteFile}
        onRemoveWorktrees={props.onRemoveWorktrees}
        onJumpStreaming={props.onJumpStreaming}
      />
      {!sceneOpen && (
        <button
          type="button"
          className={`icon-btn${openWorkbenchTabCount > 0 ? " has-wb-badge" : ""}`}
          title={workbenchToggleLabel}
          aria-label={workbenchToggleLabel}
          onClick={props.onToggleScene}
        >
          <PanelRight size={15} strokeWidth={1.7} />
          {openWorkbenchTabCount > 0 && (
            <span className="chat-wb-toggle-count">{openWorkbenchTabCount}</span>
          )}
        </button>
      )}
    </>
  );
}

export function ChatTopbar(props: ChatTopbarProps) {
  const { L } = useI18n();
  const { sceneOpen, chatRightInset, isCompanionTopic, companionMainAgent } = props;
  const companionToggleLabel = sceneOpen
    ? L("收起右侧记忆与挂念", "Hide memory & follow-ups")
    : L("展开右侧记忆与挂念", "Show memory & follow-ups");

  return (
    <header
      className={`chat-topbar${!sceneOpen ? " is-scene-closed" : ""}`}
      style={chatRightInset > 0 ? { paddingRight: `${18 + chatRightInset}px` } : undefined}
    >
      <div className="chat-topbar-left">
        {isCompanionTopic && companionMainAgent ? (
          <CompanionTopbarLeft
            topicId={props.topic.id}
            agents={props.agents}
            companionSnapshot={props.companionSnapshot}
            companionMainAgent={companionMainAgent}
            onSwitchCompanionMainCat={props.onSwitchCompanionMainCat}
          />
        ) : (
          <TopicBreadcrumbTitle
            topic={props.topic}
            projects={props.projects}
            topicRelations={props.topicRelations}
            parentRelation={props.parentRelation}
            onOpenFilesPanel={props.onOpenFilesPanel}
            onAttachRefProject={props.onAttachRefProject}
            onAttachRefPath={props.onAttachRefPath}
            onRemoveProject={props.onRemoveProject}
            onDeleteProject={props.onDeleteProject}
            onSetPrimaryProject={props.onSetPrimaryProject}
            onRenameTopic={props.onRenameTopic}
            onSpawnSubtopic={props.onSpawnSubtopic}
            onDetachTopic={props.onDetachTopic}
            onSelectTopic={props.onSelectTopic}
          />
        )}
      </div>

      <div className="chat-topbar-right">
        {isCompanionTopic ? (
          <button
            type="button"
            className={`icon-btn${sceneOpen ? " is-active" : ""}`}
            title={companionToggleLabel}
            aria-label={companionToggleLabel}
            onClick={props.onToggleScene}
          >
            <PanelRight size={15} strokeWidth={1.7} />
          </button>
        ) : (
          <ChatTopbarActions {...props} />
        )}
      </div>
    </header>
  );
}
