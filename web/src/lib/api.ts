export interface Agent {
  id: string;
  name: string;
  displayName: string;
  avatar: string;
  color: string;
  adapter: "claude" | "codex" | "gemini" | "mock" | string;
  model: string;
  role: string;
  persona: string;
  aliases: string[];
  available: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface Project {
  id: string;
  name: string;
  path: string;
  createdAt: string;
}

export type TopicStatus = "working" | "needs_reply" | "error" | "done";

export interface Topic {
  id: string;
  title: string;
  status: TopicStatus;
  statusNote: string;
  leadAgentId: string;
  projects: Project[];
  preferredAgentIds: string[];
  pinned: boolean;
  autoHopsUsed: number;
  createdAt: string;
  updatedAt: string;
}

export interface ToolEvent {
  id: string;
  type: "tool_use" | "tool_result";
  toolName: string;
  input?: string;
  output?: string;
  status?: string;
  timestamp: string;
}

export interface Usage {
  inputTokens?: number;
  outputTokens?: number;
  costUsd?: number;
}

export interface ActionIntent {
  action: "handoff" | "ask_human" | "parallel" | "done";
  targets?: string[];
  goal?: string;
  question?: string;
  options?: string[];
  thenNotify?: string;
}

export interface DecisionCard {
  question: string;
  options: string[];
  resolved?: string;
  resolvedBy?: string;
  resolvedAt?: string;
  resumeAgentId?: string;
}

export interface Message {
  id: string;
  topicId: string;
  seq: number;
  channel?: "public" | "dm";
  senderType: "user" | "agent" | "system";
  senderName?: string;
  agentId?: string;
  recipientAgentId?: string;
  content: string;
  thinking?: string;
  toolEvents?: ToolEvent[];
  action?: ActionIntent;
  decision?: DecisionCard;
  routingNote?: string;
  status: "streaming" | "complete" | "error" | "interrupted";
  triggerMessageId?: string;
  hopDepth?: number;
  usage?: Usage;
  errorText?: string;
  createdAt: string;
}

export interface FileDiff {
  project: string;
  path: string;
  status: string;
  added: number;
  removed: number;
  snippet: string;
}

export interface ChecklistItem {
  id: string;
  topicId: string;
  text: string;
  done: boolean;
  ownerId: string;
  sortOrder: number;
  createdAt: string;
  updatedAt: string;
}

export interface SceneSnapshot {
  topicId: string;
  diffs: FileDiff[];
  checklist: ChecklistItem[];
}

export interface Memory {
  scope: string;
  key: string;
  content: string;
  updatedBy: string;
  updatedAt: string;
}

export interface RoutingDecision {
  targetAgentIds: string[];
  steeredAgentIds?: string[];
  mode: "execute" | "ideate";
  critique: boolean;
  explicit: boolean;
  layer: string;
  reason?: string;
  confidence?: number;
}

export interface DecisionAPIConfig {
  enabled: boolean;
  baseUrl: string;
  apiKey?: string;
  hasApiKey: boolean;
  model: string;
  confidenceThreshold: number;
  maxAutoHops: number;
  routeAfterAgent: boolean;
  defaultLeadAgentId: string;
}

export interface DetectedHarness {
  id: string;
  label: string;
  binary: string;
  installed: boolean;
  path?: string;
  version?: string;
  models: string[];
}

export interface DirListing {
  path: string;
  parent: string;
  dirs: { name: string; path: string }[];
}

export interface TreeEntry {
  name: string;
  path: string;
  isDir: boolean;
}

export interface TreeListing {
  path: string;
  entries: TreeEntry[];
  truncated?: boolean;
}

export interface PickFolderResult {
  path?: string;
  name?: string;
  canceled?: boolean;
  unsupported?: boolean;
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
  });
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`;
    try {
      const data = (await res.json()) as { error?: string };
      if (data.error) msg = data.error;
    } catch {
      // ignore non-JSON
    }
    throw new Error(msg);
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export const api = {
  // Agents
  listAgents: () => req<{ agents: Agent[] }>("/api/v1/agents").then((r) => r.agents),
  createAgent: (a: Partial<Agent>) =>
    req<Agent>("/api/v1/agents", { method: "POST", body: JSON.stringify(a) }),
  updateAgent: (id: string, a: Partial<Agent>) =>
    req<Agent>(`/api/v1/agents/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(a) }),
  deleteAgent: (id: string) =>
    req<void>(`/api/v1/agents/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Projects
  listProjects: () => req<{ projects: Project[] }>("/api/v1/projects").then((r) => r.projects),
  createProject: (p: { name?: string; path: string }) =>
    req<Project>("/api/v1/projects", { method: "POST", body: JSON.stringify(p) }),
  deleteProject: (id: string) =>
    req<void>(`/api/v1/projects/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Topics
  listTopics: () => req<{ topics: Topic[] }>("/api/v1/topics").then((r) => r.topics),
  createTopic: (t: {
    title?: string;
    leadAgentId?: string;
    projectIds?: string[];
    projectPaths?: string[];
    preferredAgentIds?: string[];
  }) => req<Topic>("/api/v1/topics", { method: "POST", body: JSON.stringify(t) }),
  updateTopic: (id: string, patch: Partial<Topic>) =>
    req<Topic>(`/api/v1/topics/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(patch) }),
  setTopicProjects: (id: string, body: { projectIds?: string[]; projectPaths?: string[] }) =>
    req<Topic>(`/api/v1/topics/${encodeURIComponent(id)}/projects`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  deleteTopic: (id: string) =>
    req<void>(`/api/v1/topics/${encodeURIComponent(id)}`, { method: "DELETE" }),

  // Messages, Decisions & Routing
  listMessages: (topicId: string) =>
    req<{ messages: Message[]; activeAgents: string[] }>(
      `/api/v1/topics/${encodeURIComponent(topicId)}/messages`,
    ),
  postMessage: (topicId: string, content: string, senderName = "") =>
    req<{ message: Message; routing: RoutingDecision }>(
      `/api/v1/topics/${encodeURIComponent(topicId)}/messages`,
      { method: "POST", body: JSON.stringify({ content, senderName }) },
    ),
  resolveDecision: (topicId: string, msgId: string, option: string, resolvedBy = "") =>
    req<Message>(
      `/api/v1/topics/${encodeURIComponent(topicId)}/decisions/${encodeURIComponent(msgId)}/resolve`,
      { method: "POST", body: JSON.stringify({ option, resolvedBy }) },
    ),
  previewRouting: (topicId: string, content: string) =>
    req<RoutingDecision>(`/api/v1/topics/${encodeURIComponent(topicId)}/routing/preview`, {
      method: "POST",
      body: JSON.stringify({ content }),
    }),
  cancelTopic: (topicId: string, agentId?: string) =>
    req<{ canceled: boolean }>(`/api/v1/topics/${encodeURIComponent(topicId)}/cancel`, {
      method: "POST",
      body: JSON.stringify({ agentId: agentId ?? "" }),
    }),

  // Right Scene & Checklist
  getScene: (topicId: string) =>
    req<SceneSnapshot>(`/api/v1/topics/${encodeURIComponent(topicId)}/scene`),
  createChecklist: (topicId: string, text: string, ownerId = "") =>
    req<ChecklistItem>(`/api/v1/topics/${encodeURIComponent(topicId)}/checklist`, {
      method: "POST",
      body: JSON.stringify({ text, ownerId }),
    }),
  updateChecklist: (topicId: string, itemId: string, patch: { text?: string; done?: boolean; ownerId?: string }) =>
    req<ChecklistItem>(
      `/api/v1/topics/${encodeURIComponent(topicId)}/checklist/${encodeURIComponent(itemId)}`,
      { method: "PATCH", body: JSON.stringify(patch) },
    ),
  deleteChecklist: (topicId: string, itemId: string) =>
    req<void>(
      `/api/v1/topics/${encodeURIComponent(topicId)}/checklist/${encodeURIComponent(itemId)}`,
      { method: "DELETE" },
    ),

  // Memories & Decision Settings
  listMemories: (scopes?: string[]) => {
    const q = scopes && scopes.length > 0 ? `?scope=${encodeURIComponent(scopes.join(","))}` : "";
    return req<{ memories: Memory[] }>(`/api/v1/memories${q}`).then((r) => r.memories);
  },
  putMemory: (m: { scope: string; key: string; content: string }) =>
    req<Memory>("/api/v1/memories", { method: "PUT", body: JSON.stringify(m) }),
  deleteMemory: (scope: string, key: string) =>
    req<void>(`/api/v1/memories?scope=${encodeURIComponent(scope)}&key=${encodeURIComponent(key)}`, {
      method: "DELETE",
    }),

  getDecisionConfig: () => req<DecisionAPIConfig>("/api/v1/settings/decision"),
  saveDecisionConfig: (cfg: Partial<DecisionAPIConfig>) =>
    req<DecisionAPIConfig>("/api/v1/settings/decision", {
      method: "PUT",
      body: JSON.stringify(cfg),
    }),

  listHarnesses: (refresh = false) =>
    req<{ harnesses: DetectedHarness[] }>(
      `/api/v1/harnesses${refresh ? "?refresh=1" : ""}`,
    ).then((r) => r.harnesses),

  listDirs: (path?: string) =>
    req<DirListing>(`/api/v1/fs/dirs${path ? `?path=${encodeURIComponent(path)}` : ""}`),
  listTree: (path: string) =>
    req<TreeListing>(`/api/v1/fs/tree?path=${encodeURIComponent(path)}`),
  pickFolder: () =>
    req<PickFolderResult>("/api/v1/fs/pick", { method: "POST" }),
};

export interface TopicSSEHandlers {
  onMessageCreated?: (m: Message) => void;
  onDelta?: (d: { messageId: string; agentId: string; kind: "text" | "thinking"; text: string }) => void;
  onToolEvent?: (d: { messageId: string; agentId: string; event: ToolEvent }) => void;
  onMessageDone?: (m: Message) => void;
  onTopicUpdated?: (t: Topic) => void;
  onAgentStatus?: (d: { agentId: string; status: "working" | "idle"; messageId?: string }) => void;
  onSceneUpdated?: () => void;
  onReconnect?: () => void;
}

export function subscribeTopicEvents(topicId: string, h: TopicSSEHandlers): () => void {
  const es = new EventSource(`/api/v1/topics/${encodeURIComponent(topicId)}/events`);
  let openedOnce = false;

  es.addEventListener("ready", () => {
    if (openedOnce) h.onReconnect?.();
    openedOnce = true;
  });
  es.addEventListener("message_created", (e) => {
    h.onMessageCreated?.(JSON.parse((e as MessageEvent).data));
  });
  es.addEventListener("delta", (e) => {
    h.onDelta?.(JSON.parse((e as MessageEvent).data));
  });
  es.addEventListener("tool_event", (e) => {
    h.onToolEvent?.(JSON.parse((e as MessageEvent).data));
  });
  es.addEventListener("message_done", (e) => {
    h.onMessageDone?.(JSON.parse((e as MessageEvent).data));
  });
  es.addEventListener("topic_updated", (e) => {
    h.onTopicUpdated?.(JSON.parse((e as MessageEvent).data));
  });
  es.addEventListener("agent_status", (e) => {
    h.onAgentStatus?.(JSON.parse((e as MessageEvent).data));
  });
  es.addEventListener("scene_updated", () => {
    h.onSceneUpdated?.();
  });

  return () => es.close();
}

export const STATUS_META: Record<
  TopicStatus,
  { label: string; color: string; tint: string; ink: string }
> = {
  needs_reply: {
    label: "等你回复",
    color: "#c47f17",
    tint: "rgba(196, 127, 23, 0.12)",
    ink: "#8a5708",
  },
  error: {
    label: "出错了",
    color: "#d94343",
    tint: "rgba(217, 67, 67, 0.11)",
    ink: "#b32626",
  },
  working: {
    label: "干活中",
    color: "#2383e2",
    tint: "rgba(35, 131, 226, 0.11)",
    ink: "#155ba1",
  },
  done: {
    label: "已完成",
    color: "#0f7b6c",
    tint: "rgba(15, 123, 108, 0.1)",
    ink: "#0b5c51",
  },
};
