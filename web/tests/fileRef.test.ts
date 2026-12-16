import assert from "node:assert/strict";
import test from "node:test";
import type { Project } from "../src/lib/api.ts";
import {
  basenameOfPath,
  canonicalizeFileRef,
  classifyFileRefMediaKind,
  classifyMarkdownHref,
  getRevealActionLabel,
  markdownUrlTransform,
  matchProjectRelativePath,
  parseLocalFileRef,
} from "../src/lib/fileRef.ts";
import { parseCodePathRef } from "../src/components/markdown/preprocess.ts";

test("markdownUrlTransform preserves file://, Windows paths, relative paths, and safe raster data URIs while blocking XSS", () => {
  assert.equal(
    markdownUrlTransform("file:///Users/alice/repos/clowder-ai/DESIGN.md#L35-L37", "href"),
    "file:///Users/alice/repos/clowder-ai/DESIGN.md#L35-L37",
  );
  assert.equal(
    markdownUrlTransform("file:///C:/Users/alice/repo/DESIGN.md#L10-L20", "href"),
    "file:///C:/Users/alice/repo/DESIGN.md#L10-L20",
  );
  assert.equal(
    markdownUrlTransform("C:\\Users\\alice\\repo\\shot.png", "src"),
    "C:\\Users\\alice\\repo\\shot.png",
  );
  assert.equal(
    markdownUrlTransform("\\\\fileserver\\share\\doc.pdf", "href"),
    "\\\\fileserver\\share\\doc.pdf",
  );
  assert.equal(markdownUrlTransform("DESIGN.md", "href"), "DESIGN.md");
  assert.equal(markdownUrlTransform("./assets/chart.png", "src"), "./assets/chart.png");
  assert.equal(markdownUrlTransform("https://example.com/a", "href"), "https://example.com/a");
  assert.equal(
    markdownUrlTransform("data:image/png;base64,iVBORw0KGgo=", "src"),
    "data:image/png;base64,iVBORw0KGgo=",
  );

  // Dangerous schemes must be stripped to empty string.
  assert.equal(markdownUrlTransform("javascript:alert(1)", "href"), "");
  assert.equal(markdownUrlTransform("vbscript:msgbox(1)", "href"), "");
  assert.equal(markdownUrlTransform("data:text/html,<script>alert(1)</script>", "href"), "");
  assert.equal(markdownUrlTransform("data:image/svg+xml;base64,PHN2Zz4=", "src"), "");
  assert.equal(markdownUrlTransform("data:image/png;base64,iVBORw0KGgo=", "href"), "");
});

test("classifyMarkdownHref distinguishes local files, anchors, and external URLs", () => {
  assert.deepEqual(
    classifyMarkdownHref("file:///Users/alice/repo/DESIGN.md#L35-L37"),
    { kind: "file", fileRef: "file:///Users/alice/repo/DESIGN.md#L35-L37" },
  );
  assert.deepEqual(
    classifyMarkdownHref("/Users/alice/repo/AGENTS.md"),
    { kind: "file", fileRef: "/Users/alice/repo/AGENTS.md" },
  );
  assert.deepEqual(
    classifyMarkdownHref("C:\\Users\\alice\\repo\\shot.png"),
    { kind: "file", fileRef: "C:\\Users\\alice\\repo\\shot.png" },
  );
  assert.deepEqual(
    classifyMarkdownHref("DESIGN.md"),
    { kind: "file", fileRef: "DESIGN.md" },
  );
  assert.deepEqual(
    classifyMarkdownHref("./internal/server/visuals.go#L10-L20"),
    { kind: "file", fileRef: "./internal/server/visuals.go#L10-L20" },
  );
  assert.deepEqual(classifyMarkdownHref("#section-1"), { kind: "anchor" });
  assert.deepEqual(classifyMarkdownHref("https://github.com/org/repo"), { kind: "external" });
  assert.deepEqual(classifyMarkdownHref("mailto:hi@example.com"), { kind: "external" });
  assert.deepEqual(classifyMarkdownHref("obsidian://open?vault=notes"), { kind: "external" });
});

test("parseLocalFileRef and canonicalizeFileRef deduplicate POSIX & Windows refs cleanly", () => {
  const posixProjects: Project[] = [
    { id: "p1", name: "clowder-ai", path: "/Users/alice/repos/clowder-ai", createdAt: "" },
  ];
  const fromURI = canonicalizeFileRef(
    "file:///Users/alice/repos/clowder-ai/DESIGN.md#L35-L37",
    posixProjects,
  );
  const fromAbs = canonicalizeFileRef("/Users/alice/repos/clowder-ai/DESIGN.md", posixProjects);
  const fromRel = canonicalizeFileRef("DESIGN.md", posixProjects);
  assert.equal(fromURI, "/Users/alice/repos/clowder-ai/DESIGN.md");
  assert.equal(fromAbs, fromURI);
  assert.equal(fromRel, fromURI);

  const decoded = parseLocalFileRef("file:///Users/alice/Obsidian%E7%AC%94%E8%AE%B0/my%20doc.md#L12-L18");
  assert.equal(decoded.path, "/Users/alice/Obsidian笔记/my doc.md");
  assert.equal(decoded.basename, "my doc.md");
  assert.equal(decoded.startLine, 12);
  assert.equal(decoded.endLine, 18);
  assert.equal(decoded.displayPath, "/Users/alice/Obsidian笔记/my doc.md:12-18");

  const winProjects: Project[] = [
    { id: "p2", name: "clowder-ai", path: "C:\\Users\\alice\\clowder-ai", createdAt: "" },
  ];
  const winFromURI = canonicalizeFileRef(
    "file:///C:/Users/alice/clowder-ai/DESIGN.md#L5",
    winProjects,
  );
  const winFromAbs = canonicalizeFileRef("C:\\Users\\alice\\clowder-ai\\DESIGN.md", winProjects);
  const winFromRel = canonicalizeFileRef("DESIGN.md", winProjects);
  assert.equal(winFromURI, "C:/Users/alice/clowder-ai/DESIGN.md");
  assert.equal(winFromAbs, winFromURI);
  assert.equal(winFromRel, winFromURI);

  const winMatched = matchProjectRelativePath("file:///C:/Users/alice/clowder-ai/web/src/App.tsx", winProjects);
  assert.ok(winMatched);
  assert.equal(winMatched.relPath, "web/src/App.tsx");
  assert.equal(winMatched.absPath, "C:\\Users\\alice\\clowder-ai\\web\\src\\App.tsx");

  assert.equal(basenameOfPath("C:\\Users\\alice\\shot.png"), "shot.png");
});

test("media kind, OS file manager labels, and Windows inline code refs", () => {
  assert.equal(classifyFileRefMediaKind("file:///tmp/chart.png"), "image");
  assert.equal(classifyFileRefMediaKind("docs/report.pdf"), "pdf");
  assert.equal(classifyFileRefMediaKind("demo.mp4"), "video");
  assert.equal(classifyFileRefMediaKind("voice.m4a"), "audio");
  assert.equal(classifyFileRefMediaKind("internal/server/"), "dir");

  assert.equal(getRevealActionLabel("darwin"), "在 Finder 中显示");
  assert.equal(getRevealActionLabel("windows"), "在文件资源管理器中显示");
  assert.equal(getRevealActionLabel("linux"), "在文件管理器中显示");

  const winCodeRef = parseCodePathRef("C:\\Users\\alice\\repo\\main.go:42:7");
  assert.ok(winCodeRef);
  assert.equal(winCodeRef.path, "C:\\Users\\alice\\repo\\main.go");
  assert.equal(winCodeRef.startLine, 42);

  const relWinRef = parseCodePathRef("internal\\engine\\engine.go:100-120");
  assert.ok(relWinRef);
  assert.equal(relWinRef.path, "internal\\engine\\engine.go");
  assert.equal(relWinRef.startLine, 100);
  assert.equal(relWinRef.endLine, 120);

  // Explicit local paths with spaces, directories, and arbitrary data/ML extensions
  const spacePosix = parseCodePathRef("/Users/alice/My Docs/Screen Recording 2026.mov");
  assert.ok(spacePosix);
  assert.equal(spacePosix.path, "/Users/alice/My Docs/Screen Recording 2026.mov");

  const dirPosix = parseCodePathRef("/Users/alice/Obsidian笔记/AI 记忆/");
  assert.ok(dirPosix);
  assert.equal(dirPosix.isDir, true);

  const mlExt = parseCodePathRef("data/checkpoints/model.safetensors");
  assert.ok(mlExt);
  assert.equal(mlExt.path, "data/checkpoints/model.safetensors");

  const homePath = parseCodePathRef("~/Downloads/train set.parquet");
  assert.ok(homePath);
  assert.equal(homePath.path, "~/Downloads/train set.parquet");

  // Reject code/regex/shell noise and single-segment route paths
  assert.equal(parseCodePathRef("const x = 1"), null);
  assert.equal(parseCodePathRef("// a comment"), null);
  assert.equal(parseCodePathRef("/* block comment */"), null);
  assert.equal(parseCodePathRef("/^[a-z]+$/i"), null);
  assert.equal(parseCodePathRef("/api"), null);
  assert.equal(parseCodePathRef(`/bin/sh -c "echo hi"`), null);
  assert.equal(parseCodePathRef("v2.0.1"), null);
});
