import { Bell, BellOff, Search } from "lucide-react";
import { useEffect, useState, type MouseEvent } from "react";
import {
  closeDesktopWindow,
  fetchDesktopWindowState,
  minimiseDesktopWindow,
  subscribeDesktopWindowState,
  toggleMaximiseDesktopWindow,
  triggerNativeTitlebarDoubleClick,
  triggerNativeWindowDrag,
  type DesktopWindowState,
} from "../lib/desktopBridge";
import "./DesktopTitlebar.css";

interface DesktopTitlebarProps {
  platform: string;
  notificationsMuted: boolean;
  onToggleMute: () => void;
  onOpenSearch: () => void;
}

const INTERACTIVE_SELECTOR = "button, a, input, textarea, select, [data-no-drag='true']";

export function DesktopTitlebar({
  platform,
  notificationsMuted,
  onToggleMute,
  onOpenSearch,
}: DesktopTitlebarProps) {
  const isMac = platform === "darwin";
  const isWindows = platform === "windows";
  const [winState, setWinState] = useState<DesktopWindowState>({
    maximised: false,
    fullscreen: false,
    focused: true,
  });

  useEffect(() => {
    let active = true;
    void fetchDesktopWindowState().then((st) => {
      if (active && st) setWinState(st);
    });
    const unsub = subscribeDesktopWindowState((st) => {
      if (active) setWinState(st);
    });
    return () => {
      active = false;
      unsub();
    };
  }, []);

  const isInteractiveTarget = (target: EventTarget | null): boolean => {
    if (!(target instanceof Element)) return false;
    return target.closest(INTERACTIVE_SELECTOR) !== null;
  };

  const handleMouseDown = (e: MouseEvent<HTMLElement>) => {
    if (e.button !== 0 || e.detail !== 1) return;
    if (isInteractiveTarget(e.target)) return;
    // Windows relies on native WebView2 app-region: drag (NonClientRegionSupport).
    // macOS WKWebView triggers native NSWindow drag through Wails' message bridge.
    if (isMac) {
      triggerNativeWindowDrag();
    }
  };

  const handleDoubleClick = (e: MouseEvent<HTMLElement>) => {
    if (e.button !== 0) return;
    if (isInteractiveTarget(e.target)) return;
    if (isMac) {
      triggerNativeTitlebarDoubleClick();
    }
  };

  const shortcutLabel = isMac ? "⌘K" : "Ctrl+K";

  return (
    <header
      className={`desktop-titlebar${isMac ? " is-mac" : ""}${isWindows ? " is-win" : ""}${winState.fullscreen ? " is-fullscreen" : ""}${winState.focused ? "" : " is-unfocused"}`}
      onMouseDown={handleMouseDown}
      onDoubleClick={handleDoubleClick}
    >
      <div className="dt-left">
        {isMac ? (
          <div className="dt-mac-traffic-spacer" aria-hidden="true" />
        ) : (
          <div className="dt-brand">
            <img
              className="dt-brand-icon"
              src="/favicon-32x32.png"
              alt=""
              width={16}
              height={16}
              draggable={false}
            />
            <span className="dt-brand-name">Clowder AI</span>
          </div>
        )}
      </div>

      <button
        type="button"
        className="dt-search-pill"
        data-no-drag="true"
        title={`全局搜索话题与消息（${shortcutLabel}）`}
        aria-label={`全局搜索话题与消息（${shortcutLabel}）`}
        onClick={onOpenSearch}
      >
        <span className="dt-search-pill-l">
          <Search size={12.5} strokeWidth={1.9} className="dt-search-ico" />
          <span className="dt-search-placeholder">查找话题与消息…</span>
        </span>
        <kbd className="dt-search-kbd">{shortcutLabel}</kbd>
      </button>

      <div className="dt-right">
        <button
          type="button"
          className={`dt-tool-btn${notificationsMuted ? " is-muted" : ""}`}
          data-no-drag="true"
          title={
            notificationsMuted
              ? "提醒已静音 · 点击恢复桌面通知与提示音"
              : "临时静音（暂停桌面通知与提示音）"
          }
          aria-label={notificationsMuted ? "恢复提醒" : "临时静音"}
          aria-pressed={notificationsMuted}
          onClick={onToggleMute}
        >
          {notificationsMuted ? <BellOff size={14} /> : <Bell size={14} />}
        </button>

        {isWindows && (
          <div className="dt-win-controls" data-no-drag="true" role="group" aria-label="窗口控制">
            <button
              type="button"
              className="dt-win-btn"
              title="最小化"
              aria-label="最小化"
              onClick={() => void minimiseDesktopWindow()}
            >
              <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
                <path d="M1 5h8" stroke="currentColor" strokeWidth="1" />
              </svg>
            </button>
            <button
              type="button"
              className="dt-win-btn"
              title={winState.maximised ? "还原" : "最大化"}
              aria-label={winState.maximised ? "还原" : "最大化"}
              onClick={() => void toggleMaximiseDesktopWindow()}
            >
              {winState.maximised ? (
                <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
                  <path
                    d="M3 2.5h4.5a1 1 0 0 1 1 1V8"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1"
                  />
                  <rect
                    x="1.5"
                    y="3.5"
                    width="5.5"
                    height="5.5"
                    rx="0.8"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1"
                  />
                </svg>
              ) : (
                <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
                  <rect
                    x="1.5"
                    y="1.5"
                    width="7"
                    height="7"
                    rx="0.9"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1"
                  />
                </svg>
              )}
            </button>
            <button
              type="button"
              className="dt-win-btn is-close"
              title="关闭窗口（隐藏到系统托盘）"
              aria-label="关闭窗口"
              onClick={() => void closeDesktopWindow()}
            >
              <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
                <path d="M1.5 1.5l7 7M8.5 1.5l-7 7" stroke="currentColor" strokeWidth="1.05" />
              </svg>
            </button>
          </div>
        )}
      </div>
    </header>
  );
}
