import { ArrowRight, Check, ChevronRight, MessageSquare, PanelRight, Plus, Star } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  STATUS_META,
  type Agent,
  type Message,
  type Project,
  type Topic,
} from "../lib/api";
import { AgentAvatar, formatHarnessModel, getHarnessInfo } from "./AgentAvatar";
import { Composer } from "./Composer";

interface ChatPaneProps {
  topic: Topic;
  projects: Project[];
  messages: Message[];
  agents: Agent[];
  activeAgents: string[];
  sceneOpen: boolean;
  diffCount: number;
  draft: string;
  onDraftChange: (v: string) => void;
  onToggleScene: () => void;
  onRenameTopic: (title: string) => void;
  onSetLeadAgent: (agentId: string) => Promise<void>;
  onToggleProject: (projectId: string) => Promise<void>;
  onAddProjectPath: (dirPath: string) => Promise<void>;
  onSend: (content: string) => Promise<void>;
  onResolveDecision: (msgId: string, option: string) => Promise<void>;
  onCancel: () => Promise<void>;
}

function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
}

type TimelineItem =
  | { kind: "message"; message: Message }
  | { kind: "dm_group"; id: string; messages: Message[] };

function groupTimelineItems(messages: Message[]): TimelineItem[] {
  const items: TimelineItem[] = [];
  for (const m of messages) {
    if (m.channel === "dm") {
      const prev = items[items.length - 1];
      if (prev && prev.kind === "dm_group") {
        prev.messages.push(m);
      } else {
        items.push({ kind: "dm_group", id: `dm-${m.id}`, messages: [m] });
      }
    } else {
      items.push({ kind: "message", message: m });
    }
  }
  return items;
}

function summarizeDMPreview(text: string): string {
  const first = text.replace(/\s+/g, " ").trim();
  if (first.length <= 36) return first;
  return `${first.slice(0, 36)}…`;
}

export function ChatPane({
  topic,
  projects,
  messages,
  agents,
  activeAgents,
  sceneOpen,
  diffCount,
  draft,
  onDraftChange,
  onToggleScene,
  onRenameTopic,
  onSetLeadAgent,
  onToggleProject,
  onAddProjectPath,
  onSend,
  onResolveDecision,
  onCancel,
}: ChatPaneProps) {
  const [titleDraft, setTitleDraft] = useState(topic.title);
  const [projPopOpen, setProjPopOpen] = useState(false);
  const [leadPopOpen, setLeadPopOpen] = useState(false);
  const [customPath, setCustomPath] = useState("");
  const endRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setTitleDraft(topic.title);
  }, [topic.id, topic.title]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [messages.length, messages[messages.length - 1]?.content]);

  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);
  const timelineItems = useMemo(() => groupTimelineItems(messages), [messages]);
  const st = STATUS_META[topic.status] ?? STATUS_META.needs_reply;

  return (
    <section className="chat-col">
      <header className="chat-topbar">
        <div className="chat-topbar-left">
          <input
            className="title-input"
            value={titleDraft}
            onChange={(e) => setTitleDraft(e.target.value)}
            onBlur={() => {
              const trimmed = titleDraft.trim();
              if (trimmed && trimmed !== topic.title) onRenameTopic(trimmed);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") (e.target as HTMLInputElement).blur();
            }}
          />

          {topic.projects.map((p) => (
            <span className="proj-chip" key={p.id} title={p.path}>
              {p.name}
            </span>
          ))}

          <div className="proj-add-wrap">
            <button
              type="button"
              className="proj-add-btn"
              onClick={() => setProjPopOpen((v) => !v)}
            >
              <Plus size={12} />
              <span>项目</span>
            </button>
            {projPopOpen && (
              <div className="proj-popover">
                {projects.map((p) => {
                  const attached = topic.projects.some((tp) => tp.id === p.id);
                  return (
                    <button
                      key={p.id}
                      type="button"
                      className="proj-pop-item"
                      onClick={async () => {
                        await onToggleProject(p.id);
                        setProjPopOpen(false);
                      }}
                    >
                      <span style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{p.name}</span>
                      {attached && <Check size={13} color="var(--blue)" />}
                    </button>
                  );
                })}
                <div style={{ display: "flex", gap: 4, paddingTop: 4, borderTop: "1px solid var(--hairline)" }}>
                  <input
                    value={customPath}
                    onChange={(e) => setCustomPath(e.target.value)}
                    placeholder="挂载本地目录路径..."
                    style={{
                      flex: 1,
                      height: 26,
                      padding: "0 7px",
                      borderRadius: 5,
                      border: "none",
                      background: "var(--subtle)",
                      fontSize: 11.5,
                      outline: "none",
                    }}
                    onKeyDown={async (e) => {
                      if (e.key === "Enter" && customPath.trim()) {
                        await onAddProjectPath(customPath.trim());
                        setCustomPath("");
                        setProjPopOpen(false);
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="btn primary"
                    style={{ height: 26, padding: "0 8px", fontSize: 11.5 }}
                    disabled={!customPath.trim()}
                    onClick={async () => {
                      await onAddProjectPath(customPath.trim());
                      setCustomPath("");
                      setProjPopOpen(false);
                    }}
                  >
                    加
                  </button>
                </div>
              </div>
            )}
          </div>
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
          <div className="proj-add-wrap">
            <button
              type="button"
              className="topbar-toggle"
              title="设置本话题主责（协作规则会自动注入各成员上下文）"
              onClick={() => {
                setLeadPopOpen((v) => !v);
                setProjPopOpen(false);
              }}
            >
              {topic.leadAgentId && agentMap.get(topic.leadAgentId) ? (
                <AgentAvatar agent={agentMap.get(topic.leadAgentId)} size={18} />
              ) : (
                <Star size={13} />
              )}
              <span>
                主责：{topic.leadAgentId ? agentMap.get(topic.leadAgentId)?.displayName ?? topic.leadAgentId : "未设"}
              </span>
            </button>
            {leadPopOpen && (
              <div className="proj-popover" style={{ left: "auto", right: 0, width: 248 }}>
                <button
                  type="button"
                  className="proj-pop-item"
                  onClick={async () => {
                    await onSetLeadAgent("");
                    setLeadPopOpen(false);
                  }}
                >
                  <span style={{ color: "var(--ink-2)" }}>不设主责（全员平等自由）</span>
                  {!topic.leadAgentId && <Check size={13} color="var(--blue)" />}
                </button>
                {agents
                  .filter((a) => a.available)
                  .map((a) => (
                    <button
                      key={a.id}
                      type="button"
                      className="proj-pop-item"
                      onClick={async () => {
                        await onSetLeadAgent(a.id);
                        setLeadPopOpen(false);
                      }}
                    >
                      <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                        <AgentAvatar agent={a} size={20} showHarnessCorner />
                        <span style={{ fontFamily: "var(--font-body)", fontWeight: 500, color: "var(--ink-strong)" }}>
                          {a.displayName}
                        </span>
                        <span style={{ fontSize: 11, color: "var(--ink-3)", overflow: "hidden", textOverflow: "ellipsis" }}>
                          {a.model || getHarnessInfo(a.adapter).label}
                        </span>
                      </span>
                      {topic.leadAgentId === a.id && <Check size={13} color="var(--blue)" />}
                    </button>
                  ))}
              </div>
            )}
          </div>
          <span className="status-tag" style={{ background: st.tint, color: st.ink }}>
            <span className="dot" style={{ background: st.color }} />
            {st.label}
          </span>
          <button
            type="button"
            className={`topbar-toggle${sceneOpen ? " is-active" : ""}`}
            onClick={onToggleScene}
          >
            <PanelRight size={14} />
            <span>现场 ({diffCount})</span>
          </button>
        </div>
      </header>

      <div className="timeline">
        <div className="timeline-inner">
          {messages.length === 0 && (
            <div className="empty-state">
              <h2>开始这段话题</h2>
              <p>
                直接描述需求，或用{" "}
                {agents
                  .filter((a) => a.available)
                  .slice(0, 3)
                  .map((a, idx) => (
                    <span key={a.id}>
                      {idx > 0 ? " / " : ""}
                      <code>@{a.name}</code>
                    </span>
                  ))}{" "}
                点名成员。改动的文件会实时出现在右侧「现场」。
              </p>
            </div>
          )}

          {timelineItems.map((item) => {
            if (item.kind === "dm_group") {
              const pairNames: string[] = [];
              const seenIds = new Set<string>();
              for (const dm of item.messages) {
                for (const id of [dm.agentId, dm.recipientAgentId]) {
                  if (id && !seenIds.has(id)) {
                    seenIds.add(id);
                    pairNames.push(agentMap.get(id)?.displayName ?? id);
                  }
                }
              }
              const streaming = item.messages.some((dm) => dm.status === "streaming");
              const lastDM = item.messages[item.messages.length - 1];
              const preview = lastDM?.content ? summarizeDMPreview(lastDM.content) : "";

              return (
                <details className="dm-fold" key={item.id}>
                  <summary>
                    <ChevronRight size={13} className="dm-chevron" />
                    <MessageSquare size={12.5} className="dm-icon" />
                    <span className="dm-title">
                      {pairNames.length > 0 ? pairNames.join(" ↔ ") : "同伴"} 私聊了 {item.messages.length} 条
                    </span>
                    {streaming && <span className="dm-live">沟通中…</span>}
                    {preview && <span className="dm-preview">· {preview}</span>}
                  </summary>
                  <div className="dm-list">
                    {item.messages.map((dm) => {
                      const fromName =
                        (dm.agentId ? agentMap.get(dm.agentId)?.displayName : undefined) ??
                        dm.senderName ??
                        dm.agentId ??
                        "成员";
                      const toName = dm.recipientAgentId
                        ? agentMap.get(dm.recipientAgentId)?.displayName ?? dm.recipientAgentId
                        : "";
                      return (
                        <div className="dm-item" key={dm.id}>
                          <div className="dm-item-head">
                            <span className="dm-item-who">
                              {fromName}
                              {toName ? ` → ${toName}` : ""}
                            </span>
                            <span className="msg-meta">{formatTime(dm.createdAt)}</span>
                            {dm.status === "streaming" && (
                              <span className="msg-meta" style={{ color: "var(--blue)" }}>
                                回复中…
                              </span>
                            )}
                          </div>
                          {dm.content && <div className="dm-item-body">{dm.content}</div>}
                          {dm.errorText && <div className="msg-error">{dm.errorText}</div>}
                        </div>
                      );
                    })}
                  </div>
                </details>
              );
            }

            const m = item.message;
            if (m.senderType === "user") {
              return (
                <div className="msg-block" key={m.id}>
                  <div className="msg-user">{m.content}</div>
                  {m.routingNote && <div className="msg-user-note">{m.routingNote}</div>}
                </div>
              );
            }

            if (m.senderType === "system") {
              return (
                <div className="msg-block" key={m.id}>
                  {m.content && <div className="msg-system">{m.content}</div>}
                  {m.decision && (
                    <div
                      className={`decision-box${m.decision.resolved ? " is-done" : ""}`}
                      style={{ marginLeft: 0 }}
                    >
                      <div className="decision-q">
                        {m.decision.resolved
                          ? `已拍板：${m.decision.resolved}`
                          : m.decision.question}
                      </div>
                      {!m.decision.resolved && (
                        <div className="decision-opts">
                          {m.decision.options.map((opt, idx) => (
                            <button
                              key={opt}
                              type="button"
                              className={`btn${idx === 0 ? " primary" : ""}`}
                              onClick={() => void onResolveDecision(m.id, opt)}
                            >
                              {opt}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            }

            const ag = m.agentId ? agentMap.get(m.agentId) : undefined;
            const toolCount = m.toolEvents?.length ?? 0;
            const hasSteps = Boolean(m.thinking) || toolCount > 0;
            const isLead = Boolean(ag && topic.leadAgentId && ag.id === topic.leadAgentId);

            return (
              <article className="msg-agent-row" key={m.id}>
                <AgentAvatar
                  agent={
                    ag ?? {
                      displayName: m.senderName ?? m.agentId ?? "Agent",
                      name: m.agentId ?? "agent",
                      avatar: "",
                      color: "#2383e2",
                      adapter: "claude",
                    }
                  }
                  size={30}
                  showHarnessCorner
                />

                <div className="msg-agent-col">
                  <div className="msg-agent-head">
                    <span className="msg-sender">{ag?.displayName ?? m.senderName ?? m.agentId}</span>
                    {ag && (
                      <span className="msg-spec">
                        {formatHarnessModel(ag.adapter, ag.model)}
                      </span>
                    )}
                    {isLead && <span className="msg-lead-tag">主责</span>}
                    <span className="msg-meta">{formatTime(m.createdAt)}</span>
                    {m.status === "streaming" && (
                      <span className="msg-meta" style={{ color: "var(--blue)" }}>
                        干活中…
                      </span>
                    )}
                    {m.status === "interrupted" && (
                      <span className="msg-meta" style={{ color: "var(--amber)" }}>
                        已中断
                      </span>
                    )}
                    {m.usage && (m.usage.inputTokens || m.usage.outputTokens) ? (
                      <span className="msg-meta">
                        {m.usage.inputTokens ?? 0} in / {m.usage.outputTokens ?? 0} out
                      </span>
                    ) : null}
                  </div>

                  {m.routingNote && <div className="msg-route-note">{m.routingNote}</div>}

                  {hasSteps && (
                    <details className="steps-fold">
                      <summary>
                        <ChevronRight size={13} />
                        <span>
                          {m.status === "streaming" ? "正在执行" : "已完成"}
                          {toolCount > 0 ? ` ${toolCount} 条工具事件` : ""}
                          {m.thinking ? (toolCount > 0 ? " · 含思考过程" : " 思考过程") : ""}
                        </span>
                      </summary>
                      <div className="steps-detail">
                        {m.thinking && <pre>{m.thinking}</pre>}
                        {m.toolEvents?.map((te, idx) => (
                          <div key={`${te.id || idx}-${te.type}`}>
                            [{te.type === "tool_use" ? "调用" : "返回"} {te.toolName}]{" "}
                            {te.input || te.output || ""}
                          </div>
                        ))}
                      </div>
                    </details>
                  )}

                  {m.content && <div className="msg-body">{m.content}</div>}

                  {m.decision && (
                    <div className={`decision-box${m.decision.resolved ? " is-done" : ""}`}>
                      <div className="decision-q">
                        {m.decision.resolved
                          ? `已拍板：${m.decision.resolved}`
                          : m.decision.question}
                      </div>
                      {!m.decision.resolved && (
                        <div className="decision-opts">
                          {m.decision.options.map((opt, idx) => (
                            <button
                              key={opt}
                              type="button"
                              className={`btn${idx === 0 ? " primary" : ""}`}
                              onClick={() => void onResolveDecision(m.id, opt)}
                            >
                              {opt}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {m.action && (m.action.action === "handoff" || m.action.action === "parallel") && m.action.targets && m.action.targets.length > 0 && (
                    <div className="handoff-note">
                      <ArrowRight size={12} />
                      <span>
                        已交给{" "}
                        {m.action.targets.map((id) => agentMap.get(id)?.displayName ?? id).join("、")}
                        {m.action.goal ? `：${m.action.goal}` : ""}
                      </span>
                    </div>
                  )}

                  {m.errorText && <div className="msg-error">{m.errorText}</div>}
                </div>
              </article>
            );
          })}
          <div ref={endRef} />
        </div>
      </div>

      <Composer
        topicId={topic.id}
        agents={agents}
        activeAgents={activeAgents}
        draft={draft}
        onDraftChange={onDraftChange}
        onSend={onSend}
        onCancel={onCancel}
      />
    </section>
  );
}
