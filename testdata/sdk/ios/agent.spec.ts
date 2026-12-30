import {NativeSteps} from '@9l/playwright/native-steps';
import {createTargetTest} from '@9l/playwright';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {appendFileSync, readdirSync, readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const mode = process.env.NINELIVES_IOS_CASE ?? 'healthy';
if (!['healthy', 'login', 'save-password', 'defect', 'ambiguous', 'label-only', 'agent-lost', 'app-stopped'].includes(mode)) throw new Error('invalid fixture');
const fault = mode === 'agent-lost' || mode === 'app-stopped';
const os = process.env.NINELIVES_IOS_OS ?? '27.0';
if (!/^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/.test(os)) throw new Error('invalid runtime');
const scratch = resolve(__dirname, '../../../.context');
const fixture = JSON.parse(readFileSync(resolve(scratch, 'ios-fixture', fault ? 'healthy' : mode, 'build.json'), 'utf8'));
let driver: ReturnType<typeof nativeIOSTargetDriver>;
// For hosted-runner startup failures (#443): append each open phase as it
// begins, and the driver's per-phase totals once open settles. A worker the
// engine stops at its deadline still leaves the phase it was in. Only fixed
// phase and step names and milliseconds are written; ios-agent-smoke prints them.
const timings = resolve(scratch, 'ios-agent-smoke-timings.jsonl');
function traceOpen(native: typeof driver) {
  for (const name of ['open', 'openClean'] as const) {
    const open = native[name];
    if (typeof open !== 'function') continue;
    native[name] = async context => {
      const started = performance.now();
      // Best effort: a trace that cannot be written never changes the run.
      const write = (entry: object) => {
        try { appendFileSync(timings, JSON.stringify({ms: Math.round(performance.now() - started), ...entry}) + '\n'); } catch {}
      };
      write({event: 'open'});
      const totals = () => { try { return native.openTimings?.() ?? {}; } catch { return {}; } };
      let last: string | undefined, seen = '{}';
      // The observations inside the server phase, whenever one is added or updated.
      const agent = () => {
        try {
          const at = native.agentTimings?.() ?? {}, next = JSON.stringify(at);
          if (next !== seen) write({event: 'agent', at});
          seen = next;
        } catch {}
      };
      const poll = setInterval(() => {
        try {
          const phase = native.setup?.()?.phase;
          if (phase && phase !== last) write({event: 'phase', phase: last = phase});
          agent();
        } catch {}
      }, 100);
      try {
        await open.call(native, context);
        agent();
        write({event: 'opened', phases: totals()});
      } catch (error) {
        agent();
        write({event: 'failed', phases: totals()});
        throw error;
      } finally { clearInterval(poll); }
    };
  }
  return native;
}
const buttonLabels = {transferButton: 'Send'};
const test = createTargetTest({native: target => driver = traceOpen(nativeIOSTargetDriver({
  templateUDID: process.env.NINELIVES_IOS_TEMPLATE_UDID,
  buttonLabels, appId: target.appId, app: fixture.app, appSHA256: fixture.appSHA256, bundleId: fixture.bundleId,
  runtime: `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}`,
  deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
}))});

// Check the reply code directly. A failed target assertion would end the
// attempt and prevent us from checking that the field was left intact.
const context = () => ({signal: AbortSignal.timeout(15000), deadlineMs: Date.now() + 15000});
async function field(id: string) {
  const handles = await driver.observeTestId(id, context());
  assert.equal(handles.length, 1);
  return handles[0];
}

// Inject the fault from outside the agent. Only the device created for this
// attempt may be affected, even if other Simulators are running.
function injectFault() {
  const dir = process.env.NINELIVES_TARGET_SCRATCH_DIR;
  if (!dir) throw new Error('missing scratch');
  const owners = readdirSync(dir).filter(name => /^9l-ios-[0-9a-f-]{36}\.owned\.json$/.test(name));
  if (owners.length !== 1) throw new Error('expected one Simulator owner');
  const simctl = (...args: string[]) => execFileSync('/usr/bin/xcrun', ['simctl', ...args],
    {timeout: 15000, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore']});
  const devices = JSON.parse(simctl('list', 'devices', '-j')).devices as Record<string, {name: string; udid: string; state: string}[]>;
  const matches = Object.values(devices).flat().filter(d => d.name + '.owned.json' === owners[0] && d.state === 'Booted');
  if (matches.length !== 1) throw new Error('expected one owned Simulator');
  const {udid} = matches[0];
  if (mode === 'agent-lost') {
    simctl('terminate', udid, 'dev.ninelives.Agent.xctrunner');
    return;
  }
  const jobs = simctl('spawn', udid, 'launchctl', 'list').split('\n').map(line => line.split('\t'))
    .filter(cells => cells[2]?.startsWith(`UIKitApplication:${fixture.bundleId}[`));
  if (jobs.length !== 1 || !/^[1-9][0-9]+$/.test(jobs[0][0])) throw new Error('expected one fixture process');
  const executable = execFileSync('/bin/ps', ['-p', jobs[0][0], '-o', 'comm='], {encoding: 'utf8', timeout: 5000}).trim();
  if (!executable.includes(`/${udid}/`) || !executable.endsWith('.app/Finance')) throw new Error('foreign process');
  process.kill(Number(jobs[0][0]), 'SIGSTOP');
}

// Bound the whole case, including a slow first Simulator boot.
test.describe.configure({timeout: 720000});
if (mode === 'login') {
  test('Return submits a password and an explicit alert answer enables notifications', async ({app}) => {
    await app.open({timeoutMs: 600000});
    await app.getByTestId('username').fill('ada@example.com', {timeoutMs: 60000});
    // Observe the actual form on both sides of navigation. The same agent
    // must still answer after Return replaces the root view controller.
    await app.getByTestId('log-in').toBeVisible(15000);
    await app.getByTestId('password').fill('correct-horse', {submit: true, timeoutMs: 30000});
    await app.getByTestId('log-in').toBeHidden(15000);
    await app.getByTestId('home.title').toBeVisible(15000);
    await app.toHaveKeyboard(false, 15000);
    assert.equal(await app.answerAlertIfShown('Allow'), false);
    await app.getByTestId('unrelated').tap({timeoutMs: 15000});
    assert.equal(await app.declineSavePassword({waitMs: 0}), false);
    assert.equal(await app.answerAlertIfShown('Not Now', {waitMs: 500}), true);
    await app.getByTestId('offer').tap({timeoutMs: 15000});
    assert.equal(await app.declineSavePassword(), true);
    await app.getByTestId('home.status').toHaveText('Declined', 15000);
    await app.getByTestId('notify').tap({timeoutMs: 15000});
    // A real button on the underlying screen cannot answer the alert.
    await assert.rejects(driver.answerAlert!('Turn on notifications', context()), {code: 'missing'});
    await assert.rejects(driver.answerAlertIfShown!('Turn on notifications', context(), 0), {code: 'missing'});
    // Joined emoji must reach the exact-label lookup, even for an absent choice.
    await assert.rejects(driver.answerAlert!('Not Now 👩‍💻', context()), {code: 'missing'});
    await app.answerAlert('Allow', {timeoutMs: 15000});
    // @9l-outcome notifications-allowed
    await app.getByTestId('home.status').toHaveText('Notifications on', 15000);
  });
} else if (mode === 'save-password') {
  // The fixture has no such sheet of its own: only iOS can present this one.
  test('the Save Password sheet iOS presents is declined only on request', async ({app}) => {
    await app.open({timeoutMs: 600000});
    await app.getByTestId('username').fill('ada@example.com', {timeoutMs: 60000});
    await app.getByTestId('password').fill('synthetic-only', {submit: true, timeoutMs: 30000});
    // Waits for the sheet, finds no such button and presses nothing.
    await assert.rejects(driver.answerAlert!('Not now', context()), {code: 'missing'});
    assert.equal(await app.declineSavePassword({waitMs: 0}), true);
    assert.equal(await app.declineSavePassword({waitMs: 0}), false);
    // While the sheet is up, this button behind it cannot be used.
    await app.getByTestId('continue').tap({timeoutMs: 15000});
    // @9l-outcome save-offer-declined
    await app.getByTestId('home.status').toHaveText('Continued', 15000);
  });
} else test('9lives XCTest agent transfers the entered amount', async ({app}) => {
  await app.open({timeoutMs: 600000});
  if (fault) await app.reset();
  // A foreground app can still be laying out the form. Wait for the
  // field before starting the single fill and its first keyboard launch.
  await app.getByTestId('amount').toBeVisible(60000);
  if (mode === 'healthy') {
    await app.getByTestId('message').toHaveText('Hello');
    const blank = await field('amount'), prefilled = await field('prefilled');
    await assert.rejects(blank.text(context()), {code: 'unsupported'});
    await assert.rejects(prefilled.text(context()), {code: 'unsupported'});
    await assert.rejects(blank.fill('Amount', context()), {code: 'unsupported'});
  }
  const steps = new NativeSteps(app, {selectors: {'~amount': 'amount'}, timeout: 60_000});
  await steps.driver.$('~amount').setValue('5');
  if (mode === 'healthy') {
    const amount = await field('amount');
    await assert.rejects(amount.fill('', context()), {code: 'unsupported'});
    await app.getByTestId('amount').toHaveText('5');
  }
  await app.getByTestId('send').toHaveState('enabled', true, 15000);
  let before: string | undefined;
  if (mode === 'healthy') {
    if (!app.supports('screenDigest') || app.supports('deviceSerial')) throw new Error('unexpected driver support');
    before = await app.screenDigest();
  }
  if (fault) injectFault();
  if (mode === 'healthy' || mode === 'defect') await steps.tapTextWhenEnabled(buttonLabels.transferButton, 15_000);
  else await app.getByTestId('send').tap({timeoutMs: 15000});
  await app.getByTestId('receipt').toBeVisible(10000);
  // Finance sets the receipt synchronously in send:. Polling a known
  // mismatch can interrupt a later XCTest read and close the probe socket.
  await app.getByTestId('receipt').toHaveText('Sent $5', 15000, {poll: false});
  if (before !== undefined && before === await app.screenDigest()) throw new Error('unchanged transfer screen');
});
