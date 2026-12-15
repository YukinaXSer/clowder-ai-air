import assert from "node:assert/strict";
import test from "node:test";
import {
  EMPTY_DRAFT,
  deleteTopicDraft,
  getTopicDraft,
  subscribeTopicDraft,
  updateTopicDraft,
} from "../src/lib/draftStore.ts";

test("draftStore isolates notifications per topic key and clears empty drafts", () => {
  let hitsA = 0;
  let hitsB = 0;
  const unsubA = subscribeTopicDraft("topic-a", () => {
    hitsA += 1;
  });
  const unsubB = subscribeTopicDraft("topic-b", () => {
    hitsB += 1;
  });

  try {
    assert.deepEqual(getTopicDraft("topic-a"), EMPTY_DRAFT);

    updateTopicDraft("topic-a", (prev) => ({ ...prev, text: "hello" }));
    assert.equal(getTopicDraft("topic-a").text, "hello");
    assert.equal(hitsA, 1);
    assert.equal(hitsB, 0);

    // Updating with identical text & empty attachments should not re-notify if same ref.
    const snap = getTopicDraft("topic-a");
    updateTopicDraft("topic-a", snap);
    assert.equal(hitsA, 1);

    // Clearing draft resets to EMPTY_DRAFT and notifies only topic-a.
    updateTopicDraft("topic-a", { text: "", attachments: [] });
    assert.equal(getTopicDraft("topic-a"), EMPTY_DRAFT);
    assert.equal(hitsA, 2);
    assert.equal(hitsB, 0);

    updateTopicDraft("topic-b", { text: "world", attachments: [] });
    assert.equal(hitsB, 1);
    deleteTopicDraft("topic-b");
    assert.equal(getTopicDraft("topic-b"), EMPTY_DRAFT);
    assert.equal(hitsB, 2);
  } finally {
    unsubA();
    unsubB();
  }
});
