import {
  Crown,
  Folder,
  Monitor,
  Moon,
  Palette,
  Plus,
  SlidersHorizontal,
  Sun,
  Trash2,
  Users,
  X,
} from "lucide-react";
import { useEffect, useState } from "react";
import { api, type Agent, type DecisionAPIConfig, type Project } from "../lib/api";

export type ThemePref = "light" | "dark" | "system";
export type SettingsTab = "members" | "decision" | "projects" | "appearance";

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

const emptyAgentDraft = (): Partial<Agent> => ({
  name: "",
  displayName: "",
  color: "#2383e2",
  adapter: "claude",
  model: "",
  role: "",
  persona: "",
  aliases: [],
  restrictions: [],
  available: true,
});

const TAB_TITLES: Record<SettingsTab, string> = {
  members: "团队成员与默认主猫",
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
  const [aliasesText, setAliasesText] = useState("");
  const [restrictionsText, setRestrictionsText] = useState("");
  const [agentErr, setAgentErr] = useState("");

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
    setAliasesText(a.aliases.join(", "));
    setRestrictionsText(a.restrictions.join("\n"));
    setAgentErr("");
  };

  const startCreateAgent = () => {
    setEditingAgent(emptyAgentDraft());
    setAliasesText("");
    setRestrictionsText("");
    setAgentErr("");
  };

  const saveAgent = async () => {
    if (!editingAgent) return;
    setAgentErr("");
    const payload: Partial<Agent> = {
      ...editingAgent,
      aliases: aliasesText
        .split(/[,，\s]+/)
        .map((s) => s.trim().replace(/^@/, ""))
        .filter(Boolean),
      restrictions: restrictionsText
        .split("\n")
        .map((s) => s.trim())
        .filter(Boolean),
    };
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

  return (
    <div className="settings-backdrop" onClick={onClose}>
      <div className="settings-modal" onClick={(e) => e.stopPropagation()} role="dialog" aria-label="设置">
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
                <>
                  {agentErr && (
                    <div className="msg-error" style={{ marginLeft: 0 }}>
                      {agentErr}
                    </div>
                  )}
                  <div className="settings-grid-2">
                    <div className="field">
                      <label>名称（主 @ 标识，如 claude）</label>
                      <input
                        value={editingAgent.name ?? ""}
                        onChange={(e) => setEditingAgent({ ...editingAgent, name: e.target.value })}
                        placeholder="claude"
                      />
                    </div>
                    <div className="field">
                      <label>显示名称</label>
                      <input
                        value={editingAgent.displayName ?? ""}
                        onChange={(e) =>
                          setEditingAgent({ ...editingAgent, displayName: e.target.value })
                        }
                        placeholder="Claude"
                      />
                    </div>
                  </div>
                  <div className="settings-grid-2">
                    <div className="field">
                      <label>CLI 适配器</label>
                      <select
                        value={editingAgent.adapter ?? "claude"}
                        onChange={(e) =>
                          setEditingAgent({ ...editingAgent, adapter: e.target.value })
                        }
                      >
                        <option value="claude">claude (Claude Code CLI)</option>
                        <option value="codex">codex (Codex CLI)</option>
                        <option value="gemini">gemini (Gemini CLI)</option>
                        <option value="mock">mock (本地离线模拟)</option>
                      </select>
                    </div>
                    <div className="field">
                      <label>模型（留空使用 CLI 默认）</label>
                      <input
                        value={editingAgent.model ?? ""}
                        onChange={(e) =>
                          setEditingAgent({ ...editingAgent, model: e.target.value })
                        }
                        placeholder="留空走本机 CLI 默认配置"
                      />
                    </div>
                  </div>
                  <div className="field">
                    <label>@ 别名（逗号分隔）</label>
                    <input
                      value={aliasesText}
                      onChange={(e) => setAliasesText(e.target.value)}
                      placeholder="claude, opus, 布偶"
                    />
                  </div>
                  <div className="field">
                    <label>职责</label>
                    <input
                      value={editingAgent.role ?? ""}
                      onChange={(e) => setEditingAgent({ ...editingAgent, role: e.target.value })}
                    />
                  </div>
                  <div className="field">
                    <label>人设与风格</label>
                    <textarea
                      rows={3}
                      value={editingAgent.persona ?? ""}
                      onChange={(e) =>
                        setEditingAgent({ ...editingAgent, persona: e.target.value })
                      }
                    />
                  </div>
                  <div className="field">
                    <label>硬约束（每行一条）</label>
                    <textarea
                      rows={2}
                      value={restrictionsText}
                      onChange={(e) => setRestrictionsText(e.target.value)}
                    />
                  </div>
                  <div style={{ display: "flex", gap: 8, justifyContent: "flex-end" }}>
                    <button type="button" className="btn" onClick={() => setEditingAgent(null)}>
                      取消
                    </button>
                    <button type="button" className="btn primary" onClick={() => void saveAgent()}>
                      保存
                    </button>
                  </div>
                </>
              ) : (
                agents.map((a) => (
                  <div className="item-card" key={a.id}>
                    <div className="item-card-head">
                      <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                        <span className="dot" style={{ background: a.color, width: 8, height: 8 }} />
                        <strong style={{ color: "var(--ink-strong)" }}>{a.displayName}</strong>
                        <span className="msg-meta">{a.adapter}</span>
                      </div>
                      <div style={{ display: "flex", gap: 4, flexShrink: 0 }}>
                        <button
                          type="button"
                          className={`btn btn-sm${defaultLeadAgentId === a.id ? " primary" : ""}`}
                          title="新建话题将默认继承该成员为主猫，并自动将主猫协作规则注入所有成员上下文"
                          onClick={() =>
                            void onSetDefaultLead(defaultLeadAgentId === a.id ? "" : a.id)
                          }
                        >
                          <Crown size={11} />
                          <span>{defaultLeadAgentId === a.id ? "默认主猫" : "设主猫"}</span>
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={async () => {
                            await api.updateAgent(a.id, { ...a, available: !a.available });
                            await onAgentsChanged();
                          }}
                        >
                          {a.available ? "已启用" : "已停用"}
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
                    {a.role && <div style={{ fontSize: 12.5, color: "var(--ink-2)" }}>{a.role}</div>}
                    <div
                      style={{ fontSize: 12, color: "var(--ink-3)", fontFamily: "var(--font-code)" }}
                    >
                      {a.aliases.map((x) => `@${x}`).join("  ")}
                    </div>
                  </div>
                ))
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
        </section>
      </div>
    </div>
  );
}
