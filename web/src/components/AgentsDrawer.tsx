import { Crown, Plus, Trash2, X } from "lucide-react";
import { useState } from "react";
import { api, type Agent } from "../lib/api";

interface AgentsDrawerProps {
  agents: Agent[];
  defaultLeadAgentId: string;
  onSetDefaultLead: (agentId: string) => Promise<void>;
  onClose: () => void;
  onChanged: () => Promise<void>;
}

const emptyDraft = (): Partial<Agent> => ({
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

export function AgentsDrawer({
  agents,
  defaultLeadAgentId,
  onSetDefaultLead,
  onClose,
  onChanged,
}: AgentsDrawerProps) {
  const [editing, setEditing] = useState<Partial<Agent> | null>(null);
  const [aliasesText, setAliasesText] = useState("");
  const [restrictionsText, setRestrictionsText] = useState("");
  const [error, setError] = useState("");

  const startEdit = (a: Agent) => {
    setEditing({ ...a });
    setAliasesText(a.aliases.join(", "));
    setRestrictionsText(a.restrictions.join("\n"));
    setError("");
  };

  const startCreate = () => {
    setEditing(emptyDraft());
    setAliasesText("");
    setRestrictionsText("");
    setError("");
  };

  const save = async () => {
    if (!editing) return;
    setError("");
    const payload: Partial<Agent> = {
      ...editing,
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
      if (editing.id) {
        await api.updateAgent(editing.id, payload);
      } else {
        await api.createAgent(payload);
      }
      setEditing(null);
      await onChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer" onClick={(e) => e.stopPropagation()}>
        <div className="drawer-head">
          <span>团队成员（Agents）</span>
          <div style={{ display: "flex", gap: 6 }}>
            {!editing && (
              <button type="button" className="btn primary" onClick={startCreate}>
                <Plus size={14} />
                <span>新增</span>
              </button>
            )}
            <button type="button" className="icon-btn" onClick={onClose}>
              <X size={16} />
            </button>
          </div>
        </div>

        <div className="drawer-body">
          {editing ? (
            <>
              {error && <div className="msg-error" style={{ marginLeft: 0 }}>{error}</div>}
              <div className="field">
                <label>名称（主 @ 标识，如 claude）</label>
                <input
                  value={editing.name ?? ""}
                  onChange={(e) => setEditing({ ...editing, name: e.target.value })}
                  placeholder="claude"
                />
              </div>
              <div className="field">
                <label>显示名称</label>
                <input
                  value={editing.displayName ?? ""}
                  onChange={(e) => setEditing({ ...editing, displayName: e.target.value })}
                  placeholder="Claude"
                />
              </div>
              <div className="field">
                <label>CLI 适配器</label>
                <select
                  value={editing.adapter ?? "claude"}
                  onChange={(e) => setEditing({ ...editing, adapter: e.target.value })}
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
                  value={editing.model ?? ""}
                  onChange={(e) => setEditing({ ...editing, model: e.target.value })}
                  placeholder="留空走本机 CLI 默认配置"
                />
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
                  value={editing.role ?? ""}
                  onChange={(e) => setEditing({ ...editing, role: e.target.value })}
                />
              </div>
              <div className="field">
                <label>人设与风格</label>
                <textarea
                  rows={3}
                  value={editing.persona ?? ""}
                  onChange={(e) => setEditing({ ...editing, persona: e.target.value })}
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
                <button type="button" className="btn" onClick={() => setEditing(null)}>
                  取消
                </button>
                <button type="button" className="btn primary" onClick={() => void save()}>
                  保存
                </button>
              </div>
            </>
          ) : (
            agents.map((a) => (
              <div className="item-card" key={a.id}>
                <div className="item-card-head">
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <span className="dot" style={{ background: a.color }} />
                    <strong style={{ color: "var(--ink-strong)" }}>{a.displayName}</strong>
                    <span className="msg-meta">{a.adapter}</span>
                  </div>
                  <div style={{ display: "flex", gap: 4 }}>
                    <button
                      type="button"
                      className={`btn${defaultLeadAgentId === a.id ? " primary" : ""}`}
                      style={{ height: 26, padding: "0 8px", fontSize: 12 }}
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
                      className="btn"
                      style={{ height: 26, padding: "0 8px", fontSize: 12 }}
                      onClick={async () => {
                        await api.updateAgent(a.id, { ...a, available: !a.available });
                        await onChanged();
                      }}
                    >
                      {a.available ? "已启用" : "已停用"}
                    </button>
                    <button
                      type="button"
                      className="btn"
                      style={{ height: 26, padding: "0 8px", fontSize: 12 }}
                      onClick={() => startEdit(a)}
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
                        await onChanged();
                      }}
                    >
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>
                {a.role && <div style={{ fontSize: 12.5, color: "var(--ink-2)" }}>{a.role}</div>}
                <div style={{ fontSize: 12, color: "var(--ink-3)", fontFamily: "var(--font-code)" }}>
                  {a.aliases.map((x) => `@${x}`).join("  ")}
                </div>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
