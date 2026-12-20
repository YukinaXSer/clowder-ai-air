import {
  ArrowLeft,
  ArrowRight,
  Clock,
  Copy,
  ExternalLink,
  Globe,
  Layers,
  MessageSquareQuote,
  PauseCircle,
  RotateCw,
  WifiOff,
  X,
} from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { classifyBrowserError } from "../lib/browserViewport";
import {
  browserCommand,
  isWindowsDesktopChrome,
  retryLimitedPage,
  subscribeBrowser,
  supportsEmbeddedBrowser,
  triggerNativeResize,
  type BrowserState,
} from "../lib/desktopBridge";
import { useI18n } from "../lib/i18n";
import { writeTextToClipboard } from "../lib/messageCopy";
import { openExternalLink } from "../lib/openRouter";
import type { BrowserTab } from "../lib/workbenchTabs";
import { useBrowserViewport } from "./useBrowserViewport";
import "./BrowserTabView.css";

function BrowserActionButton({
  label,
  icon,
  onClick,
  disabled = false,
  compact = false,
}: {
  label: string;
  icon: ReactNode;
  onClick: () => void;
  disabled?: boolean;
  compact?: boolean;
}) {
  return (
    <button
      className={compact ? "browser-extra" : ""}
      data-native-tooltip
      title={label}
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
    >
      {icon}
    </button>
  );
}

function BrowserToolbar({
  addressRef,
  url,
  current,
  state,
  loading,
  issue,
  limit,
  notice,
  onUrlChange,
  onRun,
  onNotice,
  onCopy,
  onQuote,
  onExternal,
}: {
  addressRef: RefObject<HTMLInputElement | null>;
  url: string;
  current: string;
  state?: BrowserState;
  loading: boolean;
  issue?: string;
  limit?: BrowserState["limit"];
  notice?: { text: string; warning?: boolean };
  onUrlChange: (next: string) => void;
  onRun: (action: string, target?: string) => void;
  onNotice: (next: { text: string; warning?: boolean }) => void;
  onCopy: () => void;
  onQuote: () => void;
  onExternal: () => void;
}) {
  const { L } = useI18n();
  return (
    <div className="browser-bar">
      <BrowserActionButton label={L("后退", "Back")} icon={<ArrowLeft />} onClick={() => onRun("back")} disabled={!state?.canBack} />
      <BrowserActionButton label={L("前进", "Forward")} icon={<ArrowRight />} onClick={() => onRun("forward")} disabled={!state?.canForward} compact />
      {loading && !issue ? (
        <BrowserActionButton label={L("停止", "Stop")} icon={<X />} onClick={() => onRun("stop")} disabled={!state?.navigationId} />
      ) : (
        <BrowserActionButton
          label={L("刷新", "Reload")}
          icon={<RotateCw />}
          onClick={() => onRun(issue || limit ? "navigate" : "reload")}
          disabled={!current}
        />
      )}
      <div className="browser-address">
        <input
          ref={addressRef}
          autoFocus={!current}
          value={url}
          placeholder={L("输入网址", "Enter URL")}
          onChange={(e) => onUrlChange(e.target.value)}
          onFocus={(e) => e.target.select()}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === "Escape") {
              onUrlChange(current);
              e.currentTarget.blur();
            }
            if (e.key !== "Enter" || !url.trim()) return;
            const raw = url.trim();
            const target =
              /^[a-z][a-z+.-]*:/i.test(raw) && !/^[^/]+:\d+/.test(raw)
                ? raw
                : (/^(localhost|127\.|\[::1\])/i.test(raw) ? "http://" : "https://") + raw;
            if (!/^https?:\/\//i.test(target)) {
              onNotice({ text: L("仅支持 HTTP(S) 网址", "HTTP(S) only"), warning: true });
              return;
            }
            e.currentTarget.blur();
            onRun("navigate", target);
          }}
        />
        {notice && (
          <span role="status" data-warning={notice.warning}>
            {notice.text}
          </span>
        )}
      </div>
      <BrowserActionButton label={L("复制链接", "Copy link")} icon={<Copy />} onClick={onCopy} disabled={!current} compact />
      <BrowserActionButton label={L("发到聊天", "Send to chat")} icon={<MessageSquareQuote />} onClick={onQuote} disabled={!current} compact />
      <BrowserActionButton label={L("在默认浏览器打开", "Open externally")} icon={<ExternalLink />} onClick={onExternal} disabled={!current} />
      {loading && !issue && <span className="browser-progress" role="progressbar" />}
    </div>
  );
}

function getBrowserErrorReason(issue: string | undefined, L: ReturnType<typeof useI18n>["L"]) {
  const errorKind = classifyBrowserError(issue);
  if (errorKind === "cert") return L("无法验证此网站的安全证书", "The site certificate could not be verified");
  if (errorKind === "timeout") return L("连接超时，请稍后重试", "Connection timed out. Try again later.");
  if (errorKind === "interrupted") return L("连接已中断，请重试", "Connection interrupted. Try again.");
  if (errorKind === "offline") return L("网络已断开，请检查连接", "You appear to be offline.");
  if (errorKind === "not_found") return L("找不到网站，请检查网址", "Site not found. Check the address.");
  if (errorKind === "connect") return L("无法连接到网站", "Could not connect to the site");
  return L("请检查网址或稍后重试", "Check the address or try again later.");
}

function BrowserStatusOverlay(props: {
  supported: boolean;
  limit?: BrowserState["limit"];
  issue?: string;
  slow: boolean;
  current: string;
  waiting: boolean;
  covered: boolean;
  releasing: boolean;
  onReplacePage: (id: string) => void;
  onRetry: () => void;
  onExternal: () => void;
  onCopy: () => void;
}) {
  const { L } = useI18n();
  const { supported, limit, issue, slow, current, waiting, covered, releasing } = props;
  const reason = getBrowserErrorReason(issue, L);

  return (
    <div className="browser-status" role="status">
      {limit ? <Layers /> : issue ? <WifiOff /> : slow || waiting ? <Clock /> : covered ? <PauseCircle /> : <Globe />}
      <strong>
        {!supported
          ? L("当前环境不支持内嵌网页", "Embedded browsing unavailable")
          : limit
            ? L("已打开 3 个网页", "Three pages are open")
            : issue
              ? L("网页加载失败", "Page failed to load")
              : slow
                ? L("加载时间较长", "Still loading")
                : !current
                  ? L("新标签页", "New tab")
                  : waiting
                    ? L("正在加载…", "Loading…")
                    : L("已暂停显示", "Page hidden")}
      </strong>
      <span>
        {!supported
          ? L("可在默认浏览器中继续", "Continue in the default browser")
          : limit
            ? L("选择要关闭的网页，未提交的内容可能丢失。", "Choose a page to close. Unsaved changes may be lost.")
            : issue
              ? reason
              : slow
                ? L("可以继续等待，或重新加载网页", "Wait a little longer or try again.")
                : !current
                  ? L("在上方输入网址，按回车打开", "Enter a URL above and press Enter")
                  : waiting
                    ? L("正在连接网站", "Connecting to the site")
                    : L("关闭弹层或结束拖动后恢复", "Close the overlay or finish resizing to resume.")}
      </span>
      {issue && <small>{issue}</small>}
      {current && (!supported || limit || issue || slow) && (
        <div className="browser-actions">
          {limit?.map((item) => (
            <button
              key={item.tabId}
              disabled={releasing}
              data-native-tooltip
              title={item.title}
              onClick={() => props.onReplacePage(item.tabId)}
            >
              <span>
                {item.pinned && L("固定页 · ", "Pinned · ")}
                {L("关闭「", "Close “")}
                {item.title}
              </span>
              {L("」并加载", "” and load")}
            </button>
          ))}
          {supported && !limit && <button onClick={props.onRetry}>{L("重试", "Retry")}</button>}
          <button onClick={props.onExternal}>{L("在默认浏览器打开", "Open externally")}</button>
          {!supported && <button onClick={props.onCopy}>{L("复制链接", "Copy link")}</button>}
        </div>
      )}
    </div>
  );
}

function useBrowserEdgeResize(slot: RefObject<HTMLDivElement | null>, enabled: boolean) {
  const [edge, setEdge] = useState<{ left: number; top: number }>();
  useLayoutEffect(() => {
    const node = slot.current;
    if (!node || !enabled) return;
    const measure = () => {
      const { left, top } = node.getBoundingClientRect();
      setEdge({ left, top });
    };
    const resize = new ResizeObserver(measure);
    resize.observe(node);
    window.addEventListener("resize", measure);
    measure();
    return () => {
      resize.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [slot, enabled]);
  return edge;
}

function BrowserEdgeResizers({ edge }: { edge: { left: number; top: number } }) {
  return createPortal(
    (["e", "s", "se"] as const).map((side) => (
      <div
        key={side}
        className="browser-edge"
        data-edge={side}
        style={side === "e" ? { top: edge.top } : side === "s" ? { left: edge.left } : undefined}
        onMouseDown={(event) => {
          if (event.button === 0) triggerNativeResize(side);
        }}
      />
    )),
    document.body,
  );
}

function useBrowserTransientFlags(loading: boolean, navigationId: number | undefined) {
  const [slow, setSlow] = useState(false);
  const [notice, setNotice] = useState<{ text: string; warning?: boolean }>();

  useEffect(() => {
    setSlow(false);
    if (!loading) return;
    const timer = setTimeout(() => setSlow(true), 6000);
    return () => clearTimeout(timer);
  }, [loading, navigationId]);

  useEffect(() => {
    if (!notice) return;
    const timer = setTimeout(() => setNotice(undefined), 1600);
    return () => clearTimeout(timer);
  }, [notice]);

  return { slow, notice, setNotice };
}

function useBrowserTabSync(
  tab: BrowserTab,
  supported: boolean,
  address: RefObject<HTMLInputElement | null>,
  onReleased: (id: string) => void,
) {
  const [url, setURL] = useState(tab.url);
  const [state, setState] = useState<BrowserState>();
  const [error, setError] = useState("");
  const [releasing, setReleasing] = useState(false);
  const fail = useCallback((e: Error) => setError(e.message), []);
  const current = state?.url || tab.url;
  const initial = useRef(tab.url);
  const pinned = useRef(tab.pinned);
  pinned.current = tab.pinned;
  const loading = state?.loading ?? Boolean(current);
  const { slow, notice, setNotice } = useBrowserTransientFlags(loading, state?.navigationId);

  useEffect(() => {
    if (!supported) return;
    let alive = true;
    const refresh = () => {
      if (!initial.current) return;
      void browserCommand("create", tab.id, { url: initial.current, pinned: pinned.current })
        .then((s) => (s.limit ? s : browserCommand("state", tab.id, { pinned: pinned.current })))
        .then((s) => {
          if (alive && s.tabId) setState(s);
        })
        .catch(fail);
    };
    const off = subscribeBrowser({
      browser_state: (s) => {
        if (s.tabId === tab.id) {
          setState(s);
          if (!s.error) setError("");
        }
      },
      browser_key: (e) => {
        if (e.tabId === tab.id && e.key === "L") {
          address.current?.focus();
          address.current?.select();
        }
      },
      reconnect: refresh,
    });
    refresh();
    return () => {
      alive = false;
      off();
    };
  }, [tab.id, supported, fail, address]);

  useEffect(() => {
    initial.current = current;
    if (document.activeElement !== address.current) setURL(current);
  }, [current, address]);

  function run(action: string, target = current) {
    setError("");
    void browserCommand(action, tab.id, { url: target, pinned: pinned.current })
      .then((s) => {
        if (s.limit) setState(s);
      })
      .catch(fail);
  }

  useLayoutEffect(
    () =>
      retryLimitedPage(state, (next) => {
        setState(next);
        run("create", next.url);
      }),
    [state, tab.id],
  );

  async function replacePage(id: string) {
    setReleasing(true);
    try {
      await browserCommand("destroy", id);
      onReleased(id);
    } catch (e) {
      fail(e as Error);
    } finally {
      setReleasing(false);
    }
  }

  return { url, setURL, state, error, slow, notice, setNotice, releasing, fail, current, loading, run, replacePage };
}

export function BrowserTabView({
  tab,
  onQuote,
  onReleased,
  windowFixed,
}: {
  tab: BrowserTab;
  windowFixed: boolean;
  onReleased: (id: string) => void;
  onQuote: (url: string, title: string) => void;
}) {
  const { L } = useI18n();
  const supported = supportsEmbeddedBrowser();
  const address = useRef<HTMLInputElement>(null);
  const { url, setURL, state, error, slow, notice, setNotice, releasing, fail, current, loading, run, replacePage } =
    useBrowserTabSync(tab, supported, address, onReleased);
  const limit = state?.limit;
  const issue = error || state?.error;
  const waiting = loading && ((!state?.canBack && !state?.title) || slow);
  const { slot, covered } = useBrowserViewport(tab.id, supported && !!current && !issue && !waiting && !limit, fail);
  const useEdgeResize = supported && isWindowsDesktopChrome() && !windowFixed;
  const edge = useBrowserEdgeResize(slot, useEdgeResize);

  const external = () => void openExternalLink(current);
  const copy = () => {
    void writeTextToClipboard(current).then((ok) =>
      setNotice(ok ? { text: L("已复制", "Copied") } : { text: L("复制失败", "Copy failed"), warning: true }),
    );
  };

  return (
    <div className="browser-view">
      {useEdgeResize && edge && <BrowserEdgeResizers edge={edge} />}
      <BrowserToolbar
        addressRef={address}
        url={url}
        current={current}
        state={state}
        loading={loading}
        issue={issue}
        limit={limit}
        notice={notice}
        onUrlChange={setURL}
        onRun={run}
        onNotice={setNotice}
        onCopy={copy}
        onQuote={() => {
          onQuote(current, tab.title);
          setNotice({ text: L("已插入输入框", "Inserted into draft") });
        }}
        onExternal={external}
      />
      <div className="browser-slot" ref={slot}>
        {(!supported || limit || issue || slow || !current || waiting || covered) && (
          <BrowserStatusOverlay
            supported={supported}
            limit={limit}
            issue={issue}
            slow={slow}
            current={current}
            waiting={waiting}
            covered={covered}
            releasing={releasing}
            onReplacePage={(id) => void replacePage(id)}
            onRetry={() => run("navigate")}
            onExternal={external}
            onCopy={copy}
          />
        )}
      </div>
    </div>
  );
}
