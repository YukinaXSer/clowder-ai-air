import { Check, Copy, KeyRound, Plus, Trash2, Webhook } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import {
  api,
  type Agent,
  type EventMode,
  type IngressSource,
  type Project,
} from "../lib/api";

interface IngressSettingsTabProps {
  agents: Agent[];
  projects: Project[];
}

const MODE_LABELS: Record<EventMode, string> = {
  wake: "唤醒猫处理",
  record: "仅留痕（不唤醒）",
  notify: "直接喊我（等你回复）",
};

export function IngressSettingsTab({ agents, projects }: IngressSettingsTabProps) {
  const [sources, setSources] = useState<IngressSource[]>([]);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState("");
  const [notice, setNotice] = useState("");

  // Create form state
  const [creating, setCreating] = useState(false);
  const [newID, setNewID] = useState("");
  const [newName, setNewName] = useState("");
  const [newMode, setNewMode] = useState<EventMode>("wake");
  const [newProjectId, setNewProjectId] = useState("");
  const [newTargets, setNewTargets] = useState<string[]>([]);
  const [newMaxWakes, setNewMaxWakes] = useState(10);
  const [newHMAC, setNewHMAC] = useState("");
  const [submitting, setSubmitting] = useState(false);

  // One-time revealed token after create or rotate
  const [freshToken, setFreshToken] = useState<{ sourceId: string; token: string } | null>(null);
  const [copiedKey, setCopiedKey] = useState("");

  const availableAgents = useMemo(() => agents.filter((a) => a.available), [agents]);
  const origin = typeof window !== "undefined" ? window.location.origin : "http://127.0.0.1:3030";

  const loadSources = async () => {
    setLoading(true);
    setErr("");
    try {
      setSources(await api.listIngressSources());
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadSources();
  }, []);

  const copyText = (key: string, text: string) => {
    void navigator.clipboard?.writeText(text).then(() => {
      setCopiedKey(key);
      setTimeout(() => setCopiedKey((curr) => (curr === key ? "" : curr)), 1600);
    });
  };

  const toggleTarget = (agentId: string) => {
    setNewTargets((prev) =>
      prev.includes(agentId) ? prev.filter((id) => id !== agentId) : [...prev, agentId],
    );
  };

  const handleCreate = async () => {
    const id = newID.trim().toLowerCase();
    if (!id) {
      setErr("请填写收件口 ID（例如 github、monitor、feishu）");
      return;
    }
    setSubmitting(true);
    setErr("");
    setNotice("");
    try {
      const res = await api.createIngressSource({
        id,
        name: newName.trim() || id,
        defaultMode: newMode,
        defaultProjectId: newProjectId,
        defaultTargets: newTargets,
        maxWakesPerHour: newMaxWakes,
        hmacSecret: newHMAC.trim(),
        enabled: true,
      });
      setFreshToken({ sourceId: res.source.id, token: res.token });
      setCreating(false);
      setNewID("");
      setNewName("");
      setNewMode("wake");
      setNewProjectId("");
      setNewTargets([]);
      setNewMaxWakes(10);
      setNewHMAC("");
      setNotice(`已创建收件口「${res.source.name}」，请及时复制上方一次性 Token`);
      await loadSources();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(false);
    }
  };

  const handleToggleEnabled = async (src: IngressSource) => {
    setErr("");
    try {
      const updated = await api.updateIngressSource(src.id, { enabled: !src.enabled });
      setSources((prev) => prev.map((s) => (s.id === updated.id ? updated : s)));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleChangeMode = async (src: IngressSource, mode: EventMode) => {
    setErr("");
    try {
      const updated = await api.updateIngressSource(src.id, { defaultMode: mode });
      setSources((prev) => prev.map((s) => (s.id === updated.id ? updated : s)));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleRotate = async (src: IngressSource) => {
    if (!window.confirm(`确定轮换「${src.name}」的 Token？旧 Token 将立即失效。`)) return;
    setErr("");
    try {
      const res = await api.rotateIngressSourceToken(src.id);
      setFreshToken({ sourceId: res.source.id, token: res.token });
      setSources((prev) => prev.map((s) => (s.id === res.source.id ? res.source : s)));
      setNotice(`已轮换「${src.name}」Token，请立即复制保存`);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDelete = async (src: IngressSource) => {
    if (!window.confirm(`确定删除收件口「${src.name}」？外部调用将立刻返回 404。`)) return;
    setErr("");
    try {
      await api.deleteIngressSource(src.id);
      if (freshToken?.sourceId === src.id) setFreshToken(null);
      setSources((prev) => prev.filter((s) => s.id !== src.id));
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    }
  };

  const localCliExample = `clowder emit --source ci --key "pr-42" --title "CI 失败" "go test 超时"`;

  return (
    <div className="ingress-tab">
      {err && (
        <div className="msg-error" style={{ marginLeft: 0 }}>
          {err}
        </div>
      )}
      {notice && <div style={{ fontSize: 12.5, color: "var(--green)" }}>{notice}</div>}

      {/* Zero-config local CLI hint */}
      <div className="item-card">
        <div className="ingress-card-head">
          <div>
            <div style={{ fontWeight: 500, color: "var(--ink-strong)", fontSize: 13 }}>
              本机脚本 / Cron 免配置投递
            </div>
            <div style={{ fontSize: 12, color: "var(--ink-3)", marginTop: 2 }}>
              本机直接运行 <code>clowder emit</code> 即可投递事件，无需预先创建收件口或填写 Token。
            </div>
          </div>
          <button
            type="button"
            className="btn"
            onClick={() => copyText("cli-example", localCliExample)}
          >
            {copiedKey === "cli-example" ? <Check size={13} /> : <Copy size={13} />}
            <span>{copiedKey === "cli-example" ? "已复制" : "复制命令"}</span>
          </button>
        </div>
        <pre className="ingress-code">{localCliExample}</pre>
      </div>

      {/* One-time token reveal banner */}
      {freshToken && (
        <div className="ingress-token-box">
          <div className="ingress-token-head">
            <span>
              <strong>{freshToken.sourceId}</strong> 新 Token（仅展示这一次，请妥善保存）
            </span>
            <button
              type="button"
              className="btn primary"
              onClick={() => copyText("fresh-token", freshToken.token)}
            >
              {copiedKey === "fresh-token" ? <Check size={13} /> : <Copy size={13} />}
              <span>{copiedKey === "fresh-token" ? "已复制" : "复制 Token"}</span>
            </button>
          </div>
          <code className="ingress-token-val">{freshToken.token}</code>
        </div>
      )}

      {/* HTTP Ingress Sources header */}
      <div className="ingress-sec-head">
        <div>
          <div style={{ fontWeight: 500, color: "var(--ink-strong)", fontSize: 13 }}>
            外部 HTTP 收件口（<code>/api/v1/ingest/&#123;id&#125;</code>）
          </div>
          <div style={{ fontSize: 12, color: "var(--ink-3)", marginTop: 2 }}>
            对外暴露反代时只需转发 <code>/api/v1/ingest/*</code> 路径，每个收件口独立鉴权、去重与限流。
          </div>
        </div>
        {!creating && (
          <button type="button" className="btn primary" onClick={() => setCreating(true)}>
            <Plus size={14} />
            <span>新建收件口</span>
          </button>
        )}
      </div>

      {/* Create form */}
      {creating && (
        <div className="item-card ingress-form">
          <div className="settings-grid-2">
            <div className="field">
              <label>收件口 ID（用于 URL，仅小写字母/数字/-/_）</label>
              <input
                value={newID}
                onChange={(e) => setNewID(e.target.value)}
                placeholder="例如 github / monitor / feishu"
              />
            </div>
            <div className="field">
              <label>显示名称</label>
              <input
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                placeholder="例如 GitHub Webhook"
              />
            </div>
          </div>

          <div className="settings-grid-2">
            <div className="field">
              <label>默认处理方式</label>
              <select
                value={newMode}
                onChange={(e) => setNewMode(e.target.value as EventMode)}
              >
                <option value="wake">{MODE_LABELS.wake}</option>
                <option value="record">{MODE_LABELS.record}</option>
                <option value="notify">{MODE_LABELS.notify}</option>
              </select>
            </div>
            <div className="field">
              <label>每小时最多唤醒次数（防风暴，-1 不限）</label>
              <input
                type="number"
                min={-1}
                max={500}
                value={newMaxWakes}
                onChange={(e) => setNewMaxWakes(Number(e.target.value) || 10)}
              />
            </div>
          </div>

          <div className="settings-grid-2">
            <div className="field">
              <label>默认绑定项目（新话题生效）</label>
              <select
                value={newProjectId}
                onChange={(e) => setNewProjectId(e.target.value)}
              >
                <option value="">不预设项目</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label>可选 HMAC-SHA256 签名密钥</label>
              <input
                type="password"
                value={newHMAC}
                onChange={(e) => setNewHMAC(e.target.value)}
                placeholder="留空则仅用 Bearer Token"
              />
            </div>
          </div>

          {availableAgents.length > 0 && (
            <div className="field">
              <label>默认唤醒成员（不选则按事件指定或正文 @ 决定，未指定仅留痕）</label>
              <div className="ingress-target-pills">
                {availableAgents.map((a) => {
                  const active = newTargets.includes(a.id);
                  return (
                    <button
                      key={a.id}
                      type="button"
                      className={`ingress-target-pill${active ? " is-active" : ""}`}
                      onClick={() => toggleTarget(a.id)}
                    >
                      {a.displayName}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
            <button type="button" className="btn" onClick={() => setCreating(false)}>
              取消
            </button>
            <button
              type="button"
              className="btn primary"
              disabled={submitting}
              onClick={() => void handleCreate()}
            >
              {submitting ? "创建中..." : "创建并生成 Token"}
            </button>
          </div>
        </div>
      )}

      {/* Source list */}
      {loading ? (
        <div style={{ fontSize: 12.5, color: "var(--ink-3)" }}>加载中...</div>
      ) : sources.length === 0 ? (
        <div className="ingress-empty">
          <Webhook size={16} />
          <span>尚未创建 HTTP 收件口；需要从外部 Webhook 推事件时点击右上角「新建收件口」。</span>
        </div>
      ) : (
        <div className="ingress-list">
          {sources.map((src) => {
            const endpoint = `${origin}/api/v1/ingest/${encodeURIComponent(src.id)}`;
            const tokenPlaceholder =
              freshToken?.sourceId === src.id ? freshToken.token : "<YOUR_TOKEN>";
            const curlCmd = `curl -X POST ${endpoint} \\\n  -H "Authorization: Bearer ${tokenPlaceholder}" \\\n  -H "Idempotency-Key: evt-001" \\\n  -H "Content-Type: application/json" \\\n  -d '{"topicKey":"demo","title":"测试事件","body":"收到一条外部事件"}'`;
            const projName = projects.find((p) => p.id === src.defaultProjectId)?.name;

            return (
              <div key={src.id} className={`item-card ingress-row${src.enabled ? "" : " is-disabled"}`}>
                <div className="ingress-row-top">
                  <div className="ingress-row-title">
                    <span className="ingress-row-name">{src.name}</span>
                    <code className="ingress-row-slug">{src.id}</code>
                    {src.tokenPrefix && <span className="ingress-row-meta">{src.tokenPrefix}</span>}
                    {src.hasHmacSecret && <span className="ingress-row-meta">HMAC</span>}
                    {projName && <span className="ingress-row-meta">项目: {projName}</span>}
                    <span className="ingress-row-meta">
                      {src.maxWakesPerHour < 0 ? "不限频" : `${src.maxWakesPerHour} 次/时`}
                    </span>
                  </div>

                  <div className="ingress-row-actions">
                    <select
                      className="ingress-mode-select"
                      value={src.defaultMode}
                      onChange={(e) => void handleChangeMode(src, e.target.value as EventMode)}
                    >
                      <option value="wake">{MODE_LABELS.wake}</option>
                      <option value="record">{MODE_LABELS.record}</option>
                      <option value="notify">{MODE_LABELS.notify}</option>
                    </select>
                    <button
                      type="button"
                      className="btn"
                      onClick={() => void handleToggleEnabled(src)}
                    >
                      {src.enabled ? "已启用" : "已停用"}
                    </button>
                    <button
                      type="button"
                      className="icon-btn"
                      title="复制 Webhook URL"
                      onClick={() => copyText(`url:${src.id}`, endpoint)}
                    >
                      {copiedKey === `url:${src.id}` ? <Check size={13} /> : <Copy size={13} />}
                    </button>
                    <button
                      type="button"
                      className="icon-btn"
                      title="轮换 Token"
                      onClick={() => void handleRotate(src)}
                    >
                      <KeyRound size={13} />
                    </button>
                    <button
                      type="button"
                      className="icon-btn"
                      title="删除收件口"
                      onClick={() => void handleDelete(src)}
                    >
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>

                <div className="ingress-row-sub">
                  <code className="ingress-endpoint">{endpoint}</code>
                  <button
                    type="button"
                    className="ingress-copy-link"
                    onClick={() => copyText(`curl:${src.id}`, curlCmd)}
                  >
                    {copiedKey === `curl:${src.id}` ? "已复制 curl" : "复制 curl 示例"}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
