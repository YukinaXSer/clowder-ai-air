#!/usr/bin/env node
/**
 * Real-browser frontend feel & rendering benchmark via native Chrome DevTools Protocol (CDP).
 * Zero third-party dependencies (requires Node 22+ native WebSocket & local Chrome/Edge/Chromium).
 *
 * Scenarios measured against the real built `web/dist`:
 *   1. Cold Boot -> Interactive (TTI, initial DOM nodes, JS Heap, Layouts)
 *   2. Heavy Topic Switch x5 median (80 rich Markdown + tool-event messages, double-rAF painted)
 *   3. Timeline Scroll Jank (FPS, frame P95/Max, LongTasks)
 *   4. 4-Way Concurrent Streaming Burst (TTFT, FPS, P95/Max frame, LongTasks/TBT, JS Heap peak & post-GC)
 *   5. Post-Stream Idle 5s (idle ScriptDuration, LongTasks, renderer CPU%)
 *
 * Usage:
 *   node scripts/bench/web_perf.mjs [--dist web/dist] [--chrome /path/to/chrome] [--save web-before.json]
 *   node scripts/bench/web_perf.mjs --compare web-before.json web-after.json
 */
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { startWebFixtureServer } from "./web_fixture_server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "../..");

function parseArgs(argv) {
  const opts = { dist: "", chrome: process.env.CLOWDER_BENCH_CHROME || "", save: "", compare: null };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === "--dist" && argv[i + 1]) opts.dist = path.resolve(argv[++i]);
    else if (a === "--chrome" && argv[i + 1]) opts.chrome = argv[++i];
    else if (a === "--save" && argv[i + 1]) opts.save = path.resolve(argv[++i]);
    else if (a === "--compare" && argv[i + 1] && argv[i + 2]) opts.compare = [argv[++i], argv[++i]];
  }
  return opts;
}

function resolveDistDir(explicit) {
  if (explicit && fs.existsSync(path.join(explicit, "index.html"))) return explicit;
  const candidates = [
    path.join(ROOT, "web", "dist"),
    path.join(ROOT, "internal", "server", "webdist"),
  ];
  for (const dir of candidates) {
    if (fs.existsSync(path.join(dir, "index.html"))) return dir;
  }
  throw new Error("Missing built web/dist/index.html. Run `make build-web` first or pass --dist <dir>.");
}

function findChromeBinary(explicit) {
  if (explicit && fs.existsSync(explicit)) return explicit;
  const candidates =
    process.platform === "darwin"
      ? [
          "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
          "/Applications/Chromium.app/Contents/MacOS/Chromium",
          "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
        ]
      : process.platform === "win32"
        ? [
            "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
            "C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe",
            "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
          ]
        : ["/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error("No local Chrome/Chromium/Edge binary found. Pass --chrome <path> or set CLOWDER_BENCH_CHROME.");
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const median = (vals) => {
  const s = [...vals].sort((a, b) => a - b);
  const m = Math.floor(s.length / 2);
  return s.length % 2 === 1 ? s[m] : (s[m - 1] + s[m]) / 2;
};

class CDPClient {
  constructor(wsURL) {
    this.ws = new WebSocket(wsURL);
    this.seq = 1;
    this.pending = new Map();
    this.events = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", resolve, { once: true });
      this.ws.addEventListener("error", reject, { once: true });
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(String(ev.data));
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)));
        else resolve(msg.result);
      } else if (msg.method) {
        const list = this.events.get(msg.method);
        if (list) for (const fn of list) fn(msg.params);
      }
    });
  }
  on(method, fn) {
    if (!this.events.has(method)) this.events.set(method, []);
    this.events.get(method).push(fn);
  }
  async send(method, params = {}) {
    await this.ready;
    const id = this.seq++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }
  async evalJS(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true,
    });
    if (res.exceptionDetails) {
      throw new Error(`Page eval error: ${res.exceptionDetails.text || JSON.stringify(res.exceptionDetails)}`);
    }
    return res.result?.value;
  }
  async getMetrics() {
    const { metrics } = await this.send("Performance.getMetrics");
    const map = {};
    for (const m of metrics) map[m.name] = m.value;
    return map;
  }
  close() {
    try { this.ws.close(); } catch {}
  }
}

async function launchChrome(chromeBin, profileDir) {
  const proc = spawn(
    chromeBin,
    [
      "--headless=new",
      "--disable-gpu-sandbox",
      "--no-first-run",
      "--no-default-browser-check",
      "--remote-debugging-port=0",
      "--window-size=1440,900",
      "--enable-precise-memory-info",
      "--js-flags=--expose-gc",
      `--user-data-dir=${profileDir}`,
      "about:blank",
    ],
    { stdio: ["ignore", "pipe", "pipe"] },
  );

  const wsURL = await new Promise((resolve, reject) => {
    let stderr = "";
    const timer = setTimeout(() => reject(new Error(`Chrome DevTools startup timeout:\n${stderr}`)), 15_000);
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString("utf8");
      const m = stderr.match(/DevTools listening on (ws:\/\/\S+)/);
      if (m) {
        clearTimeout(timer);
        resolve(m[1]);
      }
    });
    proc.once("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Chrome exited early (${code}):\n${stderr}`));
    });
  });

  const debugPort = new URL(wsURL).port;
  const targets = await (await fetch(`http://127.0.0.1:${debugPort}/json/list`)).json();
  const pageTarget = targets.find((t) => t.type === "page") || targets[0];
  return { proc, pageWsURL: pageTarget.webSocketDebuggerUrl };
}

function parsePsElapsedSeconds(raw) {
  // Parses POSIX/macOS ps `time=` formats: MM:SS.cc, HH:MM:SS, or D-HH:MM:SS.
  let days = 0;
  let rest = raw.trim();
  const dash = rest.indexOf("-");
  if (dash >= 0) {
    days = Number(rest.slice(0, dash)) || 0;
    rest = rest.slice(dash + 1);
  }
  const parts = rest.split(":").map(Number);
  if (parts.some((n) => !Number.isFinite(n))) return 0;
  let secs = 0;
  if (parts.length === 2) secs = parts[0] * 60 + parts[1];
  else if (parts.length === 3) secs = parts[0] * 3600 + parts[1] * 60 + parts[2];
  return days * 86400 + secs;
}

function sampleProcessTreeCpuSeconds(rootPid) {
  if (process.platform === "win32") return 0;
  try {
    const out = execFileSync("ps", ["-axo", "pid=,ppid=,time="], { encoding: "utf8" });
    const rows = out
      .trim()
      .split(/\r?\n/)
      .map((l) => l.trim().split(/\s+/))
      .filter((p) => p.length >= 3)
      .map((p) => ({ pid: Number(p[0]), ppid: Number(p[1]), secs: parsePsElapsedSeconds(p[2]) }));
    const family = new Set([rootPid]);
    let changed = true;
    while (changed) {
      changed = false;
      for (const r of rows) {
        if (family.has(r.ppid) && !family.has(r.pid)) {
          family.add(r.pid);
          changed = true;
        }
      }
    }
    return rows.filter((r) => family.has(r.pid)).reduce((s, r) => s + r.secs, 0);
  } catch {
    return 0;
  }
}

const FRAME_TRACKER_INIT = `
(() => {
  window.__bench = {
    frames: [],
    longTasks: [],
    rafId: 0,
    running: false,
    start() {
      this.frames = [];
      this.longTasks = [];
      this.running = true;
      let prev = performance.now();
      const tick = (now) => {
        if (!this.running) return;
        this.frames.push(now - prev);
        prev = now;
        this.rafId = requestAnimationFrame(tick);
      };
      this.rafId = requestAnimationFrame(tick);
    },
    stop() {
      this.running = false;
      cancelAnimationFrame(this.rafId);
      const deltas = this.frames.slice(1);
      const sorted = [...deltas].sort((a, b) => a - b);
      const avg = deltas.length ? deltas.reduce((s, x) => s + x, 0) / deltas.length : 0;
      const p95 = sorted.length ? sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * 0.95))] : 0;
      const max = sorted.length ? sorted[sorted.length - 1] : 0;
      const fps = avg > 0 ? 1000 / avg : 0;
      const tbt = this.longTasks.reduce((s, d) => s + Math.max(0, d - 50), 0);
      return {
        frameCount: deltas.length,
        fps: Number(fps.toFixed(1)),
        frameP95Ms: Number(p95.toFixed(1)),
        frameMaxMs: Number(max.toFixed(1)),
        longTaskCount: this.longTasks.length,
        tbtMs: Number(tbt.toFixed(1)),
      };
    },
  };
  if (typeof PerformanceObserver !== "undefined") {
    try {
      new PerformanceObserver((list) => {
        for (const e of list.getEntries()) {
          if (window.__bench.running || window.__bench.passiveLongTasks) {
            window.__bench.longTasks.push(e.duration);
          }
        }
      }).observe({ type: "longtask", buffered: false });
    } catch {}
  }
})();
`;

async function waitForSelector(cdp, selector, timeoutMs = 15_000) {
  const start = performance.now();
  while (performance.now() - start < timeoutMs) {
    const found = await cdp.evalJS(`Boolean(document.querySelector(${JSON.stringify(selector)}))`);
    if (found) return performance.now() - start;
    await sleep(15);
  }
  throw new Error(`Timed out waiting for selector: ${selector}`);
}

async function runBenchmarks(distDir, chromeBin) {
  const fx = await startWebFixtureServer(distDir);
  const profileDir = fs.mkdtempSync(path.join(os.tmpdir(), "clowder-web-bench-"));
  const { proc, pageWsURL } = await launchChrome(chromeBin, profileDir);
  const cdp = new CDPClient(pageWsURL);
  const pageErrors = [];

  try {
    await cdp.send("Page.enable");
    await cdp.send("Runtime.enable");
    await cdp.send("Performance.enable");
    cdp.on("Runtime.exceptionThrown", (p) => {
      pageErrors.push(p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || "unknown");
    });

    // 1. Cold Boot -> Interactive
    const bootStart = performance.now();
    await cdp.send("Page.navigate", { url: fx.baseURL });
    await waitForSelector(cdp, '[data-topic-id="tp-heavy-a"]');
    await waitForSelector(cdp, '[data-scroll-anchor="tp-heavy-a-m-080"]');
    await cdp.evalJS("new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))");
    const bootInteractiveMs = performance.now() - bootStart;
    const bootMetrics = await cdp.getMetrics();
    await cdp.evalJS(FRAME_TRACKER_INIT);

    // 2. Heavy Topic Switch (5 alternating switches between two 80-message rich topics)
    const switchTimes = [];
    const switchTbt = [];
    const switchLayouts = [];
    const switchStyles = [];
    const targets = [
      { topicId: "tp-heavy-b", lastAnchor: "tp-heavy-b-m-080" },
      { topicId: "tp-heavy-a", lastAnchor: "tp-heavy-a-m-080" },
      { topicId: "tp-heavy-b", lastAnchor: "tp-heavy-b-m-080" },
      { topicId: "tp-heavy-a", lastAnchor: "tp-heavy-a-m-080" },
      { topicId: "tp-heavy-b", lastAnchor: "tp-heavy-b-m-080" },
    ];
    for (const t of targets) {
      const m0 = await cdp.getMetrics();
      await cdp.evalJS("window.__bench.start()");
      const t0 = performance.now();
      await cdp.evalJS(`document.querySelector('[data-topic-id="${t.topicId}"]')?.click()`);
      await waitForSelector(cdp, `[data-scroll-anchor="${t.lastAnchor}"]`);
      await cdp.evalJS("new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))");
      switchTimes.push(performance.now() - t0);
      const swFrame = await cdp.evalJS("window.__bench.stop()");
      const m1 = await cdp.getMetrics();
      switchTbt.push(swFrame.tbtMs);
      switchLayouts.push((m1.LayoutCount || 0) - (m0.LayoutCount || 0));
      switchStyles.push((m1.RecalcStyleCount || 0) - (m0.RecalcStyleCount || 0));
      await sleep(120);
    }

    // 3. Timeline Scroll Jank (10 steps across heavy topic)
    await cdp.evalJS("window.__bench.start()");
    await cdp.evalJS(`
      (async () => {
        const anchor = document.querySelector('[data-scroll-anchor]');
        let scroller = anchor?.parentElement;
        while (scroller && scroller !== document.body) {
          const st = getComputedStyle(scroller);
          if (/(auto|scroll)/.test(st.overflowY) && scroller.scrollHeight > scroller.clientHeight + 20) break;
          scroller = scroller.parentElement;
        }
        if (!scroller || scroller === document.body) return;
        const maxTop = scroller.scrollHeight - scroller.clientHeight;
        for (let i = 0; i < 10; i++) {
          scroller.scrollTop = i % 2 === 0 ? Math.round((maxTop * i) / 10) : Math.round(maxTop * (1 - i / 10));
          await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
        }
        scroller.scrollTop = maxTop;
      })()
    `);
    const scrollStats = await cdp.evalJS("window.__bench.stop()");

    // 4. 4-Way Concurrent Streaming Burst on active topic (tp-heavy-b)
    for (let i = 0; i < 40 && !fx.hasTopicSubscriber("tp-heavy-b"); i += 1) await sleep(50);
    await cdp.send("HeapProfiler.collectGarbage");
    const preStream = await cdp.getMetrics();
    await cdp.evalJS("window.__bench.start()");

    let peakHeapBytes = preStream.JSHeapUsedSize || 0;
    const heapSampler = setInterval(async () => {
      try {
        const m = await cdp.getMetrics();
        if ((m.JSHeapUsedSize || 0) > peakHeapBytes) peakHeapBytes = m.JSHeapUsedSize;
      } catch {}
    }, 250);

    const ttftPromise = cdp.evalJS(`
      new Promise((resolve) => {
        const check = () => {
          if (document.body.innerText.includes("FIRST_TOKEN_MARK_0")) {
            resolve(performance.now());
            return;
          }
          requestAnimationFrame(check);
        };
        requestAnimationFrame(check);
      })
    `);
    const browserNowBefore = await cdp.evalJS("performance.now()");
    const hostNowBefore = performance.now();
    const burstRes = await fx.runFourWayStreamBurst("tp-heavy-b", { waves: 160, intervalMs: 25 });
    const firstTokenBrowserMs = await ttftPromise;
    await sleep(200);
    clearInterval(heapSampler);

    const streamStats = await cdp.evalJS("window.__bench.stop()");
    const postStream = await cdp.getMetrics();
    await cdp.send("HeapProfiler.collectGarbage");
    await sleep(100);
    const postGC = await cdp.getMetrics();

    const ttftMs = Math.max(
      0,
      firstTokenBrowserMs - browserNowBefore - (burstRes.firstDeltaSentAt - hostNowBefore),
    );

    // 5. Post-Stream Idle 5s (NO rAF loop running, delta cputime over exact 5s window)
    await cdp.evalJS("window.__bench.longTasks = []; window.__bench.passiveLongTasks = true;");
    const idle0 = await cdp.getMetrics();
    const cpuSecs0 = sampleProcessTreeCpuSeconds(proc.pid);
    const wall0 = performance.now();
    await sleep(5000);
    const wallSecs = Math.max(0.1, (performance.now() - wall0) / 1000);
    const cpuSecs1 = sampleProcessTreeCpuSeconds(proc.pid);
    const idleLongTasks = await cdp.evalJS("window.__bench.passiveLongTasks = false; window.__bench.longTasks.length;");
    const idle1 = await cdp.getMetrics();
    const idleCpuPct = Math.max(0, ((cpuSecs1 - cpuSecs0) / wallSecs) * 100);

    return {
      meta: {
        timestamp: new Date().toISOString(),
        platform: `${process.platform}/${process.arch}`,
        node: process.version,
        pageErrors,
      },
      metrics: {
        bootInteractiveMs: Number(bootInteractiveMs.toFixed(1)),
        bootDomNodes: Math.round(bootMetrics.Nodes || 0),
        bootHeapMB: Number(((bootMetrics.JSHeapUsedSize || 0) / 1048576).toFixed(2)),
        topicSwitchMedianMs: Number(median(switchTimes).toFixed(1)),
        topicSwitchTbtMs: Number(median(switchTbt).toFixed(1)),
        topicSwitchLayouts: Math.round(median(switchLayouts)),
        topicSwitchStyles: Math.round(median(switchStyles)),
        scrollFps: scrollStats.fps,
        scrollFrameP95Ms: scrollStats.frameP95Ms,
        scrollTbtMs: scrollStats.tbtMs,
        streamDeltas: burstRes.totalDeltas,
        streamTtftMs: Number(ttftMs.toFixed(1)),
        streamFps: streamStats.fps,
        streamFrameP95Ms: streamStats.frameP95Ms,
        streamFrameMaxMs: streamStats.frameMaxMs,
        streamLongTasks: streamStats.longTaskCount,
        streamTbtMs: streamStats.tbtMs,
        streamScriptMs: Number((((postStream.ScriptDuration || 0) - (preStream.ScriptDuration || 0)) * 1000).toFixed(1)),
        streamLayouts: Math.round((postStream.LayoutCount || 0) - (preStream.LayoutCount || 0)),
        streamHeapPeakMB: Number((peakHeapBytes / 1048576).toFixed(2)),
        streamHeapAfterGcMB: Number(((postGC.JSHeapUsedSize || 0) / 1048576).toFixed(2)),
        streamHeapRetainedMB: Number((((postGC.JSHeapUsedSize || 0) - (preStream.JSHeapUsedSize || 0)) / 1048576).toFixed(2)),
        idleScriptMs: Number((((idle1.ScriptDuration || 0) - (idle0.ScriptDuration || 0)) * 1000).toFixed(1)),
        idleLayouts: Math.round((idle1.LayoutCount || 0) - (idle0.LayoutCount || 0)),
        idleLongTasks,
        idleCpuPct: Number(idleCpuPct.toFixed(2)),
      },
    };
  } finally {
    cdp.close();
    proc.kill("SIGTERM");
    await sleep(250);
    if (proc.exitCode === null) proc.kill("SIGKILL");
    await fx.close();
    fs.rmSync(profileDir, { recursive: true, force: true });
  }
}

const METRIC_LABELS = [
  ["bootInteractiveMs", "Cold Boot -> Interactive", "ms", "lower"],
  ["bootDomNodes", "Boot DOM Nodes", "nodes", "lower"],
  ["bootHeapMB", "Boot JS Heap", "MB", "lower"],
  ["topicSwitchMedianMs", "Heavy Topic Switch (median x5)", "ms", "lower"],
  ["topicSwitchTbtMs", "Topic Switch TBT (>50ms tasks)", "ms", "lower"],
  ["topicSwitchLayouts", "Topic Switch Layouts", "ops", "lower"],
  ["scrollFps", "Heavy Timeline Scroll FPS", "fps", "higher"],
  ["scrollFrameP95Ms", "Scroll Frame P95", "ms", "lower"],
  ["streamTtftMs", "4-Way Stream TTFT (DOM painted)", "ms", "lower"],
  ["streamFps", "4-Way Stream FPS (640 deltas)", "fps", "higher"],
  ["streamFrameP95Ms", "4-Way Stream Frame P95", "ms", "lower"],
  ["streamFrameMaxMs", "4-Way Stream Frame Max", "ms", "lower"],
  ["streamLongTasks", "4-Way Stream LongTasks (>50ms)", "cnt", "lower"],
  ["streamTbtMs", "4-Way Stream TBT", "ms", "lower"],
  ["streamScriptMs", "4-Way Stream JS Script Time", "ms", "lower"],
  ["streamLayouts", "4-Way Stream Layouts", "ops", "lower"],
  ["streamHeapPeakMB", "4-Way Stream JS Heap Peak", "MB", "lower"],
  ["streamHeapAfterGcMB", "Post-Stream JS Heap (after GC)", "MB", "lower"],
  ["streamHeapRetainedMB", "Post-Stream Retained Heap Δ", "MB", "lower"],
  ["idleScriptMs", "Post-Stream Idle 5s Script Time", "ms", "lower"],
  ["idleLayouts", "Post-Stream Idle 5s Layouts", "ops", "lower"],
  ["idleLongTasks", "Post-Stream Idle 5s LongTasks", "cnt", "lower"],
  ["idleCpuPct", "Post-Stream Idle 5s Chrome CPU", "%", "lower"],
];

function printReport(report) {
  console.log("\n=== Clowder Web Rendering & Feel Benchmark (Real Chrome CDP) ===");
  if (report.meta.pageErrors.length > 0) {
    console.log(`WARNING: ${report.meta.pageErrors.length} page error(s): ${report.meta.pageErrors.slice(0, 3).join(" | ")}`);
  }
  const m = report.metrics;
  for (const [key, label, unit] of METRIC_LABELS) {
    console.log(`${label.padEnd(38)} : ${String(m[key]).padStart(9)} ${unit}`);
  }
}

function compareReports(beforePath, afterPath) {
  const b = JSON.parse(fs.readFileSync(beforePath, "utf8")).metrics;
  const a = JSON.parse(fs.readFileSync(afterPath, "utf8")).metrics;
  console.log(`\n=== Web Perf Delta: ${beforePath} -> ${afterPath} ===`);
  const header = `${"Metric".padEnd(36)}  ${"Old -> New".padStart(26)}  ${"Delta".padStart(9)}`;
  console.log(header);
  console.log("-".repeat(header.length));
  for (const [key, label, unit] of METRIC_LABELS) {
    const oldVal = b[key];
    const newVal = a[key];
    if (typeof oldVal !== "number" || typeof newVal !== "number") continue;
    const delta = oldVal === 0 ? (newVal === 0 ? "0.0%" : "+inf") : `${newVal - oldVal > 0 ? "+" : ""}${(((newVal - oldVal) / oldVal) * 100).toFixed(1)}%`;
    console.log(`${label.padEnd(36)}  ${`${oldVal} -> ${newVal} ${unit}`.padStart(26)}  ${delta.padStart(9)}`);
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.compare) {
    compareReports(opts.compare[0], opts.compare[1]);
    return;
  }
  const distDir = resolveDistDir(opts.dist);
  const chromeBin = findChromeBinary(opts.chrome);
  console.log(`Using web bundle: ${distDir}`);
  console.log(`Using browser   : ${chromeBin}`);
  const report = await runBenchmarks(distDir, chromeBin);
  printReport(report);
  if (opts.save) {
    fs.mkdirSync(path.dirname(opts.save), { recursive: true });
    fs.writeFileSync(opts.save, JSON.stringify(report, null, 2) + "\n", "utf8");
    console.log(`\nSaved web benchmark snapshot to ${opts.save}`);
  }
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  main().catch((err) => {
    console.error(err);
    process.exit(1);
  });
}
