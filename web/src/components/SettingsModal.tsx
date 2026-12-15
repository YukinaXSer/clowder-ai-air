import {
  Bell,
  BellOff,
  BellRing,
  Camera,
  Check,
  ChevronDown,
  ChevronRight,
  ImagePlus,
  KeyRound,
  LogIn,
  Monitor,
  Moon,
  Plus,
  RefreshCw,
  Settings,
  Sun,
  Trash2,
  Users,
  Volume2,
  Webhook,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type Agent,
  type DetectedHarness,
  type Project,
} from "../lib/api";
import {
  getDesktopBridgeInfo,
  isDesktopApp,
  openDesktopNotificationSettings,
} from "../lib/desktopBridge";
import {
  getDesktopPermissionState,
  playAlertSound,
  refreshDesktopPermissionState,
  requestDesktopPermission,
  sendPreviewDesktopNotification,
  subscribeDesktopPermissionChange,
  type DesktopPermissionState,
  type NotificationKind,
  type NotificationPrefs,
  type SoundVolume,
} from "../lib/notifications";
import { AccountsSettingsTab } from "./AccountsSettingsTab";
import { IngressSettingsTab } from "./IngressSettingsTab";
import type { HarnessLoginRequest } from "./HarnessLoginModal";
import {
  AgentAvatar,
  HarnessGlyph,
  getHarnessInfo,
  resizeImageToAvatarDataURL,
  syncDetectedHarnesses,
} from "./AgentAvatar";
import {
  ModelPickerPopover,
  formatEffortShort,
  getDisplayModelTitle,
  resolveHarnessModelOptions,
} from "./ModelPickerPopover";
import "./SettingsModal.css";

export type ThemePref = "light" | "dark" | "system";
export type SettingsTab = "general" | "members" | "accounts" | "events";

interface SettingsModalProps {
  agents: Agent[];
  projects?: Project[];
  themePref: ThemePref;
  notificationPrefs: NotificationPrefs;
  initialTab?: SettingsTab;
  harnessesRefreshTick?: number;
  onChangeTheme: (pref: ThemePref) => void;
  onChangeNotificationPrefs: (next: NotificationPrefs) => void;
  onAgentsChanged: () => Promise<void>;
  onRequestHarnessLogin?: (req: HarnessLoginRequest) => void;
  onClose: () => void;
}

const TAB_TITLES: Record<SettingsTab, string> = {
  general: "通用",
  members: "团队成员",
  accounts: "账号",
  events: "外部事件收件口",
};

function deriveMentionHandle(displayName: string): string {
  return displayName.trim().replace(/\s+/g, "-");
}

export function SettingsModal({
  agents,
  projects = [],
  themePref,
  notificationPrefs,
  initialTab = "general",
  harnessesRefreshTick = 0,
  onChangeTheme,
  onChangeNotificationPrefs,
  onAgentsChanged,
  onRequestHarnessLogin,
  onClose,
}: SettingsModalProps) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [desktopPerm, setDesktopPerm] = useState<DesktopPermissionState>(() =>
    getDesktopPermissionState(),
  );
  const [testNoticeMsg, setTestNoticeMsg] = useState("");
  const [testSent, setTestSent] = useState(false);
  const [testRingKey, setTestRingKey] = useState(0);
  const testSentTimerRef = useRef<number | null>(null);

  // Local CLI Harness detection
  const [harnesses, setHarnesses] = useState<DetectedHarness[]>([]);
  const [scanning, setScanning] = useState(false);
  const [syncingDetected, setSyncingDetected] = useState(false);
  const [scanFeedback, setScanFeedback] = useState("");

  // Plan C Master-Detail member state + popovers
  const [selectedId, setSelectedId] = useState<string>(() => agents[0]?.id ?? "");
  const [draft, setDraft] = useState<Agent | null>(null);
  const [aliasesText, setAliasesText] = useState("");
  const [openPop, setOpenPop] = useState<
    "none" | "add" | "avatar" | "harness" | "model"
  >("none");
  const [savingMember, setSavingMember] = useState(false);
  const [memberNotice, setMemberNotice] = useState("");
  const [memberErr, setMemberErr] = useState("");
  const avatarFileInputRef = useRef<HTMLInputElement>(null);
  const modelTriggerRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (openPop !== "none") {
          setOpenPop("none");
          return;
        }
        onClose();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose, openPop]);

  const desktopApp = isDesktopApp();
  const canOpenDesktopSettings = Boolean(getDesktopBridgeInfo()?.canOpenSettings);

  useEffect(() => {
    const syncPerm = () => {
      if (desktopApp) {
        void refreshDesktopPermissionState().then(setDesktopPerm);
      } else {
        setDesktopPerm(getDesktopPermissionState());
      }
    };
    syncPerm();
    const unsub = subscribeDesktopPermissionChange(setDesktopPerm);
    window.addEventListener("focus", syncPerm);
    document.addEventListener("visibilitychange", syncPerm);
    return () => {
      unsub();
      window.removeEventListener("focus", syncPerm);
      document.removeEventListener("visibilitychange", syncPerm);
    };
  }, [desktopApp]);

  const handleEnableDesktop = async () => {
    setTestNoticeMsg("");
    const res = await requestDesktopPermission();
    setDesktopPerm(res);
    if (res === "granted") {
      onChangeNotificationPrefs({ ...notificationPrefs, desktopEnabled: true, muted: false });
      await sendPreviewDesktopNotification({
        title: "Clowder AI 桌面通知已开启",
        body: "当成员 @你、运行出错或后台任务完成时，会在这里提醒你。",
        autoCloseMs: 4500,
      });
    } else if (res === "denied") {
      setTestNoticeMsg(
        desktopApp
          ? canOpenDesktopSettings
            ? "系统通知权限未开启，请点右侧「打开系统设置」重新允许"
            : "系统通知权限已关闭，请在系统设置中允许 Clowder AI 发送通知"
          : "浏览器已拦截通知权限，请点地址栏左侧图标重新允许",
      );
    }
  };

  const handleOpenDesktopSettings = async () => {
    setTestNoticeMsg("");
    const ok = await openDesktopNotificationSettings();
    if (ok) {
      setTestNoticeMsg("已打开系统通知设置，允许 Clowder AI 后返回窗口即自动生效");
    } else {
      setTestNoticeMsg("无法自动打开系统设置，请手动前往「系统设置 → 通知 → Clowder AI」开启");
    }
  };

  useEffect(() => {
    return () => {
      if (testSentTimerRef.current !== null) {
        window.clearTimeout(testSentTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (!notificationPrefs.desktopEnabled) {
      if (testSentTimerRef.current !== null) {
        window.clearTimeout(testSentTimerRef.current);
        testSentTimerRef.current = null;
      }
      setTestSent(false);
    }
  }, [notificationPrefs.desktopEnabled]);

  const handleTestDesktop = async () => {
    setTestNoticeMsg("");
    if (desktopPerm !== "granted") return;
    const ok = await sendPreviewDesktopNotification({
      title: "测试通知 · Clowder AI",
      body: "Claude @了你：这是一条桌面通知预览，点击可回到猫咖窗口",
    });
    if (ok) {
      if (notificationPrefs.soundEnabled) {
        playAlertSound("ping", notificationPrefs.soundVolume);
      }
      setTestSent(true);
      setTestRingKey((k) => k + 1);
      if (testSentTimerRef.current !== null) {
        window.clearTimeout(testSentTimerRef.current);
      }
      testSentTimerRef.current = window.setTimeout(() => {
        setTestSent(false);
        testSentTimerRef.current = null;
      }, 2200);
    } else {
      if (testSentTimerRef.current !== null) {
        window.clearTimeout(testSentTimerRef.current);
        testSentTimerRef.current = null;
      }
      setTestSent(false);
      setTestNoticeMsg(
        desktopApp
          ? "发送失败，请检查系统通知设置是否允许 Clowder AI 提醒"
          : "发送失败，请检查系统通知中心是否开启了浏览器提醒",
      );
    }
  };

  const handleSoundSelect = (val: "off" | SoundVolume) => {
    if (val === "off") {
      onChangeNotificationPrefs({ ...notificationPrefs, soundEnabled: false });
      return;
    }
    onChangeNotificationPrefs({
      ...notificationPrefs,
      soundEnabled: true,
      soundVolume: val,
    });
    playAlertSound("ping", val);
  };

  const handleToggleEvent = (kind: NotificationKind, checked: boolean) => {
    onChangeNotificationPrefs({
      ...notificationPrefs,
      events: {
        ...notificationPrefs.events,
        [kind]: checked,
      },
    });
  };

  const desktopSubtext = (() => {
    switch (desktopPerm) {
      case "granted":
        return notificationPrefs.desktopEnabled
          ? "已授权，后台触发提醒时弹出系统通知，点击直达对应话题"
          : desktopApp
            ? "已获系统通知授权，当前已关闭桌面弹窗"
            : "已获浏览器授权，当前已关闭桌面弹窗";
      case "default":
        return desktopApp
          ? "首次开启时将请求系统通知权限，未授权前仅播放提示音"
          : "首次开启时请求浏览器权限，未授权前仅播放提示音与标题角标";
      case "denied":
        return desktopApp
          ? "系统已关闭 Clowder AI 通知权限，请在系统设置中重新允许"
          : "已被浏览器拦截，请在地址栏左侧站点设置中重新允许通知";
      case "insecure":
        return "当前为非 HTTPS / 非 localhost 访问，浏览器禁用桌面通知（提示音与标题角标仍可用）";
      default:
        return desktopApp
          ? "当前运行方式不支持系统通知，请通过已安装的桌面应用打开"
          : "当前浏览器不支持桌面通知 API";
    }
  })();

  const eventRows: { kind: NotificationKind; title: string; desc: string }[] = [
    {
      kind: "ping",
      title: "@我 / 等你回复",
      desc: "成员调用 clowder ping 主动 @ 你，或外部事件进入「待我回复」",
    },
    {
      kind: "error",
      title: "运行出错 / 需要重登",
      desc: "成员异常中断、自动重试耗尽或本机 CLI 登录凭证过期",
    },
    {
      kind: "done",
      title: "后台任务完成",
      desc: "话题内整轮所有成员回复收工（手动停止不触发）",
    },
    {
      kind: "work",
      title: "新作品交稿",
      desc: "成员发布新版本交互原型、图表或文档作品",
    },
  ];

  const loadHarnesses = async (refresh = false) => {
    setScanning(true);
    try {
      const list = await api.listHarnesses(refresh);
      syncDetectedHarnesses(list);
      setHarnesses(list);
    } catch {
      // keep existing fallback
    } finally {
      setScanning(false);
    }
  };

  useEffect(() => {
    void loadHarnesses(false);
  }, []);

  useEffect(() => {
    if (harnessesRefreshTick > 0) {
      void loadHarnesses(true);
    }
  }, [harnessesRefreshTick]);

  useEffect(() => {
    if (agents.length === 0) {
      setSelectedId("");
      setDraft(null);
      return;
    }
    if (!selectedId || !agents.some((a) => a.id === selectedId)) {
      setSelectedId(agents[0].id);
    }
  }, [agents, selectedId]);

  const selectedAgent = useMemo(
    () => agents.find((a) => a.id === selectedId) ?? null,
    [agents, selectedId],
  );

  useEffect(() => {
    if (!selectedAgent) {
      setDraft(null);
      return;
    }
    setDraft({ ...selectedAgent, reasoningEffort: selectedAgent.reasoningEffort ?? "" });
    setAliasesText(selectedAgent.aliases.join(", "));
    setOpenPop("none");
    setMemberNotice("");
    setMemberErr("");
  }, [selectedAgent]);

  const installedHarnesses = useMemo(() => harnesses.filter((h) => h.installed), [harnesses]);
  const missingHarnesses = useMemo(() => harnesses.filter((h) => !h.installed), [harnesses]);
  const unaddedInstalledHarnesses = useMemo(
    () => installedHarnesses.filter((h) => !agents.some((a) => a.adapter === h.id)),
    [installedHarnesses, agents],
  );

  const currentHarness = useMemo(
    () => (draft ? harnesses.find((h) => h.id === draft.adapter) : undefined),
    [harnesses, draft],
  );

  const currentModelOptions = useMemo(() => {
    if (!draft) return [];
    return resolveHarnessModelOptions(currentHarness, draft.adapter);
  }, [currentHarness, draft]);

  const selectedModelOption = useMemo(() => {
    if (!draft || !draft.model) return null;
    return currentModelOptions.find((m) => m.id === draft.model) ?? null;
  }, [currentModelOptions, draft]);

  const availableEffortLevels = useMemo(() => {
    if (!draft) return [];
    if (selectedModelOption) {
      return selectedModelOption.effortLevels ?? [];
    }
    return currentHarness?.defaultEffortLevels ?? [];
  }, [draft, selectedModelOption, currentHarness]);

  const defaultEffortHint = useMemo(() => {
    if (selectedModelOption?.defaultEffort) return selectedModelOption.defaultEffort;
    return currentHarness?.defaultEffort ?? "";
  }, [selectedModelOption, currentHarness]);

  const defaultModelHint = useMemo(() => {
    return currentHarness?.defaultModelLabel || currentHarness?.defaultModel || "";
  }, [currentHarness]);

  const handleSyncDetected = async (adapters?: string[]) => {
    if (syncingDetected) return;
    setMemberErr("");
    setScanFeedback("");
    setSyncingDetected(true);
    try {
      const res = await api.syncDetectedAgents(adapters);
      await onAgentsChanged();
      if (res.created.length > 0) {
        if (!selectedId || agents.length === 0) {
          setSelectedId(res.created[0].id);
        }
        setScanFeedback(`已预置 ${res.created.length} 位成员`);
      } else if (res.installedAdapters.length === 0) {
        setScanFeedback("暂未检测到已安装的本机 AI CLI");
      } else {
        setScanFeedback("本机已装 CLI 均已在团队中");
      }
      void loadHarnesses(true);
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSyncingDetected(false);
    }
  };

  const handleAddFromHarness = async (h: DetectedHarness) => {
    setMemberErr("");
    setOpenPop("none");
    const count = agents.filter((a) => a.adapter === h.id).length;
    const baseName = h.label.split(" ")[0];
    const displayName = count === 0 ? baseName : `${baseName} ${count + 1}`;
    const handle = deriveMentionHandle(displayName);
    try {
      const created = await api.createAgent({
        name: handle,
        displayName,
        avatar: "",
        color: h.color || getHarnessInfo(h.id).color,
        adapter: h.id,
        model: "",
        reasoningEffort: "",
        aliases: [],
        available: true,
      });
      await onAgentsChanged();
      setSelectedId(created.id);
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSaveMember = async () => {
    if (!draft || savingMember) return;
    setMemberErr("");
    setMemberNotice("");
    const displayName = draft.displayName.trim();
    const rawName = draft.name.trim();
    if (!displayName && !rawName) {
      setMemberErr("请填写成员名称");
      return;
    }
    const name = rawName || deriveMentionHandle(displayName);
    const parsedAliases = aliasesText
      .split(/[,，\s]+/)
      .map((s) => s.trim().replace(/^@/, ""))
      .filter(Boolean);
    const payload: Partial<Agent> = {
      ...draft,
      name,
      displayName: displayName || name,
      aliases: parsedAliases,
    };
    setSavingMember(true);
    try {
      await api.updateAgent(draft.id, payload);
      await onAgentsChanged();
      setMemberNotice("已保存");
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingMember(false);
    }
  };

  const handleUploadAvatar = async (file: File) => {
    if (!draft) return;
    setMemberErr("");
    try {
      const url = await resizeImageToAvatarDataURL(file, 160);
      setDraft({ ...draft, avatar: url });
      setOpenPop("none");
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDeleteMember = async () => {
    if (!draft) return;
    setMemberErr("");
    try {
      const remaining = agents.filter((a) => a.id !== draft.id);
      await api.deleteAgent(draft.id);
      await onAgentsChanged();
      setSelectedId(remaining[0]?.id ?? "");
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    }
  };

  const isDirty = Boolean(
    draft &&
      selectedAgent &&
      (draft.displayName !== selectedAgent.displayName ||
        draft.name !== selectedAgent.name ||
        draft.avatar !== selectedAgent.avatar ||
        draft.adapter !== selectedAgent.adapter ||
        draft.model !== selectedAgent.model ||
        (draft.reasoningEffort ?? "") !== (selectedAgent.reasoningEffort ?? "") ||
        draft.available !== selectedAgent.available ||
        aliasesText !== selectedAgent.aliases.join(", ")),
  );

  return (
    <div
      className="settings-backdrop"
      onClick={() => {
        if (openPop !== "none") {
          setOpenPop("none");
          return;
        }
        onClose();
      }}
    >
      <div
        className="settings-modal"
        onClick={(e) => {
          e.stopPropagation();
          if (openPop !== "none") setOpenPop("none");
        }}
        role="dialog"
        aria-label="设置"
      >
        <nav className="settings-nav" aria-label="设置分类">
          <div className="settings-nav-title">设置</div>
          <button
            type="button"
            className={`settings-nav-item${tab === "general" ? " is-active" : ""}`}
            onClick={() => setTab("general")}
          >
            <Settings size={15} />
            <span>通用</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "members" ? " is-active" : ""}`}
            onClick={() => setTab("members")}
          >
            <Users size={15} />
            <span>团队成员</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "accounts" ? " is-active" : ""}`}
            onClick={() => setTab("accounts")}
          >
            <KeyRound size={15} />
            <span>账号</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "events" ? " is-active" : ""}`}
            onClick={() => setTab("events")}
          >
            <Webhook size={15} />
            <span>外部事件</span>
          </button>
        </nav>

        <section className="settings-content">
          {tab === "events" ? (
            <IngressSettingsTab agents={agents} projects={projects} onClose={onClose} />
          ) : tab === "accounts" ? (
            <AccountsSettingsTab
              agents={agents}
              onClose={onClose}
              onAccountsChanged={() => {
                void loadHarnesses(true);
              }}
            />
          ) : (
            <>
              <div className="settings-head">
                <span>{TAB_TITLES[tab]}</span>
                <div style={{ display: "flex", alignItems: "center", gap: 6, position: "relative" }}>
                  {tab === "members" && (
                    <button
                      type="button"
                      className="btn primary"
                      onClick={(e) => {
                        e.stopPropagation();
                        setOpenPop(openPop === "add" ? "none" : "add");
                      }}
                    >
                      <Plus size={14} />
                      <span>新建成员</span>
                    </button>
                  )}

              {tab === "members" && openPop === "add" && (
                <div
                  className="custom-pop"
                  style={{ width: 236, top: "calc(100% + 6px)", right: 0 }}
                  onClick={(e) => e.stopPropagation()}
                >
                  <div className="custom-pop-sec">从本机已装 CLI 添加</div>
                  {installedHarnesses.length > 0 ? (
                    installedHarnesses.map((h) => (
                      <button
                        key={h.id}
                        type="button"
                        className="custom-pop-item"
                        title={h.path || h.binary}
                        onClick={() => void handleAddFromHarness(h)}
                      >
                        <HarnessGlyph adapter={h.id} size={15} />
                        <span style={{ flex: 1 }}>{h.label}</span>
                        {h.version && <span className="member-ver">{h.version}</span>}
                      </button>
                    ))
                  ) : (
                    <div className="custom-pop-empty">
                      {scanning ? "正在扫描本机 CLI..." : "未检测到已装 CLI"}
                    </div>
                  )}

                  {missingHarnesses.length > 0 && (
                    <>
                      <div className="custom-pop-div" />
                      <div className="custom-pop-sec">未检测到</div>
                      {missingHarnesses.map((h) => (
                        <div key={h.id} className="custom-pop-item is-disabled">
                          <HarnessGlyph adapter={h.id} size={15} />
                          <span style={{ flex: 1 }}>{h.label}</span>
                          <span className="member-ver">未安装</span>
                        </div>
                      ))}
                    </>
                  )}

                  <div className="custom-pop-div" />
                  <button
                    type="button"
                    className="custom-pop-item"
                    onClick={() => void loadHarnesses(true)}
                  >
                    <RefreshCw size={13} className={scanning ? "is-spinning" : ""} />
                    <span>重新扫描本机 CLI</span>
                  </button>
                </div>
              )}

              <button type="button" className="icon-btn" title="关闭" onClick={onClose}>
                <X size={16} />
              </button>
            </div>
          </div>

          {tab === "members" ? (
            /* Pure Master-Detail Split */
            <div className="member-split">
              <div className="member-split-list">
                <div className="member-split-scroll">
                  {agents.length === 0 ? (
                    <div className="member-split-empty">暂无团队成员</div>
                  ) : (
                    agents.map((a) => {
                      const ah = harnesses.find((x) => x.id === a.adapter);
                      const aOpts = resolveHarnessModelOptions(ah, a.adapter);
                      const modelText = a.model
                        ? getDisplayModelTitle(a.adapter, a.model, aOpts)
                        : "";
                      const effortText = a.reasoningEffort
                        ? formatEffortShort(a.reasoningEffort)
                        : "";
                      const tooltipParts = [
                        a.displayName,
                        modelText || getHarnessInfo(a.adapter).label,
                        effortText,
                      ].filter(Boolean);
                      return (
                        <button
                          key={a.id}
                          type="button"
                          className={`member-list-item${selectedId === a.id ? " is-active" : ""}${!a.available ? " is-dim" : ""}`}
                          title={tooltipParts.join(" · ")}
                          onClick={() => setSelectedId(a.id)}
                        >
                          <AgentAvatar agent={a} size={30} showHarnessCorner />
                          <div className="member-list-txt">
                            <span className="member-list-name">{a.displayName}</span>
                            {(modelText || effortText) && (
                              <span className="member-row-meta">
                                {modelText && (
                                  <span className="member-row-model">{modelText}</span>
                                )}
                                {effortText && (
                                  <span className="member-row-effort">{effortText}</span>
                                )}
                              </span>
                            )}
                          </div>
                        </button>
                      );
                    })
                  )}
                </div>

                {agents.length > 0 && unaddedInstalledHarnesses.length > 0 && (
                  <div className="member-discovered-box">
                    <div className="member-discovered-head">
                      <span>发现本机新 CLI</span>
                      <button
                        type="button"
                        className="member-discovered-all"
                        disabled={syncingDetected}
                        onClick={() =>
                          void handleSyncDetected(unaddedInstalledHarnesses.map((h) => h.id))
                        }
                      >
                        {syncingDetected ? "加入中…" : "全部加入"}
                      </button>
                    </div>
                    <div className="member-discovered-list">
                      {unaddedInstalledHarnesses.map((h) => (
                        <button
                          key={h.id}
                          type="button"
                          className="member-discovered-item"
                          title={`一键预置 ${h.label}`}
                          disabled={syncingDetected}
                          onClick={() => void handleSyncDetected([h.id])}
                        >
                          <HarnessGlyph adapter={h.id} size={18} />
                          <span className="member-discovered-name">{h.label}</span>
                          <Plus size={13} className="member-discovered-plus" />
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </div>

              {draft ? (
                <div className="member-detail">
                  <div className="member-detail-scroll">
                    {memberErr && (
                      <div className="msg-error" style={{ marginLeft: 0 }}>
                        {memberErr}
                      </div>
                    )}

                    {/* Top Hero: Clickable Avatar + Seamless Editable Name */}
                    <div className="member-hero-b">
                      <div
                        className="member-avatar-box"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <input
                          ref={avatarFileInputRef}
                          type="file"
                          accept="image/*"
                          style={{ display: "none" }}
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (f) void handleUploadAvatar(f);
                            e.target.value = "";
                          }}
                        />
                        <button
                          type="button"
                          className="member-avatar-edit"
                          title={draft.avatar.trim() ? "点击更换或还原头像" : "点击上传自定义头像"}
                          onClick={() => {
                            if (!draft.avatar.trim()) {
                              setOpenPop("none");
                              avatarFileInputRef.current?.click();
                            } else {
                              setOpenPop(openPop === "avatar" ? "none" : "avatar");
                            }
                          }}
                        >
                          <AgentAvatar agent={draft} size={46} showHarnessCorner />
                          <span className="member-avatar-hover">
                            <Camera size={14} />
                          </span>
                        </button>

                        {openPop === "avatar" && Boolean(draft.avatar.trim()) && (
                          <div
                            className="custom-pop"
                            style={{ width: 172, top: "calc(100% + 6px)", left: 0 }}
                          >
                            <button
                              type="button"
                              className="custom-pop-item"
                              onClick={() => {
                                setOpenPop("none");
                                avatarFileInputRef.current?.click();
                              }}
                            >
                              <ImagePlus size={14} />
                              <span>更换图片…</span>
                            </button>
                            <button
                              type="button"
                              className="custom-pop-item"
                              onClick={() => {
                                setDraft({ ...draft, avatar: "" });
                                setOpenPop("none");
                              }}
                            >
                              <HarnessGlyph adapter={draft.adapter} size={14} />
                              <span>还原为官方图标</span>
                            </button>
                          </div>
                        )}
                      </div>

                      <div className="member-hero-b-txt">
                        <input
                          className="member-name-seamless"
                          value={draft.displayName}
                          onChange={(e) => {
                            const nextDisplayName = e.target.value;
                            const prevAutoHandle = deriveMentionHandle(draft.displayName);
                            const shouldSyncName =
                              !draft.name.trim() ||
                              draft.name.toLowerCase() === prevAutoHandle.toLowerCase();
                            setDraft({
                              ...draft,
                              displayName: nextDisplayName,
                              name: shouldSyncName ? deriveMentionHandle(nextDisplayName) : draft.name,
                            });
                          }}
                          placeholder="未命名成员"
                          aria-label="成员名称"
                        />
                        <div className="member-hero-b-handle">@{draft.name || "member"}</div>
                      </div>
                    </div>

                    {/* Grouped macOS Card 1: Harness & Model */}
                    <div className="inset-group">
                      <div
                        className="inset-row"
                        style={{ position: "relative" }}
                        onClick={(e) => e.stopPropagation()}
                      >
                        <span className="inset-label">Harness</span>
                        <button
                          type="button"
                          className={`inset-ghost-btn${openPop === "harness" ? " is-open" : ""}`}
                          onClick={() => setOpenPop(openPop === "harness" ? "none" : "harness")}
                        >
                          <HarnessGlyph adapter={draft.adapter} size={14} />
                          <span>{getHarnessInfo(draft.adapter).label}</span>
                          <ChevronDown size={13} className="custom-select-caret" />
                        </button>

                        {openPop === "harness" && (
                          <div
                            className="custom-pop"
                            style={{ width: 224, top: "calc(100% + 2px)", right: 10 }}
                          >
                            {installedHarnesses.length > 0 && (
                              <>
                                <div className="custom-pop-sec">本机已安装</div>
                                {installedHarnesses.map((h) => (
                                  <button
                                    key={h.id}
                                    type="button"
                                    className="custom-pop-item"
                                    onClick={() => {
                                      setDraft({
                                        ...draft,
                                        adapter: h.id,
                                        model: "",
                                        reasoningEffort: "",
                                      });
                                      setOpenPop("none");
                                    }}
                                  >
                                    <HarnessGlyph adapter={h.id} size={14} />
                                    <span style={{ flex: 1 }}>{h.label}</span>
                                    {draft.adapter === h.id ? (
                                      <Check size={13} color="var(--blue)" />
                                    ) : (
                                      h.version && <span className="member-ver">{h.version}</span>
                                    )}
                                  </button>
                                ))}
                              </>
                            )}
                            {missingHarnesses.length > 0 && (
                              <>
                                <div className="custom-pop-div" />
                                <div className="custom-pop-sec">未检测到</div>
                                {missingHarnesses.map((h) => (
                                  <div key={h.id} className="custom-pop-item is-disabled">
                                    <HarnessGlyph adapter={h.id} size={14} />
                                    <span style={{ flex: 1 }}>{h.label}</span>
                                    <span className="member-ver">未安装</span>
                                  </div>
                                ))}
                              </>
                            )}
                          </div>
                        )}
                      </div>

                      <div className="inset-div" />

                      {currentHarness?.installed &&
                        (currentHarness.authStatus === "logged_in" ||
                          currentHarness.authStatus === "logged_out" ||
                          currentHarness.canLogin) && (
                          <>
                            <div className="inset-row">
                              <span className="inset-label">登录状态</span>
                              <div className="harness-auth-row">
                                {currentHarness.authStatus === "logged_in" ? (
                                  <span
                                    className="harness-auth-pill is-ok"
                                    title={
                                      currentHarness.authAccount
                                        ? `已登录 · ${currentHarness.authAccount}`
                                        : "已登录"
                                    }
                                  >
                                    <span className="harness-auth-dot" />
                                    <span className="harness-auth-text">
                                      {currentHarness.authAccount || "已登录"}
                                    </span>
                                  </span>
                                ) : currentHarness.authStatus === "logged_out" ? (
                                  <span
                                    className="harness-auth-pill is-warn"
                                    title={currentHarness.authDetail || "未登录"}
                                  >
                                    <span className="harness-auth-dot" />
                                    <span className="harness-auth-text">
                                      {currentHarness.authDetail || "未登录"}
                                    </span>
                                  </span>
                                ) : null}
                                {(currentHarness.id === "codex" || currentHarness.id === "claude") && (
                                  <button
                                    type="button"
                                    className="harness-login-trigger"
                                    onClick={() => setTab("accounts")}
                                  >
                                    <span>多账号</span>
                                  </button>
                                )}
                                {currentHarness.canLogin && onRequestHarnessLogin && (
                                  <button
                                    type="button"
                                    className={`harness-login-trigger${
                                      currentHarness.authStatus === "logged_out"
                                        ? " is-primary"
                                        : ""
                                    }`}
                                    onClick={() =>
                                      onRequestHarnessLogin({
                                        adapter: currentHarness.id,
                                        reason:
                                          currentHarness.authStatus === "logged_out"
                                            ? `${currentHarness.label} 当前未登录，完成授权后即可使用`
                                            : `重新授权本机 ${currentHarness.label} CLI`,
                                      })
                                    }
                                  >
                                    {currentHarness.authStatus === "logged_out" && (
                                      <LogIn size={12} />
                                    )}
                                    <span>
                                      {currentHarness.authStatus === "logged_out"
                                        ? "去登录"
                                        : "重新登录"}
                                    </span>
                                  </button>
                                )}
                              </div>
                            </div>
                            <div className="inset-div" />
                          </>
                        )}

                      <div
                        className="inset-row"
                        style={{ position: "relative" }}
                        onClick={(e) => e.stopPropagation()}
                      >
                        <span className="inset-label">
                          {availableEffortLevels.length > 0 ? "模型与强度" : "模型"}
                        </span>
                        <button
                          ref={modelTriggerRef}
                          type="button"
                          className={`inset-ghost-btn inset-value-btn${openPop === "model" ? " is-open" : ""}`}
                          title={
                            draft.model
                              ? `${getDisplayModelTitle(draft.adapter, draft.model, currentModelOptions)} (${draft.model})`
                              : defaultModelHint
                                ? `CLI 默认 (${defaultModelHint})`
                                : "CLI 默认"
                          }
                          onClick={() => setOpenPop(openPop === "model" ? "none" : "model")}
                        >
                          <span className="inset-value-txt">
                            {getDisplayModelTitle(draft.adapter, draft.model, currentModelOptions)}
                          </span>
                          {availableEffortLevels.length > 0 && (
                            <span className="inset-effort-tag">
                              {draft.reasoningEffort
                                ? formatEffortShort(draft.reasoningEffort)
                                : defaultEffortHint
                                  ? `默认·${formatEffortShort(defaultEffortHint)}`
                                  : "默认"}
                            </span>
                          )}
                          <ChevronDown size={13} className="custom-select-caret" />
                        </button>

                        {openPop === "model" && (
                          <ModelPickerPopover
                            adapter={draft.adapter}
                            harness={currentHarness}
                            options={currentModelOptions}
                            model={draft.model}
                            reasoningEffort={draft.reasoningEffort}
                            scanning={scanning}
                            anchorRef={modelTriggerRef}
                            onSelectModel={(nextModel, nextEffort, shouldClose) => {
                              setDraft({
                                ...draft,
                                model: nextModel,
                                reasoningEffort: nextEffort,
                              });
                              if (shouldClose) setOpenPop("none");
                            }}
                            onSelectEffort={(lv) =>
                              setDraft({ ...draft, reasoningEffort: lv })
                            }
                            onRefresh={() => void loadHarnesses(true)}
                            onClose={() => setOpenPop("none")}
                          />
                        )}
                      </div>
                    </div>

                    {/* Quiet collapsible advanced options */}
                    <details className="member-adv">
                      <summary>
                        <ChevronRight size={12} />
                        <span>高级选项（@标识 · 别名）</span>
                      </summary>
                      <div className="member-adv-body">
                        <div className="settings-grid-2">
                          <div className="field">
                            <label>主 @ 标识</label>
                            <input
                              value={draft.name}
                              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                            />
                          </div>
                          <div className="field">
                            <label>@ 别名（逗号分隔）</label>
                            <input
                              value={aliasesText}
                              onChange={(e) => setAliasesText(e.target.value)}
                              placeholder="留空即可；可填额外外号"
                            />
                          </div>
                        </div>
                        <label
                          style={{
                            display: "flex",
                            alignItems: "center",
                            gap: 8,
                            fontSize: 12.5,
                            cursor: "pointer",
                          }}
                        >
                          <input
                            type="checkbox"
                            checked={draft.available}
                            onChange={(e) => setDraft({ ...draft, available: e.target.checked })}
                          />
                          <span>启用此成员</span>
                        </label>
                      </div>
                    </details>
                  </div>

                  <div className="member-detail-foot">
                    <button
                      type="button"
                      className="icon-btn"
                      title="移除此成员"
                      onClick={() => void handleDeleteMember()}
                    >
                      <Trash2 size={14} />
                    </button>
                    <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
                      {memberNotice && (
                        <span style={{ fontSize: 12, color: "var(--green)" }}>{memberNotice}</span>
                      )}
                      <button
                        type="button"
                        className="btn primary"
                        disabled={!isDirty || savingMember}
                        onClick={() => void handleSaveMember()}
                      >
                        {savingMember ? "保存中..." : "保存"}
                      </button>
                    </div>
                  </div>
                </div>
              ) : (
                <div className="member-detail-empty">
                  <div className="member-empty-onboarding">
                    {unaddedInstalledHarnesses.length > 0 ? (
                      <>
                        <div className="member-empty-glyphs">
                          {unaddedInstalledHarnesses.map((h) => (
                            <span
                              key={h.id}
                              className="member-empty-glyph-chip"
                              title={h.label}
                            >
                              <HarnessGlyph adapter={h.id} size={22} />
                            </span>
                          ))}
                        </div>
                        <div className="member-empty-title">
                          检测到 {unaddedInstalledHarnesses.length} 个本机 CLI
                        </div>
                        <div className="member-empty-desc">
                          可直接预置为团队成员，模型与配置默认跟随各 CLI 自身设置。
                        </div>
                        <div className="member-empty-actions">
                          <button
                            type="button"
                            className="btn primary"
                            disabled={syncingDetected}
                            onClick={() => void handleSyncDetected()}
                          >
                            <Plus size={14} />
                            <span>{syncingDetected ? "预置中..." : "一键预置全部成员"}</span>
                          </button>
                          <button
                            type="button"
                            className="btn"
                            disabled={scanning || syncingDetected}
                            onClick={() => void loadHarnesses(true)}
                          >
                            <RefreshCw size={13} className={scanning ? "is-spinning" : ""} />
                            <span>重新扫描</span>
                          </button>
                        </div>
                      </>
                    ) : (
                      <>
                        <div className="member-empty-title">尚未检测到本机 AI CLI</div>
                        <div className="member-empty-desc">
                          安装 Claude Code、Codex、DeepSeek (dsh) 等任意 CLI 后，点下方按钮即可自动扫描并预置团队成员。
                        </div>
                        <div className="member-empty-actions">
                          <button
                            type="button"
                            className="btn primary"
                            disabled={scanning || syncingDetected}
                            onClick={() => void handleSyncDetected()}
                          >
                            <RefreshCw
                              size={13}
                              className={scanning || syncingDetected ? "is-spinning" : ""}
                            />
                            <span>
                              {scanning || syncingDetected ? "正在扫描..." : "扫描本机 CLI"}
                            </span>
                          </button>
                        </div>
                      </>
                    )}
                    {scanFeedback && <div className="member-empty-feedback">{scanFeedback}</div>}
                    {memberErr && <div className="member-empty-err">{memberErr}</div>}
                  </div>
                </div>
              )}
            </div>
          ) : (
            <div className="settings-body">
              {tab === "general" && (
                <>
                  <div className="settings-row">
                    <div>
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>纸面主题</div>
                      <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                        默认采用浅色纸面，也可以随时切换到暗色或跟随系统
                      </div>
                    </div>
                    <div className="theme-seg">
                      <button
                        type="button"
                        className={`theme-seg-btn${themePref === "light" ? " is-active" : ""}`}
                        onClick={() => onChangeTheme("light")}
                      >
                        <Sun size={13} />
                        <span>浅色</span>
                      </button>
                      <button
                        type="button"
                        className={`theme-seg-btn${themePref === "dark" ? " is-active" : ""}`}
                        onClick={() => onChangeTheme("dark")}
                      >
                        <Moon size={13} />
                        <span>暗色</span>
                      </button>
                      <button
                        type="button"
                        className={`theme-seg-btn${themePref === "system" ? " is-active" : ""}`}
                        onClick={() => onChangeTheme("system")}
                      >
                        <Monitor size={13} />
                        <span>系统</span>
                      </button>
                    </div>
                  </div>

                  <div className="settings-section-label">通知与提示音（仅当前设备生效）</div>

                  {notificationPrefs.muted && (
                    <div className="notify-muted-banner">
                      <BellOff size={14} />
                      <span>当前处于临时静音，所有桌面通知与提示音已暂停</span>
                      <button
                        type="button"
                        className="btn sm"
                        onClick={() =>
                          onChangeNotificationPrefs({ ...notificationPrefs, muted: false })
                        }
                      >
                        恢复提醒
                      </button>
                    </div>
                  )}

                  <div className="settings-row">
                    <div style={{ minWidth: 0 }}>
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>
                        {desktopApp ? "系统桌面通知" : "浏览器桌面通知"}
                      </div>
                      <div style={{ fontSize: 12, color: "var(--ink-3)" }}>{desktopSubtext}</div>
                      {testNoticeMsg && (
                        <div style={{ fontSize: 11.5, color: "var(--ink-2)", marginTop: 3 }}>
                          {testNoticeMsg}
                        </div>
                      )}
                    </div>
                    <div style={{ display: "flex", alignItems: "center", gap: 6, flexShrink: 0 }}>
                      {desktopPerm === "granted" ? (
                        <>
                          {notificationPrefs.desktopEnabled && (
                            <button
                              type="button"
                              className={`btn sm notify-test-btn${testSent ? " is-sent" : ""}`}
                              onClick={() => void handleTestDesktop()}
                            >
                              {testSent ? (
                                <BellRing
                                  key={testRingKey}
                                  size={12}
                                  className="notify-test-bell is-ringing"
                                />
                              ) : (
                                <Bell size={12} className="notify-test-bell" />
                              )}
                              <span>{testSent ? "已发出" : "测试"}</span>
                            </button>
                          )}
                          <div className="theme-seg">
                            <button
                              type="button"
                              className={`theme-seg-btn${notificationPrefs.desktopEnabled ? " is-active" : ""}`}
                              onClick={() =>
                                onChangeNotificationPrefs({
                                  ...notificationPrefs,
                                  desktopEnabled: true,
                                })
                              }
                            >
                              <span>开启</span>
                            </button>
                            <button
                              type="button"
                              className={`theme-seg-btn${!notificationPrefs.desktopEnabled ? " is-active" : ""}`}
                              onClick={() =>
                                onChangeNotificationPrefs({
                                  ...notificationPrefs,
                                  desktopEnabled: false,
                                })
                              }
                            >
                              <span>关闭</span>
                            </button>
                          </div>
                        </>
                      ) : desktopPerm === "default" ? (
                        <button
                          type="button"
                          className="btn sm primary"
                          onClick={() => void handleEnableDesktop()}
                        >
                          <Bell size={12} />
                          <span>授权并开启</span>
                        </button>
                      ) : desktopPerm === "denied" && desktopApp && canOpenDesktopSettings ? (
                        <button
                          type="button"
                          className="btn sm"
                          onClick={() => void handleOpenDesktopSettings()}
                        >
                          <Settings size={12} />
                          <span>打开系统设置</span>
                        </button>
                      ) : (
                        <span className="notify-perm-tag">
                          {desktopPerm === "denied"
                            ? desktopApp
                              ? "系统已关闭"
                              : "已拦截"
                            : "不可用"}
                        </span>
                      )}
                    </div>
                  </div>

                  <div className="settings-row">
                    <div style={{ minWidth: 0 }}>
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>提示音</div>
                      <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                        内置轻柔合成音色，自动区分 @你、报错、完工与交稿
                      </div>
                    </div>
                    <div className="theme-seg">
                      {(
                        [
                          { id: "off", label: "关闭" },
                          { id: "low", label: "轻" },
                          { id: "medium", label: "中" },
                          { id: "high", label: "响" },
                        ] as const
                      ).map((opt) => {
                        const active =
                          opt.id === "off"
                            ? !notificationPrefs.soundEnabled
                            : notificationPrefs.soundEnabled &&
                              notificationPrefs.soundVolume === opt.id;
                        return (
                          <button
                            key={opt.id}
                            type="button"
                            className={`theme-seg-btn${active ? " is-active" : ""}`}
                            onClick={() => handleSoundSelect(opt.id)}
                          >
                            <span>{opt.label}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  <div className="settings-row">
                    <div style={{ minWidth: 0 }}>
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>提醒时机</div>
                      <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                        默认正盯着当前话题时不打扰，切到别的话题或别的窗口时提醒
                      </div>
                    </div>
                    <div className="theme-seg">
                      <button
                        type="button"
                        className={`theme-seg-btn${notificationPrefs.scope === "unfocused" ? " is-active" : ""}`}
                        onClick={() =>
                          onChangeNotificationPrefs({ ...notificationPrefs, scope: "unfocused" })
                        }
                      >
                        <span>未聚焦时</span>
                      </button>
                      <button
                        type="button"
                        className={`theme-seg-btn${notificationPrefs.scope === "always" ? " is-active" : ""}`}
                        onClick={() =>
                          onChangeNotificationPrefs({ ...notificationPrefs, scope: "always" })
                        }
                      >
                        <span>始终响铃</span>
                      </button>
                    </div>
                  </div>

                  <div className="notify-events-card">
                    <div className="notify-events-head">提醒场景</div>
                    {eventRows.map((row) => (
                      <div key={row.kind} className="notify-event-row">
                        <label className="notify-event-check">
                          <input
                            type="checkbox"
                            checked={notificationPrefs.events[row.kind]}
                            onChange={(e) => handleToggleEvent(row.kind, e.target.checked)}
                          />
                          <span className="notify-event-copy">
                            <span className="notify-event-title">{row.title}</span>
                            <span className="notify-event-desc">{row.desc}</span>
                          </span>
                        </label>
                        <button
                          type="button"
                          className="icon-btn notify-preview-btn"
                          title={`试听「${row.title}」提示音`}
                          onClick={() =>
                            playAlertSound(row.kind, notificationPrefs.soundVolume)
                          }
                        >
                          <Volume2 size={14} />
                        </button>
                      </div>
                    ))}
                  </div>
                </>
              )}
            </div>
          )}
            </>
          )}
        </section>
      </div>
    </div>
  );
}
