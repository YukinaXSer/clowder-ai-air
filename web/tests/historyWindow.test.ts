import assert from "node:assert/strict";
import test from "node:test";
import {
  HISTORY_WINDOW_INITIAL,
  HISTORY_WINDOW_STEP,
  computeExpandedWindowCount,
  computeWindowBounds,
  createInitialTimelineWindowState,
  findTimelineItemIndex,
  makeTimelineWindowState,
  resolveEffectiveWindowCount,
  type WindowableItem,
} from "../src/lib/historyWindow.ts";

function makeItems(count: number): WindowableItem[] {
  return Array.from({ length: count }, (_, i) =>
    i === 5
      ? {
          kind: "dm_group",
          id: "dm-m5",
          messages: [{ id: "m5" }, { id: "m5b" }],
        }
      : {
          kind: "message",
          message: { id: `m${i}` },
        },
  );
}

test("computeWindowBounds slices the latest items and reports hidden count", () => {
  assert.deepEqual(computeWindowBounds(10, HISTORY_WINDOW_INITIAL), {
    startIndex: 0,
    hiddenCount: 0,
  });
  assert.deepEqual(computeWindowBounds(286, HISTORY_WINDOW_INITIAL), {
    startIndex: 286 - HISTORY_WINDOW_INITIAL,
    hiddenCount: 286 - HISTORY_WINDOW_INITIAL,
  });
});

test("findTimelineItemIndex locates both regular messages and grouped dm ids", () => {
  const items = makeItems(20);
  assert.equal(findTimelineItemIndex(items, "m0"), 0);
  assert.equal(findTimelineItemIndex(items, "dm-m5"), 5);
  assert.equal(findTimelineItemIndex(items, "m5b"), 5);
  assert.equal(findTimelineItemIndex(items, "missing"), -1);
});

test("computeExpandedWindowCount expands window with context only when target is hidden", () => {
  // Already visible inside latest 40 of 286 (indices 246..285)
  assert.equal(computeExpandedWindowCount(286, 40, 250), null);

  // Hidden at index 50 -> includes 10 items of context above (start at 40 => count 246)
  assert.equal(computeExpandedWindowCount(286, 40, 50), 246);

  // Hidden near index 3 -> clamps context start to 0 => full count 286
  assert.equal(computeExpandedWindowCount(286, 40, 3), 286);
});

test("resolveEffectiveWindowCount keeps top boundary anchored across tail appends without 1-frame eviction", () => {
  const initialItems = makeItems(60);
  // Before state sync, falls back to HISTORY_WINDOW_INITIAL.
  const fresh = createInitialTimelineWindowState("t1");
  assert.equal(resolveEffectiveWindowCount(fresh, "t1", initialItems, true), HISTORY_WINDOW_INITIAL);

  // Once synced to the 60-item topic, startIndex is 44 (showing m44..m59).
  const synced = makeTimelineWindowState("t1", HISTORY_WINDOW_INITIAL, initialItems);
  assert.equal(computeWindowBounds(initialItems.length, synced.count).startIndex, 44);

  // Appending 1 user message + 1 agent reply at the tail immediately yields count=18 -> startIndex stays 44!
  const appended = [
    ...initialItems,
    { kind: "message" as const, message: { id: "m60" } },
    { kind: "message" as const, message: { id: "m61" } },
  ];
  const nextCount = resolveEffectiveWindowCount(synced, "t1", appended, true);
  assert.equal(nextCount, HISTORY_WINDOW_INITIAL + 2);
  assert.equal(computeWindowBounds(appended.length, nextCount).startIndex, 44);

  // Short topic starting under HISTORY_WINDOW_INITIAL never evicts m0 as it grows past 16.
  const shortItems = makeItems(10);
  const shortSynced = makeTimelineWindowState("t2", HISTORY_WINDOW_INITIAL, shortItems);
  const grownShort = makeItems(22);
  const grownCount = resolveEffectiveWindowCount(shortSynced, "t2", grownShort, true);
  assert.equal(computeWindowBounds(grownShort.length, grownCount).startIndex, 0);

  // Topic switch resets immediately to HISTORY_WINDOW_INITIAL without leaking previous topic window.
  assert.equal(resolveEffectiveWindowCount(synced, "other-topic", appended, true), HISTORY_WINDOW_INITIAL);
});

test("resolveEffectiveWindowCount distinguishes server front prepends from tail appends", () => {
  const baseItems: WindowableItem[] = Array.from({ length: 60 }, (_, i) => ({
    kind: "message",
    message: { id: `m${100 + i}` },
  }));
  // User requested a server page (+HISTORY_WINDOW_STEP) from count=60.
  const pendingServer = makeTimelineWindowState("t1", 60 + HISTORY_WINDOW_STEP, baseItems);

  // Server prepends 60 older messages (m40..m99) and 1 live message (m160) arrives at the tail simultaneously.
  const older: WindowableItem[] = Array.from({ length: 60 }, (_, i) => ({
    kind: "message",
    message: { id: `m${40 + i}` },
  }));
  const merged = [...older, ...baseItems, { kind: "message" as const, message: { id: "m160" } }];
  const nextCount = resolveEffectiveWindowCount(pendingServer, "t1", merged, true);
  // 60 + 40 (requested step) + 1 (tail append) = 101; 20 of the 60 prepended items stay buffered locally.
  assert.equal(nextCount, 101);
  assert.equal(computeWindowBounds(merged.length, nextCount).startIndex, 20);
});
