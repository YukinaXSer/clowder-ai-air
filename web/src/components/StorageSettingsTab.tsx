import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronRight, FolderOpen, HardDrive, RefreshCw, X } from "lucide-react";
import { api, subscribeGlobalEvents, type Agent, type StorageEntry, type WorktreeCleanupResult, type StorageSnapshot } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { mergedWorktrees, storageRows, storageSize as size } from "../lib/storage";
import { AgentAvatar, AVATAR_SIZE } from "./AgentAvatar";
import { FolderPickerPopover } from "./FolderPickerPopover";
import { SearchField } from "./SearchField";
import { SelectField } from "./SelectField";
import { SettingsHeader } from "./SettingsHeader";
import "./StorageSettingsTab.css";

interface Props {
  agents: Agent[];
  onRegisterProject: (path: string) => Promise<unknown>;
  onClose: () => void;
  onWorks: () => void;
  onPlugins: () => void;
  onTopic: (id: string) => void;
}

type StorageReceipt = { removed: number; skipped: (WorktreeCleanupResult & { name: string })[] };
type StorageGroupInfo = { value: string; label: string; color: string; bytes: number };
type BilingualFn = (zh: string, en: string) => string;

function buildStorageCopy(L: BilingualFn) {
  const labels: Record<string, string> = {
    database: L("主数据库", "Main database"), commons: L("共享协作库", "Shared database"),
    attachments: L("话题附件", "Attachments"), visuals: L("交互页与媒体", "Interactive pages and media"),
    works: L("作品快照", "Work snapshots"), library: L("资源库", "Library"),
    backups: L("资源库备份", "Library backups"), accounts: L("账号与隔离配置", "Accounts and profiles"),
    companion: L("主猫陪伴与活记忆", "Companion and memory"), plugins: L("外部插件", "Plugins"),
    log: L("运行日志", "Current log"), logs: L("轮转旧日志", "Rotated logs"),
    sessions: L("Pi 会话", "Pi sessions"), browser: L("浏览器扩展", "Browser extension"),
    bridge: L("DSH 桥接缓存", "DSH bridge cache"), other: L("其他数据", "Other data"),
  };
  const lifecycle: Record<string, string> = {
    locked: L("Git 已锁定", "Locked by Git"), check_failed: L("无法核实状态", "Could not verify status"),
    working: L("使用中", "Active"), main: L("主仓库", "Main"),
    pending: L("有改动或未合并", "Changed or unmerged"), merged: L("已合并", "Merged"),
  };
  const reasons: Record<string, string> = {
    ...lifecycle,
    dirty: L("有未提交或未跟踪的文件", "Uncommitted or untracked files"),
    unmerged: L("尚未合入主工作树", "Not merged into the main worktree"),
    in_use: L("文件被占用，目录可能已部分移除。关闭相关程序后重新扫描", "File in use. Folder may be partially removed. Close the program and rescan"),
    remove_failed: L("移除失败，未能确定占用者。目录可能已部分移除，请重新扫描。", "Removal failed. Owner unknown. The folder may be partially removed. Rescan to check."),
  };
  const warnings: Record<string, string> = {
    rotated_log: L("保留正在写入的日志。", "The current log will be kept."),
    library_backup: L("删除后无法再用这些备份恢复资源库。", "These backups will no longer be available for recovery."),
    dsh_cache: L("下次使用时会重新生成缓存。", "The cache will be recreated on next use."),
    orphan_topic_dir: L("此目录中的遗留文件将永久删除。", "All remaining files here will be permanently deleted."),
    merged_worktree: L("将移除所列工作树（包括 Git 忽略的文件），并尝试删除已合入的本地分支。", "Removes the listed worktrees, including Git-ignored files, and attempts to delete merged local branches."),
  };
  return { labels, reasons, warnings };
}

function useStorageSnapshot(setError: (err: string) => void) {
  const [snapshot, setSnapshot] = useState<StorageSnapshot>();
  const revision = useRef(0);
  const refresh = useCallback(async () => {
    const request = ++revision.current;
    try {
      const next = await api.storageSnapshot();
      if (request === revision.current) setSnapshot(next);
    } catch (err) {
      if (request === revision.current) setError(String(err));
    }
  }, [setError]);

  useEffect(() => {
    const unsubscribe = subscribeGlobalEvents({
      onReconnect: refresh,
      onStorageScanUpdated: next => {
        revision.current++;
        setSnapshot(next);
      },
    });
    void refresh();
    return () => { revision.current++; unsubscribe(); };
  }, [refresh]);

  return { snapshot, refresh };
}

function StorageCleanupDialog({
  dialogRef, targets, warnings, busy, onClose, onConfirm,
}: {
  dialogRef: React.RefObject<HTMLDialogElement | null>;
  targets: StorageEntry[];
  warnings: Record<string, string>;
  busy: boolean;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const { L } = useI18n();
  const target = targets[0];
  return (
    <dialog className="storage-confirm" ref={dialogRef} onClose={onClose}
      onKeyDown={e => e.stopPropagation()} aria-label={L("确认清理", "Confirm cleanup")}>
      {target && <>
        <h3>{L("确认清理", "Confirm cleanup")} · {targets.length === 1 ? target.name : L(targets.length + " 个工作树", targets.length + " worktrees")}</h3>
        <strong>{size(targets.reduce((total, e) => total + e.bytes, 0))}</strong>
        <div className="storage-targets">{targets.map(e => <p key={e.path}>{targets.length > 1 && <strong>{e.name} · {size(e.bytes)}<br /></strong>}{e.path}</p>)}</div>
        <p>{warnings[target.cleanKind]}</p>
        <b>{L("清理后无法撤销", "Cleanup cannot be undone")}</b>
        <div className="storage-line">
          <button className="btn" onClick={() => dialogRef.current?.close()}>{L("取消", "Cancel")}</button>
          <button className="btn" disabled={busy} onClick={onConfirm}>{L("确认清理", "Confirm cleanup")}</button>
        </div>
      </>}
    </dialog>
  );
}

function StorageSummaryCard({
  snapshot, groups, group, only, onToggleOnly, onSelectGroup,
}: {
  snapshot: StorageSnapshot;
  groups: StorageGroupInfo[];
  group: string;
  only: boolean;
  onToggleOnly: () => void;
  onSelectGroup: (next: string) => void;
}) {
  const { L } = useI18n();
  return (
    <div className="storage-card">
      <div className="storage-line">
        <div><small>{L("已统计文件大小", "Total file size")}</small><strong className="storage-total">{size(snapshot.bytes)}</strong></div>
        {snapshot.cleanBytes ? <button className="storage-link" aria-pressed={only} onClick={onToggleOnly}>
          {only ? L("仅可清理 ×", "Cleanable only ×") : L("可清理 ", "Cleanable ") + size(snapshot.cleanBytes)}
        </button> : <small>{L("暂无可清理项", "Nothing to clean")}</small>}
      </div>
      <div className="storage-meter">{groups.map(g => <span key={g.value} style={{ flex: g.bytes, background: g.color }} />)}</div>
      <div className="storage-line">{groups.map(g => <button key={g.value} aria-pressed={group === g.value}
        onClick={() => onSelectGroup(group === g.value ? "" : g.value)}><i style={{ background: g.color }} />{g.label} {size(g.bytes)}</button>)}</div>
      <div className="storage-volumes"><span><HardDrive size={13} /> {L("磁盘可用 / 总容量", "Free / total")}</span>
        {snapshot.volumes?.map(v => <span key={v.name}>{v.name} {size(v.free)} / {size(v.total)}</span>)}
      </div>
    </div>
  );
}

function StorageEntryRow({
  entry, open, busy, agents, reasons, onToggle, onReveal, onClean, onTopic, onWorks, onPlugins,
}: {
  entry: StorageEntry;
  open: boolean;
  busy: boolean;
  agents: Agent[];
  reasons: Record<string, string>;
  onToggle: () => void;
  onReveal: () => void;
  onClean: () => void;
  onTopic: (id: string) => void;
  onWorks: () => void;
  onPlugins: () => void;
}) {
  const { L } = useI18n();
  const reveal = L("在文件夹中显示", "Show in folder");
  return (
    <div className="storage-item">
      <div className="storage-line">
        <button className="storage-row" aria-expanded={open} onClick={onToggle}>
          <ChevronRight size={14} />
          <span><b>{entry.name}{entry.lifecycle && " · " + reasons[entry.lifecycle]}</b><small title={entry.path}>{entry.path}</small></span>
          {agents.filter(a => entry.agentIds?.includes(a.id)).map(a => <AgentAvatar key={a.id} agent={a} size={AVATAR_SIZE.compact} />)}
          <b>{size(entry.bytes)}</b>
        </button>
        <button className="icon-btn" title={reveal} aria-label={reveal} disabled={busy || !!entry.unreadableCount && !entry.dirs}
          onClick={onReveal}><FolderOpen size={15} /></button>
        {entry.cleanTargetId && <button className="storage-clean" disabled={busy} onClick={onClean}>{L("清理", "Clean")}</button>}
      </div>
      {entry.topicId && <button className="storage-link" onClick={() => onTopic(entry.topicId)}>{L("前往话题", "Open topic")}</button>}
      {!!entry.unreadableCount && <small>{L("无权限或无法读取", "Access denied or unreadable")} · {entry.unreadableCount}</small>}
      {open && <div className="storage-detail">
        <div>{entry.path}</div>
        <small>{reasons[entry.lifecycle]} {entry.files} {L("个文件", "files")} · {L("跳过", "Skipped")} {entry.skippedCount}</small>
        {entry.topChildren?.map(c => <div className="storage-line" key={c.name}><span>{c.name || L("其他", "Other")}</span>{size(c.bytes)}</div>)}
        <div className="storage-line">
          {entry.category === "works" && <button onClick={onWorks}>{L("前往作品库", "Open works")}</button>}
          {entry.category === "plugins" && <button onClick={onPlugins}>{L("前往插件设置", "Plugin settings")}</button>}
        </div>
      </div>}
    </div>
  );
}

function StorageGroupSection({
  groupInfo, items, expanded, busy, agents, reasons, query, only, truncated,
  onPickProject, onTogglePath, onReveal, onCleanTargets, onTopic, onWorks, onPlugins,
}: {
  groupInfo: StorageGroupInfo;
  items: StorageEntry[];
  expanded: string[];
  busy: boolean;
  agents: Agent[];
  reasons: Record<string, string>;
  query: string;
  only: boolean;
  truncated: boolean;
  onPickProject: () => void;
  onTogglePath: (path: string) => void;
  onReveal: (path: string) => void;
  onCleanTargets: (targets: StorageEntry[]) => void;
  onTopic: (id: string) => void;
  onWorks: () => void;
  onPlugins: () => void;
}) {
  const { L } = useI18n();
  if (!items.length) {
    return groupInfo.value === "worktrees" && !query && !only && !truncated ? (
      <div className="storage-line">
        <small>{L("暂无关联的 Git 项目", "No linked Git projects")}</small>
        <button className="storage-link" onClick={onPickProject}>{L("关联项目", "Link project")}</button>
      </div>
    ) : null;
  }
  const merged = mergedWorktrees(items);
  return (
    <section>
      <div className="storage-line">
        <h4>{groupInfo.label} · {items.length}</h4>
        {!!merged.length && <button className="storage-clean" disabled={busy} onClick={() => onCleanTargets(merged)}>
          {L("清理已合入项（" + merged.length + "）", "Clean merged (" + merged.length + ")")}
        </button>}
      </div>
      {groupInfo.value === "cli" && <small>{L("CLI 目录可能包含历史记录和凭证，仅供查看。", "CLI folders may contain history and credentials. Read only.")}</small>}
      <div className="storage-list">
        {items.map(e => (
          <StorageEntryRow
            key={e.path}
            entry={e}
            open={expanded.includes(e.path)}
            busy={busy}
            agents={agents}
            reasons={reasons}
            onToggle={() => onTogglePath(e.path)}
            onReveal={() => onReveal(e.path)}
            onClean={() => onCleanTargets([e])}
            onTopic={onTopic}
            onWorks={onWorks}
            onPlugins={onPlugins}
          />
        ))}
      </div>
    </section>
  );
}

function StorageStatusFeedback({
  feedbackRef, operation, receipt, toast, snapshot, busy, scanning, reasons, agents, onRescan, onTopic,
}: {
  feedbackRef: React.RefObject<HTMLDivElement | null>;
  operation?: "running" | "cleaning";
  receipt?: StorageReceipt;
  toast: string;
  snapshot?: StorageSnapshot;
  busy: boolean;
  scanning: boolean;
  reasons: Record<string, string>;
  agents: Agent[];
  onRescan: () => void;
  onTopic: (id: string) => void;
}) {
  const { L } = useI18n();
  return (
    <>
      {operation === "cleaning" && !receipt && (
        <div ref={feedbackRef} tabIndex={-1} role="status">{L("正在检查并清理…", "Checking and cleaning…")}</div>
      )}
      {receipt && (
        <div ref={feedbackRef} tabIndex={-1} role="status" className="storage-receipt">
          <div className="storage-line">
            <strong>{L("已移除 ", "Removed ") + receipt.removed + L(" 项，跳过 ", ", skipped ") + receipt.skipped.length + L(" 项", "")}</strong>
            {!!receipt.skipped.length && <button className="storage-link" disabled={busy || scanning} onClick={onRescan}>{L("重新扫描", "Rescan")}</button>}
          </div>
          {receipt.skipped.map(r => (
            <div key={r.targetId}>
              {r.name} · {reasons[r.reason ?? ""] ?? reasons.check_failed} {r.file} {r.process} {r.pid}
              {r.probeUnavailable && L("（未安装 lsof）", " (lsof unavailable)")}
              {agents.filter(a => r.agentIds?.includes(a.id)).map(a => <AgentAvatar key={a.id} agent={a} size={AVATAR_SIZE.compact} />)}
              {r.topicId && <button className="storage-link" onClick={() => onTopic(r.topicId!)}>{L("前往话题", "Open topic")}</button>}
            </div>
          ))}
        </div>
      )}
      {toast && <div className="storage-toast" role="status">{toast}</div>}
      {snapshot?.error && <div role="alert">{L("操作失败", "Operation failed")} · {snapshot.error}</div>}
      {snapshot?.status === "canceled" && <small>{L("已取消扫描", "Scan canceled")}</small>}
    </>
  );
}

function StorageEmptyOrScanning({
  scanning, snapshot, groups, busy, scanButton, onCancel,
}: {
  scanning: boolean;
  snapshot?: StorageSnapshot;
  groups: StorageGroupInfo[];
  busy: boolean;
  scanButton: React.ReactNode;
  onCancel: () => void;
}) {
  const { L } = useI18n();
  if (scanning && snapshot) {
    return (
      <div className="storage-empty" role="status">
        <progress aria-label={L("正在扫描", "Scanning")} />
        <strong>{L("正在扫描", "Scanning")} {groups.find(g => g.value === snapshot.current)?.label}</strong>
        <span>{snapshot.files.toLocaleString()} {L("个文件", "files")} · {size(snapshot.bytes)}</span>
        <button className="btn" disabled={busy} onClick={onCancel}>{L("取消扫描", "Cancel scan")}</button>
      </div>
    );
  }
  return (
    <div className="storage-empty">
      <HardDrive size={32} />
      <strong>{L("查看本机存储占用", "Check local storage")}</strong>
      <small>{L("按需扫描猫咖数据、项目工作树和 CLI 本地目录。扫描不会删除文件。", "Scan Clowder, worktrees and CLI folders on demand. Scanning never deletes files.")}</small>
      {scanButton}
    </div>
  );
}

function useStorageOperations(L: BilingualFn) {
  const [query, setQuery] = useState("");
  const [group, setGroup] = useState("");
  const [only, setOnly] = useState(false);
  const [expanded, setExpanded] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [toast, setToast] = useState("");
  const [operation, setOperation] = useState<"running" | "cleaning">();
  const [targets, setTargets] = useState<StorageEntry[]>([]);
  const [receipt, setReceipt] = useState<StorageReceipt>();
  const [picking, setPicking] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const feedback = useRef<HTMLDivElement>(null);
  const { snapshot, refresh } = useStorageSnapshot(setError);
  const target = targets[0];

  useEffect(() => {
    if (!receipt && operation !== "cleaning") return;
    feedback.current?.focus({ preventScroll: true });
    feedback.current?.scrollIntoView({ block: "start" });
  }, [receipt, operation === "cleaning"]);
  useEffect(() => { if (target) dialog.current?.showModal(); }, [target]);
  useEffect(() => {
    if (!toast) return;
    const id = setTimeout(() => setToast(""), 3800);
    return () => clearTimeout(id);
  }, [toast]);

  async function run(fn: () => Promise<unknown>, action: "running" | "cleaning" = "running") {
    setOperation(action);
    setError("");
    try { await fn(); } catch (err) { setError(String(err)); } finally { setOperation(undefined); }
  }
  function scan() {
    setReceipt(undefined); setOnly(false); setQuery(""); setGroup(""); setExpanded([]);
    void run(async () => { await api.scanStorage(); await refresh(); });
  }
  function clean() {
    setReceipt(undefined);
    dialog.current?.close();
    void run(async () => {
      if (target.cleanKind === "merged_worktree") {
        const result = await api.cleanWorktrees(targets);
        const skipped = result.results.filter(r => !r.removed).map(r => ({
          ...r, name: targets.find(e => e.cleanTargetId === r.targetId)?.name ?? "",
        }));
        setReceipt({ removed: result.results.length - skipped.length, skipped });
        if (skipped.length || snapshot?.cleanBytes === result.freedBytes) setOnly(false);
        await refresh();
        return;
      }
      const result = await api.cleanStorage(target);
      setToast(L("已释放 ", "Freed ") + size(result.freedBytes));
      await refresh();
      if (snapshot?.cleanBytes === target.bytes) setOnly(false);
    }, "cleaning");
  }

  return {
    query, setQuery, group, setGroup, only, setOnly, expanded, setExpanded,
    error, setError, toast, operation, busy: !!operation, targets, setTargets,
    receipt, picking, setPicking, dialog, feedback, snapshot, refresh, run, scan, clean,
  };
}

export function StorageSettingsTab({ agents, onRegisterProject, onClose, onWorks, onPlugins, onTopic }: Props) {
  const { L, t } = useI18n();
  const s = useStorageOperations(L);

  const { labels, reasons, warnings } = buildStorageCopy(L);
  const entries = (s.snapshot?.entries ?? []).map(e => ({
    ...e, name: e.cleanKind === "orphan_topic_dir"
      ? (e.category === "works" ? L("已删除作品的遗留目录", "Deleted work files") : L("已删除话题的遗留目录", "Deleted topic files"))
      : e.group === "clowder" && e.name ? labels[e.category] + " · " + e.name : e.name || labels[e.category] || e.category,
  }));
  const groups: StorageGroupInfo[] = [
    { value: "clowder", label: L("猫咖数据", "Clowder"), color: "var(--blue)" },
    { value: "worktrees", label: L("项目工作树", "Worktrees"), color: "var(--green)" },
    { value: "cli", label: L("CLI 本地目录", "CLI folders"), color: "var(--ink-3)" },
  ].map(g => ({ ...g, bytes: entries.reduce((sum, e) => sum + (e.group === g.value ? e.bytes : 0), 0) }));
  const rows = storageRows(entries, s.group, s.query, s.only);
  const scanning = s.snapshot?.status === "scanning";
  const hasResults = Boolean(s.snapshot && (s.snapshot.status === "done" || entries.length > 0));
  const scanButton = <button className={hasResults ? "btn" : "btn primary"} disabled={s.busy} onClick={s.scan}>
    <RefreshCw size={14} />{L("扫描占用", "Scan storage")}
  </button>;

  return <>
    <SettingsHeader title={t("settings.tab.storage")} onClose={onClose} />
    {s.error && <div className="storage-error" role="alert">
      <span>{L("操作失败", "Operation failed")} · {s.error}</span>
      <button className="icon-btn" aria-label={t("common.close")} onClick={() => s.setError("")}><X size={14} /></button>
    </div>}
    {s.picking && <div className="storage-picker">
      <FolderPickerPopover projects={[]} selectedPaths={[]} onSelectProject={() => s.setPicking(false)}
        onSelectPath={async path => { await onRegisterProject(path); s.scan(); }} onClose={() => s.setPicking(false)} />
    </div>}
    <StorageCleanupDialog dialogRef={s.dialog} targets={s.targets} warnings={warnings} busy={s.busy} onClose={() => s.setTargets([])} onConfirm={s.clean} />
    <div className="settings-body storage-body">
      <StorageStatusFeedback
        feedbackRef={s.feedback} operation={s.operation} receipt={s.receipt} toast={s.toast}
        snapshot={s.snapshot} busy={s.busy} scanning={scanning} reasons={reasons} agents={agents}
        onRescan={s.scan} onTopic={onTopic}
      />
      {scanning || !hasResults ? (
        <StorageEmptyOrScanning
          scanning={scanning} snapshot={s.snapshot} groups={groups} busy={s.busy} scanButton={scanButton}
          onCancel={() => void s.run(async () => { await api.cancelStorage(); await s.refresh(); })}
        />
      ) : (
        <>
          <div className="storage-line"><small>{L("按文件大小统计，实际占用以磁盘为准", "File sizes may differ from disk usage")}</small>{scanButton}</div>
          {s.snapshot?.truncated && <div role="alert">{L("扫描已截断，达到 50 万个文件或 30 秒上限，仅显示已扫描的内容。", "Partial results. Reached 500,000 files or 30 seconds.")}</div>}
          {!!s.snapshot?.unreadableCount && <div role="alert">{L("无法读取的项目", "Unreadable items")} · {s.snapshot.unreadableCount}</div>}
          <StorageSummaryCard
            snapshot={s.snapshot!} groups={groups} group={s.group} only={s.only}
            onToggleOnly={() => { s.setOnly(!s.only); s.setQuery(""); s.setGroup(""); }}
            onSelectGroup={s.setGroup}
          />
          <div className="storage-filter-bar">
            <SearchField variant="card" size="md" fullWidth className="storage-search" value={s.query} onChange={s.setQuery} placeholder={L("搜索名称或路径", "Search name or path")} />
            <SelectField variant="filter" defaultValue="" align="right" ariaLabel={L("按分类筛选", "Filter by category")} className="storage-filter-select" value={s.group} onChange={s.setGroup} options={[{ value: "", label: L("全部分类", "All categories") }, ...groups]} />
          </div>
          {groups.map(g => (
            (!s.group || s.group === g.value) && (
              <StorageGroupSection
                key={g.value} groupInfo={g} items={rows.filter(e => e.group === g.value)} expanded={s.expanded}
                busy={s.busy} agents={agents} reasons={reasons} query={s.query} only={s.only} truncated={Boolean(s.snapshot?.truncated)}
                onPickProject={() => s.setPicking(true)}
                onTogglePath={(p) => s.setExpanded(prev => prev.includes(p) ? prev.filter(x => x !== p) : [...prev, p])}
                onReveal={(p) => void s.run(() => api.revealStorage(p))}
                onCleanTargets={s.setTargets} onTopic={onTopic} onWorks={onWorks} onPlugins={onPlugins}
              />
            )
          ))}
          {!rows.length && (s.query || s.only || (s.group && s.group !== "worktrees")) && <small>{L("没有匹配的项目", "No matches")}</small>}
        </>
      )}
    </div>
  </>;
}
