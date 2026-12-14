import { Check, Copy, FileDiff, FileText, MessageSquareQuote, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { api, type GitDiffResult } from "../lib/api";

interface GitDiffModalProps {
  topicId: string;
  repoPath: string;
  repoName: string;
  relPath: string;
  status: string;
  onOpenFullFile?: (fullPath: string) => void;
  onQuoteFile?: (refText: string) => void;
  onClose: () => void;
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
      out.push({
        kind: "add",
        oldLine: "",
        newLine: String(newNo++),
        text: line,
      });
    } else if (line.startsWith("-")) {
      out.push({
        kind: "del",
        oldLine: String(oldNo++),
        newLine: "",
        text: line,
      });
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

export function GitDiffModal({
  topicId,
  repoPath,
  repoName,
  relPath,
  status,
  onOpenFullFile,
  onQuoteFile,
  onClose,
}: GitDiffModalProps) {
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
      .getTopicGitDiff(topicId, repoPath, relPath)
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
  }, [topicId, repoPath, relPath]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const parsed = useMemo(() => parseUnifiedDiff(data?.diff ?? ""), [data?.diff]);

  const handleCopyPath = () => {
    void navigator.clipboard?.writeText(relPath);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  return (
    <div className="md-lightbox-backdrop" onClick={onClose}>
      <div className="md-file-modal" onClick={(e) => e.stopPropagation()}>
        <div className="md-lightbox-bar">
          <div className="md-file-modal-title">
            <FileDiff size={14} style={{ color: "var(--ink-3)", flexShrink: 0 }} />
            <span className="md-file-modal-path" title={data?.fullPath || relPath}>
              {relPath}
            </span>
            <span className={`git-status-badge is-${status.toLowerCase()}`}>{status}</span>
          </div>
          <div className="md-lightbox-controls">
            {onOpenFullFile && status !== "D" && data?.fullPath && (
              <button
                type="button"
                className="md-head-btn"
                onClick={() => onOpenFullFile(data.fullPath)}
                title="查看完整文件"
              >
                <FileText size={12} />
                <span>完整文件</span>
              </button>
            )}
            {onQuoteFile && (
              <button
                type="button"
                className="md-head-btn"
                onClick={() => {
                  onQuoteFile(`\`${repoName}/${relPath}\``);
                  onClose();
                }}
                title="引用路径到输入框"
              >
                <MessageSquareQuote size={12} />
                <span>引用</span>
              </button>
            )}
            <button
              type="button"
              className={`md-head-btn${copied ? " is-copied" : ""}`}
              onClick={handleCopyPath}
              title="复制路径"
            >
              {copied ? <Check size={12} /> : <Copy size={12} />}
              <span>{copied ? "已复制" : "复制"}</span>
            </button>
            <button
              type="button"
              className="md-head-btn"
              onClick={onClose}
              title="关闭 (Esc)"
            >
              <X size={14} />
            </button>
          </div>
        </div>

        <div className="md-file-modal-body">
          {loading ? (
            <div className="md-file-modal-state">正在读取更改…</div>
          ) : error ? (
            <div className="md-file-modal-state is-error">无法读取 diff：{error}</div>
          ) : data?.isBinary ? (
            <div className="md-file-modal-state">二进制文件更改，不支持文本 diff 预览</div>
          ) : parsed.length === 0 ? (
            <div className="md-file-modal-state">无文本内容差异</div>
          ) : (
            <div className="git-diff-lines">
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
    </div>
  );
}
