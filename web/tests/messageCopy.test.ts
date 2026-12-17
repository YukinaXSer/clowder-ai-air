import assert from "node:assert/strict";
import test from "node:test";
import type { Attachment } from "../src/lib/api.ts";
import {
  fetchAttachmentsAsFiles,
  formatUserMessageCopyText,
  getAttachmentCopyText,
  getUserPrimaryCopyMode,
} from "../src/lib/messageCopy.ts";

const IMG_1: Attachment = {
  id: "att-img-1",
  name: "loss_curve.png",
  mimeType: "image/png",
  size: 24576,
  path: "/tmp/loss_curve.png",
  isImage: true,
  url: "/api/v1/attachments/att-img-1",
};

const IMG_2: Attachment = {
  id: "att-img-2",
  name: "grad_spike.png",
  mimeType: "image/png",
  size: 18432,
  path: "/tmp/grad_spike.png",
  isImage: true,
  url: "/api/v1/attachments/att-img-2",
};

const FILE_1: Attachment = {
  id: "att-file-1",
  name: "metrics.json",
  mimeType: "application/json",
  size: 9200,
  lines: 428,
  path: "/tmp/metrics.json",
  isText: true,
  url: "/api/v1/attachments/att-file-1",
};

test("getUserPrimaryCopyMode classifies empty, plain text, single image, and composite messages", () => {
  assert.equal(getUserPrimaryCopyMode("", []), "none");
  assert.equal(getUserPrimaryCopyMode("   \n  ", undefined), "none");
  assert.equal(getUserPrimaryCopyMode("@砚砚 解释一下实验", []), "text");
  assert.equal(getUserPrimaryCopyMode("", [IMG_1]), "single-image");
  assert.equal(getUserPrimaryCopyMode("   ", [IMG_1]), "single-image");
  assert.equal(getUserPrimaryCopyMode("", [{ ...IMG_1, url: undefined }]), "composite");
  assert.equal(getUserPrimaryCopyMode("", [IMG_1, IMG_2]), "composite");
  assert.equal(getUserPrimaryCopyMode("", [FILE_1]), "composite");
  assert.equal(getUserPrimaryCopyMode("对比曲线", [IMG_1, FILE_1]), "composite");
});

test("getAttachmentCopyText prefers trimmed path and falls back to name", () => {
  assert.equal(getAttachmentCopyText(FILE_1), "/tmp/metrics.json");
  assert.equal(getAttachmentCopyText({ ...FILE_1, path: "  /a/b.txt  " }), "/a/b.txt");
  assert.equal(getAttachmentCopyText({ ...FILE_1, path: "" }), "metrics.json");
  assert.equal(getAttachmentCopyText({ ...FILE_1, path: undefined }), "metrics.json");
});

test("formatUserMessageCopyText handles plain text, single file, multi-attachment, and composite messages", () => {
  assert.equal(formatUserMessageCopyText("@砚砚 你好", []), "@砚砚 你好");
  assert.equal(formatUserMessageCopyText("", [FILE_1]), "/tmp/metrics.json");
  assert.equal(formatUserMessageCopyText("", [{ ...FILE_1, path: undefined }]), "metrics.json");

  const multiAttOnly = formatUserMessageCopyText("", [IMG_1, FILE_1]);
  assert.equal(
    multiAttOnly,
    "- [图片] loss_curve.png -> `/tmp/loss_curve.png`\n- [文件] metrics.json (428 行) -> `/tmp/metrics.json`",
  );

  const composite = formatUserMessageCopyText("看下这两份材料", [
    IMG_1,
    { ...FILE_1, lines: undefined, size: 2048, path: undefined },
  ]);
  assert.equal(
    composite,
    "看下这两份材料\n\n- [图片] loss_curve.png -> `/tmp/loss_curve.png`\n- [文件] metrics.json (2.0 KB)",
  );
});

test("fetchAttachmentsAsFiles downloads reachable attachments and falls back to local path on failure", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async (input: URL | RequestInfo) => {
    const url = String(input);
    if (url === IMG_1.url) {
      return new Response(new Uint8Array([1, 2, 3]), {
        status: 200,
        headers: { "Content-Type": "image/png" },
      });
    }
    return new Response(null, { status: 404 });
  }) as typeof fetch;

  try {
    const res = await fetchAttachmentsAsFiles([
      IMG_1,
      FILE_1,
      { ...IMG_2, url: undefined, path: "  /tmp/only-path.png  " },
      { ...IMG_2, url: undefined, path: undefined },
    ]);
    assert.equal(res.files.length, 1);
    assert.equal(res.files[0].name, "loss_curve.png");
    assert.equal(res.files[0].type, "image/png");
    assert.deepEqual(res.fallbackPaths, ["/tmp/metrics.json", "/tmp/only-path.png"]);
  } finally {
    globalThis.fetch = originalFetch;
  }
});
