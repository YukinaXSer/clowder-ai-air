import { Folder, Inbox, Moon, Pin, Plus, SlidersHorizontal, Sun, Trash2, Users } from "lucide-react";
import { useMemo, useState } from "react";
import { STATUS_META, type Agent, type Topic } from "../lib/api";

interface SidebarProps {
  topics: Topic[];
  agents: Agent[];
  activeTopicId: string | null;
  onlyInbox: boolean;
  theme: "light" | "dark";
  onToggleInbox: () => void;
  onSelectTopic: (id: string) => void;
  onNewTopic: () => void;
  onTogglePin: (t: Topic) => void;
  onDeleteTopic: (id: string) => void;
  onOpenAgents: () => void;
  onOpenSettings: () => void;
  onToggleTheme: () => void;
}

export function Sidebar({
  topics,
  agents,
  activeTopicId,
  onlyInbox,
  theme,
  onToggleInbox,
  onSelectTopic,
  onNewTopic,
  onTogglePin,
  onDeleteTopic,
  onOpenAgents,
  onOpenSettings,
  onToggleTheme,
}: SidebarProps) {
  const [query, setQuery] = useState("");

  const inboxCount = useMemo(
    () => topics.filter((t) => t.status === "needs_reply" || t.status === "error").length,
    [topics],
  );

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    let list = topics;
    if (onlyInbox) {
      list = list.filter((t) => t.status === "needs_reply" || t.status === "error");
    }
    if (q) {
      list = list.filter(
        (t) =>
          t.title.toLowerCase().includes(q) ||
          t.statusNote.toLowerCase().includes(q) ||
          t.projects.some((p) => p.name.toLowerCase().includes(q)),
      );
    }

    const multi: Topic[] = [];
    const byProject = new Map<string, Topic[]>();
    const unattached: Topic[] = [];

    for (const t of list) {
      if (t.projects.length > 1) {
        multi.push(t);
      } else if (t.projects.length === 1) {
        const key = t.projects[0].name;
        const arr = byProject.get(key) ?? [];
        arr.push(t);
        byProject.set(key, arr);
      } else {
        unattached.push(t);
      }
    }

    const out: { label: string; items: Topic[] }[] = [];
    if (multi.length > 0) out.push({ label: "跨项目协作", items: multi });
    for (const [name, items] of byProject.entries()) {
      out.push({ label: name, items });
    }
    if (unattached.length > 0) out.push({ label: "未挂项目", items: unattached });
    return out;
  }, [topics, onlyInbox, query]);

  return (
    <aside className="sidebar">
      <div className="sidebar-top">
        <div className="brand">
          <span className="dot" style={{ background: "var(--blue)", width: 8, height: 8 }} />
          <span>Clowder</span>
        </div>
        <button type="button" className="icon-btn" title="新建话题" onClick={onNewTopic}>
          <Plus size={16} />
        </button>
      </div>

      <button
        type="button"
        className={`inbox-btn${onlyInbox ? " is-active" : ""}`}
        onClick={onToggleInbox}
      >
        <span style={{ display: "flex", alignItems: "center", gap: 8 }}>
          <Inbox size={15} />
          <span>待我回复</span>
        </span>
        {inboxCount > 0 && <span className="inbox-badge">{inboxCount}</span>}
      </button>

      <div className="sidebar-search">
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索话题或项目..."
        />
      </div>

      <div className="topic-list">
        {groups.length === 0 && (
          <div style={{ padding: "14px 10px", fontSize: 12.5, color: "var(--ink-3)" }}>
            {onlyInbox ? "当前没有待你回复的话题" : "还没有话题，点右上角 + 开始"}
          </div>
        )}

        {groups.map((g) => (
          <div key={g.label} style={{ display: "flex", flexDirection: "column", gap: 2 }}>
            <div className="group-label">
              <Folder size={12} />
              <span>{g.label}</span>
            </div>
            {g.items.map((t) => {
              const st = STATUS_META[t.status] ?? STATUS_META.needs_reply;
              return (
                <div
                  key={t.id}
                  className={`topic-row${t.id === activeTopicId ? " is-selected" : ""}`}
                  onClick={() => onSelectTopic(t.id)}
                >
                  <div className="topic-row-top">
                    <span className="dot" style={{ background: st.color }} />
                    <span className="topic-row-title">
                      {t.pinned ? "· " : ""}
                      {t.title}
                    </span>
                    <div className="topic-row-actions" onClick={(e) => e.stopPropagation()}>
                      <button
                        type="button"
                        className="icon-btn"
                        style={{ width: 22, height: 22 }}
                        title={t.pinned ? "取消置顶" : "置顶"}
                        onClick={() => onTogglePin(t)}
                      >
                        <Pin size={12} />
                      </button>
                      <button
                        type="button"
                        className="icon-btn"
                        style={{ width: 22, height: 22 }}
                        title="删除话题"
                        onClick={() => onDeleteTopic(t.id)}
                      >
                        <Trash2 size={12} />
                      </button>
                    </div>
                  </div>
                  <div
                    className={`topic-row-sub${t.status === "needs_reply" ? " is-urgent" : ""}${t.status === "error" ? " is-error" : ""}`}
                  >
                    {t.statusNote || st.label}
                  </div>
                </div>
              );
            })}
          </div>
        ))}
      </div>

      <div className="sidebar-footer">
        <div className="roster-row">
          {agents
            .filter((a) => a.available)
            .map((a) => (
              <button
                key={a.id}
                type="button"
                className="member-pill"
                onClick={onOpenAgents}
                title={`${a.displayName} (${a.adapter})`}
              >
                <span className="dot" style={{ background: a.color, width: 6, height: 6 }} />
                <span>{a.displayName}</span>
              </button>
            ))}
        </div>

        <div className="footer-actions">
          <button type="button" className="footer-btn" onClick={onOpenAgents}>
            <Users size={14} />
            <span>成员</span>
          </button>
          <button type="button" className="footer-btn" onClick={onOpenSettings}>
            <SlidersHorizontal size={14} />
            <span>决策</span>
          </button>
          <button
            type="button"
            className="footer-btn"
            style={{ flex: "0 0 32px", padding: 0 }}
            title={theme === "dark" ? "切到浅色纸面" : "切到暗色纸面"}
            onClick={onToggleTheme}
          >
            {theme === "dark" ? <Sun size={14} /> : <Moon size={14} />}
          </button>
        </div>
      </div>
    </aside>
  );
}
