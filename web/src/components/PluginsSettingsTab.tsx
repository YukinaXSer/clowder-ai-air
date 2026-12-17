import {
  AlertTriangle,
  ArrowUp,
  Check,
  ChevronDown,
  Download,
  FolderOpen,
  Puzzle,
  RefreshCw,
  Trash2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  api,
  type PluginInfo,
  type PluginUpdateCheckItem,
} from "../lib/api";
import "./PluginsSettingsTab.css";

interface PluginsSettingsTabProps {
  onClose: () => void;
  onChanged?: () => void;
}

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

  useEffect(() => {
    void loadList();
  }, [loadList]);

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
        <span>插件</span>
        <div className="plg-head-right">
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

        {notice && (
          <div className={`plg-notice ${notice.kind === "err" ? "is-err" : "is-ok"}`} role="status">
            {notice.kind === "err" ? <AlertTriangle size={13} /> : <Check size={13} />}
            <span>{notice.text}</span>
          </div>
        )}

        {loading ? (
          <div className="plg-empty">加载中…</div>
        ) : plugins.length === 0 ? (
          <div className="plg-empty">
            <Puzzle size={22} />
            <div className="plg-empty-title">尚未安装外部插件</div>
            <div className="plg-empty-sub">
              外部 CLI 插件（如 iCode、CodeAgent、Relay）可直接从 Git 仓库一键安装，支持声明式 ACP 配置与任意语言 Hook。
            </div>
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
      </div>
    </div>
  );
}
