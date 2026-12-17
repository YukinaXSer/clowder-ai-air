import {
  AlertTriangle,
  ArrowUp,
  Check,
  ChevronDown,
  Compass,
  Download,
  ExternalLink,
  FolderOpen,
  Puzzle,
  RefreshCw,
  Search,
  Star,
  Terminal,
  Trash2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  api,
  type DiscoveredPlugin,
  type PluginDiscoverResponse,
  type PluginInfo,
  type PluginUpdateCheckItem,
} from "../lib/api";
import "./PluginsSettingsTab.css";

interface PluginsSettingsTabProps {
  onClose: () => void;
  onChanged?: () => void;
}

type PluginsSubView = "installed" | "discover";

function compactSourceLabel(p: PluginInfo): string {
  if (!p.source) return p.sourceType === "manual" ? "本机目录" : p.sourceType;
  const cleaned = p.source
    .replace(/^https?:\/\//i, "")
    .replace(/^git@([^:]+):/i, "$1/")
    .replace(/\.git$/i, "");
  const suffix = p.commit ? `@${p.commit}` : "";
  return `${cleaned}${p.subpath ? ` · ${p.subpath}` : ""}${suffix}`;
}

export function PluginsSettingsTab({ onClose, onChanged }: PluginsSettingsTabProps) {
  const [view, setView] = useState<PluginsSubView>("installed");
  const [plugins, setPlugins] = useState<PluginInfo[]>([]);
  const [pluginsDir, setPluginsDir] = useState("");
  const [loading, setLoading] = useState(true);
  const [sourceInput, setSourceInput] = useState("");
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [subpathInput, setSubpathInput] = useState("");
  const [refInput, setRefInput] = useState("");
  const [installing, setInstalling] = useState(false);
  const [checking, setChecking] = useState(false);
  const [updatingId, setUpdatingId] = useState<string | null>(null);
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [removingId, setRemovingId] = useState<string | null>(null);
  const [updates, setUpdates] = useState<Record<string, PluginUpdateCheckItem>>({});
  const [notice, setNotice] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  // Discover state
  const [discoverData, setDiscoverData] = useState<PluginDiscoverResponse | null>(null);
  const [discoverLoading, setDiscoverLoading] = useState(false);
  const [discoverQuery, setDiscoverQuery] = useState("");
  const [installingDiscoverKey, setInstallingDiscoverKey] = useState<string | null>(null);

  const loadList = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.listPlugins();
      setPlugins(res.plugins ?? []);
      setPluginsDir(res.dir ?? "");
    } catch (e) {
      setNotice({ kind: "err", text: e instanceof Error ? e.message : "加载插件列表失败" });
    } finally {
      setLoading(false);
    }
  }, []);

  const loadDiscover = useCallback(async (opts?: { refresh?: boolean; direct?: boolean }) => {
    setDiscoverLoading(true);
    try {
      const res = await api.discoverPlugins(opts);
      setDiscoverData(res);
    } catch (e) {
      setNotice({ kind: "err", text: e instanceof Error ? e.message : "扫描 GitHub 插件失败" });
    } finally {
      setDiscoverLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  useEffect(() => {
    if (view === "discover" && !discoverData && !discoverLoading) {
      void loadDiscover();
    }
  }, [view, discoverData, discoverLoading, loadDiscover]);

  const installedByID = useMemo(() => {
    const map = new Map<string, PluginInfo>();
    for (const p of plugins) map.set(p.id, p);
    return map;
  }, [plugins]);

  const filteredDiscovered = useMemo(() => {
    const list = discoverData?.plugins ?? [];
    const q = discoverQuery.trim().toLowerCase();
    if (!q) return list;
    return list.filter((p) => {
      const hay = `${p.id} ${p.name} ${p.description ?? ""} ${p.repo} ${p.author ?? ""}`.toLowerCase();
      return hay.includes(q);
    });
  }, [discoverData, discoverQuery]);

  const updatableCount = useMemo(
    () => Object.values(updates).filter((u) => u.updateAvailable).length,
    [updates],
  );

  const handleInstall = async (e: React.FormEvent) => {
    e.preventDefault();
    const src = sourceInput.trim();
    if (!src || installing) return;
    setInstalling(true);
    setNotice(null);
    try {
      const res = await api.installPlugin({
        source: src,
        subpath: subpathInput.trim() || undefined,
        ref: refInput.trim() || undefined,
      });
      setPlugins(res.plugins ?? []);
      setSourceInput("");
      setSubpathInput("");
      setRefInput("");
      const names = (res.installed ?? []).map((p) => `${p.name} (${p.id})`).join("、");
      const skippedNote =
        res.skipped && res.skipped.length > 0 ? `；已跳过：${res.skipped.join("；")}` : "";
      setNotice({ kind: "ok", text: `已安装 ${names || "插件"}${skippedNote}` });
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "安装失败" });
    } finally {
      setInstalling(false);
    }
  };

  const handleInstallDiscovered = async (item: DiscoveredPlugin) => {
    const key = `${item.repo}:${item.id}`;
    if (installingDiscoverKey) return;
    setInstallingDiscoverKey(key);
    setNotice(null);
    try {
      const res = await api.installPlugin({
        source: item.source,
        subpath: item.subpath || undefined,
        only: [item.id],
      });
      setPlugins(res.plugins ?? []);
      setNotice({ kind: "ok", text: `已安装 ${item.name} (${item.id} v${item.version})` });
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "安装失败" });
    } finally {
      setInstallingDiscoverKey(null);
    }
  };

  const handleCheckUpdates = async () => {
    if (checking) return;
    setChecking(true);
    setNotice(null);
    try {
      const res = await api.checkPluginUpdates();
      const map: Record<string, PluginUpdateCheckItem> = {};
      let avail = 0;
      for (const item of res.updates ?? []) {
        map[item.id] = item;
        if (item.updateAvailable) avail++;
      }
      setUpdates(map);
      setNotice({
        kind: "ok",
        text: avail > 0 ? `检测到 ${avail} 个插件有新版本可更新` : "所有已登记插件均已是最新",
      });
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "检查更新失败" });
    } finally {
      setChecking(false);
    }
  };

  const handleUpdateOne = async (id: string) => {
    if (updatingId) return;
    setUpdatingId(id);
    setNotice(null);
    try {
      const res = await api.updatePlugin(id);
      setPlugins(res.plugins ?? []);
      setUpdates((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      setNotice({ kind: "ok", text: `已更新 ${res.plugin.name} 至 v${res.plugin.version}` });
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "更新失败" });
    } finally {
      setUpdatingId(null);
    }
  };

  const handleUpdateAll = async () => {
    if (updatingId) return;
    setUpdatingId("__all__");
    setNotice(null);
    try {
      const res = await api.updateAllPlugins();
      setPlugins(res.plugins ?? []);
      setUpdates({});
      if (res.errors && res.errors.length > 0) {
        setNotice({ kind: "err", text: `部分插件更新失败：${res.errors.join("；")}` });
      } else {
        setNotice({
          kind: "ok",
          text:
            res.updated && res.updated.length > 0
              ? `已更新 ${res.updated.map((p) => p.name).join("、")}`
              : "没有需要更新的插件",
        });
      }
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "批量更新失败" });
    } finally {
      setUpdatingId(null);
    }
  };

  const handleToggle = async (p: PluginInfo) => {
    if (togglingId) return;
    setTogglingId(p.id);
    setNotice(null);
    try {
      const res = await api.togglePlugin(p.id, !p.enabled);
      setPlugins(res.plugins ?? []);
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "切换状态失败" });
    } finally {
      setTogglingId(null);
    }
  };

  const handleRemove = async (p: PluginInfo) => {
    if (removingId) return;
    setRemovingId(p.id);
    setNotice(null);
    try {
      const res = await api.removePlugin(p.id);
      setPlugins(res.plugins ?? []);
      setUpdates((prev) => {
        const next = { ...prev };
        delete next[p.id];
        return next;
      });
      setNotice({ kind: "ok", text: `已卸载 ${p.name}` });
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "卸载失败" });
    } finally {
      setRemovingId(null);
    }
  };

  const handleReload = async () => {
    setNotice(null);
    try {
      const res = await api.reloadPlugins();
      setPlugins(res.plugins ?? []);
      setNotice({ kind: "ok", text: `已热重载 ${res.plugins.length} 个插件` });
      onChanged?.();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "重载失败" });
    }
  };

  return (
    <div className="plg-tab-wrap">
      <div className="settings-head">
        <div className="plg-head-left">
          <span>插件</span>
          <div className="plg-seg" role="tablist" aria-label="插件视图切换">
            <button
              type="button"
              role="tab"
              aria-selected={view === "installed"}
              className={`plg-seg-btn${view === "installed" ? " is-active" : ""}`}
              onClick={() => setView("installed")}
            >
              <span>已安装</span>
              {plugins.length > 0 && <span className="plg-seg-count">{plugins.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={view === "discover"}
              className={`plg-seg-btn${view === "discover" ? " is-active" : ""}`}
              onClick={() => setView("discover")}
            >
              <Compass size={12} />
              <span>发现</span>
            </button>
          </div>
        </div>

        <div className="plg-head-right">
          {view === "installed" ? (
            <>
              {updatableCount > 0 && (
                <button
                  type="button"
                  className="btn primary btn-sm"
                  disabled={updatingId !== null}
                  onClick={() => void handleUpdateAll()}
                >
                  <ArrowUp size={12} />
                  <span>{updatingId === "__all__" ? "更新中…" : `全部更新 (${updatableCount})`}</span>
                </button>
              )}
              <button
                type="button"
                className="btn ghost btn-sm"
                disabled={checking || plugins.length === 0}
                onClick={() => void handleCheckUpdates()}
              >
                <RefreshCw size={12} className={checking ? "cli-spin" : undefined} />
                <span>{checking ? "检查中…" : "检查更新"}</span>
              </button>
              <button
                type="button"
                className="btn ghost btn-sm"
                title="重新扫描本地插件目录并热生效"
                onClick={() => void handleReload()}
              >
                <span>重载</span>
              </button>
            </>
          ) : (
            <button
              type="button"
              className="btn ghost btn-sm"
              disabled={discoverLoading}
              onClick={() => void loadDiscover({ refresh: true })}
            >
              <RefreshCw size={12} className={discoverLoading ? "cli-spin" : undefined} />
              <span>{discoverLoading ? "扫描中…" : "刷新"}</span>
            </button>
          )}
          <button
            type="button"
            className="icon-btn"
            title="关闭"
            aria-label="关闭设置"
            onClick={onClose}
          >
            <X size={16} />
          </button>
        </div>
      </div>

      <div className="plg-body">
        {notice && (
          <div className={`plg-notice ${notice.kind === "err" ? "is-err" : "is-ok"}`} role="status">
            {notice.kind === "err" ? <AlertTriangle size={13} /> : <Check size={13} />}
            <span>{notice.text}</span>
          </div>
        )}

        {view === "installed" ? (
          <>
            <form className="plg-install-box" onSubmit={handleInstall}>
              <div className="plg-install-row">
                <input
                  type="text"
                  className="plg-input"
                  value={sourceInput}
                  onChange={(e) => setSourceInput(e.target.value)}
                  placeholder="Git 仓库地址（如 liu-zhengdong/clowder-plugins）、压缩包 URL 或本地目录"
                  disabled={installing}
                />
                <button
                  type="submit"
                  className="btn primary btn-sm"
                  disabled={installing || !sourceInput.trim()}
                >
                  <Download size={12} />
                  <span>{installing ? "安装中…" : "安装"}</span>
                </button>
              </div>

              <div className="plg-install-foot">
                <button
                  type="button"
                  className="plg-adv-toggle"
                  onClick={() => setShowAdvanced((v) => !v)}
                >
                  <ChevronDown size={12} className={showAdvanced ? "is-open" : undefined} />
                  <span>高级选项（子目录 / 分支）</span>
                </button>
                {pluginsDir && (
                  <span className="plg-dir-hint" title={pluginsDir}>
                    <FolderOpen size={11} />
                    <span>{pluginsDir}</span>
                  </span>
                )}
              </div>

              {showAdvanced && (
                <div className="plg-adv-fields">
                  <input
                    type="text"
                    className="plg-input is-sm"
                    value={subpathInput}
                    onChange={(e) => setSubpathInput(e.target.value)}
                    placeholder="子目录（可选，如 plugins/icode）"
                    disabled={installing}
                  />
                  <input
                    type="text"
                    className="plg-input is-sm"
                    value={refInput}
                    onChange={(e) => setRefInput(e.target.value)}
                    placeholder="分支 / Tag / Commit（可选）"
                    disabled={installing}
                  />
                </div>
              )}
            </form>

            {loading ? (
              <div className="plg-empty">加载中…</div>
            ) : plugins.length === 0 ? (
              <div className="plg-empty">
                <Puzzle size={22} />
                <div className="plg-empty-title">尚未安装外部插件</div>
                <div className="plg-empty-sub">
                  可在上方直接输入 Git 仓库安装，或切到「发现」浏览带{" "}
                  <code>clowder-plugin</code> 标签的社区与官方插件。
                </div>
                <button
                  type="button"
                  className="btn ghost btn-sm"
                  style={{ marginTop: 6 }}
                  onClick={() => setView("discover")}
                >
                  <Compass size={12} />
                  <span>浏览发现页</span>
                </button>
              </div>
            ) : (
              <div className="plg-list">
                {plugins.map((p) => {
                  const upd = updates[p.id];
                  const isBusy =
                    updatingId === p.id ||
                    updatingId === "__all__" ||
                    togglingId === p.id ||
                    removingId === p.id;
                  return (
                    <div key={p.id} className={`plg-row${!p.enabled ? " is-disabled" : ""}`}>
                      <div className="plg-icon-slot">
                        {p.iconUrl ? (
                          <img src={p.iconUrl} alt="" width={22} height={22} draggable={false} />
                        ) : (
                          <span
                            className="plg-icon-fallback"
                            style={{ background: p.color || "#6b6962" }}
                          >
                            {p.name.slice(0, 1).toUpperCase()}
                          </span>
                        )}
                      </div>

                      <div className="plg-main">
                        <div className="plg-title-line">
                          <span className="plg-name">{p.name}</span>
                          <span className="plg-id">{p.id}</span>
                          <span className="plg-ver">v{p.version}</span>
                          <span
                            className={`plg-status-dot is-${p.status}`}
                            title={
                              p.status === "active"
                                ? "已启用"
                                : p.status === "disabled"
                                  ? "已禁用"
                                  : "加载出错"
                            }
                          />
                        </div>
                        {p.description && <div className="plg-desc">{p.description}</div>}
                        <div className="plg-meta">
                          <span className="plg-source" title={p.source || p.dir}>
                            {compactSourceLabel(p)}
                          </span>
                          {p.capabilities && p.capabilities.length > 0 && (
                            <span className="plg-caps">{p.capabilities.join(" · ")}</span>
                          )}
                        </div>
                        {p.error && (
                          <div className="plg-err-line">
                            <AlertTriangle size={12} />
                            <span>{p.error}</span>
                          </div>
                        )}
                        {upd?.error && (
                          <div className="plg-err-line">
                            <AlertTriangle size={12} />
                            <span>更新检查失败：{upd.error}</span>
                          </div>
                        )}
                      </div>

                      <div className="plg-actions">
                        {upd?.updateAvailable && (
                          <button
                            type="button"
                            className="btn primary btn-sm"
                            disabled={isBusy}
                            onClick={() => void handleUpdateOne(p.id)}
                          >
                            <ArrowUp size={12} />
                            <span>{updatingId === p.id ? "更新中…" : "更新"}</span>
                          </button>
                        )}
                        {!upd?.updateAvailable && p.source && (
                          <button
                            type="button"
                            className="btn ghost btn-sm"
                            disabled={isBusy}
                            title="从源重新拉取最新插件版本"
                            onClick={() => void handleUpdateOne(p.id)}
                          >
                            <span>{updatingId === p.id ? "更新中…" : "同步"}</span>
                          </button>
                        )}
                        <button
                          type="button"
                          className={`plg-switch${p.enabled ? " is-on" : ""}`}
                          role="switch"
                          aria-checked={p.enabled}
                          aria-label={p.enabled ? `禁用 ${p.name}` : `启用 ${p.name}`}
                          disabled={isBusy}
                          onClick={() => void handleToggle(p)}
                        >
                          <span className="plg-switch-thumb" />
                        </button>
                        <button
                          type="button"
                          className="icon-btn plg-del-btn"
                          title={`卸载 ${p.name}`}
                          aria-label={`卸载 ${p.name}`}
                          disabled={isBusy}
                          onClick={() => void handleRemove(p)}
                        >
                          <Trash2 size={14} />
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </>
        ) : (
          <>
            <div className="plg-discover-bar">
              <div className="plg-search-wrap">
                <Search size={13} className="plg-search-ic" />
                <input
                  type="text"
                  className="plg-input plg-search-input"
                  value={discoverQuery}
                  onChange={(e) => setDiscoverQuery(e.target.value)}
                  placeholder="搜索插件名称、ID、描述或仓库…"
                />
              </div>
              <div className="plg-discover-hint">
                <span>
                  自动收录 GitHub 上带有 <code>topic:{discoverData?.topic || "clowder-plugin"}</code>{" "}
                  的公开仓库（免手动提交）；社区插件未经审核，安装含 Hook 脚本的插件前请先查看源码。
                </span>
                {discoverData && (
                  <span className="plg-discover-src">
                    {discoverData.source === "catalog"
                      ? "预聚合索引"
                      : discoverData.source === "github"
                        ? "GitHub 实时扫描"
                        : "本地缓存"}
                  </span>
                )}
              </div>
            </div>

            {discoverData?.error && (
              <div className="plg-notice is-err" role="status">
                <AlertTriangle size={13} />
                <span>{discoverData.error}</span>
              </div>
            )}

            {discoverLoading && !discoverData ? (
              <div className="plg-empty">正在扫描 GitHub 仓库…</div>
            ) : filteredDiscovered.length === 0 ? (
              <div className="plg-empty">
                <Compass size={22} />
                <div className="plg-empty-title">
                  {discoverQuery.trim() ? "没有匹配的插件" : "暂未发现外部插件"}
                </div>
                <div className="plg-empty-sub">
                  开发者只需在 GitHub 仓库添加 <code>clowder-plugin</code> topic 并包含{" "}
                  <code>clowder-plugin.json</code>，即可自动出现在此列表。
                </div>
              </div>
            ) : (
              <div className="plg-list">
                {filteredDiscovered.map((item) => {
                  const key = `${item.repo}:${item.id}`;
                  const installedInfo = installedByID.get(item.id);
                  const isInstalled = Boolean(installedInfo || item.installed);
                  const isInstalling = installingDiscoverKey === key;
                  return (
                    <div key={key} className="plg-row">
                      <div className="plg-icon-slot">
                        {item.iconUrl ? (
                          <img src={item.iconUrl} alt="" width={22} height={22} draggable={false} />
                        ) : (
                          <span
                            className="plg-icon-fallback"
                            style={{ background: item.color || "#6b6962" }}
                          >
                            {item.name.slice(0, 1).toUpperCase()}
                          </span>
                        )}
                      </div>

                      <div className="plg-main">
                        <div className="plg-title-line">
                          <span className="plg-name">{item.name}</span>
                          <span className="plg-id">{item.id}</span>
                          <span className="plg-ver">v{item.version}</span>
                          {item.official ? (
                            <span className="plg-tag is-official">官方</span>
                          ) : (
                            <span className="plg-tag">社区</span>
                          )}
                          {item.hasHook && (
                            <span
                              className="plg-tag is-hook"
                              title={`包含可执行 Hook 脚本：${(item.hookActions ?? []).join(", ") || "自定义逻辑"}`}
                            >
                              <Terminal size={10} />
                              <span>Hook</span>
                            </span>
                          )}
                        </div>
                        {item.description && <div className="plg-desc">{item.description}</div>}
                        <div className="plg-meta">
                          <a
                            className="plg-repo-link"
                            href={item.repoUrl}
                            target="_blank"
                            rel="noreferrer"
                          >
                            <span>{item.repo}</span>
                            <ExternalLink size={10} />
                          </a>
                          <span className="plg-stars" title="GitHub Stars">
                            <Star size={10} />
                            <span>{item.stars}</span>
                          </span>
                          {item.capabilities && item.capabilities.length > 0 && (
                            <span className="plg-caps">{item.capabilities.join(" · ")}</span>
                          )}
                        </div>
                      </div>

                      <div className="plg-actions">
                        {isInstalled ? (
                          <span className="plg-installed-pill">
                            <Check size={12} />
                            <span>已安装</span>
                          </span>
                        ) : (
                          <button
                            type="button"
                            className="btn primary btn-sm"
                            disabled={installingDiscoverKey !== null}
                            onClick={() => void handleInstallDiscovered(item)}
                          >
                            <Download size={12} />
                            <span>{isInstalling ? "安装中…" : "安装"}</span>
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
