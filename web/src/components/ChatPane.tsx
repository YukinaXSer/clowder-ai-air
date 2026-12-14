import { ArrowRight, Check, ChevronRight, Copy, Folder, Info, MessageSquare, PanelRight, Plus, Star } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  STATUS_META,
  type Agent,
  type Message,
  type ToolEvent,
  type Topic,
} from "../lib/api";
import { AgentAvatar, getHarnessInfo } from "./AgentAvatar";
import { Composer } from "./Composer";

interface ChatPaneProps {
  topic: Topic;
  messages: Message[];
  agents: Agent[];
  activeAgents: string[];
  sceneOpen: boolean;
  draft: string;
  onDraftChange: (v: string) => void;
  onToggleScene: () => void;
  onOpenFilesPanel: (openAttachPicker?: boolean) => void;
  onRenameTopic: (title: string) => void;
  onSetLeadAgent: (agentId: string) => Promise<void>;
  onSend: (content: string) => Promise<void>;
  onResolveDecision: (msgId: string, option: string) => Promise<void>;
  onCancel: () => Promise<void>;
}

function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" });
}

function basenameOf(raw: string): string {
  const cleaned = raw.trim().replace(/[?#].*$/, "").replace(/\/+$/, "");
  const parts = cleaned.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? cleaned;
}

function summarizeToolTarget(ev: ToolEvent): string {
  const raw = (ev.input ?? "").trim();
  if (raw.startsWith("{")) {
    try {
      const obj = JSON.parse(raw) as Record<string, unknown>;
      for (const key of ["file_path", "path", "filepath", "file", "target_file"]) {
        const v = obj[key];
        if (typeof v === "string" && v.trim()) {
          const base = basenameOf(v);
          return base.length > 32 ? `${base.slice(0, 31)}…` : base;
        }
      }
      for (const key of ["pattern", "query", "command", "cmd", "url"]) {
        const v = obj[key];
        if (typeof v === "string" && v.trim()) {
          const line = v.replace(/\s+/g, " ").trim();
          return line.length > 28 ? `${line.slice(0, 27)}…` : line;
        }
      }
    } catch {
      // fall through to plain text / tool name
    }
  }
  return ev.toolName || "工具";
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
  messages,
  agents,
  activeAgents,
  sceneOpen,
  draft,
  onDraftChange,
  onToggleScene,
  onOpenFilesPanel,
  onRenameTopic,
  onSetLeadAgent,
  onSend,
  onResolveDecision,
  onCancel,
}: ChatPaneProps) {
  const [titleDraft, setTitleDraft] = useState(topic.title);
  const [leadPopOpen, setLeadPopOpen] = useState(false);
  const [expandedStepsIds, setExpandedStepsIds] = useState<Record<string, boolean>>({});
  const [copiedMsgId, setCopiedMsgId] = useState<string | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const endRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  const toggleSteps = (msgId: string) => {
    setExpandedStepsIds((prev) => ({ ...prev, [msgId]: !prev[msgId] }));
  };

  const handleCopyContent = (msgId: string, text: string) => {
    void navigator.clipboard?.writeText(text);
    setCopiedMsgId(msgId);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => {
      setCopiedMsgId((curr) => (curr === msgId ? null : curr));
    }, 1200);
  };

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

          {topic.projects.map((p, idx) => (
            <button
              type="button"
              className={`proj-chip${idx > 0 ? " is-ref" : ""}`}
              key={p.id}
              title={
                idx === 0
                  ? `主工作目录 (CLI cwd)：${p.path}（点击打开右侧文件面板）`
                  : `附挂参考目录：${p.path}（点击打开右侧文件面板）`
              }
              onClick={() => onOpenFilesPanel(false)}
            >
              {idx === 0 && <Folder size={11} color="var(--blue)" />}
              <span>{idx === 0 ? p.name : `+${p.name}`}</span>
            </button>
          ))}

          <button
            type="button"
            className="proj-add-btn"
            title="在右侧文件面板附挂参考目录"
            onClick={() => onOpenFilesPanel(true)}
          >
            <Plus size={12} />
            <span>{topic.projects.length === 0 ? "目录" : "参考仓"}</span>
          </button>
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
          <div className="proj-add-wrap">
            <button
              type="button"
              className="topbar-toggle"
              title="设置本话题主责（协作规则会自动注入各成员上下文）"
              onClick={() => setLeadPopOpen((v) => !v)}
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
            <span>文件 ({topic.projects.length})</span>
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
                点名成员，也可在右侧「文件」面板随时引用文件。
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
            const allToolEvents = m.toolEvents ?? [];
            const toolUses = allToolEvents.filter((te) => te.type === "tool_use");
            const toolCallCount = toolUses.length > 0 ? toolUses.length : allToolEvents.length;
            const primaryTool = toolUses[0] ?? allToolEvents[0];
            const primaryTarget = primaryTool ? summarizeToolTarget(primaryTool) : "";
            const hasThinking = Boolean(m.thinking);
            const hasSteps = hasThinking || allToolEvents.length > 0;
            const onlyThinking = hasThinking && allToolEvents.length === 0;
            const isStepsOpen = Boolean(expandedStepsIds[m.id]);
            const isLead = Boolean(ag && topic.leadAgentId && ag.id === topic.leadAgentId);
            const explicitModel = ag?.model?.trim() ?? "";
            const inTok = m.usage?.inputTokens ?? 0;
            const outTok = m.usage?.outputTokens ?? 0;
            const hasUsage = Boolean(m.usage && (inTok || outTok));
            const harnessLabel = ag ? getHarnessInfo(ag.adapter).label : "";
            const modelLine = explicitModel
              ? `${harnessLabel ? `${harnessLabel} · ` : ""}${explicitModel}`
              : harnessLabel
                ? `${harnessLabel}（默认模型）`
                : "";
            const drawerModelLine = explicitModel
              ? `${harnessLabel ? `${harnessLabel} · ` : ""}${explicitModel}`
              : harnessLabel;
            const hasMetaInfo = Boolean(modelLine || hasUsage);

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
                  size={36}
                  showHarnessCorner
                />

                <div className="msg-agent-col">
                  <div className="msg-agent-head">
                    <div className="msg-agent-head-left">
                      <span className="msg-sender">{ag?.displayName ?? m.senderName ?? m.agentId}</span>
                      {isLead && <span className="msg-lead-tag">主责</span>}
                      {explicitModel && <span className="msg-model">{explicitModel}</span>}
                      <span className="msg-meta">{formatTime(m.createdAt)}</span>
                      {onlyThinking && (
                        <>
                          <span className="msg-head-sep" aria-hidden="true">·</span>
                          <button
                            type="button"
                            className={`msg-think-toggle${m.status === "streaming" ? " is-live" : ""}`}
                            aria-expanded={isStepsOpen}
                            onClick={() => toggleSteps(m.id)}
                          >
                            <span>{m.status === "streaming" ? "思考中" : "已思考"}</span>
                            <ChevronRight size={12} className="msg-chev" />
                          </button>
                        </>
                      )}
                      {m.status === "streaming" && !onlyThinking && (
                        <span className="msg-live">
                          <span className="dot" style={{ background: "var(--blue)" }} />
                          干活中
                        </span>
                      )}
                      {m.status === "interrupted" && (
                        <span className="msg-meta" style={{ color: "var(--amber)" }}>
                          已中断
                        </span>
                      )}
                    </div>

                    {(hasMetaInfo || Boolean(m.content)) && (
                      <div className="msg-agent-head-right">
                        {hasMetaInfo && (
                          <span className="msg-info-wrap">
                            <button
                              type="button"
                              className="msg-icon-btn"
                              aria-label="查看模型与用量"
                            >
                              <Info size={13} />
                            </button>
                            <span className="msg-info-pop" role="tooltip">
                              {modelLine && <span>{modelLine}</span>}
                              {hasUsage && (
                                <span>
                                  输入 {inTok.toLocaleString()} · 输出 {outTok.toLocaleString()} tokens
                                </span>
                              )}
                            </span>
                          </span>
                        )}
                        {m.content && (
                          <button
                            type="button"
                            className={`msg-icon-btn${copiedMsgId === m.id ? " is-copied" : ""}`}
                            title={copiedMsgId === m.id ? "已复制" : "复制回复"}
                            aria-label={copiedMsgId === m.id ? "已复制" : "复制回复"}
                            onClick={() => handleCopyContent(m.id, m.content)}
                          >
                            {copiedMsgId === m.id ? <Check size={13} /> : <Copy size={13} />}
                          </button>
                        )}
                      </div>
                    )}
                  </div>

                  {m.routingNote && <div className="msg-route-note">{m.routingNote}</div>}

                  {allToolEvents.length > 0 && (
                    <button
                      type="button"
                      className={`msg-tool-toggle${m.status === "streaming" ? " is-live" : ""}`}
                      aria-expanded={isStepsOpen}
                      onClick={() => toggleSteps(m.id)}
                    >
                      <ChevronRight size={13} className="msg-chev" />
                      <span>
                        {m.status === "streaming" ? (
                          <>
                            正在执行 <span className="msg-tool-file">{primaryTarget}</span>…
                          </>
                        ) : (
                          <>
                            执行了 <span className="msg-tool-file">{primaryTarget}</span>
                            {toolCallCount > 1 ? ` 等 ${toolCallCount} 步` : ""}
                            {hasThinking ? " · 含思考" : ""}
                          </>
                        )}
                      </span>
                    </button>
                  )}

                  {hasSteps && isStepsOpen && (
                    <div className="steps-panel">
                      {m.thinking && <div className="steps-think-text">{m.thinking}</div>}
                      {allToolEvents.length > 0 && (
                        <div className="steps-tool-list">
                          {allToolEvents.map((te, idx) => (
                            <div className="steps-tool-row" key={`${te.id || idx}-${te.type}`}>
                              <span className="steps-tool-name">
                                {te.type === "tool_use" ? "调用" : "返回"} {te.toolName}
                              </span>
                              {(te.input || te.output) && (
                                <span className="steps-tool-detail">{te.input || te.output}</span>
                              )}
                            </div>
                          ))}
                        </div>
                      )}
                      {(drawerModelLine || hasUsage) && (
                        <div className="steps-drawer-meta">
                          {drawerModelLine && <span>{drawerModelLine}</span>}
                          {drawerModelLine && hasUsage && <span aria-hidden="true">·</span>}
                          {hasUsage && (
                            <span>
                              输入 {inTok.toLocaleString()} / 输出 {outTok.toLocaleString()} tokens
                            </span>
                          )}
                        </div>
                      )}
                    </div>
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
