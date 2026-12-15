import { Check, Code2, Copy, Download, Eye, Maximize2, Minus, Plus, RotateCcw, X } from "lucide-react";
import { memo, useEffect, useId, useRef, useState } from "react";

interface MermaidBlockProps {
  code: string;
  streaming?: boolean;
}

let mermaidPromise: Promise<typeof import("mermaid")> | null = null;
function loadMermaid() {
  if (!mermaidPromise) {
    mermaidPromise = import("mermaid");
  }
  return mermaidPromise;
}

function getResolvedTheme(): "dark" | "light" {
  if (typeof document === "undefined") return "light";
  return document.documentElement.dataset.theme === "dark" ? "dark" : "light";
}

export const MermaidBlock = memo(function MermaidBlock({ code, streaming = false }: MermaidBlockProps) {
  const reactId = useId().replace(/[^a-zA-Z0-9]/g, "");
  const [mode, setMode] = useState<"preview" | "source">("preview");
  const [svg, setSvg] = useState<string>("");
  const [error, setError] = useState<string | null>(null);
  const [theme, setTheme] = useState<"dark" | "light">(getResolvedTheme);
  const [copied, setCopied] = useState(false);
  const [zoomOpen, setZoomOpen] = useState(false);
  const [zoomScale, setZoomScale] = useState(1);
  const renderCountRef = useRef(0);

  // Sync with live light/dark theme changes.
  useEffect(() => {
    const observer = new MutationObserver(() => {
      setTheme(getResolvedTheme());
    });
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    if (streaming || !code.trim()) return;
    let cancelled = false;
    const seq = ++renderCountRef.current;

    void (async () => {
      try {
        const mod = await loadMermaid();
        const mermaid = mod.default;
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: "strict",
          theme: theme === "dark" ? "dark" : "neutral",
          fontFamily:
            '"Noto Sans SC Variable", "Noto Sans SC", -apple-system, BlinkMacSystemFont, sans-serif',
          themeVariables:
            theme === "dark"
              ? {
                  background: "transparent",
                  primaryColor: "#262c36",
                  primaryTextColor: "#ecebe6",
                  primaryBorderColor: "#3f4958",
                  lineColor: "#8b949e",
                  secondaryColor: "#242422",
                  tertiaryColor: "#1e1e1d",
                }
              : {
                  background: "transparent",
                  primaryColor: "#f3f6fb",
                  primaryTextColor: "#1f1e1b",
                  primaryBorderColor: "#c8d5e8",
                  lineColor: "#6e6c66",
                  secondaryColor: "#f7f7f5",
                  tertiaryColor: "#fbfbfa",
                },
        });
        const id = `clowder-mmd-${reactId}-${seq}`;
        const result = await mermaid.render(id, code.trim());
        if (!cancelled) {
          setSvg(result.svg);
          setError(null);
        }
      } catch (e) {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : String(e));
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [code, streaming, theme, reactId]);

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

  const handleDownloadSvg = () => {
    if (!svg) return;
    const blob = new Blob([svg], { type: "image/svg+xml;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "diagram.svg";
    a.click();
    URL.revokeObjectURL(url);
  };

  const showingPreview = !streaming && mode === "preview" && Boolean(svg) && !error;

  return (
    <div className="md-rich-block">
      <div className="md-block-head">
        <span className="md-block-lang">
          Mermaid{streaming ? " · 生成中…" : error ? " · 源码回退" : ""}
        </span>
        <div className="md-block-actions">
          {!streaming && svg && (
            <>
              <button
                type="button"
                className={`md-head-btn${mode === "preview" ? " is-active" : ""}`}
                onClick={() => setMode((m) => (m === "preview" ? "source" : "preview"))}
                title={mode === "preview" ? "查看源码" : "查看图表"}
              >
                {mode === "preview" ? <Code2 size={12} /> : <Eye size={12} />}
                <span>{mode === "preview" ? "源码" : "图表"}</span>
              </button>
              <button
                type="button"
                className="md-head-btn"
                onClick={() => {
                  setZoomScale(1);
                  setZoomOpen(true);
                }}
                title="全屏放大"
              >
                <Maximize2 size={12} />
              </button>
              <button
                type="button"
                className="md-head-btn"
                onClick={handleDownloadSvg}
                title="导出 SVG"
              >
                <Download size={12} />
              </button>
            </>
          )}
          <button
            type="button"
            className={`md-head-btn${copied ? " is-copied" : ""}`}
            onClick={handleCopy}
            title={copied ? "已复制" : "复制源码"}
          >
            {copied ? <Check size={12} /> : <Copy size={12} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
        </div>
      </div>

      {showingPreview ? (
        <div
          className="md-mermaid-canvas"
          // Mermaid runs with securityLevel: "strict"
          dangerouslySetInnerHTML={{ __html: svg }}
        />
      ) : (
        <pre className="md-code-pre">
          <code>{code}</code>
        </pre>
      )}

      {error && !streaming && mode === "preview" && (
        <div className="md-block-warn">图表语法暂无法解析，已显示源码</div>
      )}

      {zoomOpen && svg && (
        <div className="md-lightbox-backdrop" onClick={() => setZoomOpen(false)}>
          <div className="md-lightbox-panel" onClick={(e) => e.stopPropagation()}>
            <div className="md-lightbox-bar">
              <span className="md-lightbox-title">Mermaid 图表</span>
              <div className="md-lightbox-controls">
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={() => setZoomScale((s) => Math.max(0.4, Number((s - 0.2).toFixed(2))))}
                  title="缩小"
                >
                  <Minus size={13} />
                </button>
                <span className="md-zoom-pct">{Math.round(zoomScale * 100)}%</span>
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={() => setZoomScale((s) => Math.min(3, Number((s + 0.2).toFixed(2))))}
                  title="放大"
                >
                  <Plus size={13} />
                </button>
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={() => setZoomScale(1)}
                  title="重置缩放"
                >
                  <RotateCcw size={13} />
                </button>
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={handleDownloadSvg}
                  title="导出 SVG"
                >
                  <Download size={13} />
                  <span>导出</span>
                </button>
                <button
                  type="button"
                  className="md-head-btn"
                  onClick={() => setZoomOpen(false)}
                  title="关闭 (Esc)"
                >
                  <X size={14} />
                </button>
              </div>
            </div>
            <div className="md-lightbox-stage">
              <div
                className="md-mermaid-zoom-inner"
                style={{ transform: `scale(${zoomScale})` }}
                dangerouslySetInnerHTML={{ __html: svg }}
              />
            </div>
          </div>
        </div>
      )}
    </div>
  );
});
