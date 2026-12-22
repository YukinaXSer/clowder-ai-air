import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import {
  computeAnchorMenuPoint,
  computeVerticalFocusIndex,
  isContextMenuShortcut,
  resolveTopicRowKeyAction,
} from "../src/lib/sidebarKeyboard.ts";

const SRC_DIR = path.resolve(import.meta.dirname, "../src");

test("computeVerticalFocusIndex handles wrapping menus and bounded topic lists", () => {
  assert.equal(computeVerticalFocusIndex(0, 3, "ArrowDown", true), 1);
  assert.equal(computeVerticalFocusIndex(2, 3, "ArrowDown", true), 0);
  assert.equal(computeVerticalFocusIndex(0, 3, "ArrowUp", true), 2);
  assert.equal(computeVerticalFocusIndex(-1, 3, "ArrowDown", true), 0);
  assert.equal(computeVerticalFocusIndex(-1, 3, "ArrowUp", true), 2);

  assert.equal(computeVerticalFocusIndex(2, 3, "ArrowDown", false), 2);
  assert.equal(computeVerticalFocusIndex(0, 3, "ArrowUp", false), 0);
  assert.equal(computeVerticalFocusIndex(1, 3, "Home", false), 0);
  assert.equal(computeVerticalFocusIndex(1, 3, "End", false), 2);
  assert.equal(computeVerticalFocusIndex(0, 0, "ArrowDown", true), null);
});

test("resolveTopicRowKeyAction covers selection, list navigation, tree expand/collapse, menu trigger, and rename safety", () => {
  assert.equal(
    resolveTopicRowKeyAction({ key: "Enter", isSelfTarget: true, isRenaming: false }),
    "select",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: " ", isSelfTarget: true, isRenaming: false }),
    "select",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "ArrowDown", isSelfTarget: true, isRenaming: false }),
    "next",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "ArrowUp", isSelfTarget: true, isRenaming: false }),
    "prev",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "Home", isSelfTarget: true, isRenaming: false }),
    "first",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "End", isSelfTarget: true, isRenaming: false }),
    "last",
  );
  assert.equal(
    resolveTopicRowKeyAction({
      key: "ArrowRight",
      isSelfTarget: true,
      isRenaming: false,
      hasChildren: true,
      collapsed: true,
    }),
    "expand",
  );
  assert.equal(
    resolveTopicRowKeyAction({
      key: "ArrowLeft",
      isSelfTarget: true,
      isRenaming: false,
      hasChildren: true,
      collapsed: false,
    }),
    "collapse",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "F10", shiftKey: true, isSelfTarget: true, isRenaming: false }),
    "context-menu",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "ContextMenu", isSelfTarget: true, isRenaming: false }),
    "context-menu",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "Escape", isSelfTarget: false, isRenaming: false }),
    "focus-row",
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "Enter", isSelfTarget: false, isRenaming: false }),
    null,
  );
  assert.equal(
    resolveTopicRowKeyAction({ key: "Enter", isSelfTarget: true, isRenaming: true }),
    null,
  );
  assert.equal(isContextMenuShortcut({ key: "F10", shiftKey: false }), false);
  assert.equal(isContextMenuShortcut({ key: "F10", shiftKey: true, ctrlKey: true }), false);
});

test("computeAnchorMenuPoint positions menu cleanly from button or row rect", () => {
  const rect = { left: 20, right: 240, top: 100, bottom: 130, width: 220, height: 30 };
  assert.deepEqual(computeAnchorMenuPoint(rect, "button"), { x: 20, y: 134 });
  assert.deepEqual(computeAnchorMenuPoint(rect, "row"), { x: 163, y: 128 });
});

test("createEmptyDraft leaves projectPaths empty when no projects are registered", () => {
  const scheduleUtils = fs.readFileSync(
    path.join(SRC_DIR, "components/schedules/scheduleUtils.ts"),
    "utf8",
  );
  assert.match(scheduleUtils, /projectPaths:\s*projects\[0\]\?\.path\s*\?\s*\[projects\[0\]\.path\]\s*:\s*\[\]/);
});

test("sidebar topic rows stay visually clean by default while remaining keyboard reachable with >=24px hit targets", () => {
  const sidebarCss = fs.readFileSync(path.join(SRC_DIR, "components/Sidebar.css"), "utf8");
  assert.match(sidebarCss, /\.topic-row-actions\s*\{[^}]*display:\s*none;/);
  assert.match(
    sidebarCss,
    /\.topic-row:not\(\.is-renaming\):is\(:hover,\s*:focus-visible,\s*:has\(:focus-visible\),\s*\.is-ctx-open\)\s+\.topic-row-actions\s*\{[^}]*display:\s*flex;/,
  );
  const actRule = sidebarCss.match(/\.sb-row-act\s*\{([^}]*)\}/);
  assert.ok(actRule, "Sidebar.css must define .sb-row-act");
  const w = Number(actRule[1].match(/width:\s*(\d+)px/)?.[1] ?? 0);
  const h = Number(actRule[1].match(/height:\s*(\d+)px/)?.[1] ?? 0);
  assert.ok(w >= 24 && h >= 24, `.sb-row-act hit target must be >= 24x24, got ${w}x${h}`);

  const topicRowsTsx = fs.readFileSync(path.join(SRC_DIR, "components/sidebar/SidebarTopicRows.tsx"), "utf8");
  const unitsListTsx = fs.readFileSync(path.join(SRC_DIR, "components/sidebar/SidebarUnitsList.tsx"), "utf8");
  assert.match(topicRowsTsx, /tabIndex=\{isRenaming \? -1 : 0\}/);
  assert.match(topicRowsTsx, /handleTopicRowKeyDown/);
  assert.match(unitsListTsx, /tabIndex=\{isRenaming \? -1 : 0\}/);
  assert.match(unitsListTsx, /handleTopicRowKeyDown/);
});

test("TopicContextMenu allows permanent deletion for active topics with confirmation, workspace-safe notice, companion guard, and keyboard loop", () => {
  const ctxTsx = fs.readFileSync(path.join(SRC_DIR, "ui/TopicContextMenu.tsx"), "utf8");
  assert.doesNotMatch(
    ctxTsx,
    /topic\.archived\s*&&\s*onDeleteTopic/,
    "permanent delete must no longer be restricted to archived topics",
  );
  assert.match(
    ctxTsx,
    /!isCompanionDailyTopic\(topic\)\s*&&\s*onDeleteTopic/,
    "companion daily topic must remain protected from permanent delete",
  );
  assert.match(ctxTsx, /不会删除本地工作区文件/);
  assert.match(ctxTsx, /handleMenuKeyDown/);
  assert.match(ctxTsx, /handleSubMenuKeyDown/);
  assert.match(ctxTsx, /ArrowRight/);
  assert.match(ctxTsx, /ArrowLeft/);
});
