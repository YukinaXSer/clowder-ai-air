#!/usr/bin/env node
/**
 * Isolated background-process profiler for Clowder (zero third-party deps).
 * Measures cold startup latency, idle CPU/RSS/threads, 10-way concurrent SSE wait overhead,
 * and per-MCP stdio subprocess tax against a freshly built binary in a temp directory.
 *
 * Usage:
 *   node scripts/bench/runtime_profile.mjs [--bin /path/to/clowder] [--idle-sec 6] [--inspect-live]
 */
import { execFileSync, spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "../..");

function parseArgs(argv) {
  const opts = { bin: "", idleSec: 6, inspectLive: false };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === "--bin" && argv[i + 1]) opts.bin = path.resolve(argv[++i]);
    else if (a === "--idle-sec" && argv[i + 1]) opts.idleSec = Math.max(2, Number(argv[++i]) || 6);
    else if (a === "--inspect-live") opts.inspectLive = true;
  }
  return opts;
}

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

function sampleProcess(pid) {
  if (process.platform === "win32") {
    return { cpuPct: 0, rssMB: 0, threads: 0 };
  }
  try {
    const psOut = execFileSync("ps", ["-o", "%cpu=,rss=", "-p", String(pid)], {
      encoding: "utf8",
    }).trim();
    const parts = psOut.split(/\s+/);
    const cpuPct = Number(parts[0]) || 0;
    const rssKB = Number(parts[1]) || 0;

    let threads = 0;
    if (process.platform === "darwin") {
      const mOut = execFileSync("ps", ["-M", "-p", String(pid)], { encoding: "utf8" }).trim();
      threads = Math.max(0, mOut.split(/\r?\n/).length - 1);
    } else {
      const nlwp = execFileSync("ps", ["-o", "nlwp=", "-p", String(pid)], { encoding: "utf8" }).trim();
      threads = Number(nlwp) || 0;
    }
    return { cpuPct, rssMB: rssKB / 1024, threads };
  } catch {
    return { cpuPct: 0, rssMB: 0, threads: 0 };
  }
}

async function sampleWindow(pid, seconds) {
  const samples = [];
  for (let i = 0; i < seconds; i += 1) {
    await sleep(1000);
    samples.push(sampleProcess(pid));
  }
  const avgCpu = samples.reduce((s, x) => s + x.cpuPct, 0) / samples.length;
  const maxRss = Math.max(...samples.map((x) => x.rssMB));
  const maxThreads = Math.max(...samples.map((x) => x.threads));
  return { avgCpu, maxRss, maxThreads };
}

async function waitForHealth(port, timeoutMs = 15000) {
  const start = performance.now();
  while (performance.now() - start < timeoutMs) {
    const ok = await new Promise((resolve) => {
      const req = http.get(`http://127.0.0.1:${port}/api/v1/health`, (res) => {
        res.resume();
        resolve(res.statusCode === 200);
      });
      req.on("error", () => resolve(false));
      req.setTimeout(500, () => {
        req.destroy();
        resolve(false);
      });
    });
    if (ok) return performance.now() - start;
    await sleep(25);
  }
  throw new Error(`clowder serve failed to become healthy within ${timeoutMs}ms`);
}

function openSSE(port, topicId) {
  const req = http.get(
    { host: "127.0.0.1", port, path: `/api/v1/topics/${topicId}/events`, agent: false },
    (res) => {
      res.on("data", () => {});
    },
  );
  req.on("error", () => {});
  return req;
}

async function stopChild(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise((resolve) => child.once("exit", resolve));
  child.kill("SIGTERM");
  await Promise.race([exited, sleep(500)]);
  if (child.exitCode === null && child.signalCode === null) {
    child.kill("SIGKILL");
    await Promise.race([exited, sleep(300)]);
  }
}

async function measureMCPSubprocess(binPath, subcmd, tmpHome) {
  const start = performance.now();
  const child = spawn(binPath, ["mcp", subcmd], {
    stdio: ["pipe", "pipe", "pipe"],
    env: { ...process.env, HOME: tmpHome },
  });
  try {
    await sleep(1500);
    const startupReady = performance.now() - start;
    const stats = await sampleWindow(child.pid, 2);
    return { subcmd, startupMs: Math.round(startupReady), ...stats };
  } finally {
    child.stdin.end();
    await stopChild(child);
  }
}

function inspectLiveDogfood() {
  const dbPath = path.join(os.homedir(), ".clowder-l", "clowder.db");
  if (!fs.existsSync(dbPath)) return;
  console.log("\n=== Live Dogfood Snapshot (Read-Only) ===");
  const dbSizeMB = fs.statSync(dbPath).size / (1024 * 1024);
  const walPath = `${dbPath}-wal`;
  const walSizeMB = fs.existsSync(walPath) ? fs.statSync(walPath).size / (1024 * 1024) : 0;
  console.log(`DB file: ${dbSizeMB.toFixed(1)} MB (WAL: ${walSizeMB.toFixed(1)} MB)`);

  const q = `
    SELECT
      count(*) AS msgs,
      round(sum(length(CAST(content AS BLOB)))/1048576.0, 2) AS content_mb,
      round(sum(length(CAST(thinking AS BLOB)))/1048576.0, 2) AS thinking_mb,
      round(sum(length(CAST(tool_events_json AS BLOB)))/1048576.0, 2) AS tool_events_mb
    FROM messages;
  `;
  const res = spawnSync("sqlite3", ["-readonly", dbPath, q], { encoding: "utf8" });
  if (res.status === 0 && res.stdout.trim()) {
    console.log(`messages columns (msgs|content_mb|thinking_mb|tool_events_mb): ${res.stdout.trim()}`);
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "clowder-perf-"));
  let binPath = opts.bin;

  try {
    if (!binPath) {
      binPath = path.join(tmpDir, process.platform === "win32" ? "clowder.exe" : "clowder");
      const build = spawnSync("go", ["build", "-o", binPath, "./cmd/clowder"], {
        cwd: ROOT,
        stdio: "inherit",
      });
      if (build.status !== 0) process.exit(build.status ?? 1);
    }

    const port = await getFreePort();
    const dbPath = path.join(tmpDir, "bench.db");
    const srv = spawn(binPath, ["serve", "--addr", `127.0.0.1:${port}`, "--data", dbPath], {
      stdio: ["ignore", "pipe", "pipe"],
      env: { ...process.env, HOME: tmpDir },
    });

    try {
      const coldStartMs = await waitForHealth(port);
      const idle = await sampleWindow(srv.pid, opts.idleSec);

      // Open 10 concurrent SSE streams (simulating 10 active/waiting topic views).
      const sseReqs = Array.from({ length: 10 }, (_, idx) => openSSE(port, `bench-topic-${idx}`));
      await sleep(500);
      const sseWait = await sampleWindow(srv.pid, opts.idleSec);
      for (const req of sseReqs) req.destroy();

      const mcpBrowser = await measureMCPSubprocess(binPath, "browser", tmpDir);
      const mcpSearch = await measureMCPSubprocess(binPath, "web-search", tmpDir);

      console.log("\n=== Clowder Background Process Profile (Isolated Temp Workspace) ===");
      console.log(`Cold startup -> /api/v1/health 200 : ${coldStartMs.toFixed(0)} ms`);
      console.log(
        `Idle server (${opts.idleSec}s avg)              : CPU ${idle.avgCpu.toFixed(2)}% | RSS ${idle.maxRss.toFixed(1)} MB | Threads ${idle.maxThreads}`,
      );
      console.log(
        `10x SSE waiting (${opts.idleSec}s avg)          : CPU ${sseWait.avgCpu.toFixed(2)}% | RSS ${sseWait.maxRss.toFixed(1)} MB | Threads ${sseWait.maxThreads}`,
      );
      for (const m of [mcpBrowser, mcpSearch]) {
        console.log(
          `MCP ${m.subcmd.padEnd(10)} subprocess        : CPU ${m.avgCpu.toFixed(2)}% | RSS ${m.maxRss.toFixed(1)} MB | Threads ${m.maxThreads}`,
        );
      }
    } finally {
      await stopChild(srv);
    }

    if (opts.inspectLive) {
      inspectLiveDogfood();
    }
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  main().catch((err) => {
    console.error(err);
    process.exit(1);
  });
}
