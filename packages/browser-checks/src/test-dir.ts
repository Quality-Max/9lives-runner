// Where Playwright looks for this project's specs, read from the config as
// text. The config is code, so it is never executed or imported here. Only a
// config that exports one object literal is read, and only the properties
// that set the directory; anything else gives a reason instead of a guess.
import { closeSync, constants, fstatSync, lstatSync, openSync, readSync, realpathSync, type Stats } from 'node:fs';
import path from 'node:path';
import { enclosing, importBindings, matching, scan, type Scanned } from './source-text';

export type ProjectTestDir = {
  /** Where a new spec belongs, relative to the working directory, with forward slashes. */
  directory?: string;
  /** No testDir is set, so the directory is one of those Playwright's default covers. */
  inherited?: boolean;
  /** testMatch or testIgnore, which are not evaluated, may exclude a spec there. */
  filtered?: boolean;
  /** Why the directory is not known. */
  reason?: string;
};

const playwright = '@playwright/test';
const fileLimit = 256 * 1024;
const configNames = ['ts', 'js', 'mts', 'mjs', 'cts', 'cjs'].map((extension) => `playwright.config.${extension}`);
const uncertain = 'the Playwright config computes, imports or merges values that can set testDir, so only executing it tells which applies';

class Unknown extends Error {}

function entry(file: string): Stats | undefined {
  try {
    return lstatSync(file);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === 'ENOENT') return undefined;
    throw new Unknown(`${path.basename(file)} cannot be read`);
  }
}

// Read a file of the project, or undefined when there is none. No component
// below `root`, which is itself resolved, may be a symbolic link: the check
// comes before the file is opened, and the open does not follow one either.
// At most the limit is read, whatever size the file claims.
function readConfined(root: string, file: string): string | undefined {
  const name = path.basename(file);
  const before = entry(file);
  if (!before) return undefined;
  if (!before.isFile() || realpathSync(file) !== path.join(root, path.relative(root, file))) throw new Unknown(`${name} is a symbolic link or not a regular file`);
  let descriptor: number | undefined;
  try {
    descriptor = openSync(file, constants.O_RDONLY | (constants.O_NOFOLLOW ?? 0) | (constants.O_NONBLOCK ?? 0));
    const opened = fstatSync(descriptor);
    if (!opened.isFile() || opened.ino !== before.ino || opened.dev !== before.dev) throw new Unknown(`${name} changed while it was read`);
    const buffer = Buffer.alloc(fileLimit + 1);
    let size = 0;
    for (let read = -1; read !== 0 && size < buffer.length; size += read) read = readSync(descriptor, buffer, size, buffer.length - size, null);
    if (size > fileLimit) throw new Unknown(`${name} is too large to read`);
    return buffer.toString('utf8', 0, size);
  } catch (error) {
    throw error instanceof Unknown ? error : new Unknown(`${name} cannot be read`);
  } finally {
    if (descriptor !== undefined) closeSync(descriptor);
  }
}

function declaresPlaywright(root: string, directory: string): boolean {
  const text = readConfined(root, path.join(directory, 'package.json'));
  if (text === undefined) return false;
  try {
    const data = JSON.parse(text);
    return Boolean(data?.dependencies?.[playwright] || data?.devDependencies?.[playwright]);
  } catch {
    throw new Unknown('package.json is not valid JSON');
  }
}

/** A value's extent in the source, without surrounding whitespace. */
type Span = { start: number; end: number };

function trimmed(code: string, start: number, end: number): Span {
  while (start < end && /\s/.test(code[start])) start++;
  while (end > start && /\s/.test(code[end - 1])) end--;
  return { start, end };
}

// The comma-separated items of the bracket pair that fills `span`.
function items(code: string, span: Span, open: '{' | '['): Span[] {
  if (code[span.start] !== open || matching(code, span.start, code.length) !== span.end - 1) throw new Unknown(uncertain);
  const result: Span[] = [];
  let from = span.start + 1;
  let depth = 0;
  for (let at = from; at < span.end; at++) {
    const last = at === span.end - 1;
    if (last || (code[at] === ',' && depth === 0)) {
      const item = trimmed(code, from, at);
      if (item.start < item.end) result.push(item);
      else if (!last) throw new Unknown(uncertain);
      from = at + 1;
    } else if ('([{'.includes(code[at])) depth++;
    else if (')]}'.includes(code[at])) depth--;
  }
  return result;
}

const watched = new Set(['testDir', 'projects', 'testMatch', 'testIgnore']);

// The watched properties written directly in an object literal. A spread, a
// computed key or a prototype can add any property; an accessor, method or
// shorthand of a watched name has no value to read here.
function properties({ code, literals }: Scanned, object: Span): Map<string, Span> {
  const found = new Map<string, Span>();
  for (const item of items(code, object, '{')) {
    const text = code.slice(item.start, item.end);
    const quoted = literals.get(item.start);
    const plain = /^[A-Za-z_$][\w$]*/.exec(text)?.[0];
    const name = quoted ? quoted.text : plain;
    const after = quoted ? quoted.end : item.start + (plain?.length ?? 0);
    const colon = /^\s*:/.exec(code.slice(after, item.end));
    if (name === undefined || name === '__proto__' || name.includes('\\')) throw new Unknown(uncertain);
    if (!colon) {
      if (watched.has(name) || [...watched].some((word) => text.includes(word)) || /^(?:get|set|async)\b[^,(]*[[*"'`]/.test(text)) throw new Unknown(uncertain);
      continue;
    }
    if (!watched.has(name)) continue;
    if (found.has(name)) throw new Unknown(uncertain);
    found.set(name, trimmed(code, after + colon[0].length, item.end));
  }
  return found;
}

// The object literal the config exports: `export default {…}`,
// `module.exports = {…}`, either through Playwright's own defineConfig, or a
// variable holding one of these that nothing else in the file mentions.
function exportedObject(scanned: Scanned): Span {
  const { code } = scanned;
  const refuse = () => new Unknown(uncertain);
  const exports = [...code.matchAll(/(?<![\w$.])(?:export\s+default(?![\w$])|module\s*\.\s*exports\s*=(?!=))\s*/g)];
  const mentions = [...code.matchAll(/(?<![\w$])(?:exports|export\s+default|export\s*\{[^}]*\bdefault\b[^}]*\})(?![\w$])/g)];
  // Outside literals a backslash can only spell a name in another way.
  if (exports.length !== 1 || mentions.length !== 1 || code.includes('\\')) throw refuse();
  const at = exports[0].index ?? 0;
  // An assignment inside a block, a function, a condition or an expression may not run.
  if (enclosing(code, at) !== undefined) throw refuse();
  const lead = code.slice(0, at).trimEnd();
  if (/(?:[^;}\])\w$'"`*/]|(?<![\w$])(?:else|do))$/.test(lead) || (lead.endsWith(')') && /(?<![\w$.])(?:if|for|while|with)\s*$/.test(code.slice(0, openingOf(code, lead.length - 1))))) throw refuse();

  let object = value(scanned, at + exports[0][0].length);
  if (!object) {
    const name = /^[A-Za-z_$][\w$]*/.exec(code.slice(at + exports[0][0].length))?.[0];
    if (!name || !ends(code, at + exports[0][0].length + name.length)) throw refuse();
    const escaped = name.replace(/\$/g, '\\$');
    // Its declaration and the export are the only mentions, so nothing changes it in between.
    if ([...code.matchAll(new RegExp(`(?<![\\w$])${escaped}(?![\\w$])`, 'g'))].length !== 2) throw refuse();
    const declared = new RegExp(`(?<![\\w$.])(?:const|let|var)\\s+${escaped}\\s*(?::[^=;{}]{1,128})?=\\s*`).exec(code);
    if (!declared || enclosing(code, declared.index) !== undefined) throw refuse();
    object = value(scanned, declared.index + declared[0].length);
  }
  if (!object) throw refuse();
  return object;
}

function openingOf(code: string, close: number): number {
  return enclosing(code, close) ?? 0;
}

// Whether the statement is over at `at`, apart from a type assertion.
function ends(code: string, at: number): boolean {
  return /^(?:\s*(?:satisfies|as)\s+[\w$.]+(?:<[^<>;]{0,128}>)?)*[^\S\r\n]*(?:;|$|[\r\n]\s*(?:$|[;\w$/@]))/.test(code.slice(at));
}

// The object literal written at `at`, plain or as defineConfig's only argument.
function value(scanned: Scanned, at: number): Span | undefined {
  const { code } = scanned;
  const call = /^defineConfig\s*(?:<[^<>()]{0,128}>\s*)?\(\s*/.exec(code.slice(at));
  if (call) {
    const bound = importBindings(scanned).filter(({ local }) => local === 'defineConfig');
    if (bound.length !== 1 || bound[0].module !== playwright || bound[0].imported !== 'defineConfig') throw new Unknown(uncertain);
  }
  const start = at + (call?.[0].length ?? 0);
  if (code[start] !== '{') {
    if (call) throw new Unknown(uncertain);
    return undefined;
  }
  let end = (matching(code, start, code.length) ?? code.length) + 1;
  const object = { start, end };
  if (call) {
    const closing = /^\s*,?\s*\)/.exec(code.slice(end));
    if (!closing) throw new Unknown(uncertain);
    end += closing[0].length;
  }
  if (!ends(code, end)) throw new Unknown(uncertain);
  return object;
}

function literal({ literals }: Scanned, span: Span): string {
  const text = literals.get(span.start);
  if (!text || text.end !== span.end || text.text.length > 512 || /[\\\0]/.test(text.text)) {
    throw new Unknown('the Playwright config computes testDir, so only executing it tells the directory');
  }
  return text.text;
}

function configuredTestDir(scanned: Scanned): { testDir?: string; filtered: boolean } {
  const filters = (set: Map<string, Span>) => set.has('testMatch') || set.has('testIgnore');
  const config = properties(scanned, exportedObject(scanned));
  const own = config.get('testDir');
  const list = config.get('projects');
  if (!list) return { testDir: own && literal(scanned, own), filtered: filters(config) };
  const projects = items(scanned.code, list, '[').map((item) => properties(scanned, item));
  // A project without a testDir uses the config's. One is enough to find a
  // spec there, and one without filters of its own is the better witness.
  const inheriting = projects.filter((project) => !project.has('testDir'));
  if (inheriting.length > 0) return { testDir: own && literal(scanned, own), filtered: filters(config) || inheriting.every(filters) };
  const set = new Set(projects.map((project) => literal(scanned, project.get('testDir') as Span)));
  if (set.size !== 1) throw new Unknown("the Playwright config's projects set different testDirs");
  return { testDir: [...set][0], filtered: filters(config) || projects.every(filters) };
}

/** Where a spec belongs in the project at `start`, the directory run_test starts Playwright in. */
export function projectTestDir(start = process.cwd()): ProjectTestDir {
  try {
    const root = realpathSync(start);
    if (!declaresPlaywright(root, root)) return { reason: 'the working directory has no package.json that declares @playwright/test' };
    const config = configNames.map((name) => path.join(root, name)).find((file) => entry(file) !== undefined);
    const { testDir, filtered } = config ? configuredTestDir(scan(readConfined(root, config) ?? '')) : { testDir: undefined, filtered: false };
    const relative = path.relative(root, path.resolve(root, testDir ?? '.')) || 'tests';
    if (relative === '..' || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative)) {
      return { reason: "the Playwright config's testDir is outside the working directory" };
    }
    let directory = root;
    for (const name of relative.split(path.sep)) {
      directory = path.join(directory, name);
      if (name === 'node_modules') return { reason: 'Playwright does not look for specs in node_modules' };
      const existing = entry(directory);
      if (!existing) break;
      if (!existing.isDirectory()) return { reason: 'the testDir passes through a symbolic link or a file' };
      // A nested package with its own Playwright runs with its own config.
      if (declaresPlaywright(root, directory)) return { reason: 'the testDir belongs to a nested package with its own Playwright' };
    }
    return { directory: relative.split(path.sep).join('/'), ...(testDir === undefined ? { inherited: true } : {}), ...(filtered ? { filtered } : {}) };
  } catch (error) {
    return { reason: error instanceof Unknown ? error.message : 'the Playwright config cannot be read' };
  }
}
