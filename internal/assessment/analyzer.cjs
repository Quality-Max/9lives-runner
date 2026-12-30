'use strict';

const { createHash } = require('node:crypto');

// Parse source only. Never import a spec, configuration, or application module.
class AnalysisError extends Error {
  constructor(code) { super(code); this.code = code; }
}

function createAnalyzer(ts) {
  if (ts.version !== '5.9.3' || typeof ts.createSourceFile !== 'function') throw new AnalysisError('parser-unavailable');
  const idPattern = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,79}$/;
  // Playwright 1.61.1's locator, page, API response and function async matchers,
  // unchanged through 1.66.0. The regression suite checks this against the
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
  // @9l/playwright target assertions (9l.target/7): on a control from
  // app.getByTestId(...), and the app-level keyboard check. Each polls the
  // driver and rejects when the state is not reached, so it is asynchronous.
  const targetControlMatchers = new Set(['toBeVisible', 'toBeHidden', 'toHaveText', 'toHaveState', 'toHaveError']);
  const targetAppMatchers = new Set(['toHaveKeyboard']);
  // Operators whose right operand runs only for some values of the left,
  // including the logical assignments `&&=`, `||=` and `??=`.
  const shortCircuits = new Set([ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken,
    ts.SyntaxKind.AmpersandAmpersandEqualsToken, ts.SyntaxKind.BarBarEqualsToken, ts.SyntaxKind.QuestionQuestionEqualsToken]);
  // Render the shape of the guard without raw source, comments or literal
  // payloads. Names, expression depth and total output are bounded.
  function describeGuard(node, depth = 0) {
    if (depth >= 6) return '...';
    const show = child => describeGuard(child, depth + 1);
    if (ts.isIdentifier(node) && /^[a-zA-Z_$][a-zA-Z0-9_$]*$/.test(node.text)) {
      return node.text.length > 24 ? node.text.slice(0, 24) + '...' : node.text;
    }
    if (ts.isNumericLiteral(node) && node.text === '0') return '0';
    if (ts.isParenthesizedExpression(node)) return '(' + show(node.expression) + ')';
    if (ts.isBinaryExpression(node)) return show(node.left) + ' ' + ts.tokenToString(node.operatorToken.kind) + ' ' + show(node.right);
    if (ts.isPrefixUnaryExpression(node)) return ts.tokenToString(node.operator) + show(node.operand);
    if (ts.isPropertyAccessExpression(node)) return show(node.expression) + (node.questionDotToken ? '?.' : '.') + show(node.name);
    if (ts.isCallExpression(node)) return show(node.expression) + (node.questionDotToken ? '?.' : '') + (node.arguments.length ? '(...)' : '()');
    if (ts.isAwaitExpression(node)) return 'await ' + show(node.expression);
    return '<expression>';
  }

  // Reuse credited assertion calls from the existing scan. Only statements in
  // the continuation up to the exit's target are bypassed: a sibling branch,
  // an enclosing finally, or the statement after a break's loop is outside it.
  function earlyExitFacts(body, assertions, location, bare) {
    const following = new Map(), exits = [];
    let seen = 0;
    const truth = node => {
      node = bare(node);
      const kind = node?.kind;
      if (kind === ts.SyntaxKind.PrefixUnaryExpression && node.operator === ts.SyntaxKind.ExclamationToken) {
        const operand = truth(node.operand);
        return operand === null ? null : !operand;
      }
      return kind === ts.SyntaxKind.TrueKeyword ? true : kind === ts.SyntaxKind.FalseKeyword ? false : null;
    };
    function sequence(statements) {
      const after = [];
      let stops = false;
      for (const statement of statements) {
        stops = walk(statement);
        after.push(seen);
        if (stops) break;
      }
      for (let i = 0; i < after.length && after[i] < seen; i++) following.set(statements[i], seen - after[i]);
      return stops;
    }
    function walk(node) {
      if (ts.isFunctionLike(node) || ts.isClassLike(node)) return false;
      seen += assertions.get(node) || 0;
      if (ts.isBlock(node)) return sequence(node.statements);
      if (ts.isIfStatement(node)) {
        walk(node.expression);
        const value = truth(node.expression);
        const thenStops = value !== false && walk(node.thenStatement);
        const elseStops = value !== true && !!node.elseStatement && walk(node.elseStatement);
        return value === true ? thenStops : value === false ? elseStops : thenStops && elseStops;
      }
      if (ts.isCaseClause(node) || ts.isDefaultClause(node)) {
        if (ts.isCaseClause(node)) walk(node.expression);
        return sequence(node.statements);
      }
      if (ts.isTryStatement(node)) {
        const tryStops = walk(node.tryBlock);
        const catchStops = !node.catchClause || walk(node.catchClause.block);
        const finallyStops = !!node.finallyBlock && walk(node.finallyBlock);
        return finallyStops || (tryStops && catchStops);
      }
      if ((ts.isWhileStatement(node) || ts.isForStatement(node)) && truth(ts.isWhileStatement(node) ? node.expression : node.condition) === false) {
        if (ts.isForStatement(node) && node.initializer) walk(node.initializer);
        walk(ts.isWhileStatement(node) ? node.expression : node.condition);
        return false;
      }
      if (ts.isReturnStatement(node) || ts.isBreakStatement(node)) exits.push(node);
      ts.forEachChild(node, child => { walk(child); });
      return ts.isReturnStatement(node) || ts.isBreakStatement(node) || ts.isThrowStatement(node) || ts.isContinueStatement(node);
    }
    walk(body);
    const facts = [];
    for (const exit of exits) {
      const breaking = ts.isBreakStatement(exit);
      let target = body;
      if (breaking) {
        for (target = exit.parent; target !== body; target = target.parent) {
          if (exit.label) {
            if (ts.isLabeledStatement(target) && target.label.text === exit.label.text) break;
          } else if (ts.isIterationStatement(target, false) || ts.isSwitchStatement(target)) break;
        }
        while (ts.isLabeledStatement(target)) target = target.statement;
        if (!ts.isIterationStatement(target, false)) continue;
      }
      let count = 0, condition = '', origin = exit, inContinuation = true;
      for (let part = exit; part !== body; part = part.parent) {
        const parent = part.parent;
        if (part === target) inContinuation = false;
        if (inContinuation) count += following.get(part) || 0;
        // Include enclosing control flow in the source span even when the
        // nearest dynamic guard already explains the exit in the diagnostic.
        if (ts.isIfStatement(parent) || ts.isSwitchStatement(parent) || ts.isTryStatement(parent) || ts.isIterationStatement(parent, false)) {
          origin = parent;
        }
        if (condition || !inContinuation || parent === target) continue;
        if (ts.isIfStatement(parent) && truth(parent.expression) === null) {
          condition = (part === parent.elseStatement ? 'else of ' : '') + describeGuard(parent.expression);
        } else if (ts.isCaseClause(parent)) {
          condition = 'switch ' + describeGuard(parent.parent.parent.expression) + ' case ' + describeGuard(parent.expression);
        } else if (ts.isDefaultClause(parent)) condition = 'default switch case';
        else if (ts.isCatchClause(parent)) condition = 'catch branch';
        else if (ts.isForOfStatement(parent)) condition = 'iteration of ' + describeGuard(parent.expression);
        else if (ts.isForInStatement(parent)) condition = 'iteration over ' + describeGuard(parent.expression);
        else if (ts.isWhileStatement(parent) || ts.isForStatement(parent)) {
          const guard = ts.isWhileStatement(parent) ? parent.expression : parent.condition;
          if (guard && truth(guard) === null) condition = describeGuard(guard);
        }
      }
      if (count && condition) facts.push({ ...location(exit), origin: location(origin, undefined, exit.end), kind: breaking ? 'break' : 'return',
        condition: condition.length > 120 ? condition.slice(0, 117) + '...' : condition, assertions: count });
    }
    return facts;
  }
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

  const boundNames = name => ts.isIdentifier(name) ? [name.text]
    : ts.isBindingPattern(name) ? name.elements.flatMap(element => ts.isBindingElement(element) ? boundNames(element.name) : []) : [];
  // Only a non-generator const function or function declaration with a body.
  const functionOf = declaration => {
    if (ts.isFunctionDeclaration(declaration)) return declaration.body && !declaration.asteriskToken ? declaration : null;
    if (ts.isVariableDeclaration(declaration) && ts.isIdentifier(declaration.name) && ts.isVariableDeclarationList(declaration.parent)
      && ts.isVariableStatement(declaration.parent.parent) && (declaration.parent.flags & ts.NodeFlags.Const) && declaration.initializer
      && (ts.isArrowFunction(declaration.initializer) || (ts.isFunctionExpression(declaration.initializer) && !declaration.initializer.asteriskToken))) return declaration.initializer;
    return null;
  };
  function collectBindings(file) {
    const bindingsByName = new Map();
    (function collect(node) {
      const names = ts.isVariableDeclaration(node) || ts.isParameter(node) ? boundNames(node.name)
        : (ts.isFunctionDeclaration(node) || ts.isFunctionExpression(node) || ts.isClassDeclaration(node) || ts.isClassExpression(node)
          || ts.isEnumDeclaration(node) || ts.isModuleDeclaration(node) || ts.isImportClause(node) || ts.isImportSpecifier(node)
          || ts.isNamespaceImport(node) || ts.isImportEqualsDeclaration(node)) && node.name && ts.isIdentifier(node.name) ? [node.name.text] : [];
      for (const name of names) {
        if (!bindingsByName.has(name)) bindingsByName.set(name, []);
        bindingsByName.get(name).push(node);
      }
      ts.forEachChild(node, collect);
    })(file);
    return bindingsByName;
  }
  const statementOf = declaration => ts.isVariableDeclaration(declaration) ? declaration.parent.parent : declaration;
  const relative = specifier => specifier.startsWith('./') || specifier.startsWith('../');
  const hasModifier = (node, kind) => !!node.modifiers?.some(modifier => modifier.kind === kind);
  const typeImport = clause => !!clause && (clause.isTypeOnly || (!clause.name && clause.namedBindings
    && ts.isNamedImports(clause.namedBindings) && clause.namedBindings.elements.length > 0
    && clause.namedBindings.elements.every(binding => binding.isTypeOnly)));

  const valueImports = clause => {
    if (!clause || (clause.namedBindings && !ts.isNamedImports(clause.namedBindings))) return null;
    return [...(clause.name ? ['default'] : []), ...(clause.namedBindings?.elements || [])
      .filter(binding => !binding.isTypeOnly).map(binding => (binding.propertyName || binding.name).text)];
  };
  const importsResolve = (clause, dependency) => !!dependency && !!valueImports(clause)?.every(name => dependency.exports.get(name));

  function parse(source, javascript) {
    const file = ts.createSourceFile(javascript ? 'input.jsx' : 'input.tsx', source, ts.ScriptTarget.Latest, true,
      javascript ? ts.ScriptKind.JSX : ts.ScriptKind.TSX);
    if (file.parseDiagnostics.length) throw new AnalysisError('syntax');
    if (javascript && !javaScriptOnly(file)) throw new AnalysisError('typescript-in-javascript');
    return file;
  }

  // A passive module has only declarations whose initialization cannot run
  // user code. Checking its value imports transitively also prevents an
  // apparently harmless helper from loading a fixture override.
  function moduleGraph(entry, load) {
    const sources = new Map(), files = new Map(), edges = new Map(), active = new Set();
    function resolve(from, specifier, depth) {
      if (!load || depth > 4 || !relative(specifier)) return null;
      const key = JSON.stringify([from, specifier]);
      if (edges.has(key)) {
        const info = edges.get(key);
        return info && depth + info.height <= 4 ? info : null;
      }
      if (edges.size >= 64) return null;
      edges.set(key, null);
      const loaded = load(from, specifier);
      if (!loaded || loaded.path === entry || active.has(loaded.path)) return null;
      if (files.has(loaded.path)) {
        const previous = files.get(loaded.path);
        const result = previous && depth + previous.height <= 4 ? previous : null;
        edges.set(key, result);
        return result;
      }
      if (files.size >= 16) return null;
      files.set(loaded.path, null);
      active.add(loaded.path);
      try {
        const file = parse(loaded.source, loaded.javascript);
        const info = { file, path: loaded.path, height: 0, expects: new Set(), imports: new Map(), exports: new Map(), bindings: collectBindings(file) };
        for (const statement of file.statements) {
          if (ts.isImportDeclaration(statement)) {
            const clause = statement.importClause;
            if (typeImport(clause)) continue;
            if (!clause || !ts.isStringLiteralLike(statement.moduleSpecifier) || statement.attributes) return null;
            const name = statement.moduleSpecifier.text;
            if (['@playwright/test', '@9l/playwright'].includes(name)) {
              if (clause.name || !clause.namedBindings || !ts.isNamedImports(clause.namedBindings)) return null;
              for (const binding of clause.namedBindings.elements) {
                if (binding.isTypeOnly) continue;
                if ((binding.propertyName || binding.name).text !== 'expect') return null;
                info.expects.add(binding.name.text);
              }
            } else {
              const dependency = resolve(info.path, name, depth + 1);
              if (!importsResolve(clause, dependency)) return null;
              info.imports.set(statement, dependency);
              info.height = Math.max(info.height, dependency.height + 1);
            }
          } else if (ts.isExportDeclaration(statement)) {
            if (statement.isTypeOnly) continue;
            if (statement.moduleSpecifier || !statement.exportClause || !ts.isNamedExports(statement.exportClause)) return null;
            for (const binding of statement.exportClause.elements) {
              if (!binding.isTypeOnly) addExport(binding.name.text, (binding.propertyName || binding.name).text);
            }
          } else if (ts.isFunctionDeclaration(statement) || ts.isClassDeclaration(statement)) {
            if (hasModifier(statement, ts.SyntaxKind.DeclareKeyword) || (ts.isClassDeclaration(statement) && !pageClass(statement))) return null;
            if (hasModifier(statement, ts.SyntaxKind.ExportKeyword)) {
              addExport(hasModifier(statement, ts.SyntaxKind.DefaultKeyword) ? 'default' : statement.name?.text, statement.name?.text || statement);
            }
          } else if (ts.isVariableStatement(statement) && (statement.declarationList.flags & ts.NodeFlags.Const)) {
            for (const declaration of statement.declarationList.declarations) {
              if (!ts.isIdentifier(declaration.name) || !declaration.initializer
                || (!functionOf(declaration) && !ts.isStringLiteralLike(declaration.initializer) && !ts.isNumericLiteral(declaration.initializer)
                  && ![ts.SyntaxKind.TrueKeyword, ts.SyntaxKind.FalseKeyword, ts.SyntaxKind.NullKeyword].includes(declaration.initializer.kind))) return null;
              if (hasModifier(statement, ts.SyntaxKind.ExportKeyword)) addExport(declaration.name.text, declaration.name.text);
            }
          } else if (!ts.isInterfaceDeclaration(statement) && !ts.isTypeAliasDeclaration(statement) && !ts.isEmptyStatement(statement)) return null;
        }
        for (const local of info.exports.values()) {
          if (!local) return null;
          if (typeof local !== 'string') continue;
          const bindings = info.bindings.get(local)?.filter(node => statementOf(node).parent === file);
          if (bindings?.length !== 1 || (ts.isFunctionDeclaration(bindings[0]) && !bindings[0].body)) return null;
        }
        files.set(loaded.path, info);
        edges.set(key, info);
        sources.set(info.path, loaded.sha256);
        return info;

        function addExport(name, local) {
          info.exports.set(name, info.exports.has(name) ? null : local);
        }
      } catch (error) {
        if (!(error instanceof AnalysisError) && !(error instanceof RangeError)) throw error;
        return null;
      } finally {
        active.delete(loaded.path);
      }
    }
    return { resolve, sources };
  }

  // Page objects use ordinary prototype methods and fields initialized from
  // constructor parameters. Class initialization, inheritance, accessors,
  // computed members and arbitrary constructor calls are outside this model.
  const locatorMethods = new Set(['locator', 'frameLocator', 'getByRole', 'getByText', 'getByLabel', 'getByPlaceholder',
    'getByAltText', 'getByTitle', 'getByTestId', 'first', 'last', 'nth']);
  const thisField = node => ts.isPropertyAccessExpression(node) && !node.questionDotToken
    && node.expression.kind === ts.SyntaxKind.ThisKeyword ? node.name.text : null;
  const writesValue = node => {
    const parent = node.parent;
    return (ts.isBinaryExpression(parent) && parent.left === node && parent.operatorToken.kind >= ts.SyntaxKind.FirstAssignment
      && parent.operatorToken.kind <= ts.SyntaxKind.LastAssignment)
      || (ts.isDeleteExpression(parent) && parent.expression === node)
      || ((ts.isPrefixUnaryExpression(parent) || ts.isPostfixUnaryExpression(parent)) &&
        [ts.SyntaxKind.PlusPlusToken, ts.SyntaxKind.MinusMinusToken].includes(parent.operator))
      || ((ts.isForOfStatement(parent) || ts.isForInStatement(parent)) && parent.initializer === node);
  };
  function stableReceiver(node) {
    if (node.kind === ts.SyntaxKind.ThisKeyword) {
      let access = node.parent;
      if (!thisField(access)) return false;
      while ((ts.isPropertyAccessExpression(access.parent) || ts.isElementAccessExpression(access.parent) || ts.isParenthesizedExpression(access.parent))
        && access.parent.expression === access) access = access.parent;
      // Destructuring can write a receiver property without an assignment
      // operator immediately above that property.
      while (ts.isArrayLiteralExpression(access.parent) || ts.isObjectLiteralExpression(access.parent)
        || ts.isPropertyAssignment(access.parent) || ts.isSpreadElement(access.parent) || ts.isSpreadAssignment(access.parent)) access = access.parent;
      return !writesValue(access);
    }
    return !ts.forEachChild(node, child => !stableReceiver(child) || undefined);
  }
  function pageClass(node) {
    if (node.heritageClauses || node.modifiers?.some(ts.isDecorator)) return null;
    const methods = new Map(), fields = new Map(), members = new Set();
    let constructor;
    for (const member of node.members) {
      if (hasModifier(member, ts.SyntaxKind.StaticKeyword) || member.modifiers?.some(ts.isDecorator)) return null;
      if (ts.isConstructorDeclaration(member)) {
        if (constructor || !member.body) return null;
        constructor = member;
        continue;
      }
      if (!member.name || !ts.isIdentifier(member.name) || member.name.text === 'constructor' || members.has(member.name.text)) return null;
      members.add(member.name.text);
      if (ts.isMethodDeclaration(member) && member.body && !member.asteriskToken && stableReceiver(member.body)) methods.set(member.name.text, member);
      else if (!ts.isPropertyDeclaration(member) || member.initializer) return null;
    }
    const parameters = constructor?.parameters || [];
    const assign = (name, value) => {
      if (!name || name === '__proto__' || fields.has(name) || methods.has(name)) return false;
      fields.set(name, value);
      return true;
    };
    for (const [index, parameter] of parameters.entries()) {
      if (!ts.isIdentifier(parameter.name) || parameter.dotDotDotToken || parameter.initializer || parameter.modifiers?.some(ts.isDecorator)) return null;
      if (parameter.modifiers?.length && !assign(parameter.name.text, { index })) return null;
    }
    const initializer = node => {
      if (ts.isIdentifier(node)) {
        const index = parameters.findIndex(parameter => parameter.name.text === node.text);
        return index >= 0 ? { index } : null;
      }
      if (thisField(node)) return fields.get(thisField(node)) || null;
      if (!ts.isCallExpression(node) || node.questionDotToken || !ts.isPropertyAccessExpression(node.expression)
        || node.expression.questionDotToken || !locatorMethods.has(node.expression.name.text)
        || !node.arguments.every(arg => ts.isStringLiteralLike(arg) || ts.isNumericLiteral(arg) || (ts.isObjectLiteralExpression(arg)
          && arg.properties.every(property => ts.isPropertyAssignment(property) && ts.isIdentifier(property.name)
            && (ts.isStringLiteralLike(property.initializer) || [ts.SyntaxKind.TrueKeyword, ts.SyntaxKind.FalseKeyword].includes(property.initializer.kind)))))) return null;
      const receiver = initializer(node.expression.expression);
      return receiver ? { index: receiver.index, locator: true } : null;
    };
    for (const statement of constructor?.body.statements || []) {
      if (!ts.isExpressionStatement(statement) || !ts.isBinaryExpression(statement.expression)
        || statement.expression.operatorToken.kind !== ts.SyntaxKind.EqualsToken) return null;
      const { left, right } = statement.expression;
      const value = initializer(right);
      if (!value || !assign(thisField(left), value)) return null;
    }
    return { methods, fields };
  }

  function analyze(source, options = {}) {
    const file = parse(source, options.javascript === true);
    const graph = moduleGraph(options.path, options.loadModule);
    // Target tests: a file-level `const test = createTargetTest(...)` from
    // @9l/playwright declares a test whose `app` fixture drives a target.
    const tests = new Set(), expects = new Set(), foreignTests = new Set(), factories = new Set(), targetTests = new Set();
    const declaredTargets = new Set();
    const targetModules = options.targetModules;
    // Local code can replace a shared fixture's `app` out of sight: a
    // top-level test.use in any module this file loads applies to this
    // file's tests. So a fixture from another module, and a fixture module
    // itself, are trusted only when local imports are named fixture imports or
    // passive modules. The fixture module itself has no local dependencies.
    let knownModules;
    const loadsOnlyKnownModules = () => knownModules ??= checkKnownModules();
    function checkKnownModules() {
      for (const statement of file.statements) {
        if ((ts.isImportDeclaration(statement) || ts.isExportDeclaration(statement)) && statement.moduleSpecifier
          && ts.isStringLiteralLike(statement.moduleSpecifier) && relative(statement.moduleSpecifier.text)) {
          if (ts.isExportDeclaration(statement)) return false;
          const clause = statement.importClause;
          if (typeImport(clause)) continue;
          if (!clause || statement.attributes) return false;
          if (targetModules && Object.hasOwn(targetModules, statement.moduleSpecifier.text)
            && !clause.name && clause.namedBindings && ts.isNamedImports(clause.namedBindings)
            && clause.namedBindings.elements.filter(binding => !binding.isTypeOnly).every(binding => (binding.propertyName || binding.name).text === 'test')) continue;
          if (!importsResolve(clause, graph.resolve(options.path, statement.moduleSpecifier.text, 1))) return false;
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
    }
    for (const statement of file.statements) {
      if (!ts.isImportDeclaration(statement)) continue;
      const bindings = statement.importClause?.namedBindings;
      if (typeImport(statement.importClause) || !bindings || !ts.isNamedImports(bindings)) continue;
      const targetModule = targetModules && Object.prototype.hasOwnProperty.call(targetModules, statement.moduleSpecifier.text)
        ? targetModules[statement.moduleSpecifier.text] : undefined;
      if (targetModule) {
        // A local fixture module whose exported `test` the caller found to be
        // a createTargetTest fixture: its `test` declares target tests here too.
        for (const binding of bindings.elements) {
          if (binding.isTypeOnly || (binding.propertyName || binding.name).text !== 'test') continue;
          tests.add(binding.name.text);
          if (targetModule.app === true && loadsOnlyKnownModules()) targetTests.add(binding.name.text);
        }
        continue;
      }
      if (!['@playwright/test', '@9l/playwright'].includes(statement.moduleSpecifier.text)) {
        // A `test` from another module (a fixture package, another test runner) is
        // not assessed; only its module name, if package-like, is reported.
        if (bindings.elements.some(binding => !binding.isTypeOnly && (binding.propertyName || binding.name).text === 'test')) {
          const name = statement.moduleSpecifier.text;
          foreignTests.add(/^[@A-Za-z0-9._/-]{1,214}$/.test(name) ? name : '(unnamed module)');
        }
        continue;
      }
      for (const binding of bindings.elements) {
        if (binding.isTypeOnly) continue;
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
        if (factory.app && (!options.loadModule || loadsOnlyKnownModules())) targetTests.add(declaration.name.text);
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
        exported = { app: targetTests.has(local) && names.length === 1 && !wholesale && loadsOnlyKnownModules(),
          ...(aliases.size ? { aliases: Object.fromEntries([...aliases].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) } : {}) };
      }
      // Strict JSON on the Go side has no null: a module without one omits it.
      return { version: 21, compiler: ts.version, ...(exported ? { targetTest: exported } : {}) };
    }
    const spans = new WeakMap();
    const location = (node, info, end = node.end) => {
      const owner = info?.file || file;
      const start = node.getStart(owner);
      const pos = owner.getLineAndCharacterOfPosition(start);
      let span = spans.get(node);
      if (!span || span.end !== end) {
        const text = owner.text.slice(start, end).replace(/\r\n?/g, '\n').trim();
        span = { end, endLine: owner.getLineAndCharacterOfPosition(Math.max(start, end - 1)).line + 1,
          spanSHA256: createHash('sha256').update(text).digest('hex') };
        spans.set(node, span);
      }
      return { line: pos.line + 1, column: pos.character + 1, endLine: span.endLine, spanSHA256: span.spanSHA256,
        ...(info ? { source: info.path } : {}) };
    };
    const annotations = (node, kind) => {
      const source = node.getSourceFile().text;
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
    const specExpects = expects, specTests = tests, noBindings = new Set();
    const hasRelativeImports = options.loadModule && file.statements.some(statement => ts.isImportDeclaration(statement)
      && !typeImport(statement.importClause) && ts.isStringLiteralLike(statement.moduleSpecifier) && relative(statement.moduleSpecifier.text));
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
    // an after hook is reported: Playwright 1.61.1 through 1.66.0 apply it to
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

    const isDeclaration = child => (ts.isVariableDeclaration(child) || ts.isParameter(child) || ts.isFunctionDeclaration(child) || ts.isClassDeclaration(child)) && !!child.name;
    // Declarations whose names are lexically in scope at `node`, excluding file level.
    const enclosingDeclarations = node => {
      const file = node.getSourceFile();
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
      const source = node.getSourceFile().text;
      const ranges = ts.getLeadingCommentRanges(source, node.getFullStart()) || [];
      if (!ranges.length) return false;
      const text = source.slice(ranges[ranges.length - 1].pos, ranges[ranges.length - 1].end);
      const lines = text.startsWith('//') ? [text.slice(2)] : text.replace(/^\/\*\*?|\*\/$/g, '').split('\n').map(line => line.replace(/^\s*\*?/, ''));
      return lines.some(line => line.trim() === '@9l-assertion-helper');
    };
    const contains = (ancestor, node) => {
      for (let current = node; current; current = current.parent) if (current === ancestor) return true;
      return false;
    };
    // Every value binding in the file by name. A helper resolves only when its
    // name is bound exactly once, so shadowing, hoisting and block scoping
    // cannot pick the wrong declaration.
    const bindingsByName = collectBindings(file);
    // Imported bindings marked as assertion helpers on their import declaration.
    const importedHelpers = new Set();
    for (const statement of file.statements) {
      if (!ts.isImportDeclaration(statement) || !marked(statement) || ['@playwright/test', '@9l/playwright'].includes(statement.moduleSpecifier.text)) continue;
      const clause = statement.importClause;
      if (typeImport(clause)) continue;
      if (clause?.name) importedHelpers.add(clause.name.text);
      if (clause?.namedBindings && ts.isNamedImports(clause.namedBindings)) clause.namedBindings.elements.forEach(binding => { if (!binding.isTypeOnly) importedHelpers.add(binding.name.text); });
    }
    // A called name resolves to a marked import, or to a function declared in a
    // scope enclosing the call but outside the function being scanned (so it
    // is neither scanned twice nor called before initialization).
    const isConst = declaration => ts.isVariableDeclaration(declaration) && ts.isVariableDeclarationList(declaration.parent)
      && (declaration.parent.flags & ts.NodeFlags.Const) && ts.isVariableStatement(declaration.parent.parent);
    const lookup = (name, info) => {
      if (info && !info.bindings) info.bindings = collectBindings(info.file);
      const declarations = (info?.bindings || bindingsByName).get(name);
      return declarations?.length === 1 ? declarations[0] : null;
    };
    // The identifiers each file assigns, by name. A write to a property is a
    // write to the object holding it.
    const writesByFile = new WeakMap();
    const writesIn = source => {
      if (writesByFile.has(source)) return writesByFile.get(source);
      const found = new Map();
      const target = node => {
        if (ts.isIdentifier(node)) {
          if (!found.has(node.text)) found.set(node.text, []);
          found.get(node.text).push(node);
        }
        else if (ts.isPropertyAccessExpression(node)) target(node.expression);
        else ts.forEachChild(node, target);
      };
      (function walk(node) {
        if (ts.isBinaryExpression(node) && node.operatorToken.kind >= ts.SyntaxKind.FirstAssignment && node.operatorToken.kind <= ts.SyntaxKind.LastAssignment) target(node.left);
        if ((ts.isForOfStatement(node) || ts.isForInStatement(node)) && !ts.isVariableDeclarationList(node.initializer)) target(node.initializer);
        if ((ts.isPrefixUnaryExpression(node) || ts.isPostfixUnaryExpression(node))
          && [ts.SyntaxKind.PlusPlusToken, ts.SyntaxKind.MinusMinusToken].includes(node.operator)) target(node.operand);
        ts.forEachChild(node, walk);
      })(source);
      writesByFile.set(source, found);
      return found;
    };
    // The node a declaration's names are visible in.
    const visibleIn = declaration => {
      if (ts.isFunctionExpression(declaration) || ts.isClassExpression(declaration)) return declaration;
      if (ts.isImportClause(declaration) || ts.isImportSpecifier(declaration) || ts.isNamespaceImport(declaration)) return declaration.getSourceFile();
      let scope = declaration.parent;
      if (ts.isVariableDeclaration(declaration) && ts.isVariableDeclarationList(scope)) {
        if (!(scope.flags & ts.NodeFlags.BlockScoped)) {
          while (!ts.isFunctionLike(scope) && !ts.isSourceFile(scope)) scope = scope.parent;
          return scope;
        }
        scope = ts.isVariableStatement(scope.parent) ? scope.parent.parent : scope.parent;
      }
      return ts.isCaseClause(scope) || ts.isDefaultClause(scope) ? scope.parent : scope;
    };
    // The declaration a name refers to where it is used, null when the file has
    // none there, or undefined when two in one scope bind it.
    const lexical = (use, info, spend) => {
      lookup(use.text, info);
      let found = null, scope = null;
      for (const declaration of (info?.bindings || bindingsByName).get(use.text) || []) {
        spend();
        const visible = visibleIn(declaration);
        if (!contains(visible, use) || (scope && scope !== visible && contains(visible, scope))) continue;
        found = scope === visible ? undefined : declaration;
        scope = visible;
      }
      return found;
    };
    const exportOf = (declaration, info) => {
      const clause = ts.isImportClause(declaration) ? declaration : ts.isImportSpecifier(declaration) ? declaration.parent.parent : null;
      if (!clause || clause.isTypeOnly || declaration.isTypeOnly) return null;
      const statement = clause.parent;
      if (statement.attributes || !ts.isStringLiteralLike(statement.moduleSpecifier)) return null;
      const owner = info ? info.imports.get(statement) : graph.resolve(options.path, statement.moduleSpecifier.text, 1);
      const name = ts.isImportClause(declaration) ? 'default' : (declaration.propertyName || declaration.name).text;
      const local = owner?.exports.get(name);
      const value = typeof local === 'string' ? lookup(local, owner) : local;
      return value && value.getSourceFile() === owner.file && statementOf(value).parent === owner.file ? { value, owner } : null;
    };
    const classUses = new WeakMap();
    const stableClassImport = declaration => {
      if (!classUses.has(declaration)) {
        const name = declaration.name.text;
        const stable = node => {
          if (ts.isIdentifier(node) && node.text === name && node !== declaration.name
            && node !== declaration.propertyName && !(ts.isTypeReferenceNode(node.parent) && node.parent.typeName === node)
            && !(ts.isNewExpression(node.parent) && node.parent.expression === node)) return false;
          return !ts.forEachChild(node, child => !stable(child) || undefined);
        };
        classUses.set(declaration, stable(declaration.getSourceFile()));
      }
      return classUses.get(declaration);
    };
    const resolveHelper = (name, call, scanned, info) => {
      const declaration = lookup(name, info);
      if (!declaration) return null;
      if (ts.isImportClause(declaration) || ts.isImportSpecifier(declaration)) {
        if (!info && importedHelpers.has(name)) return { marked: true, fn: null };
        const target = exportOf(declaration, info);
        const fn = target && functionOf(target.value);
        return fn ? { fn, info: target.owner } : null;
      }
      const fn = functionOf(declaration);
      if (!fn || !contains(statementOf(declaration).parent, call) || contains(scanned, declaration)) return null;
      return { marked: marked(statementOf(declaration)), fn, info };
    };
    // Inlining stops before it could exhaust the file's fact limit or its work
    // budget; the abandoned call is then an unresolved helper.
    // Inlined facts may only use what the file's own matcher and wait calls,
    // counted syntactically as an upper bound, leave of the fact limit.
    class Exhausted {
      constructor(reason) { this.reason = reason; }
    }
    const budget = { facts: 0, visits: 0, importBytes: 0 };
    // Keep imported fact payloads within a share of the helper's 1 MiB
    // protocol limit, including paths and outcome annotations.
    const reserveImported = (...evidence) => {
      const size = Buffer.byteLength(JSON.stringify(evidence));
      if (budget.importBytes + size > 256 * 1024) return false;
      budget.importBytes += size;
      return true;
    };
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
    // Reading polling loops has its own work budget too. A loop that exceeds it
    // is not recognized as a poll, so its waits stay ordinary fixed waits.
    const pollBudget = { left: 4000000 };
    function visit(node, inheritedDisabled = null, scopes = [file]) {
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
            if (!attributed.conditional && (!first || first.kind === ts.SyntaxKind.TrueKeyword)) entry.disabled ||= location(node);
            else entry.conditional.push({ ...location(node), environment: attributed.environment, afterExecution: attributed.afterExecution });
            scopeModifiers.set(scope, entry);
          }
          return;
        }
        const direct = ts.isIdentifier(expr) || (ts.isPropertyAccessExpression(expr) && ts.isIdentifier(expr.expression) && ['skip', 'only', 'fixme'].includes(expr.name.text));
        if (direct) {
          const callback = node.arguments[node.arguments.length - 1];
          const statement = ts.isExpressionStatement(node.parent) ? node.parent : node;
          const disabledAt = ts.isPropertyAccessExpression(expr) && ['skip', 'fixme'].includes(expr.name.text)
            ? location(node, null, node.arguments[0]?.end ?? expr.end) : inheritedDisabled;
          const fact = { ...location(node), ...(disabledAt ? { disabledAt } : {}), requirements: annotations(statement, 'requirement'), assertions: [], sleeps: [], hazards: [], testIds: [], conditionalSkips: [], afterHookFails: [], earlyExits: [], disabled: !!disabledAt, exclusive: ts.isPropertyAccessExpression(expr) && expr.name.text === 'only', unsupported: false, limits: [] };
          // Titles are source text; include literal ones only when requested.
          if (options.titles && node.arguments[0] && (ts.isStringLiteral(node.arguments[0]) || ts.isNoSubstitutionTemplateLiteral(node.arguments[0]))) fact.title = [...node.arguments[0].text].slice(0, 200).join('');
          factScopes.set(fact, scopes);
          // A limit inside an inlined helper also carries the test's call site,
          // as its assertions and waits do.
          const limited = (code, at, site = null, info = null) => {
            fact.unsupported = true;
            // One location per reason keeps diagnostics deterministic and bounded.
            if (!fact.limits.some(limit => limit.code === code)) fact.limits.push({ code, ...location(at, info), ...(site ? { site } : {}) });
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
            // The wait, if any, since the last recognized assertion, in execution
            // order through resolved helpers: false, 'sleep' for a fixed wait, 'step'
            // inside the polling loop it advances, and after such a loop 'timeout' or
            // 'unproven' when it may have ended without an observation (see pollOf).
            // `observed` identifies the poll that ended on an observation no
            // assertion has followed yet, or is null.
            const order = { waited: false, observed: null, expansions: 0 };
            const assertionAnchors = new WeakMap();
            // Scan one function body: the test callback, or a resolved helper whose
            // facts are attributed to the test's call site. `floating` means a
            // promise on the path from the test is neither awaited nor returned;
            // `returned` means the function's return value is consumed.
            // `targets` holds the names bound to the app fixture ('app') and to a
            // control a const took from app.getByTestId(...) ('control').
            function scanFunction(fn, roots, declarationsAt, ctx, targets = new Map()) {
              const expects = ctx.info?.expects || specExpects;
              const tests = ctx.info ? noBindings : specTests;
              let uncertain = false, terminated = false;
              const limit = (code, at) => {
                if (['unresolved-helper', 'conditional-flow', 'runtime-skip', 'nested-function', 'shadowed-binding', 'loop'].includes(code)) uncertain = true;
                limited(code, at, ctx.site, ctx.info);
              };
              const spend = () => { if (ctx.depth > 0 && ++budget.visits > inlineVisits) throw new Exhausted(); };
              // Conservatively exclude matcher facts if an imported binding is
              // redeclared in this function or an enclosing scope.
              const shadowed = new Set();
              const declare = child => {
                if (isDeclaration(child) && boundNames(child.name).some(name => expects.has(name) || tests.has(name))) {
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
              const at = child => ctx.site ? { ...location(child, ctx.info), site: ctx.site } : location(child);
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
                if (thisField(node)) return ctx.fields?.native.get(thisField(node));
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
              const browserValue = node => {
                node = bare(node);
                if (ts.isIdentifier(node)) {
                  const declaration = bindingOf(node);
                  // The browser fixture in a test has a destructured declaration.
                  if (declaration && ts.isParameter(declaration)) return fn.parameters.includes(declaration) && roots.has(node.text);
                  if (declaration && isConst(declaration) && declaration.initializer && declaration.end <= node.pos) return browserValue(declaration.initializer);
                  return false;
                }
                if (thisField(node)) return ctx.fields?.browser.has(thisField(node)) || false;
                return ts.isCallExpression(node) && !node.questionDotToken && ts.isPropertyAccessExpression(node.expression)
                  && !node.expression.questionDotToken && locatorMethods.has(node.expression.name.text) && browserValue(node.expression.expression);
              };
              const receiverOf = node => ts.isPropertyAccessExpression(node) && !node.questionDotToken
                && (ts.isCallExpression(node.parent) && node.parent.expression === node && !node.parent.questionDotToken);
              // A const instance is usable only through direct method calls.
              // An alias, escape, write, optional call or property read makes
              // its runtime class or method dispatch unknown.
              const instances = new Map(), references = new Map();
              if (hasRelativeImports) (function collect(node) {
                spend();
                if (ts.isIdentifier(node)) {
                  if (!references.has(node.text)) references.set(node.text, []);
                  references.get(node.text).push(node);
                }
                ts.forEachChild(node, collect);
              })(fn);
              const instanceOf = node => {
                if (instances.has(node)) return instances.get(node);
                instances.set(node, null);
                if (!ts.isNewExpression(node) || !ts.isIdentifier(node.expression) || !node.arguments
                  || node.arguments.some(ts.isSpreadElement)) return null;
                const declaration = lookup(node.expression.text, ctx.info);
                const target = declaration && exportOf(declaration, ctx.info);
                const model = target && ts.isClassDeclaration(target.value) && stableClassImport(declaration)
                  && (!target.value.name || stableClassImport(target.value)) && pageClass(target.value);
                if (!model) return null;
                const browser = new Set(), native = new Map();
                for (const [field, {index, locator}] of model.fields) {
                  const argument = node.arguments[index];
                  if (!argument) return null;
                  if (browserValue(argument)) browser.add(field);
                  else if (locator) return null;
                  else {
                    const kind = targetKind(argument);
                    if (kind) native.set(field, kind);
                  }
                }
                const value = { info: target.owner, methods: model.methods, fields: { browser, native } };
                instances.set(node, value);
                return value;
              };
              const methodOf = call => {
                const access = call.expression;
                if (!receiverOf(access)) return null;
                const receiver = bare(access.expression);
                let instance;
                if (receiver.kind === ts.SyntaxKind.ThisKeyword) instance = ctx.instance;
                else if (ts.isIdentifier(receiver)) {
                  const declaration = bindingOf(receiver);
                  if (!declaration || !isConst(declaration) || declaration.end > receiver.pos || !declaration.initializer
                    || !references.get(receiver.text)?.every(use => use === declaration.name || (receiverOf(use.parent) && use.parent.expression === use))) return null;
                  instance = instanceOf(bare(declaration.initializer));
                }
                const method = instance?.methods.get(access.name.text);
                return method ? { fn: method, info: instance.info, instance } : null;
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
              const method = node => ts.isCallExpression(node) && !node.questionDotToken && ts.isPropertyAccessExpression(node.expression)
                && !node.expression.questionDotToken ? node.expression.name.text : null;
              const dateKnown = !(ctx.info?.bindings || bindingsByName).has('Date');
              const isClock = node => dateKnown && method(node) === 'now' && node.arguments.length === 0
                && ts.isIdentifier(node.expression.expression) && node.expression.expression.text === 'Date';
              // Page reads that show the application has rendered something.
              const reads = { isVisible: 'state', isEnabled: 'state', isDisabled: 'state', isEditable: 'state', isChecked: 'state', isHidden: 'hidden',
                count: 'count', textContent: 'text', innerText: 'text', inputValue: 'text' };
              const readKind = node => {
                node = bare(node);
                const name = method(node);
                return name && Object.hasOwn(reads, name) && browserValue(node.expression.expression) ? reads[name] : null;
              };
              // Code that only reads: nothing in it can act on the page or wait
              // between an observation and what relies on it.
              const calling = new Set(['map', 'every', 'some', 'filter']);
              const pure = new Set([...calling, 'includes', 'startsWith', 'endsWith', 'trim', 'toLowerCase', 'toUpperCase']);
              const inert = (node, spent) => {
                spent();
                if (ts.isTaggedTemplateExpression(node) || ts.isNewExpression(node) || (ts.isAwaitExpression(node) && !ts.isCallExpression(bare(node.expression)))) return false;
                if (ts.isCallExpression(node) && !isClock(node) && !readKind(node) && !browserValue(node)) {
                  const access = node.expression;
                  // Removing a listener touches the test, not the page.
                  if (['off', 'removeListener'].includes(method(node)) && browserValue(access.expression)) return !node.arguments.some(argument => !inert(argument, spent));
                  if (!ts.isPropertyAccessExpression(access) || !(pure.has(access.name.text)
                    || (ts.isIdentifier(access.expression) && ((access.expression.text === 'Promise' && access.name.text === 'all') || access.expression.text === 'console')))) return false;
                  // A named callback runs code that is not read here.
                  if (calling.has(access.name.text) && node.arguments.some(argument => !isFunction(bare(argument)) && bare(argument).getText() !== 'Boolean')) return false;
                }
                return !ts.forEachChild(node, child => !inert(child, spent) || undefined);
              };
              // A polling loop repeats until something is observed or a deadline
              // passes. For a loop holding a fixed wait, returns the wait that is
              // its step and how the loop can end:
              //   'observed'  every exit but a throw follows a positive page read
              //   'timeout'   the deadline alone can end it without a throw
              //   'unproven'  neither could be established
              // or null when the loop is not provably a bounded poll, in which case
              // every wait in it stays an ordinary fixed wait. Everything here
              // answers "not proven" for syntax it does not know.
              const pollOf = loop => {
                let left = 100000;
                const tooLarge = {};
                const tick = () => { if (--left < 0 || --pollBudget.left < 0) throw tooLarge; };
                const quiet = node => inert(node, tick);
                const inLoop = node => contains(loop.statement, node);
                const isNested = node => ts.isFunctionLike(node) || ts.isClassLike(node);
                const literal = (node, kind) => bare(node)?.kind === kind;
                // The declaration a name has everywhere it can be read, or null
                // when it is written, ambiguous or not followed.
                const declarationOf = use => {
                  if (declared.has(use.text)) return bindingOf(use);
                  const outer = lookup(use.text, ctx.info);
                  return outer && isConst(outer) ? outer : null;
                };
                const isConstName = declaration => ts.isVariableDeclaration(declaration) && ts.isIdentifier(declaration.name)
                  && !!declaration.initializer && !!(declaration.parent.flags & ts.NodeFlags.Const);
                // What a name in a duration stands for: the expressions its value
                // can come from, each with the function and file to read it in.
                // Empty when source does not show the value, such as a fixture or
                // an import, and undefined when the name is written, or is a local
                // or an argument that cannot be followed.
                const here = { fn, args: ctx.args, info: ctx.info };
                const meaning = (use, scope) => {
                  const declaration = lexical(use, scope.info, tick);
                  if (!declaration) return declaration === null ? [] : undefined;
                  if (writesIn(use.getSourceFile()).get(use.text)?.some(write => lexical(write, scope.info, tick) === declaration)) return undefined;
                  const variable = ts.isVariableDeclaration(declaration);
                  if (!variable && !ts.isParameter(declaration)) return [];
                  const sources = [];
                  if (variable) {
                    const list = declaration.parent, loop = list.parent;
                    if (declaration.initializer && (list.flags & ts.NodeFlags.BlockScoped || ts.isSourceFile(visibleIn(declaration)))) sources.push({ node: declaration.initializer, scope });
                    else if (loop && ts.isForOfStatement(loop) && loop.initializer === list) sources.push({ node: loop.expression, scope });
                    else return undefined;
                  } else {
                    if (!scope.fn.parameters.includes(declaration)) return undefined;
                    const argument = scope.args?.get(declaration), given = argument && bare(argument.node);
                    if (argument === null) return undefined;
                    const omitted = !given || (ts.isIdentifier(given) && given.text === 'undefined');
                    if (!omitted) sources.push(argument);
                    // The default also applies when the argument may be undefined.
                    if (declaration.initializer && (omitted || evaluate(argument.node, argument.scope) === null)) sources.push({ node: declaration.initializer, scope });
                    if (!sources.length && scope.args) return undefined;
                  }
                  // Defaults inside a destructuring pattern.
                  (function defaults(name) {
                    tick();
                    if (!ts.isIdentifier(name)) for (const element of name.elements) if (ts.isBindingElement(element) && boundNames(element.name).includes(use.text)) {
                      if (element.initializer) sources.push({ node: element.initializer, scope });
                      defaults(element.name);
                    }
                  })(declaration.name);
                  return sources;
                };
                const endless = new Set(['Infinity', 'NaN', 'POSITIVE_INFINITY', 'NEGATIVE_INFINITY', 'MAX_VALUE', 'MAX_SAFE_INTEGER']);
                const arithmetic = { [ts.SyntaxKind.PlusToken]: (a, b) => a + b, [ts.SyntaxKind.MinusToken]: (a, b) => a - b, [ts.SyntaxKind.AsteriskToken]: (a, b) => a * b,
                  [ts.SyntaxKind.SlashToken]: (a, b) => a / b, [ts.SyntaxKind.PercentToken]: (a, b) => a % b, [ts.SyntaxKind.AsteriskAsteriskToken]: (a, b) => a ** b };
                // The number an expression is, as far as source shows it, or null.
                const evaluate = (node, scope = here) => {
                  tick();
                  node = bare(node);
                  if (ts.isNumericLiteral(node)) return Number(node.text);
                  if (ts.isPropertyAccessExpression(node)) return endless.has(node.name.text) ? NaN : null;
                  if (ts.isIdentifier(node)) {
                    if (endless.has(node.text)) return NaN;
                    const sources = meaning(node, scope);
                    return sources?.length === 1 ? evaluate(sources[0].node, sources[0].scope) : null;
                  }
                  if (ts.isPrefixUnaryExpression(node)) {
                    const value = [ts.SyntaxKind.MinusToken, ts.SyntaxKind.PlusToken].includes(node.operator) ? evaluate(node.operand, scope) : null;
                    return value !== null && node.operator === ts.SyntaxKind.MinusToken ? -value : value;
                  }
                  if (ts.isBinaryExpression(node) && Object.hasOwn(arithmetic, node.operatorToken.kind)) {
                    const left = evaluate(node.left, scope), right = evaluate(node.right, scope);
                    if (right === 0 && [ts.SyntaxKind.SlashToken, ts.SyntaxKind.PercentToken].includes(node.operatorToken.kind)) return NaN;
                    return left === null || right === null ? null : arithmetic[node.operatorToken.kind](left, right);
                  }
                  if (method(node) && ts.isIdentifier(node.expression.expression) && node.expression.expression.text === 'Math' && method(node) !== 'random'
                    && Object.hasOwn(Math, method(node)) && typeof Math[method(node)] === 'function') {
                    const values = node.arguments.map(argument => evaluate(argument, scope));
                    return values.includes(null) ? null : Math[method(node)](...values);
                  }
                  return null;
                };
                // Whether nothing in a duration is known to be infinite, not a
                // number or longer than a timer can wait, and no name in it is
                // written. A value source does not show, such as an option, passes.
                const finite = (node, scope = here, seen = new Set()) => {
                  tick();
                  if (ts.isFunctionLike(node)) return true;
                  const value = evaluate(node, scope);
                  if (value !== null && !(Math.abs(value) < 2 ** 31)) return false;
                  if (ts.isStringLiteralLike(node) && Math.abs(Number(node.text)) === Infinity) return false;
                  if (ts.isIdentifier(node) && !((ts.isPropertyAccessExpression(node.parent) || ts.isPropertyAssignment(node.parent)) && node.parent.name === node)) {
                    const sources = meaning(node, scope);
                    if (!sources || sources.some(source => !seen.has(source.node) && !finite(source.node, source.scope, seen.add(source.node)))) return false;
                  }
                  return !ts.forEachChild(node, child => !finite(child, scope, seen) || undefined);
                };
                // The known lengths of the deadlines read in this loop.
                const lengths = new Set();
                const duration = node => {
                  const value = evaluate(node);
                  if (value !== null) lengths.add(value);
                  return finite(node) && (value === null || value > 0);
                };
                // A duration that no iteration can change.
                const unchanged = node => {
                  tick();
                  node = bare(node);
                  if (ts.isNumericLiteral(node)) return true;
                  if (ts.isBinaryExpression(node)) return Object.hasOwn(arithmetic, node.operatorToken.kind) && unchanged(node.left) && unchanged(node.right);
                  const declaration = ts.isIdentifier(node) && declarationOf(node);
                  return !!declaration && !inLoop(declaration);
                };
                const fixed = node => unchanged(node) && duration(node);
                // The clock read again in this iteration, directly or by a const.
                const isNow = node => {
                  tick();
                  node = bare(node);
                  if (isClock(node)) return true;
                  const declaration = ts.isIdentifier(node) && declarationOf(node);
                  return !!declaration && isConstName(declaration) && inLoop(declaration) && isClock(bare(declaration.initializer));
                };
                // The clock read once, before the loop.
                const isStart = node => {
                  node = bare(node);
                  const declaration = ts.isIdentifier(node) && declarationOf(node);
                  return !!declaration && ts.isVariableDeclaration(declaration) && !inLoop(declaration) && !!declaration.initializer && isClock(bare(declaration.initializer));
                };
                // A point in time set before the loop: start + ms.
                const isBound = node => {
                  tick();
                  node = bare(node);
                  const sum = (value, clock, length) => ts.isBinaryExpression(value) && value.operatorToken.kind === ts.SyntaxKind.PlusToken
                    && ((clock(bare(value.left)) && length(value.right)) || (clock(bare(value.right)) && length(value.left)));
                  if (sum(node, isStart, fixed)) return true;
                  const declaration = ts.isIdentifier(node) && declarationOf(node);
                  return !!declaration && ts.isVariableDeclaration(declaration) && !inLoop(declaration) && !!declaration.initializer
                    && sum(bare(declaration.initializer), value => isClock(value) || isStart(value), duration);
                };
                const isElapsed = node => {
                  node = bare(node);
                  return ts.isBinaryExpression(node) && node.operatorToken.kind === ts.SyntaxKind.MinusToken && isNow(node.left) && isStart(node.right);
                };
                const comparisons = { [ts.SyntaxKind.LessThanToken]: '<', [ts.SyntaxKind.LessThanEqualsToken]: '<=', [ts.SyntaxKind.GreaterThanToken]: '>',
                  [ts.SyntaxKind.GreaterThanEqualsToken]: '>=', [ts.SyntaxKind.EqualsEqualsToken]: '=', [ts.SyntaxKind.EqualsEqualsEqualsToken]: '=',
                  [ts.SyntaxKind.ExclamationEqualsToken]: '!', [ts.SyntaxKind.ExclamationEqualsEqualsToken]: '!' };
                const mirrored = { '<': '>', '<=': '>=', '>': '<', '>=': '<=', '=': '=', '!': '!' };
                // 'late' for a comparison true once the deadline has passed,
                // 'early' for one true until then, else null.
                const deadline = node => {
                  const op = ts.isBinaryExpression(node) && comparisons[node.operatorToken.kind];
                  if (!op || op === '=' || op === '!') return null;
                  const timed = (time, limit) => (isNow(time) && isBound(limit)) || (isElapsed(time) && fixed(limit));
                  const after = timed(node.left, node.right) ? op : timed(node.right, node.left) ? mirrored[op] : null;
                  return after && (after[0] === '>' ? 'late' : 'early');
                };
                // A const read in the iteration that declared it.
                const local = node => {
                  const declaration = ts.isIdentifier(node) && bindingOf(node);
                  return declaration && isConstName(declaration) && inLoop(declaration) && declaration.end <= node.pos ? declaration : null;
                };
                // Whether an expression has this truth value whenever `known`
                // says so of enough of its operands.
                const follows = (node, value, known) => {
                  tick();
                  node = bare(node);
                  const direct = known(node, value);
                  if (direct) return true;
                  if (ts.isPrefixUnaryExpression(node) && node.operator === ts.SyntaxKind.ExclamationToken) return follows(node.operand, !value, known);
                  return false;
                };
                const logical = node => ts.isBinaryExpression(node) && (node.operatorToken.kind === ts.SyntaxKind.AmpersandAmpersandToken ? 'and'
                  : node.operatorToken.kind === ts.SyntaxKind.BarBarToken ? 'or' : null);
                // `holds` for enough operands of && or || to decide its value.
                const decides = (node, value, holds) => (logical(node) === 'or') === value ? holds(node.left) || holds(node.right) : holds(node.left) && holds(node.right);
                // The truth value of a literal, or of a const that is one.
                const constant = node => {
                  node = bare(node);
                  const declaration = ts.isIdentifier(node) && declarationOf(node);
                  if (declaration && isConstName(declaration)) node = bare(declaration.initializer);
                  if (ts.isNumericLiteral(node)) return Number(node.text) !== 0;
                  if (ts.isStringLiteralLike(node)) return node.text !== '';
                  return node.kind === ts.SyntaxKind.TrueKeyword ? true
                    : node.kind === ts.SyntaxKind.FalseKeyword || node.kind === ts.SyntaxKind.NullKeyword ? false : null;
                };
                // Whether an expression is known to have this value once the
                // deadline has passed, or, with a list of facts, before that and
                // after the branches those facts were taken from.
                const forced = (node, value, facts = null) => follows(node, value, (part, wanted) => {
                  const kind = deadline(part);
                  if (kind) return ((kind === 'late') === !facts) === wanted;
                  if (constant(part) !== null) return constant(part) === wanted;
                  if (local(part) && forced(local(part).initializer, wanted, facts)) return true;
                  if (logical(part) && decides(part, wanted, operand => forced(operand, wanted, facts))) return true;
                  return !!facts?.length && decided(part, facts) === wanted;
                });

                // A const of this iteration whose value still holds at `use`: only
                // reads run between its declaration and the statement using it.
                const fresh = use => {
                  const declaration = local(use);
                  if (!declaration || !ts.isVariableStatement(declaration.parent.parent)) return null;
                  const statement = declaration.parent.parent, block = statement.parent;
                  let user = use;
                  while (user && user.parent !== block) user = user.parent;
                  if (!user || !ts.isBlock(block) || !(ts.isVariableStatement(user) || (ts.isIfStatement(user) && contains(user.expression, use)))) return null;
                  const between = block.statements.slice(block.statements.indexOf(statement), block.statements.indexOf(user));
                  return between.every(quiet) ? declaration.initializer : null;
                };
                const valueKind = (node, bound) => {
                  tick();
                  node = bare(node);
                  if (ts.isAwaitExpression(node)) return readKind(node.expression);
                  if (!ts.isIdentifier(node)) return null;
                  const declaration = bindingOf(node);
                  if (bound.has(declaration)) return bound.get(declaration);
                  const initializer = fresh(node);
                  return initializer ? valueKind(initializer, bound) : null;
                };
                // A list with an element, so that a check of every element checks
                // something: a literal, or a const or argument that is one and is
                // only read here.
                const hasElement = node => {
                  tick();
                  node = bare(node);
                  if (ts.isArrayLiteralExpression(node)) return node.elements.some(element => !ts.isSpreadElement(element) && !ts.isOmittedExpression(element));
                  const declaration = ts.isIdentifier(node) && bindingOf(node);
                  if (!declaration || !ts.isIdentifier(declaration.name)) return false;
                  const value = isParameterOf(declaration) ? ctx.args?.get(declaration)?.node : isConstName(declaration) ? declaration.initializer : null;
                  if (!value || !ts.isArrayLiteralExpression(bare(value))) return false;
                  const onlyRead = part => {
                    tick();
                    if (ts.isIdentifier(part) && part.text === node.text && part !== declaration.name
                      && !(ts.isPropertyAccessExpression(part.parent) && (part.parent.name === part || ['map', 'length', 'includes', 'join'].includes(part.parent.name.text)))) return false;
                    return !ts.forEachChild(part, child => !onlyRead(child) || undefined);
                  };
                  return onlyRead(fn) && hasElement(value);
                };
                const isParameterOf = declaration => ts.isParameter(declaration) && fn.parameters.includes(declaration);
                const callback = node => {
                  node = node && bare(node);
                  return node && ts.isArrowFunction(node) && !ts.isBlock(node.body) && node.parameters.length === 1
                    && ts.isIdentifier(node.parameters[0].name) && !node.parameters[0].initializer && !node.parameters[0].dotDotDotToken ? node : null;
                };
                // await Promise.all(list.map(item => <page read>)), or a const of it.
                const readsOf = node => {
                  tick();
                  node = bare(node);
                  if (ts.isIdentifier(node)) return fresh(node) ? readsOf(fresh(node)) : null;
                  const all = ts.isAwaitExpression(node) && bare(node.expression);
                  if (!all || method(all) !== 'all' || !ts.isIdentifier(all.expression.expression) || all.expression.expression.text !== 'Promise' || all.arguments.length !== 1) return null;
                  const map = bare(all.arguments[0]);
                  const each = method(map) === 'map' && map.arguments.length === 1 && callback(map.arguments[0]);
                  if (!each) return null;
                  const body = bare(each.body), kind = readKind(ts.isAwaitExpression(body) ? body.expression : body);
                  return kind && { kind, list: map.expression.expression };
                };
                const holds = { '>': n => n >= 0, '>=': n => n >= 1, '=': n => n >= 1, '!': n => n === 0 };
                const negated = { '<': '>=', '<=': '>', '>': '<=', '>=': '<', '=': '!', '!': '=' };
                const nonEmptyText = node => !!node && ts.isStringLiteralLike(bare(node)) && bare(node).text.trim() !== '';
                // Whether the expression having this truth value means that a page
                // read found something. A read that found nothing, such as a zero
                // count, is also what a slow application gives.
                const observed = (node, value, bound = new Map()) => follows(node, value, (part, wanted) => {
                  const kind = valueKind(part, bound);
                  if (kind) return kind === 'hidden' ? !wanted : wanted;
                  if (fresh(part)) return observed(fresh(part), wanted, bound);
                  if (ts.isBinaryExpression(part)) {
                    const and = part.operatorToken.kind === ts.SyntaxKind.AmpersandAmpersandToken, or = part.operatorToken.kind === ts.SyntaxKind.BarBarToken;
                    if (and || or) return and === wanted ? observed(part.left, wanted, bound) || observed(part.right, wanted, bound)
                      : observed(part.left, wanted, bound) && observed(part.right, wanted, bound);
                    let op = comparisons[part.operatorToken.kind], subject = part.left, against = bare(part.right);
                    if (!op) return false;
                    if (!valueKind(subject, bound)) { subject = part.right; against = bare(part.left); op = mirrored[op]; }
                    if (!wanted) op = negated[op];
                    const compared = valueKind(subject, bound);
                    if (compared === 'count') return ts.isNumericLiteral(against) && !!holds[op]?.(Number(against.text));
                    if (compared === 'text') return op === '=' && nonEmptyText(against);
                    if (!compared || !['=', '!'].includes(op)) return false;
                    const flag = literal(against, ts.SyntaxKind.TrueKeyword) ? true : literal(against, ts.SyntaxKind.FalseKeyword) ? false : null;
                    return flag !== null && ((op === '=') === flag) === (compared !== 'hidden');
                  }
                  if (!ts.isCallExpression(part) || !ts.isPropertyAccessExpression(part.expression) || part.arguments.length !== 1) return false;
                  const name = part.expression.name.text, receiver = part.expression.expression, [argument] = part.arguments;
                  if (['includes', 'startsWith', 'endsWith'].includes(name)) return wanted && valueKind(receiver, bound) === 'text' && nonEmptyText(argument);
                  if (!['every', 'some'].includes(name) || (name === 'every' && !wanted)) return false;
                  const results = readsOf(receiver), test = callback(argument);
                  if (!results || (name === 'some') !== wanted && !hasElement(results.list)) return false;
                  if (!test) return wanted && results.kind !== 'hidden' && ts.isIdentifier(bare(argument)) && bare(argument).text === 'Boolean';
                  return observed(test.body, wanted, new Map([...bound, [test.parameters[0], results.kind]]));
                });

                // A condition as a test of one subject, so that two conditions on
                // the same subject can be compared: `n > 0` and `n === 0`, or
                // isVisible() and isHidden(). Consts are replaced by what they hold,
                // and a subject read twice is taken not to change in between.
                const opposite = { isHidden: 'isVisible', isDisabled: 'isEnabled' };
                const spell = node => {
                  tick();
                  const declaration = ts.isIdentifier(node) && !(ts.isPropertyAccessExpression(node.parent) && node.parent.name === node) && bindingOf(node);
                  if (declaration && isConstName(declaration) && declaration.end <= node.pos && (inLoop(declaration) || browserValue(node))) return spell(bare(declaration.initializer));
                  const parts = node.getChildren();
                  return parts.length ? parts.map(spell).join(' ') : node.getText();
                };
                const compare = { '<': (a, b) => a < b, '<=': (a, b) => a <= b, '>': (a, b) => a > b, '>=': (a, b) => a >= b, '=': (a, b) => a === b, '!': (a, b) => a !== b };
                const condition = node => {
                  const valueOf = part => {
                    part = bare(part);
                    if (ts.isNumericLiteral(part)) return Number(part.text);
                    return ts.isStringLiteralLike(part) ? part.text : part.kind === ts.SyntaxKind.TrueKeyword ? true : part.kind === ts.SyntaxKind.FalseKeyword ? false : undefined;
                  };
                  let subject = node, test = value => !!value, samples = [0, 1, '', 'x', true, false];
                  let op = ts.isBinaryExpression(node) && comparisons[node.operatorToken.kind];
                  if (op) {
                    let against = valueOf(node.right), side = node.left;
                    if (against === undefined) { against = valueOf(node.left); side = node.right; op = mirrored[op]; }
                    if (against !== undefined) {
                      subject = side;
                      test = value => compare[op](value, against);
                      samples = typeof against === 'number' ? [against - 1, against, against + 1] : typeof against === 'string' ? [against, against + 'x', ''] : [true, false];
                    }
                  }
                  subject = bare(subject);
                  while (local(subject)) subject = bare(local(subject).initializer);
                  const read = ts.isAwaitExpression(subject) ? bare(subject.expression) : subject, name = method(read), kind = name && readKind(read);
                  if (name && Object.hasOwn(opposite, name)) {
                    const inner = test;
                    test = value => inner(!value);
                  }
                  const allowed = ['state', 'hidden'].includes(kind) ? value => typeof value === 'boolean'
                    : kind === 'count' || (ts.isPropertyAccessExpression(subject) && subject.name.text === 'length') ? value => typeof value === 'number' && value >= 0 : () => true;
                  return { key: name ? [spell(read.expression.expression), opposite[name] || name, ...read.arguments.map(spell)].join(' ') : spell(subject), test, samples, allowed };
                };
                // One spelling for an expression having a value and for its
                // complement not having it, across !, &&, ||, every and some.
                const shape = (node, value) => {
                  tick();
                  node = bare(node);
                  if (local(node)) return shape(local(node).initializer, value);
                  if (ts.isPrefixUnaryExpression(node) && node.operator === ts.SyntaxKind.ExclamationToken) return shape(node.operand, !value);
                  if (logical(node)) return `(${(logical(node) === 'and') === value ? 'and' : 'or'} ${shape(node.left, value)} ${shape(node.right, value)})`;
                  const each = ['every', 'some'].includes(method(node)) && node.arguments.length === 1 && callback(node.arguments[0]);
                  if (each) {
                    const body = shape(each.body, value).split(' ').map(word => word === each.parameters[0].name.text ? '$' : word).join(' ');
                    return `(${(method(node) === 'every') === value ? 'every' : 'some'} ${spell(bare(node.expression.expression))} : ${body})`;
                  }
                  const op = ts.isBinaryExpression(node) && comparisons[node.operatorToken.kind];
                  return op ? `[ ${spell(node.left)} ${value ? op : negated[op]} ${spell(node.right)} ]` : `[ ${value ? '' : 'not '}${spell(node)} ]`;
                };
                // The value the facts leave a condition, or null for either.
                const decided = (node, facts) => {
                  for (const value of [true, false]) if (facts.some(fact => fact.shape === shape(node, value))) return value;
                  const asked = condition(node), related = facts.filter(fact => fact.key === asked.key);
                  if (!related.length) return null;
                  const left = [asked, ...related].flatMap(fact => fact.samples).filter(value => asked.allowed(value) && related.every(fact => fact.test(value) === fact.value));
                  const values = new Set(left.map(asked.test));
                  return values.size === 1 ? [...values][0] : null;
                };
                // The facts, and what an expression having this value adds.
                const assume = (node, value, facts) => {
                  tick();
                  node = bare(node);
                  if (ts.isPrefixUnaryExpression(node) && node.operator === ts.SyntaxKind.ExclamationToken) return assume(node.operand, !value, facts);
                  if (logical(node) && (logical(node) === 'and') === value) return assume(node.right, value, assume(node.left, value, facts));
                  if (local(node) && logical(bare(local(node).initializer))) return assume(local(node).initializer, value, facts);
                  return deadline(node) || constant(node) !== null ? facts : [...facts, { ...condition(node), value, shape: shape(node, value) }];
                };

                // Every way out of the loop other than its own condition, the
                // continues that start its next iteration, and the statements inside
                // it that another break or continue goes to the end of.
                const exits = new Set(), repeats = new Set(), landed = new Set();
                const targetOf = jump => {
                  if (jump.label) {
                    let target = jump.parent;
                    while (target && !(ts.isLabeledStatement(target) && target.label.text === jump.label.text)) target = target.parent;
                    while (target && ts.isLabeledStatement(target)) target = target.statement;
                    return target;
                  }
                  let target = jump.parent;
                  while (!ts.isIterationStatement(target, false) && !(ts.isBreakStatement(jump) && ts.isSwitchStatement(target))) target = target.parent;
                  return target;
                };
                const waits = [];
                const collect = (node, inner) => {
                  tick();
                  if (isNested(node)) return;
                  if (ts.isReturnStatement(node) || ts.isThrowStatement(node)) exits.add(node);
                  else if (ts.isBreakStatement(node) || ts.isContinueStatement(node)) {
                    const target = targetOf(node);
                    if (target === loop && ts.isContinueStatement(node)) repeats.add(node);
                    else if (!target || contains(target, loop)) exits.add(node);
                    else landed.add(target);
                  }
                  if (!inner && ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression) && node.expression.name.text === 'waitForTimeout'
                    && ts.isAwaitExpression(node.parent) && ts.isExpressionStatement(node.parent.parent)) waits.push(node);
                  ts.forEachChild(node, child => collect(child, inner || ts.isIterationStatement(node, false)));
                };
                // Where running a statement can lead inside the loop: `next` holds
                // the facts after it, or null when it cannot complete, and `again`
                // those at each continue of the loop. With null facts the deadline has
                // passed and nothing else is known.
                const nowhere = { next: null, again: [] }, passed = [];
                const known = (node, value, facts) => facts && assume(node, value, facts);
                const both = (a, b, facts) => ({ next: a.next && b.next ? facts || passed : a.next || b.next, again: [...a.again, ...b.again] });
                const sequence = (statements, facts) => {
                  let next = facts || passed;
                  const again = [];
                  for (const statement of statements) {
                    const result = flow(statement, facts && next);
                    again.push(...result.again);
                    next = result.next;
                    if (!next) break;
                  }
                  return { next, again };
                };
                const flow = (statement, facts) => {
                  tick();
                  const result = inside(statement, facts);
                  return landed.has(statement) && !result.next ? { ...result, next: passed } : result;
                };
                const inside = (statement, facts) => {
                  const on = { next: facts || passed, again: [] };
                  if (repeats.has(statement)) return { next: null, again: [facts || passed] };
                  if (exits.has(statement) || ts.isBreakStatement(statement) || ts.isContinueStatement(statement)) return nowhere;
                  if (ts.isBlock(statement)) return sequence(statement.statements, facts);
                  if (ts.isLabeledStatement(statement)) return flow(statement.statement, facts);
                  if (ts.isIfStatement(statement)) {
                    const branch = value => {
                      if (forced(statement.expression, !value, facts)) return nowhere;
                      const then = known(statement.expression, value, facts), part = value ? statement.thenStatement : statement.elseStatement;
                      return part ? flow(part, then) : { next: then || passed, again: [] };
                    };
                    return both(branch(true), branch(false), facts);
                  }
                  if (ts.isTryStatement(statement)) {
                    const fails = statement.catchClause && (!facts || mayRun(statement.tryBlock) || rethrows(statement.tryBlock));
                    const result = both(flow(statement.tryBlock, facts), fails ? flow(statement.catchClause.block, facts) : nowhere, facts);
                    return statement.finallyBlock ? finish(statement.finallyBlock, result, facts) : result;
                  }
                  if (ts.isSwitchStatement(statement)) {
                    const results = statement.caseBlock.clauses.map(clause => sequence(clause.statements, facts));
                    const cases = statement.caseBlock.clauses.map(clause => ts.isDefaultClause(clause) ? 'default' : bare(clause.expression).kind);
                    const every = cases.includes('default') || (cases.includes(ts.SyntaxKind.TrueKeyword) && cases.includes(ts.SyntaxKind.FalseKeyword));
                    const open = !every || results.at(-1).next;
                    return { next: open ? facts || passed : null, again: results.flatMap(result => result.again) };
                  }
                  if (ts.isIterationStatement(statement, false)) {
                    const body = flow(statement.statement, facts);
                    const test = ts.isForStatement(statement) ? statement.condition : ts.isWhileStatement(statement) || ts.isDoStatement(statement) ? statement.expression : null;
                    const endlessly = !ts.isForOfStatement(statement) && !ts.isForInStatement(statement) && (!test || constant(test) === true);
                    return { next: endlessly || (ts.isDoStatement(statement) && !body.next && !landed.has(statement)) ? null : facts || passed, again: body.again };
                  }
                  return on;
                };
                // A finally block that cannot complete replaces how the try ended.
                const finish = (block, result, facts) => {
                  const last = flow(block, facts);
                  return last.next ? { next: result.next, again: [...result.again, ...last.again] } : last;
                };
                // The same, for the paths through one wait before the deadline.
                const through = (statement, goal, facts) => {
                  tick();
                  if (statement === goal) return { next: facts, again: [] };
                  if (ts.isLabeledStatement(statement)) return through(statement.statement, goal, facts);
                  if (ts.isBlock(statement)) {
                    const index = statement.statements.findIndex(part => contains(part, goal));
                    const first = sequence(statement.statements.slice(0, index), facts);
                    const middle = first.next ? through(statement.statements[index], goal, first.next) : nowhere;
                    if (!middle.next) return middle;
                    const last = sequence(statement.statements.slice(index + 1), middle.next);
                    return { next: last.next, again: [...middle.again, ...last.again] };
                  }
                  if (ts.isIfStatement(statement)) {
                    const value = contains(statement.thenStatement, goal);
                    return forced(statement.expression, !value, facts) ? nowhere
                      : through(value ? statement.thenStatement : statement.elseStatement, goal, assume(statement.expression, value, facts));
                  }
                  if (ts.isTryStatement(statement)) {
                    const block = [statement.tryBlock, statement.catchClause?.block, statement.finallyBlock].find(part => part && contains(part, goal));
                    const result = through(block, goal, facts);
                    return statement.finallyBlock && block !== statement.finallyBlock ? finish(statement.finallyBlock, result, facts) : result;
                  }
                  return nowhere;
                };
                // Whether something other than time can change the expression: a
                // call, or a name a call result or a nested function assigns.
                const assigned = (name, node, inNested) => {
                  tick();
                  if (isNested(node) && node !== fn) inNested = true;
                  const names = target => (target = bare(target), ts.isIdentifier(target) && target.text === name);
                  if (ts.isBinaryExpression(node) && node.operatorToken.kind >= ts.SyntaxKind.FirstAssignment && node.operatorToken.kind <= ts.SyntaxKind.LastAssignment
                    && names(node.left) && (inNested || (inLoop(node) && changes(node.right)))) return true;
                  if ((ts.isPrefixUnaryExpression(node) || ts.isPostfixUnaryExpression(node)) && inNested
                    && [ts.SyntaxKind.PlusPlusToken, ts.SyntaxKind.MinusMinusToken].includes(node.operator) && names(node.operand)) return true;
                  return !!ts.forEachChild(node, child => assigned(name, child, inNested) || undefined);
                };
                const usedInNested = (name, node, inNested) => {
                  tick();
                  if (isNested(node) && node !== fn) inNested = true;
                  if (inNested && ts.isIdentifier(node) && node.text === name) return true;
                  return !!ts.forEachChild(node, child => usedInNested(name, child, inNested) || undefined);
                };
                const changes = node => {
                  tick();
                  if (deadline(node) || isClock(node)) return false;
                  if (ts.isCallExpression(node)) {
                    const access = node.expression;
                    if (!(ts.isPropertyAccessExpression(access) && ts.isIdentifier(access.expression) && ['Math', 'Number', 'Date'].includes(access.expression.text))) return true;
                  }
                  if (ts.isPropertyAccessExpression(node) || ts.isElementAccessExpression(node)) {
                    // State an event handler can change, such as responses.length.
                    let owner = node;
                    while (ts.isPropertyAccessExpression(owner) || ts.isElementAccessExpression(owner)) owner = bare(owner.expression);
                    return ts.isIdentifier(owner) && declared.get(owner.text)?.length === 1 && usedInNested(owner.text, fn, false);
                  }
                  if (ts.isIdentifier(node)) {
                    if (local(node)) return changes(local(node).initializer);
                    return written.has(node.text) && declared.get(node.text)?.length === 1 && assigned(node.text, fn, false);
                  }
                  return !!ts.forEachChild(node, child => changes(child) || undefined);
                };
                // The branches of the loop body an exit is under, innermost first.
                const guards = exit => {
                  const found = [];
                  for (let part = exit; part !== loop.statement; part = part.parent) {
                    const parent = part.parent;
                    if (ts.isIfStatement(parent) && part !== parent.expression) found.push({ expression: parent.expression, value: part === parent.thenStatement, branch: part });
                  }
                  return found;
                };
                // A finally block inside the loop runs after the exit is taken and
                // before anything else, so it can undo what the exit relied on.
                const settles = exit => {
                  for (let part = exit; part !== loop.statement; part = part.parent) {
                    const { finallyBlock } = part.parent;
                    if (ts.isTryStatement(part.parent) && finallyBlock && finallyBlock !== part && !quiet(finallyBlock)) return false;
                  }
                  return true;
                };
                // An exit reached only if an awaited step before it did not fail, or
                // for some values of a switch on something that can change.
                const attempted = exit => {
                  for (let part = exit; part !== loop.statement; part = part.parent) {
                    if (ts.isSwitchStatement(part.parent) && changes(part.parent.expression)) return true;
                    if (ts.isTryStatement(part.parent) && part.parent.tryBlock === part && part.parent.catchClause && changes(part)) return true;
                  }
                  return false;
                };
                // Whether something other than the deadline that no iteration changes,
                // such as an attempt count or an option, can alone give this value.
                const pinned = (node, value) => follows(node, value, (part, wanted) => {
                  if (deadline(part) || (ts.isPrefixUnaryExpression(part) && part.operator === ts.SyntaxKind.ExclamationToken)) return false;
                  if (constant(part) !== null) return constant(part) === wanted;
                  if (local(part)) return pinned(local(part).initializer, wanted);
                  return logical(part) ? decides(part, wanted, operand => pinned(operand, wanted)) : !changes(part);
                });

                try {
                  if (ts.isForOfStatement(loop) || ts.isForInStatement(loop)) return null;
                  collect(loop.statement, false);
                  const guard = ts.isForStatement(loop) ? loop.condition : loop.expression;
                  // The deadline ends the loop: once it has passed, the condition
                  // fails or no path through the body reaches another iteration.
                  const cut = flow(loop.statement, null);
                  if (!(guard && forced(guard, false)) && (cut.next || cut.again.length)) return null;
                  // Nothing else is known to: each other way out depends on something
                  // that can change, and before the deadline a path leads from the
                  // wait to another iteration. The step is the last such wait.
                  if (guard && pinned(guard, false)) return null;
                  if ([...exits].some(exit => !attempted(exit) && guards(exit).every(({ expression, value }) => pinned(expression, value)))) return null;
                  const start = guard && !ts.isDoStatement(loop) ? assume(guard, true, []) : [];
                  const step = waits.filter(wait => {
                    const { next, again } = through(loop.statement, wait.parent.parent, start);
                    return [next, ...again].some(facts => facts && !(guard && forced(guard, false, facts)));
                  }).pop();
                  if (!step) return null;
                  // A wait as long as the deadline leaves no time for another.
                  const delay = step.arguments[0] ? evaluate(step.arguments[0]) : null;
                  if (delay !== null && [...lengths].some(length => !(delay < length))) return null;
                  if (!(guard && changes(guard)) && ![...exits].some(exit => guards(exit).some(({ expression }) => changes(expression)) || attempted(exit))) return null;

                  const outcomes = [];
                  if (guard && constant(guard) !== true) {
                    outcomes.push(observed(guard, false) && quiet(guard) ? 'observed' : forced(guard, false) ? 'timeout' : 'unproven');
                  }
                  for (const exit of exits) {
                    if (ts.isThrowStatement(exit)) continue;
                    const under = guards(exit);
                    outcomes.push(settles(exit) && under.some(({ expression, value, branch }) => observed(expression, value) && quiet(expression) && quiet(branch)) ? 'observed'
                      : under.some(({ expression, value }) => forced(expression, value)) ? 'timeout' : 'unproven');
                  }
                  // A failure caught around the loop goes on without what the loop
                  // was waiting for; so may a caller, or a nested function.
                  let guarded = ctx.guarded || !!nested;
                  for (let part = loop; part !== fn && !isNested(part); part = part.parent) {
                    if (ts.isTryStatement(part.parent) && part.parent.tryBlock === part && skipsInTry(part.parent)) guarded = true;
                  }
                  const names = new Set();
                  (function name(node) { tick(); if (ts.isIdentifier(node)) names.add(node.text); ts.forEachChild(node, name); })(loop);
                  return { step, names, end: outcomes.includes('timeout') ? 'timeout' : guarded || outcomes.includes('unproven') ? 'unproven' : 'observed' };
                } catch (error) {
                  if (error !== tooLarge && !(error instanceof RangeError)) throw error;
                  return null;
                }
              };
              const mentions = (node, names) => (ts.isIdentifier(node) && names.has(node.text)) || !!ts.forEachChild(node, child => mentions(child, names) || undefined);
              // Whether code after the call can run although it failed: the promise is
              // not awaited or returned directly, or a try around it ends early.
              const continues = call => {
                const outer = unparen(call).parent;
                if (!ts.isAwaitExpression(outer) && !ts.isReturnStatement(outer) && outer !== fn) return true;
                for (let part = call; part !== fn && !ts.isFunctionLike(part); part = part.parent) {
                  if (ts.isTryStatement(part.parent) && part.parent.tryBlock === part && skipsInTry(part.parent)) return true;
                }
                return false;
              };
              // The outermost nested function being scanned, if any.
              let nested = null, hasExit = false;
              const steps = new Set();
              const browserSide = child => ts.isCallExpression(child.parent) && child.parent.arguments.includes(child)
                && ts.isPropertyAccessExpression(child.parent.expression) && browserMethods.has(child.parent.expression.name.text)
                && (roots.has(root(child.parent.expression)) || browserValue(child.parent.expression.expression));
              // A caught assertion is a conditional probe: it cannot fail the
              // test, so it is no completion signal after a fixed wait.
              const assertion = (child, outcomes, unawaited, isAbsence, matcher, isCaught) => {
                record();
                const evidence = { ...at(child), outcomes, unawaited, absence: isAbsence, afterWait: ['sleep', 'step', 'timeout'].includes(order.waited), caught: isCaught, matcher };
                fact.assertions.push(evidence);
                if (!nested && !terminated && !isCaught) {
                  const anchor = ctx.depth === 0 ? child : ctx.anchor;
                  if (anchor) assertionAnchors.set(evidence, anchor);
                }
                if (isAbsence && !isCaught && order.waited === 'unproven') limit('poll-exit', child);
                if (!isCaught) {
                  order.waited = false;
                  order.observed = null;
                }
              };
              // Cross-file facts require a direct, unconditional call. Stops
              // and unknown calls seen earlier make later external credit unsafe.
              const straightCall = call => {
                let cursor = call;
                while (ts.isParenthesizedExpression(cursor.parent) || ts.isAwaitExpression(cursor.parent)) cursor = cursor.parent;
                if (cursor === fn.body) return true;
                let statement = cursor.parent;
                if (!(ts.isExpressionStatement(statement) || ts.isReturnStatement(statement))) return false;
                while (ts.isBlock(statement.parent) && statement.parent !== fn.body) statement = statement.parent;
                return statement.parent === fn.body;
              };
              function scan(child) {
                spend();
                if (ctx.depth === 0 && !nested && (ts.isReturnStatement(child) || ts.isBreakStatement(child))) hasExit = true;
                let scannedArguments = false;
                if (!nested && hasRelativeImports && (ts.isThrowStatement(child) || (ts.isReturnStatement(child) && child.parent !== fn.body))) uncertain = true;
                if (ctx.info && (ts.isThrowStatement(child) || (ts.isReturnStatement(child) && child.parent !== fn.body)
                  || ts.isYieldExpression(child) || ts.isTaggedTemplateExpression(child)
                  || ts.isIterationStatement(child, false) || ts.isClassLike(child) || (ts.isPropertyAccessChain(child) || ts.isCallChain(child)))) limit('conditional-flow', child);
                if (ts.isNewExpression(child) && hasRelativeImports && !instanceOf(child)) {
                  if (ctx.info) limit('unresolved-helper', child);
                  else uncertain = true;
                }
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
                // A check that throws after a poll that may have timed out can rule
                // that out, which is not evaluated.
                if (order.waited === 'timeout' && ts.isIfStatement(child) && rethrows(child) && mentions(child.expression, order.polled)) order.waited = 'unproven';
                // Hazards are present in source whether or not their code runs, so
                // they do not make a nested function a limit. A location is
                // reported once per test, at its first call site.
                for (const hazard of [...hazards(child, roots), ...targetHazards(child)]) {
                  const here = location(hazard.node, ctx.info);
                  if (fact.hazards.some(h => h.source === here.source && h.line === here.line && h.column === here.column)) continue;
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
                    const step = steps.has(child);
                    fact.sleeps.push({ ...at(child), poll: step });
                    if (!step || order.waited !== 'sleep') order.waited = step ? 'step' : 'sleep';
                  }
                  // Promise.all/allSettled/race/any only combine the promises they
                  // are given; their elements are followed by carrier().
                  let callee = child.expression;
                  while (ts.isPropertyAccessExpression(callee) && ['then', 'catch', 'finally'].includes(callee.name.text) && ts.isCallExpression(callee.expression)) callee = callee.expression.expression;
                  const combinator = ts.isPropertyAccessExpression(callee) && ts.isIdentifier(callee.expression)
                    && callee.expression.text === 'Promise' && ['all', 'allSettled', 'race', 'any'].includes(callee.name.text);
                  const start = rootNode(child.expression);
                  const receiver = ts.isPropertyAccessExpression(child.expression) && child.expression.expression;
                  const browserCall = ctx.info ? receiver && browserValue(receiver) : roots.has(root(child.expression));
                  if (!combinator && !expects.has(root(child.expression)) && !tests.has(root(child.expression)) && !browserCall
                    && !(start && targetKind(start)) && !(receiver && targetKind(receiver))) {
                    const helper = ts.isIdentifier(child.expression) ? resolveHelper(child.expression.text, child, fn, ctx.info) : methodOf(child);
                    if (helper?.info) {
                      child.arguments.forEach(scan);
                      scannedArguments = true;
                    }
                    // Same-file facts keep their existing scan order. Do not
                    // follow them to imports if evaluating their arguments
                    // could prevent entry into their body.
                    const unresolvedInput = hasRelativeImports && helper && !helper.info && child.arguments.some(argument =>
                      ts.isSpreadElement(argument) || (mayRun(argument) && !browserValue(argument) && !targetKind(argument)));
                    const reachable = ctx.reachable && !uncertain && !terminated && !nested && !child.questionDotToken && !unresolvedInput
                      && !(start && written.has(start.text)) && straightCall(child);
                    if (!helper || (!helper.marked && (ctx.depth >= 4 || ctx.stack.has(helper.fn) || order.expansions >= 64))
                      || (helper.info && (!reachable || !loadsOnlyKnownModules()
                        || child.arguments.some(ts.isSpreadElement) || helper.fn.parameters.some(p => p.initializer || p.dotDotDotToken || !ts.isIdentifier(p.name))))) {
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
                      const helperRoots = new Set(), helperTargets = new Map(), helperArguments = new Map();
                      // After a spread argument, which parameter receives which
                      // argument is unknown, so nothing is passed on from there.
                      const spread = child.arguments.findIndex(argument => ts.isSpreadElement(argument));
                      helper.fn.parameters.forEach((parameter, index) => {
                        const argument = spread >= 0 && index >= spread ? undefined : child.arguments[index];
                        if (ts.isIdentifier(parameter.name) && argument && (helper.info ? browserValue(argument) : roots.has(root(argument)))) helperRoots.add(parameter.name.text);
                        if (parameter.dotDotDotToken || (spread >= 0 && index >= spread)) helperArguments.set(parameter, null);
                        else if (argument) helperArguments.set(parameter, { node: argument, scope: { fn, args: ctx.args, info: ctx.info } });
                        const kind = argument && !parameter.dotDotDotToken && targetKind(argument);
                        if (ts.isIdentifier(parameter.name) && kind) helperTargets.set(parameter.name.text, kind);
                      });
                      const settled = consumed(child);
                      const saved = { assertions: fact.assertions.length, sleeps: fact.sleeps.length, hazards: fact.hazards.length,
                        testIds: fact.testIds.length, hazardBudget: { ...hazardBudget }, limits: [...fact.limits], unsupported: fact.unsupported,
                        waited: order.waited, observed: order.observed, facts: budget.facts, importBytes: budget.importBytes };
                      try {
                        const complete = scanFunction(helper.fn, helperRoots, helper.fn, { site: ctx.site || location(child), info: helper.info,
                          anchor: nested ? null : ctx.depth === 0 ? child : ctx.anchor,
                          instance: helper.instance, fields: helper.instance?.fields, reachable, args: helperArguments,
                          // Whether the test can go on although this call failed or is still running.
                          guarded: ctx.guarded || !!nested || !settled || continues(child), floating: ctx.floating || (isAsync(helper.fn) && !settled),
                          returned: settled, depth: ctx.depth + 1, stack: new Set([...ctx.stack, helper.fn]),
                          caught: { throw: handled(child, 'throw'), reject: handled(child, 'reject') } }, helperTargets);
                        if (hasRelativeImports && !complete) uncertain = true;
                        if (helper.info && !complete) {
                          const reason = fact.limits.slice(saved.limits.length).find(limit => limit.source);
                          throw new Exhausted(reason);
                        }
                        if (helper.info && !ctx.info && !reserveImported(fact.assertions.slice(saved.assertions), fact.sleeps.slice(saved.sleeps),
                          fact.hazards.slice(saved.hazards), fact.testIds.slice(saved.testIds), fact.limits.slice(saved.limits.length))) throw new Exhausted();
                      } catch (error) {
                        if (!(error instanceof Exhausted) && !(helper.info && error instanceof AnalysisError && error.code === 'annotation')) throw error;
                        fact.assertions.length = saved.assertions;
                        fact.sleeps.length = saved.sleeps;
                        fact.hazards.length = saved.hazards;
                        fact.testIds.length = saved.testIds;
                        Object.assign(hazardBudget, saved.hazardBudget);
                        fact.limits = saved.limits;
                        fact.unsupported = saved.unsupported;
                        order.waited = saved.waited;
                        order.observed = saved.observed;
                        budget.facts = saved.facts;
                        budget.importBytes = saved.importBytes;
                        if (error.reason && !fact.limits.some(limit => limit.code === error.reason.code) && (ctx.info || reserveImported(error.reason))) {
                          fact.unsupported = true;
                          fact.limits.push(error.reason);
                          uncertain = true;
                        } else limit('unresolved-helper', child);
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
                    if (ctx.info && !straightCall(child)) limit('conditional-flow', child);
                    else assertion(child, annotations(anchor, 'outcome'), ctx.floating || !consumed(child), isAbsence, `target:${native}`, caught(child, 'reject'));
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
                      if (ctx.info && !straightCall(child)) limit('conditional-flow', child);
                      else assertion(child, annotations(anchor, 'outcome'), ctx.floating || (asyncMatcher && !awaited), absence(matcher, modifiers, child.arguments),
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
                  if (!nested && hasRelativeImports) uncertain = true;
                  const once = new Set([ts.isForStatement(child) ? child.initializer : null,
                    ts.isForOfStatement(child) || ts.isForInStatement(child) ? child.expression : null]);
                  let repeated = false;
                  const before = order.waited, poll = pollOf(child);
                  if (poll) steps.add(poll.step);
                  ts.forEachChild(child, part => {
                    const before = fact.sleeps.length;
                    scan(part);
                    if (!once.has(part) && fact.sleeps.length > before) repeated = true;
                  });
                  // The loop's own step says nothing after the loop; how the loop
                  // ended does. A sleep before it is still a sleep.
                  if (poll && order.waited) {
                    const rank = [false, 'observed', 'step', 'unproven', 'timeout', 'sleep'];
                    const last = Math.max(...[before, poll.end, order.waited === 'step' ? false : order.waited].map(state => rank.indexOf(state)));
                    order.waited = rank[last] !== 'observed' && rank[last];
                    order.observed = order.waited ? null : {};
                    order.polled = poll.names;
                  }
                  if (repeated) limit('loop', child);
                  return;
                }
                // The finally block of a try holding a poll runs once the poll has
                // ended, and can undo what it observed.
                if (ts.isTryStatement(child) && child.finallyBlock) {
                  const before = order.observed;
                  scan(child.tryBlock);
                  if (child.catchClause) scan(child.catchClause);
                  if (order.observed && order.observed !== before && !inert(child.finallyBlock, spend)) {
                    order.waited = order.waited || 'unproven';
                    order.observed = null;
                  }
                  scan(child.finallyBlock);
                  return;
                }
                if (scannedArguments) scan(child.expression);
                else ts.forEachChild(child, scan);
              }
              // Include parameters to notice an expect alias being shadowed.
              fn.parameters.forEach(scan);
              if (ts.isBlock(fn.body)) {
                for (const statement of fn.body.statements) {
                  if (ctx.info && terminated) break;
                  scan(statement);
                  if (ts.isReturnStatement(statement) || ts.isThrowStatement(statement)) terminated = true;
                }
              } else scan(fn.body);
              if (hasExit) {
                // Expansions that did not satisfy the existing provenance
                // checks were rolled back and cannot contribute here.
                const counts = new Map();
                for (const evidence of fact.assertions) {
                  const anchor = assertionAnchors.get(evidence);
                  if (anchor) counts.set(anchor, (counts.get(anchor) || 0) + 1);
                }
                if (counts.size) fact.earlyExits = earlyExitFacts(fn.body, counts, location, bare);
              }
              return !uncertain;
            }
            const reachable = !fact.limits.some(limit => limit.code === 'declaration-generation');
            scanFunction(callback, fixtureRoots, node, { site: null, reachable, floating: false, returned: true, depth: 0, stack: new Set(), caught: { throw: false, reject: false } },
              new Map([...targetApps].map(name => [name, 'app'])));
          }
          results.push(fact);
          if (results.length > 256) throw new AnalysisError('limit');
          return;
        }
        if (ts.isPropertyAccessExpression(expr) && ['skip', 'fixme'].includes(expr.name.text)) {
          const suite = expr.expression;
          if (ts.isPropertyAccessExpression(suite) && suite.name.text === 'describe' && ts.isIdentifier(suite.expression) && tests.has(suite.expression.text)) inheritedDisabled = location(node, null, node.arguments[0]?.end ?? expr.end);
        }
      }
      ts.forEachChild(node, child => visit(child, inheritedDisabled, scopes));
    }
    visit(file);
    for (const fact of results) {
      for (const scope of factScopes.get(fact)) {
        const entry = scopeModifiers.get(scope);
        if (!entry) continue;
        if (entry.disabled && !fact.disabled) {
          fact.disabled = true;
          fact.disabledAt = entry.disabled;
        }
        fact.conditionalSkips.push(...entry.conditional);
        fact.afterHookFails.push(...entry.afterHookFails);
      }
      if (fact.conditionalSkips.length > 16 || fact.afterHookFails.length > 16) throw new AnalysisError('limit');
    }
    // A shared modifier counts once, however many tests it applies to.
    const modifiers = new Set(results.flatMap(f => [...f.conditionalSkips, ...f.afterHookFails].map(s => `${s.line}:${s.column}`)));
    if (results.reduce((n, f) => n + f.assertions.length + f.sleeps.length + f.limits.length + f.earlyExits.length, modifiers.size) > 2048) throw new AnalysisError('limit');
    const unrecognized = tests.size === 0 ? [...foreignTests].sort().slice(0, 8) : [];
    return { version: 21, compiler: ts.version, tests: results,
      ...(graph.sources.size ? { helperSources: Object.fromEntries(graph.sources) } : {}), ...(hazardBudget.truncated ? { hazardsTruncated: true } : {}), ...(unrecognized.length ? { unrecognizedTestImports: unrecognized } : {}) };
  }

  return analyze;
}

// The owned Node process may read only candidate JS/TS source paths for
// explicit relative imports. Keep source out of stdout and never use require
// or a project compiler/config to resolve application code.
function sourceLoader(specPath, sourceRoot) {
  const fs = require('node:fs'), path = require('node:path');
  const root = path.dirname(specPath);
  const extensions = ['.ts', '.tsx', '.mts', '.cts', '.js', '.mjs', '.cjs', '.jsx'];
  const substitutes = { '.js': ['.ts', '.tsx'], '.jsx': ['.tsx'], '.mjs': ['.mts'], '.cjs': ['.cts'] };
  const maxFile = 1 << 20;
  const cache = new Map();
  let bytesLeft = 2 * maxFile;
  const inside = candidate => {
    if (!sourceRoot) return true;
    const relative = path.relative(sourceRoot, candidate);
    return relative !== '..' && !relative.startsWith('..' + path.sep) && !path.isAbsolute(relative);
  };
  return { path: path.basename(specPath), loadModule(from, specifier) {
    if (specifier.length > 512 || /[\\\x00-\x1f\x7f?#:]/.test(specifier)) return null;
    const base = path.resolve(root, path.dirname(from), specifier);
    if (!inside(base)) return null;
    const extension = path.extname(base);
    const exists = candidate => fs.lstatSync(candidate, { throwIfNoEntry: false });
    try {
      let candidates;
      if (extensions.includes(extension)) {
        candidates = [base, ...(substitutes[extension] || []).map(suffix => base.slice(0, -extension.length) + suffix)];
      } else {
        if (extension || exists(path.join(base, 'package.json'))) return null;
        candidates = extensions.flatMap(suffix => [base + suffix, path.join(base, 'index' + suffix)]);
      }
      const found = candidates.flatMap(candidate => {
        const stat = exists(candidate);
        return stat ? [{ candidate, stat }] : [];
      });
      if (found.length !== 1) return null;
      const [{candidate, stat}] = found;
      const name = path.relative(root, candidate).split(path.sep).join('/');
      if (!name || name.length > 512 || /[\x00-\x1f\x7f]/.test(name) || !stat.isFile() || !stat.size || stat.size > maxFile) return null;
      if (cache.has(name)) return cache.get(name);
      if (cache.size >= 16 || stat.size > bytesLeft) return null;
      cache.set(name, null);
      const resolved = fs.realpathSync(candidate);
      if (!inside(resolved)) return null;
      const fd = fs.openSync(resolved, fs.constants.O_RDONLY | fs.constants.O_NONBLOCK);
      try {
        const opened = fs.fstatSync(fd);
        if (!opened.isFile() || opened.dev !== stat.dev || opened.ino !== stat.ino) return null;
        const content = Buffer.alloc(stat.size);
        let offset = 0;
        while (offset < content.length) {
          const size = fs.readSync(fd, content, offset, content.length - offset, offset);
          if (!size) return null;
          offset += size;
          bytesLeft -= size;
        }
        if (fs.readSync(fd, Buffer.alloc(1), 0, 1, offset)) return null;
        const loaded = { path: name, source: new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(content),
          javascript: /\.[cm]?jsx?$/.test(candidate), sha256: createHash('sha256').update(content).digest('hex') };
        cache.set(name, loaded);
        return loaded;
      } finally { fs.closeSync(fd); }
    } catch { return null; }
  } };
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
    const loader = request.path ? sourceLoader(request.path, request.sourceRoot) : {};
    process.stdout.write(JSON.stringify(analyze(request.source, { titles: request.titles === true, javascript: request.javascript === true,
      exports: request.exports === true, targetModules, ...loader })));
  } catch (error) {
    // Diagnostics may contain literal source or credentials. Emit no raw errors.
    const code = error instanceof AnalysisError ? error.code : 'helper-failed';
    process.stdout.write(JSON.stringify({ version: 21, error: code }));
    process.exitCode = 2;
  }
}

module.exports = { createAnalyzer, main };
