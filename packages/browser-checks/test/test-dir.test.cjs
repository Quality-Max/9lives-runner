const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { projectTestDir } = require('../dist/test-dir.js');

// Reading a config must never run it.
const poison = "globalThis.executed = true;\nthrow new Error('config executed');\n";

function read(config, files = {}) {
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), '9l-test-dir-')));
  try {
    const all = { 'package.json': '{"devDependencies":{"@playwright/test":"1"}}', ...(config === undefined ? {} : { 'playwright.config.ts': poison + config }), ...files };
    for (const [name, content] of Object.entries(all)) {
      fs.mkdirSync(path.dirname(path.join(root, name)), { recursive: true });
      fs.writeFileSync(path.join(root, name), content);
    }
    return projectTestDir(root);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
    assert.equal(globalThis.executed, undefined);
  }
}

test('a testDir written in the config is read without executing it', () => {
  const generated = "import { defineConfig, devices } from '@playwright/test';\n// testDir: './old'\nexport default defineConfig({\n  testDir: './tests/',\n"
    + "  projects: [\n    { name: 'chromium', use: { ...devices['Desktop Chrome'] } },\n    // { name: 'Mobile', use: {} },\n    { name: 'webkit', use: { ...devices['Desktop Safari'] } },\n  ],\n});\n";
  for (const [config, expected] of [
    [generated, { testDir: 'tests' }],
    ["export default { testDir: \"e2e/specs\" };", { testDir: 'e2e/specs' }],
    ["module.exports = { testDir: './e2e' };", { testDir: 'e2e' }],
    ["const config: PlaywrightTestConfig = {\n  testDir: './e2e',\n};\nexport default config;\n", { testDir: 'e2e' }],
    ["export default { testDir: './e2e' } satisfies PlaywrightTestConfig;", { testDir: 'e2e' }],
    ["export default { projects: [{ name: 'a', testDir: './e2e' }] };", { testDir: 'e2e' }],
    ["export default { testDir: './e2e', testMatch: /x/ };", { testDir: 'e2e', filtered: true }],
    ['export default defineConfig({ retries: 1 });', { testDir: '.' }],
    [undefined, { testDir: '.' }],
  ]) assert.deepEqual(read(config), expected, config);
});

test('a testDir only execution could tell is not guessed', () => {
  for (const config of [
    'export default { testDir: process.env.DIR };',
    "export default { testDir: './a' + suffix };",
    'export default { testDir: `./a` };',
    "export default { 'testDir': './a' };",
    "export default { testDir: './a', projects: [{ name: 'b', testDir: './b' }] };",
    "import { projects } from './p';\nexport default { testDir: './a', projects };",
    "export default { testDir: './a', projects: [base, { name: 'b' }] };",
    "export default { testDir: './a', projects: [...shared] };",
    "export default { testDir: './a', ...shared };",
    "export default defineConfig(base, { testDir: './a' });",
    "export default withPreset({ testDir: './a' });",
    "import base from './base';\nexport default base;",
    "import base from './base';\nexport default base({});",
    "module.exports = require('./base');",
    "const config = {};\nconfig.testDir = './a';\nexport default config;",
    "export default { testDir: '../outside' };",
    "export default { testDir: '/tmp' };",
    'export { default } from "./base";',
  ]) {
    const result = read(config);
    assert.equal(result.testDir, undefined, config);
    assert.ok(result.reason, config);
  }
});

test('a directory outside a Playwright project, or in a nested one, is not used', () => {
  assert.match(read("export default { testDir: './e2e' };", { 'package.json': '{}' }).reason, /declares @playwright\/test/);
  assert.match(read("export default { testDir: './e2e/specs' };", { 'e2e/package.json': '{"devDependencies":{"@playwright/test":"1"}}' }).reason, /nested package/);
  assert.match(read(`export default { testDir: './e2e' };${' '.repeat(257 * 1024)}`).reason, /too large/);
});
