import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import type { Topic } from "../src/lib/api.ts";
import { setPrimaryProject } from "../src/lib/topicProjects.ts";

const project = (id: string) => ({ id, name: id, path: "/repos/" + id, createdAt: "" });

test("link and promote on the target topic, retaining existing references only once", async (t) => {
  const writes: string[][] = [];
  const updated: Topic[] = [];
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/v1/topics/other%2Ftopic/projects");
    assert.equal(init.method, "PUT");
    const body = JSON.parse(String(init.body));
    assert.deepEqual(Object.keys(body), ["projectIds"]);
    writes.push(body.projectIds);
    return Response.json({ id: "other/topic", projects: body.projectIds.map(project), groupName: "" });
  });
  const id = "other/topic";
  const save = (topic: Topic) => updated.push(topic);
  const current = () => updated.at(-1);
  await setPrimaryProject({ id, projects: [] }, "a", save, current);
  await setPrimaryProject({ id, projects: ["a", "b", "c"].map(project) }, "c", save, current);
  await setPrimaryProject(updated[1], "c", save, current);
  await setPrimaryProject(updated[1], "", save, current);
  await setPrimaryProject(updated[1], "d", save, current);
  assert.deepEqual(writes, [["a"], ["c", "a", "b"], ["d", "c", "a", "b"]]);
  assert.deepEqual(updated.map((topic) => topic.projects[0].id), ["a", "c", "d"]);
});

test("rejected saves never replace the sidebar topic", async (t) => {
  t.mock.method(globalThis, "fetch", async () => Response.json({ error: "rejected" }, { status: 409 }));
  const update = t.mock.fn();
  await assert.rejects(setPrimaryProject({ id: "t", projects: [] }, "a", update, () => undefined), /rejected/);
  assert.equal(update.mock.callCount(), 0);
});

test("a successful PUT with a missing target must not confirm or replace the topic", async (t) => {
  const topic = { id: "other", projects: [project("old")] };
  const update = t.mock.fn();
  t.mock.method(globalThis, "fetch", async () => Response.json(topic));
  assert.equal(await setPrimaryProject(topic, "deleted", update, () => undefined), undefined);
  assert.equal(update.mock.callCount(), 0);
});

test("a late PUT cannot undo an archive, deletion, or newer change delivered by SSE", async (t) => {
  const original = { id: "t", projects: [project("old")] } as Topic;
  const saved = { ...original, projects: [project("new"), ...original.projects] };
  t.mock.method(globalThis, "fetch", async () => Response.json(saved));
  const update = t.mock.fn();
  for (const next of [undefined, { ...original, archived: true }, { ...original, projects: [project("newer")] }, saved]) {
    let current: Topic | undefined = original;
    const pending = setPrimaryProject(original, "new", update, () => current);
    current = next;
    assert.equal((await pending)?.id, next === saved ? "new" : undefined);
  }
  assert.equal(update.mock.callCount(), 0);
});

async function loadComponents(t: TestContext) {
  const vite = await createServer({
    configFile: false, server: { middlewareMode: true, hmr: false, watch: null },
    optimizeDeps: { noDiscovery: true }, esbuild: { jsx: "automatic" },
  });
  t.after(() => vite.close());
  return vite;
}

test("sidebar project dialog shows consequences, prevents busy saves and keeps a failed choice for retry", async (t) => {
  const vite = await loadComponents(t);
  const { TopicProjectForm } = await vite.ssrLoadModule("/src/components/sidebar/TopicProjectDialog.tsx");
  const projects = [project("old"), project("next")];
  const topic = { title: "Target", groupName: "Original group", projects };
  const render = (props: object) => renderToStaticMarkup(createElement(TopicProjectForm, {
    topic, projects, selected: "next", hasFamily: true, saving: false, ...props,
  }));
  const busy = render({ topic: { ...topic, status: "working" } });
  assert.match(busy, /role="status"/);
  assert.match(busy, /class="btn primary" disabled/);
  const retry = render({ failure: "Save conflict" });
  assert.match(retry, /role="alert"[^>]*>Save conflict/);
  assert.match(retry, /Original group/);
  assert.match(retry, /父子关系|Parent and child/);
  assert.match(retry, /参考项目|linked for reference/);
  assert.match(retry, /<code>\/repos\/next<\/code>/);
  assert.doesNotMatch(retry, /class="btn primary" disabled/);
  for (const available of [[], [projects[0]]]) {
    const empty = render({ projects: available, topic: { ...topic, projects: available } });
    assert.match(empty, /选择本地目录…|Choose local folder…/);
    assert.match(empty, /class="btn primary" disabled/);
  }
  const { relayClient } = await vite.ssrLoadModule("/src/lib/relayClient.ts");
  t.mock.method(relayClient, "isRemoteMode", () => true);
  const remote = render({ projects: [] });
  assert.doesNotMatch(remote, /fp-finder-action/);
  assert.match(remote, /主机上添加|on the host/);
});

test("project menu actions exclude archived, companion, friend and group topics and disable working topics", async (t) => {
  const vite = await loadComponents(t);
  const projects = [project("old")];
  const { TopicContextPrimaryActions } = await vite.ssrLoadModule("/src/ui/TopicContextMenu.tsx");
  const menu = (props: object) => renderToStaticMarkup(createElement(TopicContextPrimaryActions, {
    topic: { projects: [], ...props },
  }));
  assert.match(menu({}), /关联项目|Link project/);
  assert.match(menu({ projects }), /更换主项目|Change primary project/);
  assert.match(menu({ status: "working" }), /role="menuitem"[^>]*disabled[^>]*(请等话题空闲|Wait until)/);
  for (const externalKey of ["clowder:companion:daily", "clowder:friend:a", "friend:a", "clowder:group:g"]) {
    assert.doesNotMatch(menu({ externalKey }), /关联项目|Link project/);
    assert.doesNotMatch(menu({ externalKey, projects }), /更换主项目|Change primary project/);
  }
  assert.doesNotMatch(menu({ archived: true }), /关联项目|Link project/);
});
