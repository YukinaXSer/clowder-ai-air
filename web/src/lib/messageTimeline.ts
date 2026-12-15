import type { Message, ToolEvent } from "./api.ts";

export type MessageTimelineBlock =
  | {
      kind: "steps";
      id: string;
      events: ToolEvent[];
      includeLegacyThinking: boolean;
      hasTrailingContent: boolean;
      isLastSteps: boolean;
    }
  | {
      kind: "text";
      id: string;
      text: string;
      isLastText: boolean;
    }
  | {
      kind: "steer";
      id: string;
      senderName: string;
      preview: string;
      refMessageId?: string;
      timestamp: string;
    };

/**
 * Splits a single agent message into an interleaved chronological timeline of
 * prose segments, process/tool groups, and human steer dividers.
 * Legacy messages (without textOffset metadata) degrade cleanly to [steps, text].
 */
export function buildMessageTimeline(
  message: Pick<Message, "content" | "thinking" | "toolEvents">,
): MessageTimelineBlock[] {
  const content = message.content ?? "";
  const events = message.toolEvents ?? [];
  const hasLegacyThinking = Boolean(
    message.thinking &&
      message.thinking.trim().length > 0 &&
      !events.some((ev) => ev.type === "thinking"),
  );

  const blocks: MessageTimelineBlock[] = [];
  const toolOwnerBlock = new Map<string, Extract<MessageTimelineBlock, { kind: "steps" }>>();
  const pendingToolIds = new Set<string>();
  let pendingSteps: ToolEvent[] = [];
  let cursor = 0;
  let stepsCounter = 0;
  let textCounter = 0;

  const flushSteps = () => {
    const includeLegacy = stepsCounter === 0 && hasLegacyThinking;
    if (pendingSteps.length === 0 && !includeLegacy) {
      return;
    }
    const block: Extract<MessageTimelineBlock, { kind: "steps" }> = {
      kind: "steps",
      id: `steps-${stepsCounter++}`,
      events: pendingSteps,
      includeLegacyThinking: includeLegacy,
      hasTrailingContent: false,
      isLastSteps: false,
    };
    for (const id of pendingToolIds) {
      toolOwnerBlock.set(id, block);
    }
    pendingToolIds.clear();
    pendingSteps = [];
    blocks.push(block);
  };

  const emitTextSlice = (endOffset: number) => {
    const clamped = Math.max(cursor, Math.min(endOffset, content.length));
    if (clamped <= cursor) return;
    const slice = content.slice(cursor, clamped);
    cursor = clamped;
    const trimmed = slice.trim();
    if (!trimmed) return;
    flushSteps();
    blocks.push({
      kind: "text",
      id: `text-${textCounter++}`,
      text: trimmed,
      isLastText: false,
    });
  };

  for (let i = 0; i < events.length; i++) {
    const ev = events[i];
    if (ev.type === "tool_result" && ev.id) {
      const owner = toolOwnerBlock.get(ev.id);
      if (owner) {
        owner.events.push(ev);
        continue;
      }
      if (pendingToolIds.has(ev.id)) {
        pendingSteps.push(ev);
        continue;
      }
    }

    if (typeof ev.textOffset === "number" && ev.textOffset > cursor) {
      emitTextSlice(ev.textOffset);
    }

    if (ev.type === "steer") {
      flushSteps();
      blocks.push({
        kind: "steer",
        id: ev.id || `steer-${blocks.length}`,
        senderName: (ev.input ?? "").trim(),
        preview: (ev.output ?? "").trim(),
        refMessageId: ev.refMessageId || undefined,
        timestamp: ev.timestamp,
      });
      continue;
    }

    if (ev.type === "tool_use" && ev.id) {
      pendingToolIds.add(ev.id);
    }
    pendingSteps.push(ev);
  }

  flushSteps();

  if (cursor < content.length) {
    const tail = content.slice(cursor).trim();
    if (tail.length > 0) {
      blocks.push({
        kind: "text",
        id: `text-${textCounter++}`,
        text: tail,
        isLastText: false,
      });
    }
  }

  let seenTrailingContent = false;
  let markedLastSteps = false;
  let markedLastText = false;
  for (let i = blocks.length - 1; i >= 0; i--) {
    const b = blocks[i];
    if (b.kind === "text") {
      if (!markedLastText) {
        b.isLastText = true;
        markedLastText = true;
      }
      seenTrailingContent = true;
    } else if (b.kind === "steer") {
      seenTrailingContent = true;
    } else if (b.kind === "steps") {
      b.hasTrailingContent = seenTrailingContent;
      if (!markedLastSteps) {
        b.isLastSteps = true;
        markedLastSteps = true;
      }
    }
  }

  return blocks;
}
