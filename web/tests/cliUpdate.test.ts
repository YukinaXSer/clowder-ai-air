import assert from "node:assert/strict";
import test from "node:test";
import {
  checkCLIUpdatesNow,
  dismissCLIUpdateNotice,
  fetchCLIUpdatesOnce,
  getCLIUpdateState,
  installOneCLI,
  resetCLIUpdateForTest,
  setCLIAutoCheck,
  upgradeOneCLI,
} from "../src/lib/cliUpdate.ts";

function installMockGlobals(fetchImpl: typeof fetch) {
  const storage = new Map<string, string>();
  const origWindow = (globalThis as Record<string, unknown>).window;
  const origFetch = globalThis.fetch;

  (globalThis as Record<string, unknown>).window = {
    sessionStorage: {
      getItem: (k: string) => storage.get(k) ?? null,
      setItem: (k: string, v: string) => storage.set(k, v),
      removeItem: (k: string) => storage.delete(k),
    },
    setTimeout: globalThis.setTimeout.bind(globalThis),
    clearTimeout: globalThis.clearTimeout.bind(globalThis),
  };
  globalThis.fetch = fetchImpl;

  return () => {
    (globalThis as Record<string, unknown>).window = origWindow;
    globalThis.fetch = origFetch;
  };
}

test("cliUpdate fetches, dismisses by version signature, and re-surfaces on newer version", async () => {
  let latestClaude = "2.1.348";
  const cleanup = installMockGlobals((async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.includes("/api/v1/cli-updates") && (!init?.method || init.method === "GET")) {
      return new Response(
        JSON.stringify({
          autoCheck: true,
          checking: false,
          updatableCount: 1,
          clis: [
            {
              id: "claude",
              label: "Claude Code",
              binary: "claude",
              installed: true,
              version: "2.1.341",
              latest: latestClaude,
              updateAvailable: true,
              state: "idle",
            },
          ],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (url.includes("/api/v1/cli-updates/auto-check") && init?.method === "PUT") {
      return new Response(JSON.stringify({ enabled: false }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (url.includes("/api/v1/cli-updates/check") && init?.method === "POST") {
      return new Response(
        JSON.stringify({
          autoCheck: true,
          checking: false,
          updatableCount: 1,
          clis: [
            {
              id: "claude",
              label: "Claude Code",
              binary: "claude",
              installed: true,
              version: "2.1.341",
              latest: latestClaude,
              updateAvailable: true,
              state: "idle",
            },
          ],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (url.includes("/api/v1/cli-updates/codex/upgrade") && init?.method === "POST") {
      const parsed = JSON.parse(String(init.body || "{}")) as { force?: boolean };
      if (!parsed.force) {
        return new Response(
          JSON.stringify({
            code: "working_topics",
            error: "Codex 正在被使用中",
            workingTopics: [{ topicId: "t1", title: "测试话题" }],
          }),
          { status: 409, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(
        JSON.stringify({
          autoCheck: true,
          checking: false,
          updatableCount: 0,
          clis: [],
        }),
        { status: 202, headers: { "Content-Type": "application/json" } },
      );
    }
    if (url.includes("/api/v1/cli-updates/gemini/install") && init?.method === "POST") {
      return new Response(
        JSON.stringify({
          autoCheck: true,
          checking: false,
          updatableCount: 0,
          clis: [
            {
              id: "gemini",
              label: "Gemini CLI",
              binary: "gemini",
              installed: false,
              updateAvailable: false,
              state: "installing",
              step: "正在运行 npm…",
              progress: 20,
              install: {
                canInstall: true,
                method: "npm",
                methodLabel: "npm",
                source: "npmjs.org",
                command: "npm install -g @google/gemini-cli",
                terminalLabel: "终端",
              },
            },
          ],
        }),
        { status: 202, headers: { "Content-Type": "application/json" } },
      );
    }
    return new Response("not found", { status: 404 });
  }) as typeof fetch);

  try {
    resetCLIUpdateForTest();
    await fetchCLIUpdatesOnce();
    assert.equal(getCLIUpdateState().loaded, true);
    assert.equal(getCLIUpdateState().dismissed, false);

    // Dismissing hides the same updatable signature across subsequent polls.
    dismissCLIUpdateNotice();
    assert.equal(getCLIUpdateState().dismissed, true);
    await fetchCLIUpdatesOnce();
    assert.equal(getCLIUpdateState().dismissed, true);

    // A newer release changes the signature and re-surfaces the notice.
    latestClaude = "2.1.349";
    await checkCLIUpdatesNow(true);
    assert.equal(getCLIUpdateState().dismissed, false);

    // Working-topic 409 conflict returns structured topics without throwing.
    const blocked = await upgradeOneCLI("codex", false);
    assert.equal(blocked.ok, false);
    if (!blocked.ok) {
      assert.equal(blocked.workingTopics.length, 1);
      assert.equal(blocked.workingTopics[0].topicId, "t1");
    }

    const forced = await upgradeOneCLI("codex", true);
    assert.equal(forced.ok, true);

    await setCLIAutoCheck(false);
    assert.equal(getCLIUpdateState().snapshot.autoCheck, false);

    const instRes = await installOneCLI("gemini");
    assert.equal(instRes.ok, true);
    assert.equal(getCLIUpdateState().snapshot.clis[0]?.state, "installing");
    assert.equal(getCLIUpdateState().snapshot.clis[0]?.progress, 20);
  } finally {
    resetCLIUpdateForTest();
    cleanup();
  }
});
