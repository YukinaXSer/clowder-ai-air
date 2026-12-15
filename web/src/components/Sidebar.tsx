import { Archive, BarChart3, Bell, BellOff, BookMarked, Database, Layers, Pin, Plus, Search, Settings, X } from "lucide-react";
import { useMemo, useState } from "react";
import { STATUS_META, type Topic } from "../lib/api";
import { isImeComposing } from "../lib/ime";
import "./Sidebar.css";

interface SidebarProps {
  topics: Topic[];
  activeTopicId: string | null;
  newTopicActive?: boolean;
  worksActive?: boolean;
  worksCount?: number;
  libraryActive?: boolean;
  libraryCount?: number;
  usageActive?: boolean;
  dataActive?: boolean;
  dataCount?: number;
  dataLivePulse?: boolean;
  notificationsMuted?: boolean;
  onToggleMute?: () => void;
  onSelectTopic: (id: string) => void;
  onOpenWorks: () => void;
  onOpenLibrary: () => void;
  onOpenUsage: () => void;
  onOpenData: () => void;
  onNewTopic: () => void;
  onTogglePin: (t: Topic) => void;
  onArchiveTopic: (t: Topic) => void;
  onOpenSettings: () => void;
  onOpenSearch: (initialQuery?: string) => void;
}

export function Sidebar({
  topics,
  activeTopicId,
  newTopicActive = false,
  worksActive = false,
  worksCount = 0,
  libraryActive = false,
  libraryCount = 0,
  usageActive = false,
  dataActive = false,
  dataCount = 0,
  dataLivePulse = false,
  notificationsMuted = false,
  onToggleMute,
  onSelectTopic,
  onOpenWorks,
  onOpenLibrary,
  onOpenUsage,
  onOpenData,
  onNewTopic,
  onTogglePin,
  onArchiveTopic,
  onOpenSettings,
  onOpenSearch,
}: SidebarProps) {
  const [query, setQuery] = useState("");

  const { urgentList, otherList } = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = q
      ? topics.filter(
          (t) =>
            t.title.toLowerCase().includes(q) ||
            t.statusNote.toLowerCase().includes(q) ||
            t.projects.some((p) => p.name.toLowerCase().includes(q)),
        )
      : topics;

    const urgent: Topic[] = [];
    const other: Topic[] = [];
    for (const t of list) {
      if (t.status === "needs_reply" || t.status === "error") {
        urgent.push(t);
      } else {
        other.push(t);
      }
    }
    return { urgentList: urgent, otherList: other };
  }, [topics, query]);

  const hasResults = urgentList.length > 0 || otherList.length > 0;

  return (
    <aside className="sidebar">
      <div className="sb-search-strip">
        <div className="sb-search-box">
          <Search size={13} className="sb-search-icon" />
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (isImeComposing(e)) return;
              if (e.key === "Enter" && query.trim()) {
                e.preventDefault();
                onOpenSearch(query.trim());
              }
            }}
            placeholder="查找话题..."
            aria-label="查找话题"
          />
          {query ? (
            <button
              type="button"
              className="sb-search-clear"
              title="清空搜索"
              onClick={() => setQuery("")}
            >
              <X size={12} />
            </button>
          ) : (
            <button
              type="button"
              className="sb-search-kbd"
              title="全局搜索消息（⌘K）"
              onClick={() => onOpenSearch("")}
            >
              ⌘K
            </button>
          )}
        </div>
        <button
          type="button"
          className={`icon-btn${newTopicActive ? " is-active" : ""}`}
          title="新建话题"
          onClick={onNewTopic}
        >
          <Plus size={16} />
        </button>
        {onToggleMute && (
          <button
            type="button"
            className={`icon-btn sb-mute-btn${notificationsMuted ? " is-muted" : ""}`}
            title={
              notificationsMuted
                ? "提醒已静音 · 点击恢复桌面通知与提示音"
                : "临时静音（暂停桌面通知与提示音）"
            }
            aria-label={notificationsMuted ? "恢复提醒" : "临时静音"}
            aria-pressed={notificationsMuted}
            onClick={onToggleMute}
          >
            {notificationsMuted ? <BellOff size={15} /> : <Bell size={15} />}
          </button>
        )}
        <button
          type="button"
          className="icon-btn"
          title="设置（通用 · 成员 · 账号 · 外部事件）"
          onClick={onOpenSettings}
        >
          <Settings size={15} />
        </button>
      </div>

      <div className="sb-nav">
        <button
          type="button"
          className={`sb-nav-item${worksActive ? " is-selected" : ""}`}
          onClick={onOpenWorks}
          title="全局作品库"
        >
          <Layers size={15} strokeWidth={1.8} />
          <span>作品</span>
          {worksCount > 0 && <span className="sb-nav-count">{worksCount}</span>}
        </button>
        <button
          type="button"
          className={`sb-nav-item${libraryActive ? " is-selected" : ""}`}
          onClick={onOpenLibrary}
          title="指令集 · Skills · MCP · 项目配置"
        >
          <BookMarked size={15} strokeWidth={1.8} />
          <span>资源库</span>
          {libraryCount > 0 && <span className="sb-nav-count">{libraryCount}</span>}
        </button>
        <button
          type="button"
          className={`sb-nav-item${usageActive ? " is-selected" : ""}`}
          onClick={onOpenUsage}
          title="用量、花费与本机订阅额度"
        >
          <BarChart3 size={15} strokeWidth={1.8} />
          <span>用量</span>
        </button>
        <button
          type="button"
          className={`sb-nav-item${dataActive ? " is-selected" : ""}`}
          onClick={onOpenData}
          title="猫猫共享 SQLite 数据（只读）"
        >
          <Database size={15} strokeWidth={1.8} />
          <span>数据</span>
          {dataLivePulse && <span className="sb-nav-live-dot" aria-hidden="true" />}
          {dataCount > 0 && <span className="sb-nav-count">{dataCount}</span>}
        </button>
      </div>

      <div className="topic-list">
        {!hasResults && (
          <div className="sb-empty">
            {query.trim() ? "没有匹配的话题" : "暂无话题，点右上角 + 新建"}
          </div>
        )}

        {urgentList.length > 0 && (
          <div className="sb-section">
            <div className="sb-section-head">
              <span>待我回复</span>
              <span>{urgentList.length}</span>
            </div>
            {urgentList.map((t) => {
              const st = STATUS_META[t.status] ?? STATUS_META.needs_reply;
              return (
                <div
                  key={t.id}
                  className={`topic-row${!newTopicActive && !worksActive && !libraryActive && !usageActive && !dataActive && t.id === activeTopicId ? " is-selected" : ""}`}
                  onClick={() => onSelectTopic(t.id)}
                >
                  <div className="topic-row-top">
                    <span className="dot" style={{ background: st.color }} />
                    <span className="topic-row-title">{t.title}</span>
                    {t.pinned && <Pin size={11} className="topic-row-pin" aria-label="已置顶" />}
                    <div className="topic-row-actions" onClick={(e) => e.stopPropagation()}>
                      <button
                        type="button"
                        className="icon-btn sb-row-act"
                        title={t.pinned ? "取消置顶" : "置顶"}
                        onClick={() => onTogglePin(t)}
                      >
                        <Pin size={12} />
                      </button>
                      <button
                        type="button"
                        className="icon-btn sb-row-act"
                        title="归档话题（隐藏但可搜索）"
                        aria-label="归档话题"
                        onClick={() => onArchiveTopic(t)}
                      >
                        <Archive size={12} />
                      </button>
                    </div>
                  </div>
                  <div
                    className={`topic-row-sub${t.status === "error" ? " is-error" : " is-urgent"}`}
                  >
                    {t.needsReplyNote || t.statusNote || st.label}
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {otherList.length > 0 && (
          <div className="sb-section">
            <div className="sb-section-head">
              <span>全部话题</span>
              <span>{otherList.length}</span>
            </div>
            {otherList.map((t) => {
              const st = STATUS_META[t.status] ?? STATUS_META.idle;
              const isSelected = !newTopicActive && !worksActive && !libraryActive && !usageActive && !dataActive && t.id === activeTopicId;
              const unread = !isSelected && (t.unreadCount ?? 0) > 0;
              const isWorking = t.status === "working";
              return (
                <div
                  key={t.id}
                  className={`topic-row is-compact${isSelected ? " is-selected" : ""}${unread ? " is-unread" : ""}`}
                  onClick={() => onSelectTopic(t.id)}
                >
                  <div className="topic-row-top">
                    {isWorking && (
                      <span className="dot is-breathing" style={{ background: st.color }} />
                    )}
                    <span className="topic-row-title">{t.title}</span>
                    {t.pinned && <Pin size={11} className="topic-row-pin" aria-label="已置顶" />}
                    {unread && (
                      <span className="topic-row-unread" title={`${t.unreadCount} 条未读消息`}>
                        {t.unreadCount > 99 ? "99+" : t.unreadCount}
                      </span>
                    )}
                    <div className="topic-row-actions" onClick={(e) => e.stopPropagation()}>
                      <button
                        type="button"
                        className="icon-btn sb-row-act"
                        title={t.pinned ? "取消置顶" : "置顶"}
                        onClick={() => onTogglePin(t)}
                      >
                        <Pin size={12} />
                      </button>
                      <button
                        type="button"
                        className="icon-btn sb-row-act"
                        title="归档话题（隐藏但可搜索）"
                        aria-label="归档话题"
                        onClick={() => onArchiveTopic(t)}
                      >
                        <Archive size={12} />
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </aside>
  );
}
