import { Folder, Moon, Pin, Plus, Sun, Trash2, Users } from "lucide-react";
import { useMemo, useState } from "react";
import type { Thread } from "../lib/api";

interface SidebarProps {
  threads: Thread[];
  activeThreadId: string | null;
  theme: "light" | "dark";
  onSelectThread: (id: string) => void;
  onNewThread: () => void;
  onTogglePin: (t: Thread) => void;
  onDeleteThread: (id: string) => void;
  onOpenAgents: () => void;
  onToggleTheme: () => void;
}

function shortPath(p: string): string {
  if (!p) return "默认工作区";
  const parts = p.split("/").filter(Boolean);
  return parts.length > 0 ? parts[parts.length - 1] : p;
}

export function Sidebar({
  threads,
  activeThreadId,
  theme,
  onSelectThread,
  onNewThread,
  onTogglePin,
  onDeleteThread,
  onOpenAgents,
  onToggleTheme,
}: SidebarProps) {
  const [query, setQuery] = useState("");

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const filtered = q
      ? threads.filter(
          (t) => t.title.toLowerCase().includes(q) || t.projectPath.toLowerCase().includes(q),
        )
      : threads;

    const map = new Map<string, Thread[]>();
    for (const t of filtered) {
      const key = t.projectPath || "";
      const list = map.get(key) ?? [];
      list.push(t);
      map.set(key, list);
    }
    return Array.from(map.entries());
  }, [threads, query]);

  return (
    <aside className="sidebar">
      <div className="sidebar-header">
        <div className="brand">
          <span className="brand-dot" />
          <span>Clowder</span>
        </div>
        <button className="icon-btn" title="新建对话" onClick={onNewThread}>
          <Plus size={16} />
        </button>
      </div>

      <div className="sidebar-search">
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="搜索对话或目录..."
        />
      </div>

      <div className="sidebar-list">
        {groups.length === 0 && (
          <div style={{ padding: "14px 10px", fontSize: 12.5, color: "var(--ink-3)" }}>
            还没有对话，点右上角 + 开始
          </div>
        )}
        {groups.map(([projectPath, list]) => (
          <div className="workspace-group" key={projectPath || "__default__"}>
            <div className="workspace-label" title={projectPath}>
              <Folder size={12} />
              <span>{shortPath(projectPath)}</span>
            </div>
            {list.map((t) => (
              <div
                key={t.id}
                className={`thread-row${t.id === activeThreadId ? " active" : ""}`}
                onClick={() => onSelectThread(t.id)}
              >
                <span className="thread-row-title">
                  {t.pinned ? "· " : ""}
                  {t.title}
                </span>
                <div className="thread-row-actions" onClick={(e) => e.stopPropagation()}>
                  <button
                    className="icon-btn"
                    style={{ width: 22, height: 22 }}
                    title={t.pinned ? "取消置顶" : "置顶"}
                    onClick={() => onTogglePin(t)}
                  >
                    <Pin size={12} />
                  </button>
                  <button
                    className="icon-btn"
                    style={{ width: 22, height: 22 }}
                    title="删除对话"
                    onClick={() => onDeleteThread(t.id)}
                  >
                    <Trash2 size={12} />
                  </button>
                </div>
              </div>
            ))}
          </div>
        ))}
      </div>

      <div className="sidebar-footer">
        <button className="nav-item" onClick={onOpenAgents}>
          <Users size={15} />
          <span>团队成员</span>
        </button>
        <button className="nav-item" onClick={onToggleTheme}>
          {theme === "dark" ? <Sun size={15} /> : <Moon size={15} />}
          <span>{theme === "dark" ? "浅色纸面" : "暗色纸面"}</span>
        </button>
      </div>
    </aside>
  );
}
