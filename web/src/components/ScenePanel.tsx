import {
  ChevronDown,
  ChevronRight,
  FileText,
  Folder,
  FolderPlus,
  MessageSquareQuote,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type Project,
  type Topic,
  type TreeEntry,
  type TreeListing,
} from "../lib/api";
import { FolderPickerPopover, shortenHomePath } from "./FolderPickerPopover";

interface ScenePanelProps {
  topic: Topic;
  projects: Project[];
  watchClientId: string;
  fsReconnectTick: number;
  subscribeFSTree: (listener: (listing: TreeListing) => void) => () => void;
  refPickerOpen: boolean;
  onRefPickerOpenChange: (open: boolean) => void;
  onAttachRefProject: (projectId: string) => Promise<void>;
  onAttachRefPath: (dirPath: string) => Promise<void>;
  onRemoveProject: (projectId: string) => Promise<void>;
  onSetPrimaryProject: (projectId: string) => Promise<void>;
  onClose: () => void;
  onQuoteFile: (refText: string) => void;
}

export function ScenePanel({
  topic,
  projects,
  watchClientId,
  fsReconnectTick,
  subscribeFSTree,
  refPickerOpen,
  onRefPickerOpenChange,
  onAttachRefProject,
  onAttachRefPath,
  onRemoveProject,
  onSetPrimaryProject,
  onClose,
  onQuoteFile,
}: ScenePanelProps) {
  const [expandedRepos, setExpandedRepos] = useState<Record<string, boolean>>({});
  const [expandedDirs, setExpandedDirs] = useState<Record<string, boolean>>({});
  const [treeCache, setTreeCache] = useState<Record<string, TreeEntry[]>>({});
  const [loadingPaths, setLoadingPaths] = useState<Record<string, boolean>>({});
  const [treeErrors, setTreeErrors] = useState<Record<string, string>>({});

  const treeCacheRef = useRef(treeCache);
  treeCacheRef.current = treeCache;

  const applyTreeListings = useCallback((listings: TreeListing[]) => {
    if (listings.length === 0) return;
    setTreeCache((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const listing of listings) {
        if (!listing.error) {
          next[listing.path] = listing.entries;
          changed = true;
        }
      }
      return changed ? next : prev;
    });
    setTreeErrors((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const listing of listings) {
        if (listing.error) {
          if (next[listing.path] !== listing.error) {
            next[listing.path] = listing.error;
            changed = true;
          }
        } else if (next[listing.path]) {
          delete next[listing.path];
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, []);

  // Subscribe to real-time directory diffs pushed over the topic SSE stream.
  useEffect(() => {
    return subscribeFSTree((listing) => {
      applyTreeListings([listing]);
    });
  }, [subscribeFSTree, applyTreeListings]);

  // Compute the deterministic list of currently visible directories to watch.
  const watchedDirs = useMemo(() => {
    const out: string[] = [];
    const seen = new Set<string>();
    const walk = (dirPath: string) => {
      if (!dirPath || seen.has(dirPath)) return;
      seen.add(dirPath);
      out.push(dirPath);
      const entries = treeCache[dirPath];
      if (!entries) return;
      for (const entry of entries) {
        if (entry.isDir && expandedDirs[entry.path]) {
          walk(entry.path);
        }
      }
    };
    for (const p of topic.projects) {
      if (expandedRepos[p.path] !== false) {
        walk(p.path);
      }
    }
    out.sort();
    return out;
  }, [topic.projects, expandedRepos, expandedDirs, treeCache]);

  const watchedDirsKey = watchedDirs.join("\0");

  // Register OS-level directory watches and receive atomic initial snapshots.
  useEffect(() => {
    if (!watchClientId) return;
    const paths = watchedDirsKey ? watchedDirsKey.split("\0") : [];
    let cancelled = false;

    const uncached = paths.filter((p) => !treeCacheRef.current[p]);
    if (uncached.length > 0) {
      setLoadingPaths((prev) => {
        const next = { ...prev };
        for (const p of uncached) next[p] = true;
        return next;
      });
    }

    void api
      .setTopicFSWatch(topic.id, watchClientId, paths)
      .then((trees) => {
        if (cancelled) return;
        applyTreeListings(Object.values(trees));
      })
      .catch((e) => {
        if (cancelled) return;
        const msg = e instanceof Error ? e.message : String(e);
        setTreeErrors((prev) => {
          const next = { ...prev };
          for (const p of uncached) {
            if (!treeCacheRef.current[p]) next[p] = msg;
          }
          return next;
        });
      })
      .finally(() => {
        if (uncached.length === 0) return;
        setLoadingPaths((prev) => {
          const next = { ...prev };
          for (const p of uncached) delete next[p];
          return next;
        });
      });

    return () => {
      cancelled = true;
    };
  }, [topic.id, watchClientId, watchedDirsKey, fsReconnectTick, applyTreeListings]);

  // Release watches immediately when the file panel collapses or switches client.
  useEffect(() => {
    if (!watchClientId) return;
    const tid = topic.id;
    const cid = watchClientId;
    return () => {
      void api.setTopicFSWatch(tid, cid, []).catch(() => {
        // ignore teardown errors
      });
    };
  }, [topic.id, watchClientId]);

  const toggleDir = (dirPath: string) => {
    setExpandedDirs((prev) => ({ ...prev, [dirPath]: !prev[dirPath] }));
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

        <button type="button" className="icon-btn" title="收起文件面板" onClick={onClose}>
          <X size={15} />
        </button>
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
                    setExpandedRepos((prev) => ({ ...prev, [repo.path]: !isOpen }));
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
                  {isPrimary ? (
                    <span
                      className="repo-role-badge is-primary"
                      title="主工作目录（Agent 默认在此目录运行）"
                    >
                      主目录
                    </span>
                  ) : (
                    <button
                      type="button"
                      className="repo-role-badge is-ref is-clickable"
                      title="点击设为主目录"
                      onClick={(e) => {
                        e.stopPropagation();
                        void onSetPrimaryProject(repo.id);
                      }}
                    >
                      参考
                    </button>
                  )}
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
