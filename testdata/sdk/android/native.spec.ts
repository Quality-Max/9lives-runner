import {createTargetTest, type TargetDriver} from '@9l/playwright';
import {androidDefaults, androidTargetDriver} from '@9l/playwright/android';
import {readFileSync, writeFileSync} from 'node:fs';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {setTimeout as delay} from 'node:timers/promises';
import {resolve} from 'node:path';
// Which window had input focus, and the fixture app's own log (device-facts.cjs).
import {dispatcherFocus, frontWindow, launchAgain, readAppLog} from './device-facts.cjs';

const mode = process.env.NINELIVES_ANDROID_CASE ?? 'healthy';
// Attached-device mode (scripts/android-phone-smoke.cjs): the fixture app was
// installed with installInPlace; the serial stays in the environment.
const attachedSerial = process.env.NINELIVES_ANDROID_SERIAL;
const biometric = mode.startsWith('biometric');
const fixtureMode = attachedSerial ? 'phone-a' : mode === 'cancel' ? 'blocked' : mode === 'failure-capture' ? 'defect' : biometric ? 'biometric' : ['defect', 'state-defect', 'missing', 'ambiguous', 'blocked', 'install-fail', 'semantics', 'semantics-defect', 'semantics-delayed', 'focus'].includes(mode) ? mode : 'healthy';
const fixture = JSON.parse(readFileSync(resolve(__dirname, `../../../.context/android-fixture/${fixtureMode}/build.json`), 'utf8'));
let native: TargetDriver;
const test = createTargetTest({native: target => native = androidTargetDriver({
  appId: target.appId,
  // sdkRoot is omitted: the driver discovers it as `9l doctor --android` does.
  toolsRoot: resolve(__dirname, mode === 'version' ? '../../../.context/android-bad-version' : '../../../tools/android'),
  ...(attachedSerial ? {deviceSerial: attachedSerial, apkSHA256: fixture.apkSHA256} : {
    avd: mode === 'unavailable' ? '9l_missing_avd' : biometric ? process.env.NINELIVES_ANDROID_BIOMETRIC_AVD! : process.env.NINELIVES_ANDROID_AVD ?? 'QualityMax_API_35',
    // A dedicated AVD prepared by `npx 9l-prepare-biometric-avd`.
    ...(biometric ? {biometrics: {snapshot: process.env.NINELIVES_ANDROID_BIOMETRIC_SNAPSHOT ?? '9l-biometric'}} : {}),
    apk: fixture.apk, apkSHA256: mode === 'digest' ? '0'.repeat(64) : fixture.apkSHA256,
  }),
  appPackage: fixture.appPackage, activity: fixture.activity,
  // Opt-in diagnostics and declared requirements for their qualification cases.
  ...(mode === 'diagnostics' || mode === 'phone-diagnostics' ? {diagnostics: {gestures: true}} : {}),
  ...(mode === 'failure-capture' ? {diagnostics: {failureCapture: true}} : {}),
  ...(mode === 'phone-healthy' ? {expected: {versionCode: '7', versionName: '1.4.0', signerSHA256: process.env.NINELIVES_ANDROID_SIGNER}} : {}),
  ...(mode === 'phone-dirty-recovered' ? {recovery: {back: 2}} : {}),
  ...(mode === 'phone-posture' ? {requires: {posture: 'opened'}} : {}),
  ...(mode === 'phone-width' ? {requires: {minWidthDp: 600}} : {}),
  ...(mode === 'width-mismatch' ? {requires: {minWidthDp: 10000}} : {}),
  ...(mode === 'version-mismatch' ? {expected: {versionCode: '999'}} : {}),
  // The accessibility shapes a Flutter app reports: a hint-only field and
  // parts of a merged multi-line label (one with regex metacharacters).
  ...(mode.startsWith('semantics') ? {controls: {
    email: {hint: 'Email address', className: 'android.widget.EditText'},
    unread: {accessibilityIdContains: '3 unread'},
    inboxTab: {accessibilityIdSuffix: 'Tab 2 of 4 (new)'},
    otherTab: {accessibilityIdSuffix: 'Tab 3 of 4 (new)'},
  }} : {}),
})}).extend({
  page: async () => { throw new Error('native requested a browser page'); },
  context: async () => { throw new Error('native requested a browser context'); },
  browser: async () => { throw new Error('native requested a browser'); },
});

// Qualification-only read facts per route: how many reads, how many did not
// answer, the slowest, and for lookups how many matched nothing. No bodies.
type ReadTiming = Record<string, {count: number; errors: number; maxMs: number; empty?: number}>;
function observeRead(readTiming: ReadTiming, url: string, pending: Promise<Response>) {
  const route = url.endsWith('/elements') ? 'find' : url.endsWith('/text') ? 'text' : url.endsWith('/displayed') ? 'visible' : /\/attribute\/(enabled|checked)$/.test(url) ? 'state' : '';
  if (!route) return;
  const timing = readTiming[route] ??= {count: 0, errors: 0, maxMs: 0, ...(route === 'find' ? {empty: 0} : {})};
  const started = Date.now();
  timing.count++;
  void pending.then(async response => {
    timing.maxMs = Math.max(timing.maxMs, Date.now() - started);
    if (route !== 'find') return;
    // Cloned before the driver reads the answer; only the match count is used.
    try { const found = (await response.clone().json()).value; if (Array.isArray(found) && !found.length) timing.empty!++; } catch { /* no usable answer */ }
  }, () => { timing.errors++; timing.maxMs = Math.max(timing.maxMs, Date.now() - started); });
}
// #276: how long each element click request took to answer, in order (at most
// eight): a fill's focus click and a tap alike. Durations only, no bodies.
function observeClick(clickMs: number[], url: string, init: RequestInit | undefined, pending: Promise<Response>) {
  if (!/\/element\/[^/]+\/click$/.test(url) || init?.method !== 'POST') return;
  const sent = Date.now();
  void pending.then(() => { if (clickMs.length < 8) clickMs.push(Date.now() - sent); }, () => {});
}

// #276: after a failure, while the emulator is still up: what the input
// dispatcher focuses and how it answered the app's focus request. When a
// relaunch never got focus, also whether one more launch would have brought
// it: a measurement after the outcome, read after the app's own log.
async function inputFacts(serial: string, stopReason: string, driverReason: string) {
  if (!serial || !stopReason || attachedSerial) return {};
  const adb = resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb');
  const dispatcher = await dispatcherFocus(adb, serial, fixture.appPackage);
  return {dispatcher, ...(driverReason === 'relaunch_focus_none'
    ? {secondLaunch: await launchAgain(adb, serial, `${fixture.appPackage}/${fixture.activity}`)} : {})};
}

// failure-capture: the fixture captures and then closes the driver after the
// test body, so whether the emulator stopped is read after that teardown.
// Playwright runs a suite's afterAll after the test's fixtures are torn
// down, also after a failure.
let captureSerial = '';
if (mode === 'failure-capture') test.afterAll(async () => {
  const facts = process.env.NINELIVES_ANDROID_PROBE;
  if (!facts) return;
  let deviceStopped = false;
  if (captureSerial) {
    try { await promisify(execFile)(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), ['-s', captureSerial, 'get-state'], {timeout: 1000, maxBuffer: 1024}); }
    catch { deviceStopped = true; }
  }
  writeFileSync(facts, JSON.stringify({...JSON.parse(readFileSync(facts, 'utf8')), deviceStopped, stoppedAfterTeardown: true}));
});

// @9l-requirement QUA-2204
test('native transfer has fresh exact text and state', async ({app}) => {
  // Qualification-only transport probe: no server bodies, hierarchy or device logs.
  // Fault injection holds the real click response until abort. Appium can
  // acknowledge dispatch before the app finishes its onClick handler.
  // Cancellation waits for the app's marker, never a timer before dispatch.
  const originalFetch = globalThis.fetch;
  let stopReason = '', driverReason = '';
  let serial = '', started = false, clickDispatches = 0;
  let front: 'app' | 'other' | 'unknown' | '' = '';
  // #280: when the marker is not seen, these tell apart a click the device had
  // not performed yet, one it performed that never ran the app's handler, and
  // marker checks that were too slow or could not reach the app. `ack` is the
  // held click request's real answer; `front` is read only without a marker.
  const markerProbe = {checks: 0, missing: 0, timedOut: 0, unreachable: 0, seenMs: -1, checksAtStop: -1, stopMs: -1,
    ack: 'none' as 'none' | 'answered' | 'refused' | 'failed', ackMs: -1, front: '' as 'app' | 'other' | 'unknown' | ''};
  let dispatchedAt = 0;
  // The send button's element references, from its own lookups: fill also
  // taps the fields it focuses, and only a tap on send counts as the
  // transfer's dispatch.
  const sendRefs = new Set<string>();
  const readTiming: ReadTiming = {};
  const clickMs: number[] = [];
  const sdk = androidDefaults().sdkRoot ?? '';
  const command = promisify(execFile);
  let probe: Promise<void> | undefined;
  globalThis.fetch = async (input, init) => {
    const url = String(input);
    if (url.endsWith('/session') && init?.method === 'POST') {
      serial = JSON.parse(String(init.body)).capabilities.alwaysMatch['appium:udid'];
    }
    let pending = originalFetch(input, init);
    if (url.endsWith('/elements') && init?.method === 'POST' && String(init.body).includes('\\\\Qsend\\\\E')) {
      pending = pending.then(async response => {
        try {
          const found = (await response.clone().json()).value;
          if (Array.isArray(found)) for (const element of found) sendRefs.add(element['element-6066-11e4-a52e-4f735466cecf']);
        } catch { /* a lookup that did not answer names no button */ }
        return response;
      });
    }
    observeRead(readTiming, url, pending);
    observeClick(clickMs, url, init, pending);
    if (/\/element\/[^/]+\/click$/.test(url) && init?.method === 'POST' && sendRefs.has(/\/element\/([^/]+)\/click$/.exec(url)![1])) {
      clickDispatches++;
      dispatchedAt = Date.now();
      if (mode === 'cancel' || mode === 'blocked') probe = (async () => {
        for (let i = 0; i < 80; i++) {
          try {
            await command(resolve(sdk, 'platform-tools/adb'), ['-s', serial, 'shell', 'run-as', fixture.appPackage, 'test', '-f', 'files/started'], {timeout: 1000, maxBuffer: 1024});
            markerProbe.checks++;
            markerProbe.seenMs = Date.now() - dispatchedAt;
            started = true;
            if (mode === 'cancel') app.cancel();
            return;
          } catch (error) {
            // Classified by how the check ended; its output is not kept. A
            // plain exit 1 with no output is `test -f` not finding the file.
            const e = error as {killed?: boolean; code?: unknown; stdout?: unknown; stderr?: unknown};
            markerProbe.checks++;
            if (e.killed) markerProbe.timedOut++;
            else if (e.code === 1 && !String(e.stdout ?? '').trim() && !String(e.stderr ?? '').trim()) markerProbe.missing++;
            else markerProbe.unreachable++;
            await delay(50);
          }
        }
      })();
      if (mode === 'cancel' || mode === 'blocked') {
        // Hold both acknowledgements and errors: this control specifically
        // injects an unresponsive transport after a real native dispatch.
        void pending.then(response => { markerProbe.ack = response.ok ? 'answered' : 'refused'; markerProbe.ackMs = Date.now() - dispatchedAt; },
          () => { if (markerProbe.ack === 'none') { markerProbe.ack = 'failed'; markerProbe.ackMs = Date.now() - dispatchedAt; } });
        const signal = init?.signal;
        await new Promise<never>((_, reject) => {
          const aborted = () => reject(new Error('synthetic stalled transport aborted'));
          if (signal?.aborted) aborted();
          else signal?.addEventListener('abort', aborted, {once: true});
        });
      }
    }
    return pending;
  };
  try {
  await app.open({timeoutMs: 180000});
  if (mode === 'disconnect') await native.close();
  // Allow the full native reset budget for input focus after cold relaunch.
  // An attached phone keeps its app data and the fields are refilled below.
  if (!attachedSerial) await app.reset();
  await app.getByTestId('recipient').fill('Ada', {timeoutMs: 20000});
  await app.getByTestId('amount').fill('5', {timeoutMs: 20000});
  // A fill aimed at a button must fail without touching it: a tap would send.
  if (mode === 'misfill') await app.getByTestId('send').fill('5', {timeoutMs: 20000});
  // Strict mutations must reject missing/ambiguous controls before dispatch.
  if (mode === 'missing' || mode === 'ambiguous') await app.getByTestId('send').tap();
  if (mode === 'agent-lost') {
    // The UiAutomator2 server is stopped under a live session, from outside
    // the driver. The next operation cannot reach its control; the receipt
    // must say that the agent, not the app, stopped answering.
    await command(resolve(sdk, 'platform-tools/adb'), ['-s', serial, 'shell', 'am', 'force-stop', 'io.appium.uiautomator2.server'], {timeout: 15000, maxBuffer: 16384});
    await app.getByTestId('send').tap({timeoutMs: 20000});
  }
  await app.getByTestId('send').toHaveState('enabled', true);
  await app.getByTestId('confirmed').toHaveState('checked', false);
  if (mode === 'cancel') {
    await app.getByTestId('send').tap({timeoutMs: 15000});
  } else {
    await app.getByTestId('send').tap(mode === 'blocked' ? {timeoutMs: 5000} : {});
  }
  // @9l-outcome visible-native-receipt
  await app.getByTestId('receipt').toBeVisible();
  // The receipt exists before Send. The wrong-amount fixture checks the
  // box only after writing the final text. Wait for that signal, then make
  // one comparison so a later stalled read cannot close the live session.
  const wrongAmount = fixtureMode === 'defect';
  if (wrongAmount) await app.getByTestId('confirmed').toHaveState('checked', true);
  // @9l-outcome exact-native-transfer
  await app.getByTestId('receipt').toHaveText('Sent $5 to Ada', undefined, {poll: !wrongAmount});
  // @9l-outcome completed-native-transfer
  await app.getByTestId('confirmed').toHaveState('checked', true);
  } catch (error) {
    const e = error as {reason?: unknown; cause?: {message?: unknown}};
    if (typeof e.reason === 'string' && /^[a-z_]{1,64}$/.test(e.reason)) stopReason = e.reason;
    const cause = e.cause?.message;
    if (typeof cause === 'string' && /^9lives Android: [a-z_]{1,80}$/.test(cause)) driverReason = cause.slice(16);
    // Read while the emulator is still up; the marker probe reads its own.
    if (serial && !probe && !attachedSerial) front = await frontWindow(resolve(sdk, 'platform-tools/adb'), serial, fixture.appPackage);
    throw error;
  } finally {
    globalThis.fetch = originalFetch;
    // Closing stops the emulator, so only checks made before this point could
    // have seen the marker.
    if (probe) {
      markerProbe.checksAtStop = markerProbe.checks; markerProbe.stopMs = Date.now() - dispatchedAt;
      if (!started && serial) markerProbe.front = await frontWindow(resolve(sdk, 'platform-tools/adb'), serial, fixture.appPackage);
    }
    // #276: whether the app's send handler ran, and with which field
    // lengths, read from the app's own log before the emulator stops.
    const appLog = serial && !attachedSerial ? await readAppLog(resolve(sdk, 'platform-tools/adb'), serial, fixture.appPackage) : undefined;
    const input = probe ? {} : await inputFacts(serial, stopReason, driverReason);
    // A failure capture is taken at fixture teardown, before the fixture
    // closes the driver: a spec that closes it itself gets none.
    if (mode !== 'failure-capture') await app.close();
    await probe;
    let deviceStopped = false;
    // Still open here by design; the hook after the fixture checks it.
    if (mode === 'failure-capture') captureSerial = serial;
    else if (serial) {
      try { await command(resolve(sdk, 'platform-tools/adb'), ['-s', serial, 'get-state'], {timeout: 1000, maxBuffer: 1024}); }
      catch { deviceStopped = true; }
    }
    // Only bounded synthetic probe facts; no serial/handles or device output.
    if (process.env.NINELIVES_ANDROID_PROBE) writeFileSync(process.env.NINELIVES_ANDROID_PROBE,
      JSON.stringify({started, clickDispatches, deviceStopped, stopReason, driverReason, readTiming, clickMs, ...(probe ? {markerProbe} : {}),
        ...(front ? {front} : {}), ...(appLog ? {app: appLog} : {}), ...input}));
  }
});

// Native operations on the owned emulator: geometry, a touch at a point that
// opens a dialog window, Back, a hidden assertion, scrolling, the keyboard
// read and the app lifecycle. With diagnostics, a hidden assertion against
// the open dialog fails and records the real window counts.
test('native operations: touch, back, scroll, keyboard and lifecycle', async ({app}) => {
  const originalFetch = globalThis.fetch;
  let stopReason = '', driverReason = '', serial = '';
  globalThis.fetch = async (input, init) => {
    if (String(input).endsWith('/session') && init?.method === 'POST') serial = JSON.parse(String(init.body)).capabilities.alwaysMatch['appium:udid'];
    return originalFetch(input, init);
  };
  try {
    await app.open({timeoutMs: 180000});
    // Android lifecycle operations default to a minute.
    if (!attachedSerial) await app.reset();
    const viewport = await app.viewport();
    const open = await app.getByTestId('open').bounds();
    if (!(viewport.width > 0 && viewport.height > 0 && open.width > 0 && open.height > 0)) throw new Error('unexpected geometry');
    await app.tapAt({x: open.x + Math.floor(open.width / 2), y: open.y + Math.floor(open.height / 2)});
    // A hosted emulator can take seconds to draw the dialog after the touch.
    await app.getByTestId('dialog').toBeVisible(15000);
    if (mode === 'diagnostics' || mode === 'phone-diagnostics') await app.getByTestId('dialog').toBeHidden(3000);
    await app.back();
    await app.getByTestId('dialog').toBeHidden();
    // A query for a control that is gone answers false and the test goes on.
    if (await app.getByTestId('dialog').isVisible()) throw new Error('dismissed dialog still visible');
    if (await app.foreground() !== 'app') throw new Error('app not in front');
    await app.getByTestId('list').scroll('down', {percent: 0.5});
    await app.getByTestId('status').toHaveText('scrolled');
    // A value read from the screen for a later step: UiAutomator2's text of
    // the same control, returned to the spec and never recorded.
    if (await app.getByTestId('status').text() !== 'scrolled') throw new Error('status text not read');
    if (attachedSerial) {
      // A phone keeps its own input method: fill focuses the field like a
      // touch, which shows it, and hiding closes it.
      await app.getByTestId('amount').fill('7');
      await app.getByTestId('amount').tap();
      await app.toHaveKeyboard(true);
      await app.hideKeyboard();
      await app.toHaveKeyboard(false);
    } else {
      await app.toHaveKeyboard(false);
      await app.hideKeyboard();
      // The owned emulator runs Appium's empty input method, which draws no
      // window. With a field focused it is still the selected method, so a
      // Back to close it would reach the app instead; hiding must leave the
      // screen as it is.
      await app.getByTestId('amount').fill('7');
      await app.hideKeyboard();
      await app.getByTestId('amount').toBeVisible();
      if (await app.foreground() !== 'app') throw new Error('hideKeyboard left the app');
      await app.toHaveKeyboard(false);
    }
    if (!attachedSerial) {
      // The spec's own adb, on the serial the driver booted, puts a system
      // window (Settings) in front; the driver reads it without acting on it.
      const device = app.deviceSerial();
      if (device !== serial) throw new Error('deviceSerial differs from the session device');
      await promisify(execFile)(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), ['-s', device, 'shell', 'am', 'start', '-W', '-a', 'android.settings.SETTINGS'], {timeout: 30000, maxBuffer: 64 * 1024});
      if (await app.foreground() !== 'foreign') throw new Error('Settings not in front');
      await app.activate();
      if (!await app.getByTestId('send').isVisible({timeoutMs: 30000})) throw new Error('app not back');
      if (await app.foreground() !== 'app') throw new Error('app not in front after activate');
    }
    await app.terminate();
    await app.getByTestId('send').toBeHidden();
    await app.activate();
    // activateApp returns before a cold relaunch has drawn the app; a slow
    // CI emulator can take longer than the default assertion bound. Android
    // assertions accept up to 180 seconds.
    await app.getByTestId('send').toBeVisible(90000);
  } catch (error) {
    const e = error as {reason?: unknown; cause?: {message?: unknown}};
    if (typeof e.reason === 'string' && /^[a-z_]{1,64}$/.test(e.reason)) stopReason = e.reason;
    const cause = e.cause?.message;
    if (typeof cause === 'string' && /^9lives Android: [a-z_]{1,80}$/.test(cause)) driverReason = cause.slice(16);
    throw error;
  } finally {
    globalThis.fetch = originalFetch;
    const appLog = serial && stopReason && !attachedSerial ? await readAppLog(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), serial, fixture.appPackage) : undefined;
    const input = await inputFacts(serial, stopReason, driverReason);
    await app.close();
    let deviceStopped = false;
    if (serial) {
      try { await promisify(execFile)(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), ['-s', serial, 'get-state'], {timeout: 1000, maxBuffer: 1024}); }
      catch { deviceStopped = true; }
    }
    if (process.env.NINELIVES_ANDROID_PROBE) writeFileSync(process.env.NINELIVES_ANDROID_PROBE,
      JSON.stringify({started: false, clickDispatches: 0, deviceStopped, stopReason, driverReason, readTiming: {}, ...(appLog ? {app: appLog} : {}), ...input}));
  }
});

// Flutter-shaped semantics on the owned emulator: bare identifiers (with
// `.` and `-`), a hint-only field, parts of a merged multi-line label and a
// field error reported as content-invalid. semantics-defect never reports
// the error, so the invalid-state assertion must reject it.
test('native semantics: bare ids, hints, merged labels and validation state', async ({app}) => {
  let stopReason = '', driverReason = '', serial = '';
  // #281: a failed read is told apart by whether lookups matched nothing,
  // reads did not answer, or another window was in front of the app.
  const readTiming: ReadTiming = {};
  const clickMs: number[] = [];
  let front: 'app' | 'other' | 'unknown' | '' = '';
  const adb = resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb');
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (input, init) => {
    if (String(input).endsWith('/session') && init?.method === 'POST') serial = JSON.parse(String(init.body)).capabilities.alwaysMatch['appium:udid'];
    const pending = originalFetch(input, init);
    observeRead(readTiming, String(input), pending);
    observeClick(clickMs, String(input), init, pending);
    return pending;
  };
  try {
    await app.open({timeoutMs: 180000});
    // Use the native 60 s lifecycle budget, as the transfer and operations
    // cases do. Hosted cold-reset checks can exceed 30 s before any lookup.
    await app.reset();
    // reset's am start -W can return before asynchronous content is drawn.
    // Use the same bounded cold-relaunch allowance as the operations case;
    // subsequent assertions retain their ordinary bounds.
    await app.getByTestId('unread').toBeVisible(90000);
    await app.getByTestId('inboxTab').toBeVisible();
    await app.getByTestId('otherTab').toBeHidden();
    await app.getByTestId('email').toHaveState('invalid', false);
    await app.getByTestId('email').fill('ada', {timeoutMs: 20000});
    await app.getByTestId('validate').tap();
    await app.getByTestId('login.status').toHaveText('Invalid');
    // @9l-outcome invalid-field-reported
    await app.getByTestId('email').toHaveState('invalid', true);
    // The field's accessibility error, compared on the device, never read back.
    await app.getByTestId('email').toHaveError('Enter an email address');
    await app.getByTestId('email').fill('ada@example.test', {timeoutMs: 20000});
    await app.getByTestId('validate').tap();
    await app.getByTestId('email').toHaveState('invalid', false);
    await app.getByTestId('login-button').tap();
    // @9l-outcome bare-id-sign-in
    await app.getByTestId('login.status').toHaveText('Signed in as ada@example.test');
  } catch (error) {
    const e = error as {reason?: unknown; cause?: {message?: unknown}};
    if (typeof e.reason === 'string' && /^[a-z_]{1,64}$/.test(e.reason)) stopReason = e.reason;
    const cause = e.cause?.message;
    if (typeof cause === 'string' && /^9lives Android: [a-z_]{1,80}$/.test(cause)) driverReason = cause.slice(16);
    // Read while the emulator is still up; teardown follows.
    if (serial) front = await frontWindow(adb, serial, fixture.appPackage);
    throw error;
  } finally {
    globalThis.fetch = originalFetch;
    // #276: which validate and sign-in handlers ran, from the app's own log.
    const appLog = serial ? await readAppLog(adb, serial, fixture.appPackage) : undefined;
    const input = await inputFacts(serial, stopReason, driverReason);
    await app.close();
    let deviceStopped = false;
    if (serial) {
      try { await promisify(execFile)(adb, ['-s', serial, 'get-state'], {timeout: 1000, maxBuffer: 1024}); }
      catch { deviceStopped = true; }
    }
    if (process.env.NINELIVES_ANDROID_PROBE) writeFileSync(process.env.NINELIVES_ANDROID_PROBE,
      JSON.stringify({started: false, clickDispatches: 0, deviceStopped, stopReason, driverReason, readTiming, clickMs, ...(front ? {front} : {}), ...(appLog ? {app: appLog} : {}), ...input}));
  }
});

// A sign-in behind the system BiometricPrompt on a prepared emulator: the
// prompt is a window of another package in front of the app, the enrolled
// finger authenticates and the app is back in front. biometric-unenrolled
// touches finger 2, which is not enrolled, and must fail the assertion.
test('native biometrics: a fingerprint at the system prompt', async ({app}) => {
  let stopReason = '', driverReason = '', serial = '';
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (input, init) => {
    if (String(input).endsWith('/session') && init?.method === 'POST') serial = JSON.parse(String(init.body)).capabilities.alwaysMatch['appium:udid'];
    return originalFetch(input, init);
  };
  try {
    await app.open({timeoutMs: 180000});
    await app.reset();
    await app.getByTestId('sign-in').tap();
    let front = await app.foreground();
    for (let i = 0; front !== 'foreign' && i < 20; i++) { await delay(500); front = await app.foreground(); }
    if (front !== 'foreign') throw new Error('the biometric prompt is not in front');
    await app.fingerprint(mode === 'biometric-unenrolled' ? 2 : 1);
    // @9l-outcome biometric-sign-in
    await app.getByTestId('auth.status').toHaveText('Authenticated', mode === 'biometric-unenrolled' ? 3000 : 15000);
    if (await app.foreground() !== 'app') throw new Error('the app is not back in front');
  } catch (error) {
    const e = error as {reason?: unknown; cause?: {message?: unknown}};
    if (typeof e.reason === 'string' && /^[a-z_]{1,64}$/.test(e.reason)) stopReason = e.reason;
    const cause = e.cause?.message;
    if (typeof cause === 'string' && /^9lives Android: [a-z_]{1,80}$/.test(cause)) driverReason = cause.slice(16);
    throw error;
  } finally {
    globalThis.fetch = originalFetch;
    await app.close();
    let deviceStopped = false;
    if (serial) {
      try { await promisify(execFile)(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), ['-s', serial, 'get-state'], {timeout: 1000, maxBuffer: 1024}); }
      catch { deviceStopped = true; }
    }
    if (process.env.NINELIVES_ANDROID_PROBE) writeFileSync(process.env.NINELIVES_ANDROID_PROBE,
      JSON.stringify({started: false, clickDispatches: 0, deviceStopped, stopReason, driverReason, readTiming: {}}));
  }
});

// Checks a form runs on a user's focus changes and keyboard action: fill
// focuses the field, so moving to the next field runs the e-mail check, and
// submit presses the done action in the name field.
test('native focus: fill focuses the field and submit sends the done action', async ({app}) => {
  let stopReason = '', driverReason = '', serial = '';
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (input, init) => {
    if (String(input).endsWith('/session') && init?.method === 'POST') serial = JSON.parse(String(init.body)).capabilities.alwaysMatch['appium:udid'];
    return originalFetch(input, init);
  };
  try {
    await app.open({timeoutMs: 180000});
    await app.reset();
    await app.getByTestId('email-field').fill('ada-at-example', {timeoutMs: 20000});
    await app.getByTestId('name-field').fill('Ada', {timeoutMs: 20000, submit: true});
    // @9l-outcome lose-focus-check-ran
    await app.getByTestId('focus.checked').toHaveText('Checked: invalid', 15000);
    // @9l-outcome done-action-submitted
    await app.getByTestId('focus.submitted').toHaveText('Submitted: Ada', 15000);
  } catch (error) {
    const e = error as {reason?: unknown; cause?: {message?: unknown}};
    if (typeof e.reason === 'string' && /^[a-z_]{1,64}$/.test(e.reason)) stopReason = e.reason;
    const cause = e.cause?.message;
    if (typeof cause === 'string' && /^9lives Android: [a-z_]{1,80}$/.test(cause)) driverReason = cause.slice(16);
    throw error;
  } finally {
    globalThis.fetch = originalFetch;
    const appLog = serial && stopReason && !attachedSerial ? await readAppLog(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), serial, fixture.appPackage) : undefined;
    const input = await inputFacts(serial, stopReason, driverReason);
    await app.close();
    let deviceStopped = false;
    if (serial) {
      try { await promisify(execFile)(resolve(androidDefaults().sdkRoot ?? '', 'platform-tools/adb'), ['-s', serial, 'get-state'], {timeout: 1000, maxBuffer: 1024}); }
      catch { deviceStopped = true; }
    }
    if (process.env.NINELIVES_ANDROID_PROBE) writeFileSync(process.env.NINELIVES_ANDROID_PROBE,
      JSON.stringify({started: false, clickDispatches: 0, deviceStopped, stopReason, driverReason, readTiming: {}, ...(appLog ? {app: appLog} : {}), ...input}));
  }
});
