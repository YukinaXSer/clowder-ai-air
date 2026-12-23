import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

const WEB_ROOT = path.resolve(import.meta.dirname, "..");
const SRC_DIR = path.resolve(WEB_ROOT, "src");

function stripCssComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

function readRuleBody(relPath: string, selector: string): string {
  const css = stripCssComments(fs.readFileSync(path.join(SRC_DIR, relPath), "utf8"));
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const match = css.match(new RegExp(`(?:^|\\})\\s*${escaped}\\s*\\{([^}]*)\\}`));
  assert.ok(match, `${relPath} must define rule ${selector}`);
  return match[1];
}

function parsePxDecl(body: string, props: string[]): number | null {
  for (const prop of props) {
    const m = body.match(new RegExp(`(?:^|;)\\s*${prop}\\s*:\\s*([0-9]+(?:\\.[0-9]+)?)px\\b`));
    if (m) return Number(m[1]);
  }
  return null;
}

test("font slider glyphs and update pill close/action controls meet >= 24px hit-target floor", () => {
  const fontGlyphBody = readRuleBody("components/GeneralSettingsTab.css", ".font-glyph");
  const glyphW = parsePxDecl(fontGlyphBody, ["min-width", "width"]);
  const glyphH = parsePxDecl(fontGlyphBody, ["min-height", "height"]);
  assert.ok(glyphW !== null && glyphW >= 24, `.font-glyph width/min-width must be >= 24px (got ${glyphW})`);
  assert.ok(glyphH !== null && glyphH >= 24, `.font-glyph height/min-height must be >= 24px (got ${glyphH})`);

  const closeBody = readRuleBody("components/UpdateNotice.css", ".update-pill__close");
  const closeW = parsePxDecl(closeBody, ["width", "min-width"]);
  const closeH = parsePxDecl(closeBody, ["height", "min-height"]);
  assert.ok(closeW !== null && closeW >= 24, `.update-pill__close width must be >= 24px (got ${closeW})`);
  assert.ok(closeH !== null && closeH >= 24, `.update-pill__close height must be >= 24px (got ${closeH})`);

  const actionBody = readRuleBody("components/UpdateNotice.css", ".update-pill__action");
  const actionH = parsePxDecl(actionBody, ["min-height", "height"]);
  assert.ok(actionH !== null && actionH >= 24, `.update-pill__action height/min-height must be >= 24px (got ${actionH})`);
});

test("OverviewTab wraps empty-quota action buttons in a gapped flex container", async () => {
  const actionsBody = readRuleBody("components/UsageQuotas.css", ".usage-quota-actions");
  assert.match(actionsBody, /display\s*:\s*flex\b/, ".usage-quota-actions must use flex layout");
  assert.match(actionsBody, /flex-wrap\s*:\s*wrap\b/, ".usage-quota-actions must wrap gracefully");
  const gapPx = parsePxDecl(actionsBody, ["gap", "column-gap"]);
  assert.ok(gapPx !== null && gapPx >= 6, `.usage-quota-actions must define gap >= 6px (got ${gapPx})`);

  const vite = await createServer({
    root: WEB_ROOT,
    configFile: false,
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
    optimizeDeps: { noDiscovery: true },
    esbuild: { jsx: "automatic" },
    appType: "custom",
    logLevel: "error",
  });
  try {
    const { OverviewTab } = await vite.ssrLoadModule("/src/components/usage/OverviewTab.tsx");
    const baseProps = {
      onOpenAccountSettings: () => {},
      agentById: new Map(),
      summary: null,
      loading: false,
      quotasLoading: false,
      refreshingAllQuotas: false,
      refreshingProviders: {},
      nowMs: Date.now(),
      quotaShowRemaining: true,
      onToggleQuotaMode: () => {},
      maskAccounts: false,
      onToggleMask: () => {},
      onRefreshQuota: () => {},
      currency: "USD" as const,
      usdToCny: 7.2,
      sortBy: "cost" as const,
      onChangeSort: () => {},
      collapsed: {},
      onToggleCollapse: () => {},
      onEditModelPrice: () => {},
      onDrillDay: () => {},
      onDrillAgent: () => {},
      onDrillModel: () => {},
      onDrillProject: () => {},
    };
    const html = renderToStaticMarkup(
      createElement(OverviewTab, {
        ...baseProps,
        quotas: { cards: [], refreshing: false },
      }),
    );

    const actionsBlock = html.match(/<div class="usage-quota-actions">([\s\S]*?)<\/div>/);
    assert.ok(actionsBlock, "empty-quota buttons must be wrapped inside .usage-quota-actions");
    const buttons = actionsBlock[1].match(/<button\b[^>]*class="usage-pill-btn"/g) ?? [];
    assert.equal(buttons.length, 2, "both empty-quota action buttons should render inside .usage-quota-actions");
    assert.match(actionsBlock[1], /OpenCode Go/);
    assert.match(actionsBlock[1], /添加账号|Add an account/);

    const populatedHtml = renderToStaticMarkup(
      createElement(OverviewTab, {
        ...baseProps,
        quotas: {
          cards: [{ provider: "opencode-go", name: "OpenCode Go", windows: [] }],
          refreshing: false,
        },
      }),
    );
    assert.doesNotMatch(
      populatedHtml,
      /class="usage-quota-actions"/,
      "must not render an empty .usage-quota-actions wrapper when no action buttons apply",
    );
  } finally {
    await vite.close();
  }
});
