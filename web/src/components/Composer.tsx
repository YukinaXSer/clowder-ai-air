import { ArrowUp, Square } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, type Agent, type RoutingDecision } from "../lib/api";

interface ComposerProps {
  threadId: string;
  agents: Agent[];
  activeAgents: string[];
  onSend: (content: string) => Promise<void>;
  onCancel: () => Promise<void>;
}

export function Composer({ threadId, agents, activeAgents, onSend, onCancel }: ComposerProps) {
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [routing, setRouting] = useState<RoutingDecision | null>(null);
  const [mentionIdx, setMentionIdx] = useState(0);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const availAgents = useMemo(() => agents.filter((a) => a.available), [agents]);

  // Detect active `@query` right before cursor for autocomplete.
  const mentionQuery = useMemo(() => {
    const m = text.match(/(?:^|\s)@([^\s@]*)$/);
    return m ? m[1].toLowerCase() : null;
  }, [text]);

  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null) return [];
    const specials = [
      { id: "__all__", handle: "all", label: "全体可用成员", role: "群发并发" },
      { id: "__thread__", handle: "thread", label: "本帖参与者", role: "帖内协作" },
    ];
    const items = [
      ...availAgents.map((a) => ({
        id: a.id,
        handle: a.name,
        label: a.displayName,
        role: a.role,
        color: a.color,
      })),
      ...specials.map((s) => ({ ...s, color: "var(--blue)" })),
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

  // Debounced live routing preview from backend (single source of truth).
  useEffect(() => {
    const timer = window.setTimeout(() => {
      api
        .previewRouting(threadId, text)
        .then(setRouting)
        .catch(() => setRouting(null));
    }, 140);
    return () => window.clearTimeout(timer);
  }, [threadId, text]);

  const applyMention = (handle: string) => {
    setText((prev) => prev.replace(/(^|\s)@[^\s@]*$/, `$1@${handle} `));
    textareaRef.current?.focus();
  };

  const handleSubmit = async () => {
    const trimmed = text.trim();
    if (!trimmed || sending) return;
    setSending(true);
    try {
      setText("");
      await onSend(trimmed);
    } finally {
      setSending(false);
    }
  };

  const agentById = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);

  return (
    <div className="composer-wrap">
      <div className="composer-box">
        {mentionCandidates.length > 0 && (
          <div className="mention-pop">
            {mentionCandidates.map((item, idx) => (
              <button
                key={item.id}
                type="button"
                className={`mention-item${idx === mentionIdx ? " selected" : ""}`}
                onMouseDown={(e) => {
                  e.preventDefault();
                  applyMention(item.handle);
                }}
              >
                <span style={{ display: "flex", alignItems: "center", gap: 7 }}>
                  <span className="agent-badge-dot" style={{ background: item.color }} />
                  <strong>@{item.handle}</strong>
                  <span style={{ color: "var(--ink-2)" }}>{item.label}</span>
                </span>
                <span style={{ fontSize: 11.5, color: "var(--ink-3)" }}>{item.role}</span>
              </button>
            ))}
          </div>
        )}

        <textarea
          ref={textareaRef}
          className="composer-textarea"
          value={text}
          rows={2}
          placeholder="输入消息，@ 呼叫成员，#ideate 并行发散，#execute 串行接力（Enter 发送，Shift+Enter 换行）"
          onChange={(e) => setText(e.target.value)}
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
              void handleSubmit();
            }
          }}
        />

        <div className="composer-bar">
          <div className="routing-preview">
            <span>将由</span>
            {routing && routing.targetAgentIds.length > 0 ? (
              <>
                {routing.targetAgentIds.map((id) => {
                  const a = agentById.get(id);
                  return (
                    <span className="routing-chip" key={id}>
                      <span
                        className="agent-badge-dot"
                        style={{ background: a?.color ?? "var(--blue)", width: 7, height: 7 }}
                      />
                      {a?.name ?? id}
                    </span>
                  );
                })}
                <span>{routing.mode === "ideate" ? "并行" : "串行"}响应</span>
              </>
            ) : (
              <span>无可用成员</span>
            )}
          </div>

          <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
            {activeAgents.length > 0 && (
              <button className="pill-btn danger" onClick={() => void onCancel()}>
                <Square size={12} />
                <span>停止 ({activeAgents.length})</span>
              </button>
            )}
            <button
              className="pill-btn primary"
              disabled={!text.trim() || sending}
              onClick={() => void handleSubmit()}
            >
              <ArrowUp size={14} />
              <span>发送</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
