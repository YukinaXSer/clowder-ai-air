import assert from "node:assert/strict";
import test from "node:test";
import {
  HISTORY_WINDOW_INITIAL,
  computeExpandedWindowCount,
  computeWindowBounds,
  findTimelineItemIndex,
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
