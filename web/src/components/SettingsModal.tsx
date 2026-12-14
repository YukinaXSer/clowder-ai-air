import {
  Camera,
  Check,
  ChevronDown,
  ChevronRight,
  Folder,
  ImagePlus,
  Monitor,
  Moon,
  Palette,
  Plus,
  RefreshCw,
  SlidersHorizontal,
  Sun,
  Trash2,
  Users,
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
import {
  AgentAvatar,
  HarnessGlyph,
  getHarnessInfo,
  resizeImageToAvatarDataURL,
} from "./AgentAvatar";

export type ThemePref = "light" | "dark" | "system";
export type SettingsTab = "members" | "decision" | "projects" | "appearance";

interface SettingsModalProps {
  agents: Agent[];
  projects: Project[];
  themePref: ThemePref;
  initialTab?: SettingsTab;
  onChangeTheme: (pref: ThemePref) => void;
  onAgentsChanged: () => Promise<void>;
  onProjectsChanged: () => Promise<void>;
  onClose: () => void;
}

const TAB_TITLES: Record<SettingsTab, string> = {
  members: "团队成员",
  decision: "Decision API 语义路由",
  projects: "已挂载项目目录",
  appearance: "界面外观",
};

export function SettingsModal({
  agents,
  projects,
  themePref,
  initialTab = "members",
  onChangeTheme,
  onAgentsChanged,
  onProjectsChanged,
  onClose,
}: SettingsModalProps) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);

  // Local 6-CLI Harness detection
  const [harnesses, setHarnesses] = useState<DetectedHarness[]>([]);
  const [scanning, setScanning] = useState(false);

  // Plan C Master-Detail member state + popovers
  const [selectedId, setSelectedId] = useState<string>(() => agents[0]?.id ?? "");
  const [draft, setDraft] = useState<Agent | null>(null);
  const [aliasesText, setAliasesText] = useState("");
  const [restrictionsText, setRestrictionsText] = useState("");
  const [customModelMode, setCustomModelMode] = useState(false);
  const [openPop, setOpenPop] = useState<"none" | "add" | "avatar" | "harness" | "model">("none");
  const [savingMember, setSavingMember] = useState(false);
  const [memberNotice, setMemberNotice] = useState("");
  const [memberErr, setMemberErr] = useState("");
  const avatarFileInputRef = useRef<HTMLInputElement>(null);

  // Decision tab state
  const [cfg, setCfg] = useState<DecisionAPIConfig | null>(null);
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [decisionNotice, setDecisionNotice] = useState("");
  const [decisionErr, setDecisionErr] = useState("");

  // Projects tab state
  const [newProjPath, setNewProjPath] = useState("");
  const [newProjName, setNewProjName] = useState("");
  const [projErr, setProjErr] = useState("");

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
      setHarnesses(await api.listHarnesses(refresh));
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
    setDraft({ ...selectedAgent });
    setAliasesText(selectedAgent.aliases.join(", "));
    setRestrictionsText(selectedAgent.restrictions.join("\n"));
    const knownModels =
      harnesses.find((h) => h.id === selectedAgent.adapter)?.models ??
      getHarnessInfo(selectedAgent.adapter).models;
    setCustomModelMode(Boolean(selectedAgent.model && !knownModels.includes(selectedAgent.model)));
    setOpenPop("none");
    setMemberNotice("");
    setMemberErr("");
  }, [selectedAgent, harnesses]);

  const installedHarnesses = useMemo(() => harnesses.filter((h) => h.installed), [harnesses]);
  const missingHarnesses = useMemo(() => harnesses.filter((h) => !h.installed), [harnesses]);

  const currentHarnessModels = useMemo(() => {
    if (!draft) return [];
    return (
      harnesses.find((h) => h.id === draft.adapter)?.models ??
      getHarnessInfo(draft.adapter).models
    );
  }, [harnesses, draft]);

  const handleAddFromHarness = async (h: DetectedHarness) => {
    setMemberErr("");
    setOpenPop("none");
    const count = agents.filter((a) => a.adapter === h.id).length;
    const baseName = h.label.split(" ")[0];
    const displayName = count === 0 ? baseName : `${baseName} ${count + 1}`;
    const handle = count === 0 ? h.id : `${h.id}${count + 1}`;
    try {
      const created = await api.createAgent({
        name: handle,
        displayName,
        avatar: "",
        color: getHarnessInfo(h.id).color,
        adapter: h.id,
        model: "",
        role: "",
        persona: "",
        aliases: [handle],
        restrictions: [],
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
    const name = rawName || displayName.toLowerCase().replace(/\s+/g, "-");
    const parsedAliases = aliasesText
      .split(/[,，\s]+/)
      .map((s) => s.trim().replace(/^@/, ""))
      .filter(Boolean);
    const payload: Partial<Agent> = {
      ...draft,
      name,
      displayName: displayName || name,
      aliases: parsedAliases.length > 0 ? parsedAliases : [name],
      restrictions: restrictionsText
        .split("\n")
        .map((s) => s.trim())
        .filter(Boolean),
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

  const addProject = async () => {
    const p = newProjPath.trim();
    if (!p) return;
    setProjErr("");
    try {
      await api.createProject({ path: p, name: newProjName.trim() || undefined });
      setNewProjPath("");
      setNewProjName("");
      await onProjectsChanged();
    } catch (e) {
      setProjErr(e instanceof Error ? e.message : String(e));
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
        draft.persona !== selectedAgent.persona ||
        draft.available !== selectedAgent.available ||
        aliasesText !== selectedAgent.aliases.join(", ") ||
        restrictionsText !== selectedAgent.restrictions.join("\n")),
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
            className={`settings-nav-item${tab === "projects" ? " is-active" : ""}`}
            onClick={() => setTab("projects")}
          >
            <Folder size={15} />
            <span>项目目录</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "appearance" ? " is-active" : ""}`}
            onClick={() => setTab("appearance")}
          >
            <Palette size={15} />
            <span>外观</span>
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
                    agents.map((a) => (
                      <button
                        key={a.id}
                        type="button"
                        className={`member-list-item${selectedId === a.id ? " is-active" : ""}${!a.available ? " is-dim" : ""}`}
                        onClick={() => setSelectedId(a.id)}
                      >
                        <AgentAvatar agent={a} size={30} showHarnessCorner />
                        <div className="member-list-txt">
                          <div className="member-list-name">{a.displayName}</div>
                          <div className="member-list-sub">
                            {a.model || getHarnessInfo(a.adapter).label}
                          </div>
                        </div>
                      </button>
                    ))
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
                          onChange={(e) => setDraft({ ...draft, displayName: e.target.value })}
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
                                      setDraft({ ...draft, adapter: h.id, model: "" });
                                      setCustomModelMode(false);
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

                      <div
                        className="inset-row"
                        style={{ position: "relative" }}
                        onClick={(e) => e.stopPropagation()}
                      >
                        <span className="inset-label">模型</span>
                        <button
                          type="button"
                          className={`inset-ghost-btn custom-select-mono${openPop === "model" ? " is-open" : ""}`}
                          onClick={() => setOpenPop(openPop === "model" ? "none" : "model")}
                        >
                          <span>
                            {customModelMode
                              ? draft.model || "自定义模型…"
                              : draft.model || "CLI 默认"}
                          </span>
                          <ChevronDown size={13} className="custom-select-caret" />
                        </button>

                        {openPop === "model" && (
                          <div
                            className="custom-pop"
                            style={{ width: 224, top: "calc(100% + 2px)", right: 10 }}
                          >
                            <button
                              type="button"
                              className="custom-pop-item"
                              onClick={() => {
                                setDraft({ ...draft, model: "" });
                                setCustomModelMode(false);
                                setOpenPop("none");
                              }}
                            >
                              <span className="custom-select-mono" style={{ flex: 1 }}>
                                CLI 默认
                              </span>
                              {!customModelMode && !draft.model && (
                                <Check size={13} color="var(--blue)" />
                              )}
                            </button>
                            {currentHarnessModels.map((mod) => (
                              <button
                                key={mod}
                                type="button"
                                className="custom-pop-item"
                                onClick={() => {
                                  setDraft({ ...draft, model: mod });
                                  setCustomModelMode(false);
                                  setOpenPop("none");
                                }}
                              >
                                <span className="custom-select-mono" style={{ flex: 1 }}>
                                  {mod}
                                </span>
                                {!customModelMode && draft.model === mod && (
                                  <Check size={13} color="var(--blue)" />
                                )}
                              </button>
                            ))}
                            <div className="custom-pop-div" />
                            <button
                              type="button"
                              className="custom-pop-item"
                              onClick={() => {
                                setCustomModelMode(true);
                                setOpenPop("none");
                              }}
                            >
                              <span style={{ flex: 1 }}>自定义模型 ID…</span>
                              {customModelMode && <Check size={13} color="var(--blue)" />}
                            </button>
                          </div>
                        )}
                      </div>

                      {customModelMode && (
                        <>
                          <div className="inset-div" />
                          <div className="inset-row">
                            <span className="inset-label">自定义 ID</span>
                            <input
                              className="inset-inline-in"
                              value={draft.model}
                              onChange={(e) => setDraft({ ...draft, model: e.target.value })}
                              placeholder="如 claude-opus-4-6"
                              autoFocus
                            />
                          </div>
                        </>
                      )}
                    </div>

                    {/* Grouped macOS Card 2: Prompt */}
                    <div className="inset-group inset-prompt-card">
                      <div className="inset-prompt-head">补充提示</div>
                      <textarea
                        className="inset-textarea"
                        rows={4}
                        value={draft.persona}
                        onChange={(e) => setDraft({ ...draft, persona: e.target.value })}
                        placeholder="留空即可；可写偏好或说话风格"
                      />
                    </div>

                    {/* Quiet collapsible advanced options */}
                    <details className="member-adv">
                      <summary>
                        <ChevronRight size={12} />
                        <span>高级选项（@标识 · 别名 · 硬约束）</span>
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
                            />
                          </div>
                        </div>
                        <div className="field">
                          <label>硬约束（每行一条）</label>
                          <textarea
                            rows={2}
                            value={restrictionsText}
                            onChange={(e) => setRestrictionsText(e.target.value)}
                          />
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

                      <div className="settings-grid-2">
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
                        <div className="field">
                          <label>单轮最大自动接力步数</label>
                          <input
                            type="number"
                            min="1"
                            max="30"
                            value={cfg.maxAutoHops}
                            onChange={(e) =>
                              setCfg({ ...cfg, maxAutoHops: Number(e.target.value) || 6 })
                            }
                          />
                        </div>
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

              {tab === "projects" && (
                <>
                  {projErr && (
                    <div className="msg-error" style={{ marginLeft: 0 }}>
                      {projErr}
                    </div>
                  )}
                  <div className="item-card">
                    <div style={{ fontSize: 12.5, fontWeight: 500, color: "var(--ink-strong)" }}>
                      挂载本地代码仓库目录
                    </div>
                    <div style={{ display: "flex", gap: 6 }}>
                      <input
                        className="settings-inline-input"
                        style={{ flex: 2 }}
                        value={newProjPath}
                        onChange={(e) => setNewProjPath(e.target.value)}
                        placeholder="/Users/.../repos/my-project"
                        onKeyDown={(e) => {
                          if (e.key === "Enter") void addProject();
                        }}
                      />
                      <input
                        className="settings-inline-input"
                        style={{ flex: 1 }}
                        value={newProjName}
                        onChange={(e) => setNewProjName(e.target.value)}
                        placeholder="别名（可选）"
                        onKeyDown={(e) => {
                          if (e.key === "Enter") void addProject();
                        }}
                      />
                      <button
                        type="button"
                        className="btn primary"
                        disabled={!newProjPath.trim()}
                        onClick={() => void addProject()}
                      >
                        挂载
                      </button>
                    </div>
                  </div>

                  {projects.length === 0 ? (
                    <div style={{ fontSize: 12.5, color: "var(--ink-3)", padding: "8px 4px" }}>
                      还没有已挂载的项目目录，可在上方粘贴本地路径，或在新建话题时直接挂载。
                    </div>
                  ) : (
                    projects.map((p) => (
                      <div className="settings-row" key={p.id}>
                        <div style={{ minWidth: 0 }}>
                          <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>
                            {p.name}
                          </div>
                          <div
                            style={{
                              fontSize: 12,
                              color: "var(--ink-3)",
                              fontFamily: "var(--font-code)",
                              overflow: "hidden",
                              textOverflow: "ellipsis",
                              whiteSpace: "nowrap",
                            }}
                          >
                            {p.path}
                          </div>
                        </div>
                        <button
                          type="button"
                          className="icon-btn"
                          title="移除项目目录"
                          onClick={async () => {
                            await api.deleteProject(p.id);
                            await onProjectsChanged();
                          }}
                        >
                          <Trash2 size={14} />
                        </button>
                      </div>
                    ))
                  )}
                </>
              )}

              {tab === "appearance" && (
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
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
