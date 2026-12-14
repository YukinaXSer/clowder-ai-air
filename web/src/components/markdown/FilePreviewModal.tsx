import hljs from "highlight.js/lib/common";
import { Check, Copy, Download, FileText, MessageSquareQuote, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, type TopicFilePreview } from "../../lib/api";

interface FilePreviewModalProps {
  topicId: string;
  fileRef: string;
  onQuoteFile?: (refText: string) => void;
  onClose: () => void;
}

function highlightLine(line: string, lang: string): string {
  if (!line) return " ";
  try {
    if (lang && lang !== "text" && hljs.getLanguage(lang)) {
      return hljs.highlight(line, { language: lang, ignoreIllegals: true }).value;
    }
  } catch {
    // ignore
  }
  return line
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

export function FilePreviewModal({
  topicId,
  fileRef,
  onQuoteFile,
  onClose,
}: FilePreviewModalProps) {
  const [data, setData] = useState<TopicFilePreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const focusRowRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    setData(null);

    void api
      .getTopicFile(topicId, fileRef)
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
  }, [topicId, fileRef]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  useEffect(() => {
    if (data && focusRowRef.current) {
      focusRowRef.current.scrollIntoView({ block: "center" });
    }
  }, [data]);

  const lines = useMemo(() => {
    if (!data?.content) return [];
    const lang = data.language ?? "text";
    return data.content.split("\n").map((raw) => highlightLine(raw, lang));
  }, [data]);

  const startLine = data?.startLine ?? 1;
  const focusStart = data?.focusStart ?? 0;
  const focusEnd = data?.focusEnd && data.focusEnd >= focusStart ? data.focusEnd : focusStart;

  const displayRef = useMemo(() => {
    if (!data) return fileRef;
    if (focusStart > 0) {
      return focusEnd > focusStart
        ? `${data.relPath}:${focusStart}-${focusEnd}`
        : `${data.relPath}:${focusStart}`;
    }
    return data.relPath;
  }, [data, fileRef, focusStart, focusEnd]);

  const handleCopyPath = () => {
    void navigator.clipboard?.writeText(displayRef);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  return (
    <div className="md-lightbox-backdrop" onClick={onClose}>
      <div className="md-file-modal" onClick={(e) => e.stopPropagation()}>
        <div className="md-lightbox-bar">
          <div className="md-file-modal-title">
            <FileText size={14} style={{ color: "var(--ink-3)", flexShrink: 0 }} />
            <span className="md-file-modal-path" title={data?.path || fileRef}>
              {displayRef}
            </span>
            {data && (
              <span className="md-file-modal-meta">
                {formatBytes(data.size)}
                {data.totalLines ? ` · ${data.totalLines} 行` : ""}
              </span>
            )}
          </div>
          <div className="md-lightbox-controls">
            {onQuoteFile && (
              <button
                type="button"
                className="md-head-btn"
                onClick={() => {
                  onQuoteFile(displayRef);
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
            <div className="md-file-modal-state">正在读取文件…</div>
          ) : error ? (
            <div className="md-file-modal-state is-error">无法预览文件：{error}</div>
          ) : data?.isImage && data.rawUrl ? (
            <div className="md-file-modal-img-wrap">
              <img src={data.rawUrl} alt={data.name} className="md-file-modal-img" />
            </div>
          ) : data?.isBinary ? (
            <div className="md-file-modal-state">二进制文件，不支持文本预览</div>
          ) : (
            <div className="md-file-lines">
              {lines.map((htmlLine, idx) => {
                const lineNo = startLine + idx;
                const isFocus = focusStart > 0 && lineNo >= focusStart && lineNo <= focusEnd;
                return (
                  <div
                    key={lineNo}
                    ref={lineNo === focusStart ? focusRowRef : undefined}
                    className={`md-file-line${isFocus ? " is-focus" : ""}`}
                  >
                    <span className="md-file-ln">{lineNo}</span>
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
    </div>
  );
}

interface ImageLightboxProps {
  src: string;
  alt?: string;
  onClose: () => void;
}

export function ImageLightbox({ src, alt, onClose }: ImageLightboxProps) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const handleCopyImage = async () => {
    try {
      if (typeof ClipboardItem === "undefined" || !navigator.clipboard?.write) return;
      const resp = await fetch(src);
      const blob = await resp.blob();
      const pngBlob =
        blob.type === "image/png"
          ? blob
          : await new Promise<Blob>((resolve, reject) => {
              const img = new Image();
              img.crossOrigin = "anonymous";
              img.onload = () => {
                const canvas = document.createElement("canvas");
                canvas.width = img.naturalWidth;
                canvas.height = img.naturalHeight;
                const ctx = canvas.getContext("2d");
                if (!ctx) {
                  reject(new Error("canvas unavailable"));
                  return;
                }
                ctx.drawImage(img, 0, 0);
                canvas.toBlob((out) => (out ? resolve(out) : reject(new Error("toBlob failed"))), "image/png");
              };
              img.onerror = () => reject(new Error("image load failed"));
              img.src = URL.createObjectURL(blob);
            });
      await navigator.clipboard.write([new ClipboardItem({ "image/png": pngBlob })]);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      // Fallback: copy image URL or name silently ignored if clipboard blocked
    }
  };

  const downloadHref = src.includes("?") ? `${src}&download=1` : `${src}?download=1`;

  return (
    <div className="md-lightbox-backdrop" onClick={onClose}>
      <div className="md-lightbox-panel" onClick={(e) => e.stopPropagation()}>
        <div className="md-lightbox-bar">
          <span className="md-lightbox-title">{alt || "图片预览"}</span>
          <div className="md-lightbox-controls">
            {typeof ClipboardItem !== "undefined" && (
              <button
                type="button"
                className={`md-head-btn${copied ? " is-copied" : ""}`}
                onClick={() => void handleCopyImage()}
                title="复制图片"
              >
                {copied ? <Check size={12} /> : <Copy size={12} />}
                <span>{copied ? "已复制" : "复制"}</span>
              </button>
            )}
            <a
              href={downloadHref}
              download={alt || "image"}
              className="md-head-btn"
              title="下载图片"
            >
              <Download size={12} />
              <span>下载</span>
            </a>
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
        <div className="md-lightbox-stage">
          <img src={src} alt={alt || ""} className="md-lightbox-img" />
        </div>
      </div>
    </div>
  );
}
