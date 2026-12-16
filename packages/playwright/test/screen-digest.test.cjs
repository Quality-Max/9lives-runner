const {test} = require('node:test');
const assert = require('node:assert/strict');
const {test: base} = require('@playwright/test');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {targetVersion} = require('../dist/protocol');

function fixture(t, methods = {}) {
  const steps = [];
  t.mock.method(base, 'step', (name, body) => { steps.push(name); return body(); });
  const driver = {version: targetVersion, kind: 'web', appId: 'test', capabilities: targetCapabilities,
    async open() {}, async reset() {}, async close() {}, async observeTestId() { return []; }, ...methods};
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
  t.after(() => app.close());
  return {app, steps};
}

test('supports reads driver methods without running steps, including before open', async t => {
  let calls = 0;
  const {app, steps} = fixture(t, {
    async keyboardShown() { calls++; return true; }, async openClean() { calls++; },
    async screenDigest() { calls++; return 'a'.repeat(64); }, biometric: true,
  });
  for (const name of ['open', 'openClean', 'reset', 'getByTestId', 'screenDigest', 'toHaveKeyboard']) {
    assert.equal(app.supports(name), true, name);
  }
  for (const name of ['screen-digest', 'keyboardShown', 'deviceSerial', 'biometric', 'answerAlert',
    'constructor', '__proto__', 'toString', 'close', ['open'], null]) {
    assert.equal(app.supports(name), false);
  }
  assert.equal(calls, 0);
  assert.deepEqual(steps, []);
  await app.open({clean: true});
  assert.equal(await app.screenDigest(), 'a'.repeat(64));
  assert.equal(calls, 2);
  assert.deepEqual(steps, ['9l target open', '9l target screen-digest']);
});

test('missing digest can be skipped safely, but dispatch still stops the attempt', async t => {
  const {app, steps} = fixture(t);
  await app.open();
  assert.equal(app.supports('screenDigest'), false);
  await app.reset();
  assert.deepEqual(steps, ['9l target open', '9l target reset']);
  await assert.rejects(app.screenDigest(), /unsupported_operation/);
  await assert.rejects(app.reset(), /unsupported_operation/);
});

test('invalid digest from a driver cannot become a successful read', async t => {
  const {app} = fixture(t, {async screenDigest() { return 'not a sha256'; }});
  await assert.rejects(app.screenDigest(), /invalid_property/);
});
