import { RefreshCw, X } from "lucide-react";
import { useEffect, useSyncExternalStore } from "react";
import {
  applyAppUpdate,
  dismissUpdateNotice,
  getAppUpdateState,
  openUpdateModal,
  startAppUpdateMonitor,
  subscribeAppUpdateState,
} from "../lib/appUpdate";
import { UpdateModal } from "./UpdateModal";
import "./UpdateNotice.css";

function formatTag(raw?: string): string {
  const s = (raw || "").trim();
  if (!s) return "";
  return /^[vV]/.test(s) ? s : `v${s}`;
}

/** Quiet HeiNote-style bottom-right corner pill + changelog/update modal. */
export function UpdateNotice() {
  const update = useSyncExternalStore(
    subscribeAppUpdateState,
    getAppUpdateState,
    getAppUpdateState,
  );

  useEffect(() => startAppUpdateMonitor(), []);

  const { status, dismissed, modalOpen, reloadNeeded, reloadVersion } = update;
  const isBusy =
    status.state === "downloading" ||
    status.state === "installing" ||
    status.state === "restarting";
  const isWaitingIdle = status.state === "waiting_idle";
  const showPill =
    reloadNeeded ||
    isBusy ||
    isWaitingIdle ||
    (update.autoCheck && status.available && !dismissed);

  if (!showPill && !modalOpen) return null;

  const latestTag = formatTag(reloadNeeded ? reloadVersion : status.latestVersion);
  const isDesktop = status.runtimeKind === "desktop";

  let label = "发现新版本";
  if (reloadNeeded) {
    label = latestTag ? `服务已更新至 ${latestTag}` : "服务已更新";
  } else if (status.state === "downloading" || status.state === "installing") {
    label = latestTag ? `正在更新 ${latestTag}…` : "正在更新…";
  } else if (status.state === "restarting") {
    label = latestTag ? `正在重启切换 ${latestTag}…` : "正在重启…";
  } else if (isWaitingIdle) {
    label = latestTag ? `新版本 ${latestTag} 已就绪` : "新版本已就绪";
  } else if (status.state === "error" && status.available) {
    label = latestTag ? `更新 ${latestTag} 失败` : "更新失败";
  } else if (latestTag) {
    label = isDesktop ? `发现新版客户端 ${latestTag}` : `发现新版本 ${latestTag}`;
  }

  const actionLabel = reloadNeeded
    ? "刷新页面"
    : isBusy
      ? "查看进度"
      : isWaitingIdle
        ? "立即重启"
        : "查看更新";

  const onAction = () => {
    if (reloadNeeded) {
      void applyAppUpdate();
    } else if (isWaitingIdle) {
      openUpdateModal();
    } else {
      openUpdateModal();
    }
  };

  return (
    <>
      {showPill && (
        <div className="update-corner-stack" role="region" aria-label="版本更新通知">
          <div
            className={`update-pill${status.state === "error" ? " is-error" : ""}`}
            role="status"
            aria-live="polite"
          >
            <RefreshCw
              size={13}
              aria-hidden="true"
              className={isBusy ? "update-spin" : undefined}
            />
            <span className="update-pill__text">{label}</span>
            <button
              type="button"
              className="update-pill__action"
              onClick={onAction}
            >
              {actionLabel}
            </button>
            {!isBusy && !isWaitingIdle && (
              <button
                type="button"
                className="update-pill__close"
                aria-label="暂不更新"
                title="暂不提醒此版本"
                onClick={() => dismissUpdateNotice()}
              >
                <X size={12} aria-hidden="true" />
              </button>
            )}
          </div>
        </div>
      )}
      <UpdateModal update={update} />
    </>
  );
}
