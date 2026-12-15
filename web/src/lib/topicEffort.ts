import type { Agent, DetectedHarness } from "./api";

export const EFFORT_SHORT: Record<string, string> = {
  none: "关闭",
  low: "低",
  medium: "中",
  high: "高",
  xhigh: "极高",
  max: "最大",
  ultra: "Ultra",
  persistent: "持续",
};

export function formatEffortShort(level: string): string {
  const key = level.trim().toLowerCase();
  return EFFORT_SHORT[key] ?? level;
}

export interface AgentEffortMeta {
  efforts: string[];
  defaultEffort: string;
}

export function resolveAgentEffortMeta(
  agent: Agent,
  harnesses: DetectedHarness[],
): AgentEffortMeta {
  const harness = harnesses.find((h) => h.id === agent.adapter);
  const options = harness?.modelOptions ?? [];
  const selectedOpt = agent.model
    ? options.find((o) => o.id === agent.model)
    : undefined;
  const efforts =
    selectedOpt?.effortLevels && selectedOpt.effortLevels.length > 0
      ? selectedOpt.effortLevels
      : harness?.defaultEffortLevels ?? [];
  const defaultEffort = selectedOpt?.defaultEffort || harness?.defaultEffort || "";
  return { efforts, defaultEffort };
}

export function computeNextAgentEfforts(
  current: Record<string, string>,
  agent: Pick<Agent, "id" | "reasoningEffort">,
  nextEffort: string,
): Record<string, string> {
  const clean = nextEffort.trim();
  const global = (agent.reasoningEffort ?? "").trim();
  const nextMap: Record<string, string> = {};
  for (const [k, v] of Object.entries(current)) {
    const ck = k.trim();
    const cv = v.trim();
    if (ck && cv && ck !== agent.id) {
      nextMap[ck] = cv;
    }
  }
  if (clean && clean !== global) {
    nextMap[agent.id] = clean;
  }
  return nextMap;
}
