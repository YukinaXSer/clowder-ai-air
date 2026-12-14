import { ArrowUp, Square } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, type Agent, type RoutingDecision } from "../lib/api";
import { AgentAvatar, formatHarnessModel } from "./AgentAvatar";

interface ComposerProps {
  topicId: string;
  agents: Agent[];
  activeAgents: string[];
  draft: string;
  onDraftChange: (v: string) => void;
  onSend: (content: string) => Promise<void>;
  onCancel: () => Promise<void>;
}

export function Composer({
  topicId,
  agents,
  activeAgents,
  draft,
  onDraftChange,
  onSend,
  onCancel,
}: ComposerProps) {
  const [sending, setSending] = useState(false);
  const [routing, setRouting] = useState<RoutingDecision | null>(null);
  const [mentionIdx, setMentionIdx] = useState(0);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const availAgents = useMemo(() => agents.filter((a) => a.available), [agents]);

  const mentionQuery = useMemo(() => {
    const m = draft.match(/(?:^|\s)@([^\s@]*)$/);
    return m ? m[1].toLowerCase() : null;
  }, [draft]);

  const mentionCandidates = useMemo(() => {
    if (mentionQuery === null) return [];
    const specials = [
      { id: "__all__", handle: "all", label: "全体可用成员", sub: "并行响应", agent: undefined as Agent | undefined },
      { id: "__topic__", handle: "topic", label: "本话题参与者", sub: "帖内协作", agent: undefined as Agent | undefined },
    ];
    const items = [
      ...availAgents.map((a) => ({
        id: a.id,
        handle: a.name,
        label: a.displayName,
        aliases: a.aliases,
        sub: formatHarnessModel(a.adapter, a.model),
        agent: a as Agent | undefined,
      })),
      ...specials.map((s) => ({ ...s, aliases: [] as string[] })),
    ];
    if (!mentionQuery) return items;
    return items.filter(
      (i) =>
        i.handle.toLowerCase().includes(mentionQuery) ||
        i.label.toLowerCase().includes(mentionQuery) ||
        i.aliases.some((al) => al.toLowerCase().includes(mentionQuery)),
    );
  }, [mentionQuery, availAgents]);

  useEffect(() => {
    setMentionIdx(0);
  }, [mentionQuery]);

  const activeKey = activeAgents.join(",");

  useEffect(() => {
    const timer = window.setTimeout(() => {
      api
        .previewRouting(topicId, draft)
        .then(setRouting)
        .catch(() => setRouting(null));
    }, 150);
    return () => window.clearTimeout(timer);
  }, [topicId, draft, activeKey]);

  const applyMention = (handle: string) => {
    onDraftChange(draft.replace(/(^|\s)@[^\s@]*$/, `$1@${handle} `));
    textareaRef.current?.focus();
  };

  const handleSubmit = async () => {
    const trimmed = draft.trim();
    if (!trimmed || sending) return;
    setSending(true);
    try {
      onDraftChange("");
      await onSend(trimmed);
    } finally {
      setSending(false);
    }
  };

  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);
  const steeredIds = routing?.steeredAgentIds ?? [];
  const willSteer = steeredIds.length > 0;

  return (
    <div className="composer-wrap">
      <div className="composer-box">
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
                  {item.label !== item.handle && (
                    <span style={{ color: "var(--ink-2)" }}>{item.label}</span>
                  )}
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
          className="composer-textarea"
          value={draft}
          rows={2}
          placeholder={
            activeAgents.length > 0
              ? "成员干活中，直接输入即可实时插话纠偏（或 @某人 指定对象）…"
              : "直接说话，或用 @ 呼叫成员（Enter 发送，Shift+Enter 换行）…"
          }
          onChange={(e) => onDraftChange(e.target.value)}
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
          <div className="routing-bar">
            {availAgents.slice(0, 4).map((a) => (
              <button
                key={a.id}
                type="button"
                className="quick-at"
                onClick={() => {
                  onDraftChange(`${draft}${draft && !draft.endsWith(" ") ? " " : ""}@${a.name} `);
                  textareaRef.current?.focus();
                }}
              >
                @{a.name}
              </button>
            ))}
            <span style={{ marginLeft: 4, color: willSteer ? "var(--blue)" : undefined }}>
              {willSteer
                ? `· 将实时插话给 ${steeredIds.map((id) => agentMap.get(id)?.displayName ?? id).join("、")}`
                : routing?.layer === "layer2_decision_api"
                  ? "· Decision API 自动路由"
                  : routing && routing.targetAgentIds.length > 0
                    ? `· 将发给 ${routing.targetAgentIds.map((id) => agentMap.get(id)?.displayName ?? id).join("、")}`
                    : ""}
            </span>
          </div>

          <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
            {activeAgents.length > 0 && (
              <button type="button" className="btn danger" onClick={() => void onCancel()}>
                <Square size={12} />
                <span>停止 ({activeAgents.length})</span>
              </button>
            )}
            <button
              type="button"
              className="btn primary"
              disabled={!draft.trim() || sending}
              onClick={() => void handleSubmit()}
            >
              <ArrowUp size={14} />
              <span>{willSteer ? "插话" : "发送"}</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
