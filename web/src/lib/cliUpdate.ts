import {
  api,
  subscribeGlobalEvents,
  type CLIUpdateSnapshot,
  type CLIUpdateStatus,
  type CLIWorkingTopicRef,
} from "./api.ts";

export interface CLIUpdateViewState {
  snapshot: CLIUpdateSnapshot;
  loaded: boolean;
  dismissed: boolean;
  actionError: string;
}

const DEFAULT_SNAPSHOT: CLIUpdateSnapshot = {
  clis: [],
  checking: false,
  updatableCount: 0,
  autoCheck: true,
};

const DISMISS_STORAGE_KEY = "clowder-cli-update-dismissed-v1";
const MIN_FOCUS_REFRESH_MS = 3 * 60_000;

function computeUpdatableSig(clis: CLIUpdateStatus[]): string {
  return clis
    .filter((c) => c.installed && c.updateAvailable && c.latest)
    .map((c) => `${c.id}:${c.latest}`)
    .sort()
    .join("|");
}

function loadDismissedSig(): string {
  try {
    return window.sessionStorage.getItem(DISMISS_STORAGE_KEY) || "";
  } catch {
    return "";
  }
}

function saveDismissedSig(sig: string): void {
  try {
    if (sig) window.sessionStorage.setItem(DISMISS_STORAGE_KEY, sig);
    else window.sessionStorage.removeItem(DISMISS_STORAGE_KEY);
  } catch {
    // ignore storage errors
  }
}

let state: CLIUpdateViewState = {
  snapshot: DEFAULT_SNAPSHOT,
  loaded: false,
  dismissed: false,
  actionError: "",
};

const listeners = new Set<() => void>();
let monitorRefs = 0;
let stopMonitorFn: (() => void) | null = null;
let lastFetchAtMs = 0;

function emit(): void {
  for (const fn of [...listeners]) fn();
}

function setState(patch: Partial<CLIUpdateViewState>): void {
  state = { ...state, ...patch };
  emit();
}

function applySnapshot(next: CLIUpdateSnapshot): void {
  const sig = computeUpdatableSig(next.clis || []);
  const dismissedSig = loadDismissedSig();
  const anyBusy =
    Boolean(next.batch?.running) ||
    (next.clis || []).some(
      (c) => c.state === "installing" || c.state === "updating" || c.state === "verifying",
    );
  const dismissed = Boolean(!anyBusy && sig && dismissedSig && dismissedSig === sig);
  setState({
    snapshot: next,
    loaded: true,
    dismissed,
  });
}

export function getCLIUpdateState(): CLIUpdateViewState {
  return state;
}

export function subscribeCLIUpdateState(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export async function fetchCLIUpdatesOnce(): Promise<CLIUpdateSnapshot | null> {
  lastFetchAtMs = Date.now();
  try {
    const snap = await api.getCLIUpdates();
    applySnapshot(snap);
    return snap;
  } catch {
    return null;
  }
}

export async function checkCLIUpdatesNow(force = true): Promise<CLIUpdateSnapshot | null> {
  setState({ actionError: "" });
  try {
    const snap = await api.checkCLIUpdates(force);
    applySnapshot(snap);
    return snap;
  } catch (err) {
    setState({ actionError: err instanceof Error ? err.message : String(err) });
    return null;
  }
}

export async function setCLIAutoCheck(enabled: boolean): Promise<void> {
  setState({ actionError: "" });
  const saved = await api.setCLIUpdateAutoCheck(enabled);
  setState({
    snapshot: { ...state.snapshot, autoCheck: saved.enabled },
  });
}

export async function upgradeOneCLI(
  id: string,
  force = false,
): Promise<{ ok: true } | { ok: false; workingTopics: CLIWorkingTopicRef[]; error: string }> {
  setState({ actionError: "", dismissed: false });
  try {
    const res = await api.upgradeCLI(id, force);
    if (!res.ok) {
      return res;
    }
    applySnapshot(res.snapshot);
    return { ok: true };
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    setState({ actionError: msg });
    return { ok: false, workingTopics: [], error: msg };
  }
}

export async function upgradeAllCLIsNow(force = false): Promise<void> {
  setState({ actionError: "", dismissed: false });
  try {
    const snap = await api.upgradeAllCLIs(force);
    applySnapshot(snap);
  } catch (err) {
    setState({ actionError: err instanceof Error ? err.message : String(err) });
  }
}

export async function installOneCLI(
  id: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  setState({ actionError: "", dismissed: false });
  try {
    const snap = await api.installCLI(id);
    applySnapshot(snap);
    return { ok: true };
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    setState({ actionError: msg });
    return { ok: false, error: msg };
  }
}

export function dismissCLIUpdateNotice(): void {
  const sig = computeUpdatableSig(state.snapshot.clis || []);
  if (sig) saveDismissedSig(sig);
  setState({ dismissed: true });
}

/** Test-only reset helper. */
export function resetCLIUpdateForTest(): void {
  lastFetchAtMs = 0;
  state = {
    snapshot: DEFAULT_SNAPSHOT,
    loaded: false,
    dismissed: false,
    actionError: "",
  };
  emit();
}

export function startCLIUpdateMonitor(): () => void {
  monitorRefs += 1;
  if (monitorRefs > 1 && stopMonitorFn) {
    return () => {
      monitorRefs = Math.max(0, monitorRefs - 1);
      if (monitorRefs === 0 && stopMonitorFn) {
        stopMonitorFn();
        stopMonitorFn = null;
      }
    };
  }

  void fetchCLIUpdatesOnce();

  const unsubGlobal = subscribeGlobalEvents({
    onCLIUpdateState: (snap) => applySnapshot(snap),
    onCLIUpdateAutoCheck: (enabled) => {
      setState({ snapshot: { ...state.snapshot, autoCheck: enabled } });
    },
    onReconnect: () => {
      void fetchCLIUpdatesOnce();
    },
  });

  const onVisible = () => {
    if (document.visibilityState !== "visible") return;
    if (Date.now() - lastFetchAtMs >= MIN_FOCUS_REFRESH_MS) {
      void fetchCLIUpdatesOnce();
    }
  };
  document.addEventListener("visibilitychange", onVisible);
  window.addEventListener("focus", onVisible);

  stopMonitorFn = () => {
    unsubGlobal();
    document.removeEventListener("visibilitychange", onVisible);
    window.removeEventListener("focus", onVisible);
  };

  return () => {
    monitorRefs = Math.max(0, monitorRefs - 1);
    if (monitorRefs === 0 && stopMonitorFn) {
      stopMonitorFn();
      stopMonitorFn = null;
    }
  };
}
