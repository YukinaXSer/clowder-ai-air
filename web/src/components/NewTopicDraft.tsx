import { ArrowUp, Check, ChevronDown, Folder, MessageSquare, Star } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { Agent, Project } from "../lib/api";
import { AgentAvatar, formatHarnessModel } from "./AgentAvatar";
import { FolderPickerPopover } from "./FolderPickerPopover";

interface NewTopicDraftProps {
  projects: Project[];
  agents: Agent[];
  onRegisterProjectPath: (dirPath: string) => Promise<Project>;
  onCreateAndSend: (opts: {
    title: string;
    projectId: string | null;
    leadAgentId: string;
    firstMessage: string;
  }) => Promise<void>;
}

/**
 * Paper-first new-topic draft canvas (replaces the old NewTopicModal):
 * - Title demoted to quiet optional topbar input (auto-extracted from first message when left blank)
 * - Single-select primary repo (CLI cwd) via Scheme 3 FolderPickerPopover
 * - Message composer is the immediate focus; sending creates the topic and posts the first message in one step.
 */
export function NewTopicDraft({
  projects,
  agents,
  onRegisterProjectPath,
  onCreateAndSend,
}: NewTopicDraftProps) {
  const [title, setTitle] = useState("");
  const [draft, setDraft] = useState("");
  const [selectedProjectId, setSelectedProjectId] = useState<string | null>(
    () => projects[0]?.id ?? null,
  );
  const [leadAgentId, setLeadAgentId] = useState("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [leadOpen, setLeadOpen] = useState(false);
  const [mentionIdx, setMentionIdx] = useState(0);
  const [sending, setSending] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  const textareaRef = useRef<HTMLTextAreaElement>(null);

  // Sync default project when projects load asynchronously on first boot.
  const initializedRef = useRef(false);
  useEffect(() => {
    if (!initializedRef.current && projects.length > 0 && selectedProjectId === null) {
      initializedRef.current = true;
      setSelectedProjectId(projects[0].id);
    }
  }, [projects, selectedProjectId]);

  const selectedProject = useMemo(
    () => projects.find((p) => p.id === selectedProjectId) ?? null,
    [projects, selectedProjectId],
  );

  const availAgents = useMemo(() => agents.filter((a) => a.available), [agents]);
  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);

  const mentionQuery = useMemo(() => {
    const m = draft.match(/(?:^|\s)@([^\s@]*)$/);
    return m ? m[1].toLowerCase() : null;
  }, [draft]);

  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null) return [];
    const specials = [
      {
        id: "__all__",
        handle: "all",
        label: "全体可用成员",
        sub: "并行响应",
        agent: undefined as Agent | undefined,
      },
    ];
    const items = [
      ...availAgents.map((a) => ({
        id: a.id,
        handle: a.name,
        label: a.displayName,
        sub: formatHarnessModel(a.adapter, a.model),
        agent: a as Agent | undefined,
      })),
      ...specials,
    ];
    if (!mentionQuery) return items;
    return items.filter(
      (i) =>
        i.handle.toLowerCase().includes(mentionQuery) ||
        i.label.toLowerCase().includes(mentionQuery),
    );
  }, [mentionQuery, availAgents]);

  useEffect(() => {
    setMentionIdx(0);
  }, [mentionQuery]);

  const applyMention = (handle: string) => {
    setDraft((prev) => prev.replace(/(^|\s)@[^\s@]*$/, `$1@${handle} `));
    textareaRef.current?.focus();
  };

  const handleSend = async () => {
    const trimmed = draft.trim();
    if (!trimmed || sending) return;
    setSending(true);
    setErrMsg("");
    try {
      await onCreateAndSend({
        title: title.trim(),
        projectId: selectedProjectId,
        leadAgentId,
        firstMessage: trimmed,
      });
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setSending(false);
    }
  };

  return (
    <section
      className="chat-col"
      onClick={() => {
        if (leadOpen) setLeadOpen(false);
      }}
    >
      <header className="chat-topbar">
        <div className="chat-topbar-left">
          <input
            className="title-input is-draft"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="新话题（首条消息自动提炼）"
            aria-label="话题标题（可选）"
          />
        </div>

        <div className="chat-topbar-right">
          <div className="proj-add-wrap" onClick={(e) => e.stopPropagation()}>
            <button
              type="button"
              className="topbar-toggle"
              title="设置本话题主责（可选）"
              onClick={() => setLeadOpen((v) => !v)}
            >
              {leadAgentId && agentMap.get(leadAgentId) ? (
                <AgentAvatar agent={agentMap.get(leadAgentId)} size={18} />
              ) : (
                <Star size={13} />
              )}
              <span>
                主责：{leadAgentId ? agentMap.get(leadAgentId)?.displayName ?? leadAgentId : "未设"}
              </span>
            </button>
            {leadOpen && (
              <div className="proj-popover" style={{ left: "auto", right: 0, width: 248 }}>
                <button
                  type="button"
                  className="proj-pop-item"
                  onClick={() => {
                    setLeadAgentId("");
                    setLeadOpen(false);
                  }}
                >
                  <span style={{ color: "var(--ink-2)" }}>不设主责（全员平等自由）</span>
                  {!leadAgentId && <Check size={13} color="var(--blue)" />}
                </button>
                {availAgents.map((a) => (
                  <button
                    key={a.id}
                    type="button"
                    className="proj-pop-item"
                    onClick={() => {
                      setLeadAgentId(a.id);
                      setLeadOpen(false);
                    }}
                  >
                    <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                      <AgentAvatar agent={a} size={20} showHarnessCorner />
                      <span
                        style={{
                          fontFamily: "var(--font-body)",
                          fontWeight: 500,
                          color: "var(--ink-strong)",
                        }}
                      >
                        {a.displayName}
                      </span>
                      <span
                        style={{
                          fontSize: 11,
                          color: "var(--ink-3)",
                          overflow: "hidden",
                          textOverflow: "ellipsis",
                        }}
                      >
                        {a.model || a.adapter}
                      </span>
                    </span>
                    {leadAgentId === a.id && <Check size={13} color="var(--blue)" />}
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>
      </header>

      <div className="draft-canvas">
        <div className="draft-hero">
          <h1 className="draft-heading">这次聊什么？</h1>

          <div className="draft-composer">
            {mentionCandidates.length > 0 && (
              <div className="mention-pop">
                {mentionCandidates.map((item, idx) => (
                  <button
                    key={item.id}
                    type="button"
                    className={`mention-item${idx === mentionIdx ? " is-selected" : ""}`}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      applyMention(item.handle);
                    }}
                  >
                    <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                      {item.agent ? (
                        <AgentAvatar agent={item.agent} size={22} showHarnessCorner />
                      ) : (
                        <span className="dot" style={{ background: "var(--blue)" }} />
                      )}
                      <strong>@{item.handle}</strong>
                      <span style={{ color: "var(--ink-2)" }}>{item.label}</span>
                    </span>
                    <span
                      style={{
                        fontSize: 11,
                        color: "var(--ink-3)",
                        fontFamily: item.agent ? "var(--font-code)" : undefined,
                        whiteSpace: "nowrap",
                      }}
                    >
                      {item.sub}
                    </span>
                  </button>
                ))}
              </div>
            )}

            <textarea
              ref={textareaRef}
              autoFocus
              className="draft-textarea"
              rows={3}
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              placeholder="直接描述任务，或用 @ 呼叫成员，发送即创建话题…"
              onKeyDown={(e) => {
                if (mentionCandidates.length > 0) {
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    setMentionIdx((i) => (i + 1) % mentionCandidates.length);
                    return;
                  }
                  if (e.key === "ArrowUp") {
                    e.preventDefault();
                    setMentionIdx((i) => (i - 1 + mentionCandidates.length) % mentionCandidates.length);
                    return;
                  }
                  if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                    e.preventDefault();
                    applyMention(mentionCandidates[mentionIdx].handle);
                    return;
                  }
                }
                if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  void handleSend();
                }
              }}
            />

            <div className="draft-composer-foot">
              <div className="draft-composer-left">
                <div style={{ position: "relative" }}>
                  <button
                    type="button"
                    className={`repo-trigger${pickerOpen ? " is-open" : ""}`}
                    title={selectedProject ? `主工作目录：${selectedProject.path}` : "不关联本地目录"}
                    onClick={() => setPickerOpen((v) => !v)}
                  >
                    {selectedProject ? (
                      <Folder size={13} />
                    ) : (
                      <MessageSquare size={13} />
                    )}
                    <span className={selectedProject ? "repo-trigger-mono" : ""}>
                      {selectedProject ? selectedProject.name : "不关联目录"}
                    </span>
                    <ChevronDown size={13} />
                  </button>

                  {pickerOpen && (
                    <FolderPickerPopover
                      projects={projects}
                      selectedPaths={selectedProject ? [selectedProject.path] : []}
                      allowNone
                      onSelectProject={(p) => {
                        initializedRef.current = true;
                        setSelectedProjectId(p.id);
                      }}
                      onSelectPath={async (dirPath) => {
                        initializedRef.current = true;
                        const registered = await onRegisterProjectPath(dirPath);
                        setSelectedProjectId(registered.id);
                      }}
                      onSelectNone={() => {
                        initializedRef.current = true;
                        setSelectedProjectId(null);
                      }}
                      onClose={() => setPickerOpen(false)}
                    />
                  )}
                </div>

                {availAgents.slice(0, 4).map((a) => (
                  <button
                    key={a.id}
                    type="button"
                    className="quick-at"
                    onClick={() => {
                      setDraft((prev) => `${prev}${prev && !prev.endsWith(" ") ? " " : ""}@${a.name} `);
                      textareaRef.current?.focus();
                    }}
                  >
                    @{a.name}
                  </button>
                ))}
              </div>

              <button
                type="button"
                className="btn primary"
                disabled={!draft.trim() || sending}
                onClick={() => void handleSend()}
              >
                <ArrowUp size={14} />
                <span>{sending ? "创建中…" : "发送"}</span>
              </button>
            </div>
          </div>

          {errMsg && <div className="msg-error">{errMsg}</div>}
        </div>
      </div>
    </section>
  );
}
