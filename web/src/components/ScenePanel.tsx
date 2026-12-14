import {
  Check,
  ChevronDown,
  ChevronRight,
  Eye,
  EyeOff,
  FileDiff,
  FilePlus,
  Files,
  Folder,
  FolderPlus,
  GitBranch,
  Layers,
  MessageSquareQuote,
  PanelRight,
  Plus,
  RefreshCw,
  Search,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type FSSearchHit,
  type GitChangeFile,
  type GitRepoStatus,
  type Project,
  type Topic,
  type TreeEntry,
  type TreeListing,
  type Work,
} from "../lib/api";
import { CLOWDER_FILE_REF_MIME } from "./Composer";
import { FileTypeIcon } from "./FileTypeIcon";
import { FolderPickerPopover, shortenHomePath } from "./FolderPickerPopover";
import { GitDiffModal } from "./GitDiffModal";
import { WORK_KIND_LABELS, formatRelativeWorkTime } from "./WorkPreviewSurface";
import { FilePreviewModal } from "./markdown/FilePreviewModal";

type PanelTab = "files" | "changes" | "works";
type SortMode = "name" | "modified" | "type";

const SORT_LABELS: Record<SortMode, string> = {
  name: "名称",
  modified: "修改时间",
  type: "类型",
};

function readInitialShowHidden(): boolean {
  try {
    return localStorage.getItem("clowder-fs-show-hidden") === "1";
  } catch {
    return false;
  }
}

function fileExtOf(name: string): string {
  const lower = name.toLowerCase();
  const dot = lower.lastIndexOf(".");
  return dot > 0 ? lower.slice(dot + 1) : "";
}

function parentDirOf(fullPath: string): string {
  const trimmed = fullPath.replace(/\/+$/, "");
  const idx = trimmed.lastIndexOf("/");
  if (idx <= 0) return trimmed;
  return trimmed.slice(0, idx);
}

function splitRelPath(relPath: string): { fileName: string; dirPart: string } {
  const idx = relPath.lastIndexOf("/");
  if (idx < 0) return { fileName: relPath, dirPart: "" };
  return { fileName: relPath.slice(idx + 1), dirPart: relPath.slice(0, idx) };
}

function sortEntries(entries: TreeEntry[], mode: SortMode): TreeEntry[] {
  return [...entries].sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
    if (mode === "modified") {
      const diff = (b.modTime ?? 0) - (a.modTime ?? 0);
      if (diff !== 0) return diff;
    } else if (mode === "type" && !a.isDir && !b.isDir) {
      const extCmp = fileExtOf(a.name).localeCompare(fileExtOf(b.name));
      if (extCmp !== 0) return extCmp;
    }
    return a.name.toLowerCase().localeCompare(b.name.toLowerCase());
  });
}

interface ScenePanelProps {
  topic: Topic;
  projects: Project[];
  topicWorks: Work[];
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
  onOpenWork: (workId: string, version?: number) => void;
}

export function ScenePanel({
  topic,
  projects,
  topicWorks,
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
  onOpenWork,
}: ScenePanelProps) {
  const [activeTab, setActiveTab] = useState<PanelTab>("files");
  const [sortMode, setSortMode] = useState<SortMode>("name");
  const [sortMenuOpen, setSortMenuOpen] = useState(false);
  const [showHidden, setShowHidden] = useState<boolean>(readInitialShowHidden);
  const [searchQuery, setSearchQuery] = useState("");
  const [refreshing, setRefreshing] = useState(false);

  const [expandedRepos, setExpandedRepos] = useState<Record<string, boolean>>({});
  const [expandedDirs, setExpandedDirs] = useState<Record<string, boolean>>({});
  const [treeCache, setTreeCache] = useState<Record<string, TreeEntry[]>>({});
  const [loadingPaths, setLoadingPaths] = useState<Record<string, boolean>>({});
  const [treeErrors, setTreeErrors] = useState<Record<string, string>>({});
  const [selectedPath, setSelectedPath] = useState<string | null>(null);
  const [selectedIsDir, setSelectedIsDir] = useState(false);

  // Inline create state
  const [creating, setCreating] = useState<{
    parentPath: string;
    isDir: boolean;
  } | null>(null);
  const [createName, setCreateName] = useState("");
  const [createError, setCreateError] = useState("");
  const [createBusy, setCreateBusy] = useState(false);
  const createInputRef = useRef<HTMLInputElement>(null);

  // File search state
  const [searchResults, setSearchResults] = useState<FSSearchHit[]>([]);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchTruncated, setSearchTruncated] = useState(false);

  // Git changes state
  const [gitRepos, setGitRepos] = useState<GitRepoStatus[]>([]);
  const [gitLoading, setGitLoading] = useState(false);

  // Preview modals
  const [previewFilePath, setPreviewFilePath] = useState<string | null>(null);
  const [previewDiff, setPreviewDiff] = useState<{
    repoPath: string;
    repoName: string;
    relPath: string;
    status: string;
  } | null>(null);

  const sortMenuRef = useRef<HTMLDivElement>(null);
  const treeCacheRef = useRef(treeCache);
  treeCacheRef.current = treeCache;
  const gitRefreshTimerRef = useRef<number | null>(null);

  // Reset transient topic-local states when switching topics.
  useEffect(() => {
    setSearchQuery("");
    setSelectedPath(null);
    setSelectedIsDir(false);
    setCreating(null);
    setCreateName("");
    setCreateError("");
    setPreviewFilePath(null);
    setPreviewDiff(null);
  }, [topic.id]);

  // Persist hidden-files preference.
  useEffect(() => {
    try {
      localStorage.setItem("clowder-fs-show-hidden", showHidden ? "1" : "0");
    } catch {
      // ignore storage errors
    }
  }, [showHidden]);

  // Close sort dropdown on outside click or Escape.
  useEffect(() => {
    if (!sortMenuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (sortMenuRef.current && !sortMenuRef.current.contains(e.target as Node)) {
        setSortMenuOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setSortMenuOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [sortMenuOpen]);

  // Focus inline create input when opened.
  useEffect(() => {
    if (creating) {
      createInputRef.current?.focus();
    }
  }, [creating]);

  const loadGitStatus = useCallback(
    async (silent = false) => {
      if (topic.projects.length === 0) {
        setGitRepos([]);
        return;
      }
      if (!silent) setGitLoading(true);
      try {
        const repos = await api.getTopicGitStatus(topic.id);
        setGitRepos(repos);
      } catch {
        // keep last known git status on transient errors
      } finally {
        if (!silent) setGitLoading(false);
      }
    },
    [topic.id, topic.projects.length],
  );

  const scheduleGitRefresh = useCallback(() => {
    if (gitRefreshTimerRef.current !== null) {
      window.clearTimeout(gitRefreshTimerRef.current);
    }
    gitRefreshTimerRef.current = window.setTimeout(() => {
      gitRefreshTimerRef.current = null;
      void loadGitStatus(true);
    }, 350);
  }, [loadGitStatus]);

  useEffect(() => {
    return () => {
      if (gitRefreshTimerRef.current !== null) {
        window.clearTimeout(gitRefreshTimerRef.current);
      }
    };
  }, []);

  // Load git status on topic/project change, reconnect, or switching to Changes tab.
  const projectPathsKey = useMemo(
    () => topic.projects.map((p) => p.path).join("\0"),
    [topic.projects],
  );
  useEffect(() => {
    void loadGitStatus(activeTab !== "changes");
  }, [topic.id, projectPathsKey, fsReconnectTick, activeTab, loadGitStatus]);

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
      scheduleGitRefresh();
    });
  }, [subscribeFSTree, applyTreeListings, scheduleGitRefresh]);

  // Compute deterministic list of currently visible directories to watch.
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

  // Debounced backend search in Files tab.
  useEffect(() => {
    if (activeTab !== "files") return;
    const q = searchQuery.trim();
    if (!q || topic.projects.length === 0) {
      setSearchResults([]);
      setSearchTruncated(false);
      setSearchLoading(false);
      return;
    }

    let cancelled = false;
    setSearchLoading(true);
    const timer = window.setTimeout(() => {
      void api
        .searchTopicFS(topic.id, q, showHidden)
        .then((res) => {
          if (cancelled) return;
          setSearchResults(res.results);
          setSearchTruncated(Boolean(res.truncated));
        })
        .catch(() => {
          if (!cancelled) setSearchResults([]);
        })
        .finally(() => {
          if (!cancelled) setSearchLoading(false);
        });
    }, 150);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [activeTab, searchQuery, showHidden, topic.id, topic.projects.length]);

  const handleRefresh = useCallback(async () => {
    if (refreshing) return;
    setRefreshing(true);
    try {
      if (activeTab === "files") {
        const paths = watchedDirsKey ? watchedDirsKey.split("\0") : [];
        if (watchClientId && paths.length > 0) {
          const trees = await api.setTopicFSWatch(topic.id, watchClientId, paths);
          applyTreeListings(Object.values(trees));
        }
        await loadGitStatus(true);
      } else {
        await loadGitStatus(false);
      }
    } finally {
      window.setTimeout(() => setRefreshing(false), 260);
    }
  }, [refreshing, activeTab, watchedDirsKey, watchClientId, topic.id, applyTreeListings, loadGitStatus]);

  const resolveCreateParent = useCallback((): string | null => {
    if (topic.projects.length === 0) return null;
    if (selectedPath) {
      for (const proj of topic.projects) {
        const prefix = proj.path.endsWith("/") ? proj.path : `${proj.path}/`;
        if (selectedPath === proj.path || selectedPath.startsWith(prefix)) {
          return selectedIsDir ? selectedPath : parentDirOf(selectedPath);
        }
      }
    }
    return topic.projects[0].path;
  }, [topic.projects, selectedPath, selectedIsDir]);

  const startInlineCreate = useCallback(
    (isDir: boolean) => {
      const parentPath = resolveCreateParent();
      if (!parentPath) return;
      setActiveTab("files");
      setSearchQuery("");
      setCreateName("");
      setCreateError("");
      setCreating({ parentPath, isDir });

      // Ensure parent repo & directory are expanded so the inline input is visible.
      const ownerRepo = topic.projects.find(
        (p) => parentPath === p.path || parentPath.startsWith(`${p.path}/`),
      );
      if (ownerRepo) {
        setExpandedRepos((prev) => ({ ...prev, [ownerRepo.path]: true }));
        if (parentPath !== ownerRepo.path) {
          setExpandedDirs((prev) => ({ ...prev, [parentPath]: true }));
        }
      }
    },
    [resolveCreateParent, topic.projects],
  );

  const submitInlineCreate = async () => {
    if (!creating || createBusy) return;
    const trimmed = createName.trim();
    if (!trimmed) {
      setCreating(null);
      setCreateError("");
      return;
    }
    setCreateBusy(true);
    setCreateError("");
    try {
      const res = await api.createTopicFS(topic.id, {
        parentPath: creating.parentPath,
        name: trimmed,
        isDir: creating.isDir,
      });
      setCreating(null);
      setCreateName("");
      setSelectedPath(res.entry.path);
      setSelectedIsDir(res.entry.isDir);

      // Refresh parent directory immediately.
      const listing = await api.listTree(creating.parentPath, true);
      applyTreeListings([listing]);
      if (res.entry.isDir) {
        setExpandedDirs((prev) => ({ ...prev, [res.entry.path]: true }));
      } else {
        setPreviewFilePath(res.entry.path);
      }
      scheduleGitRefresh();
    } catch (e) {
      setCreateError(e instanceof Error ? e.message : String(e));
    } finally {
      setCreateBusy(false);
    }
  };

  const toggleDir = (dirPath: string) => {
    setSelectedPath(dirPath);
    setSelectedIsDir(true);
    setExpandedDirs((prev) => ({ ...prev, [dirPath]: !prev[dirPath] }));
  };

  const revealDirInTree = (hit: FSSearchHit) => {
    const repo = topic.projects.find((p) => p.id === hit.repoId);
    if (!repo) return;
    setSearchQuery("");
    setExpandedRepos((prev) => ({ ...prev, [repo.path]: true }));

    const parts = hit.relPath.split("/").filter(Boolean);
    const dirsToOpen: Record<string, boolean> = {};
    let acc = repo.path.replace(/\/+$/, "");
    for (const part of parts) {
      acc = `${acc}/${part}`;
      dirsToOpen[acc] = true;
    }
    setExpandedDirs((prev) => ({ ...prev, ...dirsToOpen }));
    setSelectedPath(hit.path);
    setSelectedIsDir(true);
  };

  const totalChanges = useMemo(
    () => gitRepos.reduce((sum, r) => sum + r.files.length, 0),
    [gitRepos],
  );
  const totalDiffStats = useMemo(() => {
    let add = 0;
    let del = 0;
    for (const r of gitRepos) {
      for (const f of r.files) {
        add += f.additions;
        del += f.deletions;
      }
    }
    return { add, del };
  }, [gitRepos]);

  const singleRepo = topic.projects.length === 1;
  const attachedPaths = topic.projects.map((p) => p.path);

  const renderInlineCreateRow = (depth: number) => {
    if (!creating) return null;
    const indent = (singleRepo ? 10 : 14) + depth * 16;
    return (
      <div className="tree-create-wrap">
        <div className="tree-create-row" style={{ paddingLeft: indent }}>
          {creating.isDir ? (
            <ChevronRight size={14} className="tree-chev" />
          ) : (
            <FileTypeIcon name={createName || "file.txt"} size={15} />
          )}
          <input
            ref={createInputRef}
            className="tree-create-input"
            value={createName}
            disabled={createBusy}
            placeholder={creating.isDir ? "输入文件夹名…" : "输入文件名…"}
            onChange={(e) => {
              setCreateName(e.target.value);
              if (createError) setCreateError("");
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void submitInlineCreate();
              } else if (e.key === "Escape") {
                e.preventDefault();
                setCreating(null);
                setCreateError("");
              }
            }}
            onBlur={() => {
              if (!createName.trim() && !createBusy) {
                setCreating(null);
                setCreateError("");
              }
            }}
          />
        </div>
        {createError && (
          <div className="tree-create-err" style={{ paddingLeft: indent + 20 }}>
            {createError}
          </div>
        )}
      </div>
    );
  };

  const renderTreeNodes = (repo: Project, dirPath: string, depth: number): React.ReactNode => {
    const baseIndent = singleRepo ? 10 : 14;
    const indent = baseIndent + depth * 16;
    const isCreatingHere = creating?.parentPath === dirPath;

    if (loadingPaths[dirPath] && !treeCache[dirPath]) {
      return (
        <>
          {isCreatingHere && renderInlineCreateRow(depth)}
          <div className="tree-meta" style={{ paddingLeft: indent + 6 }}>
            读取中…
          </div>
        </>
      );
    }
    if (treeErrors[dirPath]) {
      return (
        <div className="tree-meta" style={{ paddingLeft: indent + 6, color: "var(--danger)" }}>
          无法读取目录
        </div>
      );
    }

    const rawEntries = treeCache[dirPath] ?? [];
    const visibleEntries = sortEntries(
      showHidden ? rawEntries : rawEntries.filter((e) => !e.hidden),
      sortMode,
    );

    if (visibleEntries.length === 0 && !isCreatingHere) {
      return (
        <div className="tree-meta" style={{ paddingLeft: indent + 6 }}>
          空目录
        </div>
      );
    }

    const prefix = repo.path.endsWith("/") ? repo.path : `${repo.path}/`;
    return (
      <>
        {isCreatingHere && renderInlineCreateRow(depth)}
        {visibleEntries.map((entry) => {
          const rel = entry.path.startsWith(prefix) ? entry.path.slice(prefix.length) : entry.name;
          const isSelected = selectedPath === entry.path;

          if (entry.isDir) {
            const isOpen = Boolean(expandedDirs[entry.path]);
            const dirRef = `\`${repo.name}/${rel}/\``;
            return (
              <div key={entry.path}>
                <div
                  className={`tree-row${isSelected ? " is-selected" : ""}${entry.hidden ? " is-hidden" : ""}`}
                  style={{ paddingLeft: indent }}
                  draggable
                  onDragStart={(e) => {
                    e.dataTransfer.setData(CLOWDER_FILE_REF_MIME, dirRef);
                    e.dataTransfer.setData("text/plain", dirRef);
                    e.dataTransfer.effectAllowed = "copy";
                  }}
                  onClick={() => toggleDir(entry.path)}
                  title={`${entry.path}（可拖入对话引用）`}
                >
                  {isOpen ? (
                    <ChevronDown size={14} className="tree-chev" />
                  ) : (
                    <ChevronRight size={14} className="tree-chev" />
                  )}
                  <span className="tree-row-name">{entry.name}</span>
                  <button
                    type="button"
                    className="tree-quote-btn"
                    title="引用目录路径到输入框"
                    onClick={(e) => {
                      e.stopPropagation();
                      onQuoteFile(dirRef);
                    }}
                  >
                    <MessageSquareQuote size={13} />
                  </button>
                </div>
                {isOpen && renderTreeNodes(repo, entry.path, depth + 1)}
              </div>
            );
          }

          const fileRef = `\`${repo.name}/${rel}\``;
          return (
            <div
              key={entry.path}
              className={`tree-row${isSelected ? " is-selected" : ""}${entry.hidden ? " is-hidden" : ""}`}
              style={{ paddingLeft: indent }}
              draggable
              onDragStart={(e) => {
                e.dataTransfer.setData(CLOWDER_FILE_REF_MIME, fileRef);
                e.dataTransfer.setData("text/plain", fileRef);
                e.dataTransfer.effectAllowed = "copy";
              }}
              title={`${entry.path}（点击预览，拖入对话或点右侧按钮引用）`}
              onClick={() => {
                setSelectedPath(entry.path);
                setSelectedIsDir(false);
                setPreviewFilePath(entry.path);
              }}
            >
              <FileTypeIcon name={entry.name} size={15} />
              <span className="tree-row-name">{entry.name}</span>
              <button
                type="button"
                className="tree-quote-btn"
                title="引用文件路径到输入框"
                onClick={(e) => {
                  e.stopPropagation();
                  onQuoteFile(fileRef);
                }}
              >
                <MessageSquareQuote size={13} />
              </button>
            </div>
          );
        })}
      </>
    );
  };

  const renderChangesBody = () => {
    if (topic.projects.length === 0) {
      return (
        <div className="scene-empty">
          <p>尚未关联本地文件夹。</p>
          <button
            type="button"
            className="scene-empty-btn"
            onClick={() => onRefPickerOpenChange(true)}
          >
            <FolderPlus size={14} />
            <span>挂载工作目录</span>
          </button>
        </div>
      );
    }

    if (gitLoading && gitRepos.length === 0) {
      return <div className="scene-empty-note">正在检查 Git 更改…</div>;
    }

    const anyGitRepo = gitRepos.some((r) => r.isGitRepo);
    if (!anyGitRepo && gitRepos.length > 0) {
      return <div className="scene-empty-note">当前目录不是 Git 仓库</div>;
    }

    const q = searchQuery.trim().toLowerCase();
    const filteredRepos = gitRepos
      .filter((r) => r.isGitRepo)
      .map((r) => ({
        ...r,
        files: q
          ? r.files.filter(
              (f) =>
                f.relPath.toLowerCase().includes(q) ||
                r.projectName.toLowerCase().includes(q),
            )
          : r.files,
      }));

    const shownCount = filteredRepos.reduce((sum, r) => sum + r.files.length, 0);
    if (shownCount === 0) {
      return (
        <div className="scene-empty-note">
          {q ? "没有匹配的更改文件" : "工作区干净，暂无未提交更改"}
        </div>
      );
    }

    const showRepoHead = filteredRepos.length > 1;
    return filteredRepos.map((repo, idx) => {
      if (repo.files.length === 0) return null;
      return (
        <div key={repo.projectId} className="repo-block">
          {showRepoHead && idx > 0 && <div className="scene-divider" />}
          {showRepoHead && (
            <div className="git-repo-head">
              <span className="repo-name">{repo.projectName}</span>
              {repo.branch && (
                <span className="git-branch-chip">
                  <GitBranch size={11} />
                  {repo.branch}
                </span>
              )}
              <span className="git-count-chip">{repo.files.length}</span>
            </div>
          )}
          {repo.files.map((file: GitChangeFile) => {
            const { fileName, dirPart } = splitRelPath(file.relPath);
            const isSelected = selectedPath === file.path;
            return (
              <div
                key={file.path}
                className={`git-change-row${isSelected ? " is-selected" : ""}`}
                title={file.relPath}
                onClick={() => {
                  setSelectedPath(file.path);
                  setSelectedIsDir(false);
                  setPreviewDiff({
                    repoPath: repo.projectPath,
                    repoName: repo.projectName,
                    relPath: file.relPath,
                    status: file.status,
                  });
                }}
              >
                <FileTypeIcon name={fileName} size={15} />
                <div className="git-change-main">
                  <span className="git-change-name">{fileName}</span>
                  {dirPart && <span className="git-change-dir">{dirPart}</span>}
                </div>
                <div className="git-change-right">
                  {(file.additions > 0 || file.deletions > 0) && (
                    <span className="git-diff-stat">
                      {file.additions > 0 && (
                        <span className="is-add">+{file.additions}</span>
                      )}
                      {file.deletions > 0 && (
                        <span className="is-del">-{file.deletions}</span>
                      )}
                    </span>
                  )}
                  <span className={`git-status-letter is-${file.status.toLowerCase()}`}>
                    {file.status}
                  </span>
                </div>
                <button
                  type="button"
                  className="tree-quote-btn"
                  title="引用文件路径到输入框"
                  onClick={(e) => {
                    e.stopPropagation();
                    onQuoteFile(`\`${repo.projectName}/${file.relPath}\``);
                  }}
                >
                  <MessageSquareQuote size={13} />
                </button>
              </div>
            );
          })}
        </div>
      );
    });
  };

  const primaryGitBranch = gitRepos.find((r) => r.isGitRepo && r.branch)?.branch ?? "";

  return (
    <aside className="scene-col">
      {/* Row 1: Top Tabs (文件 / 更改 / +) + Collapse */}
      <div className="scene-head">
        <div className="scene-tabs" role="tablist" aria-label="右侧面板">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "files"}
            className={`scene-tab${activeTab === "files" ? " is-active" : ""}`}
            onClick={() => setActiveTab("files")}
          >
            <Files size={14} strokeWidth={1.8} />
            <span>文件</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "changes"}
            className={`scene-tab${activeTab === "changes" ? " is-active" : ""}`}
            onClick={() => setActiveTab("changes")}
          >
            <FileDiff size={14} strokeWidth={1.8} />
            <span>更改</span>
            {totalChanges > 0 && (
              <span className="scene-tab-count">{totalChanges}</span>
            )}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "works"}
            className={`scene-tab${activeTab === "works" ? " is-active" : ""}`}
            onClick={() => setActiveTab("works")}
          >
            <Layers size={14} strokeWidth={1.8} />
            <span>作品</span>
            {topicWorks.length > 0 && (
              <span className="scene-tab-count">{topicWorks.length}</span>
            )}
          </button>
          <button
            type="button"
            className={`scene-head-plus${refPickerOpen ? " is-active" : ""}`}
            title={topic.projects.length === 0 ? "挂载工作目录" : "附挂参考目录"}
            aria-label={topic.projects.length === 0 ? "挂载工作目录" : "附挂参考目录"}
            onClick={() => onRefPickerOpenChange(!refPickerOpen)}
          >
            <Plus size={15} strokeWidth={1.8} />
          </button>
        </div>

        <button
          type="button"
          className="icon-btn"
          title="收起文件面板"
          aria-label="收起文件面板"
          onClick={onClose}
        >
          <PanelRight size={15} strokeWidth={1.7} />
        </button>

        {refPickerOpen && (
          <FolderPickerPopover
            projects={projects}
            selectedPaths={attachedPaths}
            disabledPaths={attachedPaths}
            onSelectProject={async (p) => {
              await onAttachRefProject(p.id);
            }}
            onSelectPath={async (dirPath) => {
              await onAttachRefPath(dirPath);
            }}
            onClose={() => onRefPickerOpenChange(false)}
          />
        )}
      </div>

      {/* Row 2: Sub-toolbar */}
      {activeTab === "works" ? null : activeTab === "files" ? (
        <div className="scene-subbar">
          <div className="scene-sort-wrap" ref={sortMenuRef}>
            <button
              type="button"
              className={`scene-sort-btn${sortMenuOpen ? " is-open" : ""}`}
              onClick={() => setSortMenuOpen((v) => !v)}
              aria-haspopup="menu"
              aria-expanded={sortMenuOpen}
            >
              <span>{SORT_LABELS[sortMode]}</span>
              <ChevronDown size={13} strokeWidth={1.8} />
            </button>
            {sortMenuOpen && (
              <div className="scene-sort-menu" role="menu">
                {(["name", "modified", "type"] as SortMode[]).map((mode) => (
                  <button
                    key={mode}
                    type="button"
                    role="menuitemradio"
                    aria-checked={sortMode === mode}
                    className={`scene-sort-item${sortMode === mode ? " is-active" : ""}`}
                    onClick={() => {
                      setSortMode(mode);
                      setSortMenuOpen(false);
                    }}
                  >
                    <span>{SORT_LABELS[mode]}</span>
                    {sortMode === mode && <Check size={13} strokeWidth={2.2} />}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="scene-actions">
            <button
              type="button"
              className="scene-act-btn"
              title="新建文件"
              aria-label="新建文件"
              disabled={topic.projects.length === 0}
              onClick={() => startInlineCreate(false)}
            >
              <FilePlus size={15} strokeWidth={1.7} />
            </button>
            <button
              type="button"
              className="scene-act-btn"
              title="新建文件夹"
              aria-label="新建文件夹"
              disabled={topic.projects.length === 0}
              onClick={() => startInlineCreate(true)}
            >
              <FolderPlus size={15} strokeWidth={1.7} />
            </button>
            <button
              type="button"
              className={`scene-act-btn${showHidden ? " is-active" : ""}`}
              title={showHidden ? "隐藏点文件与忽略目录" : "显示隐藏文件"}
              aria-label={showHidden ? "隐藏点文件与忽略目录" : "显示隐藏文件"}
              aria-pressed={showHidden}
              onClick={() => setShowHidden((v) => !v)}
            >
              {showHidden ? (
                <Eye size={15} strokeWidth={1.7} />
              ) : (
                <EyeOff size={15} strokeWidth={1.7} />
              )}
            </button>
            <button
              type="button"
              className={`scene-act-btn${refreshing ? " is-spinning" : ""}`}
              title="刷新文件树"
              aria-label="刷新文件树"
              onClick={() => void handleRefresh()}
            >
              <RefreshCw size={14} strokeWidth={1.7} />
            </button>
          </div>
        </div>
      ) : (
        <div className="scene-subbar">
          <div className="git-sub-summary">
            {primaryGitBranch ? (
              <span className="git-sub-branch" title={`当前分支：${primaryGitBranch}`}>
                <GitBranch size={13} strokeWidth={1.8} />
                <span>{primaryGitBranch}</span>
              </span>
            ) : (
              <span className="git-sub-label">工作区更改</span>
            )}
            {(totalDiffStats.add > 0 || totalDiffStats.del > 0) && (
              <span className="git-diff-stat">
                {totalDiffStats.add > 0 && (
                  <span className="is-add">+{totalDiffStats.add}</span>
                )}
                {totalDiffStats.del > 0 && (
                  <span className="is-del">-{totalDiffStats.del}</span>
                )}
              </span>
            )}
          </div>
          <div className="scene-actions">
            <button
              type="button"
              className={`scene-act-btn${refreshing || gitLoading ? " is-spinning" : ""}`}
              title="刷新更改"
              aria-label="刷新更改"
              onClick={() => void handleRefresh()}
            >
              <RefreshCw size={14} strokeWidth={1.7} />
            </button>
          </div>
        </div>
      )}

      {/* Row 3: Search Input */}
      <div className="scene-search-wrap">
        <div className="scene-search-box">
          <Search size={14} className="scene-search-ico" strokeWidth={1.8} />
          <input
            type="text"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder={
              activeTab === "files"
                ? "搜索文件"
                : activeTab === "changes"
                  ? "搜索更改"
                  : "搜索本话题作品"
            }
            aria-label={
              activeTab === "files"
                ? "搜索文件"
                : activeTab === "changes"
                  ? "搜索更改"
                  : "搜索本话题作品"
            }
            onKeyDown={(e) => {
              if (e.key === "Escape" && searchQuery) {
                e.preventDefault();
                setSearchQuery("");
              }
            }}
          />
          {searchQuery && (
            <button
              type="button"
              className="sb-search-clear"
              title="清空搜索"
              aria-label="清空搜索"
              onClick={() => setSearchQuery("")}
            >
              <X size={12} />
            </button>
          )}
        </div>
      </div>

      {/* Row 4: Tree / Search Results / Changes List / Topic Works */}
      <div className="scene-body">
        {activeTab === "works" ? (
          (() => {
            const q = searchQuery.trim().toLowerCase();
            const filteredWorks = q
              ? topicWorks.filter(
                  (w) =>
                    w.title.toLowerCase().includes(q) ||
                    w.slug.toLowerCase().includes(q) ||
                    (w.latest?.fileName ?? "").toLowerCase().includes(q),
                )
              : topicWorks;
            if (filteredWorks.length === 0) {
              return (
                <div className="scene-empty-note">
                  {topicWorks.length === 0
                    ? "本话题暂无已发布作品"
                    : "未找到匹配作品"}
                </div>
              );
            }
            return (
              <div className="scene-works-list">
                {filteredWorks.map((w) => (
                  <button
                    key={w.id}
                    type="button"
                    className="scene-work-row"
                    onClick={() => onOpenWork(w.id, w.latestVersion)}
                    title={`打开作品「${w.title}」`}
                  >
                    <span className={`work-kind-badge work-kind-${w.kind}`}>
                      {WORK_KIND_LABELS[w.kind] ?? w.kind}
                    </span>
                    <span className="scene-work-main">
                      <span className="scene-work-title">{w.title}</span>
                      <span className="scene-work-sub">
                        <span>{w.agentName || "成员"}</span>
                        <span>·</span>
                        <span>{formatRelativeWorkTime(w.updatedAt)}</span>
                      </span>
                    </span>
                    <span className="work-ver-pill">v{w.latestVersion}</span>
                  </button>
                ))}
              </div>
            );
          })()
        ) : activeTab === "changes" ? (
          renderChangesBody()
        ) : searchQuery.trim() ? (
          <div className="scene-search-results">
            {searchLoading ? (
              <div className="scene-empty-note">正在搜索…</div>
            ) : searchResults.length === 0 ? (
              <div className="scene-empty-note">未找到匹配文件</div>
            ) : (
              <>
                {searchResults.map((hit) => {
                  const { dirPart } = splitRelPath(hit.relPath);
                  const isSelected = selectedPath === hit.path;
                  return (
                    <div
                      key={hit.path}
                      className={`tree-row is-search-hit${isSelected ? " is-selected" : ""}${hit.hidden ? " is-hidden" : ""}`}
                      title={hit.path}
                      onClick={() => {
                        if (hit.isDir) {
                          revealDirInTree(hit);
                        } else {
                          setSelectedPath(hit.path);
                          setSelectedIsDir(false);
                          setPreviewFilePath(hit.path);
                        }
                      }}
                    >
                      {hit.isDir ? (
                        <ChevronRight size={14} className="tree-chev" />
                      ) : (
                        <FileTypeIcon name={hit.name} size={15} />
                      )}
                      <span className="tree-hit-main">
                        <span className="tree-row-name">{hit.name}</span>
                        {(dirPart || !singleRepo) && (
                          <span className="tree-hit-sub">
                            {!singleRepo
                              ? dirPart
                                ? `${hit.repoName}/${dirPart}`
                                : hit.repoName
                              : dirPart}
                          </span>
                        )}
                      </span>
                      <button
                        type="button"
                        className="tree-quote-btn"
                        title="引用路径到输入框"
                        onClick={(e) => {
                          e.stopPropagation();
                          onQuoteFile(
                            `\`${hit.repoName}/${hit.relPath}${hit.isDir ? "/" : ""}\``,
                          );
                        }}
                      >
                        <MessageSquareQuote size={13} />
                      </button>
                    </div>
                  );
                })}
                {searchTruncated && (
                  <div className="tree-meta" style={{ paddingLeft: 10 }}>
                    结果较多，仅展示前 {searchResults.length} 项
                  </div>
                )}
              </>
            )}
          </div>
        ) : topic.projects.length === 0 ? (
          <div className="scene-empty">
            <p>当前为纯讨论话题，尚未关联本地文件夹。</p>
            <button
              type="button"
              className="scene-empty-btn"
              onClick={() => onRefPickerOpenChange(true)}
            >
              <FolderPlus size={14} />
              <span>挂载工作目录</span>
            </button>
          </div>
        ) : singleRepo ? (
          <div className="repo-block">
            {renderTreeNodes(topic.projects[0], topic.projects[0].path, 0)}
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
                  title={shortenHomePath(repo.path)}
                  onClick={() => {
                    setSelectedPath(repo.path);
                    setSelectedIsDir(true);
                    setExpandedRepos((prev) => ({ ...prev, [repo.path]: !isOpen }));
                  }}
                >
                  {isOpen ? (
                    <ChevronDown size={13} className="tree-chev" />
                  ) : (
                    <ChevronRight size={13} className="tree-chev" />
                  )}
                  <Folder
                    size={14}
                    style={{
                      color: isPrimary ? "var(--blue)" : "var(--ink-2)",
                      flexShrink: 0,
                    }}
                  />
                  <span className="repo-name">{repo.name}</span>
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
                {isOpen && renderTreeNodes(repo, repo.path, 0)}
              </div>
            );
          })
        )}
      </div>

      {previewFilePath && (
        <FilePreviewModal
          topicId={topic.id}
          fileRef={previewFilePath}
          onQuoteFile={(refText) => onQuoteFile(`\`${refText}\``)}
          onClose={() => setPreviewFilePath(null)}
        />
      )}

      {previewDiff && (
        <GitDiffModal
          topicId={topic.id}
          repoPath={previewDiff.repoPath}
          repoName={previewDiff.repoName}
          relPath={previewDiff.relPath}
          status={previewDiff.status}
          onOpenFullFile={(fullPath) => {
            setPreviewDiff(null);
            setPreviewFilePath(fullPath);
          }}
          onQuoteFile={onQuoteFile}
          onClose={() => setPreviewDiff(null)}
        />
      )}
    </aside>
  );
}
