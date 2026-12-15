import { ChevronDown, Folder, MessageSquare, Upload } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { Agent, Project } from "../lib/api";
import {
  Composer,
  extractDroppedFiles,
  type ComposerHandle,
  type TopicDraft,
} from "./Composer";
import { FolderPickerPopover } from "./FolderPickerPopover";
import { LeadRoster } from "./LeadRoster";
import "./NewTopicDraft.css";

interface NewTopicDraftProps {
  projects: Project[];
  agents: Agent[];
  draft: TopicDraft;
  onDraftChange: (updater: TopicDraft | ((prev: TopicDraft) => TopicDraft)) => void;
  onRegisterProjectPath: (dirPath: string) => Promise<Project>;
  onCreateAndSend: (opts: {
    title: string;
    projectId: string | null;
    leadAgentId: string;
    firstMessage: string;
    attachmentIds: string[];
  }) => Promise<void>;
}

/**
 * Paper-first new-topic draft canvas:
 * - Reuses the unified Composer (paste/drop/attach images & files, @mentions, long-paste chips)
 * - Single-select primary repo (CLI cwd) via FolderPickerPopover
 * - Sending creates the topic and posts the first message + attachments in one step.
 */
export function NewTopicDraft({
  projects,
  agents,
  draft,
  onDraftChange,
  onRegisterProjectPath,
  onCreateAndSend,
}: NewTopicDraftProps) {
  const [title, setTitle] = useState("");
  const [selectedProjectId, setSelectedProjectId] = useState<string | null>(
    () => projects[0]?.id ?? null,
  );
  const [leadAgentId, setLeadAgentId] = useState("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [dragActive, setDragActive] = useState(false);
  const [dropNotice, setDropNotice] = useState("");

  const dragDepthRef = useRef(0);
  const composerRef = useRef<ComposerHandle>(null);

  // Sync default project when projects load asynchronously on first boot.
  const initializedRef = useRef(false);
  useEffect(() => {
    if (!initializedRef.current && projects.length > 0 && selectedProjectId === null) {
      initializedRef.current = true;
      setSelectedProjectId(projects[0].id);
    }
  }, [projects, selectedProjectId]);

  const selectedProject = useMemo(
    () => projects.find((p) => p.id === selectedProjectId) ?? null,
    [projects, selectedProjectId],
  );

  const hasFiles = (e: React.DragEvent) => Array.from(e.dataTransfer.types).includes("Files");

  return (
    <section
      className="chat-col"
      onDragEnter={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        dragDepthRef.current += 1;
        setDragActive(true);
      }}
      onDragOver={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
      }}
      onDragLeave={(e) => {
        if (!hasFiles(e)) return;
        dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
        if (dragDepthRef.current === 0) setDragActive(false);
      }}
      onDrop={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        dragDepthRef.current = 0;
        setDragActive(false);
        const { files, skippedDirs } = extractDroppedFiles(e.dataTransfer);
        if (skippedDirs > 0) {
          setDropNotice("暂不支持直接拖入文件夹，请点击下方目录按钮挂载工作目录");
        }
        if (files.length > 0) {
          composerRef.current?.addFiles(files);
        }
      }}
    >
      <header className="chat-topbar">
        <div className="chat-topbar-left">
          <input
            className="title-input is-draft"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="新话题（首条消息自动提炼）"
            aria-label="话题标题（可选）"
          />
        </div>

        <div className="chat-topbar-right" />
      </header>

      <div className="draft-canvas">
        <div className="draft-hero">
          <div className="draft-head-row">
            <h1 className="draft-heading">这次聊什么？</h1>
            <LeadRoster
              agents={agents}
              leadAgentId={leadAgentId}
              placement="hero"
              onSelect={(nextId) => setLeadAgentId(nextId)}
            />
          </div>

          <Composer
            ref={composerRef}
            variant="draft"
            autoFocus
            leadAgentId={leadAgentId}
            agents={agents}
            draft={draft}
            onDraftChange={onDraftChange}
            notice={dropNotice}
            onClearNotice={() => setDropNotice("")}
            onSend={async (content, attachmentIds) => {
              await onCreateAndSend({
                title: title.trim(),
                projectId: selectedProjectId,
                leadAgentId,
                firstMessage: content,
                attachmentIds,
              });
            }}
            leftSlot={
              <div style={{ position: "relative" }}>
                <button
                  type="button"
                  className={`repo-trigger${pickerOpen ? " is-open" : ""}`}
                  title={selectedProject ? `主工作目录：${selectedProject.path}` : "不关联本地目录"}
                  onClick={() => setPickerOpen((v) => !v)}
                >
                  {selectedProject ? <Folder size={13} /> : <MessageSquare size={13} />}
                  <span className={selectedProject ? "repo-trigger-selected" : ""}>
                    {selectedProject ? selectedProject.name : "不关联目录"}
                  </span>
                  <ChevronDown size={13} />
                </button>

                {pickerOpen && (
                  <FolderPickerPopover
                    projects={projects}
                    selectedPaths={selectedProject ? [selectedProject.path] : []}
                    allowNone
                    onSelectProject={(p) => {
                      initializedRef.current = true;
                      setSelectedProjectId(p.id);
                    }}
                    onSelectPath={async (dirPath) => {
                      initializedRef.current = true;
                      const registered = await onRegisterProjectPath(dirPath);
                      setSelectedProjectId(registered.id);
                    }}
                    onSelectNone={() => {
                      initializedRef.current = true;
                      setSelectedProjectId(null);
                    }}
                    onClose={() => setPickerOpen(false)}
                  />
                )}
              </div>
            }
          />
        </div>
      </div>

      {dragActive && (
        <div className="drop-overlay">
          <div className="drop-overlay-card">
            <Upload size={22} />
            <span>松手添加图片或文件到首条消息</span>
          </div>
        </div>
      )}
    </section>
  );
}
