import { WorkingIndicator, RefreshSpinner } from "../ui/WorkingIndicator";
import {
  Bug,
  ExternalLink,
  Github,
  Lightbulb,
  Send,
  Sparkles,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, isAgentReady, type Agent } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { openExternalLink } from "../lib/openRouter";
import { useUIStyle } from "../lib/uiStyle";
import {
  appendAdoptedAnalysis,
  buildAnalysisInstruction,
  buildAnalysisTopicTitle,
  buildFeedbackIssue,
  feedbackOSLabel,
  feedbackVersionLabel,
  FEEDBACK_TYPE_OPTIONS,
  findLatestCompleteAgentReply,
  loadFeedbackDraft,
  resolveFeedbackChannel,
  saveFeedbackDraft,
  validateFeedbackInput,
  type FeedbackDraft,
  type FeedbackRecord,
  type FeedbackStatus,
  type ResolvedFeedbackChannel,
} from "../lib/feedback.ts";
import { writeTextToClipboard } from "../lib/messageCopy";
import {
  FeedbackAnalysisCard,
  FeedbackLinkedTopicBanner,
  FeedbackRecordsCard,
  FeedbackResultBanners,
  type FallbackResult,
} from "./FeedbackSections";
import "./FeedbackView.css";

interface FeedbackViewProps {
  agents: Agent[];
  onOpenTopic: (topicId: string) => void;
  onOpenMemberSettings: () => void;
  onCreateAnalysisTopic: (input: {
    agentId: string;
    title: string;
    prompt: string;
  }) => Promise<{ id: string; title: string }>;
}

function errText(e: unknown, fallback: string): string {
  return e instanceof Error && e.message ? e.message : fallback;
}

const FEEDBACK_STATUS_TIMEOUT_MS = 6_000;

function useFeedbackStatus() {
  const { L } = useI18n();
  const [status, setStatus] = useState<FeedbackStatus | null>(null);
  const [statusLoading, setStatusLoading] = useState(true);
  const [statusError, setStatusError] = useState("");
  const [records, setRecords] = useState<FeedbackRecord[]>([]);
  const statusReqSeqRef = useRef(0);

  const refreshStatus = useCallback(async () => {
    const seq = ++statusReqSeqRef.current;
    setStatusLoading(true);
    setStatusError("");
    try {
      const next = await api.getFeedbackStatus({ timeoutMs: FEEDBACK_STATUS_TIMEOUT_MS });
      if (seq !== statusReqSeqRef.current) return;
      setStatus(next);
      if (Array.isArray(next.records)) setRecords(next.records);
    } catch (e) {
      if (seq !== statusReqSeqRef.current) return;
      setStatus(null);
      setStatusError(errText(e, L("检测反馈通道状态失败", "Failed to check feedback channel status")));
    } finally {
      if (seq === statusReqSeqRef.current) setStatusLoading(false);
    }
  }, [L]);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  return { status, statusLoading, statusError, records, setRecords, refreshStatus };
}

interface FeedbackFormFieldsProps {
  draft: FeedbackDraft;
  inputLocked: boolean;
  hasVersion: boolean;
  hasOS: boolean;
  version: string;
  osName: string;
  statusLoading: boolean;
  patchDraft: (patch: Partial<FeedbackDraft>) => void;
}

function FeedbackFormFields({
  draft,
  inputLocked,
  hasVersion,
  hasOS,
  version,
  osName,
  statusLoading,
  patchDraft,
}: FeedbackFormFieldsProps) {
  const { L } = useI18n();
  return (
    <>
      <div className="feedback-field" role="group" aria-label={L("问题类型", "Category")}>
        <span className="feedback-label">{L("问题类型", "Category")}</span>
        <div className="feedback-type-group">
          {FEEDBACK_TYPE_OPTIONS.map((opt) => {
            const Icon = opt.value === "bug" ? Bug : opt.value === "feature" ? Lightbulb : Sparkles;
            return (
              <button
                key={opt.value}
                type="button"
                className={`feedback-type-btn${draft.type === opt.value ? " is-active" : ""}`}
                aria-pressed={draft.type === opt.value}
                disabled={inputLocked}
                onClick={() => patchDraft({ type: opt.value })}
              >
                <Icon size={14} strokeWidth={1.8} aria-hidden="true" />
                <span>{opt.label}</span>
              </button>
            );
          })}
        </div>
      </div>

      <div className="field">
        <label htmlFor="feedback-title">{L("标题", "Title")}</label>
        <input
          id="feedback-title"
          value={draft.title}
          maxLength={256}
          disabled={inputLocked}
          placeholder={L("一句话概括问题或建议", "Short summary of the issue or idea")}
          onChange={(e) => patchDraft({ title: e.target.value })}
        />
      </div>
      <div className="field">
        <label htmlFor="feedback-description">{L("问题描述", "Description")}</label>
        <textarea
          id="feedback-description"
          rows={3}
          value={draft.description}
          disabled={inputLocked}
          placeholder={L("描述发生了什么、如何复现、期望结果或改进建议…", "Describe what happened, steps to reproduce, expected behavior, or suggestions…")}
          onChange={(e) => patchDraft({ description: e.target.value })}
        />
      </div>

      <div className="feedback-env-opts" aria-label={L("环境信息", "Environment")}>
        <label className="feedback-check">
          <input
            type="checkbox"
            checked={hasVersion && draft.includeVersion}
            disabled={!hasVersion || inputLocked}
            onChange={(e) => patchDraft({ includeVersion: e.target.checked })}
          />
          <span>
            {L("猫咖版本", "Clowder version")}{" "}
            <strong>
              {hasVersion
                ? feedbackVersionLabel(version)
                : statusLoading
                  ? L("检测中…", "Detecting…")
                  : L("暂不可用", "Unavailable")}
            </strong>
          </span>
        </label>
        <label className="feedback-check">
          <input
            type="checkbox"
            checked={hasOS && draft.includeOS}
            disabled={!hasOS || inputLocked}
            onChange={(e) => patchDraft({ includeOS: e.target.checked })}
          />
          <span>
            {L("操作系统", "OS")}{" "}
            <strong>
              {hasOS
                ? feedbackOSLabel(osName)
                : statusLoading
                  ? L("检测中…", "Detecting…")
                  : L("暂不可用", "Unavailable")}
            </strong>
          </span>
        </label>
      </div>
    </>
  );
}

interface UseFeedbackSubmitArgs {
  draft: FeedbackDraft;
  setDraft: React.Dispatch<React.SetStateAction<FeedbackDraft>>;
  feedbackInput: Parameters<typeof buildFeedbackIssue>[0];
  busyRef: React.MutableRefObject<boolean>;
  setBusy: (b: "" | "submit" | "fallback" | "analysis" | "adopt") => void;
  setError: (e: string) => void;
  setSubmitFailed: (v: boolean) => void;
  setSubmitSuccess: (v: { record: FeedbackRecord; historySaved: boolean } | null) => void;
  setFallbackResult: React.Dispatch<React.SetStateAction<FallbackResult | null>>;
  setRecords: React.Dispatch<React.SetStateAction<FeedbackRecord[]>>;
  ensureDraftValid: () => boolean;
}

function useFeedbackSubmitActions({
  draft,
  setDraft,
  feedbackInput,
  busyRef,
  setBusy,
  setError,
  setSubmitFailed,
  setSubmitSuccess,
  setFallbackResult,
  setRecords,
  ensureDraftValid,
}: UseFeedbackSubmitArgs) {
  const { L } = useI18n();

  const submitDirect = useCallback(async () => {
    if (busyRef.current || !ensureDraftValid()) return;
    busyRef.current = true;
    setBusy("submit");
    setError("");
    setSubmitFailed(false);
    setSubmitSuccess(null);
    try {
      const res = await api.submitFeedback({
        type: draft.type,
        title: draft.title,
        description: draft.description,
        includeVersion: draft.includeVersion,
        includeOS: draft.includeOS,
        analysisTopicId: draft.analysisTopicId || undefined,
        analysisTopicTitle: draft.analysisTopicTitle || undefined,
      });
      if (res.historySaved) setRecords((prev) => [res.record, ...prev].slice(0, 50));
      setSubmitSuccess({ record: res.record, historySaved: res.historySaved });
      const nextDraft: FeedbackDraft = {
        ...draft,
        title: "",
        description: "",
        analysisTopicId: "",
        analysisTopicTitle: "",
        adoptedMessageId: "",
      };
      setDraft(nextDraft);
      saveFeedbackDraft(nextDraft);
    } catch (e) {
      setError(errText(e, L("提交失败，请重试", "Submission failed. Please try again.")));
      setSubmitFailed(true);
    } finally {
      busyRef.current = false;
      setBusy("");
    }
  }, [L, busyRef, draft, ensureDraftValid, setBusy, setDraft, setError, setRecords, setSubmitFailed, setSubmitSuccess]);

  const submitBrowser = useCallback(async () => {
    if (busyRef.current || !ensureDraftValid()) return;
    busyRef.current = true;
    setBusy("fallback");
    setError("");
    setSubmitFailed(false);
    try {
      const { markdown, url, bodyIncluded } = buildFeedbackIssue(feedbackInput);
      const copyPromise = writeTextToClipboard(markdown);
      const openPromise = openExternalLink(url, { silent: true }).catch(() => false);
      const [copyOk, openOk] = await Promise.all([copyPromise, openPromise]);
      setFallbackResult({ openOk, copyOk, bodyIncluded, url, markdown });
    } catch (e) {
      setError(errText(e, L("无法打开浏览器或复制 Markdown，请重试", "Could not open browser or copy Markdown. Please try again.")));
    } finally {
      busyRef.current = false;
      setBusy("");
    }
  }, [L, busyRef, ensureDraftValid, feedbackInput, setBusy, setError, setFallbackResult, setSubmitFailed]);

  return { submitDirect, submitBrowser };
}

interface UseFeedbackAnalysisArgs {
  agents: Agent[];
  selectedAgent: Agent | null;
  draft: FeedbackDraft;
  setDraft: React.Dispatch<React.SetStateAction<FeedbackDraft>>;
  feedbackInput: Parameters<typeof buildFeedbackIssue>[0];
  channel: ResolvedFeedbackChannel;
  busyRef: React.MutableRefObject<boolean>;
  setBusy: (b: "" | "submit" | "fallback" | "analysis" | "adopt") => void;
  setError: (e: string) => void;
  setAnalysisError: (e: string) => void;
  setNotice: (e: string) => void;
  setSubmitFailed: (v: boolean) => void;
  setSubmitSuccess: (v: { record: FeedbackRecord; historySaved: boolean } | null) => void;
  setFallbackResult: React.Dispatch<React.SetStateAction<FallbackResult | null>>;
  ensureDraftValid: () => boolean;
  onOpenTopic: (topicId: string) => void;
  onCreateAnalysisTopic: FeedbackViewProps["onCreateAnalysisTopic"];
}

function useFeedbackAnalysisActions(args: UseFeedbackAnalysisArgs) {
  const {
    agents, selectedAgent, draft, setDraft, feedbackInput, channel, busyRef, setBusy,
    setError, setAnalysisError, setNotice, setSubmitFailed, setSubmitSuccess,
    setFallbackResult, ensureDraftValid, onOpenTopic, onCreateAnalysisTopic,
  } = args;
  const { L } = useI18n();
  const { presets } = useUIStyle();

  const startAnalysis = useCallback(async () => {
    if (busyRef.current || !selectedAgent || !ensureDraftValid()) return;
    busyRef.current = true;
    setBusy("analysis");
    setError(""); setAnalysisError(""); setNotice(""); setSubmitFailed(false);
    let created: { id: string; title: string };
    try {
      let logSummary = "";
      try { logSummary = (await api.getFeedbackLogSummary()).logSummary || ""; } catch { /* optional */ }
      created = await onCreateAnalysisTopic({
        agentId: selectedAgent.id,
        title: buildAnalysisTopicTitle(feedbackInput.title, agents, presets),
        prompt: buildAnalysisInstruction({
          ...feedbackInput,
          logSummary,
          provider: channel.provider,
          cliName: channel.cliName,
          agents,
          presets,
        }),
      });
      saveFeedbackDraft({
        ...draft, analysisTopicId: created.id, analysisTopicTitle: created.title, adoptedMessageId: "",
      });
    } catch (e) {
      setAnalysisError(errText(e, L("创建分析话题失败，请重试", "Failed to create analysis topic. Please try again.")));
      return;
    } finally {
      busyRef.current = false;
      setBusy("");
    }
    onOpenTopic(created.id);
  }, [L, agents, busyRef, channel.cliName, channel.provider, draft, ensureDraftValid, feedbackInput, onCreateAnalysisTopic, onOpenTopic, presets, selectedAgent, setAnalysisError, setBusy, setError, setNotice, setSubmitFailed]);

  const adoptAnalysis = useCallback(async () => {
    const topicId = draft.analysisTopicId;
    if (!topicId || busyRef.current) return;
    busyRef.current = true;
    setBusy("adopt");
    setError(""); setNotice(""); setSubmitFailed(false);
    try {
      const res = await api.listMessages(topicId, { limit: 100 });
      const reply = findLatestCompleteAgentReply(res.messages ?? []);
      if (!reply) {
        setError(L("关联话题里还没有已完成的猫回复。", "No completed agent reply in the linked topic yet."));
        return;
      }
      if (draft.adoptedMessageId === reply.id) {
        setNotice(L("已采用这条最新回复，未重复加入。", "This reply was already applied."));
        return;
      }
      const nextDescription = appendAdoptedAnalysis(draft.description, reply.content);
      if (nextDescription === draft.description) {
        setDraft((prev) => ({ ...prev, adoptedMessageId: reply.id }));
        setNotice(L("分析结果已在描述中，未重复加入。", "Analysis is already included in the description."));
        return;
      }
      setDraft((prev) => ({ ...prev, description: nextDescription, adoptedMessageId: reply.id }));
      setSubmitSuccess(null); setFallbackResult(null);
      setNotice(
        L(
          "已把最新猫回复脱敏追加到描述，请修改确认后再提交。",
          "Sanitized reply appended to description. Review and edit before submitting.",
        ),
      );
    } catch (e) {
      setError(errText(e, L("读取分析结果失败，请重试", "Failed to load analysis. Please try again.")));
    } finally {
      busyRef.current = false;
      setBusy("");
    }
  }, [L, busyRef, draft.adoptedMessageId, draft.analysisTopicId, draft.description, setBusy, setDraft, setError, setFallbackResult, setNotice, setSubmitFailed, setSubmitSuccess]);

  return { startAnalysis, adoptAnalysis };
}

interface FeedbackSubmitControlsProps {
  busy: string;
  statusLoading: boolean;
  cliReady: boolean;
  channel: ResolvedFeedbackChannel;
  statusHint: string;
  statusAction: { label: string; run: () => void } | null;
  onSubmit: () => void;
  onRefresh: () => void;
}

function FeedbackSubmitControls({
  busy,
  statusLoading,
  cliReady,
  channel,
  statusHint,
  statusAction,
  onSubmit,
  onRefresh,
}: FeedbackSubmitControlsProps) {
  const { L } = useI18n();
  return (
    <>
      <div className="feedback-submit-row">
        <button
          type="button"
          className="btn primary feedback-primary-btn"
          disabled={Boolean(busy) || statusLoading}
          aria-busy={busy === "submit" || busy === "fallback" || statusLoading}
          onClick={onSubmit}
        >
          {busy === "submit" || busy === "fallback" || statusLoading ? (
            <WorkingIndicator tone="inherit" size={14} />
          ) : cliReady ? (
            channel.isGitHub ? (
              <Github size={14} aria-hidden="true" />
            ) : (
              <Send size={14} aria-hidden="true" />
            )
          ) : (
            <ExternalLink size={14} aria-hidden="true" />
          )}
          <span>
            {busy === "submit"
              ? L(`正在提交到 ${channel.provider}…`, `Submitting to ${channel.provider}…`)
              : busy === "fallback"
                ? L("正在打开并复制…", "Opening and copying…")
                : statusLoading
                  ? L("检测中…", "Checking…")
                  : cliReady
                    ? L(`一键提交到 ${channel.provider}`, `Submit to ${channel.provider}`)
                    : L("打开浏览器并复制正文", "Open in browser & copy body")}
          </span>
        </button>
        <button
          type="button"
          className="feedback-link-btn feedback-refresh-btn"
          disabled={statusLoading || Boolean(busy)}
          onClick={onRefresh}
        >
          <RefreshSpinner active={statusLoading} size={11} />
          <span>{L("重新检测", "Re-check")}</span>
        </button>
      </div>

      {(statusHint || statusAction) && (
        <div className="feedback-hint">
          {statusHint && <span>{statusHint}</span>}
          {statusAction && (
            <div className="feedback-hint-actions">
              <button type="button" className="feedback-link-btn" onClick={statusAction.run}>
                {statusAction.label}
              </button>
            </div>
          )}
        </div>
      )}
    </>
  );
}

function resolveFeedbackStatusMeta(
  channel: ResolvedFeedbackChannel,
  statusLoading: boolean,
  statusError: string,
  cliReady: boolean,
  copiedCmd: string,
  copyCommand: (cmd: string) => Promise<void>,
  L: ReturnType<typeof useI18n>["L"],
) {
  const cliLabel = channel.cliName || `${channel.provider} CLI`;
  const statusHint = statusLoading
    ? ""
    : statusError
      ? L(
          `${cliLabel} 状态检测失败，将在浏览器中预填 ${channel.provider} Issue`,
          `Could not check ${cliLabel} — will open a prefilled ${channel.provider} issue in your browser`,
        )
      : cliReady
        ? channel.repo
          ? L(`目标仓库：${channel.provider} · ${channel.repo}`, `Target repo: ${channel.provider} · ${channel.repo}`)
          : ""
        : !channel.cliInstalled
          ? L(
              `未安装 ${cliLabel}，将在浏览器中预填 ${channel.provider} Issue`,
              `${cliLabel} not installed — will open a prefilled ${channel.provider} issue in your browser`,
            )
          : L(
              `${cliLabel} 未登录，将在浏览器中预填 ${channel.provider} Issue`,
              `${cliLabel} not signed in — will open a prefilled ${channel.provider} issue in your browser`,
            );

  let statusAction: { label: string; run: () => void } | null = null;
  if (!statusLoading && !statusError) {
    if (!channel.cliInstalled) {
      if (channel.cliInstallUrl) {
        statusAction = {
          label: L(`安装 ${cliLabel}`, `Install ${cliLabel}`),
          run: () => void openExternalLink(channel.cliInstallUrl).catch(() => false),
        };
      } else if (channel.cliInstallHint) {
        const hintCmd = channel.cliInstallHint;
        statusAction = {
          label:
            copiedCmd === hintCmd
              ? L("已复制安装命令", "Copied install command")
              : L(`复制安装命令`, `Copy install command`),
          run: () => void copyCommand(hintCmd),
        };
      }
    } else if (!channel.cliLoggedIn && channel.cliLoginCmd) {
      const loginCmd = channel.cliLoginCmd;
      statusAction = {
        label:
          copiedCmd === loginCmd
            ? L(`已复制 ${loginCmd}`, `Copied \`${loginCmd}\``)
            : L(`复制 ${loginCmd}`, `Copy \`${loginCmd}\``),
        run: () => void copyCommand(loginCmd),
      };
    }
  }

  return { statusHint, statusAction };
}

function useFeedbackController({
  agents, onOpenTopic, onCreateAnalysisTopic,
}: Pick<FeedbackViewProps, "agents" | "onOpenTopic" | "onCreateAnalysisTopic">) {
  const { L } = useI18n();
  const [draft, setDraft] = useState<FeedbackDraft>(() => loadFeedbackDraft());
  const { status, statusLoading, statusError, records, setRecords, refreshStatus } = useFeedbackStatus();
  const [selectedAgentId, setSelectedAgentId] = useState("");
  const [busy, setBusy] = useState<"" | "submit" | "fallback" | "analysis" | "adopt">("");
  const [error, setError] = useState("");
  const [analysisError, setAnalysisError] = useState("");
  const [notice, setNotice] = useState("");
  const [submitSuccess, setSubmitSuccess] = useState<{ record: FeedbackRecord; historySaved: boolean } | null>(null);
  const [fallbackResult, setFallbackResult] = useState<FallbackResult | null>(null);
  const [submitFailed, setSubmitFailed] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState("");
  const busyRef = useRef(false);

  useEffect(() => { saveFeedbackDraft(draft); }, [draft]);

  const channel = useMemo(() => resolveFeedbackChannel(status), [status]);
  const cliReady = Boolean(channel.cliInstalled && channel.cliLoggedIn && !statusError);
  const version = status?.version?.trim() || "";
  const osName = status?.os?.trim() || "";
  const feedbackInput = useMemo(
    () => ({
      type: draft.type, title: draft.title, description: draft.description,
      includeVersion: Boolean(version) && draft.includeVersion,
      includeOS: Boolean(osName) && draft.includeOS, version, os: osName,
      newIssueUrl: channel.newIssueUrl,
    }),
    [channel.newIssueUrl, draft, osName, version],
  );
  const readyAgents = useMemo(() => agents.filter((a) => isAgentReady(a)), [agents]);
  const selectedAgent = useMemo(
    () => readyAgents.find((a) => a.id === selectedAgentId) ?? readyAgents[0] ?? null,
    [readyAgents, selectedAgentId],
  );

  const patchDraft = useCallback((patch: Partial<FeedbackDraft>) => {
    setDraft((prev) => ({ ...prev, ...patch }));
    setError(""); setAnalysisError(""); setNotice("");
    setSubmitSuccess(null); setFallbackResult(null); setSubmitFailed(false);
  }, []);

  const ensureDraftValid = useCallback((): boolean => {
    const invalid = validateFeedbackInput(draft);
    if (!invalid) return true;
    setError(invalid);
    return false;
  }, [draft]);

  const { submitDirect, submitBrowser } = useFeedbackSubmitActions({
    draft, setDraft, feedbackInput, busyRef, setBusy, setError,
    setSubmitFailed, setSubmitSuccess, setFallbackResult, setRecords, ensureDraftValid,
  });
  const { startAnalysis, adoptAnalysis } = useFeedbackAnalysisActions({
    agents, selectedAgent, draft, setDraft, feedbackInput, channel, busyRef, setBusy,
    setError, setAnalysisError, setNotice, setSubmitFailed, setSubmitSuccess,
    setFallbackResult, ensureDraftValid, onOpenTopic, onCreateAnalysisTopic,
  });

  const copyCommand = useCallback(async (cmd: string) => {
    setSubmitFailed(false);
    if (!(await writeTextToClipboard(cmd))) {
      setCopiedCmd("");
      setError(L(`未能复制命令，请手动运行 ${cmd}`, `Could not copy command. Please run \`${cmd}\` manually.`));
      return;
    }
    setError("");
    setCopiedCmd(cmd);
  }, [L]);

  const { statusHint, statusAction } = resolveFeedbackStatusMeta(
    channel, statusLoading, statusError, cliReady, copiedCmd, copyCommand, L,
  );

  return {
    draft, statusLoading, records, refreshStatus, setSelectedAgentId, busy, error,
    analysisError, notice, submitSuccess, fallbackResult, setFallbackResult, submitFailed,
    channel, cliReady, version, osName, readyAgents, selectedAgent, patchDraft,
    submitDirect, submitBrowser, startAnalysis, adoptAnalysis, statusHint, statusAction,
  };
}

export function FeedbackView({
  agents,
  onOpenTopic,
  onOpenMemberSettings,
  onCreateAnalysisTopic,
}: FeedbackViewProps) {
  const c = useFeedbackController({ agents, onOpenTopic, onCreateAnalysisTopic });

  return (
    <div className="settings-body feedback-body">
      <div className="inset-group feedback-card">
        <FeedbackFormFields
          draft={c.draft} inputLocked={Boolean(c.busy)} hasVersion={Boolean(c.version)} hasOS={Boolean(c.osName)}
          version={c.version} osName={c.osName} statusLoading={c.statusLoading} patchDraft={c.patchDraft}
        />
        <FeedbackLinkedTopicBanner
          draft={c.draft} busy={c.busy} notice={c.notice} onOpenTopic={onOpenTopic}
          onAdoptAnalysis={() => void c.adoptAnalysis()}
          onUnlink={() => c.patchDraft({ analysisTopicId: "", analysisTopicTitle: "", adoptedMessageId: "" })}
        />
        <FeedbackSubmitControls
          busy={c.busy} statusLoading={c.statusLoading} cliReady={c.cliReady} channel={c.channel} statusHint={c.statusHint}
          statusAction={c.statusAction} onSubmit={() => void (c.cliReady ? c.submitDirect() : c.submitBrowser())}
          onRefresh={() => void c.refreshStatus()}
        />
        <FeedbackResultBanners
          error={c.error} submitFailed={c.submitFailed} ghReady={c.cliReady} provider={c.channel.provider}
          submitSuccess={c.submitSuccess} fallbackResult={c.fallbackResult}
          onSubmitBrowser={() => void c.submitBrowser()}
          onRetryFallbackOpen={async () => {
            if (!c.fallbackResult) return;
            const openOk = await openExternalLink(c.fallbackResult.url, { silent: true }).catch(() => false);
            c.setFallbackResult((prev) => (prev ? { ...prev, openOk } : prev));
          }}
          onRetryFallbackCopy={async () => {
            if (!c.fallbackResult) return;
            const copyOk = await writeTextToClipboard(c.fallbackResult.markdown);
            c.setFallbackResult((prev) => (prev ? { ...prev, copyOk } : prev));
          }}
        />
      </div>

      <FeedbackAnalysisCard
        readyAgents={c.readyAgents} selectedAgent={c.selectedAgent} busy={c.busy}
        statusLoading={c.statusLoading} analysisError={c.analysisError}
        onSelectAgent={c.setSelectedAgentId} onStartAnalysis={() => void c.startAnalysis()}
        onOpenMemberSettings={onOpenMemberSettings}
      />
      <FeedbackRecordsCard records={c.records} isGitHub={c.channel.isGitHub} onOpenTopic={onOpenTopic} />
    </div>
  );
}
