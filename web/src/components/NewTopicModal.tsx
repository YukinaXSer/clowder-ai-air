import { Check, Folder } from "lucide-react";
import { useState } from "react";
import type { Project } from "../lib/api";

interface NewTopicModalProps {
  projects: Project[];
  onClose: () => void;
  onCreate: (title: string, projectIds: string[], extraPath: string) => Promise<void>;
}

export function NewTopicModal({ projects, onClose, onCreate }: NewTopicModalProps) {
  const [title, setTitle] = useState("");
  const [selectedIds, setSelectedIds] = useState<string[]>(projects[0] ? [projects[0].id] : []);
  const [extraPath, setExtraPath] = useState("");
  const [busy, setBusy] = useState(false);

  const toggle = (id: string) => {
    setSelectedIds((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const submit = async () => {
    if (busy) return;
    setBusy(true);
    try {
      await onCreate(title.trim() || "新话题", selectedIds, extraPath.trim());
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal" onClick={(e) => e.stopPropagation()}>
        <h3>新建话题</h3>

        <div className="field">
          <label>话题标题（留空将根据首条消息自动提炼）</label>
          <input
            autoFocus
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="如：跨端离线同步与无状态鉴权"
            onKeyDown={(e) => {
              if (e.key === "Enter") void submit();
            }}
          />
        </div>

        {projects.length > 0 && (
          <div className="field">
            <label>关联项目（支持多选，创建后也可在顶栏随时增删）</label>
            <div style={{ display: "flex", flexDirection: "column", gap: 4 }}>
              {projects.map((p) => {
                const on = selectedIds.includes(p.id);
                return (
                  <button
                    key={p.id}
                    type="button"
                    className="proj-pop-item"
                    style={{ background: on ? "var(--selected)" : "var(--subtle)", height: 34 }}
                    onClick={() => toggle(p.id)}
                  >
                    <span style={{ display: "flex", alignItems: "center", gap: 7, minWidth: 0 }}>
                      <Folder size={13} />
                      <span>{p.name}</span>
                      <span style={{ color: "var(--ink-3)", fontSize: 11, overflow: "hidden", textOverflow: "ellipsis" }}>
                        {p.path}
                      </span>
                    </span>
                    {on && <Check size={14} color="var(--blue)" />}
                  </button>
                );
              })}
            </div>
          </div>
        )}

        <div className="field">
          <label>额外挂载本机目录路径（可选）</label>
          <input
            value={extraPath}
            onChange={(e) => setExtraPath(e.target.value)}
            placeholder="/Users/you/repos/another-repo"
          />
        </div>

        <div className="modal-actions">
          <button type="button" className="btn" onClick={onClose}>
            取消
          </button>
          <button type="button" className="btn primary" disabled={busy} onClick={() => void submit()}>
            创建话题
          </button>
        </div>
      </div>
    </div>
  );
}
