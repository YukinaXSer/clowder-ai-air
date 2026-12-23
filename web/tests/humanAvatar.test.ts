import assert from "node:assert/strict";
import test from "node:test";
import {
  extractHumanInitial,
  HUMAN_AVATAR_TONES,
  parseHumanAvatar,
  pickHumanAvatarTone,
} from "../src/lib/humanAvatar.ts";

test("extractHumanInitial handles Chinese, Latin, emoji, and empty names", () => {
  assert.equal(extractHumanInitial("刘政东"), "刘");
  assert.equal(extractHumanInitial("alex"), "A");
  assert.equal(extractHumanInitial("  bob  "), "B");
  assert.equal(extractHumanInitial(""), "我");
  assert.equal(extractHumanInitial("", "?"), "?");
});

test("pickHumanAvatarTone is deterministic and always maps into the 8 pastel tones", () => {
  const t1 = pickHumanAvatarTone("device-abc-123");
  const t2 = pickHumanAvatarTone("device-abc-123");
  assert.equal(t1, t2);
  assert.ok(HUMAN_AVATAR_TONES.includes(t1));
});

test("parseHumanAvatar handles image, emoji, explicit mono tone, and safe fallback", () => {
  const img = parseHumanAvatar("data:image/webp;base64,UklGRh4AAABXRUJQ", "刘政东");
  assert.deepEqual(img, { kind: "image", src: "data:image/webp;base64,UklGRh4AAABXRUJQ" });

  const em = parseHumanAvatar("emoji:🧑‍💻", "刘政东");
  assert.deepEqual(em, { kind: "emoji", emoji: "🧑‍💻" });

  const mono = parseHumanAvatar("mono:sage", "刘政东");
  assert.deepEqual(mono, { kind: "mono", initial: "刘", tone: "sage", explicitTone: true });

  // Unsupported SVG / external URL / unknown tone cleanly fall back to deterministic pastel initial.
  const svgFallback = parseHumanAvatar("data:image/svg+xml,<svg/>", "政东", "dev-1");
  assert.equal(svgFallback.kind, "mono");
  if (svgFallback.kind === "mono") {
    assert.equal(svgFallback.initial, "政");
    assert.equal(svgFallback.explicitTone, false);
    assert.equal(svgFallback.tone, pickHumanAvatarTone("dev-1"));
  }

  const badToneFallback = parseHumanAvatar("mono:neon", "Alex", "dev-2");
  assert.equal(badToneFallback.kind, "mono");
  if (badToneFallback.kind === "mono") {
    assert.equal(badToneFallback.initial, "A");
    assert.equal(badToneFallback.explicitTone, false);
  }
});
