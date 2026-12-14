import { useCallback, useEffect, useState } from "react";
import { ChatPane } from "./components/ChatPane";
import { NewTopicModal } from "./components/NewTopicModal";
import { ScenePanel } from "./components/ScenePanel";
import { SettingsModal, type ThemePref } from "./components/SettingsModal";
import { Sidebar } from "./components/Sidebar";
import {
  api,
  subscribeTopicEvents,
  type Agent,
  type Message,
  type Project,
  type SceneSnapshot,
  type Topic,
} from "./lib/api";

function readInitialTheme(): ThemePref {
  const saved = localStorage.getItem("clowder-theme");
  if (saved === "dark" || saved === "system" || saved === "light") return saved;
  return "light";
}

export function App() {
  const [themePref, setThemePref] = useState<ThemePref>(readInitialTheme);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [projects, setProjects] = useState<Project[]>([]);
  const [topics, setTopics] = useState<Topic[]>([]);
  const [activeTopicId, setActiveTopicId] = useState<string | null>(null);

  const [messages, setMessages] = useState<Message[]>([]);
  const [activeAgents, setActiveAgents] = useState<string[]>([]);
  const [scene, setScene] = useState<SceneSnapshot | null>(null);
  const [sceneOpen, setSceneOpen] = useState(() =>
    typeof window !== "undefined" ? window.innerWidth > 1060 : true,
  );
  const [draft, setDraft] = useState("");

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [newTopicOpen, setNewTopicOpen] = useState(false);
  const [defaultLeadAgentId, setDefaultLeadAgentId] = useState("");

  useEffect(() => {
    localStorage.setItem("clowder-theme", themePref);
    const apply = () => {
      const resolved =
        themePref === "system"
          ? window.matchMedia("(prefers-color-scheme: dark)").matches
            ? "dark"
            : "light"
          : themePref;
      document.documentElement.dataset.theme = resolved;
    };
    apply();
    if (themePref !== "system") return;
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    mq.addEventListener("change", apply);
    return () => mq.removeEventListener("change", apply);
  }, [themePref]);

  const refreshAgents = useCallback(async () => {
    setAgents(await api.listAgents());
  }, []);

  const refreshProjects = useCallback(async () => {
    setProjects(await api.listProjects());
  }, []);

  const refreshTopics = useCallback(async () => {
    const list = await api.listTopics();
    setTopics(list);
    setActiveTopicId((prev) => {
      if (prev && list.some((t) => t.id === prev)) return prev;
      return list[0]?.id ?? null;
    });
  }, []);

  const loadTopicData = useCallback(async (topicId: string) => {
    const [msgRes, sceneRes] = await Promise.all([
      api.listMessages(topicId),
      api.getScene(topicId),
    ]);
    setMessages(msgRes.messages);
    setActiveAgents(msgRes.activeAgents);
    setScene(sceneRes);
  }, []);

  useEffect(() => {
    void refreshAgents();
    void refreshProjects();
    void refreshTopics();
    void api
      .getDecisionConfig()
      .then((c) => setDefaultLeadAgentId(c.defaultLeadAgentId ?? ""))
      .catch(() => {});
  }, [refreshAgents, refreshProjects, refreshTopics]);

  useEffect(() => {
    if (!activeTopicId) {
      setMessages([]);
      setActiveAgents([]);
      setScene(null);
      return;
    }
    void loadTopicData(activeTopicId);

    const unsub = subscribeTopicEvents(activeTopicId, {
      onReconnect: () => void loadTopicData(activeTopicId),
      onMessageCreated: (m) => {
        setMessages((prev) => (prev.some((x) => x.id === m.id) ? prev : [...prev, m]));
        void refreshTopics();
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
      onTopicUpdated: (updated) => {
        setTopics((prev) => prev.map((t) => (t.id === updated.id ? updated : t)));
      },
      onAgentStatus: (st) => {
        setActiveAgents((prev) => {
          const set = new Set(prev);
          if (st.status === "working") set.add(st.agentId);
          else set.delete(st.agentId);
          return Array.from(set);
        });
      },
      onSceneUpdated: () => {
        void api.getScene(activeTopicId).then(setScene);
      },
    });
    return unsub;
  }, [activeTopicId, loadTopicData, refreshTopics]);

  const activeTopic = topics.find((t) => t.id === activeTopicId) ?? null;

  const handleToggleProject = async (projectId: string) => {
    if (!activeTopic) return;
    const exists = activeTopic.projects.some((p) => p.id === projectId);
    const nextIds = exists
      ? activeTopic.projects.filter((p) => p.id !== projectId).map((p) => p.id)
      : [...activeTopic.projects.map((p) => p.id), projectId];
    const updated = await api.setTopicProjects(activeTopic.id, { projectIds: nextIds });
    setTopics((prev) => prev.map((t) => (t.id === updated.id ? updated : t)));
    setScene(await api.getScene(activeTopic.id));
  };

  const handleAddProjectPath = async (dirPath: string) => {
    if (!activeTopic) return;
    const p = await api.createProject({ path: dirPath });
    await refreshProjects();
    const nextIds = Array.from(new Set([...activeTopic.projects.map((x) => x.id), p.id]));
    const updated = await api.setTopicProjects(activeTopic.id, { projectIds: nextIds });
    setTopics((prev) => prev.map((t) => (t.id === updated.id ? updated : t)));
    setScene(await api.getScene(activeTopic.id));
  };

  return (
    <div className="app-shell">
      <Sidebar
        topics={topics}
        activeTopicId={activeTopicId}
        onSelectTopic={setActiveTopicId}
        onNewTopic={() => setNewTopicOpen(true)}
        onTogglePin={async (t) => {
          await api.updateTopic(t.id, { pinned: !t.pinned });
          await refreshTopics();
        }}
        onDeleteTopic={async (id) => {
          await api.deleteTopic(id);
          await refreshTopics();
        }}
        onOpenSettings={() => setSettingsOpen(true)}
      />

      <main className="main-island">
        {activeTopic ? (
          <>
            <ChatPane
              topic={activeTopic}
              projects={projects}
              messages={messages}
              agents={agents}
              activeAgents={activeAgents}
              sceneOpen={sceneOpen}
              diffCount={scene?.diffs.length ?? 0}
              draft={draft}
              onDraftChange={setDraft}
              onToggleScene={() => setSceneOpen((v) => !v)}
              onRenameTopic={async (title) => {
                await api.updateTopic(activeTopic.id, { title });
                await refreshTopics();
              }}
              onSetLeadAgent={async (leadAgentId) => {
                const updated = await api.updateTopic(activeTopic.id, { leadAgentId });
                setTopics((prev) => prev.map((t) => (t.id === updated.id ? updated : t)));
              }}
              onToggleProject={handleToggleProject}
              onAddProjectPath={handleAddProjectPath}
              onSend={async (content) => {
                await api.postMessage(activeTopic.id, content);
              }}
              onResolveDecision={async (msgId, option) => {
                await api.resolveDecision(activeTopic.id, msgId, option);
              }}
              onCancel={async () => {
                await api.cancelTopic(activeTopic.id);
              }}
            />

            {sceneOpen && (
              <ScenePanel
                topicId={activeTopic.id}
                scene={scene}
                onRefreshScene={async () => {
                  setScene(await api.getScene(activeTopic.id));
                }}
                onClose={() => setSceneOpen(false)}
                onQuoteFile={(refText) =>
                  setDraft((d) => `${d}${d && !d.endsWith(" ") ? " " : ""}${refText} `)
                }
              />
            )}
          </>
        ) : (
          <section className="chat-col">
            <div className="empty-state">
              <h2>Clowder AI</h2>
              <p>左聊右看的多 Agent 本地协作工作台 · 支持跨项目话题与两层触发内核</p>
              <button
                type="button"
                className="btn primary"
                onClick={() => setNewTopicOpen(true)}
              >
                新建第一条话题
              </button>
            </div>
          </section>
        )}
      </main>

      {settingsOpen && (
        <SettingsModal
          agents={agents}
          projects={projects}
          defaultLeadAgentId={defaultLeadAgentId}
          themePref={themePref}
          onSetDefaultLead={async (agentId) => {
            const current = await api.getDecisionConfig();
            const saved = await api.saveDecisionConfig({
              ...current,
              defaultLeadAgentId: agentId,
            });
            setDefaultLeadAgentId(saved.defaultLeadAgentId ?? "");
          }}
          onChangeTheme={setThemePref}
          onAgentsChanged={refreshAgents}
          onProjectsChanged={async () => {
            await refreshProjects();
            await refreshTopics();
          }}
          onClose={() => setSettingsOpen(false)}
        />
      )}

      {newTopicOpen && (
        <NewTopicModal
          projects={projects}
          onClose={() => setNewTopicOpen(false)}
          onCreate={async (title, projectIds, extraPath) => {
            const created = await api.createTopic({
              title,
              projectIds,
              projectPaths: extraPath ? [extraPath] : [],
            });
            setNewTopicOpen(false);
            await refreshProjects();
            await refreshTopics();
            setActiveTopicId(created.id);
          }}
        />
      )}
    </div>
  );
}
