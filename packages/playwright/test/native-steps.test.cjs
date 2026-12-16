const {test} = require('node:test');
const assert = require('node:assert/strict');
const {test: base} = require('@playwright/test');
const {NativeSteps} = require('@9l/playwright/native-steps');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {targetVersion} = require('../dist/protocol');

function session(t, overrides = {}, options = {}) {
  const events = [], calls = [];
  t.mock.method(base, 'step', (name, body) => { events.push(name); return body(); });
  const handle = id => ({
    visible: async () => true,
    text: async () => 'Complete',
    state: async name => name === 'enabled',
    fill: async value => calls.push(['fill', id, value]),
    tap: async () => calls.push(['tap', id]),
  });
  const driver = {version: targetVersion, capabilities: targetCapabilities, kind: 'android-fake', appId: 'demo',
    async close() {}, async open() {}, async reset() {},
    async observeTestId(id) { return id === 'missing' ? [] : [handle(id)]; },
    ...overrides};
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
  t.after(() => app.close());
  return {app, events, calls, steps: new NativeSteps(app, options)};
}

test('reuses an exact selector and a localized button through the recorded app', async t => {
  const selectors = {'~old-field': 'amount'};
  const {steps, app, events, calls} = session(t, {}, {selectors, buttonLabels: {pay: 'Send transfer'}});
  selectors['~old-field'] = 'other';
  await steps.driver.$('~old-field').setValue('private input');
  await steps.tapTextWhenEnabled('Send transfer');
  const receipt = await steps.waitId('receipt', {checked: false});
  assert.equal(await receipt.getText(), 'Complete');
  await app.getByTestId('receipt').toHaveText('Complete');
  assert.deepEqual(calls, [['fill', 'amount', 'private input'], ['tap', 'pay']]);
  assert.deepEqual(events.map(e => e.split(' ')[2]), ['fill','assert-state','tap','assert-visible','assert-state','query-text','assert-text']);
  assert.doesNotMatch(events.join(' '), /old-field|Send transfer|private input/);
});

test('missing selectors, unknown gestures and unavailable operations fail locally before dispatch', async t => {
  const {steps, events, calls} = session(t);
  for (const selector of ['~unknown', 'android=new UiSelector()', 'id=', 'id=private text', '//private', '__proto__']) {
    assert.throws(() => steps.driver.$(selector), /9lives: (unsupported_selector|invalid_control)$/);
  }
  assert.throws(() => steps.tapText('private'), {message: '9lives: unmapped_label'});
  await assert.rejects(steps.driver.execute('mobile: pressKey', {}), /unsupported_gesture/);
  await assert.rejects(steps.driver.execute('mobile: clickGesture', {x: 1, y: 1, elementId: 'other'}), /unsupported_gesture/);
  assert.equal(steps.supports('screenDigest'), false);
  await assert.rejects(steps.steady(), /unsupported_operation/);
  await assert.rejects(steps.driver.back(), /unsupported_operation/);
  assert.throws(() => steps.driver.$('id=send').click({button: 'right'}), /unsupported_click_options/);
  assert.deepEqual(events, []);
  await steps.driver.$('id=send').click();
  assert.deepEqual(calls, [['tap', 'send']]);
});

test('unknown or conflicting mappings cannot redirect a tap', () => {
  for (const options of [{selectors: {'id=send': 'other'}}, {selectors: {'~old': 'not valid'}},
    {buttonLabels: {one: 'Send'}, textLabels: {two: 'Send'}},
    {buttonLabels: {one: 'Send'}, textLabels: {one: 'Other'}},
    {textLabels: {partial: {contains: 'text'}}}, {timeout: 0}]) {
    assert.throws(() => new NativeSteps({}, options), /invalid_/);
  }
});

test('each click resolves the control again and a failed mutation is never repeated', async t => {
  let reads = 0, taps = 0;
  const {steps} = session(t, {async observeTestId() {
    const n = ++reads;
    return [{visible: async () => true, async tap() { taps++; assert.equal(n, 2); throw Error('failed'); }}];
  }});
  const button = steps.byId('send');
  assert.equal(await button.isDisplayed(), true);
  await assert.rejects(button.click(), /operation_failed/);
  assert.deepEqual([reads, taps], [2, 1]);
});

test('a duplicate ID stops the tap before any input', async t => {
  let taps = 0;
  const item = {tap: async () => taps++};
  const {steps} = session(t, {async observeTestId() { return [item, item]; }});
  await assert.rejects(steps.tap('send'), /ambiguous_test_id/);
  assert.equal(taps, 0);
});

test('absence, reverse waits and reads keep their different receipt semantics', async t => {
  const {steps, events} = session(t, {}, {textLabels: {missing: 'Loading'}});
  assert.equal(await steps.isVisible('missing'), false);
  await steps.waitTextGone('Loading');
  await steps.type('amount', '5');
  await steps.waitTextGone('Loading', 500);
  assert.deepEqual(events.map(e => e.split(' ')[2]), ['query-visible', 'assert-hidden', 'fill', 'assert-hidden']);
});

test('coordinate gestures and lifecycle operations delegate once', async t => {
  const input = [];
  const {steps} = session(t, {
    async viewport() { return {width: 80, height: 100}; },
    async tapAt(p) { input.push(p); },
    async terminate() { input.push('terminate'); },
    async activate() { input.push('activate'); },
    async back() { input.push('back'); },
  });
  assert.equal((await steps.driver.getWindowSize()).width, 80);
  await steps.driver.execute('mobile: clickGesture', {x: 5, y: 4});
  await steps.terminate();
  await steps.activate();
  await steps.driver.back();
  assert.deepEqual(input, [{x: 5, y: 4}, 'terminate', 'activate', 'back']);
});

test('steady samples until consecutive images match and records only reads', async t => {
  const frames = ['a', 'b', 'b'];
  const {steps, events} = session(t, {async screenDigest() { return frames.shift().repeat(64); }});
  await steps.steady({timeout: 1500, interval: 50});
  assert.deepEqual(events, Array(3).fill('9l target screen-digest'));
});

test('a moving display never produces a positive settle result', async t => {
  let frame = 0;
  const {steps} = session(t, {async screenDigest() { return String(++frame).padStart(64, '0'); }});
  await assert.rejects(steps.steady({timeout: 140, interval: 50}), /screen_unsettled|operation_timeout/);
  assert.ok(frame > 0 && frame <= 3);
});
