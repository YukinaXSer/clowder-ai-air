import { BookOpen, Folder, Terminal, Users } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { Agent, Message, Thread } from "../lib/api";
import { Composer } from "./Composer";

interface ChatPaneProps {
  thread: Thread;
  messages: Message[];
  agents: Agent[];
  activeAgents: string[];
  onRenameThread: (title: string) => void;
  onSend: (content: string) => Promise<void>;
  onCancel: () => Promise<void>;
  onOpenMemory: () => void;
  onOpenAgents: () => void;
}

export function ChatPane({
  thread,
  messages,
  agents,
  activeAgents,
  onRenameThread,
  onSend,
  onCancel,
  onOpenMemory,
  onOpenAgents,
}: ChatPaneProps) {
  const [titleDraft, setTitleDraft] = useState(thread.title);
  const endRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setTitleDraft(thread.title);
  }, [thread.id, thread.title]);

  useEffect(() => {
    endRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [messages.length, messages[messages.length - 1]?.content]);

  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);

  return (
    <main className="main-pane">
      <header className="topbar">
        <div className="topbar-left">
          <input
            className="thread-title-input"
            value={titleDraft}
            onChange={(e) => setTitleDraft(e.target.value)}
            onBlur={() => {
              const trimmed = titleDraft.trim();
              if (trimmed && trimmed !== thread.title) onRenameThread(trimmed);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") (e.target as HTMLInputElement).blur();
            }}
          />
          {thread.projectPath && (
            <span className="path-pill" title={thread.projectPath}>
              <Folder size={12} />
              {thread.projectPath}
            </span>
          )}
        </div>

        <div className="topbar-right">
          {activeAgents.length > 0 && (
            <span style={{ fontSize: 12, color: "var(--blue)", marginRight: 4 }}>
              工作中：{activeAgents.map((id) => agentMap.get(id)?.name ?? id).join("、")}
            </span>
          )}
          <button className="pill-btn" onClick={onOpenMemory}>
            <BookOpen size={14} />
            <span>记忆</span>
          </button>
          <button className="pill-btn" onClick={onOpenAgents}>
            <Users size={14} />
            <span>成员</span>
          </button>
        </div>
      </header>

      <section className="timeline">
        <div className="timeline-inner">
          {messages.length === 0 && (
            <div className="empty-state">
              <h2>开始一段协作对话</h2>
              <p>
                直接输入问题，或用 <code>@claude</code> / <code>@codex</code> /{" "}
                <code>@gemini</code> 呼叫指定成员；多位成员同时响应时可自动并行。
              </p>
            </div>
          )}

          {messages.map((m) => {
            if (m.senderType === "user") {
              return (
                <div className="msg-block" key={m.id}>
                  <div className="msg-user">{m.content}</div>
                </div>
              );
            }
            if (m.senderType === "system") {
              return (
                <div className="msg-block" key={m.id}>
                  <div className="msg-system">{m.content}</div>
                </div>
              );
            }

            const ag = m.agentId ? agentMap.get(m.agentId) : undefined;
            return (
              <article className="msg-agent" key={m.id}>
                <div className="msg-agent-head">
                  <span
                    className="agent-badge-dot"
                    style={{ background: ag?.color ?? "var(--blue)" }}
                  />
                  <span className="agent-name">{ag?.displayName ?? m.agentId ?? "Agent"}</span>
                  {m.a2aDepth ? <span className="agent-meta">A2A #{m.a2aDepth}</span> : null}
                  {m.status === "streaming" && (
                    <span className="agent-meta" style={{ color: "var(--blue)" }}>
                      输出中…
                    </span>
                  )}
                  {m.status === "interrupted" && (
                    <span className="agent-meta" style={{ color: "var(--yellow)" }}>
                      已中断
                    </span>
                  )}
                  {m.usage && (m.usage.inputTokens || m.usage.outputTokens) ? (
                    <span className="agent-meta">
                      {m.usage.inputTokens ?? 0} in / {m.usage.outputTokens ?? 0} out
                    </span>
                  ) : null}
                </div>

                {m.thinking && (
                  <details className="msg-fold">
                    <summary>思考过程</summary>
                    <pre>{m.thinking}</pre>
                  </details>
                )}

                {m.toolEvents && m.toolEvents.length > 0 && (
                  <div style={{ display: "flex", flexDirection: "column", gap: 4 }}>
                    {m.toolEvents.map((te, idx) => (
                      <div className="tool-row" key={`${te.id || idx}-${te.type}`}>
                        <Terminal size={12} />
                        <span>
                          {te.type === "tool_use" ? `调用 ${te.toolName}` : `返回 ${te.toolName}`}
                        </span>
                        {te.input && (
                          <span style={{ color: "var(--ink-3)" }}>
                            {te.input.length > 90 ? `${te.input.slice(0, 90)}…` : te.input}
                          </span>
                        )}
                      </div>
                    ))}
                  </div>
                )}

                {m.content && <div className="msg-agent-body">{m.content}</div>}
                {m.errorText && <div className="msg-error">{m.errorText}</div>}
              </article>
            );
          })}
          <div ref={endRef} />
        </div>
      </section>

      <Composer
        threadId={thread.id}
        agents={agents}
        activeAgents={activeAgents}
        onSend={onSend}
        onCancel={onCancel}
      />
    </main>
  );
}
