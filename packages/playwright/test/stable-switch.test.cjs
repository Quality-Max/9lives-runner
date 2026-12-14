const {test} = require('node:test');
const assert = require('node:assert/strict');
const {setSwitchWhenStable, StableSwitchError} = require('../dist/ios');

// A synthetic scrollable form: a 390x844 point viewport, a fixed footer
// along the bottom and one switch row that a scroll brings up from under it.
const viewport = {width: 390, height: 844};
const footer = {kind: 'Other', id: 'form-footer', label: 'Save', x: 0, y: 764, width: 390, height: 80, enabled: true, scrollable: false, clickable: false};
const row = y => ({kind: 'Switch', id: 'notify-switch', label: 'Notifications', x: 323, y, width: 51, height: 31, enabled: true, scrollable: false, clickable: false});
const context = (ms = 10_000) => ({signal: AbortSignal.timeout(ms), deadlineMs: Date.now() + ms});
const fast = {intervalMs: 20, settleMs: 2000, verifyMs: 300};

// The fake plays one snapshot per read and keeps returning the last one.
// A touch toggles the switch only when it lands inside the switch where
// the app currently draws it, like a real hit test. `readDelay(i)` and
// `stateDelay(i)` slow the i-th geometry or state read; `ignoreAbort` makes a
// slow read complete late instead of honoring its signal. `flipAtRead`
// changes the state outside our control when that geometry read happens.
const pause = (ms, signal, ignoreAbort) => new Promise((resolve, reject) => {
  const timer = setTimeout(resolve, ms);
  if (!ignoreAbort && signal) signal.addEventListener('abort', () => { clearTimeout(timer); reject(signal.reason); }, {once: true});
});
function form(frames, {checked = false, toggles = true, readDelayMs = 0, readDelay, stateDelay, ignoreAbort = false, flipAtRead, handles = 1} = {}) {
  const state = {checked, reads: 0, stateReads: 0, touches: [], current: undefined, contexts: []};
  const driver = {
    async viewport() { return viewport; },
    async screenElements(c) {
      state.contexts.push(c);
      const ms = readDelay ? readDelay(state.reads) : readDelayMs;
      if (ms) await pause(ms, c.signal, ignoreAbort);
      const frame = frames[Math.min(state.reads, frames.length - 1)];
      if (state.reads === flipAtRead) state.checked = !state.checked;
      state.reads++;
      state.current = frame.find(e => e.id === 'notify-switch');
      return frame.map(e => ({...e}));
    },
    async touch(point) {
      state.touches.push(point);
      const r = state.current;
      if (toggles && r && r.enabled && point.x >= r.x && point.x < r.x + r.width && point.y >= r.y && point.y < r.y + r.height) state.checked = !state.checked;
    },
    async observeTestId() {
      return Array.from({length: handles}, () => ({state: async (name, c) => {
        assert.equal(name, 'checked');
        const ms = stateDelay ? stateDelay(state.stateReads) : 0;
        state.stateReads++;
        if (ms) await pause(ms, c.signal, ignoreAbort);
        return state.checked;
      }}));
    },
  };
  return {driver, state};
}
const rejects = async (promise, code, touched) => {
  await assert.rejects(promise, error => error instanceof StableSwitchError && error.code === code && error.touched === touched);
};

test('moving-then-stable: waits for the row to settle above the footer, touches once and verifies', async () => {
  const ys = [812, 781, 757, 738, 726, 721, 720, 720, 720];
  const {driver, state} = form(ys.map(y => [row(y), footer]));
  // The snapshot taken right after the scroll and the next one disagree by
  // more than a three-point guard, and the first is still under the footer.
  assert.ok(Math.abs(ys[1] - ys[0]) > 3);
  assert.ok(ys[0] + 31 > footer.y);
  const result = await setSwitchWhenStable(driver, {id: 'notify-switch', to: true, occluders: ['form-footer'], ...fast}, context());
  assert.deepEqual(state.touches, [{x: 348, y: 735}]);
  assert.equal(state.checked, true);
  // 721, 720, 720 agree within the default one-point tolerance.
  assert.equal(result.reads, 8);
  assert.deepEqual(result.point, {x: 348, y: 735});
  assert.equal(result.before, false);
  assert.equal(result.after, true);
  assert.deepEqual(Object.keys(result).sort(), ['after', 'before', 'point', 'reads', 'waitedMs']);
});

test('never-stable negative control: expires without touching', async () => {
  const {driver, state} = form(Array.from({length: 400}, (_, i) => [row(i % 2 ? 720 : 724), footer]));
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, occluders: ['form-footer'], ...fast, settleMs: 300}, context()), 'geometry_unstable', false);
  assert.equal(state.touches.length, 0);
  assert.ok(state.reads > 3);
});

test('a slow drift inside the tolerance per read never counts as stable', async () => {
  const {driver, state} = form(Array.from({length: 400}, (_, i) => [row(700 - i), footer]));
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, tolerance: 1, ...fast, settleMs: 300}, context()), 'geometry_unstable', false);
  assert.equal(state.touches.length, 0);
});

test('a stable switch under the footer, the keyboard or the viewport edge is refused', async () => {
  const keyboard = {kind: 'Keyboard', id: '', label: '', x: 0, y: 500, width: 390, height: 344, enabled: true, scrollable: false, clickable: false};
  for (const [frame, occluders] of [[[row(750), footer], ['form-footer']], [[row(600), keyboard], []], [[row(830)], []], [[row(-10)], []]]) {
    const {driver, state} = form([frame]);
    await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, occluders, ...fast}, context()), 'occluded', false);
    assert.equal(state.touches.length, 0);
  }
});

test('ambiguity, a changed identity, a lost or disabled switch are refused before any touch', async () => {
  const cases = [
    [[[row(720), row(400), footer]], {}, 'ambiguous_control'],
    [[[row(720), footer]], {handles: 2}, 'ambiguous_control'],
    [[[row(740)], [row(730)], [{...row(720), label: 'Marketing'}]], {}, 'changed_identity'],
    [[[{...row(720), kind: 'Button'}]], {}, 'changed_identity'],
    [[[row(740)], [footer]], {}, 'missing_control'],
    [[[{...row(720), enabled: false}]], {}, 'disabled_control'],
  ];
  for (const [frames, options, code] of cases) {
    const {driver, state} = form(frames, options);
    await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast}, context()), code, false);
    assert.equal(state.touches.length, 0, code);
  }
});

test('a snapshot older than maxAgeMs is not used for a touch', async () => {
  const {driver, state} = form([[row(720)]], {readDelayMs: 60});
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast, maxAgeMs: 20}, context()), 'stale_geometry', false);
  assert.equal(state.touches.length, 0);
});

test('an unchanged state after the touch fails once and is never retried', async () => {
  const {driver, state} = form([[row(720)]], {toggles: false});
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast}, context()), 'state_not_verified', true);
  assert.equal(state.touches.length, 1);
});

test('verification rejects a replaced, missing or ambiguous switch after exactly one touch', async () => {
  for (const [frame, code] of [
    [[{...row(720), label: 'Marketing'}], 'changed_identity'],
    [[{...row(720), kind: 'Button'}], 'changed_identity'],
    [[footer], 'missing_control'],
    [[row(720), row(400)], 'ambiguous_control'],
  ]) {
    // Even a transient replacement at verification must not become a pass on retry.
    const stable = [row(720)];
    const {driver, state} = form([stable, stable, stable, frame, stable]);
    await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast}, context()), code, true);
    assert.equal(state.checked, true);
    assert.equal(state.touches.length, 1);
  }
});

test('verification preserves missing and duplicate handle errors after the touch', async () => {
  for (const [count, code] of [[0, 'missing_control'], [2, 'ambiguous_control']]) {
    const {driver, state} = form([[row(720)]]);
    const observe = driver.observeTestId;
    let first = true;
    driver.observeTestId = async (...args) => {
      const handles = await observe(...args);
      if (!state.touches.length || !first) return handles;
      first = false;
      return Array(count).fill(handles[0]);
    };
    await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast}, context()), code, true);
    assert.equal(state.touches.length, 1);
  }
});

test('a switch already in the requested state is not touched or read', async () => {
  const {driver, state} = form([[row(720)]], {checked: true});
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast}, context()), 'already_in_state', false);
  assert.equal(state.touches.length, 0);
  assert.equal(state.reads, 0);
});

test('the wait leaves the verification bound inside the context deadline', async () => {
  const {driver, state} = form(Array.from({length: 400}, (_, i) => [row(i % 2 ? 720 : 730)]));
  const started = Date.now();
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, intervalMs: 20, settleMs: 30_000, verifyMs: 500}, context(800)), 'geometry_unstable', false);
  assert.ok(Date.now() - started < 800);
  assert.equal(state.touches.length, 0);
  const aborted = form([[row(720)]]);
  const controller = new AbortController(); controller.abort();
  await assert.rejects(setSwitchWhenStable(aborted.driver, {id: 'notify-switch', to: true}, {signal: controller.signal, deadlineMs: Date.now() + 1000}));
  assert.equal(aborted.state.touches.length, 0);
});

test('invalid options and incomplete drivers fail before reading the device', async () => {
  const {driver, state} = form([[row(720)]]);
  for (const options of [{id: 'bad id', to: true}, {id: 'notify-switch'}, {id: 'notify-switch', to: true, stableReads: 1},
    {id: 'notify-switch', to: true, tolerance: 5}, {id: 'notify-switch', to: true, occluders: ['notify-switch']},
    {id: 'notify-switch', to: true, intervalMs: 1.5}, {id: 'notify-switch', to: true, maxAgeMs: 0}]) {
    await rejects(setSwitchWhenStable(driver, options, context()), 'invalid_value', false);
  }
  const {touch, ...noTouch} = driver;
  await rejects(setSwitchWhenStable(noTouch, {id: 'notify-switch', to: true}, context()), 'unsupported_operation', false);
  assert.equal(state.reads, 0);
  assert.equal(state.touches.length, 0);
});

test('geometry reads carry the settle deadline and a hanging read expires without a touch', async () => {
  const {driver, state} = form([[row(720)]], {readDelay: i => i === 1 ? 60_000 : 0});
  const started = Date.now();
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast, settleMs: 200}, context()), 'geometry_unstable', false);
  assert.ok(Date.now() - started < 1000);
  assert.ok(state.contexts.every(c => c.deadlineMs <= started + 200 + 50));
  assert.equal(state.contexts[1].signal.aborted, true);
  assert.equal(state.touches.length, 0);
});

test('the local abort signal expires a hung read even when the wall clock lags', async t => {
  const now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const {driver, state} = form([[row(720)]], {readDelayMs: 60_000});
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast, settleMs: 100}, context()), 'geometry_unstable', false);
  assert.equal(state.contexts[0].signal.aborted, true);
  assert.equal(state.touches.length, 0);
});

test('a geometry read that completes after the settle bound decides nothing', async () => {
  const {driver, state} = form([[row(720)]], {readDelay: i => i === 2 ? 300 : 0, ignoreAbort: true});
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast, settleMs: 200, maxAgeMs: 2000}, context()), 'geometry_unstable', false);
  assert.equal(state.reads, 3);
  assert.equal(state.touches.length, 0);
});

test('the settle bound is rechecked after the last read, immediately before the touch', async () => {
  // Stable geometry, but the state re-read before the touch ends past the bound.
  const {driver, state} = form([[row(720)]], {stateDelay: i => i === 1 ? 300 : 0, ignoreAbort: true});
  await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast, settleMs: 200, maxAgeMs: 2000}, context()), 'geometry_unstable', false);
  assert.equal(state.stateReads, 2);
  assert.equal(state.touches.length, 0);
});

test('a state that changes while settling is refused before the touch', async () => {
  for (const flipAtRead of [0, 2]) {
    const {driver, state} = form([[row(740)], [row(720)]], {flipAtRead});
    await rejects(setSwitchWhenStable(driver, {id: 'notify-switch', to: true, ...fast}, context()), 'state_changed', false);
    assert.equal(state.touches.length, 0);
    assert.equal(state.checked, true);
  }
});

test('a state read that answers after the verify bound does not verify the touch', async () => {
  // The touch did set the switch, but the only read reporting it came late.
  const late = form([[row(720)]], {stateDelay: i => i >= 2 ? 500 : 0, ignoreAbort: true});
  await rejects(setSwitchWhenStable(late.driver, {id: 'notify-switch', to: true, ...fast, verifyMs: 200}, context()), 'state_not_verified', true);
  assert.equal(late.state.checked, true);
  assert.equal(late.state.touches.length, 1);
  // A read that hangs is cut at the verify bound, still with one touch.
  const hung = form([[row(720)]], {stateDelay: i => i >= 2 ? 60_000 : 0});
  const started = Date.now();
  await rejects(setSwitchWhenStable(hung.driver, {id: 'notify-switch', to: true, ...fast, verifyMs: 200}, context()), 'state_not_verified', true);
  assert.ok(Date.now() - started < 1500);
  assert.equal(hung.state.touches.length, 1);
});

test('read-only stable bounds preserve the disabled row flag and never send a touch', async () => {
  const {waitForStableSwitchBounds} = require('../dist/ios');
  const frame = y => [{...row(y), enabled: false}, footer];
  const {driver, state} = form([frame(770), frame(650), frame(630)]);
  const result = await waitForStableSwitchBounds(driver, {id: 'notify-switch', occluders:['form-footer'], intervalMs:20}, context());
  assert.deepEqual(result.rect, {x:323, y:630, width:51, height:31});
  assert.equal(result.enabled, false);
  assert.equal(result.checked, false);
  assert.equal(result.reads, 5);
  assert.equal(state.touches.length, 0);
  assert.equal('label' in result, false);
});
