import {
  Bell,
  BellOff,
  BellRing,
  Camera,
  Cat,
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
  RotateCcw,
  Settings,
  SlidersHorizontal,
  Sun,
  Trash2,
  Users,
  Volume2,
  Webhook,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import {
  checkForAppUpdate,
  getAppUpdateState,
  openUpdateModal,
  subscribeAppUpdateState,
} from "../lib/appUpdate";
import {
  api,
  type AccountsSnapshot,
  type Agent,
  type DetectedHarness,
  type Project,
  type UIStyle,
} from "../lib/api";
import {
  AVATAR_GLYPH_SENTINEL,
  findCatCafePreset,
  getStyleCopy,
  useUIStyle,
} from "../lib/uiStyle";
import {
  buildMemberUpdatePayload,
  deriveMentionHandle,
  hasMemberChanges,
} from "../lib/memberDraft";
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
  uiStyle: UIStyle;
  notificationPrefs: NotificationPrefs;
  initialTab?: SettingsTab;
  harnessesRefreshTick?: number;
  onChangeTheme: (pref: ThemePref) => void;
  onChangeUIStyle: (style: UIStyle) => Promise<void> | void;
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

const MEMBER_AUTOSAVE_DEBOUNCE_MS = 450;
const MEMBER_SAVED_NOTICE_MS = 1800;

export function SettingsModal({
  agents,
  projects = [],
  themePref,
  uiStyle,
  notificationPrefs,
  initialTab = "general",
  harnessesRefreshTick = 0,
  onChangeTheme,
  onChangeUIStyle,
  onChangeNotificationPrefs,
  onAgentsChanged,
  onRequestHarnessLogin,
  onClose,
}: SettingsModalProps) {
  const { presets } = useUIStyle();
  const styleCopy = getStyleCopy(uiStyle);
  const updateState = useSyncExternalStore(
    subscribeAppUpdateState,
    getAppUpdateState,
    getAppUpdateState,
  );
  const [switchingStyle, setSwitchingStyle] = useState(false);
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [desktopPerm, setDesktopPerm] = useState<DesktopPermissionState>(() =>
    getDesktopPermissionState(),
  );
  const [testNoticeMsg, setTestNoticeMsg] = useState("");
  const [testSent, setTestSent] = useState(false);
  const [testRingKey, setTestRingKey] = useState(0);
  const testSentTimerRef = useRef<number | null>(null);

  // Local CLI Harness detection & multi-account catalog
  const [harnesses, setHarnesses] = useState<DetectedHarness[]>([]);
  const [accountsSnap, setAccountsSnap] = useState<AccountsSnapshot | null>(null);
  const [accountsFocusAdapter, setAccountsFocusAdapter] = useState<string>("");
  const [scanning, setScanning] = useState(false);
  const [syncingDetected, setSyncingDetected] = useState(false);
  const [scanFeedback, setScanFeedback] = useState("");

  // Plan C Master-Detail member state + popovers
  const [selectedId, setSelectedId] = useState<string>(() => agents[0]?.id ?? "");
  const [draft, setDraft] = useState<Agent | null>(null);
  const [aliasesText, setAliasesText] = useState("");
  const [openPop, setOpenPop] = useState<
    "none" | "add" | "avatar" | "harness" | "account" | "model"
  >("none");
  const [savingMember, setSavingMember] = useState(false);
  const [memberNotice, setMemberNotice] = useState("");
  const [memberErr, setMemberErr] = useState("");
  const avatarFileInputRef = useRef<HTMLInputElement>(null);
  const modelTriggerRef = useRef<HTMLButtonElement>(null);
  const mountedRef = useRef(true);
  const draftRef = useRef<{ draft: Agent | null; aliasesText: string }>({
    draft: null,
    aliasesText: "",
  });
  const activeAgentIdRef = useRef<string>("");
  const syncedAgentSigRef = useRef<string>("");
  const savedAgentByIdRef = useRef<Map<string, Agent>>(new Map());
  const saveTimerRef = useRef<number | null>(null);
  const noticeTimerRef = useRef<number | null>(null);
  const savingAgentIdsRef = useRef<Set<string>>(new Set());
  const queuedSaveRef = useRef<Map<string, { draft: Agent; aliasesText: string }>>(new Map());
  const deletedAgentIdsRef = useRef<Set<string>>(new Set());
  const isComposingRef = useRef(false);
  const onAgentsChangedRef = useRef(onAgentsChanged);
  onAgentsChangedRef.current = onAgentsChanged;

  const clearMemberSaveTimer = useCallback(() => {
    if (saveTimerRef.current !== null) {
      window.clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
  }, []);

  const clearMemberNoticeTimer = useCallback(() => {
    if (noticeTimerRef.current !== null) {
      window.clearTimeout(noticeTimerRef.current);
      noticeTimerRef.current = null;
    }
  }, []);

  const persistMember = useCallback(
    async (targetDraft: Agent, targetAliasesText: string) => {
      const agentId = targetDraft.id;
      if (deletedAgentIdsRef.current.has(agentId)) return;

      const parsed = buildMemberUpdatePayload(targetDraft, targetAliasesText);
      if (!parsed.ok) {
        if (mountedRef.current && activeAgentIdRef.current === agentId) {
          clearMemberNoticeTimer();
          setMemberNotice("");
          setMemberErr(parsed.error);
        }
        return;
      }

      const saved = savedAgentByIdRef.current.get(agentId);
      if (saved && !hasMemberChanges(parsed.payload, saved)) {
        if (mountedRef.current && activeAgentIdRef.current === agentId) {
          setMemberErr("");
        }
        return;
      }

      if (savingAgentIdsRef.current.has(agentId)) {
        queuedSaveRef.current.set(agentId, {
          draft: targetDraft,
          aliasesText: targetAliasesText,
        });
        return;
      }

      savingAgentIdsRef.current.add(agentId);
      if (mountedRef.current && activeAgentIdRef.current === agentId) {
        clearMemberNoticeTimer();
        setSavingMember(true);
        setMemberErr("");
        setMemberNotice("");
      }

      try {
        const updated = await api.updateAgent(agentId, parsed.payload);
        savedAgentByIdRef.current.set(updated.id, updated);
        await onAgentsChangedRef.current();
        if (
          mountedRef.current &&
          activeAgentIdRef.current === agentId &&
          !queuedSaveRef.current.has(agentId)
        ) {
          setMemberNotice("已自动保存");
          clearMemberNoticeTimer();
          noticeTimerRef.current = window.setTimeout(() => {
            noticeTimerRef.current = null;
            if (mountedRef.current) {
              setMemberNotice((cur) => (cur === "已自动保存" ? "" : cur));
            }
          }, MEMBER_SAVED_NOTICE_MS);
        }
      } catch (e) {
        if (mountedRef.current && activeAgentIdRef.current === agentId) {
          setMemberErr(e instanceof Error ? e.message : String(e));
        }
      } finally {
        savingAgentIdsRef.current.delete(agentId);
        const queued = queuedSaveRef.current.get(agentId);
        if (queued && !deletedAgentIdsRef.current.has(agentId)) {
          queuedSaveRef.current.delete(agentId);
          void persistMember(queued.draft, queued.aliasesText);
        } else if (mountedRef.current && activeAgentIdRef.current === agentId) {
          setSavingMember(false);
        }
      }
    },
    [clearMemberNoticeTimer],
  );

  const flushPendingMemberSave = useCallback(() => {
    const hadPendingTimer = saveTimerRef.current !== null;
    clearMemberSaveTimer();
    const latest = draftRef.current;
    if (!latest.draft) return;
    if (hadPendingTimer) {
      void persistMember(latest.draft, latest.aliasesText);
      return;
    }
    const parsed = buildMemberUpdatePayload(latest.draft, latest.aliasesText);
    const saved = savedAgentByIdRef.current.get(latest.draft.id);
    if (parsed.ok && (!saved || hasMemberChanges(parsed.payload, saved))) {
      void persistMember(latest.draft, latest.aliasesText);
    }
  }, [clearMemberSaveTimer, persistMember]);

  const scheduleMemberSave = useCallback(
    (nextDraft: Agent, nextAliasesText: string, immediate = false) => {
      clearMemberSaveTimer();
      if (immediate) {
        void persistMember(nextDraft, nextAliasesText);
        return;
      }
      if (isComposingRef.current) return;
      saveTimerRef.current = window.setTimeout(() => {
        saveTimerRef.current = null;
        const latest = draftRef.current;
        if (latest.draft && latest.draft.id === nextDraft.id) {
          void persistMember(latest.draft, latest.aliasesText);
        }
      }, MEMBER_AUTOSAVE_DEBOUNCE_MS);
    },
    [clearMemberSaveTimer, persistMember],
  );

  const updateMemberDraft = useCallback(
    (nextDraft: Agent, nextAliasesText: string, immediate = false) => {
      draftRef.current = { draft: nextDraft, aliasesText: nextAliasesText };
      setDraft(nextDraft);
      setAliasesText(nextAliasesText);
      scheduleMemberSave(nextDraft, nextAliasesText, immediate);
    },
    [scheduleMemberSave],
  );

  const handleCloseModal = useCallback(() => {
    flushPendingMemberSave();
    onClose();
  }, [flushPendingMemberSave, onClose]);

  const handleSelectTab = useCallback(
    (nextTab: SettingsTab, focusAdapter?: string) => {
      if (focusAdapter !== undefined) {
        setAccountsFocusAdapter(focusAdapter);
      } else if (nextTab === "accounts") {
        setAccountsFocusAdapter("");
      }
      if (nextTab === tab) return;
      flushPendingMemberSave();
      setOpenPop("none");
      setTab(nextTab);
    },
    [flushPendingMemberSave, tab],
  );

  const handleSelectMember = useCallback(
    (id: string) => {
      if (id === selectedId) return;
      flushPendingMemberSave();
      setSelectedId(id);
    },
    [flushPendingMemberSave, selectedId],
  );

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      flushPendingMemberSave();
      mountedRef.current = false;
      clearMemberNoticeTimer();
    };
  }, [clearMemberNoticeTimer, flushPendingMemberSave]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        if (openPop !== "none") {
          setOpenPop("none");
          return;
        }
        handleCloseModal();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [handleCloseModal, openPop]);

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

  const loadAccountsSnap = useCallback(async () => {
    try {
      const snap = await api.listAccounts();
      setAccountsSnap(snap);
    } catch {
      // keep existing snapshot
    }
  }, []);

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
    void loadAccountsSnap();
  }, [loadAccountsSnap]);

  useEffect(() => {
    if (harnessesRefreshTick > 0) {
      void loadHarnesses(true);
      void loadAccountsSnap();
    }
  }, [harnessesRefreshTick, loadAccountsSnap]);

  useEffect(() => {
    const next = new Map<string, Agent>();
    for (const a of agents) {
      next.set(a.id, a);
    }
    savedAgentByIdRef.current = next;
  }, [agents]);

  useEffect(() => {
    if (agents.length === 0) {
      setSelectedId("");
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
    const nextId = selectedAgent?.id ?? "";
    const nextSig = selectedAgent
      ? `${selectedAgent.id}|${selectedAgent.displayName}|${selectedAgent.name}|${selectedAgent.customName ? 1 : 0}|${selectedAgent.avatar}|${uiStyle}`
      : "";
    const switchedAgent = nextId !== activeAgentIdRef.current;
    const idleRemoteSync =
      !switchedAgent &&
      nextSig !== syncedAgentSigRef.current &&
      saveTimerRef.current === null &&
      (!nextId || !savingAgentIdsRef.current.has(nextId));
    if (!switchedAgent && !idleRemoteSync) return;
    activeAgentIdRef.current = nextId;
    syncedAgentSigRef.current = nextSig;
    clearMemberNoticeTimer();
    isComposingRef.current = false;

    if (!selectedAgent) {
      draftRef.current = { draft: null, aliasesText: "" };
      setDraft(null);
      setAliasesText("");
      setOpenPop("none");
      setSavingMember(false);
      setMemberNotice("");
      setMemberErr("");
      return;
    }

    const nextDraft: Agent = {
      ...selectedAgent,
      reasoningEffort: selectedAgent.reasoningEffort ?? "",
    };
    const nextAliases = selectedAgent.aliases.join(", ");
    draftRef.current = { draft: nextDraft, aliasesText: nextAliases };
    setDraft(nextDraft);
    setAliasesText(nextAliases);
    setOpenPop("none");
    setSavingMember(false);
    setMemberNotice("");
    setMemberErr("");
  }, [clearMemberNoticeTimer, selectedAgent, uiStyle]);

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

  const handleSelectUIStyle = async (next: UIStyle) => {
    if (next === uiStyle || switchingStyle) return;
    flushPendingMemberSave();
    clearMemberSaveTimer();
    // Drop cached member draft so switching tabs or closing Settings right after a style toggle
    // never flushes a stale pre-switch resolved name as a user rename.
    activeAgentIdRef.current = "";
    syncedAgentSigRef.current = "";
    draftRef.current = { draft: null, aliasesText: "" };
    setSwitchingStyle(true);
    try {
      await onChangeUIStyle(next);
    } finally {
      if (mountedRef.current) setSwitchingStyle(false);
    }
  };

  const handleResetDefaultName = async () => {
    if (!draft) return;
    setMemberErr("");
    clearMemberSaveTimer();
    try {
      const updated = await api.updateAgent(draft.id, {
        ...draft,
        resetDefaultName: true,
      });
      savedAgentByIdRef.current.set(updated.id, updated);
      const nextDraft: Agent = { ...updated, reasoningEffort: updated.reasoningEffort ?? "" };
      draftRef.current = { draft: nextDraft, aliasesText };
      setDraft(nextDraft);
      await onAgentsChangedRef.current();
      setMemberNotice("已恢复风格默认名");
      clearMemberNoticeTimer();
      noticeTimerRef.current = window.setTimeout(() => {
        noticeTimerRef.current = null;
        if (mountedRef.current) {
          setMemberNotice((cur) => (cur === "已恢复风格默认名" ? "" : cur));
        }
      }, MEMBER_SAVED_NOTICE_MS);
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleAddFromHarness = async (h: DetectedHarness) => {
    setMemberErr("");
    setOpenPop("none");
    const count = agents.filter((a) => a.adapter === h.id).length;
    const preset = findCatCafePreset(presets, h.id);
    const baseName =
      uiStyle === "catcafe" && preset ? preset.nickname : h.label.split(" ")[0];
    const displayName = count === 0 ? baseName : `${baseName} ${count + 1}`;
    const handle = deriveMentionHandle(displayName);
    try {
      const created = await api.createAgent({
        name: handle,
        displayName,
        customName: count > 0,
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

  const handleUploadAvatar = async (file: File) => {
    if (!draft) return;
    setMemberErr("");
    try {
      const url = await resizeImageToAvatarDataURL(file, 160);
      const latest = draftRef.current;
      const base = latest.draft && latest.draft.id === draft.id ? latest.draft : draft;
      updateMemberDraft({ ...base, avatar: url }, latest.aliasesText, true);
      setOpenPop("none");
    } catch (e) {
      setMemberErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDeleteMember = async () => {
    if (!draft) return;
    const targetId = draft.id;
    setMemberErr("");
    clearMemberSaveTimer();
    deletedAgentIdsRef.current.add(targetId);
    queuedSaveRef.current.delete(targetId);
    try {
      const remaining = agents.filter((a) => a.id !== targetId);
      await api.deleteAgent(targetId);
      await onAgentsChanged();
      setSelectedId(remaining[0]?.id ?? "");
    } catch (e) {
      deletedAgentIdsRef.current.delete(targetId);
      setMemberErr(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div
      className="settings-backdrop"
      onClick={() => {
        if (openPop !== "none") {
          setOpenPop("none");
          return;
        }
        handleCloseModal();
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
            onClick={() => handleSelectTab("general")}
          >
            <Settings size={15} />
            <span>通用</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "members" ? " is-active" : ""}`}
            onClick={() => handleSelectTab("members")}
          >
            {uiStyle === "catcafe" ? <Cat size={15} /> : <Users size={15} />}
            <span>{styleCopy.membersNavLabel}</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "accounts" ? " is-active" : ""}`}
            onClick={() => handleSelectTab("accounts")}
          >
            <KeyRound size={15} />
            <span>账号</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "events" ? " is-active" : ""}`}
            onClick={() => handleSelectTab("events")}
          >
            <Webhook size={15} />
            <span>外部事件</span>
          </button>
        </nav>

        <section className="settings-content">
          {tab === "events" ? (
            <IngressSettingsTab agents={agents} projects={projects} onClose={handleCloseModal} />
          ) : tab === "accounts" ? (
            <AccountsSettingsTab
              agents={agents}
              initialAdapter={accountsFocusAdapter || undefined}
              onClose={handleCloseModal}
              onAccountsChanged={() => {
                void loadHarnesses(true);
                void loadAccountsSnap();
                void onAgentsChangedRef.current();
              }}
            />
          ) : (
            <>
              <div className="settings-head">
                <span>{tab === "members" ? styleCopy.membersTitle : TAB_TITLES[tab]}</span>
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
                      <span>{styleCopy.addMemberLabel}</span>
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

              <button type="button" className="icon-btn" title="关闭" onClick={handleCloseModal}>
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
                    <div className="member-split-empty">{styleCopy.emptyMembersLabel}</div>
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
                          onClick={() => handleSelectMember(a.id)}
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
                          title="点击选择猫咪头像、上传图片或还原默认"
                          onClick={() => {
                            setOpenPop(openPop === "avatar" ? "none" : "avatar");
                          }}
                        >
                          <AgentAvatar agent={draft} size={46} showHarnessCorner />
                          <span className="member-avatar-hover">
                            <Camera size={14} />
                          </span>
                        </button>

                        {openPop === "avatar" && (
                          <div
                            className="custom-pop member-avatar-pop"
                            style={{ width: 236, top: "calc(100% + 6px)", left: 0 }}
                          >
                            <div className="custom-pop-sec">内置猫咪头像</div>
                            <div className="member-cat-grid">
                              {presets.map((p) => {
                                const active =
                                  draft.avatar === p.avatar ||
                                  (!draft.avatar &&
                                    uiStyle === "catcafe" &&
                                    draft.adapter === p.adapter);
                                return (
                                  <button
                                    key={p.adapter}
                                    type="button"
                                    className={`member-cat-pick${active ? " is-active" : ""}`}
                                    title={`${p.nickname} · ${p.breed}（${p.minimalName}）`}
                                    onClick={() => {
                                      const nextAvatar =
                                        uiStyle === "catcafe" && draft.adapter === p.adapter
                                          ? ""
                                          : p.avatar;
                                      updateMemberDraft(
                                        { ...draft, avatar: nextAvatar },
                                        aliasesText,
                                        true,
                                      );
                                      setOpenPop("none");
                                    }}
                                  >
                                    <img src={p.avatar} alt={p.nickname} />
                                  </button>
                                );
                              })}
                            </div>
                            <div className="custom-pop-div" />
                            <button
                              type="button"
                              className="custom-pop-item"
                              onClick={() => {
                                setOpenPop("none");
                                avatarFileInputRef.current?.click();
                              }}
                            >
                              <ImagePlus size={14} />
                              <span>上传自定义图片…</span>
                            </button>
                            {draft.avatar.trim() !== "" && (
                              <button
                                type="button"
                                className="custom-pop-item"
                                onClick={() => {
                                  updateMemberDraft({ ...draft, avatar: "" }, aliasesText, true);
                                  setOpenPop("none");
                                }}
                              >
                                <RotateCcw size={13} />
                                <span>恢复风格默认头像</span>
                              </button>
                            )}
                            {uiStyle === "catcafe" && draft.avatar !== AVATAR_GLYPH_SENTINEL && (
                              <button
                                type="button"
                                className="custom-pop-item"
                                onClick={() => {
                                  updateMemberDraft(
                                    { ...draft, avatar: AVATAR_GLYPH_SENTINEL },
                                    aliasesText,
                                    true,
                                  );
                                  setOpenPop("none");
                                }}
                              >
                                <HarnessGlyph adapter={draft.adapter} size={14} />
                                <span>固定使用官方图标</span>
                              </button>
                            )}
                          </div>
                        )}
                      </div>

                      <div className="member-hero-b-txt">
                        <input
                          className="member-name-seamless"
                          value={draft.displayName}
                          onCompositionStart={() => {
                            isComposingRef.current = true;
                          }}
                          onCompositionEnd={(e) => {
                            isComposingRef.current = false;
                            const nextDisplayName = e.currentTarget.value;
                            const prevAutoHandle = deriveMentionHandle(draft.displayName);
                            const shouldSyncName =
                              !draft.name.trim() ||
                              draft.name.toLowerCase() === prevAutoHandle.toLowerCase();
                            updateMemberDraft(
                              {
                                ...draft,
                                displayName: nextDisplayName,
                                name: shouldSyncName
                                  ? deriveMentionHandle(nextDisplayName)
                                  : draft.name,
                              },
                              aliasesText,
                            );
                          }}
                          onChange={(e) => {
                            const nextDisplayName = e.target.value;
                            const prevAutoHandle = deriveMentionHandle(draft.displayName);
                            const shouldSyncName =
                              !draft.name.trim() ||
                              draft.name.toLowerCase() === prevAutoHandle.toLowerCase();
                            updateMemberDraft(
                              {
                                ...draft,
                                displayName: nextDisplayName,
                                name: shouldSyncName
                                  ? deriveMentionHandle(nextDisplayName)
                                  : draft.name,
                              },
                              aliasesText,
                            );
                          }}
                          onBlur={() => flushPendingMemberSave()}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && !isComposingRef.current) {
                              e.currentTarget.blur();
                            }
                          }}
                          placeholder="未命名成员"
                          aria-label="成员名称"
                        />
                        <div className="member-hero-b-handle-row">
                          <div className="member-hero-b-handle">@{draft.name || "member"}</div>
                          {draft.customName && findCatCafePreset(presets, draft.adapter) && (
                            <button
                              type="button"
                              className="member-reset-name-btn"
                              title="恢复跟随当前风格默认名称（猫咖/简约自动切换）"
                              onClick={() => void handleResetDefaultName()}
                            >
                              <RotateCcw size={11} />
                              <span>恢复默认名</span>
                            </button>
                          )}
                        </div>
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
                                      updateMemberDraft(
                                        {
                                          ...draft,
                                          adapter: h.id,
                                          accountId: "",
                                          model: "",
                                          reasoningEffort: "",
                                        },
                                        aliasesText,
                                        true,
                                      );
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
                        (() => {
                          const adapterAccounts = (accountsSnap?.accounts ?? []).filter(
                            (a) => a.adapter === draft.adapter,
                          );
                          const boundAcc = (draft.accountId ?? "").trim()
                            ? adapterAccounts.find((a) => a.id === draft.accountId) ?? null
                            : null;
                          const activeHostAcc = adapterAccounts.find((a) => a.active) ?? null;
                          const hostLabel =
                            activeHostAcc?.alias ||
                            (currentHarness.authStatus === "logged_in"
                              ? currentHarness.authAccount || "已登录"
                              : "");
                          const isBound = Boolean((draft.accountId ?? "").trim());
                          const dotTone = boundAcc
                            ? boundAcc.lapsed
                              ? "is-danger"
                              : "is-blue"
                            : isBound
                              ? "is-warn"
                              : hostLabel
                                ? "is-ok"
                                : "is-warn";
                          const triggerLabel = boundAcc
                            ? boundAcc.alias
                            : isBound
                              ? "绑定账号已失效"
                              : hostLabel
                                ? `跟随当前 · ${hostLabel}`
                                : "未登录";

                          return (
                            <>
                              <div
                                className="inset-row"
                                style={{ position: "relative" }}
                                onClick={(e) => e.stopPropagation()}
                              >
                                <span className="inset-label">账号</span>
                                <button
                                  type="button"
                                  className={`inset-ghost-btn inset-value-btn${openPop === "account" ? " is-open" : ""}`}
                                  title={
                                    boundAcc
                                      ? `独立绑定账号：${boundAcc.alias}${boundAcc.email && boundAcc.email !== boundAcc.alias ? ` (${boundAcc.email})` : ""}`
                                      : hostLabel
                                        ? `跟随本机当前 ${currentHarness.label} 账号：${hostLabel}`
                                        : `${currentHarness.label} 尚未登录`
                                  }
                                  onClick={() =>
                                    setOpenPop(openPop === "account" ? "none" : "account")
                                  }
                                >
                                  <span className={`member-acct-dot ${dotTone}`} />
                                  <span className="inset-value-txt">{triggerLabel}</span>
                                  {boundAcc && <span className="member-acct-tag">独立</span>}
                                  <ChevronDown size={13} className="custom-select-caret" />
                                </button>

                                {openPop === "account" && (
                                  <div
                                    className="custom-pop member-acct-pop"
                                    style={{ width: 272, top: "calc(100% + 2px)", right: 10 }}
                                  >
                                    <button
                                      type="button"
                                      className="custom-pop-item member-acct-opt"
                                      onClick={() => {
                                        updateMemberDraft(
                                          { ...draft, accountId: "" },
                                          aliasesText,
                                          true,
                                        );
                                        setOpenPop("none");
                                      }}
                                    >
                                      <span
                                        className={`member-acct-dot ${hostLabel ? "is-ok" : "is-warn"}`}
                                      />
                                      <span className="member-acct-opt-txt">
                                        <span className="member-acct-opt-name">
                                          跟随本机当前账号
                                        </span>
                                        <span className="member-acct-opt-sub">
                                          {hostLabel ? `当前：${hostLabel}` : "当前未登录"}
                                        </span>
                                      </span>
                                      {!isBound && <Check size={13} color="var(--blue)" />}
                                    </button>

                                    <div className="custom-pop-div" />
                                    <div className="custom-pop-sec">独立绑定账号（可并发隔离）</div>

                                    {adapterAccounts.length > 0 ? (
                                      adapterAccounts.map((acc) => {
                                        const isSel = draft.accountId === acc.id;
                                        const accDot = acc.lapsed
                                          ? "is-danger"
                                          : acc.active
                                            ? "is-blue"
                                            : "is-ok";
                                        const subText = acc.lapsed
                                          ? "凭据已失效，请先重登"
                                          : [
                                              acc.email && acc.email !== acc.alias
                                                ? acc.email
                                                : "",
                                              acc.plan || "",
                                              acc.active ? "本机当前" : "",
                                            ]
                                              .filter(Boolean)
                                              .join(" · ");
                                        return (
                                          <button
                                            key={acc.id}
                                            type="button"
                                            className={`custom-pop-item member-acct-opt${acc.lapsed ? " is-disabled" : ""}`}
                                            disabled={Boolean(acc.lapsed)}
                                            onClick={() => {
                                              updateMemberDraft(
                                                { ...draft, accountId: acc.id },
                                                aliasesText,
                                                true,
                                              );
                                              setOpenPop("none");
                                            }}
                                          >
                                            <span className={`member-acct-dot ${accDot}`} />
                                            <span className="member-acct-opt-txt">
                                              <span className="member-acct-opt-name">
                                                {acc.alias}
                                              </span>
                                              {subText && (
                                                <span className="member-acct-opt-sub">
                                                  {subText}
                                                </span>
                                              )}
                                            </span>
                                            {isSel && <Check size={13} color="var(--blue)" />}
                                          </button>
                                        );
                                      })
                                    ) : (
                                      <div className="member-acct-empty">
                                        暂无已保存的 {currentHarness.label} 账号
                                      </div>
                                    )}

                                    <div className="custom-pop-div" />
                                    {currentHarness.authStatus === "logged_out" &&
                                      currentHarness.canLogin &&
                                      onRequestHarnessLogin && (
                                        <button
                                          type="button"
                                          className="custom-pop-item"
                                          onClick={() => {
                                            setOpenPop("none");
                                            onRequestHarnessLogin({
                                              adapter: currentHarness.id,
                                              reason: `${currentHarness.label} 当前未登录，完成授权后即可使用`,
                                            });
                                          }}
                                        >
                                          <LogIn size={13} />
                                          <span style={{ flex: 1 }}>
                                            立即登录 {currentHarness.label}
                                          </span>
                                        </button>
                                      )}
                                    <button
                                      type="button"
                                      className="custom-pop-item"
                                      onClick={() => {
                                        handleSelectTab("accounts", draft.adapter);
                                      }}
                                    >
                                      <Plus size={13} />
                                      <span style={{ flex: 1 }}>
                                        添加 / 管理 {currentHarness.label} 账号
                                      </span>
                                      <ChevronRight size={13} style={{ color: "var(--ink-3)" }} />
                                    </button>
                                  </div>
                                )}
                              </div>
                              <div className="inset-div" />
                            </>
                          );
                        })()}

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
                              updateMemberDraft(
                                {
                                  ...draft,
                                  model: nextModel,
                                  reasoningEffort: nextEffort,
                                },
                                aliasesText,
                                true,
                              );
                              if (shouldClose) setOpenPop("none");
                            }}
                            onSelectEffort={(lv) =>
                              updateMemberDraft(
                                { ...draft, reasoningEffort: lv },
                                aliasesText,
                                true,
                              )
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
                              onCompositionStart={() => {
                                isComposingRef.current = true;
                              }}
                              onCompositionEnd={(e) => {
                                isComposingRef.current = false;
                                updateMemberDraft(
                                  { ...draft, name: e.currentTarget.value },
                                  aliasesText,
                                );
                              }}
                              onChange={(e) =>
                                updateMemberDraft(
                                  { ...draft, name: e.target.value },
                                  aliasesText,
                                )
                              }
                              onBlur={() => flushPendingMemberSave()}
                            />
                          </div>
                          <div className="field">
                            <label>@ 别名（逗号分隔）</label>
                            <input
                              value={aliasesText}
                              onCompositionStart={() => {
                                isComposingRef.current = true;
                              }}
                              onCompositionEnd={(e) => {
                                isComposingRef.current = false;
                                updateMemberDraft(draft, e.currentTarget.value);
                              }}
                              onChange={(e) => updateMemberDraft(draft, e.target.value)}
                              onBlur={() => flushPendingMemberSave()}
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
                            onChange={(e) =>
                              updateMemberDraft(
                                { ...draft, available: e.target.checked },
                                aliasesText,
                                true,
                              )
                            }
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
                    <div className="member-autosave-meta" aria-live="polite">
                      {savingMember ? (
                        <span className="member-autosave-saving">保存中...</span>
                      ) : memberNotice ? (
                        <span className="member-autosave-saved">
                          <Check size={12} />
                          <span>{memberNotice}</span>
                        </span>
                      ) : null}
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
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>界面风格</div>
                      <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                        {uiStyle === "catcafe"
                          ? "猫咖预置猫咪昵称、手绘猫头像与微暖纸面（不覆盖手动改过的成员）"
                          : "简约模式回归中性纸面，默认成员以 CLI 原名与官方图标呈现"}
                      </div>
                    </div>
                    <div className="theme-seg">
                      <button
                        type="button"
                        className={`theme-seg-btn${uiStyle === "catcafe" ? " is-active" : ""}`}
                        disabled={switchingStyle}
                        onClick={() => void handleSelectUIStyle("catcafe")}
                      >
                        <Cat size={13} />
                        <span>猫咖</span>
                      </button>
                      <button
                        type="button"
                        className={`theme-seg-btn${uiStyle === "minimal" ? " is-active" : ""}`}
                        disabled={switchingStyle}
                        onClick={() => void handleSelectUIStyle("minimal")}
                      >
                        <SlidersHorizontal size={13} />
                        <span>简约</span>
                      </button>
                    </div>
                  </div>

                  <div className="settings-row">
                    <div>
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>明暗外观</div>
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

                  <div className="settings-section-label">关于与自动更新</div>
                  <div className="settings-row">
                    <div style={{ minWidth: 0 }}>
                      <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>
                        Clowder AI{" "}
                        {updateState.status.currentVersion
                          ? /^[vV]/.test(updateState.status.currentVersion)
                            ? updateState.status.currentVersion
                            : `v${updateState.status.currentVersion}`
                          : ""}
                      </div>
                      <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                        {updateState.status.available
                          ? `发现新版本 ${updateState.status.latestVersion}，可查看更新内容并一键升级`
                          : updateState.status.state === "up_to_date"
                            ? "当前已是最新版本"
                            : updateState.status.error
                              ? `检查失败：${updateState.status.error}`
                              : desktopApp
                                ? "桌面客户端支持应用内下载校验并无中断热切换重启"
                                : "Web 服务支持检查更新与无中断热交接升级"}
                      </div>
                    </div>
                    <div style={{ display: "flex", alignItems: "center", gap: 6, flexShrink: 0 }}>
                      {updateState.status.available ? (
                        <button
                          type="button"
                          className="btn sm primary"
                          onClick={() => openUpdateModal()}
                        >
                          <RefreshCw size={12} />
                          <span>查看更新</span>
                        </button>
                      ) : (
                        <button
                          type="button"
                          className="btn sm"
                          disabled={updateState.checking}
                          onClick={() => void checkForAppUpdate({ openModalOnAvailable: true })}
                        >
                          <RefreshCw
                            size={12}
                            className={updateState.checking ? "is-spinning" : undefined}
                          />
                          <span>{updateState.checking ? "检查中…" : "检查更新"}</span>
                        </button>
                      )}
                    </div>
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
