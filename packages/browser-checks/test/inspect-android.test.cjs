const assert = require('node:assert/strict');
const test = require('node:test');

const { inspectAndroid, inspectAndroidHierarchy, parseUiHierarchy, renderAndroidInspectReport } = require('../dist/inspect-android.js');

const pkg = 'com.example.app';
function node(attributes, children) {
  const merged = {
    text: '', 'resource-id': '', class: 'android.view.View', package: pkg, 'content-desc': '',
    checkable: 'false', clickable: 'false', 'long-clickable': 'false', password: 'false', enabled: 'true', bounds: '[0,0][10,10]',
    ...attributes,
  };
  const text = Object.entries(merged).map(([name, value]) => `${name}="${value}"`).join(' ');
  return children === undefined ? `<node ${text} />` : `<node ${text}>${children.join('')}</node>`;
}
const dump = (...nodes) => `<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0">${node({}, nodes)}</hierarchy>`;
const byLabel = (result, label) => result.controls.find(control => control.label === label);

test('a unique resource ID is stable, with the package prefix removed', () => {
  const result = inspectAndroidHierarchy(dump(
    node({ 'resource-id': `${pkg}:id/save`, clickable: 'true', text: 'Save' }),
    node({ 'resource-id': 'booking_join', clickable: 'true', 'content-desc': 'Join' }),
  ));
  assert.equal(byLabel(result, 'Save').stability, 'stable');
  assert.equal(byLabel(result, 'Save').locator, 'app.getByTestId("save")');
  assert.equal(byLabel(result, 'Join').locator, 'app.getByTestId("booking_join")');
  assert.deepEqual(result.testability, { controls: 2, stable: 2, repeated: 0, copy: 0, none: 0, score: 100 });
});

test('an ID that repeats per list item is reported as repeated, since getByTestId would be ambiguous', () => {
  const card = title => node({ 'resource-id': 'booking_card', clickable: 'true', 'content-desc': title }, [
    node({ 'resource-id': 'booking_join', clickable: 'true', 'content-desc': 'Join' }),
  ]);
  const result = inspectAndroidHierarchy(dump(card('Morning'), card('Evening')));
  assert.equal(result.testability.repeated, 4);
  assert.equal(result.testability.score, 0);
  assert.match(byLabel(result, 'Morning').note, /2 nodes on this screen share this ID/);
});

test('copy-only controls get the narrowest controls alias that resolves uniquely', () => {
  const result = inspectAndroidHierarchy(dump(
    node({ 'content-desc': 'Alerts', class: 'android.view.View' }),
    node({ 'content-desc': 'Alerts', class: 'android.widget.Switch', checkable: 'true', clickable: 'true' }),
    node({ text: 'Next', class: 'android.widget.Button', clickable: 'true' }),
    node({ hint: 'Email', class: 'android.widget.EditText' }),
  ));
  assert.equal(byLabel(result, 'Alerts').locator, '{accessibilityId: "Alerts", className: "android.widget.Switch"}');
  assert.equal(byLabel(result, 'Next').locator, '{text: "Next"}');
  assert.equal(byLabel(result, 'Email').locator, '{hint: "Email"}');
  assert.ok(result.controls.every(control => control.stability === 'copy'));
  assert.match(result.testability.note, /3 are reachable only by their copy/);
});

test('a label on a non-interactive child reaches its control', () => {
  const result = inspectAndroidHierarchy(dump(
    node({ class: 'android.widget.FrameLayout', clickable: 'true' }, [node({ text: 'Sign out', class: 'android.widget.TextView' })]),
  ));
  assert.equal(result.controls[0].stability, 'copy');
  assert.equal(result.controls[0].label, 'Sign out');
  assert.equal(result.controls[0].locator, '{text: "Sign out"}');
});

test('a control with no handle or only a shared label is reachable by coordinates only, and ranks first', () => {
  const result = inspectAndroidHierarchy(dump(
    node({ 'resource-id': 'ok', clickable: 'true', text: 'OK' }),
    node({ clickable: 'true', bounds: '[1,2][3,4]' }),
    node({ clickable: 'true', 'content-desc': 'More' }),
    node({ clickable: 'true', 'content-desc': 'More' }),
  ));
  assert.deepEqual(result.controls.map(control => control.stability), ['none', 'none', 'none', 'stable']);
  assert.match(result.controls[0].note, /no ID, text, description or hint/);
  assert.match(result.controls[1].note, /shared with other nodes/);
  assert.equal(result.testability.score, 25);
  assert.match(renderAndroidInspectReport(result), /\(unlabelled, \[1,2\]\[3,4\]\)/);
});

test('matching is package-scoped and another package is filtered out on request', () => {
  const xml = dump(
    node({ 'resource-id': 'save', clickable: 'true', text: 'Save' }),
    node({ 'resource-id': 'save', clickable: 'true', text: 'Allow', package: 'com.android.permissioncontroller' }),
  );
  const all = inspectAndroidHierarchy(xml);
  assert.deepEqual(all.apps, ['com.android.permissioncontroller', pkg]);
  assert.ok(all.controls.every(control => control.stability === 'stable'));
  const only = inspectAndroidHierarchy(xml, { package: pkg });
  assert.equal(only.controls.length, 1);
  assert.match(inspectAndroidHierarchy(xml, { package: 'com.other.app' }).warnings[0], /No node of com.other.app/);
});

test('escaped and multi-line labels are decoded, then flattened for display only', () => {
  const [, , label] = parseUiHierarchy(dump(node({}, [node({ 'content-desc': 'Morning&#10;18:00 &amp; &quot;Room 2&quot;', clickable: 'true' })])));
  assert.equal(label.description, 'Morning\n18:00 & "Room 2"');
  const result = inspectAndroidHierarchy(dump(node({ 'content-desc': 'Morning&#10;18:00', clickable: 'true' })));
  assert.equal(result.controls[0].label, 'Morning ⏎ 18:00');
  assert.equal(result.controls[0].locator, '{accessibilityId: "Morning\\n18:00"}');
  assert.throws(() => parseUiHierarchy('ERROR: null root node returned by UiTestAutomationBridge.'), /no UI hierarchy/);
});

test('an empty screen warns instead of scoring', () => {
  const result = inspectAndroidHierarchy(dump(node({ text: 'Loading…' })));
  assert.equal(result.testability.controls, 0);
  assert.match(result.warnings[0], /No tappable, checkable or editable controls/);
});

const fakeExec = (responses) => {
  const calls = [];
  return { calls, exec: async (file, args) => { calls.push(args); return responses.shift(); } };
};

test('inspectAndroid picks the only ready device and strips the dump trailer', async () => {
  const xml = dump(node({ 'resource-id': 'save', clickable: 'true', text: 'Save' }));
  const { calls, exec } = fakeExec([
    { status: 0, stdout: 'List of devices attached\nemulator-5554\tdevice\nemulator-5556\toffline\n\n', stderr: '' },
    { status: 0, stdout: `${xml}UI hierchary dumped to: /dev/tty\n`, stderr: '' },
  ]);
  const result = await inspectAndroid({}, { exec, adb: 'adb' });
  assert.deepEqual(calls[1], ['-s', 'emulator-5554', 'exec-out', 'uiautomator', 'dump', '/dev/tty']);
  assert.equal(result.testability.stable, 1);
});

test('inspectAndroid refuses an ambiguous device choice and explains dump failures', async () => {
  const two = fakeExec([{ status: 0, stdout: 'List of devices attached\na\tdevice\nb\tdevice\n', stderr: '' }]);
  await assert.rejects(inspectAndroid({}, { exec: two.exec, adb: 'adb' }), /2 devices are attached; choose one with --serial/);
  const idle = fakeExec([{ status: 0, stdout: 'ERROR: could not get idle state.\n', stderr: '' }]);
  await assert.rejects(inspectAndroid({ serial: 'emulator-5554' }, { exec: idle.exec, adb: 'adb' }), /kept animating/);
  const busy = fakeExec([{ status: 0, stdout: 'ERROR: null root node returned by UiTestAutomationBridge.\n', stderr: '' }]);
  await assert.rejects(inspectAndroid({ serial: 'emulator-5554' }, { exec: busy.exec, adb: 'adb' }), /another automation session/);
  await assert.rejects(inspectAndroid({ serial: 'a b' }, { adb: 'adb' }), /not an adb serial/);
  await assert.rejects(inspectAndroid({ serial: 'x', package: 'not a package' }, { adb: 'adb' }), /not an Android package name/);
});

test("a field's typed text is never a label or an alias, and long labels are not quoted", () => {
  const result = inspectAndroidHierarchy(dump(
    node({ class: 'android.widget.EditText', text: 'hunter2', password: 'true', hint: 'Password' }),
    node({ class: 'android.widget.EditText', text: 'typed value' }),
    node({ clickable: 'true', 'content-desc': 'x'.repeat(201) }),
  ));
  assert.equal(result.controls.some(control => JSON.stringify(control).includes('hunter2') || JSON.stringify(control).includes('typed value')), false);
  assert.equal(byLabel(result, 'Password').locator, '{hint: "Password"}');
  assert.deepEqual(result.controls.map(control => control.stability), ['none', 'none', 'copy']);
  assert.match(result.warnings.join(' '), /password field/);
});

test('a row with its own caption beside a switch is ranked with the switch; an uncaptioned wrapper is not', () => {
  const result = inspectAndroidHierarchy(dump(
    node({ clickable: 'true', class: 'android.widget.LinearLayout' }, [
      node({ text: 'Alerts', class: 'android.widget.TextView' }),
      node({ 'resource-id': 'push_switch', class: 'android.widget.Switch', checkable: 'true', clickable: 'true' }),
    ]),
    node({ clickable: 'true', class: 'android.widget.FrameLayout' }, [
      node({ 'resource-id': 'save', class: 'android.widget.Button', clickable: 'true', text: 'Save' }),
    ]),
  ));
  assert.deepEqual(result.controls.map(control => [control.stability, control.label]),
    [['copy', 'Alerts'], ['stable', ''], ['stable', 'Save']]);
  assert.equal(result.testability.score, 67);
});

test('testIds counts every test ID on the window, interactive or not, package-scoped', () => {
  const result = inspectAndroidHierarchy(dump(
    node({ 'resource-id': 'booking_card', clickable: 'true' }, [node({ 'resource-id': 'booking_join', clickable: 'true' })]),
    node({ 'resource-id': 'booking_card', clickable: 'true' }, [node({ 'resource-id': 'booking_join', clickable: 'true' })]),
    node({ 'resource-id': `${pkg}:id/home.title`, text: 'Welcome' }),
    node({ 'resource-id': 'android:id/content' }),
    node({ 'resource-id': 'other', package: 'com.android.systemui' }),
  ), { package: pkg });
  assert.deepEqual(result.testIds, { booking_card: 2, booking_join: 2, 'home.title': 1 });
  assert.equal(result.testIdsTruncated, undefined);
});

test('a failed device listing is reported as adb failing, not as no device attached', async () => {
  const listing = (status, stdout, stderr) => fakeExec([{ status, stdout, stderr }]);
  const failed = listing(1, '', '* daemon not running; starting now at tcp:5037\nadb: failed to check server version: \u001b[31mcannot connect to daemon\n');
  await assert.rejects(inspectAndroid({}, { exec: failed.exec, adb: 'adb' }), (error) => {
    assert.match(error.message, /^adb devices failed: adb: failed to check server version: .*cannot connect to daemon; run adb kill-server/);
    assert.doesNotMatch(error.message, /no device|daemon not running|\u001b/);
    return true;
  });
  assert.equal(failed.calls.length, 1, 'nothing is dumped after a failed listing');
  // Even when stdout names a device, a failed listing is not trusted.
  const partial = listing(null, 'List of devices attached\nemulator-5554\tdevice\n', 'x'.repeat(5_000));
  await assert.rejects(inspectAndroid({}, { exec: partial.exec, adb: 'adb' }), (error) => /^adb devices failed: x+;/.test(error.message) && error.message.length < 300);
  // Control: a listing that worked and is empty still means no device.
  const none = listing(0, 'List of devices attached\n\n', '* daemon started successfully\n');
  await assert.rejects(inspectAndroid({}, { exec: none.exec, adb: 'adb' }), /^Error: no device is attached and ready/);
});

test('a time limit that is not a finite number is refused before adb runs; a finite one is bounded', async () => {
  for (const timeoutMs of ['soon', '5000', Number.NaN, Number.POSITIVE_INFINITY, null, {}]) {
    const { calls, exec } = fakeExec([]);
    await assert.rejects(inspectAndroid({ serial: 'x', timeoutMs }, { exec, adb: 'adb' }), /timeoutMs must be a finite number/);
    assert.equal(calls.length, 0);
  }
  for (const [timeoutMs, used] of [[undefined, 30_000], [1, 1_000], [5_000, 5_000], [1e9, 120_000]]) {
    let seen;
    const exec = async (_file, _args, limit) => { seen = limit; return { status: 0, stdout: dump(), stderr: '' }; };
    await inspectAndroid({ serial: 'x', timeoutMs }, { exec, adb: 'adb' });
    assert.equal(seen, used);
  }
});

test('a hierarchy of 20,000 controls is ranked without a scan per control', () => {
  const rows = Array.from({ length: 20_000 }, (_, index) => `<node class="Row" package="${pkg}" clickable="true" content-desc="row ${index >> 1}"/>`);
  const started = performance.now();
  const result = inspectAndroidHierarchy(`<hierarchy>${rows.join('')}<node class="Row" package="${pkg}" clickable="true" content-desc="only"/></hierarchy>`);
  const elapsed = performance.now() - started;
  assert.equal(result.testability.none, 20_000);
  assert.equal(result.testability.copy, 1);
  // Counting per control took over 9 s on a fast machine; counting once takes well under 1 s.
  assert.ok(elapsed < 5_000, `took ${Math.round(elapsed)} ms`);
});
