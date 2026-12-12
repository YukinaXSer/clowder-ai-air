import { Check, MessageSquareQuote, Plus, RefreshCw, Trash2, X } from "lucide-react";
import { useEffect, useState } from "react";
import { api, type Memory, type SceneSnapshot } from "../lib/api";

interface ScenePanelProps {
  topicId: string;
  scene: SceneSnapshot | null;
  onRefreshScene: () => Promise<void>;
  onClose: () => void;
  onQuoteFile: (refText: string) => void;
}

export function ScenePanel({
  topicId,
  scene,
  onRefreshScene,
  onClose,
  onQuoteFile,
}: ScenePanelProps) {
  const [tab, setTab] = useState<"diff" | "checklist" | "memory">("diff");
  const [newItemText, setNewItemText] = useState("");
  const [memories, setMemories] = useState<Memory[]>([]);
  const [memKey, setMemKey] = useState("");
  const [memContent, setMemContent] = useState("");
  const [memScope, setMemScope] = useState<"topic" | "global">("topic");

  const loadMemories = async () => {
    setMemories(await api.listMemories(["global", `topic:${topicId}`]));
  };

  useEffect(() => {
    if (tab === "memory") {
      void loadMemories();
    }
  }, [tab, topicId]);

  const diffs = scene?.diffs ?? [];
  const checklist = scene?.checklist ?? [];
  const doneCount = checklist.filter((c) => c.done).length;

  const addChecklist = async () => {
    const t = newItemText.trim();
    if (!t) return;
    await api.createChecklist(topicId, t);
    setNewItemText("");
    await onRefreshScene();
  };

  const addMemory = async () => {
    if (!memKey.trim() || !memContent.trim()) return;
    await api.putMemory({
      scope: memScope === "global" ? "global" : `topic:${topicId}`,
      key: memKey.trim(),
      content: memContent.trim(),
    });
    setMemKey("");
    setMemContent("");
    await loadMemories();
  };

  return (
    <aside className="scene-col">
      <div className="scene-head">
        <div className="scene-tabs">
          <button
            type="button"
            className={`scene-tab${tab === "diff" ? " is-active" : ""}`}
            onClick={() => setTab("diff")}
          >
            改动 ({diffs.length})
          </button>
          <button
            type="button"
            className={`scene-tab${tab === "checklist" ? " is-active" : ""}`}
            onClick={() => setTab("checklist")}
          >
            清单 ({doneCount}/{checklist.length})
          </button>
          <button
            type="button"
            className={`scene-tab${tab === "memory" ? " is-active" : ""}`}
            onClick={() => setTab("memory")}
          >
            记忆
          </button>
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 2 }}>
          <button
            type="button"
            className="icon-btn"
            title="刷新现场"
            onClick={() => void onRefreshScene()}
          >
            <RefreshCw size={14} />
          </button>
          <button type="button" className="icon-btn" title="收起现场" onClick={onClose}>
            <X size={15} />
          </button>
        </div>
      </div>

      <div className="scene-body">
        {tab === "diff" &&
          (diffs.length === 0 ? (
            <div style={{ fontSize: 13, color: "var(--ink-3)", padding: "8px 4px" }}>
              关联项目工作区暂无未提交的 Git 改动。Agent 改完代码后会自动刷新显示在这里。
            </div>
          ) : (
            diffs.map((d, idx) => (
              <details className="diff-card" key={`${d.project}/${d.path}`} open={idx < 3}>
                <summary className="diff-head" style={{ cursor: "pointer", listStyle: "none" }}>
                  <div style={{ minWidth: 0 }}>
                    <div
                      style={{
                        fontSize: 11,
                        color: "var(--ink-3)",
                        fontFamily: "var(--font-code)",
                      }}
                    >
                      {d.project}
                    </div>
                    <div className="diff-path" title={d.path}>
                      {d.path}
                    </div>
                  </div>
                  <div
                    style={{ display: "flex", alignItems: "center", gap: 6, flexShrink: 0 }}
                    onClick={(e) => e.stopPropagation()}
                  >
                    <span style={{ fontFamily: "var(--font-code)", fontSize: 11.5 }}>
                      <span style={{ color: "var(--green)" }}>+{d.added}</span>{" "}
                      <span style={{ color: "var(--danger)" }}>-{d.removed}</span>
                    </span>
                    <button
                      type="button"
                      className="icon-btn"
                      style={{ width: 24, height: 24 }}
                      title="引用文件路径到输入框"
                      onClick={() => onQuoteFile(`\`${d.project}/${d.path}\``)}
                    >
                      <MessageSquareQuote size={13} />
                    </button>
                  </div>
                </summary>
                {d.snippet && <pre className="diff-code">{d.snippet}</pre>}
              </details>
            ))
          ))}

        {tab === "checklist" && (
          <>
            <div className="scene-input-row">
              <input
                value={newItemText}
                onChange={(e) => setNewItemText(e.target.value)}
                placeholder="新增共享待办或验收项..."
                onKeyDown={(e) => {
                  if (e.key === "Enter") void addChecklist();
                }}
              />
              <button
                type="button"
                className="btn primary"
                disabled={!newItemText.trim()}
                onClick={() => void addChecklist()}
              >
                <Plus size={14} />
              </button>
            </div>

            {checklist.length === 0 ? (
              <div style={{ fontSize: 13, color: "var(--ink-3)", padding: "6px 4px" }}>
                还没有清单项，在上方敲回车即可添加。
              </div>
            ) : (
              checklist.map((item) => (
                <div className="check-row" key={item.id}>
                  <button
                    type="button"
                    className={`check-box${item.done ? " is-checked" : ""}`}
                    onClick={async () => {
                      await api.updateChecklist(topicId, item.id, { done: !item.done });
                      await onRefreshScene();
                    }}
                  >
                    {item.done && <Check size={11} strokeWidth={2.5} />}
                  </button>
                  <span
                    style={{
                      flex: 1,
                      fontSize: 13.5,
                      color: item.done ? "var(--ink-3)" : "var(--ink-strong)",
                      textDecoration: item.done ? "line-through" : "none",
                      cursor: "pointer",
                    }}
                    onClick={async () => {
                      await api.updateChecklist(topicId, item.id, { done: !item.done });
                      await onRefreshScene();
                    }}
                  >
                    {item.text}
                  </span>
                  <button
                    type="button"
                    className="icon-btn"
                    style={{ width: 22, height: 22 }}
                    title="删除"
                    onClick={async () => {
                      await api.deleteChecklist(topicId, item.id);
                      await onRefreshScene();
                    }}
                  >
                    <Trash2 size={12} />
                  </button>
                </div>
              ))
            )}
          </>
        )}

        {tab === "memory" && (
          <>
            <div className="item-card">
              <div style={{ display: "flex", gap: 6 }}>
                <select
                  value={memScope}
                  onChange={(e) => setMemScope(e.target.value as "topic" | "global")}
                  style={{
                    height: 30,
                    padding: "0 8px",
                    borderRadius: 6,
                    border: "none",
                    background: "var(--paper)",
                    fontSize: 12.5,
                  }}
                >
                  <option value="topic">本话题</option>
                  <option value="global">全局</option>
                </select>
                <input
                  value={memKey}
                  onChange={(e) => setMemKey(e.target.value)}
                  placeholder="键名，如 style"
                  style={{
                    flex: 1,
                    height: 30,
                    padding: "0 8px",
                    borderRadius: 6,
                    border: "none",
                    background: "var(--paper)",
                    fontSize: 12.5,
                  }}
                />
              </div>
              <textarea
                rows={2}
                value={memContent}
                onChange={(e) => setMemContent(e.target.value)}
                placeholder="写下持续注入给 Agent 的共识或红线..."
                style={{
                  width: "100%",
                  padding: "6px 8px",
                  borderRadius: 6,
                  border: "none",
                  background: "var(--paper)",
                  fontSize: 12.5,
                  resize: "vertical",
                }}
              />
              <div style={{ display: "flex", justifyContent: "flex-end" }}>
                <button
                  type="button"
                  className="btn primary"
                  disabled={!memKey.trim() || !memContent.trim()}
                  onClick={() => void addMemory()}
                >
                  保存记忆
                </button>
              </div>
            </div>

            {memories.length === 0 ? (
              <div style={{ fontSize: 13, color: "var(--ink-3)", padding: "4px" }}>
                暂无记忆条目
              </div>
            ) : (
              memories.map((m) => (
                <div className="item-card" key={`${m.scope}:${m.key}`}>
                  <div className="item-card-head">
                    <div>
                      <strong style={{ fontSize: 13, color: "var(--ink-strong)" }}>{m.key}</strong>
                      <span className="msg-meta" style={{ marginLeft: 6 }}>
                        {m.scope === "global" ? "全局" : "本话题"}
                      </span>
                    </div>
                    <button
                      type="button"
                      className="icon-btn"
                      style={{ width: 22, height: 22 }}
                      onClick={async () => {
                        await api.deleteMemory(m.scope, m.key);
                        await loadMemories();
                      }}
                    >
                      <Trash2 size={12} />
                    </button>
                  </div>
                  <div style={{ fontSize: 12.5, color: "var(--ink)", whiteSpace: "pre-wrap" }}>
                    {m.content}
                  </div>
                </div>
              ))
            )}
          </>
        )}
      </div>
    </aside>
  );
}
