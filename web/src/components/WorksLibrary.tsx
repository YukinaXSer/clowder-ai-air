import {
  FileText,
  Film,
  Globe,
  Layers,
  LayoutGrid,
  List,
  Music,
  Search,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  workVersionRawUrl,
  type Agent,
  type Work,
  type WorkKind,
  type WorkVersion,
} from "../lib/api";
import { AgentAvatar } from "./AgentAvatar";
import {
  WORK_KIND_LABELS,
  WorkPreviewSurface,
  formatRelativeWorkTime,
  formatWorkSize,
} from "./WorkPreviewSurface";

interface WorksLibraryProps {
  works: Work[];
  agents: Agent[];
  activeWorkId: string | null;
  activeWorkVersion?: number | null;
  onSelectWork: (workId: string | null, version?: number | null) => void;
  onJumpToTopic: (topicId: string, messageId?: string) => void;
  onQuoteWork: (work: Work, version: WorkVersion) => void;
  onWorkUpdated: (work: Work) => void;
  onWorkDeleted: (workId: string) => void;
}

const KIND_FILTERS: Array<{ key: "all" | WorkKind; label: string }> = [
  { key: "all", label: "全部" },
  { key: "html", label: "交互页" },
  { key: "image", label: "图片" },
  { key: "doc", label: "文档" },
  { key: "media", label: "音视频" },
];

const AUDIO_WAVE_HEIGHTS = [16, 30, 42, 22, 38, 28, 18, 36, 44, 26, 20, 34, 24, 14];

/** Lazy scaled static preview for HTML works — mounts iframe only when scrolled into view. */
function LazyHtmlThumb({ src, title }: { src: string; title: string }) {
  const hostRef = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    const el = hostRef.current;
    if (!el || visible) return;
    if (typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }
    const obs = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setVisible(true);
          obs.disconnect();
        }
      },
      { rootMargin: "120px" },
    );
    obs.observe(el);
    return () => obs.disconnect();
  }, [visible]);

  return (
    <div ref={hostRef} style={{ width: "100%", height: "100%", position: "relative" }}>
      {visible ? (
        <iframe
          src={src}
          title={title}
          className="work-html-thumb-frame"
          sandbox="allow-scripts"
          loading="lazy"
          tabIndex={-1}
        />
      ) : (
        <div className="work-media-thumb">
          <Globe size={20} />
        </div>
      )}
    </div>
  );
}

function WorkCardThumbnail({ work }: { work: Work }) {
  const latest = work.latest;
  const rawUrl = latest ? workVersionRawUrl(work.id, latest.version) : "";

  if (work.kind === "image" && rawUrl) {
    return <img src={rawUrl} alt={work.title} loading="lazy" />;
  }

  if (work.kind === "html" && rawUrl) {
    return <LazyHtmlThumb src={rawUrl} title={work.title} />;
  }

  if (work.kind === "doc") {
    const isPdf =
      latest?.fileName.toLowerCase().endsWith(".pdf") ||
      latest?.mimeType.toLowerCase().includes("pdf");
    return (
      <div className="work-doc-thumb">
        <div className="work-doc-thumb-head">
          <FileText size={13} style={{ color: "var(--amber)", flexShrink: 0 }} />
          <span>{latest?.fileName || work.title}</span>
        </div>
        {latest?.excerpt ? (
          <div className="work-doc-thumb-excerpt">{latest.excerpt}</div>
        ) : (
          <div className="work-doc-thumb-excerpt" style={{ color: "var(--ink-3)" }}>
            {isPdf
              ? `PDF 文档 · ${formatWorkSize(latest?.sizeBytes ?? 0)}`
              : formatWorkSize(latest?.sizeBytes ?? 0)}
          </div>
        )}
      </div>
    );
  }

  const isVideo = latest?.mimeType.startsWith("video/");
  return (
    <div className="work-media-thumb">
      {isVideo ? (
        <>
          <Film size={22} />
          <span style={{ fontSize: 11.5, color: "var(--ink-3)" }}>
            {latest?.fileName || "视频作品"}
          </span>
        </>
      ) : (
        <>
          <div className="work-media-waves" aria-hidden="true">
            {AUDIO_WAVE_HEIGHTS.map((h, i) => (
              <span
                key={i}
                className={i < 5 ? "is-accent" : ""}
                style={{ height: `${h}px` }}
              />
            ))}
          </div>
          <span style={{ fontSize: 11.5, color: "var(--ink-3)", display: "inline-flex", alignItems: "center", gap: 4 }}>
            <Music size={12} />
            {formatWorkSize(latest?.sizeBytes ?? 0)}
          </span>
        </>
      )}
    </div>
  );
}

export function WorksLibrary({
  works,
  agents,
  activeWorkId,
  activeWorkVersion,
  onSelectWork,
  onJumpToTopic,
  onQuoteWork,
  onWorkUpdated,
  onWorkDeleted,
}: WorksLibraryProps) {
  const [kindFilter, setKindFilter] = useState<"all" | WorkKind>("all");
  const [projectFilter, setProjectFilter] = useState<string>("all");
  const [query, setQuery] = useState("");
  const [viewMode, setViewMode] = useState<"grid" | "list">("grid");

  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents]);

  const projectNames = useMemo(() => {
    const set = new Set<string>();
    for (const w of works) {
      if (w.projectName) set.add(w.projectName);
    }
    return Array.from(set).sort();
  }, [works]);

  const counts = useMemo(() => {
    const c: Record<"all" | WorkKind, number> = {
      all: works.length,
      html: 0,
      image: 0,
      doc: 0,
      media: 0,
    };
    for (const w of works) {
      if (w.kind in c) c[w.kind] += 1;
    }
    return c;
  }, [works]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return works.filter((w) => {
      if (kindFilter !== "all" && w.kind !== kindFilter) return false;
      if (projectFilter !== "all" && w.projectName !== projectFilter) return false;
      if (q) {
        const hit =
          w.title.toLowerCase().includes(q) ||
          w.slug.toLowerCase().includes(q) ||
          (w.topicTitle ?? "").toLowerCase().includes(q) ||
          (w.projectName ?? "").toLowerCase().includes(q) ||
          (w.agentName ?? "").toLowerCase().includes(q);
        if (!hit) return false;
      }
      return true;
    });
  }, [works, kindFilter, projectFilter, query]);

  if (activeWorkId) {
    return (
      <WorkPreviewSurface
        workId={activeWorkId}
        initialVersion={activeWorkVersion}
        agents={agents}
        onBack={() => onSelectWork(null, null)}
        onJumpToTopic={onJumpToTopic}
        onQuoteWork={onQuoteWork}
        onWorkUpdated={onWorkUpdated}
        onWorkDeleted={(deletedId) => {
          onWorkDeleted(deletedId);
          onSelectWork(null, null);
        }}
      />
    );
  }

  return (
    <section className="works-island">
      <header className="works-topbar">
        <div className="works-topbar-left">
          <span className="works-topbar-title">作品</span>
          <span className="works-topbar-count">{filtered.length} 件</span>
        </div>

        <div className="works-topbar-right">
          <div className="works-search">
            <Search size={13} />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜标题、话题、项目…"
              aria-label="搜索作品"
            />
            {query && (
              <button
                type="button"
                className="sb-search-clear"
                onClick={() => setQuery("")}
                title="清空搜索"
              >
                <X size={12} />
              </button>
            )}
          </div>

          <div className="works-seg" role="tablist" aria-label="切换画廊或清单视图">
            <button
              type="button"
              role="tab"
              aria-selected={viewMode === "grid"}
              className={viewMode === "grid" ? "is-active" : ""}
              onClick={() => setViewMode("grid")}
              title="画廊视图"
              aria-label="画廊视图"
            >
              <LayoutGrid size={14} />
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={viewMode === "list"}
              className={viewMode === "list" ? "is-active" : ""}
              onClick={() => setViewMode("list")}
              title="清单视图"
              aria-label="清单视图"
            >
              <List size={14} />
            </button>
          </div>
        </div>
      </header>

      <div className="works-toolbar">
        <div className="works-filter-pills" role="tablist" aria-label="按类型筛选">
          {KIND_FILTERS.map((f) => (
            <button
              key={f.key}
              type="button"
              role="tab"
              aria-selected={kindFilter === f.key}
              className={`works-pill${kindFilter === f.key ? " is-active" : ""}`}
              onClick={() => setKindFilter(f.key)}
            >
              <span>{f.label}</span>
              <span className="works-pill-cnt">{counts[f.key]}</span>
            </button>
          ))}
        </div>

        {projectNames.length > 1 && (
          <select
            className="works-project-select"
            value={projectFilter}
            onChange={(e) => setProjectFilter(e.target.value)}
            aria-label="按项目筛选"
          >
            <option value="all">全部项目</option>
            {projectNames.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </select>
        )}
      </div>

      <div className="works-body">
        {works.length === 0 ? (
          <div className="works-empty">
            <span className="works-empty-ico">
              <Layers size={20} />
            </span>
            <h3>还没有已发布的作品</h3>
            <p>
              当成员完成交互原型、图表、报告或媒体成品后，运行{" "}
              <code>clowder work publish &lt;文件&gt;</code>{" "}
              即可收录到这里，同一标识会自动按 <code>v1 → v2</code> 叠版保存。
            </p>
          </div>
        ) : filtered.length === 0 ? (
          <div className="works-empty">
            <h3>没有匹配的作品</h3>
            <p>试试切换类型筛选或清空关键词。</p>
          </div>
        ) : viewMode === "grid" ? (
          <div className="works-grid">
            {filtered.map((w) => {
              const ag = w.agentId ? agentMap.get(w.agentId) : undefined;
              return (
                <button
                  key={w.id}
                  type="button"
                  className="work-card"
                  onClick={() => onSelectWork(w.id, w.latestVersion)}
                >
                  <div className="work-card-thumb">
                    <WorkCardThumbnail work={w} />
                  </div>
                  <div className="work-card-meta">
                    <div className="work-card-title-row">
                      <span className="work-card-title">{w.title}</span>
                      {w.latestVersion > 1 && (
                        <span className="work-ver-pill">v{w.latestVersion}</span>
                      )}
                    </div>
                    <div className="work-card-sub">
                      <div className="work-card-origin">
                        <AgentAvatar agent={ag} size={17} />
                        <span className="work-card-topic">
                          {w.topicTitle || w.projectName || w.slug}
                        </span>
                      </div>
                      <span style={{ flexShrink: 0 }}>
                        {formatRelativeWorkTime(w.updatedAt)}
                      </span>
                    </div>
                  </div>
                </button>
              );
            })}
          </div>
        ) : (
          <div className="works-list">
            {filtered.map((w) => {
              const ag = w.agentId ? agentMap.get(w.agentId) : undefined;
              return (
                <button
                  key={w.id}
                  type="button"
                  className="works-list-row"
                  onClick={() => onSelectWork(w.id, w.latestVersion)}
                >
                  <span className={`work-kind-badge work-kind-${w.kind}`}>
                    {WORK_KIND_LABELS[w.kind] ?? w.kind}
                  </span>
                  <span className="works-list-title">{w.title}</span>
                  {w.latestVersion > 1 && (
                    <span className="work-ver-pill">v{w.latestVersion}</span>
                  )}
                  <span className="works-list-topic">
                    {w.topicTitle || w.projectName || w.slug}
                  </span>
                  <AgentAvatar agent={ag} size={18} />
                  <span className="works-list-time">
                    {formatRelativeWorkTime(w.updatedAt)}
                  </span>
                </button>
              );
            })}
          </div>
        )}
      </div>
    </section>
  );
}
