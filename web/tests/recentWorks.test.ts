import assert from "node:assert/strict";
import test from "node:test";
import type { Work } from "../src/lib/api.ts";
import { pickRecentWorks } from "../src/lib/works.ts";

function makeWork(overrides: Partial<Work> = {}): Work {
  return {
    id: overrides.id ?? "work-1",
    slug: overrides.slug ?? "work-1",
    title: overrides.title ?? "作品",
    kind: overrides.kind ?? "html",
    latestVersion: overrides.latestVersion ?? 1,
    createdAt: overrides.createdAt ?? "2026-12-15T00:00:00Z",
    updatedAt: overrides.updatedAt ?? "2026-12-15T00:00:00Z",
    ...overrides,
  };
}

test("pickRecentWorks handles empty, under-limit, and over-limit lists sorted by updatedAt desc", () => {
  assert.deepEqual(pickRecentWorks([]), []);

  const oldest = makeWork({ id: "w1", updatedAt: "2026-12-12T10:00:00Z" });
  const middle = makeWork({ id: "w2", updatedAt: "2026-12-14T10:00:00Z" });
  const newest = makeWork({ id: "w3", updatedAt: "2026-12-15T10:00:00Z" });
  const secondNewest = makeWork({ id: "w4", updatedAt: "2026-12-15T09:00:00Z" });

  const input = [oldest, middle, newest, secondNewest];
  const recent = pickRecentWorks(input, 3);

  assert.deepEqual(
    recent.map((w) => w.id),
    ["w3", "w4", "w2"],
  );
  // Original array order must remain intact.
  assert.deepEqual(
    input.map((w) => w.id),
    ["w1", "w2", "w3", "w4"],
  );
});

test("pickRecentWorks breaks updatedAt ties by createdAt desc and handles invalid timestamps", () => {
  const olderCreated = makeWork({
    id: "tie-old",
    updatedAt: "2026-12-15T08:00:00Z",
    createdAt: "2026-12-10T08:00:00Z",
  });
  const newerCreated = makeWork({
    id: "tie-new",
    updatedAt: "2026-12-15T08:00:00Z",
    createdAt: "2026-12-14T08:00:00Z",
  });
  const badDate = makeWork({
    id: "bad-date",
    updatedAt: "not-a-date",
    createdAt: "",
  });

  assert.deepEqual(
    pickRecentWorks([badDate, olderCreated, newerCreated], 3).map((w) => w.id),
    ["tie-new", "tie-old", "bad-date"],
  );
  assert.deepEqual(pickRecentWorks([newerCreated], 0), []);
});
