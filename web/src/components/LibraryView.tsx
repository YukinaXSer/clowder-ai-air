import {
  AlertTriangle,
  BookOpen,
  ChevronDown,
  ChevronRight,
  Download,
  FileText,
  FolderGit2,
  FolderPlus,
  Pencil,
  Plug,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  api,
  type LibraryDiscoveredMCP,
  type LibraryImportMagpieResult,
  type LibraryMCPServer,
  type LibraryProject,
  type LibraryTargetInfo,
  type LibraryViewData,
  type Project,
} from "../lib/api";

type LibraryTab = "instructions" | "skills" | "mcp" | "projects";

interface LibraryViewProps {
  workspaceProjects: Project[];
  onSummaryChange?: (count: number) => void;
}

function toggleInList(list: string[], id: string): string[] {
  return list.includes(id) ? list.filter((x) => x !== id) : [...list, id];
}

function parseKVLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const t = line.trim();
    if (!t || t.startsWith("#")) continue;
    const eq = t.indexOf("=");
    if (eq <= 0) continue;
    const k = t.slice(0, eq).trim();
    const v = t.slice(eq + 1).trim();
    if (k) out[k] = v;
  }
  return out;
}

function formatKVLines(map?: Record<string, string>): string {
  if (!map) return "";
  return Object.entries(map)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
}

function TargetChips({
  targets,
  selected,
  onChange,
  disabled = false,
  allMeansUnpicked = false,
  isAllUnpicked = false,
}: {
  targets: LibraryTargetInfo[];
  selected?: string[] | null;
  onChange: (next: string[], allSelected?: boolean) => void;
  disabled?: boolean;
  allMeansUnpicked?: boolean;
  isAllUnpicked?: boolean;
}) {
  const safeTargets = targets ?? [];
  const safeSelected = selected ?? [];
  const allIds = safeTargets.map((t) => t.id);
  const allOn = allMeansUnpicked
    ? isAllUnpicked || (allIds.length > 0 && allIds.every((id) => safeSelected.includes(id)))
    : allIds.length > 0 && allIds.every((id) => safeSelected.includes(id));

  return (
    <div className="lib-chips">
      {safeTargets.length > 1 && (
        <button
          type="button"
          disabled={disabled}
          className={`lib-chip is-all${allOn ? " is-on" : ""}`}
          onClick={() => {
            if (allOn) {
              onChange([], false);
            } else {
              onChange(allIds, true);
            }
          }}
        >
          全部
        </button>
      )}
      {safeTargets.map((t) => {
        const on = (allMeansUnpicked && isAllUnpicked) || safeSelected.includes(t.id);
        return (
          <button
            key={t.id}
            type="button"
            disabled={disabled}
            className={`lib-chip${on ? " is-on" : ""}`}
            title={
              t.overrideExists
                ? `${t.name} · 检测到 ${t.overridePath} 覆盖了主文件`
                : t.instructionsPath || t.mcpPath || t.skillsDir || t.name
            }
            onClick={() => {
              if (allMeansUnpicked && isAllUnpicked) {
                onChange(allIds.filter((x) => x !== t.id), false);
              } else {
                onChange(toggleInList(safeSelected, t.id), false);
              }
            }}
          >
            <span>{t.name}</span>
            {t.overrideExists && <span className="lib-chip-warn" />}
          </button>
        );
      })}
    </div>
  );
}

export function LibraryView({ workspaceProjects, onSummaryChange }: LibraryViewProps) {
  const [tab, setTab] = useState<LibraryTab>("instructions");
  const [data, setData] = useState<LibraryViewData | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "warn" | "err"; text: string } | null>(null);

  // Instructions state
  const [openSetId, setOpenSetId] = useState<string | null>("default");
  const [setDrafts, setSetDrafts] = useState<Record<string, { name: string; text: string }>>({});
  const [addingSet, setAddingSet] = useState(false);
  const [newSetName, setNewSetName] = useState("");
  const [newSetText, setNewSetText] = useState("");

  // Skills state
  const [skillQuery, setSkillQuery] = useState("");
  const [skillAgentFilter, setSkillAgentFilter] = useState<string>("all");
  const [addingSkill, setAddingSkill] = useState(false);
  const [skillSource, setSkillSource] = useState("");
  const [skillPreview, setSkillPreview] = useState<{ name: string; content: string } | null>(null);

  // MCP state
  const [mcpFormOpen, setMcpFormOpen] = useState(false);
  const [mcpEditingName, setMcpEditingName] = useState<string | null>(null);
  const [mcpName, setMcpName] = useState("");
  const [mcpTransport, setMcpTransport] = useState<"stdio" | "http" | "sse">("stdio");
  const [mcpCommand, setMcpCommand] = useState("");
  const [mcpArgsText, setMcpArgsText] = useState("");
  const [mcpURL, setMcpURL] = useState("");
  const [mcpEnvText, setMcpEnvText] = useState("");
  const [mcpHeadersText, setMcpHeadersText] = useState("");
  const [mcpNote, setMcpNote] = useState("");
  const [mcpLocal, setMcpLocal] = useState(false);
  const [mcpAgents, setMcpAgents] = useState<string[]>([]);

  // Projects state
  const [openProjectDir, setOpenProjectDir] = useState<string | null>(null);
  const [projPathInput, setProjPathInput] = useState("");
  const [projInstrDrafts, setProjInstrDrafts] = useState<Record<string, string>>({});

  // Magpie import modal
  const [magpieModal, setMagpieModal] = useState<{
    preview: LibraryImportMagpieResult | null;
    takeover: boolean;
  } | null>(null);

  const applyView = useCallback(
    (v: LibraryViewData) => {
      const normalized: LibraryViewData = {
        ...v,
        targets: v.targets ?? [],
        instrAgents: v.instrAgents ?? [],
        instrSets: (v.instrSets ?? []).map((s) => ({ ...s, agents: s.agents ?? [] })),
        mcp: (v.mcp ?? []).map((m) => ({ ...m, agents: m.agents ?? [] })),
        skills: (v.skills ?? []).map((sk) => ({ ...sk, agents: sk.agents ?? [] })),
        projects: (v.projects ?? []).map((p) => ({
          ...p,
          instrAgents: p.instrAgents ?? [],
          skills: p.skills ?? {},
          servers: p.servers ?? {},
        })),
      };
      setData(normalized);
      const total = normalized.instrSets.length + normalized.skills.length + normalized.mcp.length;
      onSummaryChange?.(total);
      setSetDrafts((prev) => {
        const next = { ...prev };
        for (const s of normalized.instrSets) {
          if (!(s.id in next)) {
            next[s.id] = { name: s.name, text: s.text };
          }
        }
        return next;
      });
      setProjInstrDrafts((prev) => {
        const next = { ...prev };
        for (const p of normalized.projects) {
          if (!(p.dir in next)) {
            next[p.dir] = p.instr;
          }
        }
        return next;
      });
    },
    [onSummaryChange],
  );

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const v = await api.getLibrary();
      applyView(v);
    } catch (e) {
      setNotice({ kind: "err", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setLoading(false);
    }
  }, [applyView]);

  useEffect(() => {
    void load();
  }, [load]);

  const runMutation = async (fn: () => Promise<{ sync?: { changed: number; problems?: { error: string }[] }; view: LibraryViewData }>, okText?: string) => {
    setBusy(true);
    setNotice(null);
    try {
      const res = await fn();
      applyView(res.view);
      const probCount = res.view.problems?.length ?? res.sync?.problems?.length ?? 0;
      if (probCount > 0) {
        setNotice({ kind: "warn", text: `已保存，但有 ${probCount} 项同步提示（详见下方）` });
      } else if (okText) {
        setNotice({ kind: "ok", text: okText });
      }
    } catch (e) {
      setNotice({ kind: "err", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const instrTargets = useMemo(() => (data?.targets ?? []).filter((t) => t.canInstructions), [data]);
  const mcpTargets = useMemo(() => (data?.targets ?? []).filter((t) => t.canMcp), [data]);
  const skillTargets = useMemo(() => (data?.targets ?? []).filter((t) => t.canSkills), [data]);
  const enabledInstrTargets = useMemo(
    () => instrTargets.filter((t) => (data?.instrAgents ?? []).includes(t.id)),
    [instrTargets, data],
  );

  const filteredSkills = useMemo(() => {
    if (!data) return [];
    const q = skillQuery.trim().toLowerCase();
    return (data.skills ?? []).filter((sk) => {
      if (skillAgentFilter !== "all" && !(sk.agents ?? []).includes(skillAgentFilter)) return false;
      if (!q) return true;
      return (sk.name ?? "").toLowerCase().includes(q) || (sk.description ?? "").toLowerCase().includes(q);
    });
  }, [data, skillQuery, skillAgentFilter]);

  const openNewMCPForm = (prefill?: LibraryDiscoveredMCP) => {
    if (prefill) {
      setMcpEditingName(null);
      setMcpName(prefill.name);
      setMcpTransport((prefill.transport === "http" || prefill.transport === "sse" ? prefill.transport : "stdio"));
      setMcpCommand(prefill.command ?? "");
      setMcpArgsText((prefill.args ?? []).join("\n"));
      setMcpURL(prefill.url ?? "");
      setMcpEnvText(formatKVLines(prefill.env));
      setMcpHeadersText(formatKVLines(prefill.headers));
      setMcpNote("");
      setMcpLocal(false);
      setMcpAgents([prefill.agentId]);
    } else {
      setMcpEditingName(null);
      setMcpName("");
      setMcpTransport("stdio");
      setMcpCommand("");
      setMcpArgsText("");
      setMcpURL("");
      setMcpEnvText("");
      setMcpHeadersText("");
      setMcpNote("");
      setMcpLocal(false);
      setMcpAgents(mcpTargets.map((t) => t.id));
    }
    setMcpFormOpen(true);
  };

  const openEditMCPForm = (srv: LibraryMCPServer) => {
    setMcpEditingName(srv.name);
    setMcpName(srv.name);
    setMcpTransport((srv.transport === "http" || srv.transport === "sse" ? srv.transport : "stdio"));
    setMcpCommand(srv.command ?? "");
    setMcpArgsText((srv.args ?? []).join("\n"));
    setMcpURL(srv.url ?? "");
    setMcpEnvText(formatKVLines(srv.env));
    setMcpHeadersText(formatKVLines(srv.headers));
    setMcpNote(srv.note ?? "");
    setMcpLocal(Boolean(srv.local));
    setMcpAgents(srv.agents ?? []);
    setMcpFormOpen(true);
  };

  const handleSaveMCP = async () => {
    const args = mcpArgsText
      .split("\n")
      .map((s) => s.trim())
      .filter(Boolean);
    const srv: LibraryMCPServer = {
      name: mcpName.trim(),
      transport: mcpTransport,
      command: mcpTransport === "stdio" ? mcpCommand.trim() : undefined,
      args: mcpTransport === "stdio" ? args : undefined,
      env: mcpTransport === "stdio" ? parseKVLines(mcpEnvText) : undefined,
      url: mcpTransport !== "stdio" ? mcpURL.trim() : undefined,
      headers: mcpTransport !== "stdio" ? parseKVLines(mcpHeadersText) : undefined,
      agents: mcpAgents,
      note: mcpNote.trim() || undefined,
      local: mcpLocal,
    };
    await runMutation(() => api.upsertLibraryMCP(srv), `已保存 MCP「${srv.name}」并同步`);
    setMcpFormOpen(false);
  };

  const handleOpenMagpieImport = async () => {
    setBusy(true);
    setNotice(null);
    try {
      const res = await api.importMagpieLibrary({ dryRun: true, takeover: false });
      setMagpieModal({ preview: res.result, takeover: true });
    } catch (e) {
      setNotice({ kind: "err", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const handleConfirmMagpieImport = async () => {
    if (!magpieModal) return;
    const takeover = magpieModal.takeover;
    setMagpieModal(null);
    setBusy(true);
    setNotice(null);
    try {
      const res = await api.importMagpieLibrary({ dryRun: false, takeover });
      applyView(res.view);
      // Refresh drafts from freshly imported sets
      const freshDrafts: Record<string, { name: string; text: string }> = {};
      for (const s of res.view.instrSets) {
        freshDrafts[s.id] = { name: s.name, text: s.text };
      }
      setSetDrafts(freshDrafts);
      setNotice({
        kind: (res.view.problems?.length ?? 0) > 0 ? "warn" : "ok",
        text: `已从 Magpie 导入：${res.result.setsImported} 套指令、${res.result.mcpImported} 个 MCP、${res.result.skillsImported} 个技能${takeover ? "，并完成接管同步" : ""}`,
      });
    } catch (e) {
      setNotice({ kind: "err", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const renderProjectCard = (p: LibraryProject) => {
    const isOpen = openProjectDir === p.dir;
    const projInstrTargets = (data?.targets ?? []).filter((t) => Boolean(t.projectInstr));
    const projSkillTargets = (data?.targets ?? []).filter((t) => Boolean(t.projectSkills));
    const projMcpTargets = (data?.targets ?? []).filter((t) => Boolean(t.projectMcp));
    const draftInstr = projInstrDrafts[p.dir] ?? p.instr;

    return (
      <div key={p.dir} className="lib-row">
        <div className="lib-row-top">
          <div className="lib-row-main">
            <div className="lib-row-title-line">
              <button
                type="button"
                className="lib-row-title-btn"
                onClick={() => setOpenProjectDir(isOpen ? null : p.dir)}
                style={{ display: "inline-flex", alignItems: "center", gap: 5 }}
              >
                {isOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                <FolderGit2 size={14} />
                <span>{p.name}</span>
              </button>
              {p.inGit && <span className="lib-tag is-green">.git/info/exclude 隔离</span>}
              {!p.exists && <span className="lib-tag is-amber">目录不存在</span>}
              <span className="lib-tag">
                指令 {p.instrAgents.length} · Skills {Object.keys(p.skills).length} · MCP {Object.keys(p.servers).length}
              </span>
            </div>
            <div className="lib-row-desc lib-mono">{p.dir}</div>
          </div>
          <div className="lib-row-actions">
            <button
              type="button"
              className="lib-btn is-ghost is-danger"
              title="移除项目配置并安全清理已写入文件"
              disabled={busy}
              onClick={() =>
                void runMutation(() => api.deleteLibraryProject(p.dir), `已清理并移除项目「${p.name}」`)
              }
            >
              <Trash2 size={13} />
            </button>
          </div>
        </div>

        {isOpen && (
          <div className="lib-project-body">
            {/* Project Instructions */}
            <div>
              <div className="lib-project-subhead">项目专属指令（安全写入仓库 AGENTS.md / CLAUDE.md 标记块）</div>
              <div style={{ marginBottom: 8 }}>
                <TargetChips
                  targets={projInstrTargets}
                  selected={p.instrAgents}
                  disabled={busy}
                  onChange={(next) =>
                    void runMutation(() => api.setLibraryProjectInstr(p.dir, draftInstr, next))
                  }
                />
              </div>
              <textarea
                className="lib-textarea"
                style={{ minHeight: 110 }}
                value={draftInstr}
                placeholder="写只适用于这个项目的规则（不会覆盖仓库原有 AGENTS.md / CLAUDE.md 内容）..."
                onChange={(e) =>
                  setProjInstrDrafts((prev) => ({ ...prev, [p.dir]: e.target.value }))
                }
              />
              <div style={{ display: "flex", justifyContent: "flex-end", marginTop: 6 }}>
                <button
                  type="button"
                  className="lib-btn is-primary"
                  disabled={busy}
                  onClick={() =>
                    void runMutation(
                      () => api.setLibraryProjectInstr(p.dir, draftInstr, p.instrAgents),
                      "已保存并同步项目指令",
                    )
                  }
                >
                  保存项目指令
                </button>
              </div>
            </div>

            {/* Project Skills */}
            <div>
              <div className="lib-project-subhead">项目专属 Skills</div>
              {data && data.skills.length > 0 ? (
                <div className="lib-list">
                  {data.skills.map((sk) => {
                    const assigned = p.skills[sk.name] ?? [];
                    return (
                      <div key={sk.name} className="lib-row" style={{ padding: "8px 0" }}>
                        <div className="lib-row-top">
                          <span className="lib-row-title" style={{ fontSize: 12.5 }}>{sk.name}</span>
                          <TargetChips
                            targets={projSkillTargets}
                            selected={assigned}
                            disabled={busy}
                            onChange={(next) =>
                              void runMutation(() => api.setLibraryProjectSkill(p.dir, sk.name, next))
                            }
                          />
                        </div>
                      </div>
                    );
                  })}
                </div>
              ) : (
                <div className="lib-section-sub">先在 Skills 页导入技能，即可按项目分发。</div>
              )}
            </div>

            {/* Project MCP */}
            <div>
              <div className="lib-project-subhead">项目专属 MCP 服务器</div>
              {data && data.mcp.length > 0 ? (
                <div className="lib-list">
                  {data.mcp.map((srv) => {
                    const assigned = p.servers[srv.name] ?? [];
                    return (
                      <div key={srv.name} className="lib-row" style={{ padding: "8px 0" }}>
                        <div className="lib-row-top">
                          <span className="lib-row-title" style={{ fontSize: 12.5 }}>{srv.name}</span>
                          <TargetChips
                            targets={projMcpTargets}
                            selected={assigned}
                            disabled={busy}
                            onChange={(next) =>
                              void runMutation(() => api.setLibraryProjectMCP(p.dir, srv.name, next))
                            }
                          />
                        </div>
                      </div>
                    );
                  })}
                </div>
              ) : (
                <div className="lib-section-sub">先在 MCP 页添加服务器，即可按项目分发。</div>
              )}
            </div>
          </div>
        )}
      </div>
    );
  };

  return (
    <div className="lib-island">
      <div className="lib-topbar">
        <div className="lib-topbar-left">
          <span className="lib-topbar-title">指令库</span>
          <div className="lib-tabs" role="tablist">
            <button
              type="button"
              role="tab"
              aria-selected={tab === "instructions"}
              className={`lib-tab${tab === "instructions" ? " is-active" : ""}`}
              onClick={() => setTab("instructions")}
            >
              <BookOpen size={13} />
              <span>指令集</span>
              {data && <span className="lib-tab-count">{data.instrSets.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "skills"}
              className={`lib-tab${tab === "skills" ? " is-active" : ""}`}
              onClick={() => setTab("skills")}
            >
              <Sparkles size={13} />
              <span>Skills</span>
              {data && <span className="lib-tab-count">{data.skills.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "mcp"}
              className={`lib-tab${tab === "mcp" ? " is-active" : ""}`}
              onClick={() => setTab("mcp")}
            >
              <Plug size={13} />
              <span>MCP</span>
              {data && <span className="lib-tab-count">{data.mcp.length}</span>}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "projects"}
              className={`lib-tab${tab === "projects" ? " is-active" : ""}`}
              onClick={() => setTab("projects")}
            >
              <FolderGit2 size={13} />
              <span>项目</span>
              {data && <span className="lib-tab-count">{data.projects.length}</span>}
            </button>
          </div>
        </div>

        <div className="lib-topbar-right">
          {data?.magpieDetected && (
            <button
              type="button"
              className="lib-btn"
              disabled={busy}
              onClick={() => void handleOpenMagpieImport()}
              title="从 ~/.config/magpie 导入指令集、MCP 与 Skills"
            >
              <Download size={13} />
              <span>从 Magpie 导入</span>
            </button>
          )}
          <button
            type="button"
            className="lib-btn is-primary"
            disabled={busy || loading}
            onClick={() => void runMutation(() => api.syncLibrary(), "全量同步完成")}
          >
            <RefreshCw size={13} className={busy ? "spin" : undefined} />
            <span>立即同步</span>
          </button>
        </div>
      </div>

      <div className="lib-body">
        <div className="lib-inner">
          {notice && (
            <div className={`lib-banner is-${notice.kind}`}>
              <span>{notice.text}</span>
              <button type="button" onClick={() => setNotice(null)} aria-label="关闭提示">
                <X size={13} />
              </button>
            </div>
          )}

          {data?.problems && data.problems.length > 0 && (
            <div className="lib-banner is-warn" style={{ flexDirection: "column" }}>
              <div style={{ display: "flex", alignItems: "center", gap: 6, fontWeight: 600 }}>
                <AlertTriangle size={14} />
                <span>同步提醒（{data.problems.length}）</span>
              </div>
              {data.problems.map((p, idx) => (
                <div key={idx} className="lib-mono" style={{ fontSize: 11.5 }}>
                  [{p.scope}/{p.kind}] {p.item ? `${p.item}: ` : ""}
                  {p.error}
                </div>
              ))}
            </div>
          )}

          {loading && !data ? (
            <div className="lib-empty">正在读取本机 Agent 与指令库...</div>
          ) : !data ? (
            <div className="lib-empty">无法加载指令库</div>
          ) : (
            <>
              {/* ============ TAB 1: INSTRUCTIONS ============ */}
              {tab === "instructions" && (
                <>
                  <div className="lib-section">
                    <div className="lib-section-head">
                      <div>
                        <div className="lib-section-title">生效 Agent（安全写回标记块，保留手写内容）</div>
                        <div className="lib-section-sub">
                          数据目录：<span className="lib-mono">{data.dir}</span>
                        </div>
                      </div>
                      <button
                        type="button"
                        className="lib-btn"
                        onClick={() => setAddingSet((v) => !v)}
                      >
                        <Plus size={13} />
                        <span>新建指令集</span>
                      </button>
                    </div>
                    <TargetChips
                      targets={instrTargets}
                      selected={data.instrAgents}
                      disabled={busy}
                      onChange={(next) =>
                        void runMutation(() => api.setLibraryInstrAgents(next), "已更新指令生效 Agent")
                      }
                    />
                  </div>

                  {addingSet && (
                    <div className="lib-inline-form">
                      <div className="lib-field">
                        <label>指令集名称（例如：人物画像、代码风格、安全红线）</label>
                        <input
                          className="lib-input"
                          value={newSetName}
                          onChange={(e) => setNewSetName(e.target.value)}
                          placeholder="输入名称..."
                        />
                      </div>
                      <div className="lib-field">
                        <label>Markdown 内容</label>
                        <textarea
                          className="lib-textarea"
                          style={{ minHeight: 130 }}
                          value={newSetText}
                          onChange={(e) => setNewSetText(e.target.value)}
                          placeholder="# 指令内容..."
                        />
                      </div>
                      <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
                        <button type="button" className="lib-btn" onClick={() => setAddingSet(false)}>
                          取消
                        </button>
                        <button
                          type="button"
                          className="lib-btn is-primary"
                          disabled={busy || !newSetName.trim()}
                          onClick={async () => {
                            await runMutation(
                              () =>
                                api.createLibraryInstrSet({
                                  name: newSetName.trim(),
                                  text: newSetText,
                                  on: true,
                                }),
                              `已创建指令集「${newSetName.trim()}」`,
                            );
                            setNewSetName("");
                            setNewSetText("");
                            setAddingSet(false);
                          }}
                        >
                          创建并同步
                        </button>
                      </div>
                    </div>
                  )}

                  <div className="lib-list">
                    {data.instrSets.map((s) => {
                      const isOpen = openSetId === s.id;
                      const draft = setDrafts[s.id] ?? { name: s.name, text: s.text };
                      const dirty = draft.text !== s.text || draft.name !== s.name;
                      return (
                        <div key={s.id} className="lib-row">
                          <div className="lib-row-top">
                            <div className="lib-row-main">
                              <div className="lib-row-title-line">
                                <button
                                  type="button"
                                  className="lib-row-title-btn"
                                  onClick={() => setOpenSetId(isOpen ? null : s.id)}
                                  style={{ display: "inline-flex", alignItems: "center", gap: 5 }}
                                >
                                  {isOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                                  <span>{s.name || "默认全局指令"}</span>
                                </button>
                                <span className="lib-tag">{s.lines} 行</span>
                                {s.id === "default" && <span className="lib-tag">主指令</span>}
                                {dirty && <span className="lib-tag is-amber">未保存</span>}
                              </div>
                            </div>

                            <div className="lib-row-actions">
                              <button
                                type="button"
                                role="switch"
                                aria-checked={s.on}
                                aria-label={`切换 ${s.name}`}
                                className={`lib-switch${s.on ? " is-on" : ""}`}
                                disabled={busy}
                                onClick={() =>
                                  void runMutation(() =>
                                    api.updateLibraryInstrSet(s.id, { on: !s.on }),
                                  )
                                }
                              />
                              {s.id !== "default" && (
                                <button
                                  type="button"
                                  className="lib-btn is-ghost is-danger"
                                  title="删除指令集"
                                  disabled={busy}
                                  onClick={() =>
                                    void runMutation(
                                      () => api.deleteLibraryInstrSet(s.id),
                                      `已删除指令集「${s.name}」`,
                                    )
                                  }
                                >
                                  <Trash2 size={13} />
                                </button>
                              )}
                            </div>
                          </div>

                          {s.on && enabledInstrTargets.length > 0 && (
                            <TargetChips
                              targets={enabledInstrTargets}
                              selected={s.agents ?? []}
                              allMeansUnpicked
                              isAllUnpicked={!s.picked && (s.agents ?? []).length === 0}
                              disabled={busy}
                              onChange={(next, allSelected) =>
                                void runMutation(() =>
                                  api.updateLibraryInstrSet(s.id, {
                                    agents: allSelected ? [] : next,
                                    picked: !allSelected,
                                  }),
                                )
                              }
                            />
                          )}

                          {isOpen && (
                            <div className="lib-editor-box">
                              {s.id !== "default" && (
                                <input
                                  className="lib-input"
                                  value={draft.name}
                                  onChange={(e) =>
                                    setSetDrafts((prev) => ({
                                      ...prev,
                                      [s.id]: { ...draft, name: e.target.value },
                                    }))
                                  }
                                  placeholder="指令集名称"
                                />
                              )}
                              <textarea
                                className="lib-textarea"
                                value={draft.text}
                                onChange={(e) =>
                                  setSetDrafts((prev) => ({
                                    ...prev,
                                    [s.id]: { ...draft, text: e.target.value },
                                  }))
                                }
                                placeholder="编写全局或角色 Markdown 指令..."
                              />
                              <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                                <span className="lib-section-sub">
                                  保存后自动写回所有勾选 Agent 的标记块
                                </span>
                                <div style={{ display: "flex", gap: 8 }}>
                                  {dirty && (
                                    <button
                                      type="button"
                                      className="lib-btn"
                                      onClick={() =>
                                        setSetDrafts((prev) => ({
                                          ...prev,
                                          [s.id]: { name: s.name, text: s.text },
                                        }))
                                      }
                                    >
                                      放弃修改
                                    </button>
                                  )}
                                  <button
                                    type="button"
                                    className="lib-btn is-primary"
                                    disabled={busy || !dirty}
                                    onClick={() =>
                                      void runMutation(
                                        () =>
                                          api.updateLibraryInstrSet(s.id, {
                                            name: draft.name,
                                            text: draft.text,
                                          }),
                                        `已保存「${draft.name}」并同步`,
                                      )
                                    }
                                  >
                                    保存并同步
                                  </button>
                                </div>
                              </div>
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </>
              )}

              {/* ============ TAB 2: SKILLS ============ */}
              {tab === "skills" && (
                <>
                  <div className="lib-toolbar">
                    <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                      <div className="works-search" style={{ width: 220 }}>
                        <Search size={13} />
                        <input
                          value={skillQuery}
                          onChange={(e) => setSkillQuery(e.target.value)}
                          placeholder="筛选技能..."
                        />
                        {skillQuery && (
                          <button type="button" onClick={() => setSkillQuery("")}>
                            <X size={12} />
                          </button>
                        )}
                      </div>
                      <select
                        className="lib-input"
                        style={{ height: 30 }}
                        value={skillAgentFilter}
                        onChange={(e) => setSkillAgentFilter(e.target.value)}
                      >
                        <option value="all">全部 Agent</option>
                        {skillTargets.map((t) => (
                          <option key={t.id} value={t.id}>
                            已分配给 {t.name}
                          </option>
                        ))}
                      </select>
                    </div>

                    <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                      <div className="lib-tabs">
                        <button
                          type="button"
                          className={`lib-tab${data.skillMode !== "copy" ? " is-active" : ""}`}
                          disabled={busy}
                          onClick={() =>
                            void runMutation(() => api.setLibrarySkillMode("link"), "已切换为软链分发")
                          }
                        >
                          软链
                        </button>
                        <button
                          type="button"
                          className={`lib-tab${data.skillMode === "copy" ? " is-active" : ""}`}
                          disabled={busy}
                          onClick={() =>
                            void runMutation(() => api.setLibrarySkillMode("copy"), "已切换为复制分发")
                          }
                        >
                          复制
                        </button>
                      </div>
                      <button
                        type="button"
                        className="lib-btn"
                        onClick={() => setAddingSkill((v) => !v)}
                      >
                        <Plus size={13} />
                        <span>导入技能</span>
                      </button>
                    </div>
                  </div>

                  {addingSkill && (
                    <div className="lib-inline-form">
                      <div className="lib-field">
                        <label>本地技能目录路径 或 GitHub 仓库（如 owner/repo 或 git URL）</label>
                        <div style={{ display: "flex", gap: 8 }}>
                          <input
                            className="lib-input"
                            style={{ flex: 1 }}
                            value={skillSource}
                            onChange={(e) => setSkillSource(e.target.value)}
                            placeholder="/path/to/my-skill 或 owner/repo"
                          />
                          <button
                            type="button"
                            className="lib-btn"
                            onClick={async () => {
                              try {
                                const r = await api.pickFolder();
                                if (r.path) setSkillSource(r.path);
                              } catch {
                                // user cancelled
                              }
                            }}
                          >
                            <FolderPlus size={13} />
                            <span>选目录</span>
                          </button>
                          <button
                            type="button"
                            className="lib-btn is-primary"
                            disabled={busy || !skillSource.trim()}
                            onClick={async () => {
                              await runMutation(
                                () =>
                                  api.importLibrarySkills(
                                    skillSource.trim(),
                                    skillTargets.map((t) => t.id),
                                  ),
                                "技能导入并同步完成",
                              );
                              setSkillSource("");
                              setAddingSkill(false);
                            }}
                          >
                            导入
                          </button>
                        </div>
                      </div>
                    </div>
                  )}

                  {filteredSkills.length === 0 ? (
                    <div className="lib-empty">
                      {data.skills.length === 0
                        ? "还没有技能，点击上方「导入技能」或「从 Magpie 导入」。"
                        : "没有匹配的技能。"}
                    </div>
                  ) : (
                    <div className="lib-list">
                      {filteredSkills.map((sk) => (
                        <div key={sk.name} className="lib-row">
                          <div className="lib-row-top">
                            <div className="lib-row-main">
                              <div className="lib-row-title-line">
                                <button
                                  type="button"
                                  className="lib-row-title-btn"
                                  onClick={async () => {
                                    try {
                                      const res = await api.getLibrarySkillContent(sk.name);
                                      setSkillPreview(res);
                                    } catch {
                                      setNotice({ kind: "warn", text: `技能 ${sk.name} 没有 SKILL.md` });
                                    }
                                  }}
                                >
                                  {sk.name}
                                </button>
                                {sk.source && <span className="lib-tag">{sk.source}</span>}
                              </div>
                              {sk.description && <div className="lib-row-desc">{sk.description}</div>}
                            </div>
                            <div className="lib-row-actions">
                              <button
                                type="button"
                                className="lib-btn is-ghost"
                                title="查看 SKILL.md"
                                onClick={async () => {
                                  try {
                                    setSkillPreview(await api.getLibrarySkillContent(sk.name));
                                  } catch {
                                    setNotice({ kind: "warn", text: `技能 ${sk.name} 没有 SKILL.md` });
                                  }
                                }}
                              >
                                <FileText size={13} />
                              </button>
                              <button
                                type="button"
                                className="lib-btn is-ghost is-danger"
                                title="删除技能（自动备份）"
                                disabled={busy}
                                onClick={() =>
                                  void runMutation(
                                    () => api.deleteLibrarySkill(sk.name),
                                    `已删除技能「${sk.name}」`,
                                  )
                                }
                              >
                                <Trash2 size={13} />
                              </button>
                            </div>
                          </div>
                          <TargetChips
                            targets={skillTargets}
                            selected={sk.agents}
                            disabled={busy}
                            onChange={(next) =>
                              void runMutation(() => api.setLibrarySkillAgents(sk.name, next))
                            }
                          />
                        </div>
                      ))}
                    </div>
                  )}
                </>
              )}

              {/* ============ TAB 3: MCP SERVERS ============ */}
              {tab === "mcp" && (
                <>
                  <div className="lib-section-head">
                    <div>
                      <div className="lib-section-title">MCP 服务器（按 Agent 原生格式安全写回，不碰自有配置）</div>
                      <div className="lib-section-sub">
                        支持 Claude JSON、Codex/Grok TOML、DSH YAML Patch、Antigravity / Gemini / Devin / Pi / ZCode
                      </div>
                    </div>
                    <button type="button" className="lib-btn" onClick={() => openNewMCPForm()}>
                      <Plus size={13} />
                      <span>添加 MCP</span>
                    </button>
                  </div>

                  {mcpFormOpen && (
                    <div className="lib-inline-form">
                      <div className="lib-section-title">
                        {mcpEditingName ? `编辑 MCP：${mcpEditingName}` : "添加 MCP 服务器"}
                      </div>
                      <div className="lib-form-grid">
                        <div className="lib-field">
                          <label>名称</label>
                          <input
                            className="lib-input"
                            value={mcpName}
                            disabled={Boolean(mcpEditingName)}
                            onChange={(e) => setMcpName(e.target.value)}
                            placeholder="例如：chrome-devtools"
                          />
                        </div>
                        <div className="lib-field">
                          <label>传输方式</label>
                          <select
                            className="lib-input"
                            value={mcpTransport}
                            onChange={(e) => setMcpTransport(e.target.value as "stdio" | "http" | "sse")}
                          >
                            <option value="stdio">stdio（本地命令）</option>
                            <option value="http">http（Streamable HTTP）</option>
                            <option value="sse">sse（SSE）</option>
                          </select>
                        </div>

                        {mcpTransport === "stdio" ? (
                          <>
                            <div className="lib-field is-full">
                              <label>命令（command）</label>
                              <input
                                className="lib-input"
                                value={mcpCommand}
                                onChange={(e) => setMcpCommand(e.target.value)}
                                placeholder="npx 或 /usr/local/bin/obscura"
                              />
                            </div>
                            <div className="lib-field">
                              <label>参数（每行一个 arg）</label>
                              <textarea
                                className="lib-textarea"
                                style={{ minHeight: 80 }}
                                value={mcpArgsText}
                                onChange={(e) => setMcpArgsText(e.target.value)}
                                placeholder={"-y\nchrome-devtools-mcp@latest"}
                              />
                            </div>
                            <div className="lib-field">
                              <label>环境变量（每行 KEY=VALUE）</label>
                              <textarea
                                className="lib-textarea"
                                style={{ minHeight: 80 }}
                                value={mcpEnvText}
                                onChange={(e) => setMcpEnvText(e.target.value)}
                                placeholder={"DO_NOT_TRACK=1\nAPI_KEY=${API_KEY}"}
                              />
                            </div>
                          </>
                        ) : (
                          <>
                            <div className="lib-field is-full">
                              <label>服务器 URL</label>
                              <input
                                className="lib-input"
                                value={mcpURL}
                                onChange={(e) => setMcpURL(e.target.value)}
                                placeholder="https://example.com/mcp"
                              />
                            </div>
                            <div className="lib-field is-full">
                              <label>请求头（每行 KEY=VALUE）</label>
                              <textarea
                                className="lib-textarea"
                                style={{ minHeight: 72 }}
                                value={mcpHeadersText}
                                onChange={(e) => setMcpHeadersText(e.target.value)}
                                placeholder="Authorization=Bearer ${TOKEN}"
                              />
                            </div>
                          </>
                        )}

                        <div className="lib-field is-full">
                          <label>备注（可选）</label>
                          <input
                            className="lib-input"
                            value={mcpNote}
                            onChange={(e) => setMcpNote(e.target.value)}
                            placeholder="说明这个 MCP 用来做什么..."
                          />
                        </div>

                        <div className="lib-field is-full">
                          <label>分发给哪些 Agent</label>
                          <TargetChips
                            targets={mcpTargets}
                            selected={mcpAgents}
                            onChange={(next) => setMcpAgents(next)}
                          />
                        </div>
                      </div>

                      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                        <label style={{ display: "inline-flex", alignItems: "center", gap: 6, fontSize: 12 }}>
                          <input
                            type="checkbox"
                            checked={mcpLocal}
                            onChange={(e) => setMcpLocal(e.target.checked)}
                          />
                          仅本机有效（local）
                        </label>
                        <div style={{ display: "flex", gap: 8 }}>
                          <button type="button" className="lib-btn" onClick={() => setMcpFormOpen(false)}>
                            取消
                          </button>
                          <button
                            type="button"
                            className="lib-btn is-primary"
                            disabled={busy || !mcpName.trim()}
                            onClick={() => void handleSaveMCP()}
                          >
                            保存并同步
                          </button>
                        </div>
                      </div>
                    </div>
                  )}

                  {data.mcp.length === 0 ? (
                    <div className="lib-empty">还没有 MCP 服务器，点击「添加 MCP」或「从 Magpie 导入」。</div>
                  ) : (
                    <div className="lib-list">
                      {data.mcp.map((srv) => {
                        const summary =
                          srv.transport === "http" || srv.transport === "sse"
                            ? srv.url
                            : [srv.command, ...(srv.args ?? [])].filter(Boolean).join(" ");
                        return (
                          <div key={srv.name} className="lib-row" style={{ opacity: srv.disabled ? 0.55 : 1 }}>
                            <div className="lib-row-top">
                              <div className="lib-row-main">
                                <div className="lib-row-title-line">
                                  <span className="lib-row-title">{srv.name}</span>
                                  <span className="lib-tag">{srv.transport}</span>
                                  {srv.local && <span className="lib-tag">本机</span>}
                                  {srv.disabled && <span className="lib-tag is-amber">已停用</span>}
                                </div>
                                <div className="lib-row-desc lib-mono">{summary}</div>
                                {srv.note && <div className="lib-row-desc">{srv.note}</div>}
                              </div>
                              <div className="lib-row-actions">
                                <button
                                  type="button"
                                  role="switch"
                                  aria-checked={!srv.disabled}
                                  className={`lib-switch${!srv.disabled ? " is-on" : ""}`}
                                  disabled={busy}
                                  onClick={() =>
                                    void runMutation(() => api.toggleLibraryMCP(srv.name, Boolean(srv.disabled)))
                                  }
                                />
                                <button
                                  type="button"
                                  className="lib-btn is-ghost"
                                  title="编辑"
                                  onClick={() => openEditMCPForm(srv)}
                                >
                                  <Pencil size={13} />
                                </button>
                                <button
                                  type="button"
                                  className="lib-btn is-ghost is-danger"
                                  title="删除并从已分配 Agent 撤回"
                                  disabled={busy}
                                  onClick={() =>
                                    void runMutation(
                                      () => api.deleteLibraryMCP(srv.name),
                                      `已删除 MCP「${srv.name}」`,
                                    )
                                  }
                                >
                                  <Trash2 size={13} />
                                </button>
                              </div>
                            </div>
                            {!srv.disabled && (
                              <TargetChips
                                targets={mcpTargets}
                                selected={srv.agents}
                                disabled={busy}
                                onChange={(next) =>
                                  void runMutation(() => api.setLibraryMCPAgents(srv.name, next))
                                }
                              />
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {data.discoveredMcp && data.discoveredMcp.length > 0 && (
                    <div className="lib-section" style={{ marginTop: 10 }}>
                      <div className="lib-section-title">在本机 Agent 中发现（未入库，猫咖绝不主动修改）</div>
                      <div className="lib-list">
                        {data.discoveredMcp.map((d) => (
                          <div key={`${d.agentId}-${d.name}`} className="lib-row">
                            <div className="lib-row-top">
                              <div className="lib-row-main">
                                <div className="lib-row-title-line">
                                  <span className="lib-row-title">{d.name}</span>
                                  <span className="lib-tag">{d.agentName}</span>
                                  <span className="lib-tag">{d.transport}</span>
                                </div>
                                <div className="lib-row-desc lib-mono">
                                  {d.url || [d.command, ...(d.args ?? [])].filter(Boolean).join(" ")}
                                </div>
                              </div>
                              <button
                                type="button"
                                className="lib-btn"
                                onClick={() => openNewMCPForm(d)}
                              >
                                <Plus size={12} />
                                <span>收入库中</span>
                              </button>
                            </div>
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                </>
              )}

              {/* ============ TAB 4: PROJECTS ============ */}
              {tab === "projects" && (
                <>
                  <div className="lib-section">
                    <div className="lib-section-head">
                      <div>
                        <div className="lib-section-title">项目级配置（指令 · Skills · MCP）</div>
                        <div className="lib-section-sub">
                          猫咖新建的项目级文件与链接自动写入 <span className="lib-mono">.git/info/exclude</span>，绝不污染项目 Git 历史。
                        </div>
                      </div>
                    </div>

                    <div style={{ display: "flex", gap: 8 }}>
                      <input
                        className="lib-input"
                        style={{ flex: 1 }}
                        value={projPathInput}
                        onChange={(e) => setProjPathInput(e.target.value)}
                        placeholder="输入本机项目绝对路径..."
                      />
                      <button
                        type="button"
                        className="lib-btn"
                        onClick={async () => {
                          try {
                            const r = await api.pickFolder();
                            if (r.path) setProjPathInput(r.path);
                          } catch {
                            // user cancelled
                          }
                        }}
                      >
                        <FolderPlus size={13} />
                        <span>选目录</span>
                      </button>
                      <button
                        type="button"
                        className="lib-btn is-primary"
                        disabled={busy || !projPathInput.trim()}
                        onClick={async () => {
                          const dir = projPathInput.trim();
                          await runMutation(() => api.addLibraryProject(dir), "已添加项目");
                          setOpenProjectDir(dir);
                          setProjPathInput("");
                        }}
                      >
                        添加项目
                      </button>
                    </div>

                    {/* Quick-add from Clowder workspace projects */}
                    {workspaceProjects.length > 0 && (
                      <div className="lib-chips">
                        <span className="lib-section-sub" style={{ marginRight: 4 }}>
                          从猫咖项目快选：
                        </span>
                        {workspaceProjects
                          .filter((wp) => !data.projects.some((lp) => lp.dir === wp.path))
                          .map((wp) => (
                            <button
                              key={wp.id}
                              type="button"
                              className="lib-chip"
                              disabled={busy}
                              onClick={async () => {
                                await runMutation(
                                  () => api.addLibraryProject(wp.path),
                                  `已加入项目「${wp.name}」`,
                                );
                                setOpenProjectDir(wp.path);
                              }}
                            >
                              <Plus size={11} />
                              <span>{wp.name}</span>
                            </button>
                          ))}
                      </div>
                    )}
                  </div>

                  {data.projects.length === 0 ? (
                    <div className="lib-empty">还没有配置项目级覆盖。可从上方快选猫咖项目或添加任意本机目录。</div>
                  ) : (
                    <div className="lib-list">{data.projects.map(renderProjectCard)}</div>
                  )}
                </>
              )}
            </>
          )}
        </div>
      </div>

      {/* Skill SKILL.md Preview Modal */}
      {skillPreview && (
        <div className="lib-modal-scrim" onClick={() => setSkillPreview(null)}>
          <div className="lib-modal" onClick={(e) => e.stopPropagation()}>
            <div className="lib-modal-head">
              <span className="lib-modal-title">{skillPreview.name} · SKILL.md</span>
              <button type="button" className="lib-btn is-ghost" onClick={() => setSkillPreview(null)}>
                <X size={15} />
              </button>
            </div>
            <div className="lib-modal-body">
              <pre className="lib-pre">{skillPreview.content}</pre>
            </div>
          </div>
        </div>
      )}

      {/* Magpie Import & Takeover Confirmation Modal */}
      {magpieModal && (
        <div className="lib-modal-scrim" onClick={() => setMagpieModal(null)}>
          <div className="lib-modal" style={{ width: "min(500px, 100%)" }} onClick={(e) => e.stopPropagation()}>
            <div className="lib-modal-head">
              <span className="lib-modal-title">从 Magpie 导入并接管指令库</span>
              <button type="button" className="lib-btn is-ghost" onClick={() => setMagpieModal(null)}>
                <X size={15} />
              </button>
            </div>
            <div className="lib-modal-body" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
              <div style={{ fontSize: 13 }}>
                已扫描 <span className="lib-mono">{magpieModal.preview?.sourceDir}</span>：
              </div>
              <div className="lib-inline-form" style={{ gap: 6, fontSize: 12.5 }}>
                <div>• 指令集：{magpieModal.preview?.setsImported ?? 0} 套</div>
                <div>• MCP 服务器：{magpieModal.preview?.mcpImported ?? 0} 个</div>
                <div>• Skills：{magpieModal.preview?.skillsImported ?? 0} 个</div>
                <div>• 项目配置：{magpieModal.preview?.projectsImported ?? 0} 个</div>
              </div>
              <label style={{ display: "flex", alignItems: "flex-start", gap: 8, fontSize: 12.5 }}>
                <input
                  type="checkbox"
                  checked={magpieModal.takeover}
                  onChange={(e) =>
                    setMagpieModal((prev) => (prev ? { ...prev, takeover: e.target.checked } : null))
                  }
                />
                <span>
                  导入后立即执行一次接管同步（原地替换旧的 Magpie 标记块与软链，保留各 Agent 自有配置，修改前自动备份）
                </span>
              </label>
            </div>
            <div className="lib-modal-foot">
              <button type="button" className="lib-btn" onClick={() => setMagpieModal(null)}>
                取消
              </button>
              <button
                type="button"
                className="lib-btn is-primary"
                onClick={() => void handleConfirmMagpieImport()}
              >
                确认导入
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
