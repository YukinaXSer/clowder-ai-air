import { X } from "lucide-react";
import { useEffect, useState } from "react";
import { api, type DecisionAPIConfig } from "../lib/api";

interface SettingsDrawerProps {
  onClose: () => void;
}

export function SettingsDrawer({ onClose }: SettingsDrawerProps) {
  const [cfg, setCfg] = useState<DecisionAPIConfig | null>(null);
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [savedNotice, setSavedNotice] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    api
      .getDecisionConfig()
      .then(setCfg)
      .catch((e) => setError(e instanceof Error ? e.message : String(e)));
  }, []);

  const save = async () => {
    if (!cfg) return;
    setError("");
    setSavedNotice("");
    try {
      const updated = await api.saveDecisionConfig({
        ...cfg,
        apiKey: apiKeyDraft.trim() || undefined,
      });
      setCfg(updated);
      setApiKeyDraft("");
      setSavedNotice("已保存并立即生效");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <div className="drawer" onClick={(e) => e.stopPropagation()}>
        <div className="drawer-head">
          <span>Layer 2 · Decision API 路由设置</span>
          <button type="button" className="icon-btn" onClick={onClose}>
            <X size={16} />
          </button>
        </div>

        <div className="drawer-body">
          {error && <div className="msg-error" style={{ marginLeft: 0 }}>{error}</div>}
          {savedNotice && (
            <div style={{ fontSize: 12.5, color: "var(--green)" }}>{savedNotice}</div>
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
                  <strong style={{ color: "var(--ink-strong)" }}>启用 Decision API 语义路由</strong>
                </label>
                <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                  关闭时：未写 @ 将走本地确定性回退。开启后：由下方端点基于聊天记录输出强类型目标与置信度，低于阈值自动 Fail-Closed。
                </div>
              </div>

              <div className="field">
                <label>Endpoint Base URL（兼容 OpenAI Decisions / Chat Completions / xgateway）</label>
                <input
                  value={cfg.baseUrl}
                  onChange={(e) => setCfg({ ...cfg, baseUrl: e.target.value })}
                  placeholder="https://api.openai.com/v1"
                />
              </div>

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

              <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 10 }}>
                <div className="field">
                  <label>置信度门槛（0.1–1.0）</label>
                  <input
                    type="number"
                    step="0.05"
                    min="0.1"
                    max="1"
                    value={cfg.confidenceThreshold}
                    onChange={(e) =>
                      setCfg({ ...cfg, confidenceThreshold: Number(e.target.value) || 0.75 })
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
                    onChange={(e) => setCfg({ ...cfg, maxAutoHops: Number(e.target.value) || 6 })}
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

              <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
                <button type="button" className="btn" onClick={onClose}>
                  关闭
                </button>
                <button type="button" className="btn primary" onClick={() => void save()}>
                  保存配置
                </button>
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
