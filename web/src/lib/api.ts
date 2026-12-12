export interface Agent {
  id: string;
  name: string;
  displayName: string;
  color: string;
  adapter: "claude" | "codex" | "gemini" | "mock" | string;
  model: string;
  role: string;
  persona: string;
  restrictions: string[];
  aliases: string[];
  available: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface Thread {
  id: string;
  title: string;
  projectPath: string;
  preferredAgentIds: string[];
  pinned: boolean;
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

export interface Message {
  id: string;
  threadId: string;
  seq: number;
  senderType: "user" | "agent" | "system";
  agentId?: string;
  content: string;
  thinking?: string;
  toolEvents?: ToolEvent[];
  status: "streaming" | "complete" | "error" | "interrupted";
  triggerMessageId?: string;
  a2aDepth?: number;
  usage?: Usage;
  errorText?: string;
  createdAt: string;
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
  mode: "execute" | "ideate";
  critique: boolean;
  explicit: boolean;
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
      // ignore non-JSON errors
    }
    throw new Error(msg);
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export const api = {
  listAgents: () => req<{ agents: Agent[] }>("/api/v1/agents").then((r) => r.agents),
  createAgent: (a: Partial<Agent>) =>
    req<Agent>("/api/v1/agents", { method: "POST", body: JSON.stringify(a) }),
  updateAgent: (id: string, a: Partial<Agent>) =>
    req<Agent>(`/api/v1/agents/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(a) }),
  deleteAgent: (id: string) =>
    req<void>(`/api/v1/agents/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listThreads: () => req<{ threads: Thread[] }>("/api/v1/threads").then((r) => r.threads),
  createThread: (t: { title?: string; projectPath?: string; preferredAgentIds?: string[] }) =>
    req<Thread>("/api/v1/threads", { method: "POST", body: JSON.stringify(t) }),
  updateThread: (id: string, patch: Partial<Thread>) =>
    req<Thread>(`/api/v1/threads/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify(patch) }),
  deleteThread: (id: string) =>
    req<void>(`/api/v1/threads/${encodeURIComponent(id)}`, { method: "DELETE" }),

  listMessages: (threadId: string) =>
    req<{ messages: Message[]; activeAgents: string[] }>(
      `/api/v1/threads/${encodeURIComponent(threadId)}/messages`,
    ),
  postMessage: (threadId: string, content: string) =>
    req<{ message: Message; routing: RoutingDecision }>(
      `/api/v1/threads/${encodeURIComponent(threadId)}/messages`,
      { method: "POST", body: JSON.stringify({ content }) },
    ),
  previewRouting: (threadId: string, content: string) =>
    req<RoutingDecision>(`/api/v1/threads/${encodeURIComponent(threadId)}/routing/preview`, {
      method: "POST",
      body: JSON.stringify({ content }),
    }),
  cancelThread: (threadId: string, agentId?: string) =>
    req<{ canceled: boolean }>(`/api/v1/threads/${encodeURIComponent(threadId)}/cancel`, {
      method: "POST",
      body: JSON.stringify({ agentId: agentId ?? "" }),
    }),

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
};

export interface ThreadSSEHandlers {
  onMessageCreated?: (m: Message) => void;
  onDelta?: (d: { messageId: string; agentId: string; kind: "text" | "thinking"; text: string }) => void;
  onToolEvent?: (d: { messageId: string; agentId: string; event: ToolEvent }) => void;
  onMessageDone?: (m: Message) => void;
  onAgentStatus?: (d: { agentId: string; status: "working" | "idle"; messageId?: string }) => void;
  onReconnect?: () => void;
}

export function subscribeThreadEvents(threadId: string, h: ThreadSSEHandlers): () => void {
  const es = new EventSource(`/api/v1/threads/${encodeURIComponent(threadId)}/events`);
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
  es.addEventListener("agent_status", (e) => {
    h.onAgentStatus?.(JSON.parse((e as MessageEvent).data));
  });

  return () => es.close();
}
