import { Check, Copy, Maximize2, Table2, X } from "lucide-react";
import { memo, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import {
  extractTableFromElement,
  serializeTableMarkdown,
  serializeTableTsv,
} from "./tableSerialize";

interface TableBlockProps {
  children: ReactNode;
}

export const TableBlock = memo(function TableBlock({ children }: TableBlockProps) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const tableRef = useRef<HTMLTableElement>(null);
  const copyTimerRef = useRef<number | null>(null);

  const [scrollState, setScrollState] = useState<{ left: boolean; right: boolean }>({
    left: false,
    right: false,
  });
  const [copiedKind, setCopiedKind] = useState<"md" | "tsv" | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [dims, setDims] = useState<{ cols: number; rows: number }>({ cols: 0, rows: 0 });

  const updateScrollState = useCallback(() => {
    const el = wrapRef.current;
    if (!el) return;
    const left = el.scrollLeft > 2;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
    setScrollState((prev) =>
      prev.left === left && prev.right === right ? prev : { left, right },
    );
  }, []);

  useEffect(() => {
    const wrap = wrapRef.current;
    const tbl = tableRef.current;
    if (!wrap) return;
    updateScrollState();
    const ro = new ResizeObserver(updateScrollState);
    ro.observe(wrap);
    if (tbl) ro.observe(tbl);
    return () => ro.disconnect();
  }, [updateScrollState, children]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (!expanded) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        setExpanded(false);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [expanded]);

  const handleCopy = useCallback((kind: "md" | "tsv") => {
    const tbl = tableRef.current;
    if (!tbl) return;
    const extracted = extractTableFromElement(tbl);
    const text =
      kind === "tsv"
        ? serializeTableTsv(extracted)
        : serializeTableMarkdown(extracted);
    if (!text) return;
    void navigator.clipboard?.writeText(text);
    setCopiedKind(kind);
    if (copyTimerRef.current !== null) {
      window.clearTimeout(copyTimerRef.current);
    }
    copyTimerRef.current = window.setTimeout(() => {
      setCopiedKind(null);
      copyTimerRef.current = null;
    }, 1200);
  }, []);

  const handleOpenExpanded = useCallback(() => {
    const tbl = tableRef.current;
    if (tbl) {
      const extracted = extractTableFromElement(tbl);
      const colCount = Math.max(
        extracted.headers.length,
        ...extracted.rows.map((r) => r.length),
      );
      setDims({ cols: colCount, rows: extracted.rows.length });
    }
    setExpanded(true);
  }, []);

  const outerCls = [
    "md-table-outer",
    scrollState.left ? "is-scroll-left" : "",
    scrollState.right ? "is-scroll-right" : "",
    copiedKind ? "is-copied-visible" : "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <div className={outerCls}>
      <div className="md-table-actions" role="toolbar" aria-label="表格操作">
        <button
          type="button"
          className={`md-head-btn${copiedKind === "md" ? " is-copied" : ""}`}
          onClick={() => handleCopy("md")}
          title="复制为 Markdown"
        >
          {copiedKind === "md" ? <Check size={12} /> : <Copy size={12} />}
          <span>{copiedKind === "md" ? "已复制" : "复制"}</span>
        </button>
        <button
          type="button"
          className="md-head-btn"
          onClick={handleOpenExpanded}
          title="展开看全表"
        >
          <Maximize2 size={12} />
        </button>
      </div>

      <div ref={wrapRef} className="md-table-wrap" onScroll={updateScrollState}>
        <table ref={tableRef}>{children}</table>
      </div>

      {expanded &&
        createPortal(
          <div className="md-lightbox-backdrop" onClick={() => setExpanded(false)}>
            <div
              className="md-lightbox-panel is-table-wide"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="md-lightbox-bar">
                <div className="md-file-modal-title">
                  <Table2 size={14} className="md-table-modal-ico" />
                  <span className="md-lightbox-title">表格预览</span>
                  {dims.cols > 0 && (
                    <span className="md-file-modal-meta">
                      {dims.cols} 列 · {dims.rows} 行
                    </span>
                  )}
                </div>
                <div className="md-lightbox-controls">
                  <button
                    type="button"
                    className={`md-head-btn${copiedKind === "md" ? " is-copied" : ""}`}
                    onClick={() => handleCopy("md")}
                    title="复制为 Markdown"
                  >
                    {copiedKind === "md" ? <Check size={12} /> : <Copy size={12} />}
                    <span>{copiedKind === "md" ? "已复制" : "复制 Markdown"}</span>
                  </button>
                  <button
                    type="button"
                    className={`md-head-btn${copiedKind === "tsv" ? " is-copied" : ""}`}
                    onClick={() => handleCopy("tsv")}
                    title="复制为制表符分隔文本（可直接粘贴至 Excel / Numbers）"
                  >
                    {copiedKind === "tsv" ? <Check size={12} /> : <Copy size={12} />}
                    <span>{copiedKind === "tsv" ? "已复制" : "复制 TSV"}</span>
                  </button>
                  <button
                    type="button"
                    className="md-head-btn"
                    onClick={() => setExpanded(false)}
                    title="关闭 (Esc)"
                  >
                    <X size={14} />
                  </button>
                </div>
              </div>
              <div className="md-table-modal-stage md-root">
                <table>{children}</table>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
});
