import test from "node:test";
import assert from "node:assert/strict";
import { topicsApi } from "../src/lib/api/topics.ts";

test("a project move previews first, only confirming the reviewed selection for the clicked topic", async (t) => {
  const requests: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/v1/topics/right%2Fclicked/project-move");
    assert.equal(init.method, "POST");
    requests.push(JSON.parse(String(init.body)));
    return Response.json({ token: "preview-" + requests.length });
  });
  const preview = await topicsApi.previewTopicMove("right/clicked", "dest");
  const withFiles = await topicsApi.previewTopicMove("right/clicked", "dest", { token: preview.token, pick: "folder" });
  await topicsApi.moveTopic("right/clicked", "dest", withFiles.token, false);
  assert.deepEqual(requests, [
    { projectId: "dest" },
    { projectId: "dest", token: "preview-1", pick: "folder" },
    { projectId: "dest", token: "preview-2", moveOriginals: false, confirm: true },
  ]);
});
