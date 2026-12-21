import { Download, Plus, X } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { AccountView, AccountsSnapshot, AdapterAccountCapability, Agent } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { focusQuotaCard } from "../../lib/quotaDisplay";
import { AVATAR_SIZE, AgentAvatar, HarnessGlyph } from "../../ui/AgentAvatar";
import { WorkingIndicator } from "../../ui/WorkingIndicator";
import { AccountCard } from "./AccountCard";
import type { AddTabMode } from "./accountUtils";

export interface PlatformAccountsWorkspaceProps {
  snap: AccountsSnapshot | null;
  cap: AdapterAccountCapability;
  platformAccounts: AccountView[];
  agents: Agent[];
  initialFocusAccountId?: string;
  switchTick: number;
  notice: string;
  errMsg: string;
  busySwitchId: string;
  busyRefreshAll: boolean;
  busyRefreshIds: Set<string>;
  busyRediscover: boolean;
  busyImport: boolean;
  onClearBanner: () => void;
  onOpenAdd: (adapterId: string, mode?: AddTabMode, alias?: string) => void;
  onToggleAutoSwitch: (adapter: string) => void;
  onRediscoverLive: (adapter: string) => void;
  onImportMagpie: () => void;
  onSwitch: (id: string) => void;
  onRefreshOne: (id: string) => void;
  onOpenTrend?: (id: string) => void;
  onCommitAlias: (acc: AccountView, nextAlias: string) => Promise<boolean>;
  onToggleInPool: (acc: AccountView) => Promise<void>;
  onDelete: (acc: AccountView) => Promise<boolean>;
}

function PlatformAccountsHeader({
  cap, accountCount, foldableCount, allOpen, followingAgents, autoSwitchOn,
  onToggleFoldAll, onOpenAdd, onToggleAutoSwitch,
}: {
  cap: AdapterAccountCapability;
  accountCount: number;
  foldableCount: number;
  allOpen: boolean;
  followingAgents: Agent[];
  autoSwitchOn: boolean;
  onToggleFoldAll: () => void;
  onOpenAdd: () => void;
  onToggleAutoSwitch: () => void;
}) {
  const { L } = useI18n();
  return (
    <div className="acct-plat-head">
      <div className="acct-plat-top">
        <div className="acct-plat-id">
          <div className="acct-plat-icon">
            <HarnessGlyph adapter={cap.id} size={19} />
          </div>
          <div className="acct-plat-txt">
            <div className="acct-plat-title">{cap.label}</div>
            <div className="acct-plat-sub">
              {accountCount > 0
                ? L(`共 ${accountCount} 个账号`, `${accountCount} account(s)`)
                : L("未配置账号", "No accounts configured")}
            </div>
          </div>
        </div>
        {foldableCount > 0 && (
          <button type="button" className="acct-fold-all" onClick={onToggleFoldAll}>
            {allOpen ? L("全部收起", "Collapse all") : L("全部展开", "Expand all")}
          </button>
        )}
        <button type="button" className="btn btn-sm" onClick={onOpenAdd}>
          <Plus size={12} />
          <span>{L("添加账号", "Add account")}</span>
        </button>
      </div>

      {accountCount > 0 && (
        <div className="acct-plat-policy">
          <div className="acct-plat-policy-left">
            <span
              className="acct-plat-policy-lbl"
              title={L(
                "未独立绑定账号的成员将自动跟随本机当前账号",
                "Members without a dedicated account follow the active local account",
              )}
            >
              {L("跟随当前", "Following active")}
            </span>
            {followingAgents.length > 0 ? (
              <span className="acct-ava-stack">
                {followingAgents.map((ag) => (
                  <span key={ag.id} className="acct-ava-item" title={ag.displayName || ag.name}>
                    <AgentAvatar agent={ag} size={AVATAR_SIZE.control} />
                  </span>
                ))}
              </span>
            ) : (
              <span className="acct-muted-val">{L("均已独立绑号", "All bound individually")}</span>
            )}
          </div>

          {cap.supportsAutoSwitch ? (
            <div className="acct-plat-policy-right">
              <span
                className="acct-plat-policy-lbl"
                title={L(
                  "开启后，当前账号窗口耗尽时，猫咖自动切换至可用池中下一个有余量的账号",
                  "When enabled, automatically switches to the next available account in the pool when quota runs out",
                )}
              >
                {L("耗尽自动切", "Auto-switch")}
              </span>
              <button
                type="button"
                role="switch"
                aria-label={L(`${cap.label} 耗尽自动切换`, `${cap.label} auto-switch on exhaustion`)}
                aria-checked={autoSwitchOn}
                className={`acct-toggle sm${autoSwitchOn ? " is-on" : ""}`}
                onClick={onToggleAutoSwitch}
              />
            </div>
          ) : (
            <span className="acct-muted-val">{L("手动切号", "Manual switch")}</span>
          )}
        </div>
      )}
    </div>
  );
}

function PlatformAccountsEmpty({
  cap, snap, notice, errMsg, busyRediscover, busyImport,
  onClearBanner, onRediscoverLive, onOpenAdd, onImportMagpie,
}: {
  cap: AdapterAccountCapability;
  snap: AccountsSnapshot | null;
  notice: string;
  errMsg: string;
  busyRediscover: boolean;
  busyImport: boolean;
  onClearBanner: () => void;
  onRediscoverLive: () => void;
  onOpenAdd: () => void;
  onImportMagpie: () => void;
}) {
  const { L } = useI18n();
  const hasDismissed = (snap?.dismissedLive?.[cap.id] ?? 0) > 0;
  return (
    <div className="acct-empty">
      {(notice || errMsg) && (
        <div className={`acct-banner${errMsg ? " is-err" : " is-ok"}`} style={{ alignSelf: "stretch", marginBottom: 12 }}>
          <span>{errMsg || notice}</span>
          <button type="button" className="acct-banner-x" onClick={onClearBanner}>
            <X size={12} />
          </button>
        </div>
      )}
      <div className="acct-empty-ico">
        <HarnessGlyph adapter={cap.id} size={22} />
      </div>
      <div className="acct-empty-title">
        {hasDismissed
          ? L(`${cap.label} 暂未在猫咖启用`, `${cap.label} is not enabled in Clowder`)
          : L(`${cap.label} 尚未登录`, `${cap.label} is not signed in`)}
      </div>
      <div className="acct-empty-desc">
        {hasDismissed
          ? L(
              "检测到本机已有登录凭据（此前已从猫咖移除），可随时一键重新导入，或添加其他账号。",
              "Local credentials were detected (previously removed from Clowder). Re-import them in one click or add another account.",
            )
          : L(
              "添加账号后，猫咖将记住凭据，支持多号额度比对与单持有者原子切号。",
              "Add accounts to store credentials, compare quotas, and switch accounts atomically.",
            )}
      </div>
      <div className="acct-empty-actions">
        {hasDismissed && (
          <button type="button" className="btn primary" disabled={busyRediscover} onClick={onRediscoverLive}>
            {busyRediscover ? <WorkingIndicator tone="inherit" size={13} /> : <Download size={13} />}
            <span>{L("重新导入本机账号", "Re-import local account")}</span>
          </button>
        )}
        <button type="button" className={hasDismissed ? "btn" : "btn primary"} onClick={onOpenAdd}>
          <Plus size={13} />
          <span>{L(`添加 ${cap.label} 账号`, `Add ${cap.label} account`)}</span>
        </button>
        {snap?.magpieAvailable && (
          <button type="button" className="btn" disabled={busyImport} onClick={onImportMagpie}>
            <Download size={13} />
            <span>{L("从 Magpie 导入", "Import from Magpie")}</span>
          </button>
        )}
      </div>
    </div>
  );
}

function PlatformAccountsListBody({
  snap, cap, platformAccounts, boundAgentsByAccount, notice, errMsg,
  busySwitchId, busyRefreshAll, busyRefreshIds, busyRediscover,
  canFold, isOpen, managedAccId,
  onClearBanner, onRediscoverLive, onToggleFold, onToggleManage, onCloseManage,
  onSwitch, onRefreshOne, onOpenAdd, onOpenTrend, onCommitAlias, onToggleInPool, onDelete,
}: {
  snap: AccountsSnapshot | null;
  cap: AdapterAccountCapability;
  platformAccounts: AccountView[];
  boundAgentsByAccount: Map<string, Agent[]>;
  notice: string;
  errMsg: string;
  busySwitchId: string;
  busyRefreshAll: boolean;
  busyRefreshIds: Set<string>;
  busyRediscover: boolean;
  canFold: (a: AccountView) => boolean;
  isOpen: (a: AccountView) => boolean;
  managedAccId: string;
  onClearBanner: () => void;
  onRediscoverLive: (adapter: string) => void;
  onToggleFold: (id: string, nextOpen: boolean) => void;
  onToggleManage: (id: string) => void;
  onCloseManage: () => void;
  onSwitch: (id: string) => void;
  onRefreshOne: (id: string) => void;
  onOpenAdd: (adapterId: string, mode?: AddTabMode, alias?: string) => void;
  onOpenTrend?: (id: string) => void;
  onCommitAlias: (acc: AccountView, nextAlias: string) => Promise<boolean>;
  onToggleInPool: (acc: AccountView) => Promise<void>;
  onDelete: (acc: AccountView) => Promise<boolean>;
}) {
  const { L } = useI18n();
  return (
    <div className="acct-body">
      {(notice || errMsg) && (
        <div className={`acct-banner${errMsg ? " is-err" : " is-ok"}`}>
          <span>{errMsg || notice}</span>
          <button type="button" className="acct-banner-x" onClick={onClearBanner}>
            <X size={12} />
          </button>
        </div>
      )}

      {(snap?.dismissedLive?.[cap.id] ?? 0) > 0 && (
        <div className="acct-dismissed-bar">
          <span>
            {L(
              `检测到 ${snap?.dismissedLive?.[cap.id]} 个已从猫咖移除的本机登录凭据`,
              `Detected ${snap?.dismissedLive?.[cap.id]} local credential(s) previously removed from Clowder`,
            )}
          </span>
          <button type="button" className="btn btn-sm" disabled={busyRediscover} onClick={() => onRediscoverLive(cap.id)}>
            {busyRediscover ? <WorkingIndicator tone="inherit" size={12} /> : <Download size={12} />}
            <span>{L("重新导入", "Re-import")}</span>
          </button>
        </div>
      )}

      {platformAccounts.map((acc) => {
        const open = isOpen(acc);
        return (
          <AccountCard
            key={acc.id}
            acc={acc}
            cap={cap}
            boundAgents={boundAgentsByAccount.get(acc.id) ?? []}
            canFold={canFold(acc)}
            isOpen={open}
            expanded={managedAccId === acc.id}
            busySwitchId={busySwitchId}
            refreshing={busyRefreshAll || busyRefreshIds.has(acc.id)}
            errMsg={errMsg}
            onToggleFold={() => onToggleFold(acc.id, !open)}
            onToggleManage={() => onToggleManage(acc.id)}
            onCloseManage={onCloseManage}
            onSwitch={onSwitch}
            onRefreshOne={onRefreshOne}
            onReauth={(account, mode) => onOpenAdd(account.adapter, mode, account.alias)}
            onOpenTrend={onOpenTrend}
            onCommitAlias={onCommitAlias}
            onToggleInPool={onToggleInPool}
            onDelete={onDelete}
          />
        );
      })}
    </div>
  );
}

export function PlatformAccountsWorkspace({
  snap, cap, platformAccounts, agents, initialFocusAccountId, switchTick, notice, errMsg,
  busySwitchId, busyRefreshAll, busyRefreshIds, busyRediscover, busyImport,
  onClearBanner, onOpenAdd, onToggleAutoSwitch, onRediscoverLive, onImportMagpie,
  onSwitch, onRefreshOne, onOpenTrend, onCommitAlias, onToggleInPool, onDelete,
}: PlatformAccountsWorkspaceProps) {
  const [openQuotas, setOpenQuotas] = useState<Record<string, boolean>>({});
  const [managedAccId, setManagedAccId] = useState<string>("");

  const prevSwitchTickRef = useRef(switchTick);
  useEffect(() => {
    if (prevSwitchTickRef.current === switchTick) return;
    prevSwitchTickRef.current = switchTick;
    setOpenQuotas({});
  }, [switchTick]);

  const prevAdapterRef = useRef(cap.id);
  useEffect(() => {
    if (prevAdapterRef.current === cap.id) return;
    prevAdapterRef.current = cap.id;
    setManagedAccId("");
  }, [cap.id]);

  const focusIdRef = useRef(initialFocusAccountId ?? "");
  useEffect(() => {
    if (focusIdRef.current && focusQuotaCard("account-" + focusIdRef.current)) {
      focusIdRef.current = "";
    }
  }, [platformAccounts]);

  const followingAgents = useMemo(
    () => agents.filter((a) => a.adapter === cap.id && a.available && !(a.accountId ?? "").trim()),
    [agents, cap.id],
  );

  const boundAgentsByAccount = useMemo(() => {
    const m = new Map<string, Agent[]>();
    for (const ag of agents) {
      const aid = (ag.accountId ?? "").trim();
      if (ag.adapter === cap.id && ag.available && aid) {
        const list = m.get(aid);
        if (list) list.push(ag);
        else m.set(aid, [ag]);
      }
    }
    return m;
  }, [agents, cap.id]);

  const canFold = (a: AccountView) => !a.lapsed && !!a.quota?.windows?.length;
  const isOpen = (a: AccountView) => openQuotas[a.id] ?? a.active;
  const foldable = platformAccounts.filter(canFold);
  const allOpen = foldable.every(isOpen);

  return (
    <>
      <PlatformAccountsHeader
        cap={cap}
        accountCount={platformAccounts.length}
        foldableCount={foldable.length}
        allOpen={allOpen}
        followingAgents={followingAgents}
        autoSwitchOn={Boolean(snap?.autoSwitch?.[cap.id])}
        onToggleFoldAll={() => setOpenQuotas(Object.fromEntries(foldable.map((a) => [a.id, !allOpen])))}
        onOpenAdd={() => onOpenAdd(cap.id)}
        onToggleAutoSwitch={() => onToggleAutoSwitch(cap.id)}
      />

      {platformAccounts.length === 0 ? (
        <PlatformAccountsEmpty
          cap={cap} snap={snap} notice={notice} errMsg={errMsg}
          busyRediscover={busyRediscover} busyImport={busyImport}
          onClearBanner={onClearBanner} onRediscoverLive={() => onRediscoverLive(cap.id)}
          onOpenAdd={() => onOpenAdd(cap.id)} onImportMagpie={onImportMagpie}
        />
      ) : (
        <PlatformAccountsListBody
          snap={snap} cap={cap} platformAccounts={platformAccounts}
          boundAgentsByAccount={boundAgentsByAccount} notice={notice} errMsg={errMsg}
          busySwitchId={busySwitchId} busyRefreshAll={busyRefreshAll}
          busyRefreshIds={busyRefreshIds} busyRediscover={busyRediscover}
          canFold={canFold} isOpen={isOpen} managedAccId={managedAccId}
          onClearBanner={onClearBanner} onRediscoverLive={onRediscoverLive}
          onToggleFold={(id, nextOpen) => setOpenQuotas((prev) => ({ ...prev, [id]: nextOpen }))}
          onToggleManage={(id) => setManagedAccId((prev) => (prev === id ? "" : id))}
          onCloseManage={() => setManagedAccId("")}
          onSwitch={onSwitch} onRefreshOne={onRefreshOne} onOpenAdd={onOpenAdd}
          onOpenTrend={onOpenTrend} onCommitAlias={onCommitAlias}
          onToggleInPool={onToggleInPool} onDelete={onDelete}
        />
      )}
    </>
  );
}
