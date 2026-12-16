import { Compass, Infinity as InfinityIcon, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { isAgentReady, type Agent } from "../lib/api";
import { AVATAR_SIZE, AgentAvatar, getHarnessInfo } from "./AgentAvatar";
import "./LeadRoster.css";

interface LeadRosterProps {
  agents: Agent[];
  leadAgentId: string;
  endlessMode?: boolean;
  endlessRounds?: number;
  endlessRetrying?: boolean;
  placement: "hero" | "topbar";
  popUp?: boolean;
  onSelect: (agentId: string) => void | Promise<void>;
  onToggleEndless?: (enabled: boolean) => void | Promise<void>;
}

const MAX_INLINE_OTHERS = 5;

/**
 * Scheme B direct member-avatar roster for topic coordinator ("统筹"):
 * - Unset: quiet Compass icon + equal-weight member avatars (1-click sets coordinator).
 * - Set: selected member expands into a subtle pill with Compass icon + clear button,
 *   remaining members step back cleanly beside it (stacked and fanning on hover in topbar).
 * - Zero "统筹" text badge clutter; role is communicated via the Compass icon and tooltips.
 */
export function LeadRoster({
  agents,
  leadAgentId,
  endlessMode = false,
  endlessRounds = 0,
  endlessRetrying = false,
  placement,
  popUp = false,
  onSelect,
  onToggleEndless,
}: LeadRosterProps) {
  const [busy, setBusy] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const moreRef = useRef<HTMLDivElement>(null);

  const availAgents = useMemo(() => agents.filter((a) => isAgentReady(a)), [agents]);
  const leadAgent = useMemo(
    () => (leadAgentId ? agents.find((a) => a.id === leadAgentId) ?? null : null),
    [agents, leadAgentId],
  );

  const others = useMemo(
    () => (leadAgent ? availAgents.filter((a) => a.id !== leadAgent.id) : availAgents),
    [availAgents, leadAgent],
  );

  const hasOverflow = others.length > MAX_INLINE_OTHERS;
  const visibleOthers = hasOverflow ? others.slice(0, MAX_INLINE_OTHERS - 1) : others;
  const overflowOthers = hasOverflow ? others.slice(MAX_INLINE_OTHERS - 1) : [];

  useEffect(() => {
    if (!moreOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (moreRef.current && !moreRef.current.contains(e.target as Node)) {
        setMoreOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMoreOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [moreOpen]);

  if (availAgents.length === 0 && !leadAgent) return null;

  const handlePick = async (nextId: string) => {
    if (busy) return;
    setMoreOpen(false);
    const resolved = nextId === leadAgentId ? "" : nextId;
    try {
      const result = onSelect(resolved);
      if (result && typeof (result as Promise<void>).then === "function") {
        setBusy(true);
        await result;
      }
    } finally {
      setBusy(false);
    }
  };

  const handleToggleEndless = async () => {
    if (busy || !onToggleEndless) return;
    try {
      const result = onToggleEndless(!endlessMode);
      if (result && typeof (result as Promise<void>).then === "function") {
        setBusy(true);
        await result;
      }
    } finally {
      setBusy(false);
    }
  };

  const isTopbar = placement === "topbar";

  return (
    <div
      className={`lead-roster${isTopbar ? " is-topbar" : " is-hero"}${busy ? " is-busy" : ""}`}
      role="group"
      aria-label="本话题统筹成员"
    >
      {leadAgent ? (
        <div
          className={`lead-pill${endlessMode ? " is-endless" : ""}${endlessMode && endlessRetrying ? " is-retrying" : ""}`}
          title={`${leadAgent.displayName} 为本话题统筹（平时平等讨论，方案由其统一收口）`}
        >
          <span className={`lead-pill-av${endlessMode ? " is-endless-ring" : ""}${endlessMode && endlessRetrying ? " is-retrying" : ""}`}>
            <AgentAvatar agent={leadAgent} size={AVATAR_SIZE.compact} />
          </span>
          <span className="lead-pill-name">{leadAgent.displayName}</span>
          <span className="lead-icon-mark" aria-label="统筹">
            <Compass size={13} />
          </span>
          {onToggleEndless && (
            <button
              type="button"
              className={`lead-endless-btn${endlessMode ? " is-on" : ""}${endlessMode && endlessRetrying ? " is-retrying" : ""}`}
              disabled={busy}
              aria-pressed={endlessMode}
              title={
                endlessMode
                  ? `无穷死磕中${endlessRounds > 0 ? `（第 ${endlessRounds} 轮）` : ""} · 仅人可控，禁 ping / 提问；点击关闭`
                  : "开启无穷模式：统筹汇报后不收工，持续推进直到手动停止"
              }
              aria-label={endlessMode ? "关闭无穷模式" : "开启无穷模式"}
              onClick={() => void handleToggleEndless()}
            >
              <InfinityIcon size={12.5} strokeWidth={endlessMode ? 2.2 : 1.85} />
              {endlessMode ? (
                <span className="lead-endless-label">
                  {endlessRetrying ? "重试" : endlessRounds > 0 ? `第${endlessRounds}轮` : "无穷"}
                </span>
              ) : (
                placement === "hero" && <span className="lead-endless-label">无穷</span>
              )}
            </button>
          )}
          <button
            type="button"
            className="lead-pill-clear"
            disabled={busy}
            title="取消统筹（恢复全员平等）"
            aria-label={`取消 ${leadAgent.displayName} 的统筹`}
            onClick={() => void handlePick("")}
          >
            <X size={11} />
          </button>
        </div>
      ) : (
        <span
          className="lead-roster-hint"
          title="点击右侧头像指定本话题统筹（可选）"
          aria-hidden="true"
        >
          <Compass size={14} />
        </span>
      )}

      {visibleOthers.length > 0 && (
        <div className={isTopbar ? "lead-avatar-stack" : "lead-avatar-row"}>
          {visibleOthers.map((a) => (
            <button
              key={a.id}
              type="button"
              disabled={busy}
              className={`lead-av-btn${leadAgent ? " is-dim" : ""}`}
              title={`设 ${a.displayName} 为本话题统筹`}
              aria-label={`设 ${a.displayName} 为本话题统筹`}
              onClick={() => void handlePick(a.id)}
            >
              <AgentAvatar agent={a} size={AVATAR_SIZE.control} />
            </button>
          ))}

          {overflowOthers.length > 0 && (
            <div className="proj-add-wrap" ref={moreRef}>
              <button
                type="button"
                disabled={busy}
                className={`lead-av-btn lead-av-more${leadAgent ? " is-dim" : ""}`}
                title="更多成员"
                aria-label="更多可选统筹成员"
                aria-expanded={moreOpen}
                onClick={() => setMoreOpen((v) => !v)}
              >
                +{overflowOthers.length}
              </button>
              {moreOpen && (
                <div className={`proj-popover${popUp ? " is-up" : ""}`} style={{ left: "auto", right: 0, width: 224 }}>
                  {overflowOthers.map((a) => (
                    <button
                      key={a.id}
                      type="button"
                      className="proj-pop-item"
                      onClick={() => void handlePick(a.id)}
                    >
                      <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                        <AgentAvatar agent={a} size={AVATAR_SIZE.control} showHarnessCorner />
                        <span style={{ fontWeight: 500, color: "var(--ink-strong)" }}>
                          {a.displayName}
                        </span>
                        <span style={{ fontSize: 11, color: "var(--ink-3)", overflow: "hidden", textOverflow: "ellipsis" }}>
                          {a.model || getHarnessInfo(a.adapter).label}
                        </span>
                      </span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
