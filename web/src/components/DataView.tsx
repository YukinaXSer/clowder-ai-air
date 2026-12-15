import {
  ChevronDown,
  ChevronUp,
  Copy,
  Database,
  Eye,
  RefreshCw,
  Search,
  Table2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type CommonsCell,
  type CommonsColumn,
  type CommonsOverview,
  type CommonsRow,
  type CommonsRowDetail,
  type CommonsRowsPage,
} from "../lib/api";
import { MarkdownContent } from "./markdown/MarkdownContent";
import "./DataView.css";

const PAGE_SIZE = 50;

interface DataViewProps {
  refreshRevision: number;
  justUpdated: boolean;
  onTableCountChange?: (count: number) => void;
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes >= 10240 ? 0 : 1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function formatUpdatedTime(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const now = new Date();
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameDay) return `今天 ${hh}:${mm}`;
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${m}-${day} ${hh}:${mm}`;
}

function tildePath(p?: string): string {
  if (!p) return "";
  return p.replace(/^\/Users\/[^/]+(?=\/|$)/, "~").replace(/^\/home\/[^/]+(?=\/|$)/, "~");
}

function tryParseJson(v: unknown): string | null {
  if (typeof v !== "string") return null;
  const s = v.trim();
  if (s.length < 2) return null;
  if (!(s.startsWith("{") && s.endsWith("}")) && !(s.startsWith("[") && s.endsWith("]"))) {
    return null;
  }
  try {
    return JSON.stringify(JSON.parse(s), null, 2);
  } catch {
    return null;
  }
}

function looksLikeMarkdown(v: unknown): boolean {
  if (typeof v !== "string") return false;
  if (v.length < 32) return false;
  return (
    /(^|\n)#{1,6}\s+/.test(v) ||
    /(^|\n)[-*]\s+/.test(v) ||
    /```/.test(v) ||
    /\*\*[^*\n]+\*\*/.test(v) ||
    /`[^`\n]+`/.test(v)
  );
}

function renderGridCell(cell: CommonsCell | undefined) {
  if (!cell || (!cell.isBlob && (cell.value === null || cell.value === undefined))) {
    return <span className="data-cell-null">NULL</span>;
  }
  if (cell.isBlob) {
    return <span className="data-cell-blob">BLOB · {formatBytes(cell.blobBytes ?? 0)}</span>;
  }
  if (typeof cell.value === "number") {
    return <span className="data-cell-num">{String(cell.value)}</span>;
  }
  const str = String(cell.value);
  const trimmed = str.trim();
  const isJsonLike =
    (trimmed.startsWith("{") && trimmed.endsWith("}")) ||
    (trimmed.startsWith("[") && trimmed.endsWith("]"));
  if (isJsonLike) {
    return (
      <span className="data-cell-json">
        {str}
        {cell.truncated && <span className="data-cell-trunc">…</span>}
      </span>
    );
  }
  return (
    <>
      {str}
      {cell.truncated && <span className="data-cell-trunc">…</span>}
    </>
  );
}

export function DataView({
  refreshRevision,
  justUpdated,
  onTableCountChange,
}: DataViewProps) {
  const [overview, setOverview] = useState<CommonsOverview | null>(null);
  const [overviewLoading, setOverviewLoading] = useState(true);
  const [overviewErr, setOverviewErr] = useState<string | null>(null);

  const [selectedTable, setSelectedTable] = useState<string>("");
  const [tableFilter, setTableFilter] = useState("");
  const [mode, setMode] = useState<"data" | "schema">("data");

  const [searchInput, setSearchInput] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [sortCol, setSortCol] = useState<string>("");
  const [sortDir, setSortDir] = useState<"asc" | "desc">("asc");
  const [offset, setOffset] = useState(0);

  const [rowsPage, setRowsPage] = useState<CommonsRowsPage | null>(null);
  const [rowsLoading, setRowsLoading] = useState(false);
  const [rowsErr, setRowsErr] = useState<string | null>(null);

  const [selectedRowKey, setSelectedRowKey] = useState<string | null>(null);
  const [rowDetail, setRowDetail] = useState<CommonsRowDetail | null>(null);
  const [rowDetailLoading, setRowDetailLoading] = useState(false);

  const [rawMdFields, setRawMdFields] = useState<Record<string, boolean>>({});
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [manualSpinning, setManualSpinning] = useState(false);
  const [localUpdatedLabel, setLocalUpdatedLabel] = useState<string | null>(null);

  const copyTimerRef = useRef<number | null>(null);
  const labelTimerRef = useRef<number | null>(null);
  const rowsReqSeqRef = useRef(0);
  const detailReqSeqRef = useRef(0);

  // Debounce row search query
  useEffect(() => {
    const id = window.setTimeout(() => {
      setDebouncedQuery(searchInput.trim());
      setOffset(0);
    }, 220);
    return () => window.clearTimeout(id);
  }, [searchInput]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      if (labelTimerRef.current !== null) window.clearTimeout(labelTimerRef.current);
    };
  }, []);

  // Esc closes right inspector dock
  useEffect(() => {
    if (!selectedRowKey) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setSelectedRowKey(null);
        setRowDetail(null);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [selectedRowKey]);

  const flashLabel = useCallback((text: string) => {
    setLocalUpdatedLabel(text);
    if (labelTimerRef.current !== null) window.clearTimeout(labelTimerRef.current);
    labelTimerRef.current = window.setTimeout(() => {
      setLocalUpdatedLabel(null);
    }, 2400);
  }, []);

  const loadOverview = useCallback(
    async (silent = false) => {
      if (!silent) setOverviewLoading(true);
      try {
        const res = await api.getCommonsOverview();
        setOverview(res);
        setOverviewErr(null);
        onTableCountChange?.(res.tables.length);
        setSelectedTable((curr) => {
          if (curr && res.tables.some((t) => t.name === curr)) return curr;
          return res.tables[0]?.name ?? "";
        });
      } catch (e) {
        setOverviewErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (!silent) setOverviewLoading(false);
      }
    },
    [onTableCountChange],
  );

  const loadRows = useCallback(
    async (tableName: string, silent = false) => {
      if (!tableName) {
        setRowsPage(null);
        return;
      }
      const seq = ++rowsReqSeqRef.current;
      if (!silent) setRowsLoading(true);
      try {
        const page = await api.getCommonsTableRows(tableName, {
          q: debouncedQuery || undefined,
          sort: sortCol || undefined,
          dir: sortCol ? sortDir : undefined,
          limit: PAGE_SIZE,
          offset,
        });
        if (seq !== rowsReqSeqRef.current) return;
        setRowsPage(page);
        setRowsErr(null);
      } catch (e) {
        if (seq !== rowsReqSeqRef.current) return;
        setRowsErr(e instanceof Error ? e.message : String(e));
      } finally {
        if (!silent && seq === rowsReqSeqRef.current) setRowsLoading(false);
      }
    },
    [debouncedQuery, sortCol, sortDir, offset],
  );

  // Initial overview fetch
  useEffect(() => {
    void loadOverview(false);
  }, [loadOverview]);

  // Fetch rows whenever table / query / sort / pagination changes
  useEffect(() => {
    if (!selectedTable || mode !== "data") return;
    void loadRows(selectedTable, false);
  }, [selectedTable, mode, loadRows]);

  // React to SSE auto-refresh ticks without flickering or resetting user state
  const prevRevRef = useRef(refreshRevision);
  useEffect(() => {
    if (refreshRevision === prevRevRef.current) return;
    prevRevRef.current = refreshRevision;
    void loadOverview(true);
    if (selectedTable && mode === "data") {
      void loadRows(selectedTable, true);
    }
    flashLabel("刚更新");
  }, [refreshRevision, loadOverview, loadRows, selectedTable, mode, flashLabel]);

  const activeTableSummary = useMemo(
    () => overview?.tables.find((t) => t.name === selectedTable) ?? null,
    [overview, selectedTable],
  );

  const selectedRowFromPage: CommonsRow | null = useMemo(() => {
    if (!selectedRowKey || !rowsPage) return null;
    return rowsPage.rows.find((r) => r.rowKey === selectedRowKey) ?? null;
  }, [selectedRowKey, rowsPage]);

  // Fetch untruncated full row when inspector opens on a rowid table (also refreshes on SSE)
  useEffect(() => {
    if (!selectedRowKey || !selectedTable || !rowsPage?.hasRowId || mode !== "data") {
      setRowDetail(null);
      setRowDetailLoading(false);
      return;
    }
    if (!/^-?\d+$/.test(selectedRowKey)) {
      setRowDetail(null);
      return;
    }
    const seq = ++detailReqSeqRef.current;
    setRowDetailLoading(true);
    api
      .getCommonsTableRow(selectedTable, selectedRowKey)
      .then((detail) => {
        if (seq !== detailReqSeqRef.current) return;
        setRowDetail(detail);
      })
      .catch(() => {
        if (seq !== detailReqSeqRef.current) return;
        // Fall back to page row values if row disappeared or failed
        setRowDetail(null);
      })
      .finally(() => {
        if (seq === detailReqSeqRef.current) setRowDetailLoading(false);
      });
  }, [selectedRowKey, selectedTable, rowsPage?.hasRowId, mode, refreshRevision]);

  const handleSelectTable = (name: string) => {
    if (name === selectedTable) return;
    setSelectedTable(name);
    setSearchInput("");
    setDebouncedQuery("");
    setSortCol("");
    setSortDir("asc");
    setOffset(0);
    setSelectedRowKey(null);
    setRowDetail(null);
    setRowsErr(null);
  };

  const handleSort = (colName: string) => {
    if (sortCol === colName) {
      setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortCol(colName);
      setSortDir("asc");
    }
    setOffset(0);
  };

  const handleCopy = (key: string, text: string) => {
    navigator.clipboard?.writeText(text).catch(() => {});
    setCopiedKey(key);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => {
      setCopiedKey((curr) => (curr === key ? null : curr));
    }, 1200);
  };

  const handleManualRefresh = async () => {
    setManualSpinning(true);
    try {
      await loadOverview(true);
      if (selectedTable && mode === "data") {
        await loadRows(selectedTable, true);
      }
      flashLabel("已同步最新");
    } finally {
      window.setTimeout(() => setManualSpinning(false), 320);
    }
  };

  const { filteredTables, filteredViews } = useMemo(() => {
    const list = overview?.tables ?? [];
    const q = tableFilter.trim().toLowerCase();
    const matched = q ? list.filter((t) => t.name.toLowerCase().includes(q)) : list;
    return {
      filteredTables: matched.filter((t) => t.type === "table"),
      filteredViews: matched.filter((t) => t.type === "view"),
    };
  }, [overview, tableFilter]);

  const livePillText = localUpdatedLabel ?? (justUpdated ? "刚更新" : "自动同步中");
  const livePillActive = Boolean(localUpdatedLabel || justUpdated);

  // Loading first load
  if (overviewLoading && !overview) {
    return (
      <div className="data-island">
        <div className="data-topbar">
          <div className="data-topbar-left">
            <span className="data-title">数据</span>
            <span className="data-meta">正在读取共享 SQLite…</span>
          </div>
        </div>
      </div>
    );
  }

  // Error loading overview
  if (overviewErr && !overview) {
    return (
      <div className="data-island">
        <div className="data-topbar">
          <div className="data-topbar-left">
            <span className="data-title">数据</span>
          </div>
          <div className="data-topbar-right">
            <button
              type="button"
              className="icon-btn"
              title="重试"
              onClick={() => void loadOverview(false)}
            >
              <RefreshCw size={14} />
            </button>
          </div>
        </div>
        <div className="data-error-banner">读取共享库失败：{overviewErr}</div>
      </div>
    );
  }

  // Empty state: workspace.db does not exist yet or has 0 user tables/views
  if (!overview || !overview.exists || overview.tables.length === 0) {
    const displayPath = tildePath(overview?.path) || "~/.clowder-v2/clowder.db.commons/workspace.db";
    return (
      <div className="data-island">
        <div className="data-topbar">
          <div className="data-topbar-left">
            <span className="data-title">数据</span>
            <span className="data-meta">共享 SQLite · 只读</span>
          </div>
          <div className="data-topbar-right">
            <span
              className={`data-live-pill${livePillActive ? " is-updated" : ""}`}
              title="自动监听共享库文件变化"
            >
              <span className="data-live-dot" />
              <span>{livePillText}</span>
            </span>
            <button
              type="button"
              className={`icon-btn data-refresh-btn${manualSpinning ? " is-spinning" : ""}`}
              title="立即刷新"
              aria-label="立即刷新"
              onClick={() => void handleManualRefresh()}
            >
              <RefreshCw size={14} />
            </button>
          </div>
        </div>
        <div className="data-empty-state">
          <div className="data-empty-icon">
            <Database size={20} strokeWidth={1.8} />
          </div>
          <h3 className="data-empty-title">猫猫们还没有写入共享数据</h3>
          <p className="data-empty-desc">
            这是所有项目与成员共用的空白 SQLite 空间。只要有成员通过{" "}
            <code>clowder db</code> 建表或写入记录，这里会自动同步出现。
          </p>
          <button
            type="button"
            className="data-empty-path"
            title="点击复制数据库文件路径"
            onClick={() => handleCopy("db-path", overview?.path || displayPath)}
          >
            <span>{displayPath}</span>
            <Copy size={12} />
            {copiedKey === "db-path" && <span style={{ color: "var(--green)" }}>已复制</span>}
          </button>
        </div>
      </div>
    );
  }

  // Inspector data source: prefer full rowDetail when loaded, fall back to page row
  const inspectorOpen = mode === "data" && Boolean(selectedRowKey && (rowDetail || selectedRowFromPage));
  const inspectorCols: CommonsColumn[] =
    rowDetail?.columns ?? rowsPage?.columns ?? activeTableSummary?.columns ?? [];
  const inspectorCells: CommonsCell[] = rowDetail?.cells ?? selectedRowFromPage?.cells ?? [];
  const inspectorHeaderId = (() => {
    const firstVal = inspectorCells[0]?.value;
    if (firstVal !== null && firstVal !== undefined && String(firstVal).length <= 32) {
      return `#${String(firstVal)}`;
    }
    return selectedRowKey ? `#${selectedRowKey}` : "";
  })();

  const totalRows = rowsPage?.totalRows ?? 0;
  const currentPage = Math.floor(offset / PAGE_SIZE) + 1;
  const totalPages = Math.max(1, Math.ceil(totalRows / PAGE_SIZE));
  const rangeStart = totalRows === 0 ? 0 : offset + 1;
  const rangeEnd = Math.min(offset + (rowsPage?.rows.length ?? 0), totalRows);

  return (
    <div className="data-island">
      <div className="data-layout">
        {/* Left Rail: Tables & Views */}
        <aside className="data-rail" aria-label="数据表列表">
          <div className="data-rail-head">
            <span className="data-title">数据表</span>
            <span className="data-meta">{overview.tables.length} 项</span>
          </div>

          <div className="data-rail-search">
            <div className="data-search-box">
              <Search size={13} />
              <input
                value={tableFilter}
                onChange={(e) => setTableFilter(e.target.value)}
                placeholder="筛选表名..."
                aria-label="筛选表名"
              />
              {tableFilter && (
                <button
                  type="button"
                  className="data-search-clear"
                  title="清空"
                  onClick={() => setTableFilter("")}
                >
                  <X size={11} />
                </button>
              )}
            </div>
          </div>

          <div className="data-rail-list">
            {filteredTables.length > 0 && (
              <>
                <div className="data-group-label">
                  <span>表</span>
                  <span>{filteredTables.length}</span>
                </div>
                {filteredTables.map((t) => (
                  <button
                    key={t.name}
                    type="button"
                    className={`data-table-item${t.name === selectedTable ? " is-selected" : ""}`}
                    onClick={() => handleSelectTable(t.name)}
                    title={t.error ? `${t.name}（读取异常：${t.error}）` : `${t.name}（${t.rowCount} 行）`}
                  >
                    <Table2 size={14} strokeWidth={1.8} />
                    <span className="data-table-name">{t.name}</span>
                    <span className={`data-table-count${t.rowCount < 0 ? " is-err" : ""}`}>
                      {t.rowCount < 0 ? "!" : t.rowCount}
                    </span>
                  </button>
                ))}
              </>
            )}

            {filteredViews.length > 0 && (
              <>
                <div className="data-group-label">
                  <span>视图</span>
                  <span>{filteredViews.length}</span>
                </div>
                {filteredViews.map((t) => (
                  <button
                    key={t.name}
                    type="button"
                    className={`data-table-item${t.name === selectedTable ? " is-selected" : ""}`}
                    onClick={() => handleSelectTable(t.name)}
                    title={t.error ? `${t.name}（视图异常：${t.error}）` : `${t.name}（${t.rowCount} 行）`}
                  >
                    <Eye size={14} strokeWidth={1.8} />
                    <span className="data-table-name">{t.name}</span>
                    <span className={`data-table-count${t.rowCount < 0 ? " is-err" : ""}`}>
                      {t.rowCount < 0 ? "!" : t.rowCount}
                    </span>
                  </button>
                ))}
              </>
            )}

            {filteredTables.length === 0 && filteredViews.length === 0 && (
              <div className="data-rail-empty">无匹配的数据表</div>
            )}
          </div>

          <div className="data-rail-foot" title={overview.path}>
            <span>workspace.db · {formatBytes(overview.sizeBytes)}</span>
            {overview.updatedAt && <span>最近写入 · {formatUpdatedTime(overview.updatedAt)}</span>}
          </div>
        </aside>

        {/* Center: Table Toolbar + Grid / Schema */}
        <section className="data-main" aria-label="数据内容">
          <div className="data-topbar">
            <div className="data-topbar-left">
              <span className="data-title-code" title={selectedTable}>
                {selectedTable}
              </span>
              {!inspectorOpen && activeTableSummary && (
                <span className="data-meta">
                  {activeTableSummary.rowCount >= 0 ? `${activeTableSummary.rowCount} 行` : "异常"} ·{" "}
                  {activeTableSummary.columns.length} 列
                </span>
              )}
              <div className="data-mode-seg" role="tablist" aria-label="视图模式">
                <button
                  type="button"
                  role="tab"
                  aria-selected={mode === "data"}
                  className={mode === "data" ? "is-active" : ""}
                  onClick={() => setMode("data")}
                >
                  数据
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={mode === "schema"}
                  className={mode === "schema" ? "is-active" : ""}
                  onClick={() => setMode("schema")}
                >
                  结构
                </button>
              </div>
            </div>

            <div className="data-topbar-right">
              {mode === "data" && (
                <div className="data-search-box">
                  <Search size={13} />
                  <input
                    value={searchInput}
                    onChange={(e) => setSearchInput(e.target.value)}
                    placeholder="搜本表内容..."
                    aria-label="搜本表内容"
                  />
                  {searchInput && (
                    <button
                      type="button"
                      className="data-search-clear"
                      title="清空搜索"
                      onClick={() => {
                        setSearchInput("");
                        setDebouncedQuery("");
                        setOffset(0);
                      }}
                    >
                      <X size={11} />
                    </button>
                  )}
                </div>
              )}

              <span
                className={`data-live-pill${livePillActive ? " is-updated" : ""}`}
                title="监听 workspace.db 变更自动刷新"
              >
                <span className="data-live-dot" />
                <span>{livePillText}</span>
              </span>

              <button
                type="button"
                className={`icon-btn data-refresh-btn${manualSpinning ? " is-spinning" : ""}`}
                title="立即刷新"
                aria-label="立即刷新"
                onClick={() => void handleManualRefresh()}
              >
                <RefreshCw size={14} />
              </button>
            </div>
          </div>

          {mode === "schema" && activeTableSummary ? (
            <div className="data-schema-wrap">
              <div className="data-schema-head">
                <h4 className="data-schema-title">
                  字段清单（{activeTableSummary.columns.length} 列）
                </h4>
              </div>
              <table className="data-schema-cols">
                <thead>
                  <tr>
                    <th>列名</th>
                    <th>类型</th>
                    <th>主键</th>
                    <th>约束</th>
                    <th>默认值</th>
                  </tr>
                </thead>
                <tbody>
                  {activeTableSummary.columns.map((c) => (
                    <tr key={c.name}>
                      <td>
                        <span className="data-cell-num">{c.name}</span>
                      </td>
                      <td>
                        <span className="data-type-tag">{c.type || "ANY"}</span>
                      </td>
                      <td>
                        {c.pk ? (
                          <span className="data-pk-tag">PK</span>
                        ) : (
                          <span className="data-cell-null">—</span>
                        )}
                      </td>
                      <td>{c.notNull ? "NOT NULL" : <span className="data-cell-null">可空</span>}</td>
                      <td>
                        {c.defaultValue ? (
                          <span className="data-cell-json">{c.defaultValue}</span>
                        ) : (
                          <span className="data-cell-null">—</span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>

              <div className="data-schema-head">
                <h4 className="data-schema-title">建表定义（sqlite_schema）</h4>
                {activeTableSummary.ddl && (
                  <button
                    type="button"
                    className="data-mini-btn"
                    onClick={() => handleCopy(`ddl::${activeTableSummary.name}`, activeTableSummary.ddl)}
                  >
                    {copiedKey === `ddl::${activeTableSummary.name}` ? "已复制" : "复制 SQL"}
                  </button>
                )}
              </div>
              <pre className="data-ddl-block">{activeTableSummary.ddl || "-- 无 DDL 定义"}</pre>
            </div>
          ) : rowsErr ? (
            <div className="data-error-banner">读取表「{selectedTable}」失败：{rowsErr}</div>
          ) : (
            <>
              <div className="data-table-scroll">
                <table className="data-grid">
                  <thead>
                    <tr>
                      {(rowsPage?.columns ?? activeTableSummary?.columns ?? []).map((col) => {
                        const isSorted = sortCol === col.name;
                        return (
                          <th key={col.name} onClick={() => handleSort(col.name)}>
                            <span className="data-th-inner">
                              <span>{col.name}</span>
                              {col.type && <span className="data-th-type">{col.type}</span>}
                              {isSorted &&
                                (sortDir === "asc" ? (
                                  <ChevronUp size={12} />
                                ) : (
                                  <ChevronDown size={12} />
                                ))}
                            </span>
                          </th>
                        );
                      })}
                    </tr>
                  </thead>
                  <tbody>
                    {rowsLoading && !rowsPage ? (
                      <tr>
                        <td
                          colSpan={Math.max(1, activeTableSummary?.columns.length ?? 1)}
                          className="data-table-empty-cell"
                        >
                          正在加载…
                        </td>
                      </tr>
                    ) : !rowsPage || rowsPage.rows.length === 0 ? (
                      <tr>
                        <td
                          colSpan={Math.max(1, rowsPage?.columns.length ?? activeTableSummary?.columns.length ?? 1)}
                          className="data-table-empty-cell"
                        >
                          {debouncedQuery ? `没有匹配「${debouncedQuery}」的记录` : "当前表暂无记录"}
                        </td>
                      </tr>
                    ) : (
                      rowsPage.rows.map((row) => {
                        const isSelected = selectedRowKey === row.rowKey;
                        return (
                          <tr
                            key={row.rowKey}
                            className={`data-row${isSelected ? " is-selected" : ""}`}
                            onClick={() => {
                              if (isSelected) {
                                setSelectedRowKey(null);
                                setRowDetail(null);
                              } else {
                                setSelectedRowKey(row.rowKey);
                              }
                            }}
                          >
                            {rowsPage.columns.map((col, idx) => (
                              <td key={col.name}>{renderGridCell(row.cells[idx])}</td>
                            ))}
                          </tr>
                        );
                      })
                    )}
                  </tbody>
                </table>
              </div>

              <div className="data-footer">
                <span>
                  {totalRows === 0
                    ? "共 0 行"
                    : `显示 ${rangeStart}–${rangeEnd} / 共 ${totalRows} 行`}
                  {debouncedQuery && rowsPage ? `（全表 ${rowsPage.tableRows} 行）` : ""}
                  {" · 只读模式 · 点击行查看完整内容"}
                </span>
                <div className="data-pager">
                  <button
                    type="button"
                    className="data-pager-btn"
                    disabled={offset <= 0}
                    onClick={() => setOffset((o) => Math.max(0, o - PAGE_SIZE))}
                  >
                    上一页
                  </button>
                  <span>
                    {currentPage} / {totalPages}
                  </span>
                  <button
                    type="button"
                    className="data-pager-btn"
                    disabled={offset + PAGE_SIZE >= totalRows}
                    onClick={() => setOffset((o) => o + PAGE_SIZE)}
                  >
                    下一页
                  </button>
                </div>
              </div>
            </>
          )}
        </section>

        {/* Right Inspector Dock: Full Cell Reader (JSON pretty + Markdown render + Copy) */}
        {inspectorOpen && (
          <aside className="data-inspector" aria-label="记录详情">
            <div className="data-inspector-head">
              <span className="data-inspector-title" title={`${selectedTable} ${inspectorHeaderId}`}>
                {selectedTable} · {inspectorHeaderId}
              </span>
              <button
                type="button"
                className="icon-btn"
                title="关闭详情（Esc）"
                aria-label="关闭详情"
                onClick={() => {
                  setSelectedRowKey(null);
                  setRowDetail(null);
                }}
              >
                <X size={15} />
              </button>
            </div>

            <div className="data-inspector-body">
              {rowDetailLoading && !rowDetail && (
                <div className="data-field-note">正在读取完整字段…</div>
              )}
              {inspectorCols.map((col, idx) => {
                const cell = inspectorCells[idx];
                const fieldKey = `${selectedTable}::${selectedRowKey}::${col.name}`;
                if (!cell || (!cell.isBlob && (cell.value === null || cell.value === undefined))) {
                  return (
                    <div key={col.name} className="data-field-block">
                      <div className="data-field-head">
                        <span className="data-field-name">{col.name}</span>
                      </div>
                      <div className="data-field-val">
                        <span className="data-cell-null">NULL</span>
                      </div>
                    </div>
                  );
                }

                if (cell.isBlob) {
                  return (
                    <div key={col.name} className="data-field-block">
                      <div className="data-field-head">
                        <span className="data-field-name">{col.name}</span>
                      </div>
                      <div className="data-field-val">
                        <span className="data-cell-blob">
                          二进制 BLOB · {formatBytes(cell.blobBytes ?? 0)}（只读省略内容）
                        </span>
                      </div>
                    </div>
                  );
                }

                const rawStr = String(cell.value);
                const prettyJson = tryParseJson(rawStr);
                const isMd = !prettyJson && looksLikeMarkdown(rawStr);
                const showRawMd = Boolean(rawMdFields[fieldKey]);

                return (
                  <div key={col.name} className="data-field-block">
                    <div className="data-field-head">
                      <span className="data-field-name">{col.name}</span>
                      <div className="data-field-actions">
                        {isMd && (
                          <button
                            type="button"
                            className={`data-mini-btn${showRawMd ? "" : " is-on"}`}
                            onClick={() =>
                              setRawMdFields((prev) => ({
                                ...prev,
                                [fieldKey]: !prev[fieldKey],
                              }))
                            }
                          >
                            {showRawMd ? "渲染" : "原文"}
                          </button>
                        )}
                        <button
                          type="button"
                          className="data-mini-btn"
                          onClick={() => handleCopy(fieldKey, prettyJson ?? rawStr)}
                        >
                          {copiedKey === fieldKey ? "已复制" : "复制"}
                        </button>
                      </div>
                    </div>

                    {prettyJson ? (
                      <pre className="data-field-pre">{prettyJson}</pre>
                    ) : isMd && !showRawMd ? (
                      <div className="data-field-md">
                        <MarkdownContent content={rawStr} compact />
                      </div>
                    ) : isMd && showRawMd ? (
                      <pre className="data-field-pre">{rawStr}</pre>
                    ) : (
                      <div className="data-field-val">{rawStr}</div>
                    )}

                    {cell.truncated && (
                      <div className="data-field-note">
                        内容超长，已截断展示（原文约 {cell.charCount?.toLocaleString("en-US")} 字符）
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </aside>
        )}
      </div>
    </div>
  );
}
