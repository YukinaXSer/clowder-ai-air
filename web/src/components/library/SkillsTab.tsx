import {
  FileText,
  FolderPlus,
  Plus,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import { useMemo, useState } from "react";
import {
  api,
  type LibrarySkill,
  type LibraryTargetInfo,
  type LibraryViewData,
} from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { AgentHandChips } from "../LibraryAgentIcons";
import { SearchField } from "../SearchField";
import { SelectField } from "../SelectField";
import type { LibraryNotice, RunLibraryMutation } from "./helpers";

interface SkillsTabProps {
  data: LibraryViewData;
  busy: boolean;
  setNotice: (notice: LibraryNotice | null) => void;
  runMutation: RunLibraryMutation;
}

interface SkillsToolbarProps {
  skillQuery: string;
  setSkillQuery: (val: string) => void;
  skillAgentFilter: string;
  setSkillAgentFilter: (val: string) => void;
  skillTargets: LibraryTargetInfo[];
  skillMode: LibraryViewData["skillMode"];
  busy: boolean;
  onToggleAdd: () => void;
  runMutation: RunLibraryMutation;
}

function SkillsToolbar({
  skillQuery,
  setSkillQuery,
  skillAgentFilter,
  setSkillAgentFilter,
  skillTargets,
  skillMode,
  busy,
  onToggleAdd,
  runMutation,
}: SkillsToolbarProps) {
  const { L } = useI18n();
  return (
    <div className="lib-toolbar">
      <div className="lib-toolbar-left">
        <SearchField
          variant="card"
          size="sm"
          className="lib-search"
          value={skillQuery}
          onChange={setSkillQuery}
          placeholder={L("筛选技能...", "Filter skills...")}
        />
        <SelectField
          variant="filter"
          defaultValue="all"
          ariaLabel={L("按 Agent 筛选", "Filter by agent")}
          value={skillAgentFilter}
          options={[
            { value: "all", label: L("全部 Agent", "All Agents") },
            ...skillTargets.map((t) => ({
              value: t.id,
              label: L(`已分配给 ${t.name}`, `Assigned to ${t.name}`),
            })),
          ]}
          onChange={setSkillAgentFilter}
        />
      </div>

      <div className="lib-toolbar-right">
        <div className="lib-tabs">
          <button
            type="button"
            className={`lib-tab${skillMode !== "copy" ? " is-active" : ""}`}
            disabled={busy}
            onClick={() =>
              void runMutation(() => api.setLibrarySkillMode("link"), L("已切换为软链分发", "Switched to symlink distribution"))
            }
          >
            {L("软链", "Symlink")}
          </button>
          <button
            type="button"
            className={`lib-tab${skillMode === "copy" ? " is-active" : ""}`}
            disabled={busy}
            onClick={() =>
              void runMutation(() => api.setLibrarySkillMode("copy"), L("已切换为复制分发", "Switched to copy distribution"))
            }
          >
            {L("复制", "Copy")}
          </button>
        </div>
        <button type="button" className="btn btn-sm" onClick={onToggleAdd}>
          <Plus size={13} />
          <span>{L("导入技能", "Import skill")}</span>
        </button>
      </div>
    </div>
  );
}

interface SkillImportCardProps {
  skillSource: string;
  setSkillSource: (val: string) => void;
  busy: boolean;
  onImported: () => void;
  runMutation: RunLibraryMutation;
}

function SkillImportCard({
  skillSource,
  setSkillSource,
  busy,
  onImported,
  runMutation,
}: SkillImportCardProps) {
  const { L } = useI18n();
  return (
    <div className="lib-card">
      <div className="lib-find-row">
        <input
          className="lib-find-input"
          autoFocus
          value={skillSource}
          onChange={(e) => setSkillSource(e.target.value)}
          placeholder={L("输入本地技能目录路径 或 GitHub 仓库（如 owner/repo）...", "Enter a local skill directory or GitHub repo (e.g. owner/repo)...")}
        />
        <button
          type="button"
          className="btn ghost btn-sm"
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
          <span>{L("选目录", "Browse")}</span>
        </button>
        <button
          type="button"
          className="btn primary btn-sm"
          disabled={busy || !skillSource.trim()}
          onClick={async () => {
            const res = await runMutation(
              () => api.importLibrarySkills(skillSource.trim(), [], true),
              L("技能导入并同步完成", "Skill imported and synced"),
            );
            if (res) onImported();
          }}
        >
          {L("导入", "Import")}
        </button>
      </div>
    </div>
  );
}

interface SkillRowProps {
  skill: LibrarySkill;
  skillTargets: LibraryTargetInfo[];
  busy: boolean;
  onPreview: (name: string) => void;
  runMutation: RunLibraryMutation;
}

function SkillRow({ skill: sk, skillTargets, busy, onPreview, runMutation }: SkillRowProps) {
  const { L } = useI18n();
  return (
    <div className="lib-row is-stacked lib-skill-row">
      <div className="lib-row-main">
        <span className="lib-glyph">
          <Sparkles size={13} />
        </span>
        <div className="lib-who">
          <div className="lib-name-line">
            <button
              type="button"
              className="lib-name-btn"
              title={sk.name}
              onClick={() => onPreview(sk.name)}
            >
              {sk.name}
            </button>
            {sk.source && <span className="lib-tag">{sk.source}</span>}
          </div>
          {sk.description && <div className="lib-sub is-clamp2">{sk.description}</div>}
        </div>

        <div className="lib-row-end">
          <div className="lib-rowacts">
            <button
              type="button"
              className="lib-icon-btn"
              title={L("查看 SKILL.md", "View SKILL.md")}
              aria-label={L(`查看 ${sk.name} 的 SKILL.md`, `View SKILL.md for ${sk.name}`)}
              onClick={() => onPreview(sk.name)}
            >
              <FileText size={13} />
            </button>
            <button
              type="button"
              className="lib-icon-btn is-danger"
              title={L("删除技能（自动备份）", "Delete skill (auto-backed up)")}
              aria-label={L(`删除技能 ${sk.name}`, `Delete skill ${sk.name}`)}
              disabled={busy}
              onClick={() =>
                void runMutation(
                  () => api.deleteLibrarySkill(sk.name),
                  L(`已删除技能「${sk.name}」`, `Deleted skill "${sk.name}"`),
                )
              }
            >
              <Trash2 size={13} />
            </button>
          </div>
        </div>
      </div>

      <div className="lib-row-foot">
        <AgentHandChips
          targets={skillTargets}
          selected={sk.agents}
          allAgents={Boolean(sk.allAgents)}
          disabled={busy}
          onChange={(next, all) =>
            void runMutation(() => api.setLibrarySkillAgents(sk.name, next, all))
          }
        />
      </div>
    </div>
  );
}

function SkillPreviewModal({
  preview,
  onClose,
}: {
  preview: { name: string; content: string } | null;
  onClose: () => void;
}) {
  if (!preview) return null;
  return (
    <div className="lib-modal-scrim" onClick={onClose}>
      <div className="lib-modal" onClick={(e) => e.stopPropagation()}>
        <div className="lib-modal-head">
          <span className="lib-modal-title">{preview.name} · SKILL.md</span>
          <button type="button" className="lib-icon-btn" onClick={onClose}>
            <X size={15} />
          </button>
        </div>
        <div className="lib-modal-body">
          <pre className="lib-pre">{preview.content}</pre>
        </div>
      </div>
    </div>
  );
}

export function SkillsTab({ data, busy, setNotice, runMutation }: SkillsTabProps) {
  const { L } = useI18n();
  const [skillQuery, setSkillQuery] = useState("");
  const [skillAgentFilter, setSkillAgentFilter] = useState<string>("all");
  const [addingSkill, setAddingSkill] = useState(false);
  const [skillSource, setSkillSource] = useState("");
  const [skillPreview, setSkillPreview] = useState<{ name: string; content: string } | null>(null);

  const skillTargets = useMemo(() => data.targets.filter((t) => t.canSkills), [data]);

  const filteredSkills = useMemo(() => {
    const q = skillQuery.trim().toLowerCase();
    return (data.skills ?? []).filter((sk) => {
      if (skillAgentFilter !== "all" && !sk.allAgents && !(sk.agents ?? []).includes(skillAgentFilter)) {
        return false;
      }
      if (!q) return true;
      return (sk.name ?? "").toLowerCase().includes(q) || (sk.description ?? "").toLowerCase().includes(q);
    });
  }, [data, skillQuery, skillAgentFilter]);

  const handlePreviewSkill = async (name: string) => {
    try {
      setSkillPreview(await api.getLibrarySkillContent(name));
    } catch {
      setNotice({ kind: "warn", text: L(`技能 ${name} 没有 SKILL.md`, `Skill ${name} has no SKILL.md`) });
    }
  };

  return (
    <>
      <p className="lib-intro">
        {L("统一存放与分发技能目录，点击下方图标可快速切换每个 Agent 的启用状态。", "Store and distribute skill directories in one place. Click agent icons below to toggle per-agent sync.")}
      </p>

      <SkillsToolbar
        skillQuery={skillQuery}
        setSkillQuery={setSkillQuery}
        skillAgentFilter={skillAgentFilter}
        setSkillAgentFilter={setSkillAgentFilter}
        skillTargets={skillTargets}
        skillMode={data.skillMode}
        busy={busy}
        onToggleAdd={() => setAddingSkill((v) => !v)}
        runMutation={runMutation}
      />

      {addingSkill && (
        <SkillImportCard
          skillSource={skillSource}
          setSkillSource={setSkillSource}
          busy={busy}
          onImported={() => {
            setSkillSource("");
            setAddingSkill(false);
          }}
          runMutation={runMutation}
        />
      )}

      {filteredSkills.length === 0 ? (
        <div className="lib-empty">
          <b>{data.skills.length === 0 ? L("还没有技能", "No skills yet") : L("没有匹配的技能", "No matching skills")}</b>
          <p>
            {data.skills.length === 0
              ? L("点击上方「导入技能」添加本地或 GitHub 技能，或直接从 Magpie 导入。", "Click \"Import skill\" above to add local or GitHub skills, or import from Magpie.")
              : L("换个关键词或清空 Agent 筛选试试。", "Try another keyword or clear the agent filter.")}
          </p>
        </div>
      ) : (
        <div className="lib-card">
          {filteredSkills.map((sk) => (
            <SkillRow
              key={sk.name}
              skill={sk}
              skillTargets={skillTargets}
              busy={busy}
              onPreview={(name) => void handlePreviewSkill(name)}
              runMutation={runMutation}
            />
          ))}
        </div>
      )}

      <SkillPreviewModal preview={skillPreview} onClose={() => setSkillPreview(null)} />
    </>
  );
}
