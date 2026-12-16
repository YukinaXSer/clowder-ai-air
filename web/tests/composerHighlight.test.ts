import assert from "node:assert/strict";
import test from "node:test";
import type { Agent, CatCafePreset } from "../src/lib/api.ts";
import {
  buildMentionAliasTable,
  findInlineTokensInText,
  formatLocalPathInsertText,
  tokenizeComposerHighlights,
} from "../src/lib/composerHighlight.ts";

const AGENTS: Agent[] = [
  {
    id: "claude",
    name: "claude",
    displayName: "宪宪",
    avatar: "",
    color: "#2383e2",
    adapter: "claude",
    model: "claude-opus-4-6",
    aliases: ["opus"],
    available: true,
    createdAt: "",
    updatedAt: "",
  },
  {
    id: "codex",
    name: "codex",
    displayName: "砚砚",
    avatar: "",
    color: "#0f7b6c",
    adapter: "codex",
    model: "gpt-5.4",
    aliases: [],
    available: true,
    createdAt: "",
    updatedAt: "",
  },
  {
    id: "fe926b6a",
    name: "砚砚2",
    displayName: "砚砚2",
    avatar: "",
    color: "#c47f17",
    adapter: "codex",
    model: "gpt-5.4",
    aliases: [],
    available: true,
    createdAt: "",
    updatedAt: "",
  },
  {
    id: "gemini-off",
    name: "gemini",
    displayName: "离线猫",
    avatar: "",
    color: "#999999",
    adapter: "gemini",
    model: "gemini-2.5-pro",
    aliases: [],
    available: false,
    createdAt: "",
    updatedAt: "",
  },
];

const PRESETS: CatCafePreset[] = [
  {
    adapter: "codex",
    nickname: "小砚",
    breed: "",
    minimalName: "Codex",
    avatar: "",
    accentColor: "#0f7b6c",
  },
];

test("tokenizeComposerHighlights: highlights valid @mentions, @groups, #modes, and file refs", () => {
  const input = "请 @宪宪 和 @砚砚2 看下 `web/src/components/Composer.tsx:10` @全体 #ideate";
  const segs = tokenizeComposerHighlights(input, AGENTS, PRESETS);

  assert.equal(segs.map((s) => s.text).join(""), input);
  assert.deepEqual(
    segs
      .filter((s) => s.kind !== "plain")
      .map((s) => ({ text: s.text, kind: s.kind, id: s.agent?.id })),
    [
      { text: "@宪宪", kind: "mention", id: "claude" },
      { text: "@砚砚2", kind: "mention", id: "fe926b6a" },
      { text: "`web/src/components/Composer.tsx:10`", kind: "file", id: undefined },
      { text: "@全体", kind: "group", id: undefined },
      { text: "#ideate", kind: "mode", id: undefined },
    ],
  );
});

test("tokenizeComposerHighlights: ignores emails, URLs, code blocks, CJK-attached @, and unavailable agents", () => {
  const input = [
    "联系 foo@claude.ai 或 https://example.com/@claude",
    "代码里的 `@claude` 和普通 `const x = 1`",
    "```\n@宪宪 #execute\n```",
    "请问@宪宪 以及 @离线猫 和 @不存在 #123 #critique-extra",
    "🐱 @opus 正常触发",
  ].join("\n");

  const segs = tokenizeComposerHighlights(input, AGENTS, PRESETS);
  assert.equal(segs.map((s) => s.text).join(""), input);

  const nonPlain = segs.filter((s) => s.kind !== "plain");
  assert.deepEqual(
    nonPlain.map((s) => ({ text: s.text, kind: s.kind, id: s.agent?.id })),
    [{ text: "@opus", kind: "mention", id: "claude" }],
  );
});

test("findInlineTokensInText: supports Chinese nicknames, preset aliases, and unavailable history agents", () => {
  const table = buildMentionAliasTable(AGENTS, PRESETS, { includeUnavailable: true });
  const text = "刚才 @宪宪 和 @离线猫 在 #execute 讨论，邮箱 a@codex.com 不算";
  const hits = findInlineTokensInText(text, table);

  assert.deepEqual(
    hits.map((h) => ({
      raw: text.slice(h.start, h.end),
      kind: h.kind,
      id: h.agent?.id,
    })),
    [
      { raw: "@宪宪", kind: "mention", id: "claude" },
      { raw: "@离线猫", kind: "mention", id: "gemini-off" },
      { raw: "#execute", kind: "mode", id: undefined },
    ],
  );
});

test("tokenizeComposerHighlights: keeps active token editable while caret is inside/at boundary, folds when caret moves away", () => {
  const text = "请 @砚砚 ";
  // Caret at end of "@砚砚" (index 5) before space -> stays plain so user can still type "@砚砚2"
  const typing = tokenizeComposerHighlights("请 @砚砚", AGENTS, PRESETS, 5);
  assert.equal(typing.some((s) => s.isChip), false);

  // Caret moves after trailing space (index 6) -> folds into chip immediately
  const folded = tokenizeComposerHighlights(text, AGENTS, PRESETS, 6);
  const chip = folded.find((s) => s.isChip);
  assert.equal(chip?.kind, "mention");
  assert.equal(chip?.text, "@砚砚");
  assert.equal(chip?.agent?.id, "codex");

  // File chip exposes concise filename + line label
  const fileLine = "看下 `web/src/components/Composer.tsx:42` ";
  const fileSegs = tokenizeComposerHighlights(
    fileLine,
    AGENTS,
    PRESETS,
    fileLine.length,
  );
  const fileChip = fileSegs.find((s) => s.kind === "file");
  assert.equal(fileChip?.isChip, true);
  assert.equal(fileChip?.fileLabel, "Composer.tsx:42");
});

test("formatLocalPathInsertText and tokenizeComposerHighlights support spaces, folders, and ML extensions", () => {
  const inserted = formatLocalPathInsertText(
    [
      { path: "/Users/alice/Downloads/Screen Recording 2026.mov", isDir: false },
      { path: "/Users/alice/Obsidian笔记/AI 记忆", isDir: true },
      { path: "C:\\Users\\Alice\\My Data\\train.parquet", isDir: false },
    ],
    "请帮我看下",
    "里面的内容",
  );
  assert.equal(
    inserted,
    " `/Users/alice/Downloads/Screen Recording 2026.mov` `/Users/alice/Obsidian笔记/AI 记忆/` `C:\\Users\\Alice\\My Data\\train.parquet` ",
  );

  const full = `请帮我看下${inserted}里面的内容`;
  const segs = tokenizeComposerHighlights(full, AGENTS, PRESETS, full.length);
  const fileSegs = segs.filter((s) => s.kind === "file");
  assert.equal(fileSegs.length, 3);
  assert.equal(fileSegs[0].fileLabel, "Screen Recording 2026.mov");
  assert.equal(fileSegs[1].fileLabel, "AI 记忆/");
  assert.equal(fileSegs[1].fileRef?.isDir, true);
  assert.equal(fileSegs[2].fileLabel, "train.parquet");

  // Windows folder appends backslash separator cleanly.
  assert.equal(
    formatLocalPathInsertText([{ path: "D:\\Datasets\\Run 01", isDir: true }], "", ""),
    "`D:\\Datasets\\Run 01\\` ",
  );
});
