// Where Playwright looks for this project's specs, read from the config as
// text. The config is code, so it is never executed or imported here; one
// whose testDir cannot be told from its text gives a reason instead.
import path from 'node:path';
import { configLimit, declaresPlaywright, nearestConfigIn, readBounded } from './doctor';
import { matching, mergesValues, scan, topLevel, type Scanned } from './source-text';

export type ProjectTestDir = {
  /** Relative to the working directory, with forward slashes. */
  testDir?: string;
  /** Why the directory is not known. */
  reason?: string;
  /** The config also filters by testMatch or testIgnore, which is not evaluated. */
  filtered?: boolean;
};

const word = (name: string) => new RegExp(`(?<![\\w$])${name}(?![\\w$])`, 'g');
const wrapped = String.raw`(?:defineConfig\s*(?:<[^<>()]{0,128}>\s*)?\(\s*)?`;

// Whether the config exports one object literal written in this file,
// optionally through defineConfig or a variable. Anything else, such as an
// imported base config or a wrapper function, can set testDir elsewhere.
function exportsLiteral(code: string): boolean {
  const exported = [...code.matchAll(new RegExp(String.raw`(?<![\w$.])(?:export\s+default|module\s*\.\s*exports\s*=)\s*${wrapped}(\{|[\w$]+)`, 'g'))];
  if (exported.length !== 1) return false;
  const value = exported[0][1];
  if (value === '{') return true;
  const rest = code.slice((exported[0].index ?? 0) + exported[0][0].length);
  if (!/^\s*(?:$|[;)]|satisfies\b|as\b|[\r\n])/.test(rest) || /^\s*[.([]/.test(rest)) return false;
  const name = value.replace(/\$/g, '\\$');
  return new RegExp(String.raw`(?<![\w$])(?:const|let|var)\s+${name}\s*(?::[^=;]{1,128})?=\s*${wrapped}\{`).test(code);
}

// Projects inherit the config's testDir unless they set their own, which the
// count of testDir properties shows. They must be written out to be counted.
function projectsAreLiteral(code: string): boolean {
  const uses = [...code.matchAll(word('projects'))];
  if (uses.length === 0) return true;
  const list = /^projects\s*:\s*\[/.exec(code.slice(uses[0].index));
  if (uses.length > 1 || !list) return false;
  const open = (uses[0].index ?? 0) + list[0].length - 1;
  const close = matching(code, open, code.length);
  return close !== undefined && topLevel(code.slice(open + 1, close)).every((item, i, all) =>
    item.trim().startsWith('{') || (item.trim() === '' && i === all.length - 1));
}

function literalTestDir({ code, literals }: Scanned): { value?: string; reason?: string } {
  const named = [...literals.values()].some(({ text }) => ['testDir', 'projects', 'testMatch', 'testIgnore'].includes(text) || text.includes('\\u') || text.includes('\\x'));
  if (named || mergesValues(code) || !exportsLiteral(code) || !projectsAreLiteral(code)) {
    return { reason: 'the Playwright config computes, imports or merges values that can set testDir, so only executing it tells which applies' };
  }
  const uses = [...code.matchAll(word('testDir'))];
  if (uses.length === 0) return { value: '.' };
  if (uses.length > 1) return { reason: 'the Playwright config sets testDir more than once' };
  const at = uses[0].index ?? 0;
  const property = /^testDir\s*:\s*/.exec(code.slice(at));
  const literal = property && literals.get(at + property[0].length);
  // A whole string: the next token after it ends the property.
  if (!literal || literal.text.length > 512 || /[\\\0]/.test(literal.text) || !/^\s*[,}]/.test(code.slice(literal.end))) {
    return { reason: 'the Playwright config computes testDir, so only executing it tells the directory' };
  }
  return { value: literal.text };
}

/** The testDir of the project in `root`, the directory run_test starts Playwright in. */
export function projectTestDir(root = process.cwd()): ProjectTestDir {
  if (!declaresPlaywright(path.join(root, 'package.json'))) return { reason: 'the working directory has no package.json that declares @playwright/test' };
  const config = nearestConfigIn(root);
  if (!config) return { testDir: '.' };
  const contents = readBounded(config, configLimit);
  if (contents.reason !== 'ok') return { reason: 'the Playwright config is too large or cannot be read' };
  const scanned = scan(contents.text ?? '');
  const { value, reason } = literalTestDir(scanned);
  if (value === undefined) return { reason };
  const relative = path.relative(root, path.resolve(root, value));
  if (relative === '..' || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative)) {
    return { reason: "the Playwright config's testDir is outside the working directory" };
  }
  // A nested package with its own Playwright runs with its own config.
  for (let directory = path.join(root, relative); directory !== path.resolve(root) && path.dirname(directory) !== directory; directory = path.dirname(directory)) {
    if (declaresPlaywright(path.join(directory, 'package.json'))) return { reason: 'the testDir belongs to a nested package with its own Playwright' };
  }
  return { testDir: relative.split(path.sep).join('/') || '.', ...(/(?<![\w$])test(?:Match|Ignore)(?![\w$])/.test(scanned.code) ? { filtered: true } : {}) };
}
