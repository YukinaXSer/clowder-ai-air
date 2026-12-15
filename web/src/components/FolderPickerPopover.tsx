import { Check, ChevronLeft, ChevronRight, Folder, FolderOpen, Search } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, type DirListing, type Project } from "../lib/api";
import { isImeComposing } from "../lib/ime";
import "./FolderPickerPopover.css";

export function shortenHomePath(p: string): string {
  return p.replace(/^\/Users\/[^/]+/, "~").replace(/^\/home\/[^/]+/, "~");
}

interface FolderPickerPopoverProps {
  projects: Project[];
  selectedPaths: string[];
  disabledPaths?: string[];
  allowNone?: boolean;
  alignUp?: boolean;
  onSelectProject: (project: Project) => void | Promise<void>;
  onSelectPath: (dirPath: string) => void | Promise<void>;
  onSelectNone?: () => void;
  onClose: () => void;
}

/**
 * Scheme 3 (Searchable Recent Projects + Native Finder + Split Footer):
 * - Top: quiet filter input
 * - Middle: flat single-click project rows (zero checkboxes, zero zebra stripes)
 * - Bottom: "从访达选择…" (calls OS native picker, gracefully falls back to 2-view dir browser if unsupported)
 *           + optional "不关联目录" on the right.
 */
export function FolderPickerPopover({
  projects,
  selectedPaths,
  disabledPaths = [],
  allowNone = false,
  alignUp = false,
  onSelectProject,
  onSelectPath,
  onSelectNone,
  onClose,
}: FolderPickerPopoverProps) {
  const [query, setQuery] = useState("");
  const [picking, setPicking] = useState(false);
  const [errMsg, setErrMsg] = useState("");

  // Fallback in-app directory browser (only used when native OS picker is unavailable, e.g. headless/Linux)
  const [browseMode, setBrowseMode] = useState(false);
  const [dirListing, setDirListing] = useState<DirListing | null>(null);
  const [loadingDir, setLoadingDir] = useState(false);

  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const onPointerDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (isImeComposing(e)) return;
      if (e.key === "Escape") {
        e.stopPropagation();
        if (browseMode) {
          setBrowseMode(false);
          return;
        }
        onClose();
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [browseMode, onClose]);

  const disabledSet = useMemo(() => new Set(disabledPaths), [disabledPaths]);
  const selectedSet = useMemo(() => new Set(selectedPaths), [selectedPaths]);

  const filteredProjects = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return projects;
    return projects.filter(
      (p) => p.name.toLowerCase().includes(q) || p.path.toLowerCase().includes(q),
    );
  }, [projects, query]);

  const openFallbackBrowser = async (path?: string) => {
    setBrowseMode(true);
    setLoadingDir(true);
    setErrMsg("");
    try {
      setDirListing(await api.listDirs(path));
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setLoadingDir(false);
    }
  };

  const handleNativePick = async () => {
    if (picking) return;
    setPicking(true);
    setErrMsg("");
    try {
      const res = await api.pickFolder();
      if (res.unsupported) {
        await openFallbackBrowser();
        return;
      }
      if (res.canceled || !res.path) return;
      await onSelectPath(res.path);
      onClose();
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setPicking(false);
    }
  };

  return (
    <div
      ref={rootRef}
      className={`fp-pop${alignUp ? " is-up" : ""}`}
      onClick={(e) => e.stopPropagation()}
    >
      {browseMode ? (
        <>
          <div className="fp-browse-head">
            <button
              type="button"
              className="fp-browse-back"
              title="返回上一级"
              onClick={() => {
                if (dirListing?.parent) {
                  void openFallbackBrowser(dirListing.parent);
                } else {
                  setBrowseMode(false);
                }
              }}
            >
              <ChevronLeft size={14} />
              <span>{dirListing ? shortenHomePath(dirListing.path) : "加载中…"}</span>
            </button>
            <button
              type="button"
              className="btn primary btn-sm"
              disabled={!dirListing?.path}
              onClick={async () => {
                if (!dirListing?.path) return;
                await onSelectPath(dirListing.path);
                onClose();
              }}
            >
              选择此目录
            </button>
          </div>
          {errMsg && <div className="fp-err">{errMsg}</div>}
          <div className="fp-menu-list">
            {loadingDir ? (
              <div className="fp-empty">正在读取目录…</div>
            ) : !dirListing || dirListing.dirs.length === 0 ? (
              <div className="fp-empty">此目录下没有子文件夹</div>
            ) : (
              dirListing.dirs.map((d) => (
                <button
                  key={d.path}
                  type="button"
                  className="fp-menu-item"
                  onClick={() => void openFallbackBrowser(d.path)}
                >
                  <Folder size={14} className="fp-ico" />
                  <span className="fp-item-name">{d.name}</span>
                  <span style={{ flex: 1 }} />
                  <ChevronRight size={13} className="fp-ico-muted" />
                </button>
              ))
            )}
          </div>
        </>
      ) : (
        <>
          <div className="fp-search">
            <Search size={13} className="fp-ico-muted" />
            <input
              autoFocus
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="筛选项目…"
              aria-label="筛选项目"
            />
          </div>

          {errMsg && <div className="fp-err">{errMsg}</div>}

          <div className="fp-menu-list">
            {filteredProjects.length === 0 ? (
              <div className="fp-empty">
                {projects.length === 0 ? "暂无已挂载项目，点下方从访达选择" : "无匹配项目"}
              </div>
            ) : (
              filteredProjects.map((p) => {
                const isSelected = selectedSet.has(p.path);
                const isDisabled = disabledSet.has(p.path);
                return (
                  <button
                    key={p.id}
                    type="button"
                    className={`fp-menu-item${isSelected ? " is-selected" : ""}${isDisabled ? " is-disabled" : ""}`}
                    disabled={isDisabled}
                    onClick={async () => {
                      await onSelectProject(p);
                      onClose();
                    }}
                  >
                    <Folder
                      size={14}
                      className={isSelected ? "fp-ico-accent" : "fp-ico"}
                    />
                    <span className="fp-item-name">{p.name}</span>
                    <span className="fp-item-sub" title={p.path}>
                      {shortenHomePath(p.path)}
                    </span>
                    {isDisabled ? (
                      <span className="fp-item-state">已挂</span>
                    ) : isSelected ? (
                      <Check size={14} color="var(--blue)" strokeWidth={2.2} />
                    ) : null}
                  </button>
                );
              })
            )}
          </div>

          <div className="fp-foot">
            <button
              type="button"
              className="fp-finder-action"
              disabled={picking}
              onClick={() => void handleNativePick()}
            >
              <FolderOpen size={13} />
              <span>{picking ? "正在打开访达…" : "从访达选择…"}</span>
            </button>
            {allowNone && onSelectNone && (
              <button
                type="button"
                className="fp-none-btn"
                onClick={() => {
                  onSelectNone();
                  onClose();
                }}
              >
                不关联目录
              </button>
            )}
          </div>
        </>
      )}
    </div>
  );
}
