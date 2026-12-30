import {managed} from './device-batch';
import {OpenTimings} from './open-timings';
import {execFile, spawn, type ChildProcess} from 'node:child_process';
import {createHash, randomUUID} from 'node:crypto';
import {closeSync, constants, fstatSync, lstatSync, openSync, readdirSync, readSync} from 'node:fs';
import {stat, mkdir, mkdtemp, readFile, writeFile, symlink, copyFile, chmod, rm} from 'node:fs/promises';
import {dirname, join, resolve, isAbsolute} from 'node:path';
import {homedir} from 'node:os';
import {createServer} from 'node:net';
import {setTimeout as delay} from 'node:timers/promises';
import {targetVersion} from './protocol';
import {failureCaptureLimits, TargetSetupError, targetCapabilities, type SetupPhase, controlPattern, refused, type TargetContext, type TargetDriver, type TargetHandle, type BiometricOutcome, type TargetLayerEvidence} from './targets';
import {vmServiceAddress, flutterHasIdentifier} from './flutter-semantics';
import {deviceProtocol, deviceRequestContext, DeviceReplyError, type DeviceChannel} from './device-protocol';
import {AgentStartup, connectIOSAgent} from './ios-agent';
import {installedDriver} from './installed-driver';
import {deviceAgentActions, processState, type ProcessProbe, type TextLabels} from './device-agent';
import {iosVersions, validIOSRuntime, type IOSRuntime} from './ios-runtime';
export {iosVersions, validIOSRuntime, iosRuntimeType, type IOSRuntime} from './ios-runtime';
export {setSwitchWhenStable, waitForStableSwitchBounds, StableSwitchError, type StableSwitchDriver, type StableSwitchOptions, type StableSwitchResult, type StableSwitchCode} from './stable-switch';

export type IOSTargetOptions = {
  appId: string;
  /** Unpacked Simulator .app, never an IPA or a device build. Copied into
   * Go's private scratch and verified before provisioning. Symlinks refused. */
  app: string; appSHA256: string; bundleId: string;
  /** Exact installed CoreSimulator identifiers. No automatic latest runtime,
   * existing device attachment, downloads, permission grants or recovery. */
  runtime: string; deviceType: string;
  /** Directory containing the pinned packages; defaults to ~/.9l/ios-tools. */
  toolsRoot?: string;
  /** Absolute path of the Build/Products directory that xcodebuild
   * build-for-testing produced for the pinned WebDriverAgent. A private copy
   * is started on the owned device without compiling. Without it
   * WebDriverAgent is compiled inside open, which a cold host may not finish
   * within the open bound. */
  wdaProducts?: string;
  /** Opt-in biometrics on the owned simulator. Before the app is first
   * launched, and again after reset() reinstalls it, the driver sets the
   * simulator's Face ID / Touch ID enrollment and, when enrolled, records
   * Face ID permission for bundleId in that simulator's privacy database, so
   * no permission alert stands between the prompt and the test. Offers
   * app.biometric(). The simulator is created for the test and deleted
   * after it; no other device is touched. */
  biometrics?: {enrolled: boolean};
  /** The app's own tree, for the layer probe after a failed operation.
   * `flutter`: the app is a debug Flutter build; when a control is missing
   * from the OS accessibility tree, the driver reads the address of the
   * app's Dart VM service from the owned simulator's log and asks the
   * framework whether its semantics tree holds the identifier. Read-only,
   * loopback only, and only the answer is kept. Without it the probe reports
   * the app's tree as unread. */
  appTree?: 'flutter';
};
const fail = (reason: string) => new Error(`9lives iOS: ${reason}`);
// Local failure codes that mean the app itself was rejected, not the device.
// The tree codes are shared with the WebDriverAgent products, so they name an
// app rejection only in the phases that handle the app.
const appRejections: Record<string, string> = {
  installed_build_mismatch: 'build-installed', invalid_runtime_metadata: 'runtime-metadata',
  invalid_app: 'build-tree', app_limit: 'build-tree', unsupported_app_tree: 'build-tree', app_changed: 'build-tree',
  app_platform_or_bundle_mismatch: 'build-platform',
};
const appPhases: readonly SetupPhase[] = ['artifact', 'install', 'metadata'];
const uuid = /^[A-Fa-f0-9]{8}(-[A-Fa-f0-9]{4}){3}-[A-Fa-f0-9]{12}$/;
const elementKey = 'element-6066-11e4-a52e-4f735466cecf';
type Rect = {x: number; y: number; width: number; height: number};
const wdaBundleId = 'com.facebook.WebDriverAgentRunner.xctrunner';
const wdaRunner = 'Debug-iphonesimulator/WebDriverAgentRunner-Runner.app';
// Cleanup bounds each command on its own. A shared budget let one slow
// inventory on a loaded host consume the time reserved for deletion.
const cleanupShutdownMs = 15_000, cleanupDeleteMs = 30_000, cleanupInventoryMs = 30_000;

async function stopServerGroup(pid: number) {
  // On macOS escalation can return EPERM while the group is exiting.
  // Only ESRCH confirms absence. The leader can exit before its children.
  const signalGroup = (signal: 'SIGTERM' | 'SIGKILL' | 0) => {
    try { process.kill(-pid, signal); }
    catch (error) {
      const code = (error as NodeJS.ErrnoException).code;
      if (code === 'ESRCH') return 'gone';
      if (code !== 'EPERM') throw error;
    }
    return 'unconfirmed';
  };
  if (signalGroup('SIGTERM') === 'gone') return;
  await delay(250);
  if (signalGroup(0) === 'gone' || signalGroup('SIGKILL') === 'gone') return;
  for (let i = 0; i < 20; i++) {
    await delay(100);
    if (signalGroup(0) === 'gone') return;
  }
  throw fail('cleanup_failed');
}

const milliseconds = (c: TargetContext) => {
  c.signal.throwIfAborted();
  const remaining = c.deadlineMs - Date.now();
  if (remaining <= 0) throw fail('deadline');
  return Math.min(remaining, 2 ** 31 - 1);
};

// A canonical bounded tree hash, including relative names and executable modes.
// Installed and source trees use the same algorithm; no app bytes enter evidence.
const maxAppBytes = 512 * 1024 * 1024;
const maxAgentBytes = 256 * 1024 * 1024;
function treeFiles(directory: string, maxBytes: number, check = () => {}) {
  const files: string[] = []; let bytes = 0, entries = 0;
  const walk = (relative: string) => {
    check();
    const full = join(directory, relative), stat = lstatSync(full);
    if (++entries > 4096 || stat.isSymbolicLink()) throw fail('unsupported_app_tree');
    if (stat.isDirectory()) {
      const names = readdirSync(full).sort();
      if (names.length > 4096) throw fail('unsupported_app_tree');
      for (const name of names) walk(join(relative, name));
    } else if (stat.isFile()) {
      bytes += stat.size;
      if (bytes > maxBytes || relative.length > 512) throw fail('app_limit');
      files.push(relative);
    } else throw fail('unsupported_app_tree');
  };
  if (!lstatSync(directory).isDirectory()) throw fail('invalid_app');
  walk('');
  return files;
}
function appFiles(directory: string, check = () => {}) {
  const files = treeFiles(directory, maxAppBytes, check);
  if (!files.includes('Info.plist')) throw fail('invalid_app');
  return files;
}
async function copyTree(source: string, destination: string, files: string[]) {
  for (const file of files) {
    const dest = join(destination, file); await mkdir(join(dest, '..'), {recursive: true});
    await copyFile(join(source, file), dest); await chmod(dest, lstatSync(join(source, file)).mode & 0o777);
  }
}
// One pass yields both digests from the same file reads: the declared,
// mode-bound digest and the names-and-bytes digest of exactly those bytes.
function treeDigests(directory: string, products = false): {declared: string; content: string} {
  const declared = createHash('sha256'), content = createHash('sha256');
  // Debug builds can have large kernel and framework files. Hash in fixed
  // chunks and enforce the tree limit again on the opened files.
  const buffer = Buffer.allocUnsafe(1024 * 1024);
  let total = 0;
  for (const file of products ? treeFiles(directory, maxAgentBytes) : appFiles(directory)) {
    const fd = openSync(join(directory, file), constants.O_RDONLY | constants.O_NOFOLLOW);
    try {
      const info = fstatSync(fd);
      total += info.size;
      if (!info.isFile() || total > (products ? maxAgentBytes : maxAppBytes)) throw fail('app_changed');
      declared.update(JSON.stringify([file, info.mode & 0o111, info.size]) + '\n');
      content.update(JSON.stringify([file, info.size]) + '\n');
      let remaining = info.size;
      while (remaining > 0) {
        const n = readSync(fd, buffer, 0, Math.min(buffer.length, remaining), null);
        if (!n) throw fail('app_changed');
        const chunk = buffer.subarray(0, n);
        declared.update(chunk);
        content.update(chunk);
        remaining -= n;
      }
      if (readSync(fd, buffer, 0, 1, null)) throw fail('app_changed');
    } finally { closeSync(fd); }
  }
  return {declared: declared.digest('hex'), content: content.digest('hex')};
}
export function iosAppDigest(directory: string): string { return treeDigests(directory).declared; }
/** Names and bytes only. The Simulator installer rewrites file modes (every
 * file but the main executable becomes 0644), so an installed tree is compared
 * with the frozen copy it came from, never with the declared mode-bound digest.
 * @internal */
export function iosInstalledDigest(directory: string): string { return treeDigests(directory).content; }
/** A launch PID is only a hint. Check the live process state and the
 * executable in this installation together, before trusting a stop.
 * @internal */
export async function iosStoppedLaunch(launch: string, bundleId: string, executable: string,
    inspect: (pid: string) => Promise<string>): Promise<boolean> {
  const prefix = bundleId + ': ';
  if (!launch.startsWith(prefix) || !executable) return false;
  const pid = launch.slice(prefix.length);
  if (!/^[1-9][0-9]{0,9}$/.test(pid)) return false;
  const row = await inspect(pid).catch(() => '');
  return /^T\S*[ \t]+(.+)$/.exec(row)?.[1] === executable;
}
/** What one second of the host's `sample` says about a process's main
 * thread. `running`: it reached its run loop's wait, so it takes events.
 * `blocked`: nearly every sample ends in the same call, outside that wait: a
 * lock it does not get, a sleep, a thread suspended where it stood. `busy`:
 * it ran the whole second without reaching the wait. Undefined when the text
 * holds no main thread or too few samples to say. Only counts and the names
 * of system calls are read; nothing of the text is kept.
 * @internal */
export function iosMainThread(text: string): 'running' | 'blocked' | 'busy' | undefined {
  const lines = text.split('\n');
  const start = lines.findIndex(line => /^ {4}\d+ Thread_\S+ +DispatchQueue_1: com\.apple\.main-thread/.test(line));
  if (start < 0) return undefined;
  const total = Number(/^ +(\d+)/.exec(lines[start])![1]);
  if (total < 100) return undefined;
  // The thread's call tree: one line per frame, deeper frames further right.
  const frames: {depth: number; count: number; symbol: string}[] = [];
  for (let i = start + 1; i < lines.length && frames.length < 8192; i++) {
    const frame = /^( {4}\+[ !:|+]*)(\d+) (.*?)(?: {2}\(in .*| {2}\[0x.*|)$/.exec(lines[i]);
    if (!frame) break;
    frames.push({depth: frame[1].length, count: Number(frame[2]), symbol: frame[3]});
  }
  if (frames.some(frame => frame.symbol === '__CFRunLoopServiceMachPort')) return 'running';
  const leaves = frames.filter((frame, i) => i + 1 >= frames.length || frames[i + 1].depth <= frame.depth);
  return leaves.some(leaf => leaf.count >= 0.95 * total) ? 'blocked' : 'busy';
}
/** Why a supported restart did not reach the app's first frame, from
 * independent observations only: whether XCTest reported the app in front,
 * the agent's own answer (undefined when it gave none in time) and the host's
 * read of the app's process. A missing process after a reported foreground
 * is an exit; without one it is a launch that failed (or a process that
 * exited before XCTest saw it). XCTest can take a minute to report a failed
 * launch, so a wait that ran out counts as one only while the observer's own
 * process was still working: after `terminate` the app is gone anyway, which
 * says nothing when the observer never acted on the request. Closed tokens;
 * no process ID, bundle ID or screen content.
 * @internal */
export type IOSRestartFailure = 'launch_failed' | 'exited' | 'stopped' | 'background' | 'no_frame' | 'observer_unavailable' | 'unknown';
/** @internal */
export function iosRestartFailure(foregroundSeen: boolean, reply: string | undefined,
    process: TargetLayerEvidence['appProcess'], observer: TargetLayerEvidence['appProcess'] = 'gone'): IOSRestartFailure {
  if (process === 'gone') {
    if (foregroundSeen) return 'exited';
    if (reply !== undefined || observer === 'running') return 'launch_failed';
    return observer === 'unread' ? 'unknown' : 'observer_unavailable';
  }
  if (process === 'stopped') return 'stopped';
  if (reply === undefined) return 'observer_unavailable';
  if (process === 'unread') return 'unknown';
  if (reply === 'missing') return 'background';
  return foregroundSeen && reply === 'expired' ? 'no_frame' : 'unknown';
}
/** The supported restart after `terminate`: XCTest activates (and so
 * launches) the app in the same automation session, then waits for its first
 * frame. Foreground alone satisfies nothing: the caller still asserts the
 * screen it expects. Both waits run inside the caller's deadline, less a
 * share kept for the diagnosis, so a failure is named within the original
 * bound rather than after it. Never retried, never relaunched by simctl.
 * @internal */
export async function iosRestart(agent: () => DeviceChannel, appProcess: ProcessProbe, agentProcess: ProcessProbe, c: TargetContext): Promise<void> {
  const reserve = Math.min(5000, Math.max(0, Math.floor((c.deadlineMs - Date.now()) / 4)));
  const share: TargetContext = {signal: c.signal, deadlineMs: c.deadlineMs - reserve};
  let foregroundSeen = false;
  try {
    await agent().call(deviceRequestContext(share), 'activate');
    foregroundSeen = true;
    await agent().call(deviceRequestContext(share), 'viewport');
    return;
  } catch (error) {
    if (c.signal.aborted || reserve < 250) throw error;
    // A validated reply came from a live XCTest observer; a closed or
    // silent channel did not, and its foreground state stays unknown.
    const reply = error instanceof DeviceReplyError ? error.code : undefined;
    // An early activation failure must not lend the probe unused launch time.
    const deadlineMs = Math.min(c.deadlineMs - 100, Date.now() + reserve);
    // A channel that closed before the wait ran out has lost its observer.
    const waited = reply === undefined && Date.now() >= share.deadlineMs - 50;
    const process = await processState(appProcess, {signal: c.signal, deadlineMs});
    const observer = waited && process === 'gone' && !foregroundSeen
      ? await processState(agentProcess, {signal: c.signal, deadlineMs}) : 'gone';
    throw new Error(`9lives iOS: restart_${iosRestartFailure(foregroundSeen, reply, process, observer)}`, {cause: error});
  }
}
function command(file: string, args: string[], c: TargetContext, env: NodeJS.ProcessEnv, input?: string): Promise<string> {
  return new Promise((yes, no) => {
    const child = execFile(file, args, {signal: c.signal, timeout: milliseconds(c), maxBuffer: 256 * 1024, env},
      (error, stdout) => error ? no(fail('device_command_failed')) : yes(stdout.trim()));
    if (input !== undefined) {
      if (!child.stdin) return no(fail('device_command_failed'));
      child.stdin.once('error', () => no(fail('device_command_failed')));
      child.stdin.end(input);
    }
  });
}

const agentBundleId = 'dev.ninelives.Agent.xctrunner';
function systemAppsOnly(json: string): boolean {
  let inventory: unknown;
  try { inventory = JSON.parse(json); } catch { return false; }
  if (!inventory || typeof inventory !== 'object' || Array.isArray(inventory)) return false;
  const entries = Object.entries(inventory);
  return entries.length > 0 && entries.every(([id, app]) =>
    /^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$/.test(id) && app && typeof app === 'object' &&
    !Array.isArray(app) && app.ApplicationType === 'System' && app.CFBundleIdentifier === id);
}
async function freePort() {
  const server = createServer();
  await new Promise<void>((yes, no) => { server.once('error', no); server.listen(0, '127.0.0.1', yes); });
  const port = (server.address() as {port: number}).port;
  await new Promise<void>((yes, no) => server.close(error => error ? no(error) : yes()));
  return port;
}

/** Experimental: one new Simulator and local Appium/XCUITest server per test.
 * Shared TargetApp owns assertion polling. This driver dispatches mutations
 * once, re-observes identifiers, and never substitutes labels or coordinates. */
export function iosTargetDriver(options: IOSTargetOptions): TargetDriver {
  if ('agentProducts' in options || 'templateUDID' in options) throw fail('invalid_options');
  return createIOSDriver(options);
}

export type NativeIOSTargetOptions = Pick<IOSTargetOptions, 'appId' | 'app' | 'appSHA256' | 'bundleId' | 'runtime' | 'deviceType'> & {
  /** Omit to use the installed driver, or supply an absolute Build/Products directory. */
  agentProducts?: string;
  /** Clone a dedicated, shut down 9l-template-* Simulator for each attempt. */
  templateUDID?: string;
  /** Test ID aliases for exact accessible button labels. No implicit fallback. */
  buttonLabels?: Record<string, string>;
  /** Exact accessible text or a read-only literal prefix or substring. */
  textLabels?: TextLabels;
};

/** Experimental owned XCTest agent. Never starts or falls back to Appium. */
export function nativeIOSTargetDriver(options: NativeIOSTargetOptions): TargetDriver {
  if ((options.templateUDID !== undefined && (typeof options.templateUDID !== 'string' || !uuid.test(options.templateUDID))) ||
      ('agentProducts' in options && (typeof options.agentProducts !== 'string' || !isAbsolute(options.agentProducts) || options.agentProducts.length > 1024)) ||
      ['toolsRoot', 'wdaProducts', 'biometrics', 'appTree'].some(key => key in options)) throw fail('invalid_options');
  options = structuredClone(options);
  if (options.agentProducts) return createIOSDriver(options, options.agentProducts, undefined, options.buttonLabels, options.templateUDID, options.textLabels);
  const installed = installedDriver('ios');
  return createIOSDriver(options, installed.path, installed, options.buttonLabels, options.templateUDID, options.textLabels);
}

function createIOSDriver(options: IOSTargetOptions, agentProducts?: string, installed?: ReturnType<typeof installedDriver>,
    buttonLabels?: Record<string, string>, templateUDID?: string, textLabels?: TextLabels): TargetDriver {
  if (!/^[A-Za-z0-9_-]{1,64}$/.test(options.appId) || !/^[a-f0-9]{64}$/.test(options.appSHA256) ||
      !/^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)+$/.test(options.bundleId) || options.bundleId.length > 200 ||
      !/^com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9]{1,3}(-[0-9]{1,5}){1,2}$/.test(options.runtime) ||
      !/^com\.apple\.CoreSimulator\.SimDeviceType\.[A-Za-z0-9-]{1,80}$/.test(options.deviceType) ||
      (options.wdaProducts !== undefined && (typeof options.wdaProducts !== 'string' || !isAbsolute(options.wdaProducts) || options.wdaProducts.length > 1024)) ||
      (options.biometrics !== undefined && (typeof options.biometrics !== 'object' || options.biometrics === null ||
        Object.keys(options.biometrics).join() !== 'enrolled' || typeof options.biometrics.enrolled !== 'boolean')) ||
      (options.appTree !== undefined && options.appTree !== 'flutter')) throw fail('invalid_options');
  const owner = `9l-ios-${randomUUID()}`, controller = new AbortController();
  const tools = resolve(options.toolsRoot ?? join(homedir(), '.9l/ios-tools'));
  const env: NodeJS.ProcessEnv = {};
  for (const key of ['PATH', 'HOME', 'USER', 'LOGNAME', 'LANG', 'LC_ALL', 'DEVELOPER_DIR']) if (process.env[key]) env[key] = process.env[key];
  let directory = '', app = '', udid = '', session = '', base = '', ownership = '';
  let agent: DeviceChannel | undefined;
  let digestSupported = false;
  const currentAgent = () => {
    if (!agent || closed) throw fail('session_unavailable');
    return agent;
  };
  let server: ChildProcess | undefined, serverFailed = false;
  let opening: Promise<void> | undefined, closing: Promise<void> | undefined, closed = false;
  let phase: SetupPhase = 'tools';
  const timings = new OpenTimings();
  // The app was just installed into the same directory of containers that
  // will receive the agent's runner.
  let bundles = '';
  const startup = new AgentStartup(() => bundles);
  const enter = (next: SetupPhase) => {
    phase = next;
    if (agentProducts) timings.enter(next);
  };
  let evidence: IOSRuntime | undefined, creationStarted = false;
  // For the layer probe: the agent's own port, the app's process name, when
  // the session started, how the last lookup and the last command ended, and
  // the type and rectangle each control last had. Driver memory only.
  let wdaPort = 0, executable = '', sessionStartedAt = 0, probing = false;
  let lookupBefore: TargetLayerEvidence['lookupBefore'] = 'none', commandFailed = false;
  type Seen = {type: string; rect: Rect};
  const seen = new Map<string, Seen>();
  const check = (c: TargetContext) => {
    milliseconds(c);
    if (closed || serverFailed || (server && (server.exitCode !== null || server.signalCode !== null))) throw fail('runtime_unavailable');
  };
  const simctl = (args: string[], c: TargetContext) => command('/usr/bin/xcrun', ['simctl', ...args], c, env);
  let launch = '', installedExecutable = '';
  const launchNative = async (c: TargetContext) => {
    launch = await simctl(['launch', udid, options.bundleId], c);
  };
  // One bounded WebDriver exchange. `error` is the W3C error code the server
  // answered with, if any; transport failures and oversized or malformed
  // answers throw.
  const exchange = async (path: string, c: TargetContext, method = 'GET', body?: unknown): Promise<{value: any; error?: string}> => {
    check(c);
    const signal = AbortSignal.any([c.signal, controller.signal, AbortSignal.timeout(milliseconds(c))]);
    try {
      const response = await fetch(base + path, {method, signal, redirect: 'error', headers: {'content-type': 'application/json'},
        ...(body === undefined ? {} : {body: JSON.stringify(body)})});
      const reader = response.body?.getReader();
      if (!reader) throw fail('invalid_response');
      const chunks: Uint8Array[] = []; let size = 0;
      for (;;) {
        const {done, value} = await reader.read();
        if (done) break;
        size += value.length;
        if (size > 64 * 1024) { await reader.cancel(); throw fail('response_limit'); }
        chunks.push(value);
      }
      const data = JSON.parse(Buffer.concat(chunks).toString('utf8'));
      if (!data || !Object.hasOwn(data, 'value')) throw fail('invalid_response');
      check(c);
      const error = typeof data.value?.error === 'string' ? data.value.error : !response.ok ? 'unknown error' : undefined;
      if (!probing) commandFailed = false;
      return {value: data.value, ...(error ? {error} : {})};
    } catch { if (!probing) commandFailed = true; throw fail('transport_or_driver_failed'); }
  };
  const request = async (path: string, c: TargetContext, method = 'GET', body?: unknown): Promise<any> => {
    const answer = await exchange(path, c, method, body);
    if (answer.error) { if (!probing) commandFailed = true; throw fail('transport_or_driver_failed'); }
    return answer.value;
  };
  const endpoint = (path: string, c: TargetContext, method = 'GET', body?: unknown) => {
    if (!session) throw fail('session_unavailable');
    return request(`/session/${session}${path}`, c, method, body);
  };
  // The on-screen keyboard, if one is up: the app's keyboard element.
  const keyboards = async (c: TargetContext): Promise<string[]> => {
    const values = await endpoint('/elements', c, 'POST', {using: '-ios class chain', value: '**/XCUIElementTypeKeyboard'});
    if (!Array.isArray(values) || values.length > 8 || values.some(v => typeof v?.[elementKey] !== 'string')) throw fail('invalid_elements');
    return values.map(v => v[elementKey] as string);
  };
  const rect = async (ref: string, c: TargetContext): Promise<Rect> => {
    const r = await endpoint(`/element/${ref}/rect`, c);
    if (![r?.x, r?.y, r?.width, r?.height].every(n => typeof n === 'number' && Number.isFinite(n))) throw fail('invalid_property');
    return r;
  };
  const overlaps = (a: Rect, b: Rect) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
  // The text of a system alert in front of the app, or undefined when none
  // is. Alerts belong to SpringBoard, not to the app's hierarchy.
  const alertText = async (c: TargetContext): Promise<string | undefined> => {
    if (!session) throw fail('session_unavailable');
    const answer = await exchange(`/session/${session}/alert/text`, c);
    if (answer.error === 'no such alert') return undefined;
    if (answer.error || typeof answer.value !== 'string') throw fail('transport_or_driver_failed');
    return answer.value;
  };
  const appCommand = (name: 'terminateApp' | 'activateApp', c: TargetContext) =>
    endpoint('/execute/sync', c, 'POST', {script: `mobile: ${name}`, args: [{bundleId: options.bundleId}]});
  // A clone command alone cannot authorize boot or deletion of its output.
  // Match the source and our unique destination in a fresh inventory.
  const checkTemplate = async (id: string, c: TargetContext, clone?: string) => {
    const devices = JSON.parse(await simctl(['list', 'devices', '-j'], c)).devices;
    if (!devices || typeof devices !== 'object' || Array.isArray(devices)) throw fail('invalid_devices');
    const all = Object.entries(devices).flatMap(([runtime, list]) => {
      if (!Array.isArray(list)) throw fail('invalid_devices');
      return list.map(d => ({...d, runtime}));
    });
    const matches = (id: string) => all.filter(d => typeof d.udid === 'string' && d.udid.toUpperCase() === id.toUpperCase());
    const compatible = (d: typeof all[number]) => d.state === 'Shutdown' && d.isAvailable === true &&
      d.deviceTypeIdentifier === options.deviceType && d.runtime === options.runtime;
    const source = matches(id);
    if (source.length !== 1 || !compatible(source[0]) || typeof source[0].name !== 'string' ||
        !/^9l-template-[a-zA-Z0-9_-]{1,64}$/.test(source[0].name)) throw fail('invalid_template');
    const named = all.filter(d => d.name === owner);
    if (clone === undefined) {
      if (named.length) throw fail('ownership_mismatch');
    } else if (named.length !== 1 || matches(clone).length !== 1 || !compatible(named[0]) ||
        named[0].udid !== clone || clone.toUpperCase() === id.toUpperCase()) throw fail('ownership_mismatch');
  };
  // The simulator's biometric state, set through the same notifications
  // Simulator's Features menu posts, and Face ID permission for the app,
  // which the simulator's privacy daemon reads from its TCC database.
  // simctl privacy has no Face ID service. Every value is fixed or validated.
  const notify = (args: string[], c: TargetContext) => simctl(['spawn', udid, 'notifyutil', ...args], c);
  const prepareBiometrics = async (c: TargetContext) => {
    if (!options.biometrics) return;
    const enrolled = options.biometrics.enrolled ? '1' : '0';
    await notify(['-s', 'com.apple.BiometricKit.enrollmentChanged', enrolled], c);
    await notify(['-p', 'com.apple.BiometricKit.enrollmentChanged'], c);
    if (!options.biometrics.enrolled) return;
    const home = await simctl(['getenv', udid, 'HOME'], c);
    if (!isAbsolute(home) || !home.includes(udid)) throw fail('invalid_device_home');
    const database = join(home, 'Library/TCC/TCC.db');
    await command('/usr/bin/sqlite3', [database, 'INSERT OR REPLACE INTO access (service, client, client_type, auth_value, auth_reason, auth_version) ' +
      `VALUES ('kTCCServiceFaceID', '${options.bundleId}', 0, 2, 2, 1)`], c, env);
    if (await command('/usr/bin/sqlite3', [database, `SELECT auth_value FROM access WHERE service = 'kTCCServiceFaceID' AND client = '${options.bundleId}' AND client_type = 0`], c, env) !== '2') throw fail('biometric_permission_failed');
    // The privacy daemon caches decisions; launchd restarts it on next use.
    await simctl(['spawn', udid, 'launchctl', 'stop', 'com.apple.tccd'], c);
  };
  // A digest of the simulator's display, read through a file in this
  // driver's private directory and removed at once; the image is never kept.
  const displayDigest = async (c: TargetContext) => {
    const file = join(directory, `display-${randomUUID()}.png`);
    try {
      await simctl(['io', udid, 'screenshot', '--type=png', file], c);
      return createHash('sha256').update(await readFile(file)).digest('hex');
    } finally { await rm(file, {force: true}); }
  };
  // The app's process, read on the Mac: a Simulator's processes are the
  // host's. launchd names the app's job by its bundle identifier; `ps` says
  // whether the process is suspended; one second of `sample` says whether
  // its main thread takes events. The sample is a file in this driver's
  // private directory, read once and removed; only the token leaves here.
  const appProcess = async (c: TargetContext): Promise<TargetLayerEvidence['appProcess']> => {
    try {
      // The Simulator's launchctl can stall for the whole probe window.
      // Read the Mac's process table first, even if the agent timed out.
      if (agentProducts && await iosStoppedLaunch(launch, options.bundleId, installedExecutable,
          pid => command('/bin/ps', ['-ww', '-p', pid, '-o', 'stat=', '-o', 'comm='], c, env))) return 'stopped';
      const jobs = (await simctl(['spawn', udid, 'launchctl', 'list'], c)).split('\n').map(line => line.split('\t'));
      if (jobs.length < 2) return 'unread';
      const job = jobs.find(cells => cells.length === 3 && cells[2].startsWith(`UIKitApplication:${options.bundleId}[`));
      if (!job || !/^[1-9][0-9]{0,9}$/.test(job[0])) return 'gone';
      if ((await command('/bin/ps', ['-o', 'stat=', '-p', job[0]], c, env)).startsWith('T')) return 'stopped';
      const file = join(directory, `sample-${randomUUID()}.txt`);
      try {
        await command('/usr/bin/sample', [job[0], '1', '1', '-mayDie', '-file', file], c, env);
        if (lstatSync(file).size > 16 * 1024 * 1024) return 'unread';
        return iosMainThread(await readFile(file, 'utf8')) ?? 'unread';
      } finally { await rm(file, {force: true}); }
    } catch { return 'unread'; }
  };
  // The XCTest agent's own process: listed and not suspended, or not. It is
  // never sampled; `running` says only that it could still have answered.
  const agentProcess = async (c: TargetContext): Promise<TargetLayerEvidence['appProcess']> => {
    try {
      const jobs = (await simctl(['spawn', udid, 'launchctl', 'list'], c)).split('\n').map(line => line.split('\t'));
      if (jobs.length < 2) return 'unread';
      const job = jobs.find(cells => cells.length === 3 && cells[2].startsWith(`UIKitApplication:${agentBundleId}[`));
      if (!job || !/^[1-9][0-9]{0,9}$/.test(job[0])) return 'gone';
      const stat = await command('/bin/ps', ['-o', 'stat=', '-p', job[0]], c, env);
      return !stat ? 'unread' : stat.startsWith('T') ? 'stopped' : 'running';
    } catch { return 'unread'; }
  };
  // The host's first `sample` of a Simulator runtime resolves that runtime's
  // symbols and takes longer than the probe's whole bound (11 s measured,
  // then under 2 s). One sample of the Simulator's own SpringBoard, taken
  // while the session starts, pays that once: the app is not touched, the
  // output is removed unread, and a failure only leaves the probe slower.
  const warmSampler = async () => {
    const bounded: TargetContext = {signal: controller.signal, deadlineMs: Date.now() + 60_000};
    const file = join(directory, `sample-${randomUUID()}.txt`);
    try {
      const jobs = (await simctl(['spawn', udid, 'launchctl', 'list'], bounded)).split('\n').map(line => line.split('\t'));
      const springboard = jobs.find(cells => cells.length === 3 && cells[2] === 'com.apple.SpringBoard');
      if (springboard && /^[1-9][0-9]{0,9}$/.test(springboard[0])) await command('/usr/bin/sample', [springboard[0], '1', '1', '-mayDie', '-file', file], bounded, env);
    } catch { /* the probe reads what it can within its bound */ } finally { await rm(file, {force: true}).catch(() => {}); }
  };
  const install = async (c: TargetContext) => {
    // Reverify the frozen copy against the declared digest before every
    // install, and the installed tree against that copy's names and bytes
    // afterwards (the installer rewrites modes). A changed build never reaches
    // a target assertion.
    check(c);
    // Both digests come from one read, so the baseline is exactly the bytes
    // that matched appSHA256.
    const frozen = treeDigests(app);
    if (frozen.declared !== options.appSHA256) throw new TargetSetupError({classification: 'mismatch', reason: 'build-digest', stage: 'open'});
    await simctl(['install', udid, app], c);
    const installed = await simctl(['get_app_container', udid, options.bundleId, 'app'], c);
    if (!isAbsolute(installed) || iosInstalledDigest(installed) !== frozen.content) throw fail('installed_build_mismatch');
    bundles = dirname(dirname(installed));
    installedExecutable = executable ? join(installed, executable) : '';
    check(c);
  };
  // The session asks WebDriverAgent to answer a lookup with each match's
  // type and rectangle too, so the layer probe knows where a control last
  // was without another request. Neither is content, and neither leaves
  // this driver.
  const shape = (value: any): Seen | undefined => {
    const r = value?.rect;
    return typeof value?.type === 'string' && /^XCUIElementType[A-Za-z]{1,48}$/.test(value.type) &&
      [r?.x, r?.y, r?.width, r?.height].every(n => Number.isInteger(n) && Math.abs(n) <= 65_535) ? {type: value.type, rect: {x: r.x, y: r.y, width: r.width, height: r.height}} : undefined;
  };
  const lookup = async (predicate: string, c: TargetContext): Promise<{ids: string[]; shapes: (Seen | undefined)[]}> => {
    const values = await endpoint('/elements', c, 'POST', {using: '-ios predicate string', value: predicate});
    if (!Array.isArray(values) || values.some(v => !v || typeof v[elementKey] !== 'string' || !/^[A-Za-z0-9-]{1,128}$/.test(v[elementKey]))) throw fail('invalid_elements');
    const ids = values.map(v => v[elementKey] as string);
    if (new Set(ids).size !== ids.length) throw fail('invalid_elements');
    return {ids, shapes: values.map(shape)};
  };
  const find = async (id: string, c: TargetContext): Promise<string[]> => {
    if (!controlPattern.test(id)) throw fail('invalid_control');
    // WDA exposes name = identifier || label, but no raw identifier attribute.
    // Excluding label equality prevents fallback. Identifiers equal to their
    // labels are deliberately unsupported, even if an identifier is present.
    let found: Awaited<ReturnType<typeof lookup>>;
    try { found = await lookup(`name == "${id}" AND label != "${id}"`, c); } catch (error) { if (!probing) lookupBefore = 'failed'; throw error; }
    if (!probing) {
      lookupBefore = 'ok';
      if (found.ids.length === 1 && found.shapes[0]) { seen.delete(id); seen.set(id, found.shapes[0]); if (seen.size > 256) seen.delete(seen.keys().next().value!); }
    }
    return found.ids.slice(0, 2);
  };
  const element = async (id: string, c: TargetContext) => {
    const ids = await find(id, c);
    if (ids.length !== 1) throw fail(ids.length ? 'ambiguous_control' : 'missing_control');
    return `/element/${ids[0]}`;
  };
  const bool = (value: unknown) => {
    if (value === true || value === 'true') return true;
    if (value === false || value === 'false') return false;
    throw fail('invalid_property');
  };
  const cleanup = async () => {
    // Closing the transport alone does not stop a native action. Stop our
    // server's process group, then shut down and delete only our simulator.
    let failed = false;
    if (server?.pid) {
      try { await stopServerGroup(server.pid); } catch { failed = true; }
    }
    if (creationStarted) {
      const bounded = (ms: number): TargetContext => ({signal: AbortSignal.timeout(ms), deadlineMs: Date.now() + ms});
      // Ours by the unguessable name or the identifier create returned, never by "booted".
      const inventory = async () => {
        const devices = JSON.parse(await simctl(['list', 'devices', '-j'], bounded(cleanupInventoryMs))).devices;
        if (!devices || typeof devices !== 'object') throw fail('invalid_devices');
        return Object.entries(devices).flatMap(([runtime, list]) =>
          Array.isArray(list) ? list.filter(d => d && (d.name === owner || (udid && d.udid === udid))).map(d => ({...d, runtime})) : []);
      };
      try {
        let target = udid;
        if (!target) {
          // A canceled simctl create can lose its stdout. Only then does
          // removal depend on an inventory, matched by exact runtime and type.
          const named = await inventory();
          if (named.length > 1 || named.some(d => d.runtime !== options.runtime || d.deviceTypeIdentifier !== options.deviceType ||
              typeof d.udid !== 'string' || !uuid.test(d.udid) || d.udid.toUpperCase() === templateUDID?.toUpperCase())) throw fail('ownership_mismatch');
          target = named[0]?.udid ?? '';
        }
        if (target) {
          // Boot cancellation can race any observed state, so always request
          // shutdown and never let its failure or hang cost deletion its time.
          try { await simctl(['shutdown', target], bounded(cleanupShutdownMs)); } catch {}
          try { await simctl(['delete', target], bounded(cleanupDeleteMs)); } catch {}
        }
        // Absence in a fresh inventory decides success, not a command's exit code.
        if ((await inventory()).length) throw fail('cleanup_failed');
        await rm(ownership);
      } catch { failed = true; }
    } else if (ownership) {
      // Written, but create was never reached: there is nothing to remove.
      try { await rm(ownership, {force: true}); } catch { failed = true; }
    }
    if (directory) { try { await rm(directory, {recursive: true, force: true}); } catch { failed = true; } }
    if (failed) throw fail('cleanup_failed');
  };
  const driver: TargetDriver = {
    kind: 'ios', appId: options.appId, version: targetVersion, capabilities: targetCapabilities,
    open(context) {
      if (opening || closed) return Promise.reject(fail('already_open_or_closed'));
      const c = {...context, signal: AbortSignal.any([context.signal, controller.signal])};
      opening = (async () => {
        enter('tools');
        try {
          check(c);
          if (process.platform !== 'darwin') throw fail('requires_macos');
          const scratch = process.env.NINELIVES_TARGET_SCRATCH_DIR;
          if (!scratch || !isAbsolute(scratch)) throw fail('missing_owned_scratch');
          directory = await mkdtemp(join(scratch, 'ios-'));
          env.TMPDIR = directory;
          let socket = '', plan = '', agentSHA256 = '';
          if (agentProducts) {
            const sockets = process.env.NINELIVES_TARGET_SOCKET_DIR;
            if (!sockets || !isAbsolute(sockets)) throw fail('missing_owned_scratch');
            socket = join(sockets, `ios-${randomUUID().slice(0, 8)}`);
            if (Buffer.byteLength(socket) > 102) throw fail('socket_path_limit');
            const products = join(directory, 'agent');
            await copyTree(agentProducts, products, treeFiles(agentProducts, maxAgentBytes, () => check(c)));
            if (installed && treeDigests(products, true).declared !== installed.sha256) throw fail('agent_digest_mismatch');
            const plans = readdirSync(products).filter(name => name.endsWith('.xctestrun'));
            if (plans.length !== 1 || !plans[0].startsWith('NineLives_')) throw fail('invalid_agent');
            plan = join(products, plans[0]);
            const target = 'TestConfigurations.0.TestTargets.0';
            const field = (key: string) => command('/usr/bin/plutil', ['-extract', `${target}.${key}`, 'raw', '-o', '-', plan], c, env);
            const host = 'Debug-iphonesimulator/NineLives-Runner.app', plugin = 'PlugIns/NineLives.xctest';
            if (await field('TestHostBundleIdentifier') !== agentBundleId ||
                await field('TestHostPath') !== `__TESTROOT__/${host}` || await field('TestBundlePath') !== `__TESTHOST__/${plugin}`) throw fail('invalid_agent');
            agentSHA256 = iosAppDigest(join(products, host, plugin));
            for (const [key, value] of [['NINELIVES_SOCKET', socket], ['NINELIVES_BUNDLE', options.bundleId]]) {
              await command('/usr/bin/plutil', ['-insert', `${target}.EnvironmentVariables.${key}`, '-string', value, plan], c, env);
            }
          } else {
            for (const [name, version] of [['appium', iosVersions.appium], ['appium-xcuitest-driver', iosVersions.xcuitest]]) {
              if (JSON.parse(await readFile(join(tools, 'node_modules', name, 'package.json'), 'utf8')).version !== version) throw fail('tool_version_mismatch');
            }
            env.APPIUM_HOME = directory;
            await mkdir(join(directory, 'node_modules'));
            for (const name of ['appium', 'appium-xcuitest-driver']) await symlink(join(tools, 'node_modules', name), join(directory, 'node_modules', name), 'dir');
            await writeFile(join(directory, 'package.json'), JSON.stringify({private: true, dependencies: {appium: iosVersions.appium, 'appium-xcuitest-driver': iosVersions.xcuitest}}));
          }
          enter('artifact');
          app = join(directory, 'App.app'); await mkdir(app);
          const source = resolve(options.app);
          await copyTree(source, app, appFiles(source, () => check(c)));
          if (iosAppDigest(app) !== options.appSHA256) throw new TargetSetupError({classification: 'mismatch', reason: 'build-digest', stage: 'open'});
          const plist = (key: string) => command('/usr/libexec/PlistBuddy', ['-c', `Print :${key}`, join(app, 'Info.plist')], c, env);
          if (await plist('CFBundleIdentifier') !== options.bundleId || await plist('DTPlatformName') !== 'iphonesimulator') throw fail('app_platform_or_bundle_mismatch');
          const version = await plist('CFBundleShortVersionString'), build = await plist('CFBundleVersion');
          if (options.appTree === 'flutter') {
            // The app's process name, to find its own lines in the device log.
            executable = await plist('CFBundleExecutable');
            if (!/^[A-Za-z0-9_][A-Za-z0-9_. -]{0,63}$/.test(executable)) throw fail('invalid_app');
          } else if (agentProducts) {
            const name = await plist('CFBundleExecutable').catch(() => '');
            if (name && !/[/\r\n]/.test(name) && name !== '.' && name !== '..') executable = name;
          }
          if (options.wdaProducts !== undefined) {
            // Checked and copied before any device exists. xcodebuild writes its
            // logs beside the products, so each driver runs its own copy.
            enter('wda');
            const wdaPlist = (key: string) => command('/usr/libexec/PlistBuddy', ['-c', `Print :${key}`, join(options.wdaProducts!, wdaRunner, 'Info.plist')], c, env);
            if (await wdaPlist('CFBundleIdentifier') !== wdaBundleId || await wdaPlist('DTPlatformName') !== 'iphonesimulator') throw fail('wda_platform_or_bundle_mismatch');
            await copyTree(options.wdaProducts, join(directory, 'wda/Build/Products'), treeFiles(options.wdaProducts, maxAgentBytes, () => check(c)));
          }
          enter('runtime');
          const xcodeInfo = await command('/usr/bin/xcodebuild', ['-version'], c, env);
          if (installed && /^Build version ([a-zA-Z0-9]+)$/m.exec(xcodeInfo)?.[1] !== installed.xcodeBuild) throw fail('xcode_build_mismatch');
          const xcode = /^Xcode ([0-9.]+)\n/.exec(xcodeInfo)?.[1] ?? '';
          const runtimes = JSON.parse(await simctl(['list', 'runtimes', '-j'], c)).runtimes;
          const runtime = Array.isArray(runtimes) ? runtimes.filter(r => r.identifier === options.runtime && r.isAvailable === true) : [];
          if (runtime.length !== 1 || typeof runtime[0].version !== 'string') throw fail('runtime_unavailable');
          if (templateUDID) await checkTemplate(templateUDID, c);
          // Recorded before the device exists and removed only once it is
          // confirmed gone. If this worker is stopped first, the engine reads
          // the record and removes exactly this device; see docs/ios-driver.md.
          ownership = join(scratch, `${owner}.owned.json`);
          await writeFile(ownership, JSON.stringify({version: 1, name: owner, runtime: options.runtime, deviceType: options.deviceType}), {mode: 0o600, flag: 'wx'});
          creationStarted = true;
          enter('create');
          // Only a well-formed identifier is trusted later; anything else is
          // recovered by name during cleanup.
          const created = await simctl(templateUDID ? ['clone', templateUDID, owner] :
            ['create', owner, options.deviceType, options.runtime], c);
          if (!uuid.test(created)) throw fail('invalid_device');
          if (templateUDID) await checkTemplate(templateUDID, c, created);
          udid = created;
          enter('boot');
          await simctl(['boot', udid], c);
          enter('bootstatus');
          await simctl(['bootstatus', udid, '-b'], c);
          void warmSampler();
          enter('architecture');
          // Query only this fixed non-sensitive key. iOS 18 can advertise both
          // slices; record the preferred supported architecture, ARM first.
          const architectures = (await simctl(['getenv', udid, 'SIMULATOR_ARCHS'], c)).split(/\s+/);
          if (architectures.some(arch => !['arm64', 'x86_64'].includes(arch))) throw fail('invalid_architecture');
          const architecture = architectures.includes('arm64') ? 'arm64' : 'x86_64';
          enter('install');
          if (templateUDID) {
            // The disposable copy must contain only system apps. Never log
            // the listing. Reject an unknown format before installing anything.
            const apps = await simctl(['listapps', udid], c);
            // Parse the entire plist over stdin. Neither argv nor a temporary
            // file should contain the clone's inventory.
            const inventory = await command('/usr/bin/plutil', ['-convert', 'json', '-o', '-', '--', '-'], c, env, apps);
            if (!systemAppsOnly(inventory)) throw fail('template_apps_invalid');
          }
          await install(c);
          await prepareBiometrics(c);
          const metadata = {bundleId: options.bundleId, appSHA256: options.appSHA256, version, build, runtime: options.runtime,
            deviceType: options.deviceType, os: runtime[0].version, architecture, xcode, worker: createHash('sha256').update(owner).digest('hex')};
          if (agentProducts) {
            enter('server');
            startup.begin();
            const derived = join(directory, 'derived');
            await mkdir(derived);
            agent = await connectIOSAgent(socket, plan, derived, udid, options.bundleId, env, c, child => { server = child; }, startup);
            enter('session');
            await launchNative(c);
            enter('metadata');
            const [viewportWidth, viewportHeight] = await agent.call(deviceRequestContext(c), 'viewport');
            // Older 9l.device/1 agents reject unknown commands with a typed
            // invalid reply and continue serving. Never hide a broken channel.
            try {
              digestSupported = (await agent.call(deviceRequestContext(c), 'supports', 'screen-digest'))[0] === 'true';
            } catch (error) {
              if (!(error instanceof DeviceReplyError && error.code === 'invalid')) throw error;
            }
            evidence = {...metadata, deviceProtocol, agentSHA256, viewportWidth, viewportHeight};
            if (!validIOSRuntime(evidence)) throw fail('invalid_runtime_metadata');
            check(c);
            return;
          }
          const appiumPort = await freePort(), mjpegPort = await freePort();
          wdaPort = await freePort();
          check(c);
          enter('server');
          base = `http://127.0.0.1:${appiumPort}/${owner}`;
          server = spawn(process.execPath, [join(tools, 'node_modules/appium/index.js'), '--address', '127.0.0.1', '--port', String(appiumPort),
            '--base-path', `/${owner}`, '--use-drivers', 'xcuitest', '--log-level', 'error', '--log-no-colors'], {env, cwd: directory, stdio: 'ignore', detached: true});
          server.once('error', () => { serverFailed = true; });
          for (;;) {
            check(c);
            try { if ((await request('/status', c))?.ready === true) break; } catch { /* readiness reads only */ }
            await delay(100, undefined, {signal: c.signal});
          }
          enter('session');
          // The session launches the app: its log lines start here.
          sessionStartedAt = Date.now();
          const value = await request('/session', c, 'POST', {capabilities: {alwaysMatch: {
            platformName: 'iOS', 'appium:automationName': 'XCUITest', 'appium:udid': udid, 'appium:bundleId': options.bundleId,
            'appium:noReset': true, 'appium:fullReset': false, 'appium:skipLogCapture': true, 'appium:showXcodeLog': false,
            'appium:printPageSourceOnFindFailure': false,
            // The device is already booted without a window. Otherwise the
            // pinned driver shuts it down and boots it again through the
            // Simulator app, a second cold boot outside this driver's control.
            'appium:isHeadless': true,
            // xcodebuild starts WebDriverAgent from private scratch: compiled
            // there, or only run when prebuilt products were copied in.
            'appium:derivedDataPath': join(directory, 'wda'), 'appium:useNewWDA': true,
            ...(options.wdaProducts !== undefined ? {'appium:usePrebuiltWDA': true} : {}),
            'appium:wdaLocalPort': wdaPort, 'appium:mjpegServerPort': mjpegPort, 'appium:wdaBindingIP': '127.0.0.1',
            'appium:wdaLaunchTimeout': Math.min(90_000, milliseconds(c)), 'appium:wdaStartupRetries': 1,
            'appium:settings[screenshotQuality]': 2, 'appium:disableAutomaticScreenshots': true,
            // Each lookup answers with the match's type and rectangle as well.
            'appium:settings[shouldUseCompactResponses]': false, 'appium:settings[elementResponseAttributes]': 'type,rect',
          }, firstMatch: [{}]}});
          if (!value || typeof value.sessionId !== 'string' || !/^[A-Za-z0-9-]{1,128}$/.test(value.sessionId) ||
              value.capabilities?.udid !== udid || String(value.capabilities?.platformName).toLowerCase() !== 'ios') throw fail('foreign_session');
          session = value.sessionId;
          enter('metadata');
          await endpoint('/timeouts', c, 'POST', {implicit: 0});
          // The pinned server answers only the W3C rect; the legacy size route is gone.
          const viewport = await endpoint('/window/rect', c);
          evidence = {...metadata, appium: iosVersions.appium, xcuitest: iosVersions.xcuitest,
            viewportWidth: String(viewport?.width), viewportHeight: String(viewport?.height)};
          if (!validIOSRuntime(evidence)) throw fail('invalid_runtime_metadata');
          check(c);
        } catch (error) {
          // The receipt names the fixed phase and, for a rejected app, a closed
          // reason; never a provider payload, command output, path or
          // application content. The detailed local code stays in the cause.
          if (error instanceof TargetSetupError) throw new TargetSetupError({...error.record, phase}, error.cause);
          const code = error instanceof Error && error.message.startsWith('9lives iOS: ') ? error.message.slice(12) : '';
          const rejected = appPhases.includes(phase) ? appRejections[code] : undefined;
          throw new TargetSetupError(rejected ? {classification: 'mismatch', reason: rejected, stage: 'open', phase}
            : {classification: 'unknown', reason: 'device-state-unknown', stage: 'open', phase}, fail(`open_${phase}`));
        } finally {
          if (agentProducts) timings.finish();
        }
      })();
      return opening;
    },
    // The operation timer can win the race with open's TargetSetupError.
    setup: () => opening && !evidence
      ? {stage: 'open', phase, classification: 'unknown', reason: 'device-state-unknown'} : undefined,
    runtime: () => evidence,
    async reset(c) {
      launch = '';
      if (agentProducts) await currentAgent().call(c, 'terminate');
      else await appCommand('terminateApp', c);
      await simctl(['uninstall', udid, options.bundleId], c);
      await install(c);
      await prepareBiometrics(c);
      if (agentProducts) {
        await launchNative(c);
        await currentAgent().call(c, 'viewport');
      } else await appCommand('activateApp', c);
    },
    async observeTestId(id, c) {
      const matches = await find(id, c);
      return matches.map((): TargetHandle => ({
        // Re-query before each operation: a new duplicate cannot inherit an old handle.
        // WebDriverAgent taps the control's hit point even when the keyboard
        // or a system alert lies over it: the tap lands there and is
        // reported done. A control it reports as not hittable is checked
        // for those two covers first, and refused before any tap when one
        // is in front. Otherwise the tap is unchanged.
        async tap(c) {
          const ref = await element(id, c);
          if (await endpoint(`${ref}/attribute/hittable`, c) === 'false') {
            const keyboard = (await keyboards(c))[0];
            if (keyboard && overlaps(await rect(ref.slice('/element/'.length), c), await rect(keyboard, c))) throw fail('covered_by_keyboard');
            if (await alertText(c) !== undefined) throw fail('covered_by_system_alert');
          }
          await endpoint(`${ref}/click`, c, 'POST', {});
        },
        async fill(value, c) {
          if (typeof value !== 'string' || Buffer.byteLength(value) > 4096) throw refused('invalid_value');
          await endpoint(`${await element(id, c)}/clear`, c, 'POST', {});
          await endpoint(`${await element(id, c)}/value`, c, 'POST', {text: value});
        },
        // The keyboard's Return key in this field, typed once.
        async submit(c) { await endpoint(`${await element(id, c)}/value`, c, 'POST', {text: '\n'}); },
        async visible(c) { return bool(await endpoint(`${await element(id, c)}/displayed`, c)); },
        async text(c) {
          const text = await endpoint(`${await element(id, c)}/text`, c);
          if (typeof text !== 'string' || Buffer.byteLength(text) > 4096) throw fail('invalid_property');
          return text;
        },
        async state(name, c) {
          if (name !== 'enabled') throw refused('unsupported_state');
          return bool(await endpoint(`${await element(id, c)}/enabled`, c));
        },
      }));
    },
    async keyboardShown(c) { return (await keyboards(c)).length > 0; },
    // An iPhone keyboard has no key that only closes it, and WebDriverAgent
    // knows no general way to close one. Its own dismissal is tried (it
    // succeeds where the keyboard has a hide key, as on iPad); a keyboard
    // still up afterwards fails as keyboard_not_hidden rather than being
    // closed through a control of the app.
    async hideKeyboard(c) {
      if (!(await keyboards(c)).length) return;
      await exchange(`/session/${session}/execute/sync`, c, 'POST', {script: 'mobile: hideKeyboard', args: [{}]});
      for (const end = Math.min(Date.now() + 2000, c.deadlineMs - 250); ;) {
        if (!(await keyboards(c)).length) return;
        if (Date.now() >= end) throw fail('keyboard_not_hidden');
        await delay(200, undefined, {signal: c.signal});
      }
    },
    // Answer the system alert in front of the app (a permission request, a
    // save-password sheet) with the button the test names. Waits within the
    // bound for an alert, requires the button among its buttons exactly,
    // taps it once and waits for the alert to close. Never another button.
    async answerAlert(button: string, c: TargetContext) {
      if (typeof button !== 'string' || !button || button.length > 64 || /[\u0000-\u001f]/.test(button)) throw refused('invalid_value');
      while (await alertText(c) === undefined) {
        if (Date.now() + 250 >= c.deadlineMs) throw fail('missing_alert');
        await delay(200, undefined, {signal: c.signal});
      }
      const buttons = await endpoint('/execute/sync', c, 'POST', {script: 'mobile: alert', args: [{action: 'getButtons'}]});
      if (!Array.isArray(buttons) || buttons.length > 16 || buttons.some(b => typeof b !== 'string')) throw fail('invalid_property');
      if (!buttons.includes(button)) throw fail('missing_alert_button');
      await endpoint('/execute/sync', c, 'POST', {script: 'mobile: alert', args: [{action: 'accept', buttonLabel: button}]});
      while (await alertText(c) !== undefined) {
        if (Date.now() + 250 >= c.deadlineMs) throw fail('alert_not_answered');
        await delay(200, undefined, {signal: c.signal});
      }
    },
    // Which layer failed: read-only probes after a failed operation, each
    // bounded and none repeating the operation. The agent is asked directly
    // on its own port, so its answer does not depend on the server; the
    // control is looked up as every operation looks it up; a control that is
    // gone is looked for where it last was and as a label; the tree is
    // snapshotted once, and its bytes are dropped unread. Evidence is closed
    // tokens; the app's tree is compared in memory and never kept.
    async probe(failure, c) {
      if (!session || closed) return undefined;
      const result: TargetLayerEvidence = {server: 'unread', agent: 'unread', command: commandFailed ? 'failed' : 'none', lookupBefore,
        control: failure.control === undefined ? 'none' : 'unread', twin: 'unread', snapshot: 'unread', appTree: 'unread', appProcess: 'unread'};
      const left = () => c.deadlineMs - Date.now();
      const within = (ms: number): TargetContext => ({signal: c.signal, deadlineMs: Math.min(c.deadlineMs, Date.now() + ms)});
      const answers = async (url: string) => {
        try {
          const response = await fetch(url, {redirect: 'error', signal: AbortSignal.any([c.signal, controller.signal, AbortSignal.timeout(Math.max(1, Math.min(3000, left())))])});
          await response.body?.cancel();
          return response.ok;
        } catch { return false; }
      };
      probing = true;
      // Beside the other probes, not through the server or the agent: an
      // agent that waits for an app that stopped running answers nothing.
      const appState = (async () => { result.appProcess = await appProcess(within(left() - 500)); })();
      try {
        const serverUp = !(serverFailed || (server && (server.exitCode !== null || server.signalCode !== null)));
        const [serverAnswers, agentAnswers] = await Promise.all([serverUp ? answers(`${base}/status`) : false, answers(`http://127.0.0.1:${wdaPort}/status`)]);
        result.server = serverAnswers ? 'alive' : 'unreachable';
        result.agent = agentAnswers ? 'alive' : 'unreachable';
        // Everything below goes through both.
        if (!serverAnswers || !agentAnswers) { await appState; return result; }
        const id = failure.control;
        if (id !== undefined && left() > 500) {
          // A lookup the agent refuses is a failed lookup; one that is only
          // slower than its share of the bound decides nothing.
          const share = within(3000);
          try {
            const now = (await lookup(`name == "${id}" AND label != "${id}"`, share)).ids.length;
            result.control = now === 0 ? 'absent' : now === 1 ? 'present' : 'ambiguous';
          } catch { if (Date.now() + 50 < share.deadlineMs && !c.signal.aborted) result.control = 'failed'; }
        }
        if (id !== undefined && result.control === 'absent' && left() > 500) {
          try {
            const last = seen.get(id);
            if ((await lookup(`name == "${id}"`, within(2000))).ids.length > 0) result.twin = 'label';
            else if (!last) result.twin = 'none';
            else {
              const {x, y, width, height} = last.rect;
              const there = (await lookup(`rect.x == ${x} AND rect.y == ${y} AND rect.width == ${width} AND rect.height == ${height}`, within(2000))).shapes;
              result.twin = there.length === 0 ? 'none' : there.some(found => found?.type === last.type) ? 'same-type' : 'other-type';
            }
          } catch { /* unread */ }
        }
        const snapshot = async () => {
          if (left() < 500) return;
          try {
            check(c);
            const response = await fetch(`${base}/session/${session}/source`, {redirect: 'error', signal: AbortSignal.any([c.signal, controller.signal, AbortSignal.timeout(Math.max(1, left() - 250))])});
            await response.body?.cancel();
            result.snapshot = response.ok ? 'ok' : 'failed';
          } catch { if (left() > 250 && !c.signal.aborted) result.snapshot = 'failed'; }
        };
        const appTree = async () => {
          if (options.appTree !== 'flutter' || id === undefined || result.control !== 'absent' || result.twin === 'label' || left() < 1000) return;
          result.appTree = 'unavailable';
          try {
            const minutes = Math.min(720, Math.ceil((Date.now() - sessionStartedAt) / 60_000) + 1);
            const address = vmServiceAddress(await simctl(['spawn', udid, 'log', 'show', '--last', `${minutes}m`, '--style', 'compact', '--predicate',
              `process == "${executable}" AND eventMessage CONTAINS "Dart VM service is listening on"`], within(left() - 500)));
            if (address) result.appTree = await flutterHasIdentifier(address.port, address.path, id, within(left() - 250));
          } catch { /* unavailable */ }
        };
        await Promise.all([snapshot(), appTree(), appState]);
        return result;
      } finally { probing = false; }
    },
    // Present a face or finger at the system prompt. The prompt drops a
    // presentation that arrives while it is still animating in, so wait,
    // within the bound, until two captures 250 ms apart are equal. Both the
    // Face ID and the Touch ID notification are posted; only the sensor the
    // device type has responds. Sent once, never repeated.
    ...(options.biometrics ? {biometric: async (outcome: BiometricOutcome, c: TargetContext) => {
      check(c);
      if (outcome !== 'match' && outcome !== 'nomatch') throw refused('invalid_value');
      if (!session) throw fail('session_unavailable');
      for (let previous = ''; ;) {
        if (Date.now() + 1500 >= c.deadlineMs) throw fail('display_not_settled');
        const current = await displayDigest(c);
        if (current === previous) break;
        previous = current;
        await delay(250, undefined, {signal: c.signal});
      }
      await notify(['-p', `com.apple.BiometricKit_Sim.pearl.${outcome}`], c);
      await notify(['-p', `com.apple.BiometricKit_Sim.fingerTouch.${outcome}`], c);
    }} : {}),
    async close() {
      if (!closing) {
        closed = true; controller.abort(); agent?.close();
        closing = (async () => { await opening?.catch(() => {}); await cleanup(); })();
      }
      return closing;
    },
  };
  if (agentProducts) {
    const {kind, appId, version, capabilities, open, close, runtime, setup, reset} = driver;
    const actions = deviceAgentActions(currentAgent, appProcess, 'ios', buttonLabels, textLabels);
    const readDigest = async (c: TargetContext) => (await currentAgent().call(deviceRequestContext(c), 'screen-digest'))[0];
    // Native open already installs into a new Simulator or a system-only clone.
    const owned: TargetDriver = {kind, appId, version, capabilities, open, openClean: open, close, runtime, setup, reset,
      openTimings: () => timings.snapshot(),
      agentTimings: () => startup.snapshot(),
      ...actions,
      get screenDigest() { return digestSupported ? readDigest : undefined; },
      async viewport(c) {
        const [width, height] = await currentAgent().call(c, 'viewport');
        return {width: Number(width), height: Number(height)};
      },
      // Stop the app through XCTest, keeping its data. The launch PID is no
      // longer a hint for the process probe.
      async terminate(c) {
        launch = '';
        await currentAgent().call(c, 'terminate');
      },
      async activate(c) { await iosRestart(currentAgent, appProcess, agentProcess, c); },
      tapAt: (point, c) => actions.touch!(point, c)};
    const verify = async (c: TargetContext) => {
      check(c);
      const devices = JSON.parse(await simctl(['list', 'devices', '-j'], c)).devices;
      const matches = devices[options.runtime].filter((d: any) => d.udid === udid || d.name === owner);
      if (matches.length !== 1 || matches[0].udid !== udid || matches[0].name !== owner ||
          matches[0].deviceTypeIdentifier !== options.deviceType || !matches[0].isAvailable || matches[0].state !== 'Booted')
        throw fail('ownership_mismatch');
      check(c);
    };
    let productsDigest = '';
    return managed(owned, [options, agentProducts, installed, env], {
      async prepare(c) {
        await verify(c);
        productsDigest = treeDigests(agentProducts, true).declared;
        if (installed && productsDigest !== installed.sha256) throw fail('agent_digest_mismatch');
      },
      async screenshot(c) {
        await verify(c);
        const file = join(directory, `failure-${randomUUID()}.png`);
        try {
          await simctl(['io', udid, 'screenshot', '--type=png', file], c);
          if ((await stat(file)).size > failureCaptureLimits.screenshotBytes) throw fail('screenshot_limit');
          return await readFile(file);
        } finally { await rm(file, {force: true}); }
      },
      async reset(c) {
        await verify(c);
        if (iosAppDigest(resolve(options.app)) !== options.appSHA256 ||
            treeDigests(agentProducts, true).declared !== productsDigest) throw fail('build_changed');
        const container = () => simctl(['get_app_container', udid, options.bundleId, 'data'], c);
        const before = await container();
        if (!isAbsolute(before) || !before.includes(udid)) throw fail('foreign_container');
        await currentAgent().call(c, 'terminate');
        launch = '';
        await simctl(['privacy', udid, 'reset', 'all', options.bundleId], c);
        await simctl(['uninstall', udid, options.bundleId], c);
        await simctl(['keychain', udid, 'reset'], c);
        const start = performance.now();
        await install(c);
        const installMs = Math.round(performance.now() - start);
        const after = await container();
        if (!isAbsolute(after) || !after.includes(udid) || before === after) throw fail('container_not_reset');
        await launchNative(c);
        const [width, height] = await currentAgent().call(c, 'viewport');
        if (width !== evidence?.viewportWidth || height !== evidence.viewportHeight) throw fail('viewport_changed');
        check(c);
        return installMs;
      },
    });
  }
  return driver;
}
