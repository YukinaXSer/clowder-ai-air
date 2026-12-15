import {
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Copy,
  ExternalLink,
  Loader2,
  RefreshCw,
  RotateCcw,
  Terminal,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type DetectedHarness,
  type LoginFlowSnapshot,
} from "../lib/api";
import { HarnessGlyph, getHarnessInfo } from "./AgentAvatar";
import "./HarnessLoginModal.css";

export interface HarnessLoginRequest {
  adapter: string;
  topicId?: string;
  agentId?: string;
  agentName?: string;
  reason?: string;
}

interface HarnessLoginModalProps {
  request: HarnessLoginRequest;
  onClose: () => void;
  onLoginSucceeded?: (adapter: string) => void;
  onRetryAgent?: (topicId: string, agentId: string) => Promise<void> | void;
}

export function HarnessLoginModal({
  request,
  onClose,
  onLoginSucceeded,
  onRetryAgent,
}: HarnessLoginModalProps) {
  const [harness, setHarness] = useState<DetectedHarness | null>(null);
  const [loadingHarness, setLoadingHarness] = useState(true);
  const [selectedMethod, setSelectedMethod] = useState<string>("");
  const [flow, setFlow] = useState<LoginFlowSnapshot | null>(null);
  const [startErr, setStartErr] = useState("");
  const [callbackInput, setCallbackInput] = useState("");
  const [sendingInput, setSendingInput] = useState(false);
  const [inputErr, setInputErr] = useState("");
  const [copiedKey, setCopiedKey] = useState<"" | "url" | "code">("");
  const [showOutput, setShowOutput] = useState(false);
  const [retrying, setRetrying] = useState(false);

  const activeFlowIdRef = useRef<string>("");
  const notifiedSuccessRef = useRef<boolean>(false);

  const info = getHarnessInfo(request.adapter);
  const label = harness?.label || info.label || request.adapter;

  const cancelActiveFlow = useCallback(async () => {
    const fid = activeFlowIdRef.current;
    if (!fid) return;
    activeFlowIdRef.current = "";
    try {
      await api.cancelHarnessLogin(fid);
    } catch {
      // ignore already-finished flow
    }
  }, []);

  const launchFlow = useCallback(
    async (adapterId: string, methodId?: string) => {
      await cancelActiveFlow();
      setStartErr("");
      setInputErr("");
      setCallbackInput("");
      notifiedSuccessRef.current = false;
      try {
        const snap = await api.startHarnessLogin(adapterId, methodId || undefined);
        activeFlowIdRef.current = snap.flowId;
        setFlow(snap);
        setSelectedMethod(snap.method);
      } catch (e) {
        setFlow(null);
        setStartErr(e instanceof Error ? e.message : String(e));
      }
    },
    [cancelActiveFlow],
  );

  // Resolve harness capability first, then start default login flow if supported.
  useEffect(() => {
    let cancelled = false;
    setLoadingHarness(true);
    setFlow(null);
    setStartErr("");
    notifiedSuccessRef.current = false;

    api
      .listHarnesses(false)
      .then((list) => {
        if (cancelled) return;
        const found = list.find((h) => h.id === request.adapter) ?? null;
        setHarness(found);
        setLoadingHarness(false);
        if (found?.installed && found.canLogin) {
          const defaultMethod = found.loginMethods?.[0]?.id ?? "";
          setSelectedMethod(defaultMethod);
          void launchFlow(request.adapter, defaultMethod);
        }
      })
      .catch((e) => {
        if (cancelled) return;
        setLoadingHarness(false);
        setStartErr(e instanceof Error ? e.message : String(e));
      });

    return () => {
      cancelled = true;
      void cancelActiveFlow();
    };
  }, [request.adapter, launchFlow, cancelActiveFlow]);

  // Poll running login flow until terminal state.
  useEffect(() => {
    if (!flow) return;
    if (flow.status !== "starting" && flow.status !== "waiting") {
      if (flow.status === "succeeded" && !notifiedSuccessRef.current) {
        notifiedSuccessRef.current = true;
        activeFlowIdRef.current = "";
        onLoginSucceeded?.(request.adapter);
      } else if (flow.status !== "succeeded") {
        activeFlowIdRef.current = "";
      }
      return;
    }

    const timer = window.setInterval(() => {
      api
        .getHarnessLogin(flow.flowId)
        .then((next) => {
          setFlow((prev) => (prev && prev.flowId === next.flowId ? next : prev));
        })
        .catch(() => {
          // transient poll failure; retry next tick
        });
    }, 650);

    return () => window.clearInterval(timer);
  }, [flow, onLoginSucceeded, request.adapter]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        void handleClose();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  const handleClose = async () => {
    await cancelActiveFlow();
    onClose();
  };

  const handleCopy = async (key: "url" | "code", text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      window.setTimeout(() => setCopiedKey((cur) => (cur === key ? "" : cur)), 1800);
    } catch {
      // ignore clipboard errors
    }
  };

  const handleSubmitCallback = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!flow || !callbackInput.trim() || sendingInput) return;
    setSendingInput(true);
    setInputErr("");
    try {
      const next = await api.sendHarnessLoginInput(flow.flowId, callbackInput.trim());
      setFlow(next);
      setCallbackInput("");
    } catch (err) {
      setInputErr(err instanceof Error ? err.message : String(err));
    } finally {
      setSendingInput(false);
    }
  };

  const handleRetry = async () => {
    if (!request.topicId || !request.agentId || !onRetryAgent || retrying) return;
    setRetrying(true);
    try {
      await onRetryAgent(request.topicId, request.agentId);
      onClose();
    } finally {
      setRetrying(false);
    }
  };

  const methods = useMemo(
    () => flow?.methods ?? harness?.loginMethods ?? [],
    [flow?.methods, harness?.loginMethods],
  );

  const isRunning = flow?.status === "starting" || flow?.status === "waiting";
  const isSucceeded = flow?.status === "succeeded";
  const isFailed = flow?.status === "failed" || Boolean(startErr);

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={`登录 ${label}`}
      onClick={() => void handleClose()}
    >
      <div className="login-modal-card" onClick={(e) => e.stopPropagation()}>
        <div className="login-modal-head">
          <div className="login-modal-title-wrap">
            <span className="login-modal-glyph">
              <HarnessGlyph adapter={request.adapter} size={18} />
            </span>
            <div>
              <div className="login-modal-title">登录 {label}</div>
              <div className="login-modal-sub">
                {request.reason || `完成本机 ${label} CLI 授权后即可继续使用`}
              </div>
            </div>
          </div>
          <button
            type="button"
            className="icon-btn"
            title="关闭"
            onClick={() => void handleClose()}
          >
            <X size={16} />
          </button>
        </div>

        {/* Method switcher when CLI supports both browser OAuth and device code */}
        {methods.length > 1 && !isSucceeded && (
          <div className="login-method-tabs" role="tablist" aria-label="登录方式">
            {methods.map((m) => (
              <button
                key={m.id}
                type="button"
                role="tab"
                aria-selected={selectedMethod === m.id}
                className={`login-method-tab${selectedMethod === m.id ? " is-active" : ""}`}
                onClick={() => {
                  if (selectedMethod !== m.id) {
                    setSelectedMethod(m.id);
                    void launchFlow(request.adapter, m.id);
                  }
                }}
              >
                {m.label}
              </button>
            ))}
          </div>
        )}

        <div className="login-modal-body">
          {loadingHarness ? (
            <div className="login-status-row">
              <Loader2 size={15} className="is-spinning" />
              <span>正在检查本机 {label} CLI...</span>
            </div>
          ) : harness && !harness.installed ? (
            <div className="login-manual-box">
              <Terminal size={15} />
              <span>未在本机检测到 `{harness.binary}`，请先安装后再登录。</span>
            </div>
          ) : harness && !harness.canLogin ? (
            <div className="login-manual-box">
              <Terminal size={15} />
              <span>{harness.loginManualHint || `请在终端完成 ${label} 登录。`}</span>
            </div>
          ) : isSucceeded ? (
            <div className="login-success-box">
              <CheckCircle2 size={20} className="login-success-icon" />
              <div className="login-success-text">
                <div className="login-success-title">{label} 登录成功</div>
                <div className="login-success-sub">
                  {flow?.account
                    ? `当前账号：${flow.account}`
                    : "登录态与可用模型列表已同步刷新。"}
                </div>
              </div>
            </div>
          ) : isFailed ? (
            <div className="login-error-box">
              <div className="login-error-title">登录未完成</div>
              <div className="login-error-detail">
                {startErr || flow?.error || "登录进程异常退出"}
              </div>
            </div>
          ) : (
            <>
              <div className="login-status-row">
                <Loader2 size={15} className="is-spinning" />
                <span>
                  {flow?.authUrl
                    ? flow.method === "device"
                      ? "请在浏览器打开下方链接并核对设备码，完成后会自动生效"
                      : "请在浏览器完成授权，成功后此处会自动更新"
                    : `正在向 ${label} 请求登录链接...`}
                </span>
              </div>

              {flow?.userCode && (
                <div className="login-code-card">
                  <div className="login-code-label">设备验证码</div>
                  <div className="login-code-row">
                    <code className="login-code-value">{flow.userCode}</code>
                    <button
                      type="button"
                      className="login-inline-btn"
                      onClick={() => void handleCopy("code", flow.userCode!)}
                    >
                      {copiedKey === "code" ? <Check size={13} /> : <Copy size={13} />}
                      <span>{copiedKey === "code" ? "已复制" : "复制"}</span>
                    </button>
                  </div>
                </div>
              )}

              {flow?.authUrl && (
                <div className="login-url-card">
                  <div className="login-url-actions">
                    <a
                      href={flow.authUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="btn-primary login-open-btn"
                    >
                      <ExternalLink size={14} />
                      <span>在浏览器打开登录页</span>
                    </a>
                    <button
                      type="button"
                      className="btn-ghost login-copy-btn"
                      onClick={() => void handleCopy("url", flow.authUrl!)}
                    >
                      {copiedKey === "url" ? <Check size={13} /> : <Copy size={13} />}
                      <span>{copiedKey === "url" ? "已复制链接" : "复制链接"}</span>
                    </button>
                  </div>
                  <div className="login-url-preview" title={flow.authUrl}>
                    {flow.authUrl}
                  </div>
                </div>
              )}

              {flow?.acceptsInput && isRunning && (
                <form className="login-callback-form" onSubmit={(e) => void handleSubmitCallback(e)}>
                  <label className="login-callback-label">
                    远程浏览器无法回调本机？将跳转后的完整回调地址粘贴到这里：
                  </label>
                  <div className="login-callback-row">
                    <input
                      type="text"
                      className="login-callback-input"
                      placeholder="http://127.0.0.1:.../callback?code=..."
                      value={callbackInput}
                      onChange={(e) => setCallbackInput(e.target.value)}
                    />
                    <button
                      type="submit"
                      className="btn-ghost"
                      disabled={!callbackInput.trim() || sendingInput}
                    >
                      {sendingInput ? "提交中..." : "提交"}
                    </button>
                  </div>
                  {inputErr && <div className="login-input-err">{inputErr}</div>}
                </form>
              )}
            </>
          )}

          {flow?.output && (
            <div className="login-log-wrap">
              <button
                type="button"
                className="login-log-toggle"
                onClick={() => setShowOutput((v) => !v)}
              >
                {showOutput ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                <span>查看 CLI 输出</span>
              </button>
              {showOutput && <pre className="login-log-pre">{flow.output}</pre>}
            </div>
          )}
        </div>

        <div className="login-modal-foot">
          {isSucceeded ? (
            <>
              <button type="button" className="btn-ghost" onClick={onClose}>
                关闭
              </button>
              {request.topicId && request.agentId && onRetryAgent && (
                <button
                  type="button"
                  className="btn-primary"
                  disabled={retrying}
                  onClick={() => void handleRetry()}
                >
                  <RotateCcw size={13} />
                  <span>
                    {retrying
                      ? "正在重试..."
                      : `重新让 ${request.agentName || label} 回复`}
                  </span>
                </button>
              )}
            </>
          ) : isFailed && harness?.canLogin ? (
            <>
              <button
                type="button"
                className="btn-ghost"
                onClick={() => void handleClose()}
              >
                取消
              </button>
              <button
                type="button"
                className="btn-primary"
                onClick={() => void launchFlow(request.adapter, selectedMethod)}
              >
                <RefreshCw size={13} />
                <span>重新尝试</span>
              </button>
            </>
          ) : (
            <button
              type="button"
              className="btn-ghost"
              onClick={() => void handleClose()}
            >
              {isRunning ? "取消登录" : "关闭"}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
