import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { formatFileChipLabel } from "../src/lib/composerHighlight.ts";

test("formatFileChipLabel extracts basename for both POSIX and Windows paths", () => {
  assert.equal(
    formatFileChipLabel({
      raw: "`internal/server/server.go:42`",
      path: "internal/server/server.go",
      startLine: 42,
    }),
    "server.go:42",
  );
  assert.equal(
    formatFileChipLabel({
      raw: "`C:\\Users\\CPCli\\repo\\src\\App.tsx:10-20`",
      path: "C:\\Users\\CPCli\\repo\\src\\App.tsx",
      startLine: 10,
      endLine: 20,
    }),
    "App.tsx:10-20",
  );
});

test("UI components never hardcode bare macOS command symbol without cross-platform fallback", () => {
  const srcRoot = path.resolve(import.meta.dirname, "..", "src");
  const violations: string[] = [];

  function walk(dir: string) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
        continue;
      }
      if (!entry.name.endsWith(".ts") && !entry.name.endsWith(".tsx")) {
        continue;
      }
      const lines = fs.readFileSync(full, "utf8").split(/\r?\n/);
      lines.forEach((line, idx) => {
        if (line.includes("⌘") && !line.includes("Ctrl+") && !line.includes("isMac")) {
          violations.push(`${path.relative(srcRoot, full)}:${idx + 1}: ${line.trim()}`);
        }
      });
    }
  }

  walk(srcRoot);
  assert.deepEqual(
    violations,
    [],
    `Found hardcoded macOS '⌘' without cross-platform Ctrl+ fallback:\n${violations.join("\n")}`,
  );
});

test("UI components never hardcode bare macOS '访达' without cross-platform fallback", () => {
  const srcRoot = path.resolve(import.meta.dirname, "..", "src");
  const violations: string[] = [];

  function walk(dir: string) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
        continue;
      }
      if (!entry.name.endsWith(".ts") && !entry.name.endsWith(".tsx")) {
        continue;
      }
      const lines = fs.readFileSync(full, "utf8").split(/\r?\n/);
      lines.forEach((line, idx) => {
        if (line.includes("访达") && !line.includes("isMac") && !line.includes("darwin")) {
          violations.push(`${path.relative(srcRoot, full)}:${idx + 1}: ${line.trim()}`);
        }
      });
    }
  }

  walk(srcRoot);
  assert.deepEqual(
    violations,
    [],
    `Found hardcoded macOS '访达' without cross-platform fallback:\n${violations.join("\n")}`,
  );
});
