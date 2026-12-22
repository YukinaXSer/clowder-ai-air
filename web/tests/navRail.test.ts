import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import {
  buildFriendsNavTitle,
  shouldShowDataNav,
  shouldShowFriendsNavDot,
} from "../src/lib/navRail.ts";

const SRC_DIR = path.resolve(import.meta.dirname, "../src");

test("NavRail owns workspace destinations, plugin slots, and bottom Settings entry", () => {
  const railTsx = fs.readFileSync(path.join(SRC_DIR, "components/NavRail.tsx"), "utf8");
  for (const snippet of [
    'onClick={onOpenChat}',
    'aria-label={t("nav.works")}',
    'aria-label={t("nav.library")}',
    'aria-label={t("nav.usage")}',
    'aria-label={t("nav.data")}',
    'aria-label={t("nav.schedules")}',
    'aria-label={t("nav.settings")}',
  ]) {
    assert.ok(railTsx.includes(snippet), `NavRail.tsx must render ${snippet}`);
  }
  assert.match(railTsx, /usePluginSlots\("sidebar_nav"\)/);
  assert.match(railTsx, /className="nav-rail-bottom"/);

  const railCss = fs.readFileSync(path.join(SRC_DIR, "components/NavRail.css"), "utf8");
  const railRule = railCss.match(/\.nav-rail\s*\{([\s\S]*?)\}/);
  assert.ok(railRule, "NavRail.css must define .nav-rail");
  assert.match(railRule[1], /\bwidth:\s*44px\b/);
  assert.match(railRule[1], /\bflex-shrink:\s*0\b/);

  const toolsRule = railCss.match(/\.nav-rail-tools\s*\{([\s\S]*?)\}/);
  assert.ok(toolsRule, "NavRail.css must define .nav-rail-tools");
  assert.match(toolsRule[1], /\boverflow-x:\s*hidden\b/);
  assert.match(toolsRule[1], /\boverflow-y:\s*auto\b/);
});

test("Sidebar stays focused on daily companion, inbox, topics, and full-width New Topic button", () => {
  const sidebarTsx = fs.readFileSync(path.join(SRC_DIR, "components/Sidebar.tsx"), "utf8");
  assert.match(sidebarTsx, /className="sb-nav"/);
  assert.match(sidebarTsx, /收件箱/);
  assert.doesNotMatch(
    sidebarTsx,
    /usePluginSlots\("sidebar_nav"\)|onOpenSettings|sb-settings-btn|sb-settings-row/,
    "Sidebar.tsx must delegate workspace tools, plugins, and Settings to NavRail",
  );
  assert.match(
    sidebarTsx,
    /\{newTopicButtonPosition === "bottom" && \(\s*<div className="sb-footer">/,
    "Sidebar.tsx must omit .sb-footer completely when New Topic sits at the top",
  );
});

test("shouldShowDataNav hides Shared DB entry when empty unless DataView is currently active", () => {
  assert.equal(shouldShowDataNav(0, false), false);
  assert.equal(shouldShowDataNav(undefined, false), false);
  assert.equal(shouldShowDataNav(-1, false), false);
  assert.equal(shouldShowDataNav(Number.NaN, false), false);

  assert.equal(shouldShowDataNav(1, false), true);
  assert.equal(shouldShowDataNav(5, false), true);

  // Keep the nav tab visible while the user is actively viewing DataView even if all tables were dropped;
  // leaving DataView (dataActive -> false) then collapses it cleanly.
  assert.equal(shouldShowDataNav(0, true), true);
  assert.equal(shouldShowDataNav(3, true), true);
});

test("NavRail gates Shared DB entry with shouldShowDataNav and App forces fresh overview on commons_changed", () => {
  const railTsx = fs.readFileSync(path.join(SRC_DIR, "components/NavRail.tsx"), "utf8");
  assert.match(railTsx, /const showDataNav = shouldShowDataNav\(dataCount, dataActive\);/);
  assert.match(
    railTsx,
    /\{showDataNav && \(\s*<button[\s\S]*?aria-label=\{t\("nav\.data"\)\}/,
    "NavRail.tsx must wrap the Shared DB button in showDataNav",
  );

  const appTsx = fs.readFileSync(path.join(SRC_DIR, "App.tsx"), "utf8");
  assert.match(
    appTsx,
    /onCommonsChanged:\s*\(\)\s*=>\s*\{[\s\S]*?deleteCachedByPrefix\(VIEW_CACHE_KEYS\.commonsRowsPrefix\);[\s\S]*?refreshCommonsCount\(true\);/,
    "App.tsx must bypass in-flight overview cache and clear stale rows cache on commons_changed",
  );
});

test("Issue #249: Cat Friends nav dot only shows for pending requests, not persistent online presence", () => {
  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 0, friendsPendingCount: 0 }), false);
  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 1, friendsPendingCount: 0 }), false);
  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 5 }), false);
  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 2, friendsPendingCount: -1 }), false);
  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 2, friendsPendingCount: Number.NaN }), false);

  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 0, friendsPendingCount: 1 }), true);
  assert.equal(shouldShowFriendsNavDot({ friendsOnlineCount: 3, friendsPendingCount: 2 }), true);

  assert.equal(
    buildFriendsNavTitle({ friendsCount: 3, friendsOnlineCount: 1, friendsPendingCount: 0 }, false),
    "猫猫好友 · 1/3 在线",
  );
  assert.equal(
    buildFriendsNavTitle({ friendsCount: 3, friendsOnlineCount: 1, friendsPendingCount: 0 }, true),
    "Cat Friends · 1/3 online",
  );
  assert.equal(
    buildFriendsNavTitle({ friendsCount: 3, friendsOnlineCount: 1, friendsPendingCount: 2 }, false),
    "猫猫好友 · 2 条待同意申请",
  );
  assert.equal(
    buildFriendsNavTitle({ friendsCount: 3, friendsOnlineCount: 1, friendsPendingCount: 1 }, true),
    "Cat Friends · 1 pending request",
  );
  assert.equal(
    buildFriendsNavTitle({ friendsCount: 3, friendsOnlineCount: 1, friendsPendingCount: 2 }, true),
    "Cat Friends · 2 pending requests",
  );
  assert.equal(
    buildFriendsNavTitle({ friendsCount: 2, friendsOnlineCount: 0, friendsPendingCount: 0 }, false),
    "猫猫好友 · 2",
  );
  assert.equal(
    buildFriendsNavTitle({ friendsCount: 0, friendsOnlineCount: 0, friendsPendingCount: 0 }, true),
    "Cat Friends",
  );

  const railTsx = fs.readFileSync(path.join(SRC_DIR, "components/NavRail.tsx"), "utf8");
  const friendsBtnMatch = railTsx.match(
    /\{props\.onOpenFriends && \(\s*<button[\s\S]*?<\/button>\s*\)\}/,
  );
  assert.ok(friendsBtnMatch, "NavRail.tsx must render the Cat Friends button");
  assert.match(
    friendsBtnMatch[0],
    /shouldShowFriendsNavDot\(props\)\s*&&\s*\(\s*<span className="nav-rail-dot is-blue"/,
    "Cat Friends button must show the blue notification dot only via shouldShowFriendsNavDot",
  );
  assert.doesNotMatch(
    friendsBtnMatch[0],
    /nav-rail-dot is-green|friendsOnlineCount/,
    "Cat Friends button must not render a persistent green dot for online friends",
  );

  // Keep .nav-rail-dot.is-green intact for transient Shared DB dataLivePulse indicator.
  assert.match(
    railTsx,
    /props\.dataLivePulse && <span className="nav-rail-dot is-green"/,
    "NavRail.tsx must keep the transient green pulse dot for Shared DB writes",
  );
  const railCss = fs.readFileSync(path.join(SRC_DIR, "components/NavRail.css"), "utf8");
  assert.match(railCss, /\.nav-rail-dot\.is-green\s*\{/, "NavRail.css must keep .nav-rail-dot.is-green");
});
