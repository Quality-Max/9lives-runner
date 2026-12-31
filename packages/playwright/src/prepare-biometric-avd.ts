#!/usr/bin/env node
// Prepare a dedicated AVD for biometric specs: wipe it, set a random lock
// PIN that is never printed or stored, enroll fingerprint 1 through
// Settings with the emulator's virtual sensor, and save the unlocked state
// as a named snapshot. androidTargetDriver({biometrics: {snapshot}}) then
// boots that snapshot read-only, so the driver never sees, sets or enters a
// PIN, and every test starts from the same state. The AVD's own data is
// erased: use one only for this. Its PIN is unrecoverable by design; run
// this again (it wipes again) when the snapshot stops loading.
//
// npx 9l-prepare-biometric-avd --avd 9l_biometric_API_35 --wipe [--snapshot 9l-biometric]
import {spawn, execFileSync} from 'node:child_process';
import {randomInt} from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {androidDefaults, androidToolPaths} from './android-env';

/** @internal Elapsed limits, in milliseconds; tests shorten them. */
export const preparationLimits = {bootMs: 300_000, pollMs: 2_000, stopMs: 60_000, killMs: 10_000};

/** Runs the preparation; resolves to the process exit code (0, 1 failed, 2 refused). */
export async function prepareBiometricAvd(args: string[]): Promise<number> {
  const option = (name: string) => { const i = args.indexOf(name); return i >= 0 ? args[i + 1] : undefined; };
  const avd = option('--avd'), snapshot = option('--snapshot') ?? '9l-biometric';
  // Both name directories this script deletes inside: a name starts with a
  // letter or digit, so `.` and `..` (and hidden names) are refused.
  const name = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;
  if (!avd || !name.test(avd) || !name.test(snapshot)) {
    console.error('usage: npx 9l-prepare-biometric-avd --avd <dedicated AVD> --wipe [--snapshot <name>]');
    return 2;
  }
  if (!args.includes('--wipe')) {
    console.error(`This erases all data of the AVD "${avd}" and gives it a lock PIN no one knows. Pass --wipe to confirm it is dedicated to biometric specs.`);
    return 2;
  }
  const sdk = androidDefaults().sdkRoot;
  if (!sdk) { console.error('No Android SDK found: set ANDROID_HOME, or run 9l doctor --android'); return 2; }
  const {adb, emulator} = androidToolPaths(path.resolve(sdk));
  // The AVD's directory, as the emulator finds it: its snapshots live there,
  // and the console (through adb) does not relay what it saved.
  const avdHome = process.env.ANDROID_AVD_HOME ?? path.join(process.env.ANDROID_USER_HOME ?? process.env.ANDROID_EMULATOR_HOME ?? path.join(os.homedir(), '.android'), 'avd');
  const ini = path.join(avdHome, `${avd}.ini`);
  const avdDir = fs.existsSync(ini) ? /^path=(.+)$/m.exec(fs.readFileSync(ini, 'utf8'))?.[1]?.trim() : undefined;
  if (!avdDir || !fs.existsSync(avdDir)) { console.error(`AVD "${avd}" not found under ${avdHome}`); return 2; }
  const snapshots = path.join(avdDir, 'snapshots'), snapshotDir = path.join(snapshots, snapshot);
  // Deleted only when it is a direct child of the AVD's snapshot directory.
  if (path.dirname(snapshotDir) !== snapshots) { console.error('invalid snapshot name'); return 2; }
  // A snapshot from before the wipe would resume the old data and PIN.
  fs.rmSync(snapshotDir, {recursive: true, force: true});
  const devices = () => execFileSync(adb, ['devices'], {encoding: 'utf8', timeout: 30000});
  const port = [...Array(40).keys()].map(i => 5600 + i * 2).find(p => !devices().includes(`emulator-${p}`));
  if (port === undefined) { console.error('no free emulator port between 5600 and 5678'); return 2; }
  const serial = `emulator-${port}`;
  // Device output stays in memory; only progress lines are printed. A failed
  // command's own error names its arguments, which include the PIN, so it is
  // replaced by a fixed message before anything can print it.
  const runWithin = (timeout: number, ...a: string[]) => {
    try { return execFileSync(adb, ['-s', serial, ...a], {encoding: 'utf8', timeout, stdio: ['ignore', 'pipe', 'pipe']}); }
    catch { throw new Error('a device command failed'); }
  };
  const run = (...a: string[]) => runWithin(60000, ...a);
  const child = spawn(emulator, ['-avd', avd, '-wipe-data', '-no-snapshot-load', '-no-audio', '-no-window', '-gpu', 'swiftshader_indirect', '-port', String(port)], {stdio: 'ignore'});
  // Every wait yields to the event loop, which delivers the emulator's exit,
  // and an emulator that is gone (or never started) ends the preparation.
  let gone = false, ended = () => {};
  const exit = new Promise<void>(resolve => { ended = () => { gone = true; resolve(); }; });
  child.once('exit', ended);
  child.on('error', () => { if (child.pid === undefined) ended(); });
  const exited = async (ms: number) => {
    const timer = new AbortController();
    try { await Promise.race([exit, delay(ms, undefined, {signal: timer.signal})]); } finally { timer.abort(); }
    return gone;
  };
  const sleep = async (ms: number) => { if (await exited(ms)) throw new Error('the emulator exited before the snapshot was saved'); };
  let failed = '';
  try {
    // The limit is elapsed time: a hung device command counts against it.
    for (const bootBy = Date.now() + preparationLimits.bootMs; ;) {
      const left = bootBy - Date.now();
      if (left <= 0) throw new Error('the AVD did not finish booting in 5 minutes');
      try { if (runWithin(Math.min(60000, left), 'shell', 'getprop', 'sys.boot_completed').trim() === '1') break; } catch {}
      await sleep(preparationLimits.pollMs);
    }
    console.log(`booted ${avd} wiped`);
    const pin = String(randomInt(100000, 1000000));
    run('shell', 'locksettings', 'set-pin', pin);
    run('shell', 'am', 'start', '-W', '-a', 'android.settings.FINGERPRINT_ENROLL');
    await sleep(2000);
    const buttons = ['more', 'i agree', 'agree', 'next', 'start', 'continue', 'ok', 'done'];
    let added = false;
    for (let step = 0; step < 60 && !added; step++) {
      let xml: string;
      try { run('shell', 'uiautomator', 'dump', '/sdcard/9l-enroll.xml'); xml = run('shell', 'cat', '/sdcard/9l-enroll.xml'); } catch { await sleep(1000); continue; }
      const nodes = [...xml.matchAll(/<node [^>]*>/g)].map(m => m[0]);
      const screen = nodes.map(n => /text="([^"]*)"/.exec(n)?.[1] ?? '').filter(Boolean).join(' | ');
      const target = nodes.find(n => /clickable="true"/.test(n) && buttons.includes((/text="([^"]*)"/.exec(n)?.[1] ?? '').toLowerCase()));
      if (/enter your pin|re-enter your pin|confirm your pin/i.test(screen)) {
        run('shell', 'input', 'text', pin); run('shell', 'input', 'keyevent', '66'); await sleep(2500);
      } else if (target) {
        const [, x1, y1, x2, y2] = /bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"/.exec(target)!.map(Number);
        const label = /text="([^"]*)"/.exec(target)![1].toLowerCase();
        run('shell', 'input', 'tap', String((x1 + x2) >> 1), String((y1 + y2) >> 1));
        added = label === 'done' && /fingerprint added/i.test(screen);
        await sleep(1500);
      } else if (/touch the sensor|lift|put your finger|touch and hold|keep lifting|again/i.test(screen)) {
        run('emu', 'finger', 'touch', '1'); await sleep(800); run('emu', 'finger', 'remove', '1'); await sleep(800);
      } else await sleep(1500);
    }
    run('shell', 'rm', '-f', '/sdcard/9l-enroll.xml');
    const enrolled = [...run('shell', 'dumpsys', 'fingerprint').matchAll(/"count":([0-9]{1,4})/g)].reduce((sum, m) => sum + Number(m[1]), 0);
    if (!added || enrolled < 1) throw new Error('fingerprint enrollment did not complete; the Settings flow of this image may differ');
    console.log('fingerprint 1 enrolled');
    run('shell', 'input', 'keyevent', '3'); await sleep(2000);
    run('emu', 'avd', 'snapshot', 'save', snapshot);
    for (let i = 0; i < 60 && !fs.existsSync(path.join(snapshotDir, 'snapshot.pb')); i++) await sleep(1000);
    if (!fs.existsSync(path.join(snapshotDir, 'snapshot.pb'))) throw new Error('the snapshot was not saved');
    console.log(`saved snapshot ${snapshot}: use androidTargetDriver({avd: '${avd}', biometrics: {snapshot: '${snapshot}'}, ...})`);
  } catch (error) {
    // Only this script's own messages: run() never passes a command's text.
    failed = error instanceof Error ? error.message : 'preparation failed';
  } finally {
    // Once our emulator is gone its port may be another emulator's: send
    // nothing more to it. Otherwise wait for the exit, so the AVD is free
    // for the first test.
    if (!gone) {
      try { run('emu', 'kill'); } catch { child.kill('SIGKILL'); }
      if (!await exited(preparationLimits.stopMs)) {
        child.kill('SIGKILL');
        if (!await exited(preparationLimits.killMs) && !failed) failed = 'the emulator did not stop';
      }
    }
  }
  if (failed) { console.error(`9l biometric AVD: ${failed}`); return 1; }
  return 0;
}

if (require.main === module) void prepareBiometricAvd(process.argv.slice(2)).then(code => { process.exitCode = code; });
