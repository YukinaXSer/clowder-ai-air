#!/usr/bin/env node
/**
 * Renders and validates Clowder AI release notes from changelog.json (same schema as HeiNote).
 *
 * Modes:
 *   node scripts/gen-changelog.mjs --check                         Validate changelog.json schema
 *   node scripts/gen-changelog.mjs --release-notes TAG [--repo URL] [--strict]
 *                                                                  Print Markdown release notes for TAG
 *                                                                  (Chinese sections only: 新功能 / 改进 / 修复).
 *                                                                  With --strict, exits non-zero if TAG is missing
 *                                                                  from changelog.json or has no items.
 */
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = join(dirname(fileURLToPath(import.meta.url)), "..");
const SOURCE_PATH = join(ROOT, "changelog.json");
const VALID_CATEGORIES = new Set(["feature", "improvement", "fix"]);

function normalizeVersion(raw) {
  return String(raw ?? "").trim().replace(/^v/i, "");
}

function parseSemver(v) {
  const m = /^(\d+)\.(\d+)\.(\d+)(?:-(.+))?$/.exec(normalizeVersion(v));
  if (!m) return null;
  return { major: Number(m[1]), minor: Number(m[2]), patch: Number(m[3]), pre: m[4] || "" };
}

function compareVersionsDesc(a, b) {
  const pa = parseSemver(a);
  const pb = parseSemver(b);
  if (!pa || !pb) return b.localeCompare(a);
  if (pa.major !== pb.major) return pb.major - pa.major;
  if (pa.minor !== pb.minor) return pb.minor - pa.minor;
  if (pa.patch !== pb.patch) return pb.patch - pa.patch;
  if (pa.pre === pb.pre) return 0;
  if (!pa.pre) return -1;
  if (!pb.pre) return 1;
  return pb.pre.localeCompare(pa.pre);
}

function loadReleases() {
  const raw = JSON.parse(readFileSync(SOURCE_PATH, "utf8"));
  if (!Array.isArray(raw)) {
    throw new Error("changelog.json must be a JSON array");
  }
  const byVersion = new Map();
  for (const entry of raw) {
    const version = normalizeVersion(entry?.version);
    if (!parseSemver(version)) {
      throw new Error(`Invalid version in changelog.json: ${JSON.stringify(entry?.version)}`);
    }
    if (byVersion.has(version)) {
      throw new Error(`Duplicate version in changelog.json: ${version}`);
    }
    const items = [];
    for (const item of Array.isArray(entry?.items) ? entry.items : []) {
      const category = String(item?.category ?? "").trim();
      const text = String(item?.text ?? "").trim();
      if (!VALID_CATEGORIES.has(category) || !text) {
        throw new Error(`Invalid changelog item in ${version}: ${JSON.stringify(item)}`);
      }
      if (/full\s+changelog/i.test(text)) {
        throw new Error(`changelog.json entry ${version} must not contain 'Full Changelog'`);
      }
      items.push({ category, text });
    }
    if (items.length === 0) {
      throw new Error(`Version ${version} in changelog.json must have at least one item`);
    }
    byVersion.set(version, {
      version,
      date: typeof entry?.date === "string" ? entry.date.trim() : "",
      items,
    });
  }
  return Array.from(byVersion.values()).sort((a, b) => compareVersionsDesc(a.version, b.version));
}

function formatReleaseMarkdown(release) {
  const labels = { feature: "新功能", improvement: "改进", fix: "修复" };
  const groups = { feature: [], improvement: [], fix: [] };
  for (const item of release.items) {
    groups[item.category]?.push(item.text);
  }
  const lines = [];
  for (const key of ["feature", "improvement", "fix"]) {
    if (groups[key].length === 0) continue;
    lines.push(`### ${labels[key]}`, "");
    for (const text of groups[key]) {
      lines.push(`- ${text}`);
    }
    lines.push("");
  }
  return lines.join("\n").trim();
}

const args = process.argv.slice(2);
const releases = loadReleases();

if (args.includes("--check")) {
  console.log(`changelog.json valid (${releases.length} releases, latest v${releases[0]?.version ?? "none"})`);
  process.exit(0);
}

const notesIdx = args.indexOf("--release-notes");
if (notesIdx !== -1) {
  const strict = args.includes("--strict");
  const rawTagArg =
    args[notesIdx + 1] && !args[notesIdx + 1].startsWith("--") ? args[notesIdx + 1] : "";
  const requested = normalizeVersion(rawTagArg);
  if (!parseSemver(requested)) {
    console.error(`Invalid release tag: ${JSON.stringify(rawTagArg)}`);
    process.exit(1);
  }
  const match = releases.find((r) => r.version === requested);
  if (!match) {
    if (strict) {
      console.error(
        `Version ${requested} is missing from changelog.json. Add a structured Chinese entry to changelog.json before releasing.`,
      );
      process.exit(1);
    }
    process.exit(0);
  }
  process.stdout.write(`${formatReleaseMarkdown(match)}\n`);
  process.exit(0);
}

console.error("Usage: node scripts/gen-changelog.mjs --check | --release-notes <TAG> [--repo <URL|owner/repo>] [--strict]");
process.exit(1);
