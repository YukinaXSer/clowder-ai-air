import {
  Check,
  Copy,
  Download,
  ExternalLink,
  Loader2,
  Plus,
  RefreshCw,
  Trash2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type AccountView,
  type AccountsSnapshot,
  type AdapterAccountCapability,
  type Agent,
  type LoginFlowSnapshot,
} from "../lib/api";
import { AgentAvatar, HarnessGlyph } from "./AgentAvatar";
import "./AccountsSettingsTab.css";

interface AccountsSettingsTabProps {
  agents: Agent[];
  onClose: () => void;
  onAccountsChanged?: () => void;
}

type AddTabMode = "oauth" | "token" | "import";

function fmtResetShort(iso?: string): string {
  if (!iso) return "";
  const diff = new Date(iso).getTime() - Date.now();
  if (Number.isNaN(diff) || diff <= 0) return "即将重置";
  const mins = Math.floor(diff / 60000);
  if (mins < 60) return `${mins}m 后重置`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 48) return `${hrs}h ${mins % 60}m 后重置`;
  const days = Math.floor(hrs / 24);
  return `${days}d ${hrs % 24}h 后重置`;
}

function fmtDateShort(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
}

function fmtSourceLabel(acc: AccountView, label: string): string {
  switch (acc.source) {
    case "live":
      return `本机 ${label}`;
    case "magpie":
      return "Magpie 导入";
    case "setup-token":
      return "setup-token";
    case "api-key":
      return "API Key / 配置";
    case "oauth":
      return "猫咖保险库";
    default:
      return "猫咖保险库";
  }
}

function barTone(pct: number): string {
  if (pct >= 90) return "is-full";
  if (pct >= 70) return "is-warn";
  return "";
}

function tightestUsageSummary(acc: AccountView): string {
  if (acc.lapsed) return "需重登";
  const wins = acc.quota?.windows ?? [];
  if (wins.length === 0) return acc.plan || "已记住";
  const pctWins = wins.filter((w) => !w.display || w.usedPercent > 0);
  if (pctWins.length > 0) {
    let maxPct = 0;
    for (const w of pctWins) {
      if (w.usedPercent > maxPct) maxPct = w.usedPercent;
    }
    return `已用 ${Math.round(maxPct)}%`;
  }
  return wins[0].display || acc.plan || "已记住";
}

function defaultAddModeFor(cap?: AdapterAccountCapability): AddTabMode {
  if (cap?.canOAuthAdd) return "oauth";
  if (cap?.canTokenAdd) return "token";
  return "import";
}

export function AccountsSettingsTab({
  agents,
  onClose,
  onAccountsChanged,
}: AccountsSettingsTabProps) {
  const [snap, setSnap] = useState<AccountsSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [selectedId, setSelectedId] = useState<string>("");
  const [aliasDraft, setAliasDraft] = useState("");
  const [busySwitch, setBusySwitch] = useState(false);
  const [busyRefreshId, setBusyRefreshId] = useState<string>("");
  const [busyRefreshAll, setBusyRefreshAll] = useState(false);
  const [confirmRemoveId, setConfirmRemoveId] = useState<string>("");
  const [notice, setNotice] = useState("");
  const [errMsg, setErrMsg] = useState("");

  // Add account modal state — 100% driven by snap.adapters
  const [addOpen, setAddOpen] = useState(false);
  const [addAdapter, setAddAdapter] = useState<string>("codex");
  const [addMode, setAddMode] = useState<AddTabMode>("oauth");
  const [addAlias, setAddAlias] = useState("");
  const [addMethod, setAddMethod] = useState<string>("");
  const [addToken, setAddToken] = useState("");
  const [addFlow, setAddFlow] = useState<LoginFlowSnapshot | null>(null);
  const [addErr, setAddErr] = useState("");
  const [addBusy, setAddBusy] = useState(false);
  const [copiedKey, setCopiedKey] = useState<"" | "url" | "code">("");
  const [callbackInput, setCallbackInput] = useState("");

  const activeFlowIdRef = useRef("");
  const probedOnceRef = useRef<Set<string>>(new Set());

  const showNotice = useCallback((msg: string) => {
    setNotice(msg);
    setErrMsg("");
  }, []);

  const loadAccounts = useCallback(async () => {
    try {
      const data = await api.listAccounts();
      setSnap(data);
      setSelectedId((prev) => {
        if (prev && data.accounts.some((a) => a.id === prev)) return prev;
        return data.accounts[0]?.id ?? "";
      });
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAccounts();
  }, [loadAccounts]);

  const adapters = snap?.adapters ?? [];
  const accounts = snap?.accounts ?? [];

  const adapterMap = useMemo(() => {
    const m = new Map<string, AdapterAccountCapability>();
    for (const a of adapters) m.set(a.id, a);
    return m;
  }, [adapters]);

  // Left roster shows every supported CLI that is either installed locally or already has saved accounts.
  const visibleGroups = useMemo(() => {
    const withAccounts = new Set(accounts.map((a) => a.adapter));
    const list = adapters.filter(
      (adp) => adp.supported && (adp.installed || withAccounts.has(adp.id)),
    );
    return list.length > 0 ? list : adapters.filter((adp) => adp.supported);
  }, [adapters, accounts]);

  // Add-account picker lists all supported CLIs (installed first, then uninstalled).
  const addableAdapters = useMemo(() => {
    const sup = adapters.filter((a) => a.supported);
    return [...sup].sort((a, b) => Number(b.installed) - Number(a.installed));
  }, [adapters]);

  const selected = useMemo(
    () => accounts.find((a) => a.id === selectedId) ?? accounts[0] ?? null,
    [accounts, selectedId],
  );
  const selectedCap = selected ? adapterMap.get(selected.adapter) : undefined;
  const addCap = adapterMap.get(addAdapter) ?? addableAdapters[0];

  useEffect(() => {
    if (!selected) {
      setAliasDraft("");
      return;
    }
    setAliasDraft(selected.alias);
    setConfirmRemoveId("");
  }, [selected?.id, selected?.alias]);

  // Auto-probe quota once when inspecting an account that supports quota and has no reading yet.
  useEffect(() => {
    if (!selected || selected.lapsed) return;
    if (selectedCap && !selectedCap.supportsQuota) return;
    if (selected.quota?.readAt || probedOnceRef.current.has(selected.id)) return;
    probedOnceRef.current.add(selected.id);
    setBusyRefreshId(selected.id);
    api
      .refreshAccountQuota(selected.id)
      .then((res) => setSnap(res.snapshot))
      .catch(() => {
        // silent background probe failure; user can click Refresh manually
      })
      .finally(() => {
        setBusyRefreshId((cur) => (cur === selected.id ? "" : cur));
      });
  }, [selected?.id, selected?.lapsed, selected?.quota?.readAt, selectedCap]);

  const followingAgents = useMemo(() => {
    if (!selected || !selected.active) return [];
    return agents.filter((a) => a.adapter === selected.adapter && a.available);
  }, [agents, selected]);

  const adapterLabel = (id: string) => adapterMap.get(id)?.label || id;

  const handleSwitch = async (id: string) => {
    if (busySwitch) return;
    setBusySwitch(true);
    setErrMsg("");
    try {
      const res = await api.switchAccount(id);
      setSnap(res.snapshot);
      showNotice(`${adapterLabel(res.account.adapter)} 已切换至「${res.account.alias}」`);
      onAccountsChanged?.();
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusySwitch(false);
    }
  };

  const handleCommitAlias = async () => {
    if (!selected) return;
    const next = aliasDraft.trim();
    if (!next || next === selected.alias) {
      setAliasDraft(selected.alias);
      return;
    }
    try {
      const res = await api.updateAccount(selected.id, { alias: next });
      setSnap(res.snapshot);
      showNotice(`备注已更新为「${res.account.alias}」`);
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
      setAliasDraft(selected.alias);
    }
  };

  const handleToggleInPool = async (acc: AccountView) => {
    try {
      const res = await api.updateAccount(acc.id, { inPool: !acc.inPool });
      setSnap(res.snapshot);
      showNotice(
        res.account.inPool ? `「${acc.alias}」已加入可用池` : `「${acc.alias}」已移出自动切换池`,
      );
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleToggleAutoSwitch = async (adapter: string) => {
    const cur = Boolean(snap?.autoSwitch?.[adapter]);
    try {
      const res = await api.setAccountAutoSwitch(adapter, !cur);
      setSnap(res.snapshot);
      showNotice(
        !cur
          ? `${adapterLabel(adapter)} 已开启额度耗尽自动切换`
          : `${adapterLabel(adapter)} 已切回纯手动切号`,
      );
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleRefreshOne = async (id: string) => {
    if (busyRefreshId) return;
    setBusyRefreshId(id);
    setErrMsg("");
    try {
      const res = await api.refreshAccountQuota(id);
      setSnap(res.snapshot);
      if (res.account.quota?.error) {
        setErrMsg(res.account.quota.error);
      } else {
        showNotice(`已刷新「${res.account.alias}」状态`);
      }
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyRefreshId("");
    }
  };

  const handleRefreshAll = async () => {
    if (busyRefreshAll) return;
    setBusyRefreshAll(true);
    setErrMsg("");
    try {
      const next = await api.refreshAllAccountsQuota();
      setSnap(next);
      showNotice("已刷新全部账号额度");
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyRefreshAll(false);
    }
  };

  const handleDelete = async (acc: AccountView) => {
    try {
      const res = await api.deleteAccount(acc.id);
      setSnap(res.snapshot);
      setConfirmRemoveId("");
      setSelectedId((prev) =>
        prev === acc.id ? res.snapshot.accounts[0]?.id ?? "" : prev,
      );
      showNotice(`已从猫咖移除「${acc.alias}」`);
      onAccountsChanged?.();
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
      setConfirmRemoveId("");
    }
  };

  const handleImportMagpie = async () => {
    setAddBusy(true);
    setErrMsg("");
    setAddErr("");
    try {
      const res = await api.importMagpieAccounts();
      setSnap(res.snapshot);
      if (res.result.imported > 0) {
        showNotice(`已从 Magpie 导入 ${res.result.imported} 个账号`);
        if (res.snapshot.accounts.length > 0 && !selectedId) {
          setSelectedId(res.snapshot.accounts[0].id);
        }
        onAccountsChanged?.();
        setAddOpen(false);
      } else {
        const msg = "本机 Magpie 账号均已存在，无需重复导入";
        if (addOpen) setAddErr(msg);
        else showNotice(msg);
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      if (addOpen) setAddErr(msg);
      else setErrMsg(msg);
    } finally {
      setAddBusy(false);
    }
  };

  // --- Add Account Modal flow management ---
  const cancelAddFlow = useCallback(async () => {
    const fid = activeFlowIdRef.current;
    if (!fid) return;
    activeFlowIdRef.current = "";
    try {
      await api.cancelHarnessLogin(fid);
    } catch {
      // ignore
    }
  }, []);

  const selectAddAdapter = (adapterId: string, preferredMode?: AddTabMode) => {
    void cancelAddFlow();
    const cap = adapterMap.get(adapterId);
    setAddAdapter(adapterId);
    setAddFlow(null);
    setAddErr("");
    setAddToken("");
    setCallbackInput("");
    setAddMethod(cap?.loginMethods?.[0]?.id ?? "");
    if (preferredMode) {
      if (preferredMode === "oauth" && !cap?.canOAuthAdd) {
        setAddMode(defaultAddModeFor(cap));
      } else if (preferredMode === "token" && !cap?.canTokenAdd) {
        setAddMode(defaultAddModeFor(cap));
      } else {
        setAddMode(preferredMode);
      }
    } else {
      setAddMode(defaultAddModeFor(cap));
    }
  };

  const openAddModal = (adapterId?: string, mode?: AddTabMode, presetAlias = "") => {
    const target =
      adapterId ||
      selected?.adapter ||
      visibleGroups[0]?.id ||
      addableAdapters[0]?.id ||
      "codex";
    setAddAlias(presetAlias);
    selectAddAdapter(target, mode);
    setAddOpen(true);
  };

  const closeAddModal = () => {
    void cancelAddFlow();
    setAddOpen(false);
    setAddFlow(null);
  };

  const startIsolatedLogin = async (methodOverride?: string) => {
    await cancelAddFlow();
    setAddErr("");
    setAddBusy(true);
    setCallbackInput("");
    try {
      const m = methodOverride ?? addMethod;
      const flow = await api.startAddAccount(addAdapter, addAlias.trim(), m);
      activeFlowIdRef.current = flow.flowId;
      setAddFlow(flow);
    } catch (e) {
      setAddErr(e instanceof Error ? e.message : String(e));
    } finally {
      setAddBusy(false);
    }
  };

  useEffect(() => {
    if (!addOpen || !addFlow) return;
    if (addFlow.status !== "starting" && addFlow.status !== "waiting") {
      if (addFlow.status === "succeeded") {
        activeFlowIdRef.current = "";
        void loadAccounts().then(() => {
          showNotice(
            `已添加 ${adapterLabel(addAdapter)} 账号${addFlow.account ? `「${addFlow.account}」` : ""}`,
          );
          onAccountsChanged?.();
          setAddOpen(false);
          setAddFlow(null);
        });
      } else {
        activeFlowIdRef.current = "";
        if (addFlow.error) setAddErr(addFlow.error);
      }
      return;
    }

    const timer = window.setInterval(() => {
      api
        .getHarnessLogin(addFlow.flowId)
        .then((next) => {
          setAddFlow((prev) => (prev && prev.flowId === next.flowId ? next : prev));
        })
        .catch(() => {
          // transient poll miss
        });
    }, 650);
    return () => window.clearInterval(timer);
  }, [addOpen, addFlow, addAdapter, loadAccounts, onAccountsChanged, showNotice]);

  useEffect(() => {
    return () => {
      void cancelAddFlow();
    };
  }, [cancelAddFlow]);

  const handleSaveTokenAccount = async () => {
    if (!addToken.trim()) {
      setAddErr(`请先输入 ${addCap?.tokenLabel || "凭证"} 内容`);
      return;
    }
    setAddBusy(true);
    setAddErr("");
    try {
      const res = await api.addTokenAccount(addAdapter, addToken.trim(), addAlias.trim());
      setSnap(res.snapshot);
      setSelectedId(res.account.id);
      showNotice(`已添加 ${adapterLabel(addAdapter)} 账号「${res.account.alias}」`);
      onAccountsChanged?.();
      setAddOpen(false);
    } catch (e) {
      setAddErr(e instanceof Error ? e.message : String(e));
    } finally {
      setAddBusy(false);
    }
  };

  const handleCopy = async (text: string, key: "url" | "code") => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      window.setTimeout(() => setCopiedKey((c) => (c === key ? "" : c)), 1800);
    } catch {
      // ignore
    }
  };

  const handleSendCallback = async () => {
    if (!addFlow || !callbackInput.trim()) return;
    try {
      const next = await api.sendHarnessLoginInput(addFlow.flowId, callbackInput.trim());
      setAddFlow(next);
      setCallbackInput("");
    } catch (e) {
      setAddErr(e instanceof Error ? e.message : String(e));
    }
  };

  const isMultilineToken =
    addCap?.tokenLabel?.toLowerCase().includes("json") ||
    addCap?.tokenPlaceholder?.trim().startsWith("{");

  return (
    <div className="acct-wrap">
      <div className="settings-head">
        <span>账号</span>
        <div className="acct-head-actions">
          <button
            type="button"
            className="btn ghost sm"
            disabled={busyRefreshAll || accounts.length === 0}
            onClick={() => void handleRefreshAll()}
            title="并发刷新所有账号状态与额度"
          >
            <RefreshCw size={12} className={busyRefreshAll ? "is-spinning" : ""} />
            <span>全部刷新</span>
          </button>
          <button type="button" className="icon-btn" title="关闭" onClick={onClose}>
            <X size={16} />
          </button>
        </div>
      </div>

      <div className="acct-split">
        {/* Left grouped account roster — dynamically derived from runtime.BuiltinSpecs() */}
        <aside className="acct-list">
          <div className="acct-list-scroll">
            {visibleGroups.map((grp) => {
              const items = accounts.filter((a) => a.adapter === grp.id);
              return (
                <div key={grp.id} className="acct-group">
                  <div className="acct-group-head">
                    <span className="acct-group-title">
                      <HarnessGlyph adapter={grp.id} size={14} />
                      <span>{grp.label}</span>
                    </span>
                    <button
                      type="button"
                      className="acct-group-add"
                      title={`添加 ${grp.label} 账号`}
                      onClick={() => openAddModal(grp.id)}
                    >
                      <Plus size={13} />
                    </button>
                  </div>

                  {items.length === 0 ? (
                    <div className="acct-group-empty">未登录</div>
                  ) : (
                    items.map((acc) => {
                      const dotCls = acc.lapsed
                        ? "is-danger"
                        : acc.active
                          ? "is-blue"
                          : acc.inPool
                            ? "is-green"
                            : "is-muted";
                      const summary = tightestUsageSummary(acc);
                      const subParts = [
                        acc.active ? "当前" : "",
                        summary,
                        acc.plan && summary !== acc.plan ? acc.plan : "",
                      ].filter(Boolean);
                      return (
                        <button
                          key={acc.id}
                          type="button"
                          className={`acct-item${selected?.id === acc.id ? " is-selected" : ""}`}
                          onClick={() => {
                            setSelectedId(acc.id);
                            setNotice("");
                            setErrMsg("");
                          }}
                        >
                          <span className={`acct-dot ${dotCls}`} />
                          <span className="acct-item-txt">
                            <span className="acct-item-name">{acc.alias}</span>
                            <span className="acct-item-sub">{subParts.join(" · ")}</span>
                          </span>
                        </button>
                      );
                    })
                  )}
                </div>
              );
            })}
          </div>

          <div className="acct-list-foot">
            <button
              type="button"
              className="btn acct-add-full-btn"
              onClick={() => openAddModal(selected?.adapter)}
            >
              <Plus size={13} />
              <span>添加新账号</span>
            </button>
          </div>
        </aside>

        {/* Right detail inspector */}
        <div className="acct-detail">
          {loading ? (
            <div className="acct-empty">正在读取本机账号...</div>
          ) : !selected ? (
            <div className="acct-empty">
              <div className="acct-empty-title">还没有记住任何账号</div>
              <div className="acct-empty-desc">
                支持全部已装内置 CLI 的多账号保存与单持有者原子切换，可对比额度并随时一键换号。
              </div>
              <div className="acct-empty-actions">
                <button
                  type="button"
                  className="btn primary"
                  onClick={() => openAddModal()}
                >
                  <Plus size={13} />
                  <span>添加新账号</span>
                </button>
                {snap?.magpieAvailable && (
                  <button
                    type="button"
                    className="btn"
                    onClick={() => void handleImportMagpie()}
                  >
                    <Download size={13} />
                    <span>从 Magpie 导入</span>
                  </button>
                )}
              </div>
            </div>
          ) : (
            <>
              <div className="acct-detail-scroll">
                {(notice || errMsg) && (
                  <div className={`acct-banner${errMsg ? " is-err" : " is-ok"}`}>
                    <span>{errMsg || notice}</span>
                    <button
                      type="button"
                      className="acct-banner-x"
                      onClick={() => {
                        setNotice("");
                        setErrMsg("");
                      }}
                    >
                      <X size={12} />
                    </button>
                  </div>
                )}

                {/* Hero */}
                <div className="acct-hero">
                  <div className="acct-hero-badge">
                    <HarnessGlyph adapter={selected.adapter} size={22} />
                  </div>
                  <div className="acct-hero-txt">
                    <div className="acct-hero-name-row">
                      <span className="acct-hero-name">{selected.alias}</span>
                      {selected.plan && (
                        <span className="acct-chip is-neutral">{selected.plan}</span>
                      )}
                      {selected.active ? (
                        <span className="acct-chip is-blue">当前使用</span>
                      ) : selected.lapsed ? (
                        <span className="acct-chip is-danger">需重登</span>
                      ) : null}
                    </div>
                    <div className="acct-hero-sub">
                      {selected.email || selected.user}
                    </div>
                  </div>
                  {selected.lapsed ? (
                    <button
                      type="button"
                      className="btn primary"
                      onClick={() =>
                        openAddModal(
                          selected.adapter,
                          selected.authKind === "setup_token" || selected.authKind === "api_key"
                            ? "token"
                            : "oauth",
                          selected.alias,
                        )
                      }
                    >
                      重新登录
                    </button>
                  ) : !selected.active ? (
                    <button
                      type="button"
                      className="btn primary"
                      disabled={busySwitch}
                      onClick={() => void handleSwitch(selected.id)}
                    >
                      {busySwitch ? "切换中..." : "设为当前"}
                    </button>
                  ) : null}
                </div>

                {/* Real-time quota / status card */}
                {!selected.lapsed && (
                  <div className="inset-group acct-quota-card">
                    <div className="acct-quota-head">
                      <span className="acct-quota-title">
                        {selectedCap?.supportsQuota ? "实时额度" : "账号状态"}
                      </span>
                      <button
                        type="button"
                        className="btn ghost xs"
                        disabled={busyRefreshId === selected.id}
                        onClick={() => void handleRefreshOne(selected.id)}
                      >
                        <RefreshCw
                          size={12}
                          className={busyRefreshId === selected.id ? "is-spinning" : ""}
                        />
                        <span>刷新</span>
                      </button>
                    </div>
                    {selected.quota?.windows && selected.quota.windows.length > 0 ? (
                      <div className="acct-quota-list">
                        {selected.quota.windows.map((w) =>
                          w.display && w.usedPercent === 0 ? (
                            <div key={w.name} className="acct-q-head">
                              <span className="acct-q-name">{w.name}</span>
                              <span className="acct-q-pct">{w.display}</span>
                            </div>
                          ) : (
                            <div key={w.name} className="acct-q-win">
                              <div className="acct-q-head">
                                <span className="acct-q-name">{w.name}</span>
                                <span className="acct-q-right">
                                  {w.resetsAt && (
                                    <span className="acct-q-reset">
                                      {fmtResetShort(w.resetsAt)}
                                    </span>
                                  )}
                                  <span className="acct-q-pct">
                                    已用 {Math.round(w.usedPercent)}%
                                  </span>
                                </span>
                              </div>
                              <div className="acct-q-track">
                                <div
                                  className={`acct-q-fill ${barTone(w.usedPercent)}`}
                                  style={{
                                    width: `${Math.min(100, Math.max(0, w.usedPercent))}%`,
                                  }}
                                />
                              </div>
                            </div>
                          ),
                        )}
                      </div>
                    ) : selected.quota?.error ? (
                      <div className="acct-quota-hint is-err">{selected.quota.error}</div>
                    ) : (
                      <div className="acct-quota-hint">
                        {busyRefreshId === selected.id
                          ? "正在查询最新状态..."
                          : "点右上角刷新查看当前用量或余额"}
                      </div>
                    )}
                  </div>
                )}

                {/* Properties inset group */}
                <div className="inset-group">
                  <div className="inset-row">
                    <span className="inset-label">账号备注</span>
                    <input
                      className="acct-alias-input"
                      value={aliasDraft}
                      placeholder={selected.email || selected.user}
                      onChange={(e) => setAliasDraft(e.target.value)}
                      onBlur={() => void handleCommitAlias()}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          (e.target as HTMLInputElement).blur();
                        }
                      }}
                    />
                  </div>
                  <div className="inset-div" />
                  <div className="inset-row">
                    <span className="inset-label">当前使用此号的成员</span>
                    <div className="acct-member-val">
                      {followingAgents.length > 0 ? (
                        <>
                          <span className="acct-ava-stack">
                            {followingAgents.map((ag) => (
                              <span
                                key={ag.id}
                                className="acct-ava-item"
                                title={ag.displayName || ag.name}
                              >
                                <AgentAvatar agent={ag} size={22} />
                              </span>
                            ))}
                          </span>
                          <span className="acct-member-cnt">
                            {followingAgents.length} 名
                          </span>
                        </>
                      ) : (
                        <span className="acct-muted-val">未命中（待切换）</span>
                      )}
                    </div>
                  </div>
                  {selectedCap?.supportsAutoSwitch && (
                    <>
                      <div className="inset-div" />
                      <div className="inset-row">
                        <span
                          className="inset-label"
                          title="开启后，当前账号窗口耗尽时，猫咖自动切换至可用池中下一个有余量的账号"
                        >
                          额度耗尽自动切下一个
                        </span>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={Boolean(snap?.autoSwitch?.[selected.adapter])}
                          className={`acct-toggle${snap?.autoSwitch?.[selected.adapter] ? " is-on" : ""}`}
                          onClick={() => void handleToggleAutoSwitch(selected.adapter)}
                        />
                      </div>
                      <div className="inset-div" />
                      <div className="inset-row">
                        <span
                          className="inset-label"
                          title="取消勾选后，自动切换将跳过此账号（仍可手动设为当前）"
                        >
                          参与自动切换可用池
                        </span>
                        <button
                          type="button"
                          role="switch"
                          aria-checked={selected.inPool}
                          className={`acct-toggle${selected.inPool ? " is-on" : ""}`}
                          onClick={() => void handleToggleInPool(selected)}
                        />
                      </div>
                    </>
                  )}
                  <div className="inset-div" />
                  <div className="inset-row">
                    <span className="inset-label">凭据来源</span>
                    <span className="acct-muted-val">
                      {fmtSourceLabel(selected, adapterLabel(selected.adapter))}
                      {selected.until ? ` · 到期 ${fmtDateShort(selected.until)}` : ""}
                    </span>
                  </div>
                </div>
              </div>

              <div className="acct-detail-foot">
                {confirmRemoveId === selected.id ? (
                  <div className="acct-remove-confirm">
                    <span>仅从猫咖移除，确认？</span>
                    <button
                      type="button"
                      className="btn danger xs"
                      onClick={() => void handleDelete(selected)}
                    >
                      确认移除
                    </button>
                    <button
                      type="button"
                      className="btn ghost xs"
                      onClick={() => setConfirmRemoveId("")}
                    >
                      取消
                    </button>
                  </div>
                ) : (
                  <button
                    type="button"
                    className="btn danger-ghost sm"
                    onClick={() => setConfirmRemoveId(selected.id)}
                  >
                    <Trash2 size={13} />
                    <span>移除</span>
                  </button>
                )}

                <button
                  type="button"
                  className="btn ghost sm"
                  disabled={addBusy}
                  onClick={() => void handleImportMagpie()}
                  title="从本机 ~/.config/magpie/logins.json 导入所有受支持 CLI 账号"
                >
                  <Download size={13} />
                  <span>
                    从 Magpie 导入
                    {snap && snap.magpieImportCount > 0
                      ? ` (${snap.magpieImportCount})`
                      : ""}
                  </span>
                </button>
              </div>
            </>
          )}
        </div>
      </div>

      {/* Add / Import Account Submodal — supports ALL built-in CLIs from runtime.BuiltinSpecs() */}
      {addOpen && (
        <div
          className="acct-submodal-scrim"
          onClick={(e) => {
            if (e.target === e.currentTarget) closeAddModal();
          }}
        >
          <div className="acct-submodal" role="dialog" aria-modal="true" aria-label="添加账号">
            <div className="acct-submodal-head">
              <span className="acct-submodal-title">
                <HarnessGlyph adapter={addAdapter} size={16} />
                <span>添加 {addCap?.label || addAdapter} 账号</span>
              </span>
              <button
                type="button"
                className="icon-btn"
                aria-label="关闭"
                onClick={closeAddModal}
              >
                <X size={15} />
              </button>
            </div>

            <div className="acct-submodal-body">
              {/* Dynamic CLI selector grid across ALL built-in harnesses */}
              <div>
                <div className="acct-field-label">选择 CLI</div>
                <div className="acct-cli-grid">
                  {addableAdapters.map((adp) => (
                    <button
                      key={adp.id}
                      type="button"
                      className={`acct-cli-chip${addAdapter === adp.id ? " is-active" : ""}${!adp.installed ? " is-uninstalled" : ""}`}
                      title={adp.installed ? adp.label : `${adp.label}（本机未检测到 CLI）`}
                      onClick={() => selectAddAdapter(adp.id)}
                    >
                      <HarnessGlyph adapter={adp.id} size={13} />
                      <span>{adp.label}</span>
                    </button>
                  ))}
                </div>
              </div>

              {/* Dynamic add-mode tabs for the selected CLI */}
              <div className="acct-seg">
                {addCap?.canOAuthAdd && (
                  <button
                    type="button"
                    className={`acct-seg-btn${addMode === "oauth" ? " is-active" : ""}`}
                    onClick={() => {
                      setAddMode("oauth");
                      setAddErr("");
                    }}
                  >
                    官方登录
                  </button>
                )}
                {addCap?.canTokenAdd && (
                  <button
                    type="button"
                    className={`acct-seg-btn${addMode === "token" ? " is-active" : ""}`}
                    onClick={() => {
                      void cancelAddFlow();
                      setAddFlow(null);
                      setAddMode("token");
                      setAddErr("");
                    }}
                  >
                    {addCap.tokenLabel || "令牌 / 配置"}
                  </button>
                )}
                <button
                  type="button"
                  className={`acct-seg-btn${addMode === "import" ? " is-active" : ""}`}
                  onClick={() => {
                    void cancelAddFlow();
                    setAddFlow(null);
                    setAddMode("import");
                    setAddErr("");
                  }}
                >
                  Magpie 导入
                </button>
              </div>

              {addMode !== "import" && (
                <div>
                  <label className="acct-field-label" htmlFor="acct-new-alias">
                    账号备注（可选，可随时修改）
                  </label>
                  <input
                    id="acct-new-alias"
                    className="acct-text-input"
                    value={addAlias}
                    onChange={(e) => setAddAlias(e.target.value)}
                    placeholder="如：公司号、私人主号、备用 Pro"
                  />
                </div>
              )}

              {addMode === "oauth" && addCap?.canOAuthAdd && (
                <div className="acct-flow-box">
                  {(addCap.loginMethods?.length ?? 0) > 1 && !addFlow && (
                    <div className="acct-method-row">
                      {addCap.loginMethods!.map((m) => (
                        <button
                          key={m.id}
                          type="button"
                          className={`acct-method-chip${addMethod === m.id ? " is-active" : ""}`}
                          onClick={() => setAddMethod(m.id)}
                        >
                          {m.label}
                        </button>
                      ))}
                    </div>
                  )}

                  {!addFlow ? (
                    <div className="acct-flow-desc">
                      在临时隔离目录启动官方 <code>{addCap.label}</code> 登录流程，可复制链接到其他 Chrome Profile 或无痕窗口授权，
                      <strong>不会影响你当前正在使用的账号</strong>。
                    </div>
                  ) : (
                    <div className="acct-flow-live">
                      <div className="acct-flow-status">
                        {(addFlow.status === "starting" ||
                          addFlow.status === "waiting") && (
                          <Loader2 size={13} className="is-spinning" />
                        )}
                        <span>
                          {addFlow.authUrl
                            ? "请在目标浏览器窗口完成官方授权，授权后自动保存"
                            : "正在启动官方 CLI 获取授权链接..."}
                        </span>
                      </div>

                      {addFlow.userCode && (
                        <div className="acct-code-row">
                          <span className="acct-user-code">{addFlow.userCode}</span>
                          <button
                            type="button"
                            className="btn sm"
                            onClick={() => void handleCopy(addFlow.userCode!, "code")}
                          >
                            {copiedKey === "code" ? <Check size={12} /> : <Copy size={12} />}
                            <span>{copiedKey === "code" ? "已复制" : "复制设备码"}</span>
                          </button>
                        </div>
                      )}

                      {addFlow.authUrl && (
                        <>
                          <div className="acct-auth-url">{addFlow.authUrl}</div>
                          <div className="acct-url-actions">
                            <a
                              className="btn primary sm"
                              href={addFlow.authUrl}
                              target="_blank"
                              rel="noreferrer"
                            >
                              <ExternalLink size={12} />
                              <span>直接打开授权页</span>
                            </a>
                            <button
                              type="button"
                              className="btn sm"
                              onClick={() => void handleCopy(addFlow.authUrl!, "url")}
                            >
                              {copiedKey === "url" ? <Check size={12} /> : <Copy size={12} />}
                              <span>
                                {copiedKey === "url" ? "已复制链接" : "复制链接（贴到其他浏览器）"}
                              </span>
                            </button>
                          </div>
                        </>
                      )}

                      {addFlow.acceptsInput && (
                        <div className="acct-cb-row">
                          <input
                            className="acct-text-input"
                            value={callbackInput}
                            onChange={(e) => setCallbackInput(e.target.value)}
                            placeholder="若需手动粘贴回调 URL 或授权码，贴在此处回车"
                            onKeyDown={(e) => {
                              if (e.key === "Enter") void handleSendCallback();
                            }}
                          />
                          <button
                            type="button"
                            className="btn sm"
                            onClick={() => void handleSendCallback()}
                          >
                            提交
                          </button>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )}

              {addMode === "token" && addCap?.canTokenAdd && (
                <div className="acct-flow-box">
                  <div className="acct-flow-desc">
                    {addCap.tokenHint || `粘贴 ${addCap.label} 凭证内容。`}
                  </div>
                  {isMultilineToken ? (
                    <textarea
                      className="acct-textarea"
                      rows={3}
                      value={addToken}
                      onChange={(e) => setAddToken(e.target.value)}
                      placeholder={addCap.tokenPlaceholder || "{...}"}
                    />
                  ) : (
                    <input
                      type="password"
                      className="acct-text-input"
                      value={addToken}
                      onChange={(e) => setAddToken(e.target.value)}
                      placeholder={addCap.tokenPlaceholder || "输入令牌或 API Key"}
                    />
                  )}
                </div>
              )}

              {addMode === "import" && (
                <div className="acct-flow-box">
                  <div className="acct-flow-desc">
                    从本机 <code>~/.config/magpie/logins.json</code> 导入所有受支持 CLI 的账号；
                    已存在的同账号会自动跳过。
                    {snap?.magpieAvailable ? (
                      <div style={{ marginTop: 4 }}>
                        当前检测到 <strong>{snap.magpieImportCount}</strong> 个可导入的新账号。
                      </div>
                    ) : (
                      <div style={{ marginTop: 4 }}>未检测到本机 Magpie 登录文件。</div>
                    )}
                  </div>
                </div>
              )}

              {addErr && <div className="acct-submodal-err">{addErr}</div>}
            </div>

            <div className="acct-submodal-foot">
              <button type="button" className="btn ghost" onClick={closeAddModal}>
                取消
              </button>
              {addMode === "oauth" && !addFlow && (
                <button
                  type="button"
                  className="btn primary"
                  disabled={addBusy}
                  onClick={() => void startIsolatedLogin()}
                >
                  {addBusy ? "启动中..." : "生成授权链接"}
                </button>
              )}
              {addMode === "token" && (
                <button
                  type="button"
                  className="btn primary"
                  disabled={addBusy}
                  onClick={() => void handleSaveTokenAccount()}
                >
                  {addBusy ? "保存中..." : "保存账号"}
                </button>
              )}
              {addMode === "import" && (
                <button
                  type="button"
                  className="btn primary"
                  disabled={addBusy || !snap?.magpieAvailable}
                  onClick={() => void handleImportMagpie()}
                >
                  {addBusy ? "导入中..." : "确认导入"}
                </button>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
