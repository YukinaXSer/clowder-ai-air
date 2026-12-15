import {
  ArrowDown,
  ArrowUp,
  CheckCircle2,
  Eye,
  EyeOff,
  Globe,
  GripVertical,
  Plus,
  Search,
  Trash2,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type WebSearchAPIItem,
  type WebSearchConfig,
  type WebSearchStatus,
  type WebSearchTestResult,
} from "../lib/api";
import { AgentBrandIcon } from "./LibraryAgentIcons";
import "./WebSearchConfigModal.css";

interface VendorMeta {
  vendor: string;
  name: string;
  kind: string;
  hint: string;
  needsURL?: boolean;
  placeholder: string;
  monogram?: string;
}

const CUSTOM_VENDORS: VendorMeta[] = [
  {
    vendor: "searxng",
    name: "SearXNG",
    kind: "自建 URL",
    hint: "自托管隐私元搜索引擎",
    needsURL: true,
    placeholder: "https://searx.example.com",
    monogram: "S",
  },
  {
    vendor: "tavily",
    name: "Tavily",
    kind: "API Key",
    hint: "面向 Agent 优化的结构化检索",
    placeholder: "tvly-...",
    monogram: "T",
  },
  {
    vendor: "brave",
    name: "Brave Search",
    kind: "API Key",
    hint: "独立索引、低延迟网页检索",
    placeholder: "BSA...",
    monogram: "B",
  },
  {
    vendor: "exa",
    name: "Exa",
    kind: "API Key",
    hint: "语义神经搜索，适合技术文章",
    placeholder: "输入 Exa API Key",
    monogram: "E",
  },
  {
    vendor: "jina",
    name: "Jina Search",
    kind: "API Key",
    hint: "原生返回干净 Markdown 正文",
    placeholder: "jina_...",
    monogram: "J",
  },
];

interface ResolvedSource {
  id: string;
  vendor: string;
  name: string;
  kind: string;
  hint: string;
  detail: string;
  detailOk: boolean;
  enabled: boolean;
  builtin: boolean;
  apiItem?: WebSearchAPIItem;
}

export function normalizeSourceOrder(cfg: WebSearchConfig): string[] {
  const apiIds = (cfg.apis ?? []).map((a, idx) => a.id || `api:${a.vendor}-${idx + 1}`);
  const valid = new Set<string>(["codex", "context", "you", ...apiIds]);
  const defaults = ["codex", ...apiIds, "context", "you"];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const id of cfg.order ?? []) {
    if (valid.has(id) && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  for (const id of defaults) {
    if (!seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

export function resolveWebSearchSources(
  cfg: WebSearchConfig,
  status: WebSearchStatus | null,
): ResolvedSource[] {
  const apis = (cfg.apis ?? []).map((a, idx) => ({
    ...a,
    id: a.id || `api:${a.vendor}-${idx + 1}`,
  }));
  const apiById = new Map(apis.map((a) => [a.id!, a]));
  const order = normalizeSourceOrder({ ...cfg, apis });

  return order
    .map((id): ResolvedSource | null => {
      if (id === "codex") {
        const detected = Boolean(status?.codexDetected);
        return {
          id: "codex",
          vendor: "codex",
          name: "Codex 订阅",
          kind: "免 Key",
          hint: "复用本机 ~/.codex/auth.json 登录态（零 token 消耗、不扣模型额度）",
          detail: detected
            ? status?.codexAccount || "已检测到本机登录态"
            : "未检测到 ~/.codex/auth.json",
          detailOk: detected,
          enabled: cfg.codexEnabled,
          builtin: true,
        };
      }
      if (id === "context") {
        return {
          id: "context",
          vendor: "context",
          name: "Context.dev",
          kind: "兜底",
          hint: "免 Key 公共检索接口，高优先级源不可用时自动降级",
          detail: "公共免 Key 接口",
          detailOk: false,
          enabled: cfg.contextDevEnabled,
          builtin: true,
        };
      }
      if (id === "you") {
        return {
          id: "you",
          vendor: "you",
          name: "You.com",
          kind: "兜底",
          hint: "免 Key 免费网页摘要引擎，自动降级兜底",
          detail: "免费摘要引擎",
          detailOk: false,
          enabled: cfg.youFreeEnabled,
          builtin: true,
        };
      }
      const item = apiById.get(id);
      if (!item) return null;
      const meta = CUSTOM_VENDORS.find((v) => v.vendor === item.vendor);
      const isURL = item.vendor === "searxng";
      const rawVal = isURL ? item.url || "" : item.key || "";
      return {
        id: item.id!,
        vendor: item.vendor,
        name: meta?.name || item.vendor,
        kind: meta?.kind || "API",
        hint: meta?.hint || "自定义搜索 API 源",
        detail: rawVal ? (isURL ? rawVal : maskSecret(rawVal)) : "未填写凭证",
        detailOk: Boolean(rawVal),
        enabled: !item.off,
        builtin: false,
        apiItem: item,
      };
    })
    .filter((x): x is ResolvedSource => x !== null);
}

function maskSecret(v: string): string {
  const s = v.trim();
  if (s.length <= 8) return "••••••••";
  return `${s.slice(0, 4)}••••${s.slice(-4)}`;
}

function formatHostPath(rawUrl: string): string {
  try {
    const u = new URL(rawUrl);
    const p = u.pathname === "/" ? "" : u.pathname;
    const combined = u.host + p;
    return combined.length > 34 ? `${combined.slice(0, 32)}…` : combined;
  } catch {
    return rawUrl;
  }
}

function SourceBadge({ vendor }: { vendor: string }) {
  if (vendor === "codex") {
    return (
      <span className="ws-badge is-brand">
        <AgentBrandIcon id="codex" name="Codex" size={16} />
      </span>
    );
  }
  const meta = CUSTOM_VENDORS.find((v) => v.vendor === vendor);
  if (meta?.monogram) {
    return <span className="ws-badge">{meta.monogram}</span>;
  }
  return (
    <span className="ws-badge">
      <Globe size={13} />
    </span>
  );
}

interface WebSearchConfigModalProps {
  open: boolean;
  status: WebSearchStatus | null;
  config: WebSearchConfig;
  saving: boolean;
  onSaveConfig: (next: WebSearchConfig) => Promise<void>;
  onClose: () => void;
}

export function WebSearchConfigModal({
  open,
  status,
  config,
  saving,
  onSaveConfig,
  onClose,
}: WebSearchConfigModalProps) {
  const [view, setView] = useState<string>("test"); // "test" | "add" | source.id
  const [testQuery, setTestQuery] = useState("Go 1.24 release");
  const [testBusy, setTestBusy] = useState(false);
  const [testResult, setTestResult] = useState<WebSearchTestResult | null>(null);
  const [testError, setTestError] = useState<string | null>(null);

  // Per-source single connectivity test state
  const [singleTestBusy, setSingleTestBusy] = useState(false);
  const [singleTestRes, setSingleTestRes] = useState<{
    id: string;
    ok: boolean;
    text: string;
  } | null>(null);

  // Add new custom source form state
  const [newVendor, setNewVendor] = useState("searxng");
  const [newValue, setNewValue] = useState("");
  const [addError, setAddError] = useState<string | null>(null);

  // Edit existing custom source credential draft
  const [editDraft, setEditDraft] = useState("");
  const [showSecret, setShowSecret] = useState(false);

  // Pointer drag-and-drop reorder state
  const listRef = useRef<HTMLDivElement | null>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dropTargetIndex, setDropTargetIndex] = useState<number | null>(null);
  const dragStateRef = useRef<{
    id: string;
    fromIndex: number;
    toIndex: number;
  } | null>(null);

  const sources = useMemo(() => resolveWebSearchSources(config, status), [config, status]);
  const enabledSources = useMemo(() => sources.filter((s) => s.enabled), [sources]);
  const selectedSource = useMemo(
    () => (view !== "test" && view !== "add" ? sources.find((s) => s.id === view) ?? null : null),
    [sources, view],
  );

  // Sync credential edit input when switching selected source
  useEffect(() => {
    setShowSecret(false);
    setSingleTestRes(null);
    if (selectedSource && !selectedSource.builtin && selectedSource.apiItem) {
      const isURL = selectedSource.vendor === "searxng";
      setEditDraft(isURL ? selectedSource.apiItem.url || "" : selectedSource.apiItem.key || "");
    } else {
      setEditDraft("");
    }
  }, [selectedSource?.id]);

  // If selected source was deleted externally, fall back to test view
  useEffect(() => {
    if (view !== "test" && view !== "add" && !sources.some((s) => s.id === view)) {
      setView("test");
    }
  }, [sources, view]);

  // ESC to close
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  const commitOrder = (nextOrder: string[]) => {
    void onSaveConfig({
      ...config,
      order: nextOrder,
    });
  };

  const moveSource = (id: string, delta: number) => {
    const order = sources.map((s) => s.id);
    const idx = order.indexOf(id);
    const to = idx + delta;
    if (idx < 0 || to < 0 || to >= order.length) return;
    const next = [...order];
    const [moved] = next.splice(idx, 1);
    next.splice(to, 0, moved);
    commitOrder(next);
  };

  const handleStartDrag = (e: React.PointerEvent, id: string, fromIndex: number) => {
    e.preventDefault();
    e.stopPropagation();
    dragStateRef.current = { id, fromIndex, toIndex: fromIndex };
    setDraggingId(id);
    setDropTargetIndex(fromIndex);

    const onMove = (ev: PointerEvent) => {
      const container = listRef.current;
      const cur = dragStateRef.current;
      if (!container || !cur) return;
      const rows = Array.from(container.querySelectorAll<HTMLElement>("[data-ws-row-id]"));
      let target = rows.length - 1;
      for (let i = 0; i < rows.length; i++) {
        const rect = rows[i].getBoundingClientRect();
        const mid = rect.top + rect.height / 2;
        if (ev.clientY < mid) {
          target = i;
          break;
        }
      }
      if (target !== cur.toIndex) {
        cur.toIndex = target;
        setDropTargetIndex(target);
      }
    };

    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      const cur = dragStateRef.current;
      dragStateRef.current = null;
      setDraggingId(null);
      setDropTargetIndex(null);
      if (cur && cur.fromIndex !== cur.toIndex) {
        const order = sources.map((s) => s.id);
        const [moved] = order.splice(cur.fromIndex, 1);
        order.splice(cur.toIndex, 0, moved);
        commitOrder(order);
      }
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  const handleToggleSource = (src: ResolvedSource) => {
    if (src.id === "codex") {
      void onSaveConfig({ ...config, codexEnabled: !config.codexEnabled });
      return;
    }
    if (src.id === "context") {
      void onSaveConfig({ ...config, contextDevEnabled: !config.contextDevEnabled });
      return;
    }
    if (src.id === "you") {
      void onSaveConfig({ ...config, youFreeEnabled: !config.youFreeEnabled });
      return;
    }
    const nextApis = (config.apis ?? []).map((a, idx) => {
      const aid = a.id || `api:${a.vendor}-${idx + 1}`;
      return aid === src.id ? { ...a, id: aid, off: !a.off } : { ...a, id: aid };
    });
    void onSaveConfig({ ...config, apis: nextApis });
  };

  const handleSaveCustomCredential = (src: ResolvedSource) => {
    if (src.builtin) return;
    const isURL = src.vendor === "searxng";
    const val = editDraft.trim();
    const nextApis = (config.apis ?? []).map((a, idx) => {
      const aid = a.id || `api:${a.vendor}-${idx + 1}`;
      if (aid !== src.id) return { ...a, id: aid };
      return isURL ? { ...a, id: aid, url: val } : { ...a, id: aid, key: val };
    });
    void onSaveConfig({ ...config, apis: nextApis });
  };

  const handleDeleteCustomSource = (src: ResolvedSource) => {
    if (src.builtin) return;
    const nextApis = (config.apis ?? [])
      .map((a, idx) => ({ ...a, id: a.id || `api:${a.vendor}-${idx + 1}` }))
      .filter((a) => a.id !== src.id);
    const nextOrder = normalizeSourceOrder(config).filter((id) => id !== src.id);
    setView("test");
    void onSaveConfig({ ...config, apis: nextApis, order: nextOrder });
  };

  const handleAddCustomSource = async () => {
    const meta = CUSTOM_VENDORS.find((v) => v.vendor === newVendor);
    const val = newValue.trim();
    if (!val) {
      setAddError(meta?.needsURL ? "请填写实例 URL" : "请填写 API Key");
      return;
    }
    if (meta?.needsURL && !/^https?:\/\//i.test(val)) {
      setAddError("URL 需要以 http:// 或 https:// 开头");
      return;
    }
    setAddError(null);

    const existingIds = new Set(sources.map((s) => s.id));
    let seq = 1;
    let newId = `api:${newVendor}-${seq}`;
    while (existingIds.has(newId)) {
      seq++;
      newId = `api:${newVendor}-${seq}`;
    }

    const newItem: WebSearchAPIItem = meta?.needsURL
      ? { id: newId, vendor: newVendor, url: val, off: false }
      : { id: newId, vendor: newVendor, key: val, off: false };

    const existingApis = (config.apis ?? []).map((a, idx) => ({
      ...a,
      id: a.id || `api:${a.vendor}-${idx + 1}`,
    }));
    const currentOrder = normalizeSourceOrder({ ...config, apis: existingApis });
    // Insert right before keyless fallbacks (context/you) so custom APIs take effect naturally
    const fbIdx = currentOrder.findIndex((id) => id === "context" || id === "you");
    const nextOrder = [...currentOrder];
    if (fbIdx >= 0) {
      nextOrder.splice(fbIdx, 0, newId);
    } else {
      nextOrder.push(newId);
    }

    setNewValue("");
    setView(newId);
    await onSaveConfig({
      ...config,
      apis: [...existingApis, newItem],
      order: nextOrder,
    });
  };

  const handleRunChainTest = async () => {
    setTestBusy(true);
    setTestError(null);
    try {
      const res = await api.testWebSearch(testQuery.trim() || "Go 1.24 release", 3);
      setTestResult(res);
    } catch (e) {
      setTestResult(null);
      setTestError(e instanceof Error ? e.message : String(e));
    } finally {
      setTestBusy(false);
    }
  };

  const handleRunSingleTest = async (src: ResolvedSource) => {
    setSingleTestBusy(true);
    setSingleTestRes(null);
    try {
      const res = await api.testWebSearch(testQuery.trim() || "Go 1.24 release", 3, src.id);
      const topHit = res.results[0]?.title ? ` · ${res.results[0].title}` : "";
      setSingleTestRes({
        id: src.id,
        ok: true,
        text: `连通正常 · ${res.elapsedMs}ms · 返回 ${res.results.length} 条${topHit}`,
      });
    } catch (e) {
      setSingleTestRes({
        id: src.id,
        ok: false,
        text: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setSingleTestBusy(false);
    }
  };

  if (!open) return null;

  const baseCounts = [3, 5, 8, 10];
  const curCount = config.defaultCount || 5;
  const countChoices = baseCounts.includes(curCount)
    ? baseCounts
    : [...baseCounts, curCount].sort((a, b) => a - b);

  const primaryLabel = status?.ready ? status.activeBackend : "";
  const chosenAddVendor =
    CUSTOM_VENDORS.find((v) => v.vendor === newVendor) ?? CUSTOM_VENDORS[0];

  const selectedIndex = selectedSource
    ? sources.findIndex((s) => s.id === selectedSource.id)
    : -1;
  const credDirty =
    selectedSource && !selectedSource.builtin && selectedSource.apiItem
      ? editDraft.trim() !==
        (selectedSource.vendor === "searxng"
          ? selectedSource.apiItem.url || ""
          : selectedSource.apiItem.key || "")
      : false;

  return (
    <div className="lib-modal-scrim" onClick={onClose}>
      <div
        className="lib-modal ws-modal"
        role="dialog"
        aria-modal="true"
        aria-label="Clowder Web Search 配置"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="ws-modal-head">
          <div className="ws-modal-head-left">
            <Search size={15} className="ws-head-ic" />
            <span className="lib-modal-title">Clowder Web Search 配置</span>
            {primaryLabel ? (
              <span className="lib-tag is-green">主源 · {primaryLabel}</span>
            ) : (
              <span className="lib-tag is-warn">未启用源</span>
            )}
          </div>
          <div className="ws-modal-head-right">
            <span className="ws-count-label">默认条数</span>
            <div className="lib-tabs ws-seg" role="radiogroup" aria-label="默认返回条数">
              {countChoices.map((n) => (
                <button
                  key={n}
                  type="button"
                  role="radio"
                  aria-checked={curCount === n}
                  className={`lib-tab ws-seg-btn${curCount === n ? " is-active" : ""}`}
                  disabled={saving}
                  onClick={() => {
                    if (curCount === n) return;
                    void onSaveConfig({ ...config, defaultCount: n });
                  }}
                >
                  {n}
                </button>
              ))}
            </div>
            <button
              type="button"
              className="lib-icon-btn"
              onClick={onClose}
              aria-label="关闭"
            >
              <X size={15} />
            </button>
          </div>
        </div>

        <div className="ws-sheet-body">
          {/* Left Master Pane: Pinned test entry + draggable source list + pinned add button */}
          <aside className="ws-nav">
            <div className="ws-nav-top">
              <button
                type="button"
                className={`ws-nav-item${view === "test" ? " is-active" : ""}`}
                onClick={() => setView("test")}
              >
                <span className="ws-badge">
                  <Search size={12} />
                </span>
                <div className="ws-nav-txt">
                  <span className="ws-nav-name">全链路现场试搜</span>
                  <span className="ws-nav-sub">实时验证降级命中与耗时</span>
                </div>
              </button>
            </div>

            <div className="ws-nav-list" ref={listRef}>
              <div className="ws-nav-kicker">
                <span>搜索源 · 拖把手调序</span>
                <span>{sources.length}</span>
              </div>
              {sources.map((src, idx) => {
                const isDragging = draggingId === src.id;
                const showInsertBefore =
                  draggingId !== null &&
                  dropTargetIndex === idx &&
                  dragStateRef.current !== null &&
                  dragStateRef.current.fromIndex > idx;
                const showInsertAfter =
                  draggingId !== null &&
                  dropTargetIndex === idx &&
                  dragStateRef.current !== null &&
                  dragStateRef.current.fromIndex < idx;

                return (
                  <div
                    key={src.id}
                    data-ws-row-id={src.id}
                    className={`ws-nav-row${view === src.id ? " is-active" : ""}${!src.enabled ? " is-off" : ""}${isDragging ? " is-dragging" : ""}${showInsertBefore ? " is-drop-before" : ""}${showInsertAfter ? " is-drop-after" : ""}`}
                    onClick={() => setView(src.id)}
                  >
                    <span
                      className="ws-drag-handle"
                      role="button"
                      tabIndex={-1}
                      title="按住拖动调整优先级"
                      aria-label={`拖动调整 ${src.name} 顺序`}
                      onPointerDown={(e) => handleStartDrag(e, src.id, idx)}
                      onClick={(e) => e.stopPropagation()}
                    >
                      <GripVertical size={13} />
                    </span>
                    <span className="ws-nav-idx">{String(idx + 1).padStart(2, "0")}</span>
                    <SourceBadge vendor={src.vendor} />
                    <div className="ws-nav-txt">
                      <span className="ws-nav-name">{src.name}</span>
                      <span className={`ws-nav-sub${src.detailOk ? " is-ok" : ""}`}>
                        {src.detail}
                      </span>
                    </div>
                    <span className={`ws-nav-dot${src.enabled ? "" : " is-off"}`} />
                  </div>
                );
              })}
            </div>

            <div className="ws-nav-foot">
              <button
                type="button"
                className={`ws-nav-add${view === "add" ? " is-active" : ""}`}
                onClick={() => {
                  setAddError(null);
                  setView("add");
                }}
              >
                <Plus size={13} />
                <span>添加搜索源</span>
              </button>
            </div>
          </aside>

          {/* Right Detail Pane */}
          <div className="ws-main">
            {view === "test" && (
              <>
                <div className="ws-pane-head">
                  <span className="ws-pane-title">全链路现场试搜</span>
                  {enabledSources.length > 0 ? (
                    <span className="lib-tag is-green">
                      首跳：{primaryLabel || enabledSources[0].name}
                    </span>
                  ) : (
                    <span className="lib-tag is-warn">无启用源</span>
                  )}
                </div>
                <div className="ws-chain-line">
                  调用顺序：
                  {enabledSources.length > 0
                    ? enabledSources.map((s) => s.name).join(" → ")
                    : "暂无启用的搜索引擎"}
                </div>

                <div className="ws-test-bar">
                  <input
                    className="lib-input"
                    style={{ flex: 1 }}
                    value={testQuery}
                    onChange={(e) => setTestQuery(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !testBusy) {
                        void handleRunChainTest();
                      }
                    }}
                    placeholder="输入关键词测试整条降级链路…"
                  />
                  <button
                    type="button"
                    className="lib-btn is-primary"
                    disabled={testBusy}
                    onClick={() => void handleRunChainTest()}
                  >
                    {testBusy ? "搜索中…" : "测试搜索"}
                  </button>
                </div>

                {testError && (
                  <div className="lib-warn-box" style={{ color: "var(--danger)" }}>
                    {testError}
                  </div>
                )}

                {testResult ? (
                  <div className="ws-flat-results">
                    <div className="ws-flat-meta">
                      <span>
                        命中 <b>{testResult.source}</b> · {testResult.elapsedMs}ms · 返回{" "}
                        {testResult.results.length} 条
                      </span>
                    </div>
                    {testResult.results.map((hit, idx) => (
                      <a
                        key={idx}
                        href={hit.url}
                        target="_blank"
                        rel="noreferrer"
                        className="ws-flat-hit"
                      >
                        <span className="ws-flat-left">
                          <span className="ws-flat-idx">{idx + 1}</span>
                          <span className="ws-flat-title">{hit.title}</span>
                        </span>
                        <span className="ws-flat-host">{formatHostPath(hit.url)}</span>
                      </a>
                    ))}
                  </div>
                ) : (
                  !testError && (
                    <div className="ws-empty-hint">
                      点击「测试搜索」或按回车，实时验证当前降级顺序、命中引擎与响应耗时。
                    </div>
                  )
                )}
              </>
            )}

            {view === "add" && (
              <>
                <div className="ws-pane-head">
                  <span className="ws-pane-title">添加新搜索源</span>
                  <span className="lib-aside">支持自建 SearXNG 与多厂商 API</span>
                </div>

                <div className="ws-vendor-grid">
                  {CUSTOM_VENDORS.map((v) => (
                    <button
                      key={v.vendor}
                      type="button"
                      className={`ws-vendor-pick${newVendor === v.vendor ? " is-sel" : ""}`}
                      onClick={() => {
                        setNewVendor(v.vendor);
                        setAddError(null);
                      }}
                    >
                      <div className="ws-vendor-pick-top">
                        <span className="ws-badge">{v.monogram}</span>
                        <b>{v.name}</b>
                      </div>
                      <span>{v.hint}</span>
                    </button>
                  ))}
                </div>

                <div className="lib-field">
                  <label>
                    {chosenAddVendor.needsURL
                      ? `${chosenAddVendor.name} 实例地址（URL）`
                      : `${chosenAddVendor.name} API Key`}
                  </label>
                  <input
                    className="lib-input is-mono-input"
                    value={newValue}
                    onChange={(e) => {
                      setNewValue(e.target.value);
                      if (addError) setAddError(null);
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !saving) {
                        void handleAddCustomSource();
                      }
                    }}
                    placeholder={chosenAddVendor.placeholder}
                    autoFocus
                  />
                </div>

                {addError && (
                  <div className="lib-warn-box" style={{ color: "var(--danger)" }}>
                    {addError}
                  </div>
                )}

                <div className="ws-pane-foot">
                  <span className="lib-aside">添加后自动排在免 Key 兜底之前，可随时拖动调序</span>
                  <div className="ws-pane-foot-acts">
                    <button
                      type="button"
                      className="lib-btn is-ghost"
                      onClick={() => setView("test")}
                    >
                      取消
                    </button>
                    <button
                      type="button"
                      className="lib-btn is-primary"
                      disabled={saving}
                      onClick={() => void handleAddCustomSource()}
                    >
                      添加到队列
                    </button>
                  </div>
                </div>
              </>
            )}

            {selectedSource && (
              <>
                <div className="ws-pane-head">
                  <div className="ws-pane-title">
                    <SourceBadge vendor={selectedSource.vendor} />
                    <span>{selectedSource.name}</span>
                    <span className="lib-tag">{selectedSource.kind}</span>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={selectedSource.enabled}
                    aria-label={`开关 ${selectedSource.name}`}
                    className={`lib-switch${selectedSource.enabled ? " is-on" : ""}`}
                    disabled={saving}
                    onClick={() => handleToggleSource(selectedSource)}
                  />
                </div>
                <div className="ws-chain-line">{selectedSource.hint}</div>

                <div className="ws-kv-row">
                  <span className="ws-kv-label">
                    降级优先级（当前第 <b>{selectedIndex + 1}</b> 顺位）
                  </span>
                  <div className="ws-kv-acts">
                    <button
                      type="button"
                      className="lib-btn"
                      disabled={saving || selectedIndex <= 0}
                      onClick={() => moveSource(selectedSource.id, -1)}
                    >
                      <ArrowUp size={12} />
                      <span>提前</span>
                    </button>
                    <button
                      type="button"
                      className="lib-btn"
                      disabled={saving || selectedIndex >= sources.length - 1}
                      onClick={() => moveSource(selectedSource.id, 1)}
                    >
                      <ArrowDown size={12} />
                      <span>靠后</span>
                    </button>
                  </div>
                </div>

                {selectedSource.builtin ? (
                  <div className="ws-kv-row">
                    <span className="ws-kv-label">运行状态</span>
                    <span
                      className="ws-kv-val"
                      style={{ color: selectedSource.detailOk ? "var(--green)" : "var(--ink-3)" }}
                    >
                      {selectedSource.detail}
                    </span>
                  </div>
                ) : (
                  <div className="lib-field" style={{ marginTop: 2 }}>
                    <label>
                      {selectedSource.vendor === "searxng" ? "实例地址（URL）" : "API Key"}
                    </label>
                    <div className="ws-secret-row">
                      <input
                        className="lib-input is-mono-input"
                        style={{ flex: 1 }}
                        type={
                          selectedSource.vendor === "searxng" || showSecret ? "text" : "password"
                        }
                        value={editDraft}
                        onChange={(e) => setEditDraft(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" && credDirty && !saving) {
                            handleSaveCustomCredential(selectedSource);
                          }
                        }}
                      />
                      {selectedSource.vendor !== "searxng" && (
                        <button
                          type="button"
                          className="lib-icon-btn"
                          title={showSecret ? "隐藏 Key" : "显示 Key"}
                          onClick={() => setShowSecret((v) => !v)}
                        >
                          {showSecret ? <EyeOff size={14} /> : <Eye size={14} />}
                        </button>
                      )}
                      {credDirty && (
                        <button
                          type="button"
                          className="lib-btn is-primary"
                          disabled={saving}
                          onClick={() => handleSaveCustomCredential(selectedSource)}
                        >
                          保存
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {singleTestRes && singleTestRes.id === selectedSource.id && (
                  <div
                    className={`ws-single-res${singleTestRes.ok ? " is-ok" : " is-err"}`}
                  >
                    {singleTestRes.ok && <CheckCircle2 size={14} style={{ flexShrink: 0 }} />}
                    <span>{singleTestRes.text}</span>
                  </div>
                )}

                <div className="ws-pane-foot">
                  {selectedSource.builtin ? (
                    <span className="lib-aside">内置免 Key 源 · 可随时开关或拖动调序</span>
                  ) : (
                    <button
                      type="button"
                      className="lib-btn is-ghost is-danger"
                      disabled={saving}
                      onClick={() => handleDeleteCustomSource(selectedSource)}
                    >
                      <Trash2 size={13} />
                      <span>移除此搜索源</span>
                    </button>
                  )}
                  <button
                    type="button"
                    className="lib-btn"
                    disabled={singleTestBusy || credDirty}
                    title={credDirty ? "请先保存凭证修改" : "仅向此源发一次测试请求"}
                    onClick={() => void handleRunSingleTest(selectedSource)}
                  >
                    {singleTestBusy ? "测试中…" : "测试此源连通性"}
                  </button>
                </div>
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
