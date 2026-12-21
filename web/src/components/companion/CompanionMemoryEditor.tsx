import { ChevronLeft, ExternalLink, Trash2 } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { Agent, CompanionMemory } from "../../lib/api";
import type { api } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { NumberField } from "../../ui/NumberField";
import {
  ALL_TOKEN,
  CompanionAvatarPicker,
  formatRelativeTime,
  getMemoryMaxCharsPresets,
  resolveVisibleIds,
} from "./companionUtils";

interface CompanionMemoryEditorProps {
  memory: CompanionMemory;
  agents: Agent[];
  mainAgent?: Agent;
  onBack: () => void;
  onPatchMemory: (
    id: string,
    patch: Parameters<typeof api.updateCompanionMemory>[1],
  ) => Promise<void>;
  onToggleMemoryAgent: (mem: CompanionMemory, agentId: string) => Promise<void>;
  onDeleteMemory: (id: string) => Promise<void>;
}

function CompanionMemoryVisibilitySection({
  memory,
  agents,
  mainAgent,
  onPatchMemory,
  onToggleMemoryAgent,
}: {
  memory: CompanionMemory;
  agents: Agent[];
  mainAgent?: Agent;
  onPatchMemory: CompanionMemoryEditorProps["onPatchMemory"];
  onToggleMemoryAgent: CompanionMemoryEditorProps["onToggleMemoryAgent"];
}) {
  const { L } = useI18n();
  return (
    <div>
      <div className="comp-field-label">
        <span>{L("哪些猫可见", "Visible to")}</span>
        <div style={{ display: "flex", gap: 4 }}>
          <button
            type="button"
            className="comp-tiny-btn"
            onClick={() => void onPatchMemory(memory.id, { visibleAgents: [ALL_TOKEN] })}
          >
            {L("全猫", "All")}
          </button>
          {mainAgent && (
            <button
              type="button"
              className="comp-tiny-btn"
              onClick={() => void onPatchMemory(memory.id, { visibleAgents: [mainAgent.id] })}
            >
              {L("仅主猫", "Main Cat only")}
            </button>
          )}
        </div>
      </div>
      <CompanionAvatarPicker
        agents={agents}
        selectedIds={resolveVisibleIds(memory, agents)}
        onToggle={(aid) => void onToggleMemoryAgent(memory, aid)}
      />
    </div>
  );
}

function CompanionMemoryContentSection({
  memory,
  draftContent,
  draftMaxChars,
  onDraftContentChange,
  onPatchMemory,
}: {
  memory: CompanionMemory;
  draftContent: string;
  draftMaxChars: number;
  onDraftContentChange: (next: string) => void;
  onPatchMemory: CompanionMemoryEditorProps["onPatchMemory"];
}) {
  const { L } = useI18n();
  const charCount = Array.from(draftContent).length;
  const pct = Math.min(100, Math.round((charCount / Math.max(1, draftMaxChars)) * 100));

  return (
    <div>
      <div className="comp-field-label">
        <span>{L("记忆内容", "Memory content")}</span>
        <span className="comp-char-stat">
          {L(`${charCount} / ${draftMaxChars} 字`, `${charCount} / ${draftMaxChars} chars`)}
        </span>
      </div>
      <textarea
        className="comp-textarea"
        value={draftContent}
        placeholder={L(
          "暂无记录，等聊天中自然浮现",
          "No notes yet — will fill in naturally as you chat",
        )}
        onChange={(e) => onDraftContentChange(e.target.value)}
        onBlur={() => {
          if (draftContent !== memory.content) {
            void onPatchMemory(memory.id, { content: draftContent });
          }
        }}
      />
      <div className="comp-prog-track">
        <div className="comp-prog-fill" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

function CompanionMemoryToggles({
  memory,
  onPatchMemory,
}: {
  memory: CompanionMemory;
  onPatchMemory: CompanionMemoryEditorProps["onPatchMemory"];
}) {
  const { L } = useI18n();
  return (
    <div className="comp-inset-group">
      <div className="comp-inset-row">
        <div className="comp-inset-text">
          <span className="comp-inset-title">
            {L("允许主猫自动更新", "Allow Main Cat auto-updates")}
          </span>
          <span className="comp-inset-sub">
            {L(
              "关闭后仅手动编辑，主猫只读不改",
              "Manual edits only when off; Main Cat reads without modifying",
            )}
          </span>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={memory.autoUpdate}
          className={`toggle-switch${memory.autoUpdate ? " is-on" : ""}`}
          onClick={() => void onPatchMemory(memory.id, { autoUpdate: !memory.autoUpdate })}
        />
      </div>
      <div className="comp-inset-row">
        <div className="comp-inset-text">
          <span className="comp-inset-title">{L("同步到外部 CLI", "Sync to external CLIs")}</span>
          <span className="comp-inset-sub">
            {L("经资源库同步给本机终端 CLI", "Syncs to local terminal CLIs via Library")}
          </span>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={memory.syncCli}
          className={`toggle-switch${memory.syncCli ? " is-on" : ""}`}
          onClick={() => void onPatchMemory(memory.id, { syncCli: !memory.syncCli })}
        />
      </div>
    </div>
  );
}

function CompanionMemoryPromptSection({
  memory,
  draftPrompt,
  draftMaxChars,
  presets,
  onPromptChange,
  onMaxCharsChange,
  onPatchMemory,
}: {
  memory: CompanionMemory;
  draftPrompt: string;
  draftMaxChars: number;
  presets: ReturnType<typeof getMemoryMaxCharsPresets>;
  onPromptChange: (next: string) => void;
  onMaxCharsChange: (next: number) => void;
  onPatchMemory: CompanionMemoryEditorProps["onPatchMemory"];
}) {
  const { L } = useI18n();
  return (
    <div>
      <div className="comp-field-label">
        <span>{L("整理要求", "Organize prompt")}</span>
        <span>{L("字数上限", "Character limit")}</span>
      </div>
      <div style={{ display: "flex", gap: 7 }}>
        <input
          className="comp-input"
          style={{ flex: 1 }}
          value={draftPrompt}
          onChange={(e) => onPromptChange(e.target.value)}
          onBlur={() => {
            if (draftPrompt !== memory.prompt) {
              void onPatchMemory(memory.id, { prompt: draftPrompt });
            }
          }}
        />
        <NumberField
          value={draftMaxChars}
          min={60}
          max={1200}
          step={20}
          unit={L("字", "chars")}
          variant="card"
          popTitle={L("常用字数上限", "Common length limits")}
          rangeHint={L("60 – 1200 字", "60 – 1200 chars")}
          presets={presets}
          slider={{ min: 60, max: 800, step: 20 }}
          ariaLabel={L("字数上限", "Character limit")}
          onChange={onMaxCharsChange}
          onCommit={(next) => {
            if (next !== memory.maxChars) {
              void onPatchMemory(memory.id, { maxChars: next });
            }
          }}
        />
      </div>
    </div>
  );
}

function CompanionMemoryHeader({
  memory,
  onBack,
  onClear,
  onDelete,
}: {
  memory: CompanionMemory;
  onBack: () => void;
  onClear: () => void;
  onDelete: () => void;
}) {
  const { L } = useI18n();
  return (
    <div className="comp-sub-head">
      <button type="button" className="comp-back-btn" onClick={onBack}>
        <ChevronLeft size={15} />
        <span>{L(`记忆 / ${memory.title}`, `Living Memory / ${memory.title}`)}</span>
      </button>
      <div style={{ display: "flex", gap: 2 }}>
        <button type="button" className="comp-tiny-btn" onClick={onClear}>
          {L("清空", "Clear")}
        </button>
        <button
          type="button"
          className="comp-tiny-btn is-danger"
          title={L("删除这条记忆", "Delete this memory")}
          aria-label={L("删除这条记忆", "Delete this memory")}
          onClick={onDelete}
        >
          <Trash2 size={13} />
        </button>
      </div>
    </div>
  );
}

export function CompanionMemoryEditor({
  memory,
  agents,
  mainAgent,
  onBack,
  onPatchMemory,
  onToggleMemoryAgent,
  onDeleteMemory,
}: CompanionMemoryEditorProps) {
  const { L, resolvedLocale } = useI18n();
  const memoryMaxCharsPresets = useMemo(() => getMemoryMaxCharsPresets(resolvedLocale), [resolvedLocale]);

  const [draftTitle, setDraftTitle] = useState(memory.title);
  const [draftContent, setDraftContent] = useState(memory.content);
  const [draftPrompt, setDraftPrompt] = useState(memory.prompt);
  const [draftMaxChars, setDraftMaxChars] = useState(memory.maxChars);

  const lastSyncKeyRef = useRef(`${memory.id}:${memory.updatedAt}`);
  useEffect(() => {
    const syncKey = `${memory.id}:${memory.updatedAt}`;
    if (lastSyncKeyRef.current === syncKey) return;
    lastSyncKeyRef.current = syncKey;
    setDraftTitle(memory.title);
    setDraftContent(memory.content);
    setDraftPrompt(memory.prompt);
    setDraftMaxChars(memory.maxChars);
  }, [memory.id, memory.updatedAt, memory.title, memory.content, memory.prompt, memory.maxChars]);

  return (
    <div className="comp-subpage">
      <CompanionMemoryHeader
        memory={memory}
        onBack={onBack}
        onClear={() => {
          setDraftContent("");
          void onPatchMemory(memory.id, { content: "" });
        }}
        onDelete={() => void onDeleteMemory(memory.id)}
      />

      <div className="comp-sub-body">
        <div>
          <input
            className="comp-title-input"
            value={draftTitle}
            onChange={(e) => setDraftTitle(e.target.value)}
            onBlur={() => {
              const trimmed = draftTitle.trim();
              if (trimmed && trimmed !== memory.title) void onPatchMemory(memory.id, { title: trimmed });
            }}
          />
          <div className="comp-sub-meta">
            {L(
              `更新于 ${formatRelativeTime(memory.updatedAt, resolvedLocale)}`,
              `Updated ${formatRelativeTime(memory.updatedAt, resolvedLocale)}`,
            )}
          </div>
        </div>
        <CompanionMemoryVisibilitySection memory={memory} agents={agents} mainAgent={mainAgent} onPatchMemory={onPatchMemory} onToggleMemoryAgent={onToggleMemoryAgent} />
        <CompanionMemoryContentSection memory={memory} draftContent={draftContent} draftMaxChars={draftMaxChars} onDraftContentChange={setDraftContent} onPatchMemory={onPatchMemory} />
        <CompanionMemoryPromptSection memory={memory} draftPrompt={draftPrompt} draftMaxChars={draftMaxChars} presets={memoryMaxCharsPresets} onPromptChange={setDraftPrompt} onMaxCharsChange={setDraftMaxChars} onPatchMemory={onPatchMemory} />
        <CompanionMemoryToggles memory={memory} onPatchMemory={onPatchMemory} />
        {memory.sources.length > 0 && (
          <div>
            <div className="comp-field-label"><span>{L("线索来源", "Sources")}</span></div>
            <div className="comp-ev-wrap">
              {memory.sources.map((src) => (
                <span key={src} className="comp-ev-pill">
                  <ExternalLink size={11} />
                  <span>{src}</span>
                </span>
              ))}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
