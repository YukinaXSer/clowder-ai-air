import assert from "node:assert/strict";
import test from "node:test";
import {
  formatLinkHeaderLabel,
  parseSafeExternalURL,
  shouldInterceptDesktopAnchorClick,
} from "../src/lib/externalLink.ts";

test("parseSafeExternalURL allows safe external schemes and blocks XSS/local schemes", () => {
  assert.deepEqual(parseSafeExternalURL("https://github.com/org/repo?a=1&b=2"), {
    url: "https://github.com/org/repo?a=1&b=2",
    scheme: "https",
  });
  assert.deepEqual(parseSafeExternalURL("http://localhost:8080/docs"), {
    url: "http://localhost:8080/docs",
    scheme: "http",
  });
  assert.deepEqual(parseSafeExternalURL("mailto:hi@example.com"), {
    url: "mailto:hi@example.com",
    scheme: "mailto",
  });
  assert.deepEqual(parseSafeExternalURL("tel:+8613800138000"), {
    url: "tel:+8613800138000",
    scheme: "tel",
  });

  assert.equal(parseSafeExternalURL("javascript:alert(1)"), null);
  assert.equal(parseSafeExternalURL("file:///Users/alice/a.md"), null);
  assert.equal(parseSafeExternalURL("data:text/html,<script>alert(1)</script>"), null);
  assert.equal(parseSafeExternalURL("https://example.com/\nfoo"), null);
  assert.equal(parseSafeExternalURL(""), null);
});

test("formatLinkHeaderLabel strips schemes cleanly", () => {
  assert.equal(formatLinkHeaderLabel("https://github.com/org/repo"), "github.com/org/repo");
  assert.equal(formatLinkHeaderLabel("https://example.com/"), "example.com");
  assert.equal(formatLinkHeaderLabel("mailto:hi@example.com?subject=hello"), "hi@example.com");
  assert.equal(formatLinkHeaderLabel("tel:+8613800138000"), "+8613800138000");
});

test("shouldInterceptDesktopAnchorClick intercepts external links without breaking downloads or same-origin navigation", () => {
  assert.equal(
    shouldInterceptDesktopAnchorClick("https://github.com/org/repo", {
      target: "_blank",
      currentOrigin: "http://127.0.0.1:3030",
    }),
    true,
  );
  assert.equal(
    shouldInterceptDesktopAnchorClick("https://example.com/page", {
      target: null,
      currentOrigin: "http://127.0.0.1:3030",
    }),
    true,
  );
  assert.equal(
    shouldInterceptDesktopAnchorClick("mailto:hi@example.com", {
      currentOrigin: "http://127.0.0.1:3030",
    }),
    true,
  );
  // Downloads must stay handled natively by the webview, not routed to browser opener.
  assert.equal(
    shouldInterceptDesktopAnchorClick("https://example.com/file.png", {
      hasDownload: true,
      target: "_blank",
      currentOrigin: "http://127.0.0.1:3030",
    }),
    false,
  );
  // Same-origin non-_blank links and anchors must not be intercepted.
  assert.equal(
    shouldInterceptDesktopAnchorClick("http://127.0.0.1:3030/api/v1/topics/1/file", {
      currentOrigin: "http://127.0.0.1:3030",
    }),
    false,
  );
  assert.equal(
    shouldInterceptDesktopAnchorClick("#section", {
      currentOrigin: "http://127.0.0.1:3030",
    }),
    false,
  );
  assert.equal(
    shouldInterceptDesktopAnchorClick("javascript:alert(1)", {
      target: "_blank",
      currentOrigin: "http://127.0.0.1:3030",
    }),
    false,
  );
});
