const {test} = require('node:test');
const assert = require('node:assert/strict');
const {test: base} = require('@playwright/test');
const {NativeSteps} = require('@9l/playwright/native-steps');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {DeviceReplyError} = require('../dist/device-protocol');
const {deviceAgentActions} = require('../dist/device-agent');
const {targetVersion} = require('../dist/protocol');

function session(t, overrides = {}, options = {}) {
  const events = [], calls = [];
  t.mock.method(base, 'step', (name, body) => { events.push(name); return body(); });
  const handle = id => ({
    visible: async () => true,
    text: async () => 'Complete',
    state: async name => name === 'enabled',
    matchesState: async ({enabled, checked}) => enabled !== false && checked !== true,
    tapWhen: async when => { assert.equal(when.enabled, true); calls.push(['guarded', id]); },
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
  const {steps, app, events, calls} = session(t, {resolveExactLabel: label => label === 'Send transfer' ? 'pay' : undefined}, {selectors});
  selectors['~old-field'] = 'other';
  await steps.driver.$('~old-field').setValue('private input');
  await steps.tapTextWhenEnabled('Send transfer');
  const receipt = await steps.waitId('receipt', {checked: false});
  assert.equal(await receipt.getText(), 'Complete');
  await app.getByTestId('receipt').toHaveText('Complete');
  assert.deepEqual(calls, [['fill', 'amount', 'private input'], ['guarded', 'pay']]);
  assert.deepEqual(events.map(e => e.split(' ')[2]), ['fill','assert-state','tap','assert-state','query-text','assert-text']);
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
    {timeout: 0}]) {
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
  const {steps, events} = session(t, {resolveExactLabel: label => label === 'Loading' ? 'missing' : undefined});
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

for (const os of ['android', 'ios']) {
  test(os + ' resolves labels from one immutable session and never falls back to IDs', async t => {
    const commands = [];
    const buttons = {choice: 'Discard', second: 'Twice'};
    const texts = {busy: 'Loading', duplicate: 'Twice', partial: {contains: 'Wait'}};
    const channel = {async call(c, ...args) {
      commands.push(args);
      return args[0].endsWith('-count') ? ['1'] : args[0] === 'text-visible' ? ['false'] : [];
    }};
    const driver = deviceAgentActions(() => channel, async () => 'running', os, buttons, texts);
    buttons.choice = 'Save';
    texts.busy = 'Done';
    const {app, steps} = session(t, driver);
    for (const options of [{buttonLabels: buttons}, {textLabels: texts}]) {
      assert.throws(() => new NativeSteps(app, options), /configure_labels_on_driver/);
    }
    for (const unknown of ['Save', 'Wait', 'choice', 'Done', 'discard']) {
      assert.throws(() => steps.tapText(unknown), /unmapped_label/);
      assert.throws(() => steps.waitTextGone(unknown), /unmapped_label/);
    }
    assert.throws(() => steps.tapText('Twice'), /ambiguous_label/);
    assert.deepEqual(commands, []);
    await steps.tapText('Discard');
    await steps.waitTextGone('Loading');
    assert.deepEqual(commands, [['button-count', 'Discard'], ['button-tap', 'Discard'],
      ...(os === 'ios' ? [['text-count', 'Loading']] : []), ['text-visible', 'Loading']]);
  });

  test(os + ' rechecks both flags at input and never falls back after a mismatch', async t => {
    const commands = [];
    const channel = {async call(c, ...args) {
      commands.push(args);
      if (args[0] === 'count') return ['1'];
      if (args[0] === 'matches-state') return ['true'];
      throw Error('changed');
    }};
    const {steps} = session(t, {...deviceAgentActions(() => channel, async () => 'running', os), probe: undefined});
    await assert.rejects(steps.tap('confirm', {enabled: true, checked: true}), /operation_failed/);
    assert.deepEqual(commands, [
      ['count', 'confirm'], ['matches-state', 'confirm', '11'], ['count', 'confirm'], ['tap-when', 'confirm', '11'],
    ]);
  });
}

for (const action of ['tap', 'waitId']) {
  test(action + ' rejects alternating states that never hold together', async t => {
    let reads = 0, taps = 0;
    const {steps} = session(t, {async observeTestId() {
      const enabled = ++reads % 2 === 1;
      const snapshot = {enabled, checked: !enabled};
      return [{visible: async () => true, state: async name => snapshot[name],
        matchesState: async when => when.enabled === snapshot.enabled && when.checked === snapshot.checked,
        tap: async () => taps++, tapWhen: async () => taps++}];
    }});
    await assert.rejects(steps[action]('confirm', {enabled: true, checked: true, timeout: 350}), /assertion_failed/);
    assert.ok(reads > 1);
    assert.equal(taps, 0);
  });
}

test('invalid conditions and missing guarded input cannot produce a plain tap', async t => {
  let taps = 0;
  const {steps, events} = session(t, {async observeTestId() {
    return [{matchesState: async () => true, tap: async () => taps++}];
  }});
  for (const options of [{enabled: false}, {cheked: true}, {checked: undefined}, {enabled: 'false'}, []]) {
    await assert.rejects(steps.tap('confirm', options), /invalid_conditions|disabled_tap/);
  }
  assert.deepEqual(events, []);
  await assert.rejects(steps.tap('confirm', {checked: false}), /unsupported_operation/);
  assert.equal(taps, 0);
});

for (const [code, reason] of [['invalid', /unsupported_operation/], ['unsupported', /unsupported_state/],
  ['ambiguous', /ambiguous_test_id/]]) {
  test('a ' + code + ' guard reply is terminal even if another read could pass', async t => {
    let reads = 0, taps = 0;
    const {steps} = session(t, {async observeTestId() {
      return [{
        async matchesState() {
          if (++reads === 1) throw new DeviceReplyError(code);
          return true;
        },
        tap: async () => taps++, tapWhen: async () => taps++,
      }];
    }});
    await assert.rejects(steps.tap('send', {enabled: true, timeout: 500}), reason);
    assert.deepEqual([reads, taps], [1, 0]);
  });
}
