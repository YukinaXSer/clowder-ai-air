import {
  ArrowLeft,
  ChevronRight,
  Folder,
  ImagePlus,
  Monitor,
  Moon,
  Palette,
  Plus,
  SlidersHorizontal,
  Star,
  Sun,
  Trash2,
  Users,
  X,
} from "lucide-react";
import { useEffect, useState } from "react";
import { api, type Agent, type DecisionAPIConfig, type Project } from "../lib/api";
import {
  AVATAR_PALETTES,
  AgentAvatar,
  HARNESS_LIST,
  HarnessGlyph,
  PRESET_AVATARS,
  formatHarnessModel,
  getHarnessInfo,
  resizeImageToAvatarDataURL,
} from "./AgentAvatar";

export type ThemePref = "light" | "dark" | "system";
export type SettingsTab = "members" | "decision" | "projects" | "appearance";
type AvatarMode = "image" | "emoji" | "mono";

interface SettingsModalProps {
  agents: Agent[];
  projects: Project[];
  defaultLeadAgentId: string;
  themePref: ThemePref;
  initialTab?: SettingsTab;
  onSetDefaultLead: (agentId: string) => Promise<void>;
  onChangeTheme: (pref: ThemePref) => void;
  onAgentsChanged: () => Promise<void>;
  onProjectsChanged: () => Promise<void>;
  onClose: () => void;
}

const QUICK_EMOJIS = ["🧭", "⚡", "🔍", "📐", "🛠️", "🎯", "🧪", "✦"];

const emptyAgentDraft = (): Partial<Agent> => ({
  name: "",
  displayName: "",
  avatar: "preset:terracotta",
  color: "#c96442",
  adapter: "claude",
  model: "",
  role: "",
  persona: "",
  aliases: [],
  restrictions: [],
  available: true,
});

function detectAvatarMode(avatar?: string): AvatarMode {
  const v = (avatar ?? "").trim();
  if (v.startsWith("emoji:")) return "emoji";
  if (v.startsWith("preset:") || v.startsWith("data:image/") || v.startsWith("http")) return "image";
  return "mono";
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
  defaultLeadAgentId,
  themePref,
  initialTab = "members",
  onSetDefaultLead,
  onChangeTheme,
  onAgentsChanged,
  onProjectsChanged,
  onClose,
}: SettingsModalProps) {
  const [tab, setTab] = useState<SettingsTab>(initialTab);

  // Members tab state
  const [editingAgent, setEditingAgent] = useState<Partial<Agent> | null>(null);
  const [avatarMode, setAvatarMode] = useState<AvatarMode>("image");
  const [aliasesText, setAliasesText] = useState("");
  const [restrictionsText, setRestrictionsText] = useState("");
  const [agentErr, setAgentErr] = useState("");
  const [savingAgent, setSavingAgent] = useState(false);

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
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  useEffect(() => {
    if (tab !== "decision" || cfg) return;
    api
      .getDecisionConfig()
      .then(setCfg)
      .catch((e) => setDecisionErr(e instanceof Error ? e.message : String(e)));
  }, [tab, cfg]);

  const startEditAgent = (a: Agent) => {
    setEditingAgent({ ...a });
    setAvatarMode(detectAvatarMode(a.avatar));
    setAliasesText(a.aliases.join(", "));
    setRestrictionsText(a.restrictions.join("\n"));
    setAgentErr("");
  };

  const startCreateAgent = () => {
    const draft = emptyAgentDraft();
    setEditingAgent(draft);
    setAvatarMode("image");
    setAliasesText("");
    setRestrictionsText("");
    setAgentErr("");
  };

  const saveAgent = async () => {
    if (!editingAgent || savingAgent) return;
    setAgentErr("");
    const displayName = (editingAgent.displayName ?? "").trim();
    const rawName = (editingAgent.name ?? "").trim();
    if (!rawName && !displayName) {
      setAgentErr("请填写显示名称或 @ 呼叫标识");
      return;
    }
    const name = rawName || displayName.toLowerCase().replace(/\s+/g, "-");
    const parsedAliases = aliasesText
      .split(/[,，\s]+/)
      .map((s) => s.trim().replace(/^@/, ""))
      .filter(Boolean);
    const payload: Partial<Agent> = {
      ...editingAgent,
      name,
      displayName: displayName || name,
      aliases: parsedAliases.length > 0 ? parsedAliases : [name],
      restrictions: restrictionsText
        .split("\n")
        .map((s) => s.trim())
        .filter(Boolean),
    };
    setSavingAgent(true);
    try {
      if (editingAgent.id) {
        await api.updateAgent(editingAgent.id, payload);
      } else {
        await api.createAgent(payload);
      }
      setEditingAgent(null);
      await onAgentsChanged();
    } catch (e) {
      setAgentErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSavingAgent(false);
    }
  };

  const handleUploadAvatar = async (file: File) => {
    if (!editingAgent) return;
    setAgentErr("");
    try {
      const url = await resizeImageToAvatarDataURL(file, 160);
      setEditingAgent({ ...editingAgent, avatar: url });
      setAvatarMode("image");
    } catch (e) {
      setAgentErr(e instanceof Error ? e.message : String(e));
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

  const editingHarness = getHarnessInfo(editingAgent?.adapter ?? "claude");
  const emojiValue = (editingAgent?.avatar ?? "").startsWith("emoji:")
    ? (editingAgent?.avatar ?? "").slice(6)
    : "";
  const monoValue = (editingAgent?.avatar ?? "").startsWith("mono:")
    ? (editingAgent?.avatar ?? "").slice(5)
    : "";

  return (
    <div className="settings-backdrop" onClick={onClose}>
      <div
        className="settings-modal"
        onClick={(e) => e.stopPropagation()}
        role="dialog"
        aria-label="设置"
      >
        <nav className="settings-nav" aria-label="设置分类">
          <div className="settings-nav-title">设置</div>
          <button
            type="button"
            className={`settings-nav-item${tab === "members" ? " is-active" : ""}`}
            onClick={() => {
              setTab("members");
              setEditingAgent(null);
            }}
          >
            <Users size={15} />
            <span>团队成员</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "decision" ? " is-active" : ""}`}
            onClick={() => {
              setTab("decision");
              setEditingAgent(null);
            }}
          >
            <SlidersHorizontal size={15} />
            <span>决策路由</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "projects" ? " is-active" : ""}`}
            onClick={() => {
              setTab("projects");
              setEditingAgent(null);
            }}
          >
            <Folder size={15} />
            <span>项目目录</span>
          </button>
          <button
            type="button"
            className={`settings-nav-item${tab === "appearance" ? " is-active" : ""}`}
            onClick={() => {
              setTab("appearance");
              setEditingAgent(null);
            }}
          >
            <Palette size={15} />
            <span>外观</span>
          </button>
        </nav>

        <section className="settings-content">
          <div className="settings-head">
            {tab === "members" && editingAgent ? (
              <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                <button
                  type="button"
                  className="icon-btn"
                  title="返回成员列表"
                  onClick={() => setEditingAgent(null)}
                >
                  <ArrowLeft size={16} />
                </button>
                <span>{editingAgent.id ? "编辑成员" : "新增成员"}</span>
              </div>
            ) : (
              <span>{TAB_TITLES[tab]}</span>
            )}

            <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
              {tab === "members" && !editingAgent && (
                <button type="button" className="btn primary" onClick={startCreateAgent}>
                  <Plus size={14} />
                  <span>新增成员</span>
                </button>
              )}
              <button type="button" className="icon-btn" title="关闭" onClick={onClose}>
                <X size={16} />
              </button>
            </div>
          </div>

          <div className="settings-body">
            {tab === "members" &&
              (editingAgent ? (
                <div className="member-editor">
                  {agentErr && (
                    <div className="msg-error" style={{ marginLeft: 0 }}>
                      {agentErr}
                    </div>
                  )}

                  {/* Identity Hero + 3-mode Avatar Studio */}
                  <div className="member-hero">
                    <div className="member-hero-top">
                      <AgentAvatar
                        agent={{
                          displayName: editingAgent.displayName || editingAgent.name || "新",
                          name: editingAgent.name || "agent",
                          avatar: editingAgent.avatar ?? "",
                          color: editingAgent.color ?? "#c96442",
                          adapter: editingAgent.adapter ?? "claude",
                        }}
                        size={48}
                        showHarnessCorner
                      />
                      <div className="member-hero-meta">
                        <div className="member-hero-name">
                          {editingAgent.displayName?.trim() || editingAgent.name?.trim() || "未命名成员"}
                        </div>
                        <div className="member-hero-spec">
                          {formatHarnessModel(editingAgent.adapter ?? "claude", editingAgent.model)}
                        </div>
                      </div>
                      <div className="avatar-mode-seg" role="tablist" aria-label="头像模式">
                        <button
                          type="button"
                          className={`avatar-mode-btn${avatarMode === "image" ? " is-active" : ""}`}
                          onClick={() => {
                            setAvatarMode("image");
                            if (
                              !(editingAgent.avatar ?? "").startsWith("preset:") &&
                              !(editingAgent.avatar ?? "").startsWith("data:image/")
                            ) {
                              setEditingAgent({
                                ...editingAgent,
                                avatar: `preset:${PRESET_AVATARS[0].id}`,
                              });
                            }
                          }}
                        >
                          图片
                        </button>
                        <button
                          type="button"
                          className={`avatar-mode-btn${avatarMode === "emoji" ? " is-active" : ""}`}
                          onClick={() => {
                            setAvatarMode("emoji");
                            if (!(editingAgent.avatar ?? "").startsWith("emoji:")) {
                              setEditingAgent({ ...editingAgent, avatar: "emoji:🧭" });
                            }
                          }}
                        >
                          Emoji
                        </button>
                        <button
                          type="button"
                          className={`avatar-mode-btn${avatarMode === "mono" ? " is-active" : ""}`}
                          onClick={() => {
                            setAvatarMode("mono");
                            if (
                              (editingAgent.avatar ?? "").startsWith("preset:") ||
                              (editingAgent.avatar ?? "").startsWith("data:image/") ||
                              (editingAgent.avatar ?? "").startsWith("emoji:")
                            ) {
                              setEditingAgent({ ...editingAgent, avatar: "" });
                            }
                          }}
                        >
                          首字
                        </button>
                      </div>
                    </div>

                    <div className="avatar-studio-body">
                      {avatarMode === "image" && (
                        <div className="avatar-picker-row">
                          <label className="avatar-upload-btn">
                            <ImagePlus size={13} />
                            <span>上传本地图片</span>
                            <input
                              type="file"
                              accept="image/*"
                              style={{ display: "none" }}
                              onChange={(e) => {
                                const f = e.target.files?.[0];
                                if (f) void handleUploadAvatar(f);
                                e.target.value = "";
                              }}
                            />
                          </label>
                          <span className="avatar-picker-sep" />
                          {PRESET_AVATARS.map((p) => {
                            const val = `preset:${p.id}`;
                            return (
                              <button
                                key={p.id}
                                type="button"
                                className={`avatar-swatch-img${editingAgent.avatar === val ? " is-active" : ""}`}
                                title={p.label}
                                onClick={() =>
                                  setEditingAgent({
                                    ...editingAgent,
                                    avatar: val,
                                    color: p.color,
                                  })
                                }
                              >
                                <img src={p.url} alt={p.label} />
                              </button>
                            );
                          })}
                        </div>
                      )}

                      {avatarMode === "emoji" && (
                        <div className="avatar-picker-row">
                          <input
                            className="avatar-mini-input"
                            value={emojiValue}
                            maxLength={4}
                            placeholder="任意 Emoji"
                            onChange={(e) =>
                              setEditingAgent({
                                ...editingAgent,
                                avatar: `emoji:${e.target.value}`,
                              })
                            }
                          />
                          {QUICK_EMOJIS.map((em) => (
                            <button
                              key={em}
                              type="button"
                              className={`avatar-swatch-em${emojiValue === em ? " is-active" : ""}`}
                              onClick={() =>
                                setEditingAgent({ ...editingAgent, avatar: `emoji:${em}` })
                              }
                            >
                              {em}
                            </button>
                          ))}
                          <span className="avatar-picker-sep" />
                          {AVATAR_PALETTES.map((pal) => (
                            <button
                              key={pal.color}
                              type="button"
                              className={`avatar-swatch-dot${editingAgent.color === pal.color ? " is-active" : ""}`}
                              style={{ background: pal.bg, boxShadow: `inset 0 0 0 1.5px ${pal.color}` }}
                              title="切换底色"
                              onClick={() => setEditingAgent({ ...editingAgent, color: pal.color })}
                            />
                          ))}
                        </div>
                      )}

                      {avatarMode === "mono" && (
                        <div className="avatar-picker-row">
                          <input
                            className="avatar-mini-input"
                            value={monoValue}
                            maxLength={2}
                            placeholder="留空取首字"
                            onChange={(e) => {
                              const v = e.target.value;
                              setEditingAgent({
                                ...editingAgent,
                                avatar: v ? `mono:${v}` : "",
                              });
                            }}
                          />
                          <span className="avatar-picker-sep" />
                          {AVATAR_PALETTES.map((pal) => (
                            <button
                              key={pal.color}
                              type="button"
                              className={`avatar-swatch-pal${editingAgent.color === pal.color ? " is-active" : ""}`}
                              style={{ background: pal.bg, color: pal.fg }}
                              onClick={() => setEditingAgent({ ...editingAgent, color: pal.color })}
                            >
                              {monoValue ||
                                Array.from((editingAgent.displayName || editingAgent.name || "A").trim())
                                  .slice(0, 1)
                                  .join("")
                                  .toUpperCase()}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>

                  {/* Identity Name & Handles (compact 3-col row so editor fits cleanly without scroll) */}
                  <div className="settings-grid-3">
                    <div className="field">
                      <label>显示名称</label>
                      <input
                        value={editingAgent.displayName ?? ""}
                        onChange={(e) =>
                          setEditingAgent({ ...editingAgent, displayName: e.target.value })
                        }
                        placeholder="如 林深 / 老 K"
                      />
                    </div>
                    <div className="field">
                      <label>主 @ 标识</label>
                      <input
                        value={editingAgent.name ?? ""}
                        onChange={(e) => setEditingAgent({ ...editingAgent, name: e.target.value })}
                        placeholder="如 lin / k"
                      />
                    </div>
                    <div className="field">
                      <label>@ 别名（选填）</label>
                      <input
                        value={aliasesText}
                        onChange={(e) => setAliasesText(e.target.value)}
                        placeholder="逗号分隔"
                      />
                    </div>
                  </div>

                  {/* Execution Matrix: Harness × Model */}
                  <div className="field">
                    <label>执行组合（Harness × 模型）</label>
                    <div className="harness-picker-row">
                      {HARNESS_LIST.map((h) => (
                        <button
                          key={h.id}
                          type="button"
                          className={`harness-chip${(editingAgent.adapter ?? "claude") === h.id ? " is-active" : ""}`}
                          onClick={() => setEditingAgent({ ...editingAgent, adapter: h.id })}
                        >
                          <HarnessGlyph adapter={h.id} size={13} />
                          <span>{h.label}</span>
                        </button>
                      ))}
                    </div>
                    <input
                      style={{ fontFamily: "var(--font-code)", fontSize: 12.5 }}
                      value={editingAgent.model ?? ""}
                      onChange={(e) => setEditingAgent({ ...editingAgent, model: e.target.value })}
                      placeholder="模型 ID（留空则走本机 CLI 默认配置）"
                    />
                    {editingHarness.models.length > 0 && (
                      <div className="model-quick-row">
                        <button
                          type="button"
                          className={`model-quick-pill${!(editingAgent.model ?? "").trim() ? " is-active" : ""}`}
                          onClick={() => setEditingAgent({ ...editingAgent, model: "" })}
                        >
                          CLI 默认
                        </button>
                        {editingHarness.models.map((m) => (
                          <button
                            key={m}
                            type="button"
                            className={`model-quick-pill${editingAgent.model === m ? " is-active" : ""}`}
                            onClick={() => setEditingAgent({ ...editingAgent, model: m })}
                          >
                            {m}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>

                  {/* Optional personality / prompt note */}
                  <div className="field">
                    <label>个性与补充提示（选填）</label>
                    <textarea
                      rows={2}
                      value={editingAgent.persona ?? ""}
                      onChange={(e) =>
                        setEditingAgent({ ...editingAgent, persona: e.target.value })
                      }
                      placeholder="留空即纯粹独立个体；可写说话风格、思考偏好或额外习惯，无需设定固定岗位分工"
                    />
                  </div>

                  {/* Collapsible advanced constraints */}
                  <details className="member-more">
                    <summary>
                      <ChevronRight size={13} />
                      <span>更多选项（硬约束与启用状态）</span>
                    </summary>
                    <div className="member-more-body">
                      <div className="field">
                        <label>硬约束（每行一条，选填）</label>
                        <textarea
                          rows={2}
                          value={restrictionsText}
                          onChange={(e) => setRestrictionsText(e.target.value)}
                          placeholder="如：修改数据库前先给迁移方案"
                        />
                      </div>
                      <label style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 12.5, cursor: "pointer" }}>
                        <input
                          type="checkbox"
                          checked={editingAgent.available ?? true}
                          onChange={(e) =>
                            setEditingAgent({ ...editingAgent, available: e.target.checked })
                          }
                        />
                        <span>启用此成员（停用后不会参与自动路由和快捷 @）</span>
                      </label>
                    </div>
                  </details>
                </div>
              ) : (
                /* Plan A: Avatar + bottom-right Harness micro-badge rows */
                agents.map((a) => {
                  const note = (a.persona || a.role || "").trim();
                  return (
                    <div className={`member-row-a${!a.available ? " is-dim" : ""}`} key={a.id}>
                      <button
                        type="button"
                        className="member-avatar-trigger"
                        title="点击编辑头像与模型"
                        onClick={() => startEditAgent(a)}
                      >
                        <AgentAvatar agent={a} size={38} showHarnessCorner />
                      </button>

                      <div className="member-row-main">
                        <div className="member-row-title-line">
                          <strong className="member-row-name">{a.displayName}</strong>
                          <span className="member-spec-badge">
                            {formatHarnessModel(a.adapter, a.model)}
                          </span>
                        </div>
                        {note && <div className="member-row-note">{note}</div>}
                        <div className="member-row-aliases">
                          {a.aliases.map((x) => `@${x}`).join("  ")}
                        </div>
                      </div>

                      <div className="member-row-actions">
                        <button
                          type="button"
                          className={`btn btn-sm${defaultLeadAgentId === a.id ? " primary" : ""}`}
                          title="新建话题将默认由该成员担任主责（负责综合多方意见收口方案，不剥夺其他成员讨论与异议权）"
                          onClick={() =>
                            void onSetDefaultLead(defaultLeadAgentId === a.id ? "" : a.id)
                          }
                        >
                          <Star size={11} />
                          <span>{defaultLeadAgentId === a.id ? "默认主责" : "设主责"}</span>
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={async () => {
                            await api.updateAgent(a.id, { ...a, available: !a.available });
                            await onAgentsChanged();
                          }}
                        >
                          {a.available ? "启用" : "停用"}
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={() => startEditAgent(a)}
                        >
                          编辑
                        </button>
                        <button
                          type="button"
                          className="icon-btn"
                          style={{ width: 26, height: 26 }}
                          title="删除"
                          onClick={async () => {
                            await api.deleteAgent(a.id);
                            await onAgentsChanged();
                          }}
                        >
                          <Trash2 size={13} />
                        </button>
                      </div>
                    </div>
                  );
                })
              ))}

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
                      <label style={{ display: "flex", alignItems: "center", gap: 8, cursor: "pointer" }}>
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
                      <label style={{ display: "flex", alignItems: "center", gap: 8, cursor: "pointer" }}>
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
                        <div style={{ fontWeight: 500, color: "var(--ink-strong)" }}>{p.name}</div>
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

          {tab === "members" && editingAgent && (
            <div className="settings-foot">
              <button type="button" className="btn" onClick={() => setEditingAgent(null)}>
                取消
              </button>
              <button
                type="button"
                className="btn primary"
                disabled={savingAgent}
                onClick={() => void saveAgent()}
              >
                {savingAgent ? "保存中..." : "保存成员"}
              </button>
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
