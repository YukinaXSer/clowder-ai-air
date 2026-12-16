import assert from "node:assert/strict";
import test from "node:test";
import {
  applyAppUpdate,
  checkForAppUpdate,
  closeUpdateModal,
  dismissUpdateNotice,
  getAppUpdateState,
  openUpdateModal,
  resetAppUpdateForTest,
  setAutoCheck,
} from "../src/lib/appUpdate.ts";
import { setDesktopBridgeForTest } from "../src/lib/desktopBridge.ts";

function installMockGlobals(fetchImpl: typeof fetch) {
  const storage = new Map<string, string>();
  const origWindow = (globalThis as Record<string, unknown>).window;
  const origFetch = globalThis.fetch;

  (globalThis as Record<string, unknown>).window = {
    location: { reload: () => {} },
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

test("appUpdate checks, dismisses, reopens, and applies via desktop bridge", async () => {
  let applyCalled = 0;
  const cleanup = installMockGlobals((async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.endsWith("/update/check") && init?.method === "POST") {
      return new Response(
        JSON.stringify({
          managed: true,
          runtimeKind: "desktop",
          currentVersion: "v0.14.1",
          state: "available",
          available: true,
          latestVersion: "v0.15.0",
          releaseBody: "### 新功能\n- 底部弹出更新通知",
          canSelfUpdate: true,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (url.endsWith("/update/apply") && init?.method === "POST") {
      applyCalled += 1;
      return new Response(
        JSON.stringify({
          managed: true,
          runtimeKind: "desktop",
          currentVersion: "v0.14.1",
          state: "downloading",
          available: true,
          latestVersion: "v0.15.0",
          canSelfUpdate: true,
        }),
        { status: 202, headers: { "Content-Type": "application/json" } },
      );
    }
    return new Response("not found", { status: 404 });
  }) as typeof fetch);

  try {
    resetAppUpdateForTest();
    setDesktopBridgeForTest({
      bridgeUrl: "http://127.0.0.1:49999",
      token: "tok",
      platform: "darwin",
      canOpenSettings: true,
      supportsUpdate: true,
    });

    const checked = await checkForAppUpdate();
    assert.ok(checked?.available);
    assert.equal(checked?.latestVersion, "v0.15.0");
    assert.equal(getAppUpdateState().dismissed, false);

    // Dismiss hides pill and closes modal
    openUpdateModal();
    assert.equal(getAppUpdateState().modalOpen, true);
    dismissUpdateNotice();
    assert.equal(getAppUpdateState().dismissed, true);
    assert.equal(getAppUpdateState().modalOpen, false);

    // Manual re-open and apply transitions into downloading
    openUpdateModal();
    await applyAppUpdate();
    assert.equal(applyCalled, 1);
    assert.equal(getAppUpdateState().status.state, "downloading");
    assert.equal(getAppUpdateState().dismissed, false);

    closeUpdateModal();
    assert.equal(getAppUpdateState().modalOpen, false);
  } finally {
    setDesktopBridgeForTest(null);
    resetAppUpdateForTest();
    cleanup();
  }
});

test("appUpdate falls back to server /api/v1/update endpoints in browser mode", async () => {
  let checkCalled = 0;
  let applyCalled = 0;
  const cleanup = installMockGlobals((async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url === "/api/v1/update/check" && init?.method === "POST") {
      checkCalled += 1;
      return new Response(
        JSON.stringify({
          managed: true,
          runtimeKind: "server",
          currentVersion: "v0.14.1",
          state: "available",
          available: true,
          latestVersion: "v0.15.1",
          canSelfUpdate: true,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (url === "/api/v1/update/apply" && init?.method === "POST") {
      applyCalled += 1;
      return new Response(
        JSON.stringify({
          managed: true,
          runtimeKind: "server",
          currentVersion: "v0.14.1",
          state: "downloading",
          available: true,
          latestVersion: "v0.15.1",
          canSelfUpdate: true,
        }),
        { status: 202, headers: { "Content-Type": "application/json" } },
      );
    }
    return new Response("not found", { status: 404 });
  }) as typeof fetch);

  try {
    resetAppUpdateForTest();
    setDesktopBridgeForTest(null);

    const res = await checkForAppUpdate({ openModalOnAvailable: true });
    assert.equal(checkCalled, 1);
    assert.equal(res?.latestVersion, "v0.15.1");
    assert.equal(getAppUpdateState().modalOpen, true);

    await applyAppUpdate();
    assert.equal(applyCalled, 1);
    assert.equal(getAppUpdateState().status.state, "downloading");
  } finally {
    resetAppUpdateForTest();
    cleanup();
  }
});

test("automatic checks require an enabled preference, manual checks remain available", async () => {
  const calls: string[] = [];
  const cleanup = installMockGlobals(async (input, init) => {
    if (String(input) === "/api/v1/update/auto-check") {
      assert.equal(init?.method, "PUT");
      return Response.json(JSON.parse(String(init?.body)));
    }
    calls.push(String(input));
    return Response.json({ state: "up_to_date", available: false });
  });
  try {
    resetAppUpdateForTest();
    setDesktopBridgeForTest(null);
    await checkForAppUpdate({ silent: true });
    await setAutoCheck(false);
    await checkForAppUpdate({ silent: true });
    assert.deepEqual(calls, []);
    await checkForAppUpdate();
    await setAutoCheck(true);
    await checkForAppUpdate({ silent: true });
    await setAutoCheck(false);
    await checkForAppUpdate({ silent: true });
    assert.deepEqual(calls, ["/api/v1/update/check", "/api/v1/update/check?automatic=1"]);

    // Desktop bridge also passes ?automatic=1 for silent checks and respects autoCheck.
    setDesktopBridgeForTest({
      bridgeUrl: "http://127.0.0.1:49999",
      token: "tok",
      platform: "windows",
      canOpenSettings: false,
      supportsUpdate: true,
    });
    await checkForAppUpdate({ silent: true });
    await setAutoCheck(true);
    await checkForAppUpdate({ silent: true });
    assert.deepEqual(calls, [
      "/api/v1/update/check",
      "/api/v1/update/check?automatic=1",
      "http://127.0.0.1:49999/update/check?automatic=1",
    ]);
  } finally {
    setDesktopBridgeForTest(null);
    resetAppUpdateForTest();
    cleanup();
  }
});
