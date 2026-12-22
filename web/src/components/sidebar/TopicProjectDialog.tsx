import { ArrowLeft, CheckCircle2, ChevronRight, Folder, FolderOpen, FolderPlus, Paperclip, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { api, type Project, type Topic, type TopicMovePreview, type TopicMoveResult } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { formatWorkSize } from "../../lib/workFormat";
import { shortenHomePath } from "../../ui/FolderPickerPopover";
import "./TopicProjectDialog.css";

interface DialogProps {
  topic: Topic;
  projects: Project[];
  onCancel: () => void;
  onMoved: (topic: Topic) => void;
  onGroupByProject?: () => void;
}

function ProjectChoices({ topic, projects, busy, select }: Pick<DialogProps, "topic" | "projects"> & {
  busy: boolean;
  select: (project?: Project) => void;
}) {
  const { L } = useI18n();
  const [query, setQuery] = useState("");
  const filtered = projects.filter((p) =>
    (p.name + " " + p.path).toLowerCase().includes(query.toLowerCase().trim()));
  return (
    <>
      <input className="tp-search" value={query} onChange={(e) => setQuery(e.target.value)}
        aria-label={L("搜索项目", "Search projects")} placeholder={L("搜索项目名或路径", "Search names or paths")} />
      <div className="tp-projects">
        {filtered.map((p) => {
          const current = topic.projects[0]?.id === p.id;
          return (
            <button type="button" key={p.id} disabled={busy || current} onClick={() => select(p)}>
              <Folder size={17} />
              <span><strong>{p.name}</strong><small title={p.path}>{shortenHomePath(p.path)}</small></span>
              {current ? <small>{L("当前项目", "Current")}</small> : <ChevronRight size={15} />}
            </button>
          );
        })}
        {!filtered.length && <p>{L("没有匹配的项目，可从本机选择文件夹。", "No matching projects. Choose a local folder.")}</p>}
      </div>
      <button type="button" className="btn subtle" disabled={busy} onClick={() => select()}>
        <FolderPlus size={15} />{L("选择文件夹并登记为项目", "Register a folder as a project")}
      </button>
    </>
  );
}

function MoveFiles({ preview, originals, setOriginals, busy, load }: {
  preview: TopicMovePreview;
  originals: boolean;
  setOriginals: (value: boolean) => void;
  busy: boolean;
  load: (pick?: "files" | "folder") => void;
}) {
  const { L } = useI18n();
  const { files, extras } = preview;
  const count = files.filter((f) => f.kind === "original").length;
  const total = files.reduce((sum, f) => sum + f.size, 0);
  return (
    <>
      <div className="tp-tools">
        <strong>{L(`${files.length} 个文件`, `${files.length} files`)} · {formatWorkSize(total)}</strong>
        {!!extras.length && <button type="button" className="btn ghost" disabled={busy} onClick={() => load()}>
          {L("清除补选", "Clear extras")}
        </button>}
        <button type="button" className="btn" disabled={busy} onClick={() => load("files")}>
          <Paperclip size={14} />{L("补选文件", "Add files")}
        </button>
        <button type="button" className="btn" disabled={busy} onClick={() => load("folder")}>
          <FolderPlus size={14} />{L("补选目录", "Add folder")}
        </button>
      </div>
      {files.length ? (
        <div className="tp-files">
          {files.map((f) => {
            const dest = f.to.replaceAll("\\", "/");
            const attachment = dest.match(/^attachments\/(?:timg_)?[a-f\d-]{8,}__(.+)$/i);
            const label = attachment?.[1] || dest.split("/").pop();
            const from = attachment ? L("对话附件", "Attachment") :
              f.kind === "snapshot" ? L("作品库版本", "Library version") :
              dest.startsWith("visuals/") ? L("内嵌图文", "Inline visual") : shortenHomePath(f.from);
            return (
              <div key={f.to}>
                <span>{f.kind === "snapshot" || (f.kind === "original" && !originals)
                  ? L("复制", "Copy") : L("移动", "Move")}</span>
                <div>
                  <strong title={f.to}>{label}</strong>
                  <small title={f.from}>{from} → {dest.slice(0, dest.lastIndexOf("/") + 1) || "./"}</small>
                </div>
                <small>{formatWorkSize(f.size)}</small>
              </div>
            );
          })}
        </div>
      ) : <p>{L("未识别到文件，可补选该对话生成的文件或专属目录。", "No files detected. You can add files or a dedicated folder.")}</p>}
      {count > 0 && (
        <label className="tp-check">
          <input type="checkbox" checked={originals} disabled={busy} onChange={(e) => setOriginals(e.target.checked)} />
          {L(`移动 ${count} 个与交稿内容一致的原件，取消勾选则复制`, `Move ${count} matching originals. Uncheck to copy.`)}
        </label>
      )}
      <p>{L("作品库保留历史快照。原件缺失、已修改或被其他对话共用时，仅复制交稿版本。请核对补选目录中的文件。", "Library snapshots stay available. For missing, edited or shared originals, only the published version is copied. Review any extra folders.")}</p>
    </>
  );
}

export default function TopicProjectDialog({ topic, projects, onCancel, onMoved, onGroupByProject }: DialogProps) {
  const { L } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  const [project, setProject] = useState<Project>();
  const [preview, setPreview] = useState<TopicMovePreview>();
  const [result, setResult] = useState<TopicMoveResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [originals, setOriginals] = useState(true);

  useEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    dialog.querySelector("input")?.focus();
    return () => dialog.close();
  }, []);

  async function run(action: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  const select = (target?: Project) => void run(async () => {
    if (!target) {
      const picked = await api.pickFolder();
      if (picked.unsupported) throw new Error(L("当前环境不支持选择本机目录", "Local folder picker unavailable"));
      if (!picked.path || picked.canceled) return;
      target = await api.createProject({ path: picked.path });
    }
    setOriginals(true);
    setPreview(await api.previewTopicMove(topic.id, target.id));
    setProject(target);
  });

  const load = (pick?: "files" | "folder") => void run(async () => {
    if (!project || !preview) return;
    setPreview(await api.previewTopicMove(topic.id, project.id, pick ? { token: preview.token, pick } : undefined));
  });

  const confirm = () => void run(async () => {
    if (!project || !preview) return;
    const res = await api.moveTopic(topic.id, project.id, preview.token, originals);
    setResult(res);
    onMoved(res.topic);
  });

  return createPortal(
    <dialog className="modal tp-dialog" ref={ref} aria-labelledby="tp-title"
      onCancel={(e) => { e.preventDefault(); if (!busy) onCancel(); }}
      onKeyDown={(e) => e.stopPropagation()}>
      <header>
        {result && <CheckCircle2 size={18} color="var(--green)" />}
        <h3 id="tp-title">{result ? L("已关联项目", "Project linked") : L("关联项目", "Link to project")}</h3>
        <button type="button" className="btn ghost" disabled={busy} aria-label={L("关闭", "Close")} onClick={onCancel}><X size={16} /></button>
      </header>
      <div className="tp-title">{topic.title || L("未命名话题", "Untitled topic")}</div>
      {project && preview ? (
        <>
          <div className="tp-target">
            <FolderOpen size={18} />
            <div>
              <strong>{project.name}</strong>
              <small>{result?.dir || preview.dir || project.path}</small>
            </div>
          </div>
          {result ? (
            <>
              <p>{L(`已将对话移入「${project.name}」，共处理 ${preview.files.length} 个文件。`,
                `Moved the topic to “${project.name}” and processed ${preview.files.length} files.`)}</p>
              {!!result.retained.length && <div role="alert">{L("以下原件有变动或无法移除，已保留", "These originals changed or could not be removed and were kept")}
                {result.retained.map((path) => <div key={path}>{path}</div>)}</div>}
            </>
          ) : (
            <>
              <p>{topic.projects.length
                ? L(`将替换主项目「${topic.projects[0].name}」，移出原分组，保留其他参考项目。`,
                    `Replaces “${topic.projects[0].name}” as the main project and leaves its group. Other references stay linked.`)
                : L("后续对话将在这个项目目录中工作。", "Future turns will use this project directory.")}</p>
              <MoveFiles {...{ preview, originals, setOriginals, busy, load }} />
            </>
          )}
        </>
      ) : <ProjectChoices {...{ topic, projects, busy, select }} />}
      {error && <div role="alert">{error}</div>}
      <footer>
        {busy && <span role="status">{L("处理中…", "Working…")}</span>}
        {result ? (
          <>
            {onGroupByProject && <button type="button" className="btn ghost tp-back"
              onClick={() => { onGroupByProject(); onCancel(); }}>
              {L("按项目查看", "Group by project")}
            </button>}
            {result.dir && <button type="button" className="btn" disabled={busy}
              onClick={() => void run(async () => { await api.revealTopicFile(topic.id, result.dir); })}>
              {L("查看文件夹", "Show folder")}
            </button>}
            <button type="button" className="btn primary" onClick={onCancel}>{L("完成", "Done")}</button>
          </>
        ) : (
          <>
            {project && <button type="button" className="btn ghost tp-back" disabled={busy}
              onClick={() => { setProject(undefined); setPreview(undefined); setError(""); }}>
              <ArrowLeft size={14} />{L("重选项目", "Back")}
            </button>}
            <button type="button" className="btn" disabled={busy} onClick={onCancel}>{L("取消", "Cancel")}</button>
            {preview && <button type="button" className="btn primary" disabled={busy}
              onClick={() => error ? load() : confirm()}>
              {error ? L("重新预览", "Refresh preview") : preview.files.length
                ? L("关联并迁移文件", "Link and move files") : L("确认关联", "Link project")}
            </button>}
          </>
        )}
      </footer>
    </dialog>, document.body,
  );
}
