import {
  ArrowUpRight,
  Check,
  Clock,
  FolderPlus,
  Play,
  Plus,
  Trash2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  api,
  type Agent,
  type PaseoSchedulePreview,
  type Project,
  type Schedule,
  type ScheduleRunSummary,
  type ScheduleTopicMode,
} from "../lib/api";
import { AgentAvatar } from "./AgentAvatar";
import "./SchedulesView.css";

interface SchedulesViewProps {
  agents: Agent[];
  projects: Project[];
  schedules: Schedule[];
  paseoAvailable: PaseoSchedulePreview[];
  refreshRevision: number;
  onRefresh: () => Promise<void>;
  onJumpToTopic: (topicId: string, messageId?: string) => void;
}

interface DraftState {
  isNew: boolean;
  id: string;
  name: string;
  cronExpr: string;
  timezone: string;
  prompt: string;
  agentIds: string[];
  projectPaths: string[];
  topicMode: ScheduleTopicMode;
  topicId: string;
  freshSession: boolean;
  enabled: boolean;
}

const CRON_PRESETS: { label: string; expr: string }[] = [
  { label: "每天 03:00", expr: "0 3 * * *" },
  { label: "每小时", expr: "0 * * * *" },
  { label: "每 2 小时", expr: "0 */2 * * *" },
  { label: "每周一 09:00", expr: "0 9 * * 1" },
  { label: "工作日 09:30", expr: "30 9 * * 1-5" },
];

export function humanizeCron(expr: string): string {
  const s = expr.trim();
  const preset = CRON_PRESETS.find((p) => p.expr === s);
  if (preset) return preset.label;
  const parts = s.split(/\s+/);
  if (parts.length !== 5) return s;
  const [min, hour, dom, mon, dow] = parts;
  if (dom === "*" && mon === "*" && dow === "*") {
    if (/^\d+$/.test(min) && /^\d+$/.test(hour)) {
      return `每天 ${hour.padStart(2, "0")}:${min.padStart(2, "0")}`;
    }
    if (min === "0" && hour.startsWith("*/")) {
      return `每 ${hour.slice(2)} 小时`;
    }
    if (min.startsWith("*/") && hour === "*") {
      return `每 ${min.slice(2)} 分钟`;
    }
  }
  return s;
}

function formatCountdown(iso?: string): string {
  if (!iso) return "";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "";
  const diffMin = Math.round((t - Date.now()) / 60000);
  if (diffMin <= 0) return "即将触发";
  if (diffMin < 60) return `${diffMin} 分钟后`;
  const diffHr = Math.round(diffMin / 60);
  if (diffHr < 48) return `${diffHr} 小时后`;
  const diffDay = Math.round(diffHr / 24);
  return `${diffDay} 天后`;
}

function formatDateTime(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  const hh = String(d.getHours()).padStart(2, "0");
  const mi = String(d.getMinutes()).padStart(2, "0");
  return `${mm}-${dd} ${hh}:${mi}`;
}

function tildePath(p: string): string {
  return p.replace(/^\/Users\/[^/]+(?=\/|$)/, "~").replace(/^\/home\/[^/]+(?=\/|$)/, "~");
}

function scheduleToDraft(s: Schedule): DraftState {
  return {
    isNew: false,
    id: s.id,
    name: s.name,
    cronExpr: s.cronExpr,
    timezone: s.timezone || "Asia/Shanghai",
    prompt: s.prompt,
    agentIds: [...(s.agentIds ?? [])],
    projectPaths: [...(s.projectPaths ?? [])],
    topicMode: s.topicMode === "new" ? "new" : "reuse",
    topicId: s.topicId ?? "",
    freshSession: s.freshSession,
    enabled: s.enabled,
  };
}

function createEmptyDraft(agents: Agent[], projects: Project[]): DraftState {
  const firstAvail = agents.find((a) => a.available);
  return {
    isNew: true,
    id: "__new__",
    name: "",
    cronExpr: "0 3 * * *",
    timezone: "Asia/Shanghai",
    prompt: "",
    agentIds: firstAvail ? [firstAvail.id] : [],
    projectPaths: projects[0]?.path ? [projects[0].path] : [],
    topicMode: "reuse",
    topicId: "",
    freshSession: true,
    enabled: true,
  };
}

export function SchedulesView({
  agents,
  projects,
  schedules,
  paseoAvailable,
  refreshRevision,
  onRefresh,
  onJumpToTopic,
}: SchedulesViewProps) {
  const [selectedId, setSelectedId] = useState<string>("");
  const [draft, setDraft] = useState<DraftState | null>(null);
  const [runs, setRuns] = useState<ScheduleRunSummary[]>([]);
  const [saving, setSaving] = useState(false);
  const [runningNow, setRunningNow] = useState(false);
  const [importing, setImporting] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [feedback, setFeedback] = useState<{ kind: "ok" | "error"; text: string } | null>(null);

  const availableAgents = useMemo(() => agents.filter((a) => a.available), [agents]);
  const agentMap = useMemo(() => {
    const map = new Map<string, Agent>();
    for (const a of agents) map.set(a.id, a);
    return map;
  }, [agents]);

  const unimportedPaseoCount = useMemo(
    () => paseoAvailable.filter((p) => !p.alreadyImported).length,
    [paseoAvailable],
  );

  // Sync selection when schedules load or change.
  useEffect(() => {
    if (draft?.isNew) return;
    if (schedules.length === 0) {
      setSelectedId("");
      setDraft(null);
      return;
    }
    const found = schedules.find((s) => s.id === selectedId) ?? schedules[0];
    if (found && found.id !== selectedId) {
      setSelectedId(found.id);
      setDraft(scheduleToDraft(found));
      setConfirmDelete(false);
      setFeedback(null);
    } else if (found && draft && draft.id === found.id) {
      // Keep unsaved text edits if dirty; otherwise refresh metadata.
      const dirty =
        draft.name !== found.name ||
        draft.cronExpr !== found.cronExpr ||
        draft.timezone !== (found.timezone || "Asia/Shanghai") ||
        draft.prompt !== found.prompt ||
        draft.topicMode !== found.topicMode ||
        draft.freshSession !== found.freshSession ||
        JSON.stringify(draft.agentIds) !== JSON.stringify(found.agentIds ?? []) ||
        JSON.stringify(draft.projectPaths) !== JSON.stringify(found.projectPaths ?? []);
      if (!dirty) {
        setDraft(scheduleToDraft(found));
      }
    } else if (found && !draft) {
      setDraft(scheduleToDraft(found));
    }
  }, [schedules, selectedId, draft]);

  const selectedSchedule = useMemo(
    () => schedules.find((s) => s.id === selectedId) ?? null,
    [schedules, selectedId],
  );

  const loadRuns = useCallback(async (id: string) => {
    if (!id || id === "__new__") {
      setRuns([]);
      return;
    }
    try {
      const res = await api.listScheduleRuns(id);
      setRuns(res.runs ?? []);
    } catch {
      setRuns([]);
    }
  }, []);

  useEffect(() => {
    if (!selectedId || draft?.isNew) {
      setRuns([]);
      return;
    }
    void loadRuns(selectedId);
  }, [selectedId, draft?.isNew, refreshRevision, loadRuns]);

  const isDirty = useMemo(() => {
    if (!draft) return false;
    if (draft.isNew) return true;
    if (!selectedSchedule) return false;
    return (
      draft.name !== selectedSchedule.name ||
      draft.cronExpr !== selectedSchedule.cronExpr ||
      draft.timezone !== (selectedSchedule.timezone || "Asia/Shanghai") ||
      draft.prompt !== selectedSchedule.prompt ||
      draft.topicMode !== selectedSchedule.topicMode ||
      draft.freshSession !== selectedSchedule.freshSession ||
      draft.enabled !== selectedSchedule.enabled ||
      JSON.stringify(draft.agentIds) !== JSON.stringify(selectedSchedule.agentIds ?? []) ||
      JSON.stringify(draft.projectPaths) !== JSON.stringify(selectedSchedule.projectPaths ?? [])
    );
  }, [draft, selectedSchedule]);

  const handleStartNew = () => {
    setSelectedId("__new__");
    setDraft(createEmptyDraft(agents, projects));
    setConfirmDelete(false);
    setFeedback(null);
  };

  const handleSelect = (s: Schedule) => {
    setSelectedId(s.id);
    setDraft(scheduleToDraft(s));
    setConfirmDelete(false);
    setFeedback(null);
  };

  const handleSave = async () => {
    if (!draft || saving) return;
    if (!draft.name.trim()) {
      setFeedback({ kind: "error", text: "请填写任务名称" });
      return;
    }
    if (!draft.prompt.trim()) {
      setFeedback({ kind: "error", text: "请填写执行指令 Prompt" });
      return;
    }
    setSaving(true);
    setFeedback(null);
    try {
      if (draft.isNew) {
        const created = await api.createSchedule({
          name: draft.name.trim(),
          cronExpr: draft.cronExpr.trim(),
          timezone: draft.timezone.trim() || "Asia/Shanghai",
          prompt: draft.prompt.trim(),
          agentIds: draft.agentIds,
          projectPaths: draft.projectPaths,
          topicMode: draft.topicMode,
          freshSession: draft.freshSession,
          enabled: draft.enabled,
        });
        setSelectedId(created.id);
        setDraft(scheduleToDraft(created));
        await onRefresh();
        setFeedback({ kind: "ok", text: "已创建定时任务" });
      } else {
        const updated = await api.updateSchedule(draft.id, {
          name: draft.name.trim(),
          cronExpr: draft.cronExpr.trim(),
          timezone: draft.timezone.trim() || "Asia/Shanghai",
          prompt: draft.prompt.trim(),
          agentIds: draft.agentIds,
          projectPaths: draft.projectPaths,
          topicMode: draft.topicMode,
          freshSession: draft.freshSession,
          enabled: draft.enabled,
        });
        setDraft(scheduleToDraft(updated));
        await onRefresh();
        setFeedback({ kind: "ok", text: "已保存" });
      }
    } catch (e) {
      setFeedback({ kind: "error", text: e instanceof Error ? e.message : "保存失败" });
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (s: Schedule) => {
    try {
      const updated = await api.updateSchedule(s.id, { enabled: !s.enabled });
      if (draft && draft.id === s.id && !draft.isNew) {
        setDraft((prev) => (prev ? { ...prev, enabled: updated.enabled } : prev));
      }
      await onRefresh();
    } catch (e) {
      setFeedback({ kind: "error", text: e instanceof Error ? e.message : "切换状态失败" });
    }
  };

  const handleRunNow = async () => {
    if (!draft || draft.isNew || runningNow) return;
    if (isDirty) {
      await handleSave();
    }
    setRunningNow(true);
    setFeedback(null);
    try {
      const res = await api.runScheduleNow(draft.id);
      await onRefresh();
      await loadRuns(draft.id);
      setFeedback({ kind: "ok", text: "已唤醒成员执行，结果将写入对应话题" });
      if (res.topicId && draft.topicMode === "reuse") {
        setDraft((prev) => (prev ? { ...prev, topicId: res.topicId } : prev));
      }
    } catch (e) {
      setFeedback({ kind: "error", text: e instanceof Error ? e.message : "触发失败" });
    } finally {
      setRunningNow(false);
    }
  };

  const handleDelete = async () => {
    if (!draft || draft.isNew) {
      setDraft(schedules[0] ? scheduleToDraft(schedules[0]) : null);
      setSelectedId(schedules[0]?.id ?? "");
      return;
    }
    if (!confirmDelete) {
      setConfirmDelete(true);
      return;
    }
    try {
      await api.deleteSchedule(draft.id);
      setConfirmDelete(false);
      setSelectedId("");
      setDraft(null);
      await onRefresh();
    } catch (e) {
      setFeedback({ kind: "error", text: e instanceof Error ? e.message : "删除失败" });
    }
  };

  const handleImportPaseo = async () => {
    if (importing) return;
    setImporting(true);
    setFeedback(null);
    try {
      const res = await api.importPaseoSchedules();
      await onRefresh();
      if (res.imported.length > 0) {
        setSelectedId(res.imported[0].id);
        setDraft(scheduleToDraft(res.imported[0]));
        setFeedback({ kind: "ok", text: `已从 Paseo 导入 ${res.imported.length} 个定时任务` });
      } else {
        setFeedback({ kind: "ok", text: "Paseo 中的定时任务均已导入" });
      }
    } catch (e) {
      setFeedback({ kind: "error", text: e instanceof Error ? e.message : "导入失败" });
    } finally {
      setImporting(false);
    }
  };

  const handlePickProjectDir = async () => {
    if (!draft) return;
    try {
      const res = await api.pickFolder();
      if (res.path && !draft.projectPaths.includes(res.path)) {
        setDraft({ ...draft, projectPaths: [...draft.projectPaths, res.path] });
      }
    } catch {
      // User cancelled native picker
    }
  };

  const toggleDraftAgent = (agentId: string) => {
    if (!draft) return;
    const exists = draft.agentIds.includes(agentId);
    setDraft({
      ...draft,
      agentIds: exists
        ? draft.agentIds.filter((id) => id !== agentId)
        : [...draft.agentIds, agentId],
    });
  };

  const statusDotClass = (s: Schedule) => {
    if (s.lastStatus === "running") return "sched-dot is-running";
    if (!s.enabled) return "sched-dot";
    if (s.lastStatus === "error") return "sched-dot is-error";
    return "sched-dot is-enabled";
  };

  return (
    <section className="sched-island" aria-label="定时任务">
      <header className="sched-topbar">
        <div className="sched-topbar-left">
          <span className="sched-topbar-title">定时任务</span>
          <span className="sched-topbar-sub">
            共 {schedules.length} 项 · 休眠错过默认跳过
          </span>
        </div>
        <div className="sched-topbar-actions">
          {paseoAvailable.length > 0 && (
            <button
              type="button"
              className="sched-btn"
              disabled={importing || unimportedPaseoCount === 0}
              onClick={() => void handleImportPaseo()}
              title={
                unimportedPaseoCount > 0
                  ? `发现 ${unimportedPaseoCount} 个未导入的 Paseo 定时任务`
                  : "Paseo 定时任务已全部导入"
              }
            >
              {unimportedPaseoCount > 0
                ? `导入 Paseo (${unimportedPaseoCount})`
                : "Paseo 已导入"}
            </button>
          )}
          <button type="button" className="sched-btn is-primary" onClick={handleStartNew}>
            <Plus size={14} />
            <span>新建定时任务</span>
          </button>
        </div>
      </header>

      <div className="sched-layout">
        <aside className="sched-rail">
          <div className="sched-rail-list">
            {draft?.isNew && (
              <div className="sched-rail-item is-selected">
                <div className="sched-rail-top">
                  <span className="sched-dot is-enabled" />
                  <span className="sched-rail-name">{draft.name.trim() || "未命名定时任务"}</span>
                </div>
                <div className="sched-rail-meta">
                  <span>{humanizeCron(draft.cronExpr)} · 草稿</span>
                </div>
              </div>
            )}
            {schedules.map((s) => {
              const selected = !draft?.isNew && s.id === selectedId;
              const countdown = s.enabled ? formatCountdown(s.nextRunAt) : "已暂停";
              return (
                <div
                  key={s.id}
                  className={`sched-rail-item${selected ? " is-selected" : ""}${!s.enabled ? " is-paused" : ""}`}
                  onClick={() => handleSelect(s)}
                >
                  <div className="sched-rail-top">
                    <span className={statusDotClass(s)} />
                    <span className="sched-rail-name">{s.name}</span>
                    <button
                      type="button"
                      className={`sched-switch${s.enabled ? " is-on" : ""}`}
                      aria-label={s.enabled ? `暂停 ${s.name}` : `启用 ${s.name}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleToggleEnabled(s);
                      }}
                    />
                  </div>
                  <div className="sched-rail-meta">
                    <span>
                      {humanizeCron(s.cronExpr)}
                      {countdown ? ` · ${countdown}` : ""}
                    </span>
                    <span className="sched-rail-avatars">
                      {s.agentIds.map((aid) => {
                        const ag = agentMap.get(aid);
                        return ag ? <AgentAvatar key={aid} agent={ag} size={17} /> : null;
                      })}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        </aside>

        <div
          className="sched-detail"
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
              e.preventDefault();
              void handleSave();
            }
          }}
        >
          {!draft ? (
            <div className="sched-empty">
              <div className="sched-empty-icon">
                <Clock size={20} />
              </div>
              <div className="sched-empty-title">还没有定时任务</div>
              <div className="sched-empty-desc">
                到点后会自动往对应话题发送指令并唤醒成员，运行中在左栏亮蓝点、完成后亮未读提醒。
              </div>
              <div className="sched-row">
                {unimportedPaseoCount > 0 && (
                  <button
                    type="button"
                    className="sched-btn"
                    onClick={() => void handleImportPaseo()}
                  >
                    从 Paseo 导入 ({unimportedPaseoCount})
                  </button>
                )}
                <button type="button" className="sched-btn is-primary" onClick={handleStartNew}>
                  <Plus size={14} />
                  <span>新建定时任务</span>
                </button>
              </div>
            </div>
          ) : (
            <>
              <div className="sched-detail-head">
                <div className="sched-name-wrap">
                  {selectedSchedule && <span className={statusDotClass(selectedSchedule)} />}
                  <input
                    className="sched-name-input"
                    value={draft.name}
                    placeholder="输入定时任务名称（如：每日夜间教训复盘）"
                    onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  />
                  {selectedSchedule?.lastStatus === "running" && (
                    <span className="sched-chip is-active">执行中</span>
                  )}
                  {selectedSchedule?.lastStatus === "error" && (
                    <span className="sched-chip is-danger" title={selectedSchedule.lastError}>
                      上次出错
                    </span>
                  )}
                </div>
                <div className="sched-head-actions">
                  {!draft.isNew && (
                    <button
                      type="button"
                      className="sched-btn"
                      disabled={runningNow}
                      onClick={() => void handleRunNow()}
                    >
                      <Play size={12} />
                      <span>{runningNow ? "唤醒中…" : "立即跑一次"}</span>
                    </button>
                  )}
                  <button
                    type="button"
                    className={`sched-switch${draft.enabled ? " is-on" : ""}`}
                    aria-label="启用定时任务"
                    onClick={() => setDraft({ ...draft, enabled: !draft.enabled })}
                  />
                  <button
                    type="button"
                    className={`sched-btn${confirmDelete ? " is-danger" : ""}`}
                    onClick={() => void handleDelete()}
                  >
                    <Trash2 size={13} />
                    <span>{draft.isNew ? "取消" : confirmDelete ? "确认删除" : "删除"}</span>
                  </button>
                </div>
              </div>

              <div className="sched-form-grid">
                <div className="sched-label">执行周期</div>
                <div className="sched-field">
                  <div className="sched-row">
                    {CRON_PRESETS.map((p) => (
                      <button
                        key={p.expr}
                        type="button"
                        className={`sched-chip is-clickable${draft.cronExpr.trim() === p.expr ? " is-active" : ""}`}
                        onClick={() => setDraft({ ...draft, cronExpr: p.expr })}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
                  <div className="sched-row">
                    <input
                      className="sched-input is-mono"
                      style={{ width: 150 }}
                      value={draft.cronExpr}
                      placeholder="0 3 * * *"
                      onChange={(e) => setDraft({ ...draft, cronExpr: e.target.value })}
                    />
                    <input
                      className="sched-input is-mono"
                      style={{ width: 140 }}
                      value={draft.timezone}
                      placeholder="Asia/Shanghai"
                      onChange={(e) => setDraft({ ...draft, timezone: e.target.value })}
                    />
                    {selectedSchedule?.nextRunAt && draft.enabled && (
                      <span className="sched-chip is-active">
                        下次：{formatDateTime(selectedSchedule.nextRunAt)}（
                        {formatCountdown(selectedSchedule.nextRunAt)}）
                      </span>
                    )}
                    <span className="sched-chip">休眠错过：跳过等下次</span>
                  </div>
                </div>

                <div className="sched-label">执行成员</div>
                <div className="sched-field">
                  <div className="sched-av-grid" role="group" aria-label="选择执行成员">
                    {availableAgents.map((a) => {
                      const active = draft.agentIds.includes(a.id);
                      const hasAny = draft.agentIds.length > 0;
                      return (
                        <button
                          key={a.id}
                          type="button"
                          className={`sched-av-btn${active ? " is-active" : hasAny ? " is-dim" : " is-idle"}`}
                          aria-pressed={active}
                          title={
                            active
                              ? `${a.displayName}（已选 · 点击取消）`
                              : `${a.displayName}（点击加入）`
                          }
                          onClick={() => toggleDraftAgent(a.id)}
                        >
                          <AgentAvatar agent={a} size={26} />
                          {active && (
                            <span className="sched-av-check" aria-hidden="true">
                              <Check size={8} strokeWidth={3} />
                            </span>
                          )}
                        </button>
                      );
                    })}
                    {draft.agentIds.length === 0 && (
                      <span className="sched-msg">未指定时按话题默认成员唤醒</span>
                    )}
                  </div>
                </div>

                <div className="sched-label">目标话题</div>
                <div className="sched-field">
                  <div className="sched-row">
                    <div className="sched-seg" role="group" aria-label="目标话题模式">
                      <button
                        type="button"
                        className={draft.topicMode === "reuse" ? "is-on" : ""}
                        onClick={() => setDraft({ ...draft, topicMode: "reuse" })}
                      >
                        复用固定话题
                      </button>
                      <button
                        type="button"
                        className={draft.topicMode === "new" ? "is-on" : ""}
                        onClick={() => setDraft({ ...draft, topicMode: "new" })}
                      >
                        每次新建话题
                      </button>
                    </div>
                    {draft.topicMode === "reuse" && draft.topicId && (
                      <button
                        type="button"
                        className="sched-link"
                        onClick={() => onJumpToTopic(draft.topicId)}
                      >
                        <span>打开绑定话题</span>
                        <ArrowUpRight size={13} />
                      </button>
                    )}
                    {draft.topicMode === "reuse" && !draft.topicId && (
                      <span className="sched-msg">首次触发时自动创建并绑定话题</span>
                    )}
                    {draft.topicMode === "new" && (
                      <span className="sched-msg">每次触发新建「任务名 · MM-DD」独立话题</span>
                    )}
                  </div>
                  {draft.topicMode === "reuse" && (
                    <label className="sched-check">
                      <input
                        type="checkbox"
                        checked={draft.freshSession}
                        onChange={(e) => setDraft({ ...draft, freshSession: e.target.checked })}
                      />
                      <span>每次触发重置成员 CLI 会话（保留同一话题时间线，上下文不膨胀）</span>
                    </label>
                  )}
                </div>

                <div className="sched-label">关联项目</div>
                <div className="sched-field">
                  <div className="sched-row">
                    {draft.projectPaths.map((p) => (
                      <span key={p} className="sched-path-tag" title={p}>
                        <span>{tildePath(p)}</span>
                        <button
                          type="button"
                          className="sched-path-del"
                          aria-label={`移除 ${p}`}
                          onClick={() =>
                            setDraft({
                              ...draft,
                              projectPaths: draft.projectPaths.filter((x) => x !== p),
                            })
                          }
                        >
                          <X size={12} />
                        </button>
                      </span>
                    ))}
                    {projects.length > 0 && (
                      <select
                        className="sched-select"
                        value=""
                        onChange={(e) => {
                          const p = e.target.value;
                          if (p && !draft.projectPaths.includes(p)) {
                            setDraft({ ...draft, projectPaths: [...draft.projectPaths, p] });
                          }
                        }}
                      >
                        <option value="">+ 从工作区添加项目…</option>
                        {projects
                          .filter((p) => !draft.projectPaths.includes(p.path))
                          .map((p) => (
                            <option key={p.id} value={p.path}>
                              {p.name} ({tildePath(p.path)})
                            </option>
                          ))}
                      </select>
                    )}
                    <button
                      type="button"
                      className="sched-btn"
                      onClick={() => void handlePickProjectDir()}
                    >
                      <FolderPlus size={13} />
                      <span>选择目录</span>
                    </button>
                  </div>
                </div>

                <div className="sched-label">指令 Prompt</div>
                <div className="sched-field">
                  <textarea
                    className="sched-textarea"
                    value={draft.prompt}
                    placeholder="定时到达时发给成员的执行指令（以主人一等指令执行）"
                    onChange={(e) => setDraft({ ...draft, prompt: e.target.value })}
                  />
                  <div className="sched-save-bar">
                    <span
                      className={`sched-msg${feedback?.kind === "error" ? " is-error" : feedback?.kind === "ok" ? " is-ok" : ""}`}
                    >
                      {feedback?.text ?? (isDirty ? "有未保存更改（⌘S 保存）" : "")}
                    </span>
                    <button
                      type="button"
                      className="sched-btn is-primary"
                      disabled={saving || (!draft.isNew && !isDirty)}
                      onClick={() => void handleSave()}
                    >
                      {saving ? "保存中…" : draft.isNew ? "创建定时任务" : "保存更改"}
                    </button>
                  </div>
                </div>
              </div>

              {!draft.isNew && (
                <div className="sched-runs">
                  <div className="sched-runs-title">最近触发记录（结果留在对应话题中）</div>
                  {runs.length === 0 ? (
                    <div className="sched-msg">暂无触发记录，可点击右上角「立即跑一次」验证。</div>
                  ) : (
                    runs.map((r) => (
                      <div key={r.messageId} className="sched-run-row">
                        <span
                          className={`sched-dot${r.status === "running" ? " is-running" : r.status === "error" ? " is-error" : " is-enabled"}`}
                        />
                        <span className="sched-run-time">{formatDateTime(r.triggeredAt)}</span>
                        {r.manual && <span className="sched-chip">手动</span>}
                        <span className="sched-run-summary" title={r.summary}>
                          {r.summary}
                        </span>
                        <button
                          type="button"
                          className="sched-link"
                          onClick={() => onJumpToTopic(r.topicId, r.messageId)}
                        >
                          <span>进话题</span>
                          <ArrowUpRight size={13} />
                        </button>
                      </div>
                    ))
                  )}
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </section>
  );
}
