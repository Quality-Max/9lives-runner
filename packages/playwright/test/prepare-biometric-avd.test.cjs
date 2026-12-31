const {test} = require('node:test');
const assert = require('node:assert/strict');
const cp = require('node:child_process');
const {EventEmitter} = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {prepareBiometricAvd, preparationLimits} = require('../dist/prepare-biometric-avd');

// A synthetic AVD in a temporary directory and doubles for adb and the
// emulator: no tool, device, image or user state is ever reached.
function fixture(t, {adb = () => '', start = () => {}, kill} = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), '9l-biometric-avd-'));
  const avd = path.join(dir, 'avd', 'bio.avd');
  for (const name of ['9l-biometric', 'other']) {
    fs.mkdirSync(path.join(avd, 'snapshots', name), {recursive: true});
    fs.writeFileSync(path.join(avd, 'snapshots', name, 'snapshot.pb'), name);
  }
  fs.writeFileSync(path.join(avd, 'config.ini'), 'synthetic');
  fs.writeFileSync(path.join(dir, 'avd', 'bio.ini'), `path=${avd}\n`);
  const saved = {home: process.env.ANDROID_HOME, avds: process.env.ANDROID_AVD_HOME, limits: {...preparationLimits}};
  process.env.ANDROID_HOME = path.join(dir, 'sdk'); process.env.ANDROID_AVD_HOME = path.join(dir, 'avd');
  for (const tool of ['platform-tools/adb', 'emulator/emulator', 'platform-tools/adb.exe', 'emulator/emulator.exe']) {
    fs.mkdirSync(path.dirname(path.join(dir, 'sdk', tool)), {recursive: true});
    fs.writeFileSync(path.join(dir, 'sdk', tool), '');
  }
  t.after(() => {
    for (const [name, value] of [['ANDROID_HOME', saved.home], ['ANDROID_AVD_HOME', saved.avds]]) {
      if (value === undefined) delete process.env[name]; else process.env[name] = value;
    }
    Object.assign(preparationLimits, saved.limits);
    fs.rmSync(dir, {recursive: true, force: true});
  });
  Object.assign(preparationLimits, {pollMs: 5});
  const state = {commands: [], signals: [], spawns: 0, printed: '', child: undefined};
  const print = text => { state.printed += `${text}\n`; };
  t.mock.method(console, 'error', print); t.mock.method(console, 'log', print);
  const child = state.child = new EventEmitter();
  Object.assign(child, {pid: 4242, exitCode: null, signalCode: null});
  const exit = () => { child.exitCode = 0; child.emit('exit', 0, null); };
  child.kill = signal => { state.signals.push(signal); if (kill !== 'ignored') setImmediate(exit); return true; };
  t.mock.method(cp, 'spawn', () => { state.spawns++; start(child, exit); return child; });
  t.mock.method(cp, 'execFileSync', (file, args, options) => {
    if (args[0] === 'devices') return 'List of devices attached\n';
    const command = args.slice(2);
    state.commands.push(command);
    if (command.join(' ') === 'emu kill' && kill !== 'ignored') setImmediate(exit);
    return adb(command, options);
  });
  state.prepare = (snapshot = '9l-biometric') => prepareBiometricAvd(['--avd', 'bio', '--wipe', '--snapshot', snapshot]);
  state.files = () => fs.readdirSync(avd, {recursive: true}).map(String).sort();
  return state;
}

test('a snapshot name that is not one plain directory deletes and starts nothing', async t => {
  const state = fixture(t), before = state.files();
  for (const name of ['..', '.', '.hidden', '../bio.avd', 'a/b', '']) {
    assert.equal(await state.prepare(name), 2, JSON.stringify(name));
    assert.deepEqual(state.files(), before, JSON.stringify(name));
  }
  assert.equal(state.spawns, 0);
});

test('an emulator that exits or never starts while booting ends the preparation at once', async t => {
  for (const [label, start] of [
    ['exits', (_, exit) => setImmediate(exit)],
    ['never starts', child => { child.pid = undefined; setImmediate(() => child.emit('error', new Error('spawn ENOENT'))); }],
  ]) await t.test(label, async t => {
    const state = fixture(t, {start});
    const started = Date.now();
    assert.equal(await state.prepare(), 1);
    assert(Date.now() - started < 5000, 'far below the boot limit');
    assert.match(state.printed, /the emulator exited before the snapshot was saved/);
    // Its port may be another emulator's by now.
    assert(!state.commands.some(command => command[0] === 'emu'), 'nothing is sent to a port that is no longer ours');
    // The valid name is the control: only the named snapshot was removed.
    assert.deepEqual(state.files(), ['config.ini', 'snapshots', path.join('snapshots', 'other'), path.join('snapshots', 'other', 'snapshot.pb')]);
  });
});

test('the boot limit is elapsed time and an emulator that ignores its shutdown is killed', async t => {
  const timeouts = [];
  const state = fixture(t, {kill: 'ignored', adb: (command, options) => { if (command[1] === 'getprop') timeouts.push(options.timeout); return '0'; }});
  Object.assign(preparationLimits, {bootMs: 60, stopMs: 20, killMs: 20});
  assert.equal(await state.prepare(), 1);
  assert.match(state.printed, /did not finish booting/);
  assert(timeouts.length > 0 && timeouts.every(ms => ms > 0 && ms <= 60), 'each read gets only what is left');
  assert.deepEqual(state.commands.at(-1), ['emu', 'kill']);
  assert.deepEqual(state.signals, ['SIGKILL']);
});

test('a failed PIN command prints a fixed message, never the PIN', async t => {
  for (const failing of ['locksettings', 'input']) await t.test(failing, async t => {
    let pin;
    const state = fixture(t, {adb: command => {
      if (command[1] === 'getprop') return '1';
      if (command[1] === 'locksettings') pin = command[3];
      if (command[1] === failing) throw new Error(`Command failed: adb ${command.join(' ')}`);
      return command[1] === 'cat' ? '<node text="Re-enter your PIN" clickable="false">' : '';
    }});
    assert.equal(await state.prepare(), 1);
    assert.match(pin, /^[0-9]{6}$/);
    assert(state.commands.some(command => command[1] === failing && command.includes(pin)), 'the failed command carried the PIN');
    assert.match(state.printed, /a device command failed/);
    assert(!state.printed.includes(pin));
    assert.deepEqual(state.commands.at(-1), ['emu', 'kill'], 'the owned emulator is stopped');
  });
});
