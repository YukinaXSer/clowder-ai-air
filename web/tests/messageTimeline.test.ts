import assert from "node:assert/strict";
import test from "node:test";
import type { Message } from "../src/lib/api.ts";
import { buildMessageTimeline } from "../src/lib/messageTimeline.ts";

function makeMsg(overrides: Partial<Message>): Message {
  return {
    id: overrides.id ?? "m1",
    topicId: overrides.topicId ?? "t1",
    seq: overrides.seq ?? 1,
    senderType: overrides.senderType ?? "agent",
    agentId: overrides.agentId ?? "antigravity",
    content: overrides.content ?? "",
    thinking: overrides.thinking,
    toolEvents: overrides.toolEvents,
    status: overrides.status ?? "complete",
    createdAt: overrides.createdAt ?? "2026-12-15T14:40:00Z",
  };
}

test("legacy messages without textOffset render as [steps, text]", () => {
  const blocks = buildMessageTimeline(
    makeMsg({
      thinking: "旧版思考",
      toolEvents: [
        { id: "t1", type: "tool_use", toolName: "Read", input: "a.go", status: "pending", timestamp: "" },
        { id: "t1", type: "tool_result", toolName: "Read", output: "ok", status: "ok", timestamp: "" },
      ],
      content: "最终回答",
    }),
  );

  assert.equal(blocks.length, 2);
  assert.equal(blocks[0].kind, "steps");
  assert.equal(blocks[0].includeLegacyThinking, true);
  assert.equal(blocks[0].hasTrailingContent, true);
  assert.equal(blocks[0].isLastSteps, true);
  assert.equal(blocks[1].kind, "text");
  if (blocks[1].kind === "text") {
    assert.equal(blocks[1].text, "最终回答");
    assert.equal(blocks[1].isLastText, true);
  }
});

test("interleaves prose segments, tool groups, and steer dividers using UTF-16 offsets", () => {
  // Include surrogate pair emoji ("🚀" has UTF-16 length 2) to verify offset parity with Go utf16CodeUnitLen.
  const seg1 = "🚀 已推送分支。";
  const sep1 = "\n\n";
  const seg2 = "发现 CI 失败，准备修复。";
  const sep2 = "\n\n";
  const seg3 = "已顺便更新 README 并重跑流水线。";
  const content = seg1 + sep1 + seg2 + sep2 + seg3;

  const offsetAfterSeg1 = seg1.length;
  const offsetAfterSeg2 = (seg1 + sep1 + seg2).length;

  const blocks = buildMessageTimeline(
    makeMsg({
      content,
      toolEvents: [
        { id: "t1", type: "tool_use", toolName: "Bash", input: "git push", status: "pending", textOffset: offsetAfterSeg1, timestamp: "" },
        { id: "t1", type: "tool_result", toolName: "Bash", output: "ok", status: "ok", textOffset: offsetAfterSeg1, timestamp: "" },
        { id: "steer-u2", type: "steer", toolName: "Steer", input: "刘政东", output: "顺便更新 README", refMessageId: "u2", textOffset: offsetAfterSeg2, timestamp: "" },
        { id: "t2", type: "tool_use", toolName: "Edit", input: "README.md", status: "pending", textOffset: offsetAfterSeg2, timestamp: "" },
        { id: "t2", type: "tool_result", toolName: "Edit", output: "ok", status: "ok", textOffset: offsetAfterSeg2, timestamp: "" },
      ],
    }),
  );

  assert.deepEqual(
    blocks.map((b) => b.kind),
    ["text", "steps", "text", "steer", "steps", "text"],
  );
  assert.equal(blocks[0].kind === "text" && blocks[0].text, "🚀 已推送分支。");
  assert.equal(blocks[0].kind === "text" && blocks[0].isLastText, false);
  assert.equal(blocks[1].kind === "steps" && blocks[1].events.length, 2);
  assert.equal(blocks[1].kind === "steps" && blocks[1].isLastSteps, false);
  assert.equal(blocks[1].kind === "steps" && blocks[1].hasTrailingContent, true);
  assert.equal(blocks[2].kind === "text" && blocks[2].text, "发现 CI 失败，准备修复。");
  assert.equal(blocks[3].kind === "steer" && blocks[3].refMessageId, "u2");
  assert.equal(blocks[3].kind === "steer" && blocks[3].senderName, "刘政东");
  assert.equal(blocks[3].kind === "steer" && blocks[3].preview, "顺便更新 README");
  assert.equal(blocks[4].kind === "steps" && blocks[4].events.length, 2);
  assert.equal(blocks[4].kind === "steps" && blocks[4].isLastSteps, true);
  assert.equal(blocks[4].kind === "steps" && blocks[4].hasTrailingContent, true);
  assert.equal(blocks[5].kind === "text" && blocks[5].text, "已顺便更新 README 并重跑流水线。");
  assert.equal(blocks[5].kind === "text" && blocks[5].isLastText, true);
});

test("merges consecutive tool groups separated only by whitespace and pairs async tool_result back to owner", () => {
  const content = "  \n\n中间流式文字\n\n最终完成";
  const blocks = buildMessageTimeline(
    makeMsg({
      content,
      toolEvents: [
        { id: "t1", type: "tool_use", toolName: "Read", input: "a.go", status: "pending", textOffset: 0, timestamp: "" },
        { id: "t2", type: "tool_use", toolName: "Read", input: "b.go", status: "pending", textOffset: 4, timestamp: "" },
        { id: "t2", type: "tool_result", toolName: "Read", output: "ok-b", status: "ok", textOffset: 4, timestamp: "" },
        { id: "t3", type: "tool_use", toolName: "Bash", input: "go test", status: "pending", textOffset: 10, timestamp: "" },
        // t1 result arrives later after "中间流式文字" was emitted -> still pairs with first steps group!
        { id: "t1", type: "tool_result", toolName: "Read", output: "ok-a", status: "ok", textOffset: 10, timestamp: "" },
        { id: "t3", type: "tool_result", toolName: "Bash", output: "pass", status: "ok", textOffset: 10, timestamp: "" },
      ],
    }),
  );

  assert.deepEqual(
    blocks.map((b) => b.kind),
    ["steps", "text", "steps", "text"],
  );
  if (blocks[0].kind === "steps") {
    assert.deepEqual(
      blocks[0].events.map((e) => `${e.type}:${e.id}`),
      ["tool_use:t1", "tool_use:t2", "tool_result:t2", "tool_result:t1"],
    );
  }
  if (blocks[1].kind === "text") {
    assert.equal(blocks[1].text, "中间流式文字");
  }
  if (blocks[2].kind === "steps") {
    assert.deepEqual(
      blocks[2].events.map((e) => `${e.type}:${e.id}`),
      ["tool_use:t3", "tool_result:t3"],
    );
  }
  if (blocks[3].kind === "text") {
    assert.equal(blocks[3].text, "最终完成");
  }
});
