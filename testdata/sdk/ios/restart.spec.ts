import {createTargetTest} from '@9l/playwright';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {appendFileSync, readdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';

const mode = process.env.NINELIVES_IOS_CASE ?? 'restart';
if (!['restart', 'defect', 'exit', 'pending', 'observer'].includes(mode)) throw new Error('invalid fixture');
const os = process.env.NINELIVES_IOS_OS ?? '27.0';
if (!/^[0-9]{1,3}(\.[0-9]{1,5}){1,2}$/.test(os)) throw new Error('invalid runtime');
const scratch = resolve(__dirname, '../../../.context');
const fixture = JSON.parse(readFileSync(resolve(scratch, 'ios-fixture/restart/build.json'), 'utf8'));
let driver: ReturnType<typeof nativeIOSTargetDriver>;
const test = createTargetTest({native: target => driver = nativeIOSTargetDriver({
  appId: target.appId, app: fixture.app, appSHA256: fixture.appSHA256, bundleId: fixture.bundleId,
  runtime: `com.apple.CoreSimulator.SimRuntime.iOS-${os.replaceAll('.', '-')}`,
  deviceType: 'com.apple.CoreSimulator.SimDeviceType.iPhone-16',
})});
const context = (ms = 15000) => ({signal: AbortSignal.timeout(ms), deadlineMs: Date.now() + ms});
// Fixed names, states and milliseconds only; ios-restart-smoke prints them.
const fact = (entry: Record<string, string | number>) =>
  appendFileSync(resolve(scratch, 'ios-restart-smoke-facts.jsonl'), JSON.stringify(entry) + '\n');

const simctl = (...args: string[]) => execFileSync('/usr/bin/xcrun', ['simctl', ...args],
  {timeout: 60000, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore']}).trim();
// Only the Simulator created for this attempt may be touched from outside.
function ownedDevice() {
  const dir = process.env.NINELIVES_TARGET_SCRATCH_DIR;
  if (!dir) throw new Error('missing scratch');
  const owners = readdirSync(dir).filter(name => /^9l-ios-[0-9a-f-]{36}\.owned\.json$/.test(name));
  const devices = JSON.parse(simctl('list', 'devices', '-j')).devices as Record<string, {name: string; udid: string; state: string}[]>;
  const matches = Object.values(devices).flat().filter(d => d.name + '.owned.json' === owners[0] && d.state === 'Booted');
  if (owners.length !== 1 || matches.length !== 1) throw new Error('expected one owned Simulator');
  return matches[0].udid;
}
const planLaunch = (udid: string, plan: string) =>
  writeFileSync(join(simctl('get_app_container', udid, fixture.bundleId, 'data'), 'Documents/next-launch'), plan);
async function reaches(name: string, expected: 'app' | 'other', ms = 15000) {
  const start = Date.now();
  let state = '';
  do {
    state = await driver.browserState!(context());
    if (state === expected) { fact({name, state, ms: Date.now() - start}); return; }
    await delay(200);
  } while (Date.now() - start < ms);
  fact({name, state, ms: Date.now() - start});
  throw new Error(`${name}: foreground did not become ${expected}`);
}
// A failed restart must name its cause before its own deadline.
async function failsWith(name: string, cause: string, bound: number) {
  const start = Date.now();
  const error: unknown = await driver.activate!(context(bound)).then(() => undefined, error => error);
  const ms = Date.now() - start;
  const seen = error instanceof Error ? /^9lives iOS: restart_([a-z_]+)$/.exec(error.message)?.[1] ?? 'other' : 'none';
  fact({name, state: seen, ms});
  assert.equal(seen, cause);
  assert.ok(ms <= bound, 'diagnosis outlived the original bound');
}

test.describe.configure({timeout: 1200000});
test('restart and signed-out state', async ({app}) => {
  const signIn = app.getByTestId('sign-in'), signOut = app.getByTestId('sign-out');
  const restart = async () => { await app.terminate(); await app.activate(); };
  await app.open({timeoutMs: 600000});
  await signIn.toBeVisible(60000);
  const udid = ownedDevice();

  if (mode === 'exit') {
    await app.terminate();
    planLaunch(udid, 'exit-front');
    return failsWith('exit-front', 'exited', 20000);
  }
  if (mode === 'pending') {
    // XCTest is still trying to launch the app when the wait runs out.
    await app.terminate();
    planLaunch(udid, 'exit');
    return failsWith('exit-at-launch-short', 'launch_failed', 20000);
  }
  if (mode === 'observer') {
    await app.terminate();
    const agents = simctl('spawn', udid, 'launchctl', 'list').split('\n').map(line => line.split('\t'))
      .filter(cells => cells[2]?.startsWith('UIKitApplication:dev.ninelives.Agent.xctrunner['));
    if (agents.length !== 1 || !/^[1-9][0-9]+$/.test(agents[0][0])) throw new Error('expected one agent process');
    const executable = execFileSync('/bin/ps', ['-ww', '-p', agents[0][0], '-o', 'comm='], {encoding: 'utf8', timeout: 5000});
    if (!executable.includes(`/${udid}/`)) throw new Error('foreign process');
    process.kill(Number(agents[0][0]), 'SIGSTOP');
    return failsWith('frozen-observer', 'observer_unavailable', 20000);
  }

  await signIn.tap({timeoutMs: 15000});
  if (mode === 'defect') {
    // The screen claims signed out and the restart succeeds. Only the
    // assertion after it can find the session that was never removed.
    await app.getByTestId('sign-out-broken').tap({timeoutMs: 15000});
    await signIn.toBeVisible(15000);
    await restart();
    await signIn.toBeVisible(10000);
    return;
  }

  // The session survives a restart, so a fresh process is not signed out.
  await signOut.toBeVisible(15000);
  await restart();
  await signOut.toBeVisible(15000);
  await signOut.tap({timeoutMs: 15000});
  await restart();
  await signIn.toBeVisible(15000);

  // UIKit reports the launch screen's frame before the app's own window.
  planLaunch(udid, 'late');
  await restart();
  fact({name: 'late-window', state: (await driver.observeTestId('sign-in', context())).length ? 'drawn' : 'blank', ms: 0});
  await signIn.toBeVisible(30000);
  planLaunch(udid, 'block');
  await restart();
  await signIn.toBeVisible(15000);

  // XCTest reports a launch that never succeeds after about a minute. The
  // session stays usable and the next explicit restart works.
  planLaunch(udid, 'exit');
  await app.terminate();
  await failsWith('exit-at-launch', 'launch_failed', 120000);
  planLaunch(udid, '');
  await app.activate();
  await signIn.toBeVisible(15000);

  // Outside XCTest: every change must still reach the foreground query.
  for (let i = 0; i < 3; i++) {
    simctl('terminate', udid, fixture.bundleId);
    await reaches('external-terminate', 'other');
    simctl('launch', udid, fixture.bundleId);
    await reaches('external-launch', 'app');
    await signIn.toBeVisible(15000);
    await app.terminate();
    simctl('launch', udid, fixture.bundleId);
    await reaches('agent-terminate-external-launch', 'app');
    simctl('launch', udid, 'com.apple.Preferences');
    await reaches('live-background', 'other');
    await app.activate();
    // @9l-outcome signed-out-after-restart
    await signIn.toBeVisible(15000);
  }
});
