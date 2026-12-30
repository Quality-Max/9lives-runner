const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {parseAppLog, readAppLog, frontWindow, parseDispatcher, dispatcherFocus, launchAgain, driverReasons} = require('../testdata/sdk/android/device-facts.cjs');

test('the fixture grammar is kept in order', () => {
  const log = 'create\ndrawn\nclick send 1 3\n';
  assert.deepEqual(parseAppLog(log), {log: 'read', events: ['create', 'drawn', 'click send 1 3']});
  assert.deepEqual(parseAppLog('create\ndrawn out\nclick sign-in\ncreate\ndrawn in\n').events,
    ['create', 'drawn out', 'click sign-in', 'create', 'drawn in']);
  assert.deepEqual(parseAppLog('create\ndrawn\nclick validate invalid 3\nclick validate valid 16\nclick login 16\n').events,
    ['create', 'drawn', 'click validate invalid 3', 'click validate valid 16', 'click login 16']);
  // A tap the app never handled: the touch landed on `send`, or nowhere watched.
  assert.deepEqual(parseAppLog('create\ndrawn\nfocus in\ntouch down send\ntouch up send\nclick send 1 3\ntouch down other\ntouch cancel other\nfocus out\n').events,
    ['create', 'drawn', 'focus in', 'touch down send', 'touch up send', 'click send 1 3', 'touch down other', 'touch cancel other', 'focus out']);
});

test('anything outside the grammar is counted, never kept', () => {
  const facts = parseAppLog('create\nSent $5 to Ada\nclick send 1 3 Ada\nclick validate maybe 3\ndrawn sideways\ntouch down 540,565\ntouch up Ada\nfocus maybe\n\n');
  assert.deepEqual(facts, {log: 'read', events: ['create'], other: 7});
  assert.doesNotMatch(JSON.stringify(facts), /Sent|Ada|maybe|sideways|540/);
});

test('at most forty events are kept and truncation is explicit', () => {
  const facts = parseAppLog('create\n'.repeat(45));
  assert.equal(facts.events.length, 40);
  assert.equal(facts.truncated, true);
  assert.deepEqual(parseAppLog(''), {log: 'read', events: []});
});

// A stand-in for adb: its answers come from the script's own behaviour.
function fakeAdb(t, body) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-fake-adb-'));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const file = path.join(dir, 'adb');
  fs.writeFileSync(file, `#!/bin/sh\n${body}\n`, {mode: 0o700});
  return file;
}
const posix = {skip: process.platform === 'win32'};

test('a log read names the serial, package and file, and parses the answer', posix, async t => {
  const adb = fakeAdb(t, 'test "$*" = "-s emulator-5554 shell run-as dev.ninelives.fixture cat files/handled" || exit 9\nprintf "create\\ndrawn\\nclick send 1 3\\n"');
  assert.deepEqual(await readAppLog(adb, 'emulator-5554', 'dev.ninelives.fixture'), {log: 'read', events: ['create', 'drawn', 'click send 1 3']});
});

test('a missing log, a stalled read and an unreachable device are facts, not errors', posix, async t => {
  assert.deepEqual(await readAppLog(fakeAdb(t, 'echo "cat: files/handled: No such file or directory" >&2; exit 1'), 's', 'p'), {log: 'missing'});
  assert.deepEqual(await readAppLog(fakeAdb(t, 'exec sleep 5'), 's', 'p', 200), {log: 'timeout'});
  assert.deepEqual(await readAppLog(fakeAdb(t, "echo \"error: device 's' not found\" >&2; exit 1"), 's', 'p'), {log: 'unreachable'});
  assert.deepEqual(await readAppLog(fakeAdb(t, 'head -c 10000 /dev/zero | tr "\\0" "x"'), 's', 'p'), {log: 'oversized'});
  assert.deepEqual(await readAppLog(path.join(os.tmpdir(), '9l-no-such-adb'), 's', 'p'), {log: 'unreachable'});
});

test('the focused window is the app, another one or unknown, never its name', posix, async t => {
  const focus = owner => fakeAdb(t, `printf "  mCurrentFocus=Window{1a2b3c u0 ${owner}/dev.ninelives.fixture.MainActivity}\\n"`);
  assert.equal(await frontWindow(focus('dev.ninelives.fixture'), 's', 'dev.ninelives.fixture'), 'app');
  assert.equal(await frontWindow(focus('com.android.systemui'), 's', 'dev.ninelives.fixture'), 'other');
  assert.equal(await frontWindow(fakeAdb(t, 'printf "  mCurrentFocus=null\\n"'), 's', 'dev.ninelives.fixture'), 'unknown');
  assert.equal(await frontWindow(fakeAdb(t, 'exit 1'), 's', 'dev.ninelives.fixture'), 'unknown');
});

test('a log cut inside its last line says so', () => {
  assert.deepEqual(parseAppLog('create\ndrawn\nfocus'), {log: 'read', events: ['create', 'drawn'], other: 1, partial: true});
  assert.equal(parseAppLog('create\ndrawn').partial, true);
  assert.equal(parseAppLog('create\ndrawn\n').partial, undefined);
});

// The hosted #276 failures: the window manager named the app as focused while
// the dispatcher focused nothing. The dispatcher says why.
test('the dispatcher facts name the focus and the answer to the app\x27s request, never a window', () => {
  const app = 'dev.ninelives.fixture', window = `a1b2 ${app}/${app}.MainActivity`, end = '9l-dispatcher-end\n';
  const entry = result => `    displayId=0, name='${window}' result='${result}'\n`;
  const requested = (result, rest = '  Pointer Capture Requested: false\n') => `  FocusedWindows: <none>\n  FocusRequests:\n${entry(result)}${rest}${end}`;
  assert.deepEqual(parseDispatcher(`  FocusedWindows:\n    displayId=0, name='${window}'\n  FocusRequests:\n${entry('OK')}${end}`, app), {focus: 'app', request: 'ok'});
  assert.deepEqual(parseDispatcher(requested('NOT_VISIBLE'), app), {focus: 'none', request: 'not-visible'});
  assert.deepEqual(parseDispatcher(requested('NO_WINDOW'), app), {focus: 'none', request: 'no-window'});
  assert.deepEqual(parseDispatcher(requested('NOT_FOCUSABLE'), app), {focus: 'none', request: 'not-focusable'});
  assert.deepEqual(parseDispatcher(requested('SOMETHING_NEW'), app), {focus: 'none', request: 'unknown'});
  assert.deepEqual(parseDispatcher(`  FocusedWindows: <none>\n  FocusRequests: <none>\n${end}`, app), {focus: 'none', request: 'none'});
  // A request is missing only when the whole block was seen.
  const foreign = rest => requested('OK', rest).replaceAll(app, 'com.example.secret');
  assert.deepEqual(parseDispatcher(foreign(), app), {focus: 'none', request: 'none'});
  for (const cut of [foreign(''), foreign('--\n'), foreign("    displayId=1, name='c3\n  Next: 1\n"), `  FocusedWindows: <none>\n${end}`, `  FocusedWindows: <none>\n  FocusRequests:\n${end}`])
    assert.deepEqual(parseDispatcher(cut, app), {focus: 'none', request: 'unknown'});
  // An answer without its end is not a reading at all.
  for (const text of ['', end, '  FocusedWindows: <none>\n  FocusRequests: <none>\n', requested('NOT_VISIBLE').replace(end, '')])
    assert.deepEqual(parseDispatcher(text, app), {focus: 'unknown', request: 'unknown'});
  assert.doesNotMatch(JSON.stringify(parseDispatcher(foreign(), app)), /secret|a1b2/);
});

test('one more launch is measured only by readings within its bound', posix, async t => {
  const component = 'dev.ninelives.fixture/.MainActivity';
  const read = "printf \"  FocusedWindows:\\n    displayId=0, name='a1 dev.ninelives.fixture/x'\\n9l-dispatcher-end\\n\"";
  const none = 'printf "  FocusedWindows: <none>\\n9l-dispatcher-end\\n"';
  const answering = (dump, launch = 'echo "Status: ok"') => fakeAdb(t, `case "$*" in\n*"am start -W -n ${component}") ${launch};;\n*"dumpsys input"*) ${dump};;\n*) exit 9;;\nesac`);
  const result = async (adb, options = {focusMs: 700}) => (await launchAgain(adb, 's', component, options)).result;
  assert.equal(await result(answering(read), {}), 'focused');
  assert.equal(await result(answering(none), {focusMs: 3000}), 'unfocused');
  // Failed, cut and late readings prove neither.
  assert.equal(await result(answering('exit 1')), 'unread');
  assert.equal(await result(answering('echo "  FocusedWindows: <none>"')), 'unread');
  assert.equal(await result(answering(`exec sleep 5`)), 'unread');
  assert.equal(await result(answering(none, 'echo "Status: timeout"')), 'not-launched');
  assert.equal(await result(answering(none, 'echo "Error: Activity class does not exist."')), 'not-launched');
  assert.equal(await result(answering(none, 'exit 1')), 'launch-unanswered');
  assert.equal(await result(answering(none, 'true')), 'launch-unanswered');
  assert.deepEqual(await dispatcherFocus(fakeAdb(t, 'exit 1'), 's', 'dev.ninelives.fixture'), {focus: 'unknown', request: 'unknown'});
});

test('the driver\x27s reasons are read from an error or Playwright\x27s copy of it, and nothing else is', () => {
  const chain = (prefix, ...messages) => messages.reduceRight((cause, message) => ({message: prefix + message, cause}), undefined);
  for (const prefix of ['', 'Error: ']) {
    assert.deepEqual(driverReasons(chain(prefix, '9lives target stopped: operation_failed', '9lives Android: open_failed_input_focus', '9lives Android: relaunch_focus_none')),
      {driverReason: 'open_failed_input_focus', driverCause: 'relaunch_focus_none'});
    assert.deepEqual(driverReasons(chain(prefix, 'x', '9lives Android: relaunch_focus_none')), {driverReason: 'relaunch_focus_none'});
  }
  for (const error of [undefined, null, new Error('Sent $5'), chain('', 'x', 'adb: private detail'), chain('', 'x', '9lives Android: a private detail')])
    assert.deepEqual(driverReasons(error), {});
});
