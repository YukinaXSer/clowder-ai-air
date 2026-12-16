import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

const REACT_HOOK_NAME = /^use[A-Z]/;

function getHookCallName(node: ts.Node): string | null {
  if (!ts.isCallExpression(node)) return null;
  const expr = node.expression;
  const name = ts.isIdentifier(expr)
    ? expr.text
    : ts.isPropertyAccessExpression(expr)
      ? expr.name.text
      : "";
  return REACT_HOOK_NAME.test(name) ? name : null;
}

function containsJsx(node: ts.Node): boolean {
  let found = false;
  function visit(n: ts.Node) {
    if (found) return;
    if (
      ts.isJsxElement(n) ||
      ts.isJsxSelfClosingElement(n) ||
      ts.isJsxFragment(n)
    ) {
      found = true;
      return;
    }
    if (n !== node && ts.isFunctionLike(n)) return;
    ts.forEachChild(n, visit);
  }
  visit(node);
  return found;
}

function getFunctionName(fn: ts.FunctionLikeDeclaration): string {
  if (fn.name && ts.isIdentifier(fn.name)) return fn.name.text;
  const parent = fn.parent;
  if (ts.isVariableDeclaration(parent) && ts.isIdentifier(parent.name)) {
    return parent.name.text;
  }
  if (
    ts.isCallExpression(parent) &&
    ts.isVariableDeclaration(parent.parent) &&
    ts.isIdentifier(parent.parent.name)
  ) {
    return parent.parent.name.text;
  }
  return "";
}

function isReactComponentOrHook(fn: ts.FunctionLikeDeclaration, filePath: string): boolean {
  const name = getFunctionName(fn);
  if (REACT_HOOK_NAME.test(name)) return true;
  if (filePath.endsWith(".tsx")) {
    if (/^[A-Z]/.test(name)) return true;
    if (fn.body && containsJsx(fn.body)) return true;
  }
  return false;
}

function hasEarlyExit(node: ts.Node): boolean {
  if (ts.isFunctionLike(node)) return false;
  if (ts.isReturnStatement(node) || ts.isThrowStatement(node)) return true;
  let found = false;
  ts.forEachChild(node, (child) => {
    if (!found && hasEarlyExit(child)) found = true;
  });
  return found;
}

function findHookViolationsInSource(filePath: string, sourceText: string): string[] {
  const sf = ts.createSourceFile(filePath, sourceText, ts.ScriptTarget.Latest, true);
  const violations: string[] = [];

  function checkFunction(fn: ts.FunctionLikeDeclaration) {
    if (!fn.body || !ts.isBlock(fn.body)) return;
    if (!isReactComponentOrHook(fn, filePath)) return;

    let earlyExitLine = 0;

    function scanExpression(node: ts.Node, inConditional: boolean) {
      if (ts.isFunctionLike(node)) return;

      const hookName = getHookCallName(node);
      if (hookName) {
        const line = sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1;
        if (earlyExitLine > 0) {
          violations.push(
            `${filePath}:${line}: ${hookName}() called after early return/throw at line ${earlyExitLine}`,
          );
        } else if (inConditional) {
          violations.push(
            `${filePath}:${line}: ${hookName}() called inside conditional/loop branch`,
          );
        }
      }

      if (ts.isIfStatement(node)) {
        scanExpression(node.expression, inConditional);
        scanExpression(node.thenStatement, true);
        if (node.elseStatement) scanExpression(node.elseStatement, true);
        return;
      }
      if (ts.isConditionalExpression(node)) {
        scanExpression(node.condition, inConditional);
        scanExpression(node.whenTrue, true);
        scanExpression(node.whenFalse, true);
        return;
      }
      if (
        ts.isBinaryExpression(node) &&
        (node.operatorToken.kind === ts.SyntaxKind.AmpersandAmpersandToken ||
          node.operatorToken.kind === ts.SyntaxKind.BarBarToken ||
          node.operatorToken.kind === ts.SyntaxKind.QuestionQuestionToken)
      ) {
        scanExpression(node.left, inConditional);
        scanExpression(node.right, true);
        return;
      }

      const nextConditional =
        inConditional ||
        ts.isForStatement(node) ||
        ts.isForInStatement(node) ||
        ts.isForOfStatement(node) ||
        ts.isWhileStatement(node) ||
        ts.isDoStatement(node) ||
        ts.isSwitchStatement(node);

      ts.forEachChild(node, (child) => scanExpression(child, nextConditional));
    }

    for (const stmt of fn.body.statements) {
      scanExpression(stmt, false);
      if (
        earlyExitLine === 0 &&
        !ts.isReturnStatement(stmt) &&
        !ts.isThrowStatement(stmt) &&
        hasEarlyExit(stmt)
      ) {
        earlyExitLine = sf.getLineAndCharacterOfPosition(stmt.getStart(sf)).line + 1;
      }
    }
  }

  function visit(node: ts.Node) {
    if (ts.isFunctionLike(node)) checkFunction(node);
    ts.forEachChild(node, visit);
  }

  visit(sf);
  return violations;
}

test("React hooks checker catches hooks called after early returns or inside branches", () => {
  const badAfterReturn = `
    export function BadBlock({ lang, code }: { lang: string; code: string }) {
      const [open, setOpen] = useState(false);
      if (lang === "mermaid") {
        return <div />;
      }
      const highlighted = useMemo(() => code, [code]);
      return <pre>{highlighted}</pre>;
    }
  `;
  const badConditional = `
    export function BadCond({ flag }: { flag: boolean }) {
      const v = flag ? useMemo(() => 1, []) : 0;
      return <div>{v}</div>;
    }
  `;
  assert.equal(findHookViolationsInSource("BadBlock.tsx", badAfterReturn).length, 1);
  assert.equal(findHookViolationsInSource("BadCond.tsx", badConditional).length, 1);
});

test("all React components and custom hooks in web/src obey Rules of Hooks ordering", () => {
  const srcRoot = path.resolve(import.meta.dirname, "..", "src");
  const violations: string[] = [];

  function walk(dir: string) {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
        continue;
      }
      if (!entry.name.endsWith(".ts") && !entry.name.endsWith(".tsx")) {
        continue;
      }
      const rel = path.relative(srcRoot, full);
      const sourceText = fs.readFileSync(full, "utf8");
      violations.push(...findHookViolationsInSource(rel, sourceText));
    }
  }

  walk(srcRoot);
  assert.deepEqual(
    violations,
    [],
    `Found Rules of Hooks violations (causes React error #300/#310):\n${violations.join("\n")}`,
  );
});
