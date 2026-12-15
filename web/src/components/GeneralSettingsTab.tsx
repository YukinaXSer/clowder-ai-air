import {
  Bell,
  BellOff,
  BellRing,
  Cat,
  Check,
  Monitor,
  Moon,
  RefreshCw,
  Settings,
  Sun,
  Terminal,
  Volume2,
} from "lucide-react";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import {
  checkForAppUpdate,
  getAppUpdateState,
  openUpdateModal,
  subscribeAppUpdateState,
} from "../lib/appUpdate";
import type { UIStyle } from "../lib/api";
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
import type { ThemePref } from "./SettingsModal";
import "./GeneralSettingsTab.css";

interface GeneralSettingsTabProps {
  themePref: ThemePref;
  uiStyle: UIStyle;
  switchingStyle: boolean;
  notificationPrefs: NotificationPrefs;
  onChangeTheme: (pref: ThemePref) => void;
  onSelectUIStyle: (style: UIStyle) => Promise<void> | void;
  onChangeNotificationPrefs: (next: NotificationPrefs) => void;
}

const EVENT_ROWS: {
  kind: NotificationKind;
  title: string;
  shortHint: string;
  desc: string;
}[] = [
  {
    kind: "ping",
    title: "@我 / 等你回复",
    shortHint: "ping 或外部事件",
    desc: "成员调用 clowder ping 主动 @ 你，或外部事件进入「待我回复」",
  },
  {
    kind: "error",
    title: "运行出错 / 需要重登",
    shortHint: "中断或凭证过期",
    desc: "成员异常中断、自动重试耗尽或本机 CLI 登录凭证过期",
  },
  {
    kind: "done",
    title: "后台任务完成",
    shortHint: "整轮收工",
    desc: "话题内整轮所有成员回复收工（手动停止不触发）",
  },
  {
    kind: "work",
    title: "新作品交稿",
    shortHint: "新版本发布",
    desc: "成员发布新版本交互原型、图表或文档作品",
  },
];

export function GeneralSettingsTab({
  themePref,
  uiStyle,
  switchingStyle,
  notificationPrefs,
  onChangeTheme,
  onSelectUIStyle,
  onChangeNotificationPrefs,
}: GeneralSettingsTabProps) {
  const [desktopPerm, setDesktopPerm] = useState<DesktopPermissionState>(() =>
    getDesktopPermissionState(),
  );
  const updateState = useSyncExternalStore(
    subscribeAppUpdateState,
    getAppUpdateState,
    getAppUpdateState,
  );
  const [testNoticeMsg, setTestNoticeMsg] = useState("");
  const [testSent, setTestSent] = useState(false);
  const [testRingKey, setTestRingKey] = useState(0);
  const testSentTimerRef = useRef<number | null>(null);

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

  const desktopCompactSubtext = (() => {
    switch (desktopPerm) {
      case "granted":
        return notificationPrefs.desktopEnabled
          ? "已授权 · 点击通知直达话题"
          : "已获授权 · 当前已关闭弹窗";
      case "default":
        return "首次开启时请求权限";
      case "denied":
        return desktopApp ? "系统已关闭通知权限" : "浏览器已拦截通知";
      case "insecure":
        return "非 HTTPS / localhost 已禁用";
      default:
        return desktopApp ? "仅桌面应用可用" : "当前浏览器不支持";
    }
  })();

  return (
    <div className="settings-body settings-body-general">
      <div className="general-sec-head">
        <span>外观与风格</span>
      </div>
      <div className="general-look-grid">
        <button
          type="button"
          className={`general-style-card${uiStyle === "catcafe" ? " is-active" : ""}`}
          aria-pressed={uiStyle === "catcafe"}
          disabled={switchingStyle}
          title="猫咖预置猫咪昵称、手绘猫头像与微暖纸面（不覆盖手动改过的成员）"
          onClick={() => void onSelectUIStyle("catcafe")}
        >
          <div className="general-thumb general-thumb-cat" aria-hidden="true">
            <div className="general-thumb-sb">
              <span className="general-thumb-dot is-on" />
              <span className="general-thumb-dot" />
              <span className="general-thumb-dot" />
            </div>
            <div className="general-thumb-main">
              <div className="general-thumb-msg">
                <span className="general-thumb-av is-cat">
                  <Cat size={9} strokeWidth={2.3} />
                </span>
                <span className="general-thumb-line" />
              </div>
              <span className="general-thumb-line is-short" />
            </div>
          </div>
          <div className="general-style-foot">
            <div className="general-style-copy">
              <span className="general-style-name">猫咖</span>
              <span className="general-style-sub">手绘猫头像 · 微暖纸面</span>
            </div>
            <span className="general-check-mark" aria-hidden="true">
              <Check size={10} strokeWidth={3} />
            </span>
          </div>
        </button>

        <button
          type="button"
          className={`general-style-card${uiStyle === "minimal" ? " is-active" : ""}`}
          aria-pressed={uiStyle === "minimal"}
          disabled={switchingStyle}
          title="简约模式回归中性纸面，默认成员以 CLI 原名与官方图标呈现"
          onClick={() => void onSelectUIStyle("minimal")}
        >
          <div className="general-thumb general-thumb-min" aria-hidden="true">
            <div className="general-thumb-sb">
              <span className="general-thumb-dot is-on" />
              <span className="general-thumb-dot" />
              <span className="general-thumb-dot" />
            </div>
            <div className="general-thumb-main">
              <div className="general-thumb-msg">
                <span className="general-thumb-av is-min">
                  <Terminal size={9} strokeWidth={2.3} />
                </span>
                <span className="general-thumb-line" />
              </div>
              <span className="general-thumb-line is-short" />
            </div>
          </div>
          <div className="general-style-foot">
            <div className="general-style-copy">
              <span className="general-style-name">简约</span>
              <span className="general-style-sub">CLI 原名 · 中性白纸</span>
            </div>
            <span className="general-check-mark" aria-hidden="true">
              <Check size={10} strokeWidth={3} />
            </span>
          </div>
        </button>

        <div className="general-theme-col" role="group" aria-label="明暗外观">
          <div className="general-theme-label">明暗</div>
          <div className="general-theme-opts">
            <button
              type="button"
              className={`general-theme-opt${themePref === "light" ? " is-active" : ""}`}
              aria-pressed={themePref === "light"}
              onClick={() => onChangeTheme("light")}
            >
              <Sun size={13} />
              <span>浅色纸面</span>
            </button>
            <button
              type="button"
              className={`general-theme-opt${themePref === "dark" ? " is-active" : ""}`}
              aria-pressed={themePref === "dark"}
              onClick={() => onChangeTheme("dark")}
            >
              <Moon size={13} />
              <span>深色模式</span>
            </button>
            <button
              type="button"
              className={`general-theme-opt${themePref === "system" ? " is-active" : ""}`}
              aria-pressed={themePref === "system"}
              onClick={() => onChangeTheme("system")}
            >
              <Monitor size={13} />
              <span>跟随系统</span>
            </button>
          </div>
        </div>
      </div>

      <div className="general-sec-head" style={{ marginTop: 2 }}>
        <span>通知与提示音</span>
        <span className="general-sec-meta">仅当前设备生效</span>
      </div>

      {notificationPrefs.muted && (
        <div className="notify-muted-banner">
          <BellOff size={14} />
          <span>当前处于临时静音，所有桌面通知与提示音已暂停</span>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() =>
              onChangeNotificationPrefs({ ...notificationPrefs, muted: false })
            }
          >
            恢复提醒
          </button>
        </div>
      )}

      <div className="inset-group">
        <div className="general-inset-row">
          <div className="general-row-copy" title={desktopSubtext}>
            <div className="general-row-inline">
              <span className="general-row-title">
                {desktopApp ? "系统桌面通知" : "浏览器桌面通知"}
              </span>
              <span className="general-row-hint">{desktopCompactSubtext}</span>
            </div>
            {testNoticeMsg && <div className="general-row-feedback">{testNoticeMsg}</div>}
          </div>
          <div className="general-row-ctrl">
            {desktopPerm === "granted" ? (
              <>
                {notificationPrefs.desktopEnabled && (
                  <button
                    type="button"
                    className={`btn notify-test-btn${testSent ? " is-sent" : ""}`}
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
                className="btn btn-sm primary"
                onClick={() => void handleEnableDesktop()}
              >
                <Bell size={12} />
                <span>授权并开启</span>
              </button>
            ) : desktopPerm === "denied" && desktopApp && canOpenDesktopSettings ? (
              <button
                type="button"
                className="btn btn-sm"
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

        <div className="inset-div" />

        <div className="general-inset-row">
          <div
            className="general-row-copy"
            title="内置轻柔合成音色，自动区分 @你、报错、完工与交稿"
          >
            <div className="general-row-inline">
              <span className="general-row-title">提示音</span>
              <span className="general-row-hint">区分 @你 / 报错 / 完工 / 交稿</span>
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

        <div className="inset-div" />

        <div className="general-inset-row">
          <div
            className="general-row-copy"
            title="默认正盯着当前话题时不打扰，切到别的话题或别的窗口时提醒"
          >
            <div className="general-row-inline">
              <span className="general-row-title">提醒时机</span>
              <span className="general-row-hint">
                {notificationPrefs.scope === "unfocused"
                  ? "切出当前话题时触发"
                  : "当前与后台均提醒"}
              </span>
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
      </div>

      <div className="general-sec-head" style={{ marginTop: 2 }}>
        <span>提醒场景</span>
      </div>

      <div className="inset-group">
        {EVENT_ROWS.map((row, idx) => (
          <div key={row.kind}>
            {idx > 0 && <div className="inset-div" />}
            <div className="general-event-row">
              <label className="general-event-check" title={row.desc}>
                <input
                  type="checkbox"
                  checked={notificationPrefs.events[row.kind]}
                  onChange={(e) => handleToggleEvent(row.kind, e.target.checked)}
                />
                <span className="general-event-title">{row.title}</span>
                <span className="general-event-hint">{row.shortHint}</span>
              </label>
              <button
                type="button"
                className="icon-btn notify-preview-btn"
                title={`试听「${row.title}」提示音`}
                onClick={() => playAlertSound(row.kind, notificationPrefs.soundVolume)}
              >
                <Volume2 size={14} />
              </button>
            </div>
          </div>
        ))}
      </div>

      <div className="general-sec-head" style={{ marginTop: 2 }}>
        <span>关于与更新</span>
      </div>

      <div className="inset-group">
        <div className="general-inset-row">
          <div
            className="general-row-copy"
            title={
              updateState.status.available
                ? `发现新版本 ${updateState.status.latestVersion}，可查看更新内容并一键升级`
                : updateState.status.state === "up_to_date"
                  ? "当前已是最新版本"
                  : updateState.status.error
                    ? `检查失败：${updateState.status.error}`
                    : desktopApp
                      ? "桌面客户端支持应用内下载校验并无中断热切换重启"
                      : "Web 服务支持检查更新与无中断热交接升级"
            }
          >
            <div className="general-row-inline">
              <span className="general-row-title">
                Clowder AI{" "}
                {updateState.status.currentVersion
                  ? /^[vV]/.test(updateState.status.currentVersion)
                    ? updateState.status.currentVersion
                    : `v${updateState.status.currentVersion}`
                  : ""}
              </span>
              <span className="general-row-hint">
                {updateState.status.available
                  ? `发现新版本 ${updateState.status.latestVersion}`
                  : updateState.status.state === "up_to_date"
                    ? "已是最新版本"
                    : updateState.status.error
                      ? `检查失败：${updateState.status.error}`
                      : "支持无中断热更新"}
              </span>
            </div>
          </div>
          <div className="general-row-ctrl">
            {updateState.status.available ? (
              <button
                type="button"
                className="btn btn-sm primary"
                onClick={() => openUpdateModal()}
              >
                <RefreshCw size={12} />
                <span>查看更新</span>
              </button>
            ) : (
              <button
                type="button"
                className="btn btn-sm"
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
      </div>
    </div>
  );
}
