import {
  ChevronDown,
  ChevronRight,
  FileText,
  Folder,
  FolderPlus,
  MessageSquareQuote,
  RefreshCw,
  X,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  api,
  type Project,
  type Topic,
  type TreeEntry,
} from "../lib/api";
import { FolderPickerPopover, shortenHomePath } from "./FolderPickerPopover";

interface ScenePanelProps {
  topic: Topic;
  projects: Project[];
  refPickerOpen: boolean;
  onRefPickerOpenChange: (open: boolean) => void;
  onAttachRefProject: (projectId: string) => Promise<void>;
  onAttachRefPath: (dirPath: string) => Promise<void>;
  onRemoveProject: (projectId: string) => Promise<void>;
  onClose: () => void;
  onQuoteFile: (refText: string) => void;
}

export function ScenePanel({
  topic,
  projects,
  refPickerOpen,
  onRefPickerOpenChange,
  onAttachRefProject,
  onAttachRefPath,
  onRemoveProject,
  onClose,
  onQuoteFile,
}: ScenePanelProps) {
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

  // Auto-load root entries for attached repos.
  useEffect(() => {
    for (const p of topic.projects) {
      if (expandedRepos[p.path] !== false && !treeCache[p.path] && !loadingPaths[p.path] && !treeErrors[p.path]) {
        void loadDirEntries(p.path);
      }
    }
  }, [topic.projects, expandedRepos, treeCache, loadingPaths, treeErrors, loadDirEntries]);

  const handleRefreshFiles = () => {
    setTreeCache({});
    setTreeErrors({});
    for (const p of topic.projects) {
      if (expandedRepos[p.path] !== false) {
        void loadDirEntries(p.path, true);
      }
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

  const attachedPaths = topic.projects.map((p) => p.path);

  return (
    <aside className="scene-col">
      <div className="scene-head">
        <div className="scene-title">
          <span>文件</span>
          <span className="scene-title-count">({topic.projects.length})</span>
        </div>

        <div style={{ display: "flex", alignItems: "center", gap: 2 }}>
          <button
            type="button"
            className="icon-btn"
            title="刷新文件树"
            onClick={handleRefreshFiles}
          >
            <RefreshCw size={13} />
          </button>
          <button type="button" className="icon-btn" title="收起文件面板" onClick={onClose}>
            <X size={15} />
          </button>
        </div>
      </div>

      <div className="scene-body">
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
      </div>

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
    </aside>
  );
}
