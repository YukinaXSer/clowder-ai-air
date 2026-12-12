import { Trash2, X } from "lucide-react";
import { useEffect, useState } from "react";
import { api, type Memory } from "../lib/api";

interface MemoryDrawerProps {
  threadId: string | null;
  onClose: () => void;
}

export function MemoryDrawer({ threadId, onClose }: MemoryDrawerProps) {
  const [memories, setMemories] = useState<Memory[]>([]);
  const [scope, setScope] = useState(threadId ? `thread:${threadId}` : "global");
  const [keyName, setKeyName] = useState("");
  const [content, setContent] = useState("");

  const load = async () => {
    const scopes = threadId ? ["global", `thread:${threadId}`] : ["global"];
    setMemories(await api.listMemories(scopes));
  };

  useEffect(() => {
    void load();
  }, [threadId]);

  const save = async () => {
    if (!keyName.trim() || !content.trim()) return;
    await api.putMemory({ scope, key: keyName.trim(), content: content.trim() });
    setKeyName("");
    setContent("");
    await load();
  };

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer" onClick={(e) => e.stopPropagation()}>
        <div className="drawer-head">
          <span>团队与本帖记忆</span>
          <button className="icon-btn" onClick={onClose}>
            <X size={16} />
          </button>
        </div>

        <div className="drawer-body">
          <div className="item-card">
            <div className="field">
              <label>作用域</label>
              <select value={scope} onChange={(e) => setScope(e.target.value)}>
                {threadId && <option value={`thread:${threadId}`}>本帖记忆 (thread)</option>}
                <option value="global">全局记忆 (global)</option>
              </select>
            </div>
            <div className="field">
              <label>键名</label>
              <input
                value={keyName}
                onChange={(e) => setKeyName(e.target.value)}
                placeholder="如 coding_style / architecture_decision"
              />
            </div>
            <div className="field">
              <label>内容</label>
              <textarea
                rows={3}
                value={content}
                onChange={(e) => setContent(e.target.value)}
                placeholder="写下需要持续注入给 Agent 的共识或约束"
              />
            </div>
            <div style={{ display: "flex", justifyContent: "flex-end" }}>
              <button className="pill-btn primary" onClick={() => void save()}>
                写入记忆
              </button>
            </div>
          </div>

          {memories.length === 0 ? (
            <div style={{ fontSize: 13, color: "var(--ink-3)", padding: 8 }}>暂无记忆条目</div>
          ) : (
            memories.map((m) => (
              <div className="item-card" key={`${m.scope}:${m.key}`}>
                <div className="item-card-head">
                  <div>
                    <strong style={{ color: "var(--ink-strong)" }}>{m.key}</strong>
                    <span className="agent-meta" style={{ marginLeft: 8 }}>
                      {m.scope === "global" ? "全局" : "本帖"}
                    </span>
                  </div>
                  <button
                    className="icon-btn"
                    title="删除"
                    onClick={async () => {
                      await api.deleteMemory(m.scope, m.key);
                      await load();
                    }}
                  >
                    <Trash2 size={14} />
                  </button>
                </div>
                <div style={{ fontSize: 13, color: "var(--ink)", whiteSpace: "pre-wrap" }}>
                  {m.content}
                </div>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
