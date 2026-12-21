import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import {
  buildCompanionSidebarStatus,
  buildCompanionSidebarTooltip,
  buildCompanionTopbarTooltip,
} from "../src/lib/companionDisplay.ts";
import { parseTooltipContent } from "../src/lib/tooltip.ts";

const SRC_DIR = path.resolve(import.meta.dirname, "../src");

test("companion sidebar tooltip keeps Daily/日常 on first line regardless of member name length", () => {
  const longName = "DeepSeek RD opencode — Ultra Long Engineering Agent Name";

  const zhRaw = buildCompanionSidebarTooltip({
    displayName: longName,
    statusText: buildCompanionSidebarStatus({ pendingLoops: 3, isEn: false }),
    isEn: false,
  });
  assert.deepEqual(parseTooltipContent(zhRaw), {
    main: "日常",
    sub: `主猫：${longName} · 3 条挂念待跟进`,
  });

  const enRaw = buildCompanionSidebarTooltip({
    displayName: longName,
    statusText: buildCompanionSidebarStatus({ organizing: true, pendingLoops: 0, isEn: true }),
    isEn: true,
  });
  assert.deepEqual(parseTooltipContent(enRaw), {
    main: "Daily",
    sub: `Main Cat: ${longName} · Organizing memories…`,
  });
});

test("companion sidebar tooltip handles empty member setup state and multiline names", () => {
  const zhEmpty = buildCompanionSidebarTooltip({ displayName: null, isEn: false });
  assert.deepEqual(parseTooltipContent(zhEmpty), {
    main: "日常",
    sub: "尚未配置主猫 · 点击去配置添加成员",
  });

  const enEmpty = buildCompanionSidebarTooltip({ displayName: "", isEn: true });
  assert.deepEqual(parseTooltipContent(enEmpty), {
    main: "Daily",
    sub: "No Main Cat yet · Set up a member to start",
  });

  const weirdName = buildCompanionSidebarTooltip({
    displayName: "DeepSeek\nRD\t opencode",
    statusText: buildCompanionSidebarStatus({ working: true, pendingLoops: 0, isEn: false }),
    isEn: false,
  });
  assert.deepEqual(parseTooltipContent(weirdName), {
    main: "日常",
    sub: "主猫：DeepSeek RD opencode · 回复中…",
  });
});

test("companion topbar tooltip shows main cat on first line and switch hint on second line", () => {
  assert.deepEqual(
    parseTooltipContent(buildCompanionTopbarTooltip("DeepSeek RD opencode", false)),
    {
      main: "主猫：DeepSeek RD opencode",
      sub: "点击切换日常主猫",
    },
  );
  assert.deepEqual(
    parseTooltipContent(buildCompanionTopbarTooltip("DeepSeek RD opencode", true)),
    {
      main: "Main Cat: DeepSeek RD opencode",
      sub: "Click to switch daily Main Cat",
    },
  );
});

test("Sidebar and ChatTopbar keep daily entry visible without members and align with compact avatar sizes", () => {
  const sidebarSrc = fs.readFileSync(path.join(SRC_DIR, "components/Sidebar.tsx"), "utf8");
  const topbarSrc = fs.readFileSync(path.join(SRC_DIR, "components/chat/ChatTopbar.tsx"), "utf8");
  const sidebarCss = fs.readFileSync(path.join(SRC_DIR, "components/Sidebar.css"), "utf8");

  // Sidebar daily entry uses .sb-nav-item baseline, Sun icon, 16px inline avatar, and setup CTA when no agent exists.
  assert.match(sidebarSrc, /className=\{`sb-nav-item sb-companion-item/);
  assert.match(sidebarSrc, /<Sun size=\{15\} strokeWidth=\{1\.8\} \/>/);
  assert.match(sidebarSrc, /<AgentAvatar agent=\{companionMainAgent\} size=\{AVATAR_SIZE\.inline\} \/>/);
  assert.doesNotMatch(sidebarSrc, /onOpenCompanion\s*&&\s*companionMainAgent\s*&&/);
  assert.match(sidebarSrc, /sb-companion-setup-btn/);
  assert.match(sidebarSrc, /onOpenMemberSettings\(\)/);

  // Sidebar loop badge uses amber-tint pill for >0 and aligns 0 with .is-zero.
  assert.match(sidebarCss, /\.sb-companion-badge\s*\{[\s\S]*background:\s*var\(--amber-tint\)/);
  assert.match(sidebarCss, /\.sb-companion-badge\.is-zero\s*\{[\s\S]*padding:\s*0/);

  // ChatTopbar keeps companion topbar active even when companionMainAgent is null and uses 18px compact avatar.
  assert.doesNotMatch(topbarSrc, /isCompanionTopic\s*&&\s*companionMainAgent\s*\?/);
  assert.match(topbarSrc, /<AgentAvatar agent=\{companionMainAgent\} size=\{AVATAR_SIZE\.compact\} \/>/);
  assert.match(topbarSrc, /comp-maincat-setup-btn/);
});
