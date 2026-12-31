const {test} = require('node:test');
const assert = require('node:assert/strict');
const {test: base} = require('@playwright/test');
const {TargetApp, targetCapabilities} = require('../dist/targets');
const {deviceAgentActions} = require('../dist/device-agent');
const {validTargetLayer} = require('../dist/target-setup');
const {targetVersion} = require('../dist/protocol');

// A healthy agent on a screen that shows the control. Every probe of it
// answers, so a refused call that were probed would read as the app's fault.
function healthy(platform, replies = {}) {
  const sent = [];
  const channel = {
    locallyClosed: false,
    async call(_, op) {
      sent.push(op);
      if (replies[op]) return replies[op];
      if (op.endsWith('count')) return ['1'];
      if (op === 'ping' || op.endsWith('tap')) return [];
      if (op === 'snapshot' || op.endsWith('visible')) return ['true'];
      if (op === 'text') return ['shown'];
      throw new Error('unexpected ' + op);
    },
  };
  const actions = deviceAgentActions(() => channel, async () => 'running', platform,
    {save: 'Save'}, {part: {contains: 'review'}, start: {prefix: 'Enter'}, details: 'Details'});
  const driver = {version: targetVersion, kind: platform, appId: 'test', capabilities: targetCapabilities, ...actions, async close() {}};
  return {sent, app: new TargetApp(driver, driver, {deadlineMs: Date.now() + 20_000})};
}

function record(t) {
  const layers = [];
  t.mock.method(base, 'step', (_, body) => body());
  t.mock.method(base, 'info', () => ({attach: async (name, value) => {
    if (name === '9l.target-layer') layers.push(JSON.parse(value.body));
  }}));
  return layers;
}

test('a call the native driver refuses names the refusal and never blames the app', async t => {
  const layers = record(t);
  for (const platform of ['android', 'ios']) {
    for (const [name, act, reason] of [
      ['tap on a substring alias', app => app.getByTestId('part').tap(), 'unsupported_operation'],
      ['tap on a prefix alias', app => app.getByTestId('start').tap(), 'unsupported_operation'],
      ['fill on a button alias', app => app.getByTestId('save').fill('private value'), 'unsupported_operation'],
      ['text of a text alias', app => app.getByTestId('details').text(), 'unsupported_operation'],
      ['text assertion on a button alias', app => app.getByTestId('save').toHaveText('Save'), 'unsupported_operation'],
      ['checked state of a button alias', app => app.getByTestId('save').toHaveState('checked', true), 'unsupported_state'],
      ['enabled state of a substring alias', app => app.getByTestId('part').toHaveState('enabled', true), 'unsupported_state'],
      ['control character in a fill', app => app.getByTestId('field').fill('private\nvalue'), 'invalid_value'],
    ]) {
      const {app, sent} = healthy(platform);
      const started = Date.now();
      try {
        await assert.rejects(act(app), error => {
          assert.equal(error.message, '9lives target stopped: ' + reason, `${platform}: ${name}`);
          return true;
        });
        // Not polled to the assertion's bound, not probed, and no input sent.
        assert.ok(Date.now() - started < 2000, `${platform}: ${name}`);
        assert.ok(sent.every(op => op.endsWith('count') || op.endsWith('visible')), `${platform}: ${name}: ${sent}`);
        assert.deepEqual(layers, [], `${platform}: ${name}`);
        // The session stays stopped, as after any failure.
        await assert.rejects(app.getByTestId('save').tap(), new RegExp(reason));
      } finally { await app.close(); }
    }
  }
});

test('a real mismatch on the same screen is still probed and attributed to the app', async t => {
  const layers = record(t);
  for (const platform of ['android', 'ios']) {
    layers.length = 0;
    const {app} = healthy(platform);
    try {
      await assert.rejects(app.getByTestId('field').toHaveText('expected', 300), /assertion_failed/);
      assert.equal(layers.length, 1);
      assert.ok(validTargetLayer(layers[0]));
      assert.deepEqual([layers[0].reason, layers[0].layer, layers[0].agent, layers[0].appTree], ['assertion_failed', 'app', 'alive', 'unread']);
    } finally { await app.close(); }
  }
});
