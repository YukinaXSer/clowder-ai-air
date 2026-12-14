import {
  Check,
  ChevronDown,
  ChevronRight,
  FileText,
  Folder,
  FolderPlus,
  MessageSquareQuote,
  Plus,
  RefreshCw,
  Trash2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  api,
  type Memory,
  type Project,
  type SceneSnapshot,
  type Topic,
  type TreeEntry,
} from "../lib/api";
import { FolderPickerPopover, shortenHomePath } from "./FolderPickerPopover";

export type SceneTab = "files" | "diff" | "checklist" | "memory";

interface ScenePanelProps {
  topic: Topic;
  projects: Project[];
  scene: SceneSnapshot | null;
  activeTab: SceneTab;
  onTabChange: (tab: SceneTab) => void;
  refPickerOpen: boolean;
  onRefPickerOpenChange: (open: boolean) => void;
  onAttachRefProject: (projectId: string) => Promise<void>;
  onAttachRefPath: (dirPath: string) => Promise<void>;
  onRemoveProject: (projectId: string) => Promise<void>;
  onRefreshScene: () => Promise<void>;
  onClose: () => void;
  onQuoteFile: (refText: string) => void;
}

export function ScenePanel({
  topic,
  projects,
  scene,
  activeTab,
  onTabChange,
  refPickerOpen,
  onRefPickerOpenChange,
  onAttachRefProject,
  onAttachRefPath,
  onRemoveProject,
  onRefreshScene,
  onClose,
  onQuoteFile,
}: ScenePanelProps) {
  const [newItemText, setNewItemText] = useState("");
  const [memories, setMemories] = useState<Memory[]>([]);
  const [memKey, setMemKey] = useState("");
  const [memContent, setMemContent] = useState("");
  const [memScope, setMemScope] = useState<"topic" | "global">("topic");

  // Lazy-loaded local file tree state for the "文件" tab
  const [expandedRepos, setExpandedRepos] = useState<Record<string, boolean>>({});
  const [expandedDirs, setExpandedDirs] = useState<Record<string, boolean>>({});
  const [treeCache, setTreeCache] = useState<Record<string, TreeEntry[]>>({});
  const [loadingPaths, setLoadingPaths] = useState<Record<string, boolean>>({});
  const [treeErrors, setTreeErrors] = useState<Record<string, string>>({});

  const loadDirEntries = useCallback(async (dirPath: string, force = false) => {
    if (!force && treeCache[dirPath]) return;
    setLoadingPaths((prev) => ({ ...prev, [dirPath]: true }));
    setTreeErrors((prev) => {
      if (!prev[dirPath]) return prev;
      const next = { ...prev };
      delete next[dirPath];
      return next;
    });
    try {
      const res = await api.listTree(dirPath);
      setTreeCache((prev) => ({ ...prev, [dirPath]: res.entries }));
    } catch (e) {
      setTreeErrors((prev) => ({
        ...prev,
        [dirPath]: e instanceof Error ? e.message : String(e),
      }));
    } finally {
      setLoadingPaths((prev) => ({ ...prev, [dirPath]: false }));
    }
  }, [treeCache]);

  // Auto-load root entries for attached repos when viewing "文件" tab.
  useEffect(() => {
    if (activeTab !== "files") return;
    for (const p of topic.projects) {
      if (expandedRepos[p.path] !== false && !treeCache[p.path] && !loadingPaths[p.path] && !treeErrors[p.path]) {
        void loadDirEntries(p.path);
      }
    }
  }, [activeTab, topic.projects, expandedRepos, treeCache, loadingPaths, treeErrors, loadDirEntries]);

  const loadMemories = useCallback(async () => {
    setMemories(await api.listMemories(["global", `topic:${topic.id}`]));
  }, [topic.id]);

  useEffect(() => {
    if (activeTab === "memory") {
      void loadMemories();
    }
  }, [activeTab, loadMemories]);

  const handleRefreshAll = async () => {
    await onRefreshScene();
    if (activeTab === "files") {
      setTreeCache({});
      setTreeErrors({});
      for (const p of topic.projects) {
        if (expandedRepos[p.path] !== false) {
          void loadDirEntries(p.path, true);
        }
      }
    } else if (activeTab === "memory") {
      await loadMemories();
    }
  };

  const toggleDir = (dirPath: string) => {
    const nextOpen = !expandedDirs[dirPath];
    setExpandedDirs((prev) => ({ ...prev, [dirPath]: nextOpen }));
    if (nextOpen && !treeCache[dirPath] && !loadingPaths[dirPath]) {
      void loadDirEntries(dirPath);
    }
  };

  const renderTreeNodes = (repo: Project, dirPath: string, depth: number): React.ReactNode => {
    if (loadingPaths[dirPath] && !treeCache[dirPath]) {
      return (
        <div className="tree-meta" style={{ paddingLeft: 18 + depth * 14 }}>
          读取中…
        </div>
      );
    }
    if (treeErrors[dirPath]) {
      return (
        <div className="tree-meta" style={{ paddingLeft: 18 + depth * 14, color: "var(--danger)" }}>
          无法读取目录
        </div>
      );
    }
    const entries = treeCache[dirPath] ?? [];
    if (entries.length === 0) {
      return (
        <div className="tree-meta" style={{ paddingLeft: 18 + depth * 14 }}>
          空目录
        </div>
      );
    }

    const prefix = repo.path.endsWith("/") ? repo.path : `${repo.path}/`;
    return entries.map((entry) => {
      const rel = entry.path.startsWith(prefix) ? entry.path.slice(prefix.length) : entry.name;
      if (entry.isDir) {
        const isOpen = Boolean(expandedDirs[entry.path]);
        return (
          <div key={entry.path}>
            <div
              className="tree-row"
              style={{ paddingLeft: 16 + depth * 14 }}
              onClick={() => toggleDir(entry.path)}
              title={entry.path}
            >
              {isOpen ? (
                <ChevronDown size={12} className="tree-ico" />
              ) : (
                <ChevronRight size={12} className="tree-ico" />
              )}
              <Folder size={13} className="tree-ico" />
              <span className="tree-row-name">{entry.name}</span>
              <button
                type="button"
                className="tree-quote-btn"
                title="引用目录路径到输入框"
                onClick={(e) => {
                  e.stopPropagation();
                  onQuoteFile(`\`${repo.name}/${rel}/\``);
                }}
              >
                <MessageSquareQuote size={12} />
              </button>
            </div>
            {isOpen && renderTreeNodes(repo, entry.path, depth + 1)}
          </div>
        );
      }
      return (
        <div
          key={entry.path}
          className="tree-row"
          style={{ paddingLeft: 32 + depth * 14 }}
          title={entry.path}
          onClick={() => onQuoteFile(`\`${repo.name}/${rel}\``)}
        >
          <FileText size={12} className="tree-ico" />
          <span className="tree-row-name">{entry.name}</span>
          <button
            type="button"
            className="tree-quote-btn"
            title="引用文件路径到输入框"
            onClick={(e) => {
              e.stopPropagation();
              onQuoteFile(`\`${repo.name}/${rel}\``);
            }}
          >
            <MessageSquareQuote size={12} />
          </button>
        </div>
      );
    });
  };

  const diffs = scene?.diffs ?? [];
  const checklist = scene?.checklist ?? [];
  const doneCount = checklist.filter((c) => c.done).length;
  const attachedPaths = topic.projects.map((p) => p.path);

  const addChecklist = async () => {
    const t = newItemText.trim();
    if (!t) return;
    await api.createChecklist(topic.id, t);
    setNewItemText("");
    await onRefreshScene();
  };

  const addMemory = async () => {
    if (!memKey.trim() || !memContent.trim()) return;
    await api.putMemory({
      scope: memScope === "global" ? "global" : `topic:${topic.id}`,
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
            className={`scene-tab${activeTab === "files" ? " is-active" : ""}`}
            onClick={() => onTabChange("files")}
          >
            文件 ({topic.projects.length})
          </button>
          <button
            type="button"
            className={`scene-tab${activeTab === "diff" ? " is-active" : ""}`}
            onClick={() => onTabChange("diff")}
          >
            改动 ({diffs.length})
          </button>
          <button
            type="button"
            className={`scene-tab${activeTab === "checklist" ? " is-active" : ""}`}
            onClick={() => onTabChange("checklist")}
          >
            清单 ({doneCount}/{checklist.length})
          </button>
          <button
            type="button"
            className={`scene-tab${activeTab === "memory" ? " is-active" : ""}`}
            onClick={() => onTabChange("memory")}
          >
            记忆
          </button>
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 2 }}>
          <button
            type="button"
            className="icon-btn"
            title="刷新现场"
            onClick={() => void handleRefreshAll()}
          >
            <RefreshCw size={13} />
          </button>
          <button type="button" className="icon-btn" title="收起现场" onClick={onClose}>
            <X size={15} />
          </button>
        </div>
      </div>

      <div className="scene-body">
        {activeTab === "files" && (
          <>
            {topic.projects.length === 0 ? (
              <div style={{ fontSize: 13, color: "var(--ink-3)", padding: "8px 4px" }}>
                当前为纯讨论话题，尚未关联本地文件夹。点下方按钮可随时附挂工作目录。
              </div>
            ) : (
              topic.projects.map((repo, idx) => {
                const isPrimary = idx === 0;
                const isOpen = expandedRepos[repo.path] !== false;
                return (
                  <div key={repo.id} className="repo-block">
                    {idx > 0 && <div className="scene-divider" />}
                    <div
                      className="repo-head"
                      onClick={() => {
                        const next = !isOpen;
                        setExpandedRepos((prev) => ({ ...prev, [repo.path]: next }));
                        if (next && !treeCache[repo.path] && !loadingPaths[repo.path]) {
                          void loadDirEntries(repo.path);
                        }
                      }}
                    >
                      {isOpen ? (
                        <ChevronDown size={13} className="tree-ico" />
                      ) : (
                        <ChevronRight size={13} className="tree-ico" />
                      )}
                      <Folder
                        size={14}
                        style={{ color: isPrimary ? "var(--blue)" : "var(--ink-2)", flexShrink: 0 }}
                      />
                      <span className="repo-name" title={repo.path}>
                        {repo.name}
                      </span>
                      <span className={`repo-role-badge${isPrimary ? " is-primary" : " is-ref"}`}>
                        {isPrimary ? "主 · cwd" : "参考"}
                      </span>
                      <span style={{ flex: 1 }} />
                      {!isPrimary && (
                        <button
                          type="button"
                          className="repo-remove-btn"
                          title="卸载此参考目录"
                          onClick={(e) => {
                            e.stopPropagation();
                            void onRemoveProject(repo.id);
                          }}
                        >
                          <X size={12} />
                        </button>
                      )}
                    </div>
                    <div className="repo-path-sub" title={repo.path}>
                      {shortenHomePath(repo.path)}
                    </div>
                    {isOpen && renderTreeNodes(repo, repo.path, 0)}
                  </div>
                );
              })
            )}
          </>
        )}

        {activeTab === "diff" &&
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

        {activeTab === "checklist" && (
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
                      await api.updateChecklist(topic.id, item.id, { done: !item.done });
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
                      await api.updateChecklist(topic.id, item.id, { done: !item.done });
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
                      await api.deleteChecklist(topic.id, item.id);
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

        {activeTab === "memory" && (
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

      {activeTab === "files" && (
        <div className="scene-ref-dock">
          {refPickerOpen && (
            <FolderPickerPopover
              projects={projects}
              selectedPaths={attachedPaths}
              disabledPaths={attachedPaths}
              alignUp
              onSelectProject={async (p) => {
                await onAttachRefProject(p.id);
              }}
              onSelectPath={async (dirPath) => {
                await onAttachRefPath(dirPath);
              }}
              onClose={() => onRefPickerOpenChange(false)}
            />
          )}
          <button
            type="button"
            className="attach-ref-btn"
            onClick={() => onRefPickerOpenChange(!refPickerOpen)}
          >
            <FolderPlus size={14} />
            <span>{topic.projects.length === 0 ? "挂载工作目录" : "附挂参考目录"}</span>
          </button>
        </div>
      )}
    </aside>
  );
}
