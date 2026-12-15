import assert from "node:assert/strict";
import test from "node:test";
import type { Agent, DetectedHarness } from "../src/lib/api.ts";
import {
  computeNextAgentEfforts,
  formatEffortShort,
  resolveAgentEffortMeta,
} from "../src/lib/topicEffort.ts";

function makeAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: overrides.id ?? "codex",
    name: overrides.name ?? "砚砚",
    displayName: overrides.displayName ?? "砚砚",
    avatar: overrides.avatar ?? "",
    color: overrides.color ?? "#171715",
    adapter: overrides.adapter ?? "codex",
    model: overrides.model ?? "gpt-6.3-astra",
    reasoningEffort: overrides.reasoningEffort ?? "",
    aliases: overrides.aliases ?? [],
    available: overrides.available ?? true,
    createdAt: overrides.createdAt ?? "2026-12-15T00:00:00Z",
    updatedAt: overrides.updatedAt ?? "2026-12-15T00:00:00Z",
  };
}

const HARNESSES: DetectedHarness[] = [
  {
    id: "codex",
    label: "Codex",
    binary: "codex",
    installed: true,
    models: ["gpt-6.3-astra", "gpt-6.2-astra"],
    defaultModel: "gpt-6.3-astra",
    defaultEffort: "medium",
    defaultEffortLevels: ["low", "medium", "high", "xhigh", "max", "ultra", "persistent"],
    modelOptions: [
      {
        id: "gpt-6.3-astra",
        label: "GPT-6.3 Astra",
        defaultEffort: "medium",
        effortLevels: ["low", "medium", "high", "xhigh", "max", "ultra", "persistent"],
      },
      {
        id: "gpt-6.2-astra",
        label: "GPT-6.2 Astra",
        defaultEffort: "low",
        effortLevels: ["low", "medium", "high", "xhigh", "max", "ultra"],
      },
    ],
  },
];

test("resolveAgentEffortMeta prefers selected model levels and falls back to harness default", () => {
  const astra = makeAgent({ model: "gpt-6.3-astra" });
  const astraMeta = resolveAgentEffortMeta(astra, HARNESSES);
  assert.ok(astraMeta.efforts.includes("persistent"));
  assert.equal(astraMeta.defaultEffort, "medium");

  const v62 = makeAgent({ model: "gpt-6.2-astra" });
  const v62Meta = resolveAgentEffortMeta(v62, HARNESSES);
  assert.ok(!v62Meta.efforts.includes("persistent"));
  assert.equal(v62Meta.defaultEffort, "low");

  const cliDefault = makeAgent({ model: "" });
  const defMeta = resolveAgentEffortMeta(cliDefault, HARNESSES);
  assert.ok(defMeta.efforts.includes("persistent"));
  assert.equal(defMeta.defaultEffort, "medium");
});

test("computeNextAgentEfforts stores overrides, removes matches with global default, and clears cleanly", () => {
  const a1 = makeAgent({ id: "codex", reasoningEffort: "high" });
  const m1 = computeNextAgentEfforts({}, a1, "persistent");
  assert.deepEqual(m1, { codex: "persistent" });

  // Setting to agent's explicit global reasoningEffort removes the override.
  const m2 = computeNextAgentEfforts(m1, a1, "high");
  assert.deepEqual(m2, {});

  // Preserves other agents' overrides while clearing target.
  const a2 = makeAgent({ id: "claude", reasoningEffort: "" });
  const m3 = computeNextAgentEfforts({ codex: "persistent", claude: "max" }, a2, "");
  assert.deepEqual(m3, { codex: "persistent" });
});

test("formatEffortShort maps persistent and preserves unknown values", () => {
  assert.equal(formatEffortShort("persistent"), "持续");
  assert.equal(formatEffortShort("ultra"), "Ultra");
  assert.equal(formatEffortShort("custom"), "custom");
});
