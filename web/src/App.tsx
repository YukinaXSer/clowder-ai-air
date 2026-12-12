import { useCallback, useEffect, useState } from "react";
import { AgentsDrawer } from "./components/AgentsDrawer";
import { ChatPane } from "./components/ChatPane";
import { MemoryDrawer } from "./components/MemoryDrawer";
import { Sidebar } from "./components/Sidebar";
import {
  api,
  subscribeThreadEvents,
  type Agent,
  type Message,
  type Thread,
} from "./lib/api";

export function App() {
  const [theme, setTheme] = useState<"light" | "dark">(() =>
    localStorage.getItem("clowder-theme") === "dark" ? "dark" : "light",
  );
  const [agents, setAgents] = useState<Agent[]>([]);
  const [threads, setThreads] = useState<Thread[]>([]);
  const [activeThreadId, setActiveThreadId] = useState<string | null>(null);
  const [messages, setMessages] = useState<Message[]>([]);
  const [activeAgents, setActiveAgents] = useState<string[]>([]);

  const [drawer, setDrawer] = useState<"none" | "agents" | "memory">("none");
  const [newThreadOpen, setNewThreadOpen] = useState(false);
  const [newProjectPath, setNewProjectPath] = useState("");
  const [newTitle, setNewTitle] = useState("");

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    localStorage.setItem("clowder-theme", theme);
  }, [theme]);

  const refreshAgents = useCallback(async () => {
    setAgents(await api.listAgents());
  }, []);

  const refreshThreads = useCallback(async () => {
    const list = await api.listThreads();
    setThreads(list);
    setActiveThreadId((prev) => {
      if (prev && list.some((t) => t.id === prev)) return prev;
      return list[0]?.id ?? null;
    });
  }, []);

  const loadMessages = useCallback(async (threadId: string) => {
    const res = await api.listMessages(threadId);
    setMessages(res.messages);
    setActiveAgents(res.activeAgents);
  }, []);

  useEffect(() => {
    void refreshAgents();
    void refreshThreads();
  }, [refreshAgents, refreshThreads]);

  useEffect(() => {
    if (!activeThreadId) {
      setMessages([]);
      setActiveAgents([]);
      return;
    }
    void loadMessages(activeThreadId);

    const unsub = subscribeThreadEvents(activeThreadId, {
      onReconnect: () => void loadMessages(activeThreadId),
      onMessageCreated: (m) => {
        setMessages((prev) => (prev.some((x) => x.id === m.id) ? prev : [...prev, m]));
        void refreshThreads();
      },
      onDelta: (d) => {
        setMessages((prev) =>
          prev.map((m) => {
            if (m.id !== d.messageId) return m;
            if (d.kind === "thinking") {
              return { ...m, thinking: (m.thinking ?? "") + d.text };
            }
            return { ...m, content: m.content + d.text };
          }),
        );
      },
      onToolEvent: (d) => {
        setMessages((prev) =>
          prev.map((m) =>
            m.id === d.messageId
              ? { ...m, toolEvents: [...(m.toolEvents ?? []), d.event] }
              : m,
          ),
        );
      },
      onMessageDone: (done) => {
        setMessages((prev) => prev.map((m) => (m.id === done.id ? done : m)));
      },
      onAgentStatus: (st) => {
        setActiveAgents((prev) => {
          const set = new Set(prev);
          if (st.status === "working") set.add(st.agentId);
          else set.delete(st.agentId);
          return Array.from(set);
        });
      },
    });
    return unsub;
  }, [activeThreadId, loadMessages, refreshThreads]);

  const activeThread = threads.find((t) => t.id === activeThreadId) ?? null;

  const handleCreateThread = async () => {
    const created = await api.createThread({
      title: newTitle.trim() || "新对话",
      projectPath: newProjectPath.trim(),
    });
    setNewThreadOpen(false);
    setNewTitle("");
    await refreshThreads();
    setActiveThreadId(created.id);
  };

  return (
    <div className="app-shell">
      <Sidebar
        threads={threads}
        activeThreadId={activeThreadId}
        theme={theme}
        onSelectThread={setActiveThreadId}
        onNewThread={() => setNewThreadOpen(true)}
        onTogglePin={async (t) => {
          await api.updateThread(t.id, { pinned: !t.pinned });
          await refreshThreads();
        }}
        onDeleteThread={async (id) => {
          await api.deleteThread(id);
          await refreshThreads();
        }}
        onOpenAgents={() => setDrawer("agents")}
        onToggleTheme={() => setTheme((t) => (t === "dark" ? "light" : "dark"))}
      />

      {activeThread ? (
        <ChatPane
          thread={activeThread}
          messages={messages}
          agents={agents}
          activeAgents={activeAgents}
          onRenameThread={async (title) => {
            await api.updateThread(activeThread.id, { title });
            await refreshThreads();
          }}
          onSend={async (content) => {
            await api.postMessage(activeThread.id, content);
          }}
          onCancel={async () => {
            await api.cancelThread(activeThread.id);
          }}
          onOpenMemory={() => setDrawer("memory")}
          onOpenAgents={() => setDrawer("agents")}
        />
      ) : (
        <main className="main-pane">
          <div className="empty-state">
            <h2>Clowder AI</h2>
            <p>多 Agent 本地协作工作台 · Go + SQLite + React</p>
            <button className="pill-btn primary" onClick={() => setNewThreadOpen(true)}>
              新建第一条对话
            </button>
          </div>
        </main>
      )}

      {drawer === "agents" && (
        <AgentsDrawer
          agents={agents}
          onClose={() => setDrawer("none")}
          onChanged={refreshAgents}
        />
      )}

      {drawer === "memory" && (
        <MemoryDrawer threadId={activeThreadId} onClose={() => setDrawer("none")} />
      )}

      {newThreadOpen && (
        <div className="modal-backdrop" onClick={() => setNewThreadOpen(false)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h3>新建对话</h3>
            <div className="field">
              <label>标题（留空将自动从首条消息提取）</label>
              <input
                autoFocus
                value={newTitle}
                onChange={(e) => setNewTitle(e.target.value)}
                placeholder="如：接口重构评审"
              />
            </div>
            <div className="field">
              <label>工作目录（Agent CLI 的 cwd，留空默认当前目录）</label>
              <input
                value={newProjectPath}
                onChange={(e) => setNewProjectPath(e.target.value)}
                placeholder="/Users/you/repos/my-project"
              />
            </div>
            <div className="modal-actions">
              <button className="pill-btn" onClick={() => setNewThreadOpen(false)}>
                取消
              </button>
              <button className="pill-btn primary" onClick={() => void handleCreateThread()}>
                创建
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
