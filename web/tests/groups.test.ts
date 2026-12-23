import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { describe, it } from "node:test";
import {
  groupCatToAgent,
  groupIdFromTopic,
  isGroupTopic,
  parseGroupEventMeta,
} from "../src/lib/api/groups.ts";

const SRC_DIR = path.resolve(import.meta.dirname, "../src");

describe("cat groups client helpers", () => {
  it("recognizes group topics and extracts group IDs", () => {
    assert.equal(isGroupTopic({ externalKey: "clowder:group:rg_abc123" }), true);
    assert.equal(groupIdFromTopic({ externalKey: "clowder:group:rg_abc123" }), "rg_abc123");
    assert.equal(isGroupTopic({ externalKey: "clowder:friend:dev1" }), false);
    assert.equal(groupIdFromTopic({ externalKey: "clowder:friend:dev1" }), "");
  });

  it("parses encoded group message metadata for human and remote cat rows", () => {
    const catMeta = parseGroupEventMeta("kind=cat|owner=老王|cat=小橘|color=#D97757|adapter=claude|replyTo=政东|dev=abc");
    assert.equal(catMeta.kind, "cat");
    assert.equal(catMeta.owner, "老王");
    assert.equal(catMeta.cat, "小橘");
    assert.equal(catMeta.replyTo, "政东");

    const humanMeta = parseGroupEventMeta("kind=human|owner=林溪|dev=def");
    assert.equal(humanMeta.kind, "human");
    assert.equal(humanMeta.owner, "林溪");
  });

  it("maps group cats to Agent objects for AgentAvatar", () => {
    const ag = groupCatToAgent({ id: "c1", name: "小橘", color: "#D97757", adapter: "claude" });
    assert.equal(ag.name, "小橘");
    assert.equal(ag.color, "#D97757");
    assert.equal(ag.available, true);
  });

  it("renders cat groups inside the scrolling topic list instead of pinning above it", () => {
    const sidebarSrc = fs.readFileSync(path.join(SRC_DIR, "components/Sidebar.tsx"), "utf8");
    const partsSrc = fs.readFileSync(path.join(SRC_DIR, "components/SidebarParts.tsx"), "utf8");

    const topNavIdx = sidebarSrc.indexOf("<SidebarTopNav");
    const listAreaIdx = sidebarSrc.indexOf("<SidebarTopicListArea");
    const catGroupsIdx = sidebarSrc.indexOf("<SidebarCatGroupsSection");
    assert.ok(topNavIdx >= 0 && listAreaIdx > topNavIdx && catGroupsIdx > listAreaIdx);
    assert.match(
      sidebarSrc.slice(listAreaIdx, catGroupsIdx + 40),
      /catGroupsSection=\{[\s\S]*?<SidebarCatGroupsSection/,
    );

    const topicListMatch = partsSrc.match(
      /<div className="topic-list" ref=\{listRef\}>([\s\S]*?)<\/div>/,
    );
    assert.ok(topicListMatch, "SidebarParts.tsx must render .topic-list scroll container");
    assert.match(topicListMatch[1], /\{catGroupsSection\}/);
  });

  it("excludes legacy friend topics from Uncategorized projects and folds them into Friends & Groups", () => {
    const stateSrc = fs.readFileSync(path.join(SRC_DIR, "components/sidebar/useSidebarState.ts"), "utf8");
    const groupsSecSrc = fs.readFileSync(path.join(SRC_DIR, "components/sidebar/SidebarCatGroups.tsx"), "utf8");
    const ctxMenuSrc = fs.readFileSync(path.join(SRC_DIR, "ui/TopicContextMenu.tsx"), "utf8");
    const mobileSrc = fs.readFileSync(path.join(SRC_DIR, "components/mobile/MobileTopicsSheet.tsx"), "utf8");
    const inboxSrc = fs.readFileSync(path.join(SRC_DIR, "lib/inbox.ts"), "utf8");

    assert.match(stateSrc, /!isGroupTopic\(t\)\s*&&\s*!isFriendTopic\(t\)/);
    assert.match(groupsSecSrc, /好友与群聊/);
    assert.match(groupsSecSrc, /Friends & Groups/);
    assert.match(groupsSecSrc, /legacyFriendTopics/);
    assert.match(ctxMenuSrc, /!topic\.archived\s*&&\s*!isFriendTopic\(topic\)\s*&&\s*!isGroupTopic\(topic\)/);
    assert.match(mobileSrc, /title=\{L\("好友与群聊", "Friends & Groups"\)\}/);
    assert.match(inboxSrc, /isGroupTopic\(tp\)\s*\|\|\s*isFriendTopic\(tp\)/);
    assert.match(groupsSecSrc, /if\s*\(!hubAvailable\s*&&\s*totalCount === 0\)\s*\{\s*return null;/);
    assert.match(groupsSecSrc, /\{hubAvailable && \(/);
  });
});
