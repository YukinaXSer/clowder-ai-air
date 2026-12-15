import hljs from "highlight.js/lib/common";
import {
  Check,
  Copy,
  Download,
  FileDiff,
  FileText,
  MessageSquareQuote,
  WrapText,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type Agent,
  type GitDiffResult,
  type Project,
  type TopicFilePreview,
} from "../lib/api";
import { MarkdownContent } from "./markdown/MarkdownContent";
import "./CenterTabViewer.css";

export type CenterTab =
  | {
      id: string;
      kind: "file";
      title: string;
      fileRef: string;
      canonicalPath?: string;
    }
  | {
      id: string;
      kind: "diff";
      title: string;
      repoPath: string;
      repoName: string;
      relPath: string;
      status: string;
    };

export interface TopicCenterTabs {
  tabs: CenterTab[];
  activeTabId: string; // "chat" or CenterTab.id
}

export const EMPTY_TOPIC_TABS: TopicCenterTabs = {
  tabs: [],
  activeTabId: "chat",
};

function stripLineSuffix(raw: string): string {
  return raw
    .trim()
    .replace(/#L\d+(?:-L?\d+)?$/i, "")
    .replace(/:\d+(?:-\d+)?$/, "");
}

function basenameOf(p: string): string {
  const clean = p.replace(/\/+$/, "");
  const idx = clean.lastIndexOf("/");
  return idx >= 0 ? clean.slice(idx + 1) : clean;
}

function normalizeAbsoluteRef(basePath: string, projects: Project[]): string {
  const trimmed = basePath.replace(/\/+$/, "");
  if (!trimmed) return trimmed;
  if (trimmed.startsWith("/")) return trimmed;

  // Match explicit `repoName/relPath` prefix against attached projects.
  const slashIdx = trimmed.indexOf("/");
  if (slashIdx > 0) {
    const firstSeg = trimmed.slice(0, slashIdx);
    const rest = trimmed.slice(slashIdx + 1);
    const matched = projects.find((p) => p.name === firstSeg);
    if (matched) {
      return `${matched.path.replace(/\/+$/, "")}/${rest}`;
    }
  }

  // Fallback to primary project directory for relative references like `DESIGN.md`.
  const primary = projects[0];
  if (primary) {
    return `${primary.path.replace(/\/+$/, "")}/${trimmed}`;
  }
  return trimmed;
}

export function makeFileCenterTab(fileRef: string, projects: Project[]): CenterTab {
  const base = stripLineSuffix(fileRef);
  const canonical = normalizeAbsoluteRef(base, projects);
  const title = basenameOf(base) || fileRef;
  return {
    id: `file:${canonical}`,
    kind: "file",
    title,
    fileRef,
    canonicalPath: canonical,
  };
}

export function makeDiffCenterTab(params: {
  repoPath: string;
  repoName: string;
  relPath: string;
  status: string;
}): CenterTab {
  const title = basenameOf(params.relPath) || params.relPath;
  return {
    id: `diff:${params.repoPath.replace(/\/+$/, "")}::${params.relPath}`,
    kind: "diff",
    title,
    ...params,
  };
}

function isMarkdownFileName(name: string): boolean {
  const lower = name.toLowerCase();
  return lower.endsWith(".md") || lower.endsWith(".markdown") || lower.endsWith(".mdx");
}

function highlightLine(line: string, lang: string): string {
  if (!line) return " ";
  try {
    if (lang && lang !== "text" && hljs.getLanguage(lang)) {
      return hljs.highlight(line, { language: lang, ignoreIllegals: true }).value;
    }
  } catch {
    // ignore highlight errors
  }
  return line.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

function readInitialWrap(): boolean {
  try {
    const saved = localStorage.getItem("clowder-viewer-wrap");
    return saved === null ? true : saved === "1";
  } catch {
    return true;
  }
}

interface ParsedDiffLine {
  kind: "meta" | "hunk" | "add" | "del" | "ctx";
  oldLine: string;
  newLine: string;
  text: string;
}

function parseUnifiedDiff(raw: string): ParsedDiffLine[] {
  if (!raw) return [];
  const lines = raw.replace(/\r\n/g, "\n").split("\n");
  if (lines.length > 0 && lines[lines.length - 1] === "") {
    lines.pop();
  }
  const out: ParsedDiffLine[] = [];
  let oldNo = 0;
  let newNo = 0;
  let inHunk = false;

  for (const line of lines) {
    if (line.startsWith("@@ ")) {
      const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
      if (m) {
        oldNo = Number.parseInt(m[1], 10);
        newNo = Number.parseInt(m[2], 10);
      }
      inHunk = true;
      out.push({ kind: "hunk", oldLine: "", newLine: "", text: line });
      continue;
    }
    if (!inHunk) {
      if (
        line.startsWith("diff --git ") ||
        line.startsWith("index ") ||
        line.startsWith("--- ") ||
        line.startsWith("+++ ") ||
        line.startsWith("new file mode") ||
        line.startsWith("deleted file mode")
      ) {
        out.push({ kind: "meta", oldLine: "", newLine: "", text: line });
        continue;
      }
    }
    if (line.startsWith("+")) {
      out.push({ kind: "add", oldLine: "", newLine: String(newNo++), text: line });
    } else if (line.startsWith("-")) {
      out.push({ kind: "del", oldLine: String(oldNo++), newLine: "", text: line });
    } else if (line.startsWith("\\")) {
      out.push({ kind: "meta", oldLine: "", newLine: "", text: line });
    } else {
      out.push({
        kind: "ctx",
        oldLine: oldNo > 0 ? String(oldNo++) : "",
        newLine: newNo > 0 ? String(newNo++) : "",
        text: line,
      });
    }
  }
  return out;
}

interface CenterTabViewerProps {
  topicId: string;
  tab: CenterTab;
  agents: Agent[];
  onOpenFile: (fileRef: string) => void;
  onQuoteFile: (refText: string) => void;
}

export function CenterTabViewer({
  topicId,
  tab,
  agents,
  onOpenFile,
  onQuoteFile,
}: CenterTabViewerProps) {
  const [softWrap, setSoftWrap] = useState<boolean>(readInitialWrap);

  const toggleWrap = () => {
    setSoftWrap((prev) => {
      const next = !prev;
      try {
        localStorage.setItem("clowder-viewer-wrap", next ? "1" : "0");
      } catch {
        // ignore storage errors
      }
      return next;
    });
  };

  if (tab.kind === "diff") {
    return (
      <DiffTabContent
        topicId={topicId}
        tab={tab}
        softWrap={softWrap}
        onToggleWrap={toggleWrap}
        onOpenFile={onOpenFile}
        onQuoteFile={onQuoteFile}
      />
    );
  }

  return (
    <FileTabContent
      topicId={topicId}
      tab={tab}
      agents={agents}
      softWrap={softWrap}
      onToggleWrap={toggleWrap}
      onOpenFile={onOpenFile}
      onQuoteFile={onQuoteFile}
    />
  );
}

interface FileTabContentProps {
  topicId: string;
  tab: Extract<CenterTab, { kind: "file" }>;
  agents: Agent[];
  softWrap: boolean;
  onToggleWrap: () => void;
  onOpenFile: (fileRef: string) => void;
  onQuoteFile: (refText: string) => void;
}

function FileTabContent({
  topicId,
  tab,
  agents,
  softWrap,
  onToggleWrap,
  onOpenFile,
  onQuoteFile,
}: FileTabContentProps) {
  const [data, setData] = useState<TopicFilePreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [mdMode, setMdMode] = useState<"render" | "source">("render");
  const [selRange, setSelRange] = useState<{ start: number; end: number } | null>(null);
  const focusRowRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    setData(null);
    setSelRange(null);

    void api
      .getTopicFile(topicId, tab.fileRef)
      .then((res) => {
        if (cancelled) return;
        setData(res);
        const hasFocus = Boolean(res.focusStart && res.focusStart > 0);
        if (hasFocus) {
          const fs = res.focusStart!;
          const fe = res.focusEnd && res.focusEnd >= fs ? res.focusEnd : fs;
          setSelRange({ start: fs, end: fe });
          setMdMode("source");
        } else {
          setSelRange(null);
          setMdMode("render");
        }
      })
      .catch((e) => {
        if (!cancelled) setError(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [topicId, tab.fileRef]);

  const isMd = Boolean(
    data && !data.isImage && !data.isBinary && isMarkdownFileName(data.name || tab.title),
  );
  const showRenderedMd = isMd && mdMode === "render";

  useEffect(() => {
    if (!showRenderedMd && data && focusRowRef.current) {
      focusRowRef.current.scrollIntoView({ block: "center" });
    }
  }, [data, showRenderedMd]);

  const lines = useMemo(() => {
    if (!data?.content || showRenderedMd) return [];
    const lang = data.language ?? "text";
    return data.content.split("\n").map((raw) => highlightLine(raw, lang));
  }, [data, showRenderedMd]);

  const startLine = data?.startLine ?? 1;
  const selStart = selRange ? Math.min(selRange.start, selRange.end) : 0;
  const selEnd = selRange ? Math.max(selRange.start, selRange.end) : 0;

  const displayRef = useMemo(() => {
    const base = data?.relPath || tab.fileRef;
    if (!showRenderedMd && selStart > 0) {
      return selEnd > selStart ? `${base}:${selStart}-${selEnd}` : `${base}:${selStart}`;
    }
    return base;
  }, [data, tab.fileRef, showRenderedMd, selStart, selEnd]);

  const quoteLabel =
    !showRenderedMd && selStart > 0
      ? selEnd > selStart
        ? `引用 L${selStart}-${selEnd}`
        : `引用 L${selStart}`
      : "引用";

  const handleCopyPath = () => {
    void navigator.clipboard?.writeText(displayRef);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  const handleLineClick = (lineNo: number, shiftKey: boolean) => {
    if (shiftKey && selRange) {
      setSelRange({ start: selRange.start, end: lineNo });
    } else if (selRange && selRange.start === lineNo && selRange.end === lineNo) {
      setSelRange(null);
    } else {
      setSelRange({ start: lineNo, end: lineNo });
    }
  };

  const downloadHref =
    data?.rawUrl && (data.rawUrl.includes("?") ? `${data.rawUrl}&download=1` : `${data.rawUrl}?download=1`);

  return (
    <div className="center-viewer">
      <div className="center-viewer-bar">
        <div className="center-viewer-meta">
          <span className="center-viewer-path" title={data?.path || tab.fileRef}>
            {data?.relPath || tab.fileRef}
          </span>
          {data && (
            <span className="center-viewer-info">
              {formatBytes(data.size)}
              {data.totalLines ? ` · ${data.totalLines} 行` : ""}
            </span>
          )}
        </div>

        <div className="center-viewer-actions">
          {isMd && (
            <div className="center-viewer-seg" role="tablist" aria-label="视图模式">
              <button
                type="button"
                role="tab"
                aria-selected={mdMode === "render"}
                className={`center-viewer-seg-btn${mdMode === "render" ? " is-active" : ""}`}
                onClick={() => setMdMode("render")}
              >
                阅读
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={mdMode === "source"}
                className={`center-viewer-seg-btn${mdMode === "source" ? " is-active" : ""}`}
                onClick={() => setMdMode("source")}
              >
                源码
              </button>
            </div>
          )}

          {data && !data.isImage && !data.isBinary && !showRenderedMd && (
            <button
              type="button"
              className={`center-viewer-icon-btn${softWrap ? " is-active" : ""}`}
              onClick={onToggleWrap}
              title={softWrap ? "关闭自动换行" : "开启自动换行"}
              aria-label={softWrap ? "关闭自动换行" : "开启自动换行"}
              aria-pressed={softWrap}
            >
              <WrapText size={13.5} />
            </button>
          )}

          {data?.isImage && downloadHref && (
            <a
              href={downloadHref}
              download={data.name || tab.title}
              className="center-viewer-btn"
              title="下载图片"
            >
              <Download size={12.5} />
              <span>下载</span>
            </a>
          )}

          <button
            type="button"
            className={`center-viewer-btn${!showRenderedMd && selStart > 0 ? " is-accent" : ""}`}
            onClick={() => onQuoteFile(`\`${displayRef}\``)}
            title="引用到对话输入框"
          >
            <MessageSquareQuote size={12.5} />
            <span>{quoteLabel}</span>
          </button>

          <button
            type="button"
            className={`center-viewer-btn${copied ? " is-copied" : ""}`}
            onClick={handleCopyPath}
            title="复制路径"
          >
            {copied ? <Check size={12.5} /> : <Copy size={12.5} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
        </div>
      </div>

      <div className={`center-viewer-body${showRenderedMd ? " is-doc" : ""}`}>
        {loading ? (
          <div className="md-file-modal-state">正在读取文件…</div>
        ) : error ? (
          <div className="md-file-modal-state is-error">无法预览文件：{error}</div>
        ) : data?.isImage && data.rawUrl ? (
          <div className="center-viewer-img-wrap">
            <img src={data.rawUrl} alt={data.name} className="center-viewer-img" />
          </div>
        ) : data?.isBinary ? (
          <div className="md-file-modal-state">二进制文件，不支持文本预览</div>
        ) : showRenderedMd ? (
          <div className="center-viewer-doc">
            <MarkdownContent
              content={data?.content ?? ""}
              topicId={topicId}
              agents={agents}
              onOpenFile={onOpenFile}
            />
            {data?.truncated && (
              <div className="md-file-truncated">
                已截取第 {data.startLine}–{data.endLine} 行（共 {data.totalLines} 行）
              </div>
            )}
          </div>
        ) : (
          <div className={`md-file-lines${softWrap ? " is-wrap" : ""}`}>
            {lines.map((htmlLine, idx) => {
              const lineNo = startLine + idx;
              const isSelected = selStart > 0 && lineNo >= selStart && lineNo <= selEnd;
              const isFocusTarget = lineNo === (data?.focusStart ?? 0);
              return (
                <div
                  key={lineNo}
                  ref={isFocusTarget ? focusRowRef : undefined}
                  className={`md-file-line${isSelected ? " is-focus" : ""}`}
                >
                  <button
                    type="button"
                    className="md-file-ln is-selectable"
                    title="点击选中行（Shift 连选多行）"
                    onClick={(e) => handleLineClick(lineNo, e.shiftKey)}
                  >
                    {lineNo}
                  </button>
                  <span
                    className="md-file-code hljs"
                    dangerouslySetInnerHTML={{ __html: htmlLine }}
                  />
                </div>
              );
            })}
            {data?.truncated && (
              <div className="md-file-truncated">
                已截取第 {data.startLine}–{data.endLine} 行（共 {data.totalLines} 行）
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

interface DiffTabContentProps {
  topicId: string;
  tab: Extract<CenterTab, { kind: "diff" }>;
  softWrap: boolean;
  onToggleWrap: () => void;
  onOpenFile: (fileRef: string) => void;
  onQuoteFile: (refText: string) => void;
}

function DiffTabContent({
  topicId,
  tab,
  softWrap,
  onToggleWrap,
  onOpenFile,
  onQuoteFile,
}: DiffTabContentProps) {
  const [data, setData] = useState<GitDiffResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    setData(null);

    void api
      .getTopicGitDiff(topicId, tab.repoPath, tab.relPath)
      .then((res) => {
        if (!cancelled) setData(res);
      })
      .catch((e) => {
        if (!cancelled) setError(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [topicId, tab.repoPath, tab.relPath]);

  const parsed = useMemo(() => parseUnifiedDiff(data?.diff ?? ""), [data?.diff]);
  const stats = useMemo(() => {
    let add = 0;
    let del = 0;
    for (const line of parsed) {
      if (line.kind === "add") add += 1;
      else if (line.kind === "del") del += 1;
    }
    return { add, del };
  }, [parsed]);

  const handleCopyPath = () => {
    void navigator.clipboard?.writeText(tab.relPath);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  return (
    <div className="center-viewer">
      <div className="center-viewer-bar">
        <div className="center-viewer-meta">
          <FileDiff size={13.5} style={{ color: "var(--ink-3)", flexShrink: 0 }} />
          <span className="center-viewer-path" title={data?.fullPath || tab.relPath}>
            {tab.relPath}
          </span>
          <span className={`git-status-badge is-${tab.status.toLowerCase()}`}>{tab.status}</span>
          {(stats.add > 0 || stats.del > 0) && (
            <span className="git-diff-stat">
              {stats.add > 0 && <span className="is-add">+{stats.add}</span>}
              {stats.del > 0 && <span className="is-del">-{stats.del}</span>}
            </span>
          )}
        </div>

        <div className="center-viewer-actions">
          <button
            type="button"
            className={`center-viewer-icon-btn${softWrap ? " is-active" : ""}`}
            onClick={onToggleWrap}
            title={softWrap ? "关闭自动换行" : "开启自动换行"}
            aria-label={softWrap ? "关闭自动换行" : "开启自动换行"}
            aria-pressed={softWrap}
          >
            <WrapText size={13.5} />
          </button>

          {tab.status !== "D" && data?.fullPath && (
            <button
              type="button"
              className="center-viewer-btn"
              onClick={() => onOpenFile(data.fullPath)}
              title="查看完整文件"
            >
              <FileText size={12.5} />
              <span>完整文件</span>
            </button>
          )}

          <button
            type="button"
            className="center-viewer-btn"
            onClick={() => onQuoteFile(`\`${tab.repoName}/${tab.relPath}\``)}
            title="引用路径到对话输入框"
          >
            <MessageSquareQuote size={12.5} />
            <span>引用</span>
          </button>

          <button
            type="button"
            className={`center-viewer-btn${copied ? " is-copied" : ""}`}
            onClick={handleCopyPath}
            title="复制路径"
          >
            {copied ? <Check size={12.5} /> : <Copy size={12.5} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
        </div>
      </div>

      <div className="center-viewer-body">
        {loading ? (
          <div className="md-file-modal-state">正在读取更改…</div>
        ) : error ? (
          <div className="md-file-modal-state is-error">无法读取 diff：{error}</div>
        ) : data?.isBinary ? (
          <div className="md-file-modal-state">二进制文件更改，不支持文本 diff 预览</div>
        ) : parsed.length === 0 ? (
          <div className="md-file-modal-state">无文本内容差异</div>
        ) : (
          <div className={`git-diff-lines${softWrap ? " is-wrap" : ""}`}>
            {parsed.map((line, i) => (
              <div key={i} className={`git-diff-line is-${line.kind}`}>
                <span className="git-diff-ln">{line.oldLine}</span>
                <span className="git-diff-ln">{line.newLine}</span>
                <span className="git-diff-code">{line.text || " "}</span>
              </div>
            ))}
            {data?.truncated && (
              <div className="md-file-truncated">差异内容超过 256 KB，已截断显示</div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
