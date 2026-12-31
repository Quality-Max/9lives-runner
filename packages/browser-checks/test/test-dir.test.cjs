const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { projectTestDir } = require('../dist/test-dir.js');

// Reading a config must never run it.
const poison = "globalThis.executed = true;\nthrow new Error('config executed');\n";

function read(config, files = {}, links = {}) {
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), '9l-test-dir-')));
  try {
    const all = { 'package.json': '{"devDependencies":{"@playwright/test":"1"}}', ...(config === undefined ? {} : { 'playwright.config.ts': poison + config }), ...files };
    for (const [name, content] of Object.entries(all)) {
      fs.mkdirSync(path.dirname(path.join(root, name)), { recursive: true });
      fs.writeFileSync(path.join(root, name), content);
    }
    for (const [name, target] of Object.entries(links)) {
      fs.mkdirSync(path.dirname(path.join(root, name)), { recursive: true });
      fs.rmSync(path.join(root, name), { force: true });
      fs.symlinkSync(target, path.join(root, name));
    }
    return projectTestDir(root);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
    assert.equal(globalThis.executed, undefined);
  }
}

const imported = "import { defineConfig, devices } from '@playwright/test';\n";

test('a testDir written in the exported config is read without executing it', () => {
  const generated = `${imported}// testDir: './old'\nexport default defineConfig({\n  testDir: './tests/',\n`
    + "  projects: [\n    { name: 'chromium', use: { ...devices['Desktop Chrome'] } },\n    // { name: 'Mobile', use: {} },\n    { name: 'webkit', use: { ...devices['Desktop Safari'] } },\n  ],\n});\n";
  for (const [config, expected] of [
    [generated, { directory: 'tests' }],
    ['export default { testDir: "e2e/specs" };', { directory: 'e2e/specs' }],
    ["export default { 'testDir': './e2e' }", { directory: 'e2e' }],
    ["module.exports = { testDir: './e2e' };", { directory: 'e2e' }],
    ["const { defineConfig } = require('@playwright/test');\nmodule.exports = defineConfig({ testDir: './e2e' });", { directory: 'e2e' }],
    ["const config: PlaywrightTestConfig = {\n  testDir: './e2e',\n};\nexport default config;\n", { directory: 'e2e' }],
    ["export default { testDir: './e2e' } satisfies PlaywrightTestConfig;", { directory: 'e2e' }],
    ["export default { projects: [{ name: 'a', testDir: './e2e' }] };", { directory: 'e2e' }],
    ["export default { testDir: './a', projects: [{ testDir: './b' }, { testDir: './b' }] };", { directory: 'b' }],
    // The project without its own testDir runs the config's.
    ["export default { testDir: './a', projects: [{ name: 'b', testDir: './b' }, { name: 'a' }] };", { directory: 'a' }],
    ["export default { projects: [{ name: 'b', testDir: './b' }, { name: 'a' }] };", { directory: 'tests', inherited: true }],
    ["export default { testDir: './e2e', testMatch: /x/ };", { directory: 'e2e', filtered: true }],
    ["export default { testDir: './e2e', projects: [{ testIgnore: 'x' }] };", { directory: 'e2e', filtered: true }],
    [`${imported}export default defineConfig({ retries: 1 });`, { directory: 'tests', inherited: true }],
    [undefined, { directory: 'tests', inherited: true }],
  ]) assert.deepEqual(read(config), expected, config);
});

test('a testDir of an unrelated or nested object is not the project\'s', () => {
  for (const [config, expected] of [
    ["const other = { testDir: './other' };\nexport default { testDir: './e2e' };", { directory: 'e2e' }],
    ["const other = { testDir: './other' };\nexport default { retries: 1 };", { directory: 'tests', inherited: true }],
    ["export default { metadata: { testDir: './other' }, testDir: './e2e' };", { directory: 'e2e' }],
    ["export default { use: { testDir: './other', ...shared } };", { directory: 'tests', inherited: true }],
    ["export default { projects: [{ name: 'a', metadata: { testDir: './other' } }], testDir: './e2e' };", { directory: 'e2e' }],
    ["export default { metadata: { projects: [{ testDir: './other' }] }, testDir: './e2e' };", { directory: 'e2e' }],
  ]) assert.deepEqual(read(config), expected, config);
});

test('a testDir only execution could tell is not guessed', () => {
  for (const config of [
    'export default { testDir: process.env.DIR };',
    "export default { testDir: './a' + suffix };",
    'export default { testDir: `./a` };',
    "export default { testDir: './\\x61' };",
    "export default { ['testDir']: './a' };",
    "export default { test\\u0044ir: './a' };",
    "export default { get testDir() { return './a' } };",
    "export default { 'testDir'() {} };",
    "const testDir = './a';\nexport default { testDir };",
    "export default { testDir: './a', testDir: './b' };",
    "export default { __proto__: base };",
    "export default { testDir: './a', projects: [{ testDir: './b' }, { testDir: './c' }] };",
    "export default { testDir: './a', projects: [] , projects: [] };",
    "import { projects } from './p';\nexport default { testDir: './a', projects };",
    "export default { testDir: './a', projects: [base, { name: 'b' }] };",
    "export default { testDir: './a', projects: [{ ...base }] };",
    "export default { testDir: './a', projects: [...shared] };",
    "export default { testDir: './a', projects: [{ name: 'b' }].filter(Boolean) };",
    "export default { testDir: './a', ...shared };",
    `${imported}export default defineConfig(base, { testDir: './a' });`,
    `${imported}export default defineConfig({ testDir: './a' }, base);`,
    "export default defineConfig({ testDir: './a' });",
    "import { defineConfig } from './preset';\nexport default defineConfig({ testDir: './a' });",
    "export default withPreset({ testDir: './a' });",
    "export default { testDir: './a' }.other;",
    "export default process.env.CI ? { testDir: './a' } : { testDir: './b' };",
    "import base from './base';\nexport default base;",
    "module.exports = require('./base');",
    "if (process.env.CI) module.exports = { testDir: './a' };",
    "if (process.env.CI) { module.exports = { testDir: './a' }; }",
    "module.exports = { testDir: './a' };\nmodule.exports.testDir = './b';",
    "module.exports = { testDir: './a' };\nexports.testDir = './b';",
    "const config = {};\nconfig.testDir = './a';\nexport default config;",
    "const config = { testDir: './a' };\nchange(config);\nexport default config;",
    "const config = { testDir: './a' };\nexport { config as default };",
    'export { default } from "./base";',
    "export default { testDir: '../outside' };",
    "export default { testDir: '/tmp' };",
    "export default { testDir: './node_modules/x' };",
    '',
  ]) {
    const result = read(config);
    assert.equal(result.directory, undefined, config);
    assert.ok(result.reason, config);
  }
});

test('a directory outside a Playwright project, or in a nested one, is not used', () => {
  const nested = '{"devDependencies":{"@playwright/test":"1"}}';
  assert.match(read("export default { testDir: './e2e' };", { 'package.json': '{}' }).reason, /declares @playwright\/test/);
  assert.match(read("export default { testDir: './e2e/specs' };", { 'e2e/package.json': nested }).reason, /nested package/);
  assert.match(read('export default {};', { 'tests/package.json': nested }).reason, /nested package/);
  assert.match(read("export default { testDir: './e2e' };", { 'e2e/package.json': '{' }).reason, /not valid JSON/);
  assert.match(read("export default { testDir: './e2e' };", { e2e: '' }).reason, /symbolic link or a file/);
  assert.equal(read("export default { testDir: './e2e' };", { 'e2e/package.json': '{}' }).directory, 'e2e');
});

test('a file over the size limit is refused, not read in part', () => {
  const padding = ' '.repeat(257 * 1024);
  assert.match(read(`export default { testDir: './e2e' };${padding}`).reason, /playwright.config.ts is too large/);
  assert.match(read("export default { testDir: './e2e' };", { 'package.json': `{"devDependencies":{"@playwright/test":"1"}}${padding}` }).reason, /package.json is too large/);
  assert.match(read("export default { testDir: './e2e' };", { 'e2e/package.json': `{}${padding}` }).reason, /package.json is too large/);
});

test('symbolic links are refused before anything behind them is opened', { skip: process.platform === 'win32' && 'symbolic links need a privilege on Windows' }, () => {
  const outside = fs.mkdtempSync(path.join(os.tmpdir(), '9l-test-dir-outside-'));
  try {
    fs.mkdirSync(path.join(outside, 'specs'));
    fs.writeFileSync(path.join(outside, 'package.json'), '{"devDependencies":{"@playwright/test":"1"}}');
    fs.writeFileSync(path.join(outside, 'config.ts'), "export default { testDir: './outside' };");
    const config = "export default { testDir: './e2e/specs' };";
    const opened = [];
    const { openSync } = fs;
    fs.openSync = (file, ...rest) => { opened.push(String(file)); return openSync(file, ...rest); };
    try {
      for (const [links, reason] of [
        [{ 'playwright.config.ts': path.join(outside, 'config.ts') }, /playwright.config.ts is a symbolic link/],
        [{ 'package.json': path.join(outside, 'package.json') }, /package.json is a symbolic link/],
        [{ 'e2e/package.json': path.join(outside, 'package.json') }, /package.json is a symbolic link/],
        [{ e2e: outside }, /passes through a symbolic link/],
        [{ 'e2e/specs': path.join(outside, 'specs') }, /passes through a symbolic link/],
        [{ e2e: path.join(outside, 'missing') }, /passes through a symbolic link/],
      ]) {
        const result = read(config, {}, links);
        assert.equal(result.directory, undefined);
        assert.match(result.reason, reason);
      }
      // A config in the first position is not skipped for a readable later one.
      assert.match(read(undefined, { 'playwright.config.js': config }, { 'playwright.config.ts': path.join(outside, 'missing') }).reason, /symbolic link/);
    } finally {
      fs.openSync = openSync;
    }
    assert.ok(opened.some((file) => file.endsWith('package.json')), 'the reader opens files through this function');
    assert.equal(opened.filter((file) => file.endsWith(path.join('e2e', 'package.json'))).length, 0);
  } finally {
    fs.rmSync(outside, { recursive: true, force: true });
  }
});
