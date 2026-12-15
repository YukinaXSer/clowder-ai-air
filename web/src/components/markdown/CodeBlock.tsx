import DOMPurify from "dompurify";
import hljs from "highlight.js/lib/common";
import { Check, ChevronDown, ChevronUp, Code2, Copy, Eye, Maximize2, X } from "lucide-react";
import { memo, useEffect, useMemo, useState } from "react";
import { HtmlVisualFrame } from "./HtmlVisualFrame";
import { MermaidBlock } from "./MermaidBlock";

interface CodeBlockProps {
  className?: string;
  meta?: string;
  code: string;
  topicId?: string;
  streaming?: boolean;
  onFillComposer?: (text: string) => void;
  onSendPrompt?: (text: string) => void;
}

const COLLAPSE_LINE_THRESHOLD = 32;

function parseLanguage(className?: string, meta?: string): { lang: string; isPreviewHint: boolean } {
  const m = className?.match(/language-([^\s]+)/);
  const rawLang = (m?.[1] ?? "").toLowerCase();
  const metaLower = (meta ?? "").toLowerCase();
  const isPreviewHint =
    rawLang === "html-preview" ||
    rawLang === "html-interactive" ||
    rawLang === "artifact-html" ||
    ((rawLang === "html" || rawLang === "htm") &&
      /\b(preview|interactive|live|widget|render)\b/.test(metaLower));
  const lang =
    rawLang === "html-preview" || rawLang === "html-interactive" || rawLang === "artifact-html"
      ? "html"
      : rawLang;
  return { lang, isPreviewHint };
}

function highlightCode(code: string, lang: string): string {
  try {
    if (lang && hljs.getLanguage(lang)) {
      return hljs.highlight(code, { language: lang, ignoreIllegals: true }).value;
    }
  } catch {
    // fall through to escaped plain text
  }
  return code
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

function SvgBlock({ code, streaming }: { code: string; streaming?: boolean }) {
  const [mode, setMode] = useState<"preview" | "source">("preview");
  const [copied, setCopied] = useState(false);
  const [zoomOpen, setZoomOpen] = useState(false);

  const sanitizedSvg = useMemo(() => {
    if (streaming || !code.trim()) return "";
    return DOMPurify.sanitize(code, {
      USE_PROFILES: { svg: true, svgFilters: true },
      FORBID_TAGS: ["script", "foreignObject"],
    });
  }, [code, streaming]);

  useEffect(() => {
    if (!zoomOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setZoomOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [zoomOpen]);

  const handleCopy = () => {
    void navigator.clipboard?.writeText(code);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  const showPreview = !streaming && mode === "preview" && Boolean(sanitizedSvg);

  return (
    <div className="md-rich-block">
      <div className="md-block-head">
        <span className="md-block-lang">SVG{streaming ? " · 生成中…" : ""}</span>
        <div className="md-block-actions">
          {!streaming && sanitizedSvg && (
            <>
              <button
                type="button"
                className={`md-head-btn${mode === "preview" ? " is-active" : ""}`}
                onClick={() => setMode((m) => (m === "preview" ? "source" : "preview"))}
              >
                {mode === "preview" ? <Code2 size={12} /> : <Eye size={12} />}
                <span>{mode === "preview" ? "源码" : "预览"}</span>
              </button>
              <button
                type="button"
                className="md-head-btn"
                onClick={() => setZoomOpen(true)}
                title="放大查看"
              >
                <Maximize2 size={12} />
              </button>
            </>
          )}
          <button
            type="button"
            className={`md-head-btn${copied ? " is-copied" : ""}`}
            onClick={handleCopy}
          >
            {copied ? <Check size={12} /> : <Copy size={12} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
        </div>
      </div>

      {showPreview ? (
        <div
          className="md-svg-canvas"
          dangerouslySetInnerHTML={{ __html: sanitizedSvg }}
        />
      ) : (
        <pre className="md-code-pre">
          <code>{code}</code>
        </pre>
      )}

      {zoomOpen && sanitizedSvg && (
        <div className="md-lightbox-backdrop" onClick={() => setZoomOpen(false)}>
          <div className="md-lightbox-panel" onClick={(e) => e.stopPropagation()}>
            <div className="md-lightbox-bar">
              <span className="md-lightbox-title">SVG 预览</span>
              <button
                type="button"
                className="md-head-btn"
                onClick={() => setZoomOpen(false)}
                title="关闭 (Esc)"
              >
                <X size={14} />
              </button>
            </div>
            <div
              className="md-lightbox-stage md-svg-canvas"
              dangerouslySetInnerHTML={{ __html: sanitizedSvg }}
            />
          </div>
        </div>
      )}
    </div>
  );
}

function DiffBlock({ code }: { code: string }) {
  const [copied, setCopied] = useState(false);
  const lines = useMemo(() => code.replace(/\n$/, "").split("\n"), [code]);
  const [expanded, setExpanded] = useState(lines.length <= COLLAPSE_LINE_THRESHOLD);

  const visibleLines = expanded ? lines : lines.slice(0, COLLAPSE_LINE_THRESHOLD);
  const isCollapsible = lines.length > COLLAPSE_LINE_THRESHOLD;

  const handleCopy = () => {
    void navigator.clipboard?.writeText(code);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  return (
    <div className="md-code-block">
      <div className="md-block-head">
        <span className="md-block-lang">diff · {lines.length} 行</span>
        <div className="md-block-actions">
          <button
            type="button"
            className={`md-head-btn${copied ? " is-copied" : ""}`}
            onClick={handleCopy}
          >
            {copied ? <Check size={12} /> : <Copy size={12} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
        </div>
      </div>
      <div className="md-diff-body">
        {visibleLines.map((line, i) => {
          let cls = "md-diff-line";
          if (line.startsWith("+++") || line.startsWith("---")) cls += " is-meta";
          else if (line.startsWith("@@")) cls += " is-hunk";
          else if (line.startsWith("+")) cls += " is-add";
          else if (line.startsWith("-")) cls += " is-del";
          return (
            <div className={cls} key={i}>
              {line || " "}
            </div>
          );
        })}
      </div>
      {isCollapsible && (
        <button
          type="button"
          className="md-code-fold-btn"
          onClick={() => setExpanded((v) => !v)}
        >
          {expanded ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
          <span>{expanded ? "收起代码" : `展开全部 ${lines.length} 行`}</span>
        </button>
      )}
    </div>
  );
}

export const CodeBlock = memo(function CodeBlock({
  className,
  meta,
  code,
  topicId,
  streaming = false,
  onFillComposer,
  onSendPrompt,
}: CodeBlockProps) {
  const { lang, isPreviewHint } = parseLanguage(className, meta);
  const [htmlPreviewMode, setHtmlPreviewMode] = useState<boolean>(isPreviewHint);
  const [copied, setCopied] = useState(false);

  const normalized = code.replace(/\n$/, "");
  const lineCount = useMemo(() => (normalized ? normalized.split("\n").length : 0), [normalized]);
  const [expanded, setExpanded] = useState(lineCount <= COLLAPSE_LINE_THRESHOLD);

  useEffect(() => {
    if (isPreviewHint) setHtmlPreviewMode(true);
  }, [isPreviewHint]);

  if (lang === "mermaid") {
    return <MermaidBlock code={normalized} streaming={streaming} />;
  }

  if (lang === "svg") {
    return <SvgBlock code={normalized} streaming={streaming} />;
  }

  if (lang === "diff" || lang === "patch") {
    return <DiffBlock code={normalized} />;
  }

  const isHtml = lang === "html" || lang === "htm";
  if (isHtml && htmlPreviewMode && !streaming) {
    return (
      <HtmlVisualFrame
        html={normalized}
        topicId={topicId}
        title="HTML 交互预览"
        onFillComposer={onFillComposer}
        onSendPrompt={onSendPrompt}
        onToggleSource={() => setHtmlPreviewMode(false)}
      />
    );
  }

  const highlighted = useMemo(() => highlightCode(normalized, lang), [normalized, lang]);
  const isCollapsible = lineCount > COLLAPSE_LINE_THRESHOLD;

  const handleCopy = () => {
    void navigator.clipboard?.writeText(normalized);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1200);
  };

  return (
    <div className="md-code-block">
      <div className="md-block-head">
        <span className="md-block-lang">
          {lang || "text"}
          {isHtml && isPreviewHint && streaming ? " · 生成交互视图中…" : ""}
        </span>
        <div className="md-block-actions">
          {isHtml && !streaming && (
            <button
              type="button"
              className="md-head-btn"
              onClick={() => setHtmlPreviewMode(true)}
              title="在沙箱中交互预览"
            >
              <Eye size={12} />
              <span>预览</span>
            </button>
          )}
          <button
            type="button"
            className={`md-head-btn${copied ? " is-copied" : ""}`}
            onClick={handleCopy}
          >
            {copied ? <Check size={12} /> : <Copy size={12} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
        </div>
      </div>
      <div className={`md-code-scroll${isCollapsible && !expanded ? " is-collapsed" : ""}`}>
        <pre className="md-code-pre">
          <code
            className={lang ? `hljs language-${lang}` : "hljs"}
            dangerouslySetInnerHTML={{ __html: highlighted }}
          />
        </pre>
      </div>
      {isCollapsible && (
        <button
          type="button"
          className="md-code-fold-btn"
          onClick={() => setExpanded((v) => !v)}
        >
          {expanded ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
          <span>{expanded ? "收起代码" : `展开全部 ${lineCount} 行`}</span>
        </button>
      )}
    </div>
  );
});
