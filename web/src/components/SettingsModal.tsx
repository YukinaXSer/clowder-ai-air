import {
  Camera,
  Check,
  ChevronDown,
  ChevronRight,
  ImagePlus,
  LogIn,
  Monitor,
  Moon,
  Plus,
  RefreshCw,
  Settings,
  SlidersHorizontal,
  Sun,
  Trash2,
  Users,
  Webhook,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  type Agent,
  type DecisionAPIConfig,
  type DetectedHarness,
  type Project,
} from "../lib/api";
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

export type ThemePref = "light" | "dark" | "system";
export type SettingsTab = "general" | "members" | "decision" | "events";

interface SettingsModalProps {
  agents: Agent[];
  projects?: Project[];
  themePref: ThemePref;
  initialTab?: SettingsTab;
  harnessesRefreshTick?: number;
  onChangeTheme: (pref: ThemePref) => void;
  onAgentsChanged: () => Promise<void>;
  onRequestHarnessLogin?: (req: HarnessLoginRequest) => void;
  onClose: () => void;
}

const TAB_TITLES: Record<SettingsTab, string> = {
  general: "通用",
  members: "团队成员",
  decision: "Decision API 语义路由",
  events: "外部事件收件口",
};

function deriveMentionHandle(displayName: string): string {
  return displayName.trim().replace(/\s+/g, "-");
}

export function SettingsModal({
  agents,
  projects = [],
  themePref,
  initialTab = "general",
  harnessesRefreshTick = 0,
  onChangeTheme,
  onAgentsChanged,
  onRequestHarnessLogin,
  onClose,
}: SettingsModalProps) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);

  // Local CLI Harness detection
  const [harnesses, setHarnesses] = useState<DetectedHarness[]>([]);
  const [scanning, setScanning] = useState(false);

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

  // Decision tab state
  const [cfg, setCfg] = useState<DecisionAPIConfig | null>(null);
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [decisionNotice, setDecisionNotice] = useState("");
  const [decisionErr, setDecisionErr] = useState("");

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
    if (tab !== "decision" || cfg) return;
    api
      .getDecisionConfig()
      .then(setCfg)
      .catch((e) => setDecisionErr(e instanceof Error ? e.message : String(e)));
  }, [tab, cfg]);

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

  const saveDecision = async () => {
    if (!cfg) return;
    setDecisionErr("");
    setDecisionNotice("");
    try {
      const updated = await api.saveDecisionConfig({
        ...cfg,
        apiKey: apiKeyDraft.trim() || undefined,
      });
      setCfg(updated);
      setApiKeyDraft("");
      setDecisionNotice("已保存并立即生效");
    } catch (e) {
      setDecisionErr(e instanceof Error ? e.message : String(e));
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
            className={`settings-nav-item${tab === "decision" ? " is-active" : ""}`}
            onClick={() => setTab("decision")}
          >
            <SlidersHorizontal size={15} />
            <span>决策路由</span>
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
                    <div className="member-split-empty">点右上角「新建成员」添加</div>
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
                                    title={currentHarness.authAccount || "已登录"}
                                  >
                                    <span className="harness-auth-dot" />
                                    <span>
                                      已登录
                                      {currentHarness.authAccount
                                        ? ` · ${currentHarness.authAccount}`
                                        : ""}
                                    </span>
                                  </span>
                                ) : currentHarness.authStatus === "logged_out" ? (
                                  <span className="harness-auth-pill is-warn">
                                    <span className="harness-auth-dot" />
                                    <span>{currentHarness.authDetail || "未登录"}</span>
                                  </span>
                                ) : null}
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
                                    <LogIn size={12} />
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
                  点击右上角「新建成员」，从本机已装 CLI 添加第一位成员
                </div>
              )}
            </div>
          ) : (
            <div className="settings-body">
              {tab === "general" && (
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
              )}

              {tab === "events" && <IngressSettingsTab agents={agents} projects={projects} />}

              {tab === "decision" && (
                <>
                  {decisionErr && (
                    <div className="msg-error" style={{ marginLeft: 0 }}>
                      {decisionErr}
                    </div>
                  )}
                  {decisionNotice && (
                    <div style={{ fontSize: 12.5, color: "var(--green)" }}>{decisionNotice}</div>
                  )}
                  {cfg && (
                    <>
                      <div className="item-card">
                        <label
                          style={{ display: "flex", alignItems: "center", gap: 8, cursor: "pointer" }}
                        >
                          <input
                            type="checkbox"
                            checked={cfg.enabled}
                            onChange={(e) => setCfg({ ...cfg, enabled: e.target.checked })}
                          />
                          <strong style={{ color: "var(--ink-strong)" }}>
                            启用 Decision API 语义路由
                          </strong>
                        </label>
                        <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                          关闭时：未写 @ 将走本地确定性回退。开启后：由下方端点基于聊天记录输出强类型目标与置信度，低于阈值自动
                          Fail-Closed。
                        </div>
                      </div>

                      <div className="field">
                        <label>Endpoint Base URL（兼容 OpenAI Decisions / Chat Completions）</label>
                        <input
                          value={cfg.baseUrl}
                          onChange={(e) => setCfg({ ...cfg, baseUrl: e.target.value })}
                          placeholder="https://api.openai.com/v1"
                        />
                      </div>

                      <div className="settings-grid-2">
                        <div className="field">
                          <label>
                            API Key {cfg.hasApiKey ? "（已存储，留空保持不变）" : "（未配置）"}
                          </label>
                          <input
                            type="password"
                            value={apiKeyDraft}
                            onChange={(e) => setApiKeyDraft(e.target.value)}
                            placeholder={cfg.hasApiKey ? "••••••••" : "sk-..."}
                          />
                        </div>
                        <div className="field">
                          <label>决策模型</label>
                          <input
                            value={cfg.model}
                            onChange={(e) => setCfg({ ...cfg, model: e.target.value })}
                            placeholder="gpt-4o-mini / gemini-2.5-flash"
                          />
                        </div>
                      </div>

                      <div className="field">
                        <label>置信度门槛（0.1–1.0）</label>
                        <input
                          type="number"
                          step="0.05"
                          min="0.1"
                          max="1"
                          value={cfg.confidenceThreshold}
                          onChange={(e) =>
                            setCfg({
                              ...cfg,
                              confidenceThreshold: Number(e.target.value) || 0.75,
                            })
                          }
                        />
                      </div>

                      <div className="item-card">
                        <label
                          style={{ display: "flex", alignItems: "center", gap: 8, cursor: "pointer" }}
                        >
                          <input
                            type="checkbox"
                            checked={cfg.routeAfterAgent}
                            onChange={(e) => setCfg({ ...cfg, routeAfterAgent: e.target.checked })}
                          />
                          <span style={{ fontSize: 13 }}>
                            Agent 未调显式动作时，也由 Decision API 判断是否自动接力
                          </span>
                        </label>
                      </div>

                      <div style={{ display: "flex", justifyContent: "flex-end" }}>
                        <button
                          type="button"
                          className="btn primary"
                          onClick={() => void saveDecision()}
                        >
                          保存配置
                        </button>
                      </div>
                    </>
                  )}
                </>
              )}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
