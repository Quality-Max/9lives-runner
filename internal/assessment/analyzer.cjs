'use strict';

// Parse source only. Never import a spec, configuration, or application module.
class AnalysisError extends Error {
  constructor(code) { super(code); this.code = code; }
}

function createAnalyzer(ts) {
  if (ts.version !== '5.9.3' || typeof ts.createSourceFile !== 'function') throw new AnalysisError('parser-unavailable');
  const idPattern = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$/;
  // Playwright 1.61.1's locator, page, API response and function async matchers,
  // unchanged through 1.65.1. The regression suite checks this against the
  // installed public type declarations; CI installs each qualified release.
  const asyncMatchers = new Set([
    'toBeAttached', 'toBeChecked', 'toBeDisabled', 'toBeEditable', 'toBeEmpty',
    'toBeEnabled', 'toBeFocused', 'toBeHidden', 'toBeInViewport', 'toBeVisible',
    'toContainClass', 'toContainText', 'toHaveAccessibleDescription',
    'toHaveAccessibleErrorMessage', 'toHaveAccessibleName', 'toHaveAttribute',
    'toHaveClass', 'toHaveCount', 'toHaveCSS', 'toHaveId', 'toHaveJSProperty',
    'toHaveRole', 'toHaveScreenshot', 'toHaveText', 'toHaveValue', 'toHaveValues',
    'toHaveTitle', 'toHaveURL', 'toMatchAriaSnapshot', 'toBeOK', 'toPass',
  ]);
  // Its generic and snapshot matchers, which are synchronous unless chained
  // through resolves/rejects. Any other matcher, such as a custom one or one
  // from a newer release, has unknown timing.
  const syncMatchers = new Set([
    'toBe', 'toBeCloseTo', 'toBeDefined', 'toBeFalsy', 'toBeGreaterThan',
    'toBeGreaterThanOrEqual', 'toBeInstanceOf', 'toBeLessThan', 'toBeLessThanOrEqual',
    'toBeNaN', 'toBeNull', 'toBeTruthy', 'toBeUndefined', 'toContain', 'toContainEqual',
    'toEqual', 'toHaveLength', 'toHaveProperty', 'toMatch', 'toMatchObject',
    'toStrictEqual', 'toThrow', 'toThrowError', 'toMatchSnapshot',
  ]);
  // @9l/playwright target assertions (9l.target/6): on a control from
  // app.getByTestId(...), and the app-level keyboard check. Each polls the
  // driver and rejects when the state is not reached, so it is asynchronous.
  const targetControlMatchers = new Set(['toBeVisible', 'toBeHidden', 'toHaveText', 'toHaveState', 'toHaveError']);
  const targetAppMatchers = new Set(['toHaveKeyboard']);
  // Operators whose right operand runs only for some values of the left.
  const shortCircuits = new Set([ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken]);
  // Page, frame, locator, handle and context methods whose function arguments
  // Playwright serializes and runs in the browser.
  const browserMethods = new Set(['evaluate', 'evaluateHandle', 'evaluateAll', '$eval', '$$eval', 'waitForFunction', 'addInitScript']);
  // The identifier a property/call chain starts from.
  const root = expression => {
    while (ts.isPropertyAccessExpression(expression) || ts.isCallExpression(expression)) expression = expression.expression;
    return ts.isIdentifier(expression) ? expression.text : '';
  };
  // Methods whose first string argument is always a selector, and methods
  // whose first argument is a selector only in the page form that also takes
  // a value (page.fill(selector, value), but locator.fill(value, options)).
  const selectorMethods = new Set(['locator', 'frameLocator', '$', '$$', '$eval', '$$eval', 'waitForSelector', 'click', 'dblclick',
    'check', 'uncheck', 'setChecked', 'hover', 'tap', 'focus', 'textContent', 'innerText', 'innerHTML', 'inputValue', 'isVisible',
    'isHidden', 'isEnabled', 'isDisabled', 'isChecked', 'isEditable']);
  const valueSelectorMethods = new Set(['fill', 'type', 'press', 'selectOption', 'setInputFiles', 'getAttribute', 'dispatchEvent', 'dragAndDrop']);
  const positionalCss = /:(?:nth-child|nth-last-child|nth-of-type|nth-last-of-type|first-child|last-child|first-of-type|last-of-type|only-child|only-of-type)\b/i;
  // Playwright reads a selector part as XPath when it says so or starts with
  // `//` or `..`, optionally after opening parentheses.
  const selectorKind = text => {
    const parts = text.split('>>').map(part => part.trim());
    if (parts.some(part => /^xpath=/i.test(part) || /^\(*\/\//.test(part) || part.startsWith('..'))) return 'xpath';
    if (parts.some(part => /^nth=|:nth-match\(/i.test(part))) return 'position';
    if (parts.some(part => positionalCss.test(part))) return 'positional-css';
    return null;
  };
  // Debugging leftovers and locators tied to document structure or element
  // order, each with the node that locates it. A pause is recognized only on a
  // browser fixture chain.
  const hazards = (node, roots) => {
    if (node.kind === ts.SyntaxKind.DebuggerStatement) return [{ node, kind: 'debugger-statement' }];
    if (!ts.isCallExpression(node) || !ts.isPropertyAccessExpression(node.expression)) return [];
    const method = node.expression.name, args = node.arguments;
    if (method.text === 'pause') return args.length === 0 && roots.has(root(node.expression)) ? [{ node: method, kind: 'page-pause' }] : [];
    const index = args[0] && ts.isPrefixUnaryExpression(args[0]) && args[0].operator === ts.SyntaxKind.MinusToken ? args[0].operand : args[0];
    if ((['first', 'last'].includes(method.text) && args.length === 0) || (method.text === 'nth' && args.length === 1 && ts.isNumericLiteral(index))) {
      return [{ node: method, kind: 'position' }];
    }
    const valued = valueSelectorMethods.has(method.text);
    if (!selectorMethods.has(method.text) && !(valued && args.length >= 2 && !ts.isObjectLiteralExpression(args[1]))) return [];
    return args.slice(0, method.text === 'dragAndDrop' ? 2 : 1).flatMap(arg => {
      const kind = ts.isStringLiteral(arg) || ts.isNoSubstitutionTemplateLiteral(arg) ? selectorKind(arg.text) : null;
      return kind ? [{ node: arg, kind }] : [];
    });
  };

  // A JavaScript spec is parsed as Playwright loads it: JSX is allowed in any
  // file, TypeScript-only syntax is not. TypeScript reports that syntax only
  // through a program, so one is built over the single in-memory file. The
  // host serves nothing else: no lib, no module resolution, no type roots.
  const javaScriptOnly = file => {
    const host = {
      getSourceFile: name => (name === file.fileName ? file : void 0),
      getDefaultLibFileName: () => 'lib.d.ts',
      writeFile: () => {},
      getCurrentDirectory: () => '/',
      getCanonicalFileName: name => name,
      useCaseSensitiveFileNames: () => true,
      getNewLine: () => '\n',
      fileExists: name => name === file.fileName,
      readFile: () => void 0,
      directoryExists: () => false,
      getDirectories: () => [],
    };
    const options = { noLib: true, noResolve: true, allowJs: true, jsx: ts.JsxEmit.Preserve, types: [], typeRoots: [] };
    return ts.createProgram([file.fileName], options, host).getSyntacticDiagnostics(file).length === 0;
  };

  function analyze(source, options = {}) {
    const javascript = options.javascript === true;
    const file = javascript
      ? ts.createSourceFile('input.jsx', source, ts.ScriptTarget.Latest, true, ts.ScriptKind.JSX)
      : ts.createSourceFile('input.tsx', source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
    if (file.parseDiagnostics.length) throw new AnalysisError('syntax');
    if (javascript && !javaScriptOnly(file)) throw new AnalysisError('typescript-in-javascript');
    // Target tests: a file-level `const test = createTargetTest(...)` from
    // @9l/playwright declares a test whose `app` fixture drives a target.
    const tests = new Set(), expects = new Set(), foreignTests = new Set(), factories = new Set(), targetTests = new Set();
    const declaredTargets = new Set();
    const targetModules = options.targetModules;
    // Local code can replace a shared fixture's `app` out of sight: a
    // top-level test.use in any module this file loads applies to this
    // file's tests. So a fixture from another module, and a fixture module
    // itself, are trusted only when the file loads no local module except
    // through `import {…} from` a known fixture module: no namespace, default
    // or side-effect import, no other relative import or re-export, and no
    // dynamic import() or require() of a relative path.
    const relative = specifier => specifier.startsWith('./') || specifier.startsWith('../');
    const loadsOnlyKnownModules = (() => {
      for (const statement of file.statements) {
        if ((ts.isImportDeclaration(statement) || ts.isExportDeclaration(statement)) && statement.moduleSpecifier
          && ts.isStringLiteralLike(statement.moduleSpecifier) && relative(statement.moduleSpecifier.text)) {
          if (ts.isExportDeclaration(statement)) return false;
          const clause = statement.importClause;
          if (!targetModules || !Object.prototype.hasOwnProperty.call(targetModules, statement.moduleSpecifier.text)) return false;
          if (!clause || clause.name || !clause.namedBindings || !ts.isNamedImports(clause.namedBindings)) return false;
        }
      }
      let dynamic = false;
      (function visit(node) {
        if (dynamic) return;
        if (ts.isCallExpression(node) && (node.expression.kind === ts.SyntaxKind.ImportKeyword
          || (ts.isIdentifier(node.expression) && node.expression.text === 'require'))) {
          const target = node.arguments[0];
          if (!target || !ts.isStringLiteralLike(target) || relative(target.text)) dynamic = true;
        }
        if (ts.isImportEqualsDeclaration(node)) dynamic = true;
        ts.forEachChild(node, visit);
      })(file);
      return !dynamic;
    })();
    for (const statement of file.statements) {
      if (!ts.isImportDeclaration(statement)) continue;
      const bindings = statement.importClause?.namedBindings;
      if (!bindings || !ts.isNamedImports(bindings)) continue;
      const targetModule = targetModules && Object.prototype.hasOwnProperty.call(targetModules, statement.moduleSpecifier.text)
        ? targetModules[statement.moduleSpecifier.text] : undefined;
      if (targetModule) {
        // A local fixture module whose exported `test` the caller found to be
        // a createTargetTest fixture: its `test` declares target tests here too.
        for (const binding of bindings.elements) {
          if ((binding.propertyName || binding.name).text !== 'test') continue;
          tests.add(binding.name.text);
          if (targetModule.app === true && loadsOnlyKnownModules) targetTests.add(binding.name.text);
        }
        continue;
      }
      if (!['@playwright/test', '@9l/playwright'].includes(statement.moduleSpecifier.text)) {
        // A `test` from another module (a fixture package, another test runner) is
        // not assessed; only its module name, if package-like, is reported.
        if (bindings.elements.some(binding => (binding.propertyName || binding.name).text === 'test')) {
          const name = statement.moduleSpecifier.text;
          foreignTests.add(/^[@A-Za-z0-9._/-]{1,214}$/.test(name) ? name : '(unnamed module)');
        }
        continue;
      }
      for (const binding of bindings.elements) {
        const imported = (binding.propertyName || binding.name).text;
        if (imported === 'test') tests.add(binding.name.text);
        if (imported === 'expect') expects.add(binding.name.text);
        if (imported === 'createTargetTest' && statement.moduleSpecifier.text === '@9l/playwright') factories.add(binding.name.text);
      }
    }
    // Whether fixtures passed to .extend() may define `app`: only object
    // literals, and spreads of literals or of a conditional between them, are
    // read; anything else may.
    const mayDefineApp = node => {
      while (ts.isParenthesizedExpression(node)) node = node.expression;
      if (ts.isConditionalExpression(node)) return mayDefineApp(node.whenTrue) || mayDefineApp(node.whenFalse);
      if (!ts.isObjectLiteralExpression(node)) return true;
      return node.properties.some(property => ts.isSpreadAssignment(property) ? mayDefineApp(property.expression)
        : !property.name || ts.isComputedPropertyName(property.name) || ((ts.isIdentifier(property.name) || ts.isStringLiteralLike(property.name)) && property.name.text === 'app'));
    };
    // createTargetTest(...), optionally followed by .extend(...) calls. The
    // result declares tests; its `app` is the target app unless an extension
    // may redefine it.
    const targetFactory = node => {
      let extendsApp = false;
      while (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression) && node.expression.name.text === 'extend') {
        if (node.arguments.length !== 1 || mayDefineApp(node.arguments[0])) extendsApp = true;
        node = node.expression.expression;
      }
      if (!ts.isCallExpression(node) || !ts.isIdentifier(node.expression) || !factories.has(node.expression.text)) return null;
      return { app: !extendsApp };
    };
    for (const statement of file.statements) {
      if (!ts.isVariableStatement(statement) || !(statement.declarationList.flags & ts.NodeFlags.Const)) continue;
      for (const declaration of statement.declarationList.declarations) {
        const factory = declaration.initializer && targetFactory(declaration.initializer);
        if (!ts.isIdentifier(declaration.name) || !factory) continue;
        tests.add(declaration.name.text);
        declaredTargets.add(declaration.name.text);
        if (factory.app) targetTests.add(declaration.name.text);
      }
    }
    // A target test binding may only be called or have a property read from
    // it. test.use(...) that may set `app` replaces the fixture for some of its
    // tests, and any other use (an alias, an element access such as
    // test['use'], an argument) lets it be overridden out of sight: in either
    // case none of its tests is trusted. Naming it in an export list cannot
    // change it.
    (function references(node) {
      if (ts.isIdentifier(node) && targetTests.has(node.text) && !(ts.isVariableDeclaration(node.parent) && node.parent.name === node)
        && !((ts.isPropertyAccessExpression(node.parent) || ts.isPropertyAssignment(node.parent)) && node.parent.name === node)
        && !ts.isImportSpecifier(node.parent) && !ts.isExportSpecifier(node.parent)) {
        const parent = node.parent;
        const called = ts.isCallExpression(parent) && parent.expression === node;
        const read = ts.isPropertyAccessExpression(parent) && parent.expression === node;
        const use = read && parent.name.text === 'use';
        if ((!called && !read) || (use && !(ts.isCallExpression(parent.parent) && parent.parent.expression === parent
          && parent.parent.arguments.length === 1 && !mayDefineApp(parent.parent.arguments[0])))) targetTests.delete(node.text);
      }
      ts.forEachChild(node, references);
    })(file);
    // Android `controls` aliases declared in this file: an alias name that
    // app.getByTestId(...) resolves through on-screen copy instead of a
    // resource ID. Read from object literals under a call to androidTargetDriver
    // imported from @9l/playwright/android, directly or through a top-level
    // const; spreads and computed names are not read. The code is the most
    // fragile matcher an alias is declared with.
    const aliasRank = { 'copy-alias': 1, 'partial-copy-alias': 2, 'data-alias': 3 };
    const aliases = new Map();
    const declareAlias = (name, code) => {
      if (!/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/.test(name)) return;
      if ((aliasRank[code] || 0) <= (aliasRank[aliases.get(name)] || 0)) return;
      if (!aliases.has(name) && aliases.size >= 256) return;
      aliases.set(name, code);
    };
    const drivers = new Set();
    for (const statement of file.statements) {
      if (!ts.isImportDeclaration(statement) || statement.moduleSpecifier.text !== '@9l/playwright/android') continue;
      const bindings = statement.importClause?.namedBindings;
      if (bindings && ts.isNamedImports(bindings)) {
        for (const binding of bindings.elements) if ((binding.propertyName || binding.name).text === 'androidTargetDriver') drivers.add(binding.name.text);
      }
    }
    if (drivers.size) {
      const constants = new Map();
      for (const statement of file.statements) {
        if (!ts.isVariableStatement(statement) || !(statement.declarationList.flags & ts.NodeFlags.Const)) continue;
        for (const declaration of statement.declarationList.declarations) {
          if (ts.isIdentifier(declaration.name) && declaration.initializer) constants.set(declaration.name.text, declaration.initializer);
        }
      }
      const literal = node => {
        while (node && (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isSatisfiesExpression?.(node))) node = node.expression;
        if (node && ts.isIdentifier(node) && constants.has(node.text)) node = constants.get(node.text);
        while (node && (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isSatisfiesExpression?.(node))) node = node.expression;
        return node && ts.isObjectLiteralExpression(node) ? node : null;
      };
      const propertyName = property => property.name && (ts.isIdentifier(property.name) || ts.isStringLiteralLike(property.name)) ? property.name.text : null;
      const readControls = object => {
        for (const property of object.properties) {
          const name = propertyName(property);
          const matchers = ts.isPropertyAssignment(property) ? literal(property.initializer) : null;
          if (!name || !matchers) continue;
          for (const entry of matchers.properties) {
            const matcher = propertyName(entry);
            if (!ts.isPropertyAssignment(entry) || !['text', 'accessibilityId', 'accessibilityIdSuffix', 'accessibilityIdContains', 'hint'].includes(matcher)) continue;
            const value = ts.isStringLiteralLike(entry.initializer) ? entry.initializer.text : null;
            declareAlias(name, value !== null && /[0-9]/.test(value) ? 'data-alias'
              : ['accessibilityIdSuffix', 'accessibilityIdContains'].includes(matcher) ? 'partial-copy-alias' : 'copy-alias');
          }
        }
      };
      (function findDrivers(node) {
        if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && drivers.has(node.expression.text)) {
          for (const argument of node.arguments) {
            (function findControls(child) {
              if ((ts.isPropertyAssignment(child) || ts.isShorthandPropertyAssignment(child)) && propertyName(child) === 'controls') {
                const object = literal(ts.isPropertyAssignment(child) ? child.initializer : child.name);
                if (object) readControls(object);
              }
              ts.forEachChild(child, findControls);
            })(literal(argument) || argument);
          }
        }
        ts.forEachChild(node, findDrivers);
      })(file);
    }
    // Aliases a fixture module this spec imports its target test from declares.
    for (const statement of file.statements) {
      if (!ts.isImportDeclaration(statement) || !targetModules || !Object.prototype.hasOwnProperty.call(targetModules, statement.moduleSpecifier.text)) continue;
      const declared = targetModules[statement.moduleSpecifier.text].aliases;
      if (declared && typeof declared === 'object') for (const [name, code] of Object.entries(declared)) if (aliasRank[code]) declareAlias(name, code);
    }
    // Exports mode: whether this module exports a `test` declared here with
    // createTargetTest, so a spec importing it can be assessed as a target
    // test. Only `export const test = ...` and `export {name as test}` of a
    // const declared in this file are read; a re-export from elsewhere is not.
    if (options.exports === true) {
      // Every name each local binding is exported under, so a fixture exported
      // as `test` and also under another name (or as default) is not trusted:
      // a spec could reach it through the other name and override it.
      const exportNames = new Map();
      const exportAs = (local, name) => exportNames.set(local, [...(exportNames.get(local) || []), name]);
      let wholesale = false;
      for (const statement of file.statements) {
        const exportedStatement = statement.modifiers?.some(m => m.kind === ts.SyntaxKind.ExportKeyword);
        if (ts.isVariableStatement(statement) && exportedStatement) {
          for (const declaration of statement.declarationList.declarations) {
            if (ts.isIdentifier(declaration.name)) exportAs(declaration.name.text, declaration.name.text);
          }
        }
        if (ts.isExportDeclaration(statement)) {
          if (statement.moduleSpecifier || !statement.exportClause || !ts.isNamedExports(statement.exportClause)) wholesale = true;
          else for (const element of statement.exportClause.elements) exportAs((element.propertyName || element.name).text, element.name.text);
        }
        if (ts.isExportAssignment(statement)) {
          if (ts.isIdentifier(statement.expression)) exportAs(statement.expression.text, 'default');
          else wholesale = true;
        }
      }
      let exported = null;
      for (const [local, names] of exportNames) {
        if (!names.includes('test') || !declaredTargets.has(local)) continue;
        // The module itself must load no local code, and its fixture must be
        // reachable only as `test`; otherwise it declares tests without credit.
        exported = { app: targetTests.has(local) && names.length === 1 && !wholesale && loadsOnlyKnownModules,
          ...(aliases.size ? { aliases: Object.fromEntries([...aliases].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) } : {}) };
      }
      // Strict JSON on the Go side has no null: a module without one omits it.
      return { version: 16, compiler: ts.version, ...(exported ? { targetTest: exported } : {}) };
    }
    const location = node => {
      const pos = file.getLineAndCharacterOfPosition(node.getStart(file));
      return { line: pos.line + 1, column: pos.character + 1 };
    };
    const annotations = (node, kind) => {
      const values = [];
      for (const range of ts.getLeadingCommentRanges(source, node.getFullStart()) || []) {
        const comment = source.slice(range.pos, range.end);
        for (const match of comment.matchAll(new RegExp('@9l-' + kind + '\\s+([^\\s*]+)', 'g'))) {
          if (!idPattern.test(match[1])) throw new AnalysisError('annotation');
          values.push(match[1]);
        }
      }
      return [...new Set(values)];
    };
    const isSuite = expression => {
      while (ts.isPropertyAccessExpression(expression)) {
        if (expression.name.text === 'describe' && ts.isIdentifier(expression.expression) && tests.has(expression.expression.text)) return true;
        expression = expression.expression;
      }
      return false;
    };
    const results = [];
    // Suite scopes enclosing each recognized test, and skip/fixme modifiers
    // attributed to a suite scope. Playwright applies a suite-level modifier to
    // every test in that suite regardless of declaration order.
    const factScopes = new Map(), scopeModifiers = new Map();
    const isTestCall = (node, names) => ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression)
      && ts.isIdentifier(node.expression.expression) && tests.has(node.expression.expression.text) && names.includes(node.expression.name.text);
    const isHookCallback = node => ts.isFunctionLike(node) && isTestCall(node.parent, ['beforeEach', 'beforeAll', 'afterEach', 'afterAll']);
    const isFunction = node => !!node && (ts.isArrowFunction(node) || ts.isFunctionExpression(node));
    const isTitle = node => !!node && (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node) || ts.isTemplateExpression(node));
    const isBoolean = node => [ts.SyntaxKind.TrueKeyword, ts.SyntaxKind.FalseKeyword].includes(node.kind)
      || (ts.isPrefixUnaryExpression(node) && node.operator === ts.SyntaxKind.ExclamationToken)
      || (ts.isBinaryExpression(node) && [ts.SyntaxKind.EqualsEqualsToken, ts.SyntaxKind.EqualsEqualsEqualsToken, ts.SyntaxKind.ExclamationEqualsToken,
        ts.SyntaxKind.ExclamationEqualsEqualsToken, ts.SyntaxKind.LessThanToken, ts.SyntaxKind.GreaterThanToken, ts.SyntaxKind.LessThanEqualsToken,
        ts.SyntaxKind.GreaterThanEqualsToken, ts.SyntaxKind.InstanceOfKeyword, ts.SyntaxKind.InKeyword].includes(node.operatorToken.kind));
    // test.skip()/test.skip(condition, reason) rather than test.skip(title, body).
    // Playwright reads a string followed by a function as a declaration at
    // runtime, so only calls that cannot be one are modifiers. Ambiguous calls
    // such as test.skip(name, run) stay declarations.
    const modifierShape = node => {
      const [first, second] = node.arguments;
      if (!first) return true;
      if (isTitle(first)) return false;
      if (isFunction(first) || isBoolean(first)) return true;
      return node.arguments.length === 1 || (node.arguments.length === 2 && isTitle(second));
    };
    const isModifier = node => isTestCall(node, ['skip', 'fixme']) && modifierShape(node);
    // test.fail()/test.fail(condition, reason) with the same shapes. Only one in
    // an after hook is reported: Playwright 1.61.1 through 1.65.1 apply it to
    // the test that has just run, so a failed body becomes an expected failure
    // and the run can exit 0 (microsoft/playwright#43738). A declaration or a
    // body-level call is the documented expected-failure form.
    const isFailModifier = node => isTestCall(node, ['fail']) && modifierShape(node);
    // An assertion that something is absent or did not happen, which a slow
    // application also satisfies. A negated absence matcher is a presence check.
    const absence = (matcher, modifiers, args) => {
      const [first] = args;
      const is = (node, kind) => !!node && (kind === 0 ? ts.isNumericLiteral(node) && Number(node.text) === 0 : node.kind === kind);
      const disabledOption = name => !!first && ts.isObjectLiteralExpression(first) && first.properties.some(property =>
        ts.isPropertyAssignment(property) && ts.isIdentifier(property.name) && property.name.text === name && property.initializer.kind === ts.SyntaxKind.FalseKeyword);
      const emptyArray = !!first && ts.isArrayLiteralExpression(first) && first.elements.length === 0;
      const negative = ['toBeHidden', 'toBeFalsy', 'toBeNull', 'toBeUndefined'].includes(matcher)
        || (['toHaveCount', 'toHaveLength', 'toBe', 'toEqual', 'toStrictEqual'].includes(matcher) && is(first, 0))
        || (['toBe', 'toEqual', 'toStrictEqual'].includes(matcher) && is(first, ts.SyntaxKind.FalseKeyword))
        || (['toEqual', 'toStrictEqual'].includes(matcher) && emptyArray)
        || (matcher === 'toBeVisible' && disabledOption('visible')) || (matcher === 'toBeAttached' && disabledOption('attached'));
      return negative !== modifiers.includes('not');
    };
    const readsEnvironment = node => {
      if ((ts.isPropertyAccessExpression(node) && node.name.text === 'env')
        || (ts.isElementAccessExpression(node) && ts.isStringLiteralLike(node.argumentExpression) && node.argumentExpression.text === 'env')) {
        if (ts.isIdentifier(node.expression) && node.expression.text === 'process') return true;
      }
      return !!ts.forEachChild(node, child => readsEnvironment(child) || undefined);
    };
    // The condition an enclosing statement or expression applies to a modifier.
    const condition = node => ts.isIfStatement(node) || ts.isSwitchStatement(node) ? node.expression
      : ts.isConditionalExpression(node) ? node.condition : ts.isBinaryExpression(node) ? node.left : undefined;
    // The suite scope a modifier applies to, through hooks only. A modifier
    // inside any other function cannot be attributed from source and is ignored.
    // One in an after hook runs once test bodies have run, so it is reported as
    // conditional rather than disabling the suite.
    // Conditions that read process.env are reported separately: such a test
    // may never run in an environment like CI.
    // Guarded marks a modifier under a branch, apart from the after-hook case.
    // afterAll marks a modifier in an afterAll hook: it follows the group's
    // last test, so which tests it can affect is not known from source.
    const modifierScope = (node, scope) => {
      let conditional = false, afterExecution = false, guarded = false, afterAll = false, environment = !!node.arguments[0] && readsEnvironment(node.arguments[0]);
      for (let ancestor = node.parent; ancestor; ancestor = ancestor.parent) {
        if (ancestor === scope) return { conditional, environment, afterExecution, guarded, afterAll };
        if (ts.isFunctionLike(ancestor)) {
          if (!isHookCallback(ancestor)) return null;
          if (isTestCall(ancestor.parent, ['afterEach', 'afterAll'])) {
            afterAll = isTestCall(ancestor.parent, ['afterAll']);
            conditional = true;
            afterExecution = true;
          }
          continue;
        }
        if (ts.isExpressionStatement(ancestor) || ts.isBlock(ancestor) || ts.isAwaitExpression(ancestor) || ts.isParenthesizedExpression(ancestor)
          || (ts.isCallExpression(ancestor) && isTestCall(ancestor, ['beforeEach', 'beforeAll', 'afterEach', 'afterAll']))) continue;
        conditional = true;
        guarded = true;
        const guard = condition(ancestor);
        if (guard && readsEnvironment(guard)) environment = true;
      }
      return null;
    };
    const bindsAlias = name => ts.isIdentifier(name) ? expects.has(name.text) || tests.has(name.text)
      : ts.isBindingPattern(name) && name.elements.some(element => ts.isBindingElement(element) && bindsAlias(element.name));
    const boundNames = name => ts.isIdentifier(name) ? [name.text]
      : ts.isBindingPattern(name) ? name.elements.flatMap(element => ts.isBindingElement(element) ? boundNames(element.name) : []) : [];
    const isDeclaration = child => (ts.isVariableDeclaration(child) || ts.isParameter(child) || ts.isFunctionDeclaration(child) || ts.isClassDeclaration(child)) && !!child.name;
    // Declarations whose names are lexically in scope at `node`, excluding file level.
    const enclosingDeclarations = node => {
      const declarations = [];
      for (let ancestor = node.parent; ancestor && ancestor !== file; ancestor = ancestor.parent) {
        if (ts.isFunctionLike(ancestor)) declarations.push(...ancestor.parameters);
        if (ts.isCatchClause(ancestor) && ancestor.variableDeclaration) declarations.push(ancestor.variableDeclaration);
        if ((ts.isForStatement(ancestor) || ts.isForOfStatement(ancestor) || ts.isForInStatement(ancestor))
          && ancestor.initializer && ts.isVariableDeclarationList(ancestor.initializer)) declarations.push(...ancestor.initializer.declarations);
        if (ts.isBlock(ancestor)) {
          for (const stmt of ancestor.statements) {
            if (ts.isVariableStatement(stmt)) declarations.push(...stmt.declarationList.declarations);
            if (ts.isFunctionDeclaration(stmt) || ts.isClassDeclaration(stmt)) declarations.push(stmt);
          }
        }
      }
      return declarations.filter(isDeclaration);
    };
    const isAsync = fn => !!fn.modifiers?.some(modifier => modifier.kind === ts.SyntaxKind.AsyncKeyword);
    // The marker must be the whole comment, or a whole JSDoc line, directly
    // before the declaration; a mention in prose does not mark anything.
    const marked = node => {
      const ranges = ts.getLeadingCommentRanges(source, node.getFullStart()) || [];
      if (!ranges.length) return false;
      const text = source.slice(ranges[ranges.length - 1].pos, ranges[ranges.length - 1].end);
      const lines = text.startsWith('//') ? [text.slice(2)] : text.replace(/^\/\*\*?|\*\/$/g, '').split('\n').map(line => line.replace(/^\s*\*?/, ''));
      return lines.some(line => line.trim() === '@9l-assertion-helper');
    };
    // A non-generator const function or function declaration with a body;
    // anything else, such as a parameter, let binding or fixture, is not
    // resolvable.
    const functionOf = declaration => {
      if (ts.isFunctionDeclaration(declaration)) return declaration.body && !declaration.asteriskToken ? declaration : null;
      if (ts.isVariableDeclaration(declaration) && ts.isIdentifier(declaration.name) && ts.isVariableDeclarationList(declaration.parent)
        && ts.isVariableStatement(declaration.parent.parent) && (declaration.parent.flags & ts.NodeFlags.Const) && declaration.initializer
        && (ts.isArrowFunction(declaration.initializer) || (ts.isFunctionExpression(declaration.initializer) && !declaration.initializer.asteriskToken))) return declaration.initializer;
      return null;
    };
    const statementOf = declaration => ts.isVariableDeclaration(declaration) ? declaration.parent.parent : declaration;
    const contains = (ancestor, node) => {
      for (let current = node; current; current = current.parent) if (current === ancestor) return true;
      return false;
    };
    // Every value binding in the file by name. A helper resolves only when its
    // name is bound exactly once, so shadowing, hoisting and block scoping
    // cannot pick the wrong declaration.
    const bindingsByName = new Map();
    (function collect(node) {
      const names = ts.isVariableDeclaration(node) || ts.isParameter(node) ? boundNames(node.name)
        : (ts.isFunctionDeclaration(node) || ts.isFunctionExpression(node) || ts.isClassDeclaration(node) || ts.isClassExpression(node)
          || ts.isEnumDeclaration(node) || ts.isModuleDeclaration(node) || ts.isImportClause(node) || ts.isImportSpecifier(node)
          || ts.isNamespaceImport(node) || ts.isImportEqualsDeclaration(node)) && node.name && ts.isIdentifier(node.name) ? [node.name.text] : [];
      for (const name of names) bindingsByName.set(name, [...(bindingsByName.get(name) || []), node]);
      ts.forEachChild(node, collect);
    })(file);
    // Imported bindings marked as assertion helpers on their import declaration.
    const importedHelpers = new Set();
    for (const statement of file.statements) {
      if (!ts.isImportDeclaration(statement) || !marked(statement) || ['@playwright/test', '@9l/playwright'].includes(statement.moduleSpecifier.text)) continue;
      const clause = statement.importClause;
      if (clause?.name) importedHelpers.add(clause.name.text);
      if (clause?.namedBindings && ts.isNamedImports(clause.namedBindings)) clause.namedBindings.elements.forEach(binding => importedHelpers.add(binding.name.text));
    }
    // A called name resolves to a marked import, or to a function declared in a
    // scope enclosing the call but outside the function being scanned (so it
    // is neither scanned twice nor called before initialization).
    const resolveHelper = (name, call, scanned) => {
      const declarations = bindingsByName.get(name) || [];
      if (declarations.length !== 1) return null;
      const [declaration] = declarations;
      if (ts.isImportClause(declaration) || ts.isImportSpecifier(declaration)) return importedHelpers.has(name) ? { marked: true, fn: null } : null;
      const fn = functionOf(declaration);
      if (!fn || !contains(statementOf(declaration).parent, call) || contains(scanned, declaration)) return null;
      return { marked: marked(statementOf(declaration)), fn };
    };
    // Inlining stops before it could exhaust the file's fact limit or its work
    // budget; the abandoned call is then an unresolved helper.
    // Inlined facts may only use what the file's own matcher and wait calls,
    // counted syntactically as an upper bound, leave of the fact limit.
    class Exhausted {}
    const budget = { facts: 0, visits: 0 };
    let direct = 0;
    (function count(node) {
      if (ts.isCallExpression(node) && ((ts.isPropertyAccessExpression(node.expression) && ['waitForTimeout', ...targetControlMatchers, ...targetAppMatchers].includes(node.expression.name.text))
        || expects.has(root(node.expression)))) direct++;
      ts.forEachChild(node, count);
    })(file);
    const inlineFacts = 1984 - direct, inlineVisits = 200000;
    // Hazards have their own file budget, so they never cut assertion analysis
    // short; once it is spent, further hazards are dropped and reported as
    // truncated.
    const hazardBudget = { left: 512, truncated: false };
    function visit(node, inheritedDisabled = false, scopes = [file]) {
      if (ts.isFunctionLike(node) && ts.isCallExpression(node.parent) && isSuite(node.parent.expression)) scopes = [...scopes, node];
      // A call through a test binding redeclared in an enclosing scope is not a
      // Playwright declaration; it must not add to the test inventory.
      const alias = ts.isCallExpression(node) ? root(node.expression) : '';
      if (tests.has(alias) && !enclosingDeclarations(node).some(declaration => boundNames(declaration.name).includes(alias))) {
        const expr = node.expression;
        if (isFailModifier(node)) {
          const scope = scopes[scopes.length - 1];
          const attributed = modifierScope(node, scope);
          const first = node.arguments[0];
          if (attributed?.afterExecution && first?.kind !== ts.SyntaxKind.FalseKeyword) {
            const entry = scopeModifiers.get(scope) || { disabled: false, conditional: [], afterHookFails: [] };
            entry.afterHookFails.push({ ...location(node), conditional: attributed.guarded || attributed.afterAll || (!!first && first.kind !== ts.SyntaxKind.TrueKeyword) });
            scopeModifiers.set(scope, entry);
          }
          return;
        }
        if (isModifier(node)) {
          const scope = scopes[scopes.length - 1];
          const attributed = modifierScope(node, scope);
          const first = node.arguments[0];
          if (attributed && first?.kind !== ts.SyntaxKind.FalseKeyword) {
            const entry = scopeModifiers.get(scope) || { disabled: false, conditional: [], afterHookFails: [] };
            if (!attributed.conditional && (!first || first.kind === ts.SyntaxKind.TrueKeyword)) entry.disabled = true;
            else entry.conditional.push({ ...location(node), environment: attributed.environment, afterExecution: attributed.afterExecution });
            scopeModifiers.set(scope, entry);
          }
          return;
        }
        const direct = ts.isIdentifier(expr) || (ts.isPropertyAccessExpression(expr) && ts.isIdentifier(expr.expression) && ['skip', 'only', 'fixme'].includes(expr.name.text));
        if (direct) {
          const callback = node.arguments[node.arguments.length - 1];
          const statement = ts.isExpressionStatement(node.parent) ? node.parent : node;
          const disabled = inheritedDisabled || (ts.isPropertyAccessExpression(expr) && ['skip', 'fixme'].includes(expr.name.text));
          const fact = { ...location(node), requirements: annotations(statement, 'requirement'), assertions: [], sleeps: [], hazards: [], testIds: [], conditionalSkips: [], afterHookFails: [], disabled, exclusive: ts.isPropertyAccessExpression(expr) && expr.name.text === 'only', unsupported: false, limits: [] };
          // Titles are source text; include literal ones only when requested.
          if (options.titles && node.arguments[0] && (ts.isStringLiteral(node.arguments[0]) || ts.isNoSubstitutionTemplateLiteral(node.arguments[0]))) fact.title = [...node.arguments[0].text].slice(0, 200).join('');
          factScopes.set(fact, scopes);
          // A limit inside an inlined helper also carries the test's call site,
          // as its assertions and waits do.
          const limited = (code, at, site = null) => {
            fact.unsupported = true;
            // One location per reason keeps diagnostics deterministic and bounded.
            if (!fact.limits.some(limit => limit.code === code)) fact.limits.push({ code, ...location(at), ...(site ? { site } : {}) });
          };
          for (let ancestor = node.parent; ancestor && ancestor !== file; ancestor = ancestor.parent) {
            const suiteCallback = ts.isFunctionLike(ancestor) && ts.isCallExpression(ancestor.parent)
              && isSuite(ancestor.parent.expression);
            if (ts.isIterationStatement(ancestor, false) || ts.isIfStatement(ancestor) || ts.isConditionalExpression(ancestor)
              || (ts.isFunctionLike(ancestor) && !suiteCallback)) limited('declaration-generation', ancestor);
          }
          if (!callback || !(ts.isArrowFunction(callback) || ts.isFunctionExpression(callback)) || !ts.isBlock(callback.body)) {
            limited('dynamic-callback', node);
          } else {
            const fixtureRoots = new Set(), targetApps = new Set();
            const target = targetTests.has(root(expr));
            for (const parameter of callback.parameters) {
              if (!ts.isObjectBindingPattern(parameter.name)) continue;
              for (const binding of parameter.name.elements) {
                if (!ts.isIdentifier(binding.name)) continue;
                const fixture = (binding.propertyName || binding.name).text;
                if (['page', 'request', 'context', 'browser'].includes(fixture)) fixtureRoots.add(binding.name.text);
                if (target && fixture === 'app') targetApps.add(binding.name.text);
              }
            }
            // Whether the last recognized fact was a fixed wait, in execution order
            // through resolved helpers.
            const order = { waited: false, expansions: 0 };
            // Scan one function body: the test callback, or a resolved helper whose
            // facts are attributed to the test's call site. `floating` means a
            // promise on the path from the test is neither awaited nor returned;
            // `returned` means the function's return value is consumed.
            // `targets` holds the names bound to the app fixture ('app') and to a
            // control a const took from app.getByTestId(...) ('control').
            function scanFunction(fn, roots, declarationsAt, ctx, targets = new Map()) {
              const limit = (code, at) => limited(code, at, ctx.site);
              const spend = () => { if (ctx.depth > 0 && ++budget.visits > inlineVisits) throw new Exhausted(); };
              // Conservatively exclude matcher facts if an imported binding is
              // redeclared in this function or an enclosing scope.
              const shadowed = new Set();
              const declare = child => {
                if (isDeclaration(child) && bindsAlias(child.name)) {
                  limit('shadowed-binding', child);
                  boundNames(child.name).forEach(name => shadowed.add(name));
                }
              };
              function bindings(child) { spend(); declare(child); ts.forEachChild(child, bindings); }
              bindings(fn);
              enclosingDeclarations(declarationsAt).forEach(declare);
              // A fact keeps its own location. One inside an inlined helper also
              // carries the test's call site, so it is reported once per
              // location however many tests call the helper.
              const at = child => ctx.site ? { ...location(child), site: ctx.site } : location(child);
              // The outermost node of a parenthesized expression.
              const unparen = node => { while (ts.isParenthesizedExpression(node.parent)) node = node.parent; return node; };
              // A callback's promises are discarded by forEach, and by map or
              // flatMap when the array of promises they return is itself dropped
              // as an expression statement. Parentheses do not change that.
              const discards = callback => {
                const argument = unparen(callback);
                const call = argument.parent;
                if (!ts.isCallExpression(call) || !call.arguments.includes(argument) || !ts.isPropertyAccessExpression(call.expression)) return false;
                const method = call.expression.name.text;
                return method === 'forEach' || (['map', 'flatMap'].includes(method) && ts.isExpressionStatement(unparen(chained(call)).parent));
              };
              // This function's own concise body or return statement passes its
              // promise to the caller, which consumes it only when `returned`.
              // A nested function returns its promise to an unknown caller: not
              // unawaited, and that function is already a limit, unless the
              // caller is known to discard it.
              const returnedHere = child => {
                while (ts.isParenthesizedExpression(child.parent)) child = child.parent;
                let owner = null;
                if (ts.isArrowFunction(child.parent) && child.parent.body === child) owner = child.parent;
                else if (ts.isReturnStatement(child.parent)) {
                  owner = child.parent;
                  while (owner && !ts.isFunctionLike(owner)) owner = owner.parent;
                }
                if (!owner) return false;
                return owner === fn ? ctx.returned : !discards(owner);
              };
              // The outermost call of a then/catch/finally chain carries the
              // promise, so awaiting or returning the chain consumes the matcher.
              const chained = child => {
                while (true) {
                  while (ts.isParenthesizedExpression(child.parent)) child = child.parent;
                  if (ts.isPropertyAccessExpression(child.parent) && ['then', 'catch', 'finally'].includes(child.parent.name.text)
                    && ts.isCallExpression(child.parent.parent) && child.parent.parent.expression === child.parent) {
                    child = child.parent.parent;
                  } else return child;
                }
              };
              // A promise placed in an array literal passed to Promise.all,
              // allSettled, race or any is carried by that call.
              const carrier = child => {
                const outer = unparen(chained(child));
                if (!ts.isArrayLiteralExpression(outer.parent)) return chained(child);
                const array = unparen(outer.parent);
                const call = array.parent;
                if (ts.isCallExpression(call) && call.arguments[0] === array && ts.isPropertyAccessExpression(call.expression)
                  && ts.isIdentifier(call.expression.expression) && call.expression.expression.text === 'Promise'
                  && ['all', 'allSettled', 'race', 'any'].includes(call.expression.name.text)) return chained(call);
                return chained(child);
              };
              const consumed = child => {
                const outer = carrier(child);
                return !ctx.floating && (ts.isAwaitExpression(unparen(outer).parent) || returnedHere(outer));
              };
              // A handler rethrows when its own body, outside nested functions,
              // has a throw statement or a Promise.reject call. Any other handler,
              // including a named function whose body is not visible, is taken
              // to swallow the rejection.
              const rethrows = body => {
                let found = false;
                (function walk(node) {
                  if (found || (ts.isFunctionLike(node) && node !== body)) return;
                  if (ts.isThrowStatement(node) || (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression)
                    && ts.isIdentifier(node.expression.expression) && node.expression.expression.text === 'Promise' && node.expression.name.text === 'reject')) found = true;
                  else ts.forEachChild(node, walk);
                })(body);
                return found;
              };
              // Parentheses and type-only wrappers do not change a handler.
              const bare = node => {
                while (node && (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isSatisfiesExpression(node)
                  || ts.isNonNullExpression(node) || ts.isTypeAssertionExpression(node))) node = node.expression;
                return node;
              };
              // A promise ignores a handler that is not a function, so the
              // rejection passes on. Literals of any kind, array and object
              // literals, templates, `undefined`, `void`, `typeof` and prefix
              // operators never yield one; an identifier or call result may.
              const callable = handler => !(ts.isLiteralExpression(handler) || ts.isTemplateExpression(handler)
                || [ts.SyntaxKind.NullKeyword, ts.SyntaxKind.TrueKeyword, ts.SyntaxKind.FalseKeyword].includes(handler.kind)
                || ts.isArrayLiteralExpression(handler) || ts.isObjectLiteralExpression(handler)
                || ts.isVoidExpression(handler) || ts.isTypeOfExpression(handler) || ts.isPrefixUnaryExpression(handler)
                || (ts.isIdentifier(handler) && handler.text === 'undefined'));
              const swallows = argument => {
                const handler = bare(argument);
                return !!handler && callable(handler) && !(isFunction(handler) && rethrows(handler));
              };
              // Whether a then/catch/finally chain on the promise handles its
              // rejection: .catch(handler), or .then(onFulfilled, onRejected).
              const handledChain = child => {
                while (true) {
                  while (ts.isParenthesizedExpression(child.parent)) child = child.parent;
                  const access = child.parent;
                  if (!ts.isPropertyAccessExpression(access) || !['then', 'catch', 'finally'].includes(access.name.text)
                    || !ts.isCallExpression(access.parent) || access.parent.expression !== access) return false;
                  const call = access.parent;
                  if ((access.name.text === 'catch' && swallows(call.arguments[0])) || (access.name.text === 'then' && swallows(call.arguments[1]))) return true;
                  child = call;
                }
              };
              // Whether a failure of `child` cannot fail the test. A synchronous
              // failure is thrown ('throw') while the expression is evaluated; an
              // asynchronous one rejects its promise ('reject'). Only a rejection
              // is handled by the promise's chain, by the chain of the Promise
              // combinator carrying it, or by Promise.allSettled. A try block of
              // this function whose catch does not rethrow catches a throw, and a
              // rejection only when it is awaited inside the block. A failure
              // that leaves this function, a throw from its own body or a
              // rejection it awaits or returns, reaches its caller: as a
              // rejection from an async function, otherwise unchanged, and is
              // caught there as `ctx.caught` records.
              const handled = (child, mode) => {
                if (mode === 'reject') {
                  if (handledChain(child)) return true;
                  const outer = unparen(chained(child));
                  if (ts.isArrayLiteralExpression(outer.parent)) {
                    const array = unparen(outer.parent);
                    const call = array.parent;
                    if (ts.isCallExpression(call) && call.arguments[0] === array && ts.isPropertyAccessExpression(call.expression)
                      && ts.isIdentifier(call.expression.expression) && call.expression.expression.text === 'Promise'
                      && (call.expression.name.text === 'allSettled' || (['all', 'race', 'any'].includes(call.expression.name.text) && handledChain(call)))) return true;
                  }
                }
                let awaited = false, node = child;
                for (; node.parent && !ts.isFunctionLike(node.parent); node = node.parent) {
                  if (ts.isAwaitExpression(node.parent)) awaited = true;
                  const parent = node.parent;
                  if (ts.isTryStatement(parent) && parent.tryBlock === node && parent.catchClause && !rethrows(parent.catchClause.block)
                    && (mode === 'throw' || awaited)) return true;
                }
                // A failure inside a nested function goes to its unknown caller.
                if (node.parent !== fn) return false;
                if (mode === 'reject') {
                  const outer = unparen(carrier(child));
                  if (!ts.isAwaitExpression(outer.parent) && !ts.isReturnStatement(outer.parent) && outer.parent !== fn) return false;
                }
                return ctx.caught[mode === 'reject' || isAsync(fn) ? 'reject' : 'throw'];
              };
              // A matcher or helper that may either throw or reject (mode null)
              // is caught only when both are. When just one is, the answer
              // depends on whether it returns a promise, which is unknown.
              const caught = (child, mode) => {
                if (mode) return handled(child, mode);
                const thrown = handled(child, 'throw'), rejected = handled(child, 'reject');
                if (thrown !== rejected) limit('unknown-matcher', child);
                return thrown && rejected;
              };
              // expect.soft, or an expect configured as soft, records its failure
              // on the test whether or not anything catches it. Each
              // expect.configure call merges its options over the ones it was
              // called on, so the outermost call setting `soft` decides. Options
              // the analyzer cannot read (a variable, a spread, a computed key or
              // a `soft` value other than true or false) make it 'unknown'.
              const softness = call => {
                const configured = options => {
                  if (!options) return null;
                  if (!ts.isObjectLiteralExpression(options)) return 'unknown';
                  let value = null;
                  for (const property of options.properties) {
                    const name = property.name && (ts.isIdentifier(property.name) || ts.isStringLiteralLike(property.name)) ? property.name.text : null;
                    if (ts.isSpreadAssignment(property) || (property.name && ts.isComputedPropertyName(property.name))) value = 'unknown';
                    else if (name !== 'soft') continue;
                    else if (ts.isPropertyAssignment(property) && property.initializer.kind === ts.SyntaxKind.TrueKeyword) value = 'soft';
                    else if (ts.isPropertyAssignment(property) && property.initializer.kind === ts.SyntaxKind.FalseKeyword) value = 'hard';
                    else value = 'unknown';
                  }
                  return value;
                };
                for (let callee = call.expression; ;) {
                  if (ts.isPropertyAccessExpression(callee)) {
                    if (callee.name.text === 'soft') return 'soft';
                    callee = callee.expression;
                  } else if (ts.isCallExpression(callee)) {
                    if (ts.isPropertyAccessExpression(callee.expression) && callee.expression.name.text === 'configure') {
                      const value = configured(callee.arguments[0]);
                      if (value) return value;
                    }
                    callee = callee.expression;
                  } else return 'hard';
                }
              };
              // expect.poll(...), also on an expect.configure(...) chain, read
              // from the syntax tree rather than the source text, so spacing,
              // line breaks and configuration do not hide it. Every matcher on
              // a poll is asynchronous.
              const polls = call => {
                const callee = bare(call.expression);
                if (!ts.isPropertyAccessExpression(callee) || callee.name.text !== 'poll') return false;
                for (let receiver = bare(callee.expression); ;) {
                  if (ts.isIdentifier(receiver)) return expects.has(receiver.text);
                  if (!ts.isCallExpression(receiver)) return false;
                  const configure = bare(receiver.expression);
                  if (!ts.isPropertyAccessExpression(configure) || configure.name.text !== 'configure') return false;
                  receiver = bare(configure.expression);
                }
              };
              const record = () => { if (ctx.depth > 0 && ++budget.facts > inlineFacts) throw new Exhausted(); };
              // Target provenance is read from declarations, not scan order: every
              // name declared in this function (nested functions included) and
              // every name written anywhere in it.
              const declared = new Map(), written = new Set();
              // Assigning a target matcher or getByTestId on any object may
              // replace a control's or the app's method: then nothing here is trusted.
              let patched = false;
              const replaceable = new Set([...targetControlMatchers, ...targetAppMatchers, 'getByTestId']);
              const patches = node => {
                node = bare(node);
                if (ts.isPropertyAccessExpression(node)) return replaceable.has(node.name.text);
                return ts.isElementAccessExpression(node) && (!ts.isStringLiteralLike(node.argumentExpression) || replaceable.has(node.argumentExpression.text));
              };
              const declareName = (name, node) => declared.set(name, [...(declared.get(name) || []), node]);
              const writes = node => {
                if (ts.isIdentifier(node)) written.add(node.text);
                else ts.forEachChild(node, writes);
              };
              (function walk(node) {
                if (ts.isVariableDeclaration(node) || ts.isParameter(node)) boundNames(node.name).forEach(name => declareName(name, node));
                else if ((ts.isFunctionDeclaration(node) || ts.isClassDeclaration(node) || ts.isFunctionExpression(node) || ts.isClassExpression(node))
                  && node.name && ts.isIdentifier(node.name)) declareName(node.name.text, node);
                if (ts.isBinaryExpression(node) && node.operatorToken.kind >= ts.SyntaxKind.FirstAssignment && node.operatorToken.kind <= ts.SyntaxKind.LastAssignment) {
                  writes(node.left);
                  if (patches(node.left)) patched = true;
                }
                // for (app of ...) and for (app in ...) assign without a declaration.
                if ((ts.isForOfStatement(node) || ts.isForInStatement(node)) && !ts.isVariableDeclarationList(node.initializer)) writes(node.initializer);
                if ((ts.isPrefixUnaryExpression(node) || ts.isPostfixUnaryExpression(node))
                  && [ts.SyntaxKind.PlusPlusToken, ts.SyntaxKind.MinusMinusToken].includes(node.operator)) writes(node.operand);
                ts.forEachChild(node, walk);
              })(fn);
              // The scope a parameter or block-scoped declaration binds in;
              // null for var, functions and classes, which this does not follow.
              const scopeOf = declaration => {
                if (ts.isParameter(declaration)) return declaration.parent;
                if (!ts.isVariableDeclaration(declaration) || !ts.isVariableDeclarationList(declaration.parent)
                  || !(declaration.parent.flags & (ts.NodeFlags.Const | ts.NodeFlags.Let))) return null;
                const scope = ts.isVariableStatement(declaration.parent.parent) ? declaration.parent.parent.parent : declaration.parent.parent;
                // A case clause shares the switch's scope with every other case.
                return ts.isCaseClause(scope) || ts.isDefaultClause(scope) ? scope.parent : scope;
              };
              const depth = node => { let n = 0; for (; node; node = node.parent) n++; return n; };
              // The innermost declaration of a name in this function whose scope
              // holds the use, or null when it cannot be read.
              const bindingOf = use => {
                const declarations = declared.get(use.text) || [];
                if (written.has(use.text) || declarations.some(declaration => !scopeOf(declaration))) return null;
                const visible = declarations.filter(declaration => contains(scopeOf(declaration), use));
                return visible.sort((a, b) => depth(scopeOf(b)) - depth(scopeOf(a)))[0] || null;
              };
              // 'app' for the target app, 'control' for a control from
              // app.getByTestId(...), or undefined. A parameter of this function
              // keeps the kind its caller gave it; a const holds a control from
              // its declaration on. A name that is written is neither.
              const targetKind = node => {
                if (patched) return undefined;
                node = bare(node);
                if (ts.isIdentifier(node)) {
                  const declaration = bindingOf(node);
                  if (!declaration) return undefined;
                  if (ts.isParameter(declaration)) return fn.parameters.includes(declaration) ? targets.get(node.text) : undefined;
                  if (!(declaration.parent.flags & ts.NodeFlags.Const) || !ts.isIdentifier(declaration.name) || !declaration.initializer
                    || declaration.end > node.pos) return undefined;
                  return targetKind(declaration.initializer) === 'control' ? 'control' : undefined;
                }
                return ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression) && node.expression.name.text === 'getByTestId'
                  && targetKind(node.expression.expression) === 'app' ? 'control' : undefined;
              };
              // Native locators tied to on-screen copy or position: a control
              // reached through a `controls` alias, and a tap at literal
              // coordinates. Coordinates computed from a control's bounds() are
              // not literals and are not reported.
              const targetHazards = child => {
                if (!ts.isCallExpression(child) || !ts.isPropertyAccessExpression(child.expression)) return [];
                const method = child.expression.name.text, first = child.arguments[0];
                if (targetKind(child.expression.expression) !== 'app') return [];
                if (method === 'getByTestId' && first && ts.isStringLiteralLike(first) && aliases.has(first.text)) return [{ node: first, kind: aliases.get(first.text) }];
                if (method !== 'tapAt' || !first || !ts.isObjectLiteralExpression(first)) return [];
                const numeric = node => ts.isNumericLiteral(node) || (ts.isPrefixUnaryExpression(node) && ts.isNumericLiteral(node.operand));
                return first.properties.some(property => ts.isPropertyAssignment(property) && ['x', 'y'].includes(property.name?.text) && numeric(property.initializer))
                  ? [{ node: child.expression.name, kind: 'literal-coordinates' }] : [];
              };
              // A literal test ID passed to app.getByTestId(...) that is not a
              // controls alias: what `9l assess --screens` checks against
              // inspected screens.
              const targetTestId = child => {
                if (!ts.isCallExpression(child) || !ts.isPropertyAccessExpression(child.expression) || child.expression.name.text !== 'getByTestId') return null;
                const first = child.arguments[0];
                if (!first || !ts.isStringLiteralLike(first) || aliases.has(first.text) || !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/.test(first.text)) return null;
                return targetKind(child.expression.expression) === 'app' ? { node: first, id: first.text } : null;
              };
              // A target assertion's matcher, or null for any other call.
              const targetMatcher = call => {
                if (!ts.isPropertyAccessExpression(call.expression)) return null;
                const name = call.expression.name.text, kind = targetKind(call.expression.expression);
                if (targetControlMatchers.has(name) && kind === 'control') return name;
                if (targetAppMatchers.has(name) && kind === 'app') return name;
                return null;
              };
              // The identifier a call chain starts from.
              const rootNode = expression => {
                while (ts.isPropertyAccessExpression(expression) || ts.isCallExpression(expression)) expression = expression.expression;
                return ts.isIdentifier(expression) ? expression : null;
              };
              // Whether evaluating an operand that may be skipped can run a
              // recognized assertion, a wait or a call that could hold one:
              // any call, construction, tagged template, decorator, await or
              // yield in it, nested functions included. Comparisons, reads and literals,
              // such as d !== a && d > 0, skip nothing that is analyzed.
              const mayRun = node => {
                if (ts.isCallExpression(node) || ts.isNewExpression(node) || ts.isTaggedTemplateExpression(node)
                  || ts.isAwaitExpression(node) || ts.isYieldExpression(node) || ts.isDecorator(node)) return true;
                return !!ts.forEachChild(node, part => mayRun(part) || undefined);
              };
              // A try statement skips the rest of its block when its catch
              // clause handles a failure. Without a catch clause the failure
              // passes on after the finally block, so nothing is skipped
              // unless that block can end the statement another way: a
              // return, break, continue or throw in it, outside nested
              // functions, discards the failure or replaces it.
              const skipsInTry = statement => {
                if (statement.catchClause || !statement.finallyBlock) return true;
                return !!(function redirects(node) {
                  if (ts.isReturnStatement(node) || ts.isBreakStatement(node) || ts.isContinueStatement(node) || ts.isThrowStatement(node)) return true;
                  if (ts.isFunctionLike(node) || ts.isClassLike(node)) return false;
                  return ts.forEachChild(node, part => redirects(part) || undefined);
                })(statement.finallyBlock);
              };
              // The outermost nested function being scanned, if any.
              let nested = null;
              const browserSide = child => ts.isCallExpression(child.parent) && child.parent.arguments.includes(child)
                && ts.isPropertyAccessExpression(child.parent.expression) && browserMethods.has(child.parent.expression.name.text)
                && roots.has(root(child.parent.expression));
              // A caught assertion is a conditional probe: it cannot fail the
              // test, so it is no completion signal after a fixed wait.
              const assertion = (child, outcomes, unawaited, isAbsence, matcher, isCaught) => {
                record();
                fact.assertions.push({ ...at(child), outcomes, unawaited, absence: isAbsence, afterWait: order.waited, caught: isCaught, matcher });
                if (!isCaught) order.waited = false;
              };
              function scan(child) {
                spend();
                if (ts.isFunctionLike(child)) {
                  // A page function runs serialized in the browser, where no test
                  // assertion or helper is reachable.
                  if (browserSide(child)) return;
                  // A nested function is a limit only when it holds a recognized
                  // assertion or wait, whose execution count and timing cannot be
                  // read from source. Calls and branches in it are limits of their own.
                  if (!nested) {
                    nested = child;
                    const before = fact.assertions.length + fact.sleeps.length;
                    ts.forEachChild(child, scan);
                    nested = null;
                    if (fact.assertions.length + fact.sleeps.length > before) limit('nested-function', child);
                    return;
                  }
                }
                // Helpers, branches and shadowed identifiers prevent complete
                // analysis. A loop is not a branch; see the loop case below.
                if (ts.isIfStatement(child) || ts.isSwitchStatement(child) || (ts.isTryStatement(child) && skipsInTry(child))
                  || (ts.isConditionalExpression(child) && (mayRun(child.whenTrue) || mayRun(child.whenFalse)))
                  || (ts.isBinaryExpression(child) && shortCircuits.has(child.operatorToken.kind) && mayRun(child.right))) limit('conditional-flow', child);
                // Hazards are present in source whether or not their code runs, so
                // they do not make a nested function a limit. A location is
                // reported once per test, at its first call site.
                for (const hazard of [...hazards(child, roots), ...targetHazards(child)]) {
                  const here = location(hazard.node);
                  if (fact.hazards.some(h => h.line === here.line && h.column === here.column)) continue;
                  if (hazardBudget.left === 0) { hazardBudget.truncated = true; continue; }
                  hazardBudget.left--;
                  fact.hazards.push({ ...at(hazard.node), kind: hazard.kind });
                }
                // Each test ID once per test, at its first use, bounded.
                const testId = targetTestId(child);
                if (testId && fact.testIds.length < 128 && !fact.testIds.some(t => t.id === testId.id)) fact.testIds.push({ ...at(testId.node), id: testId.id });
                if (ts.isCallExpression(child)) {
                  // Body-level skips can depend on runtime conditions or fixture
                  // values. Do not infer their disabled state from source alone.
                  if (tests.has(root(child.expression)) && ts.isPropertyAccessExpression(child.expression) && ['skip', 'fixme'].includes(child.expression.name.text)) limit('runtime-skip', child);
                  if (ts.isPropertyAccessExpression(child.expression) && child.expression.name.text === 'waitForTimeout') {
                    record();
                    fact.sleeps.push(at(child));
                    order.waited = true;
                  }
                  // Promise.all/allSettled/race/any only combine the promises they
                  // are given; their elements are followed by carrier().
                  let callee = child.expression;
                  while (ts.isPropertyAccessExpression(callee) && ['then', 'catch', 'finally'].includes(callee.name.text) && ts.isCallExpression(callee.expression)) callee = callee.expression.expression;
                  const combinator = ts.isPropertyAccessExpression(callee) && ts.isIdentifier(callee.expression)
                    && callee.expression.text === 'Promise' && ['all', 'allSettled', 'race', 'any'].includes(callee.name.text);
                  const start = rootNode(child.expression);
                  if (!combinator && !expects.has(root(child.expression)) && !tests.has(root(child.expression)) && !roots.has(root(child.expression)) && !(start && targetKind(start))) {
                    const helper = ts.isIdentifier(child.expression) ? resolveHelper(child.expression.text, child, fn) : null;
                    if (!helper || (!helper.marked && (ctx.depth >= 4 || ctx.stack.has(helper.fn) || order.expansions >= 64))) {
                      limit('unresolved-helper', child);
                    } else if (helper.marked) {
                      // A reviewed assertion helper counts as one attributable
                      // assertion; its body is not inferred.
                      let anchor = child;
                      while (anchor.parent && !ts.isStatement(anchor)) anchor = anchor.parent;
                      const settled = consumed(child);
                      // Only an async helper is known to return a promise; for any
                      // other unconsumed marked helper the timing is unknown.
                      const pending = !settled && !ctx.floating;
                      if (pending && !(helper.fn && isAsync(helper.fn))) limit('unknown-matcher', child);
                      assertion(child, annotations(anchor, 'outcome'), ctx.floating || (pending && !!helper.fn && isAsync(helper.fn)), false,
                        'assertion-helper', caught(child, helper.fn && isAsync(helper.fn) ? 'reject' : null));
                    } else {
                      // Inline a same-file helper. Parameters given a browser
                      // fixture value are fixture roots inside it.
                      order.expansions++;
                      const helperRoots = new Set(), helperTargets = new Map();
                      // After a spread argument, which parameter receives which
                      // argument is unknown, so nothing is passed on from there.
                      const spread = child.arguments.findIndex(argument => ts.isSpreadElement(argument));
                      helper.fn.parameters.forEach((parameter, index) => {
                        const argument = spread >= 0 && index >= spread ? undefined : child.arguments[index];
                        if (ts.isIdentifier(parameter.name) && argument && roots.has(root(argument))) helperRoots.add(parameter.name.text);
                        const kind = argument && !parameter.dotDotDotToken && targetKind(argument);
                        if (ts.isIdentifier(parameter.name) && kind) helperTargets.set(parameter.name.text, kind);
                      });
                      const settled = consumed(child);
                      const saved = { assertions: fact.assertions.length, sleeps: fact.sleeps.length, hazards: fact.hazards.length, testIds: fact.testIds.length, hazardBudget: { ...hazardBudget }, limits: [...fact.limits], unsupported: fact.unsupported, waited: order.waited, facts: budget.facts };
                      try {
                        scanFunction(helper.fn, helperRoots, helper.fn, { site: ctx.site || location(child), floating: ctx.floating || (isAsync(helper.fn) && !settled),
                          returned: settled, depth: ctx.depth + 1, stack: new Set([...ctx.stack, helper.fn]),
                          caught: { throw: handled(child, 'throw'), reject: handled(child, 'reject') } }, helperTargets);
                      } catch (error) {
                        if (!(error instanceof Exhausted)) throw error;
                        fact.assertions.length = saved.assertions;
                        fact.sleeps.length = saved.sleeps;
                        fact.hazards.length = saved.hazards;
                        fact.testIds.length = saved.testIds;
                        Object.assign(hazardBudget, saved.hazardBudget);
                        fact.limits = saved.limits;
                        fact.unsupported = saved.unsupported;
                        order.waited = saved.waited;
                        budget.facts = saved.facts;
                        limit('unresolved-helper', child);
                      }
                    }
                  }
                  // A target assertion polls the driver and rejects when the state
                  // is not reached. Hidden, and a keyboard expected not to show,
                  // are absence checks.
                  // Passed to expect(...), the target promise is the subject of that
                  // matcher (often .rejects), not an assertion of its own.
                  const subject = unparen(child);
                  const wrapped = ts.isCallExpression(subject.parent) && subject.parent.arguments[0] === subject && expects.has(root(subject.parent.expression));
                  const native = wrapped ? null : targetMatcher(child);
                  if (native) {
                    let anchor = child;
                    while (anchor.parent && !ts.isStatement(anchor)) anchor = anchor.parent;
                    const [first] = child.arguments;
                    const isAbsence = native === 'toBeHidden' || (native === 'toHaveKeyboard' && !!first && bare(first).kind === ts.SyntaxKind.FalseKeyword);
                    assertion(child, annotations(anchor, 'outcome'), ctx.floating || !consumed(child), isAbsence, `target:${native}`, caught(child, 'reject'));
                  }
                  // The matcher call, rather than expect(...), expect.poll(...) or a
                  // promise method chained after the matcher.
                  if (ts.isPropertyAccessExpression(child.expression) && expects.has(root(child.expression)) && !shadowed.has(root(child.expression))
                    && !['then', 'catch', 'finally'].includes(child.expression.name.text)) {
                    let chain = child.expression.expression;
                    const modifiers = [];
                    while (ts.isPropertyAccessExpression(chain)) { modifiers.push(chain.name.text); chain = chain.expression; }
                    // expect.configure(...) returns an expect function, so a call
                    // made on it, such as .configure or .soft, is not a matcher.
                    if (ts.isCallExpression(chain) && !(ts.isPropertyAccessExpression(chain.expression) && chain.expression.name.text === 'configure')) {
                      let anchor = child;
                      while (anchor.parent && !ts.isStatement(anchor)) anchor = anchor.parent;
                      const awaited = consumed(child);
                      const matcher = child.expression.name.text;
                      const asyncMatcher = asyncMatchers.has(matcher) || modifiers.includes('resolves') || modifiers.includes('rejects') || polls(chain);
                      // An unawaited matcher of unknown timing may be an unawaited promise.
                      if (!asyncMatcher && !syncMatchers.has(matcher) && !awaited && !ctx.floating) limit('unknown-matcher', child);
                      // Matcher names outside the pinned API are source identifiers
                      // and are reported only as custom.
                      const known = asyncMatchers.has(matcher) || syncMatchers.has(matcher) ? matcher : 'custom';
                      // A caught matcher that may be soft may still fail the test:
                      // it stays an assertion, with a limit, rather than a probe.
                      const soft = softness(chain);
                      let isCaught = soft !== 'soft' && caught(child, asyncMatcher ? 'reject' : syncMatchers.has(matcher) ? 'throw' : null);
                      if (isCaught && soft === 'unknown') {
                        limit('possibly-soft', child);
                        isCaught = false;
                      }
                      assertion(child, annotations(anchor, 'outcome'), ctx.floating || (asyncMatcher && !awaited), absence(matcher, modifiers, child.arguments),
                        known, isCaught);
                    }
                  }
                }
                // A loop repeats its body an unknown number of times. Its
                // assertions are recorded once and need no limit; a fixed wait in
                // its body or in a condition or update, directly or through an
                // inlined helper, repeats too, and the order of waits and
                // assertions across iterations is not read. A for initializer
                // and a for…of or for…in input run once, so a wait there is
                // recorded in order but does not make the loop a limit.
                if (ts.isIterationStatement(child, false)) {
                  const once = new Set([ts.isForStatement(child) ? child.initializer : null,
                    ts.isForOfStatement(child) || ts.isForInStatement(child) ? child.expression : null]);
                  let repeated = false;
                  ts.forEachChild(child, part => {
                    const before = fact.sleeps.length;
                    scan(part);
                    if (!once.has(part) && fact.sleeps.length > before) repeated = true;
                  });
                  if (repeated) limit('loop', child);
                  return;
                }
                ts.forEachChild(child, scan);
              }
              // Include parameters to notice an expect alias being shadowed.
              fn.parameters.forEach(scan);
              if (ts.isBlock(fn.body)) ts.forEachChild(fn.body, scan);
              else scan(fn.body);
            }
            scanFunction(callback, fixtureRoots, node, { site: null, floating: false, returned: true, depth: 0, stack: new Set(), caught: { throw: false, reject: false } },
              new Map([...targetApps].map(name => [name, 'app'])));
          }
          results.push(fact);
          if (results.length > 256) throw new AnalysisError('limit');
          return;
        }
        if (ts.isPropertyAccessExpression(expr) && ['skip', 'fixme'].includes(expr.name.text)) {
          const suite = expr.expression;
          if (ts.isPropertyAccessExpression(suite) && suite.name.text === 'describe' && ts.isIdentifier(suite.expression) && tests.has(suite.expression.text)) inheritedDisabled = true;
        }
      }
      ts.forEachChild(node, child => visit(child, inheritedDisabled, scopes));
    }
    visit(file);
    for (const fact of results) {
      for (const scope of factScopes.get(fact)) {
        const entry = scopeModifiers.get(scope);
        if (!entry) continue;
        if (entry.disabled) fact.disabled = true;
        fact.conditionalSkips.push(...entry.conditional);
        fact.afterHookFails.push(...entry.afterHookFails);
      }
      if (fact.conditionalSkips.length > 16 || fact.afterHookFails.length > 16) throw new AnalysisError('limit');
    }
    // A shared modifier counts once, however many tests it applies to.
    const modifiers = new Set(results.flatMap(f => [...f.conditionalSkips, ...f.afterHookFails].map(s => `${s.line}:${s.column}`)));
    if (results.reduce((n, f) => n + f.assertions.length + f.sleeps.length + f.limits.length, modifiers.size) > 2048) throw new AnalysisError('limit');
    const unrecognized = tests.size === 0 ? [...foreignTests].sort().slice(0, 8) : [];
    return { version: 16, compiler: ts.version, tests: results, ...(hazardBudget.truncated ? { hazardsTruncated: true } : {}), ...(unrecognized.length ? { unrecognizedTestImports: unrecognized } : {}) };
  }

  return analyze;
}

async function main(parserPath = process.argv[1]) {
  try {
    let analyze;
    try { analyze = createAnalyzer(require(parserPath)); }
    catch { throw new AnalysisError('parser-unavailable'); }
    const chunks = [];
    let bytes = 0;
    for await (const chunk of process.stdin) {
      bytes += chunk.length;
      if (bytes > 7 * 1024 * 1024) throw new AnalysisError('limit');
      chunks.push(chunk);
    }
    const request = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    const targetModules = request.targetModules && typeof request.targetModules === 'object' ? request.targetModules : undefined;
    process.stdout.write(JSON.stringify(analyze(request.source, { titles: request.titles === true, javascript: request.javascript === true,
      exports: request.exports === true, targetModules })));
  } catch (error) {
    // Diagnostics may contain literal source or credentials. Emit no raw errors.
    const code = error instanceof AnalysisError ? error.code : 'helper-failed';
    process.stdout.write(JSON.stringify({ version: 16, error: code }));
    process.exitCode = 2;
  }
}

module.exports = { createAnalyzer, main };
