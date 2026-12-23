import { api, type Project, type Topic } from "./api.ts";

export async function setPrimaryProject(
  topic: Pick<Topic, "id" | "projects">,
  projectId: string,
  onUpdated: (updated: Topic) => void,
  current: () => Topic | undefined,
): Promise<Project | undefined> {
  if (!projectId || topic.projects[0]?.id === projectId) return;
  const before = current();
  const projectIds = [...new Set([projectId, ...topic.projects.map((p) => p.id)])];
  const updated = await api.setTopicProjects(topic.id, { projectIds });
  // A local PUT can succeed while skipping a project that was just removed.
  if (updated.id !== topic.id || updated.projects[0]?.id !== projectId) return;
  // An SSE update (including archive or deletion) may already have superseded the PUT.
  const latest = current();
  if (latest !== before) {
    return !latest?.archived && latest?.projects[0]?.id === projectId ? latest.projects[0] : undefined;
  }
  onUpdated(updated);
  return updated.projects[0];
}
