import {managed} from './device-batch';
import {crc32, inflateSync} from 'node:zlib';
import {OpenTimings, type LaunchPart} from './open-timings';
import {spawn, type ChildProcess, execFile} from 'node:child_process';
import {createHash, randomUUID} from 'node:crypto';
import {mkdir, mkdtemp, readFile, rm, symlink, writeFile, stat} from 'node:fs/promises';
import {dirname, isAbsolute, join, resolve} from 'node:path';
import {homedir} from 'node:os';
import {createServer} from 'node:net';
import {setTimeout as delay} from 'node:timers/promises';
import {targetVersion} from './protocol';
import {targetCapabilities, refused, failureCaptureLimits, TargetSetupError, type TargetContext, type TargetFailureCapture, type TargetDriver, type TargetHandle, type SetupPhase, type TargetSetupRecord, type TargetRect, type TargetSize, type TargetDiagnostic, type WindowObservation, type BiometricOutcome, type TargetLayerEvidence} from './targets';
import {vmServiceAddress, flutterHasIdentifier} from './flutter-semantics';
import {activeDisplay, configurationScript, deviceStatePattern, emulatorVersion, displayPattern, imePattern, inputFocusPattern, drawPattern, launchDraw, launchReport, launchReported, packagePattern, parseDeviceState, parseDisplays, parseIme, parseAvdDeviceName, parseConfigurationState, parseInputFocus, parseLogicalDisplays, parsePackageVersion, parsePosture, parseSigner, parseWindows, posturePattern, windowPattern, type DisplayInfo, type InputFocus, type Posture} from './android-device';
export {TargetSetupError, type TargetSetupRecord} from './targets';

import {deviceProtocol, type DeviceChannel} from './device-protocol';
import {installedDriver} from './installed-driver';
import {deviceAgentActions, type TextLabels} from './device-agent';
import {allocatedPort, releaseForward, type AndroidForward} from './android-forward';
import {agentPackage, androidAgentSocket, androidFailure as failure, connectAndroidAgent, hostGatewayProbe, waitForHostGateway} from './android-agent';
import {command, freePort, ranOutOfTime, stop, timeout} from './android-process';
import {androidVersions, validAndroidRuntime, type AndroidRuntime} from './android-runtime';
import {androidDefaults, androidToolPaths, androidToolingPaths} from './android-env';
export {nativeApksimTargetDriver, type NativeApksimTargetOptions} from './apksim';
export {androidVersions, androidRuntimeType, validAndroidRuntime, type AndroidRuntime} from './android-runtime';
export {androidDefaults, androidSdkCandidates, androidSdkVariables, androidToolPaths, androidToolingPaths, androidToolsInstall, androidBuildTools, type AndroidDefaults, type AndroidSource} from './android-env';
/** Explicit aliases for apps without resource IDs. Each names exactly one
 * matcher: exact text, an exact accessibility description, a literal
 * description suffix or substring (a merged multi-line label is one
 * description, so either reaches part of it), or an exact input hint. All
 * matches remain strict and scoped to the configured package; arbitrary
 * XPath is not accepted. */
type AndroidMatcher = 'text' | 'accessibilityId' | 'accessibilityIdSuffix' | 'accessibilityIdContains' | 'hint';
export type AndroidControl = {[K in AndroidMatcher]: {[M in K]: string} & {[M in Exclude<AndroidMatcher, K>]?: never}}[AndroidMatcher] & {
  className?: string; selected?: boolean;
};
const matchers: readonly AndroidMatcher[] = ['text', 'accessibilityId', 'accessibilityIdSuffix', 'accessibilityIdContains', 'hint'];
/** Test IDs: an app resource entry name, which Android reports as
 * `<package>:id/<id>`, or an identifier a framework reports bare (Flutter's
 * `Semantics(identifier:)`), which may also contain `.` and `-`. */
// Android's text-entry classes: a Flutter or Compose text field reports EditText.
const editableClasses = ['android.widget.EditText', 'android.widget.AutoCompleteTextView', 'android.widget.MultiAutoCompleteTextView', 'android.widget.SearchView$SearchAutoComplete', 'android.inputmethodservice.ExtractEditText'];
const testIdPattern = /^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$/;
// UiAutomator2's selector parser unescapes only \" inside a string
// argument; every other backslash reaches the matcher as written. Text and
// description aliases holding a backslash are refused, and IDs cannot hold
// one, so the only backslashes in a selector are \Q and \E.
const selectorString = (value: string) => `"${value.replaceAll('"', '\\"')}"`;
const quoted = (value: string) => `\\Q${value}\\E`;
// An XPath 1.0 string literal has no escapes: a value holding both quote
// characters is assembled with concat().
const xpathLiteral = (value: string) => !value.includes('"') ? `"${value}"` : !value.includes("'") ? `'${value}'`
  : `concat(${value.split('"').map(part => `"${part}"`).join(`, '"', `)})`;
export type AndroidTargetOptions = {
  appId: string;
  /** The Android SDK root. Defaults to androidDefaults(): ANDROID_HOME,
   * ANDROID_SDK_ROOT, then common install locations. */
  sdkRoot?: string;
  /** The directory whose node_modules holds the pinned Appium and
   * UiAutomator2 packages. Defaults to NINELIVES_ANDROID_TOOLS, else
   * ~/.9l/android-tools. Nothing is downloaded. */
  toolsRoot?: string;
  /** The expected SHA-256 of the installed base APK. May be omitted only
   * when `expected.apk` names the artifact to compare the installation with. */
  apkSHA256?: string; appPackage: string; activity: string;
  controls?: Record<string, AndroidControl>;
  /** What the installed build must be. A digest that differs from the
   * declared one, or from `expected.apk`, a different versionCode or
   * versionName, or another signing certificate stops the test as
   * `setup mismatch` before any application operation. The signer is read
   * by pulling the installed base APK through the local apksigner when
   * declared; versions come from the device's package manager. */
  expected?: {apk?: string; versionCode?: string; versionName?: string; signerSHA256?: string};
  /** Attached device only: the app state expected before each test. The
   * driver reads the app's window count, focus and keyboard visibility after
   * launching the activity; a difference is classified `dirty` (state left by
   * a previous test) instead of running the test against it. */
  baseline?: {windows?: number};
  /** Attached device only: on a dirty baseline, press Back up to this many
   * times until the baseline returns. Recorded in the receipt; never clears
   * data, force-stops or changes settings. */
  recovery?: {back: number};
  /** Opt-in failure diagnostics: the app's window count and focus are read
   * before each gesture and again when an operation fails, and a metadata
   * record (timing, requested point, viewport, windows) is attached to the
   * failed test. With it, a hidden-assertion failure whose window the window
   * manager no longer lists is classified as observer staleness. No
   * screenshot, hierarchy, text or log is captured.
   *
   * `failureCapture`: after a test that failed, and only then, and only in
   * a run that keeps it (`--failure-details --keep-attachments`), the SDK
   * asks once, before the driver closes, for a PNG of the target display and
   * the UiAutomator2 view hierarchy (page source XML), and attaches them as
   * Playwright attachments. They show the whole display, not only the app,
   * and can hold personal data or credentials on screen. Bounded by
   * failureCaptureLimits; a capture that fails, times out or is too large is
   * skipped. Off by default.
   *
   * `onPhone`: an attached phone is a person's device, with other apps'
   * notifications and windows on its screen, so capture there also needs
   * this confirmation; without it a phone captures nothing. Only with
   * `failureCapture: true` and `deviceSerial`. */
  diagnostics?: {gestures?: boolean; failureCapture?: boolean; onPhone?: boolean};
  /** What the spec needs from the device: a fold posture and/or a minimum
   * active-display width in dp. Another posture or a narrower display is
   * reported as a setup mismatch before any application operation. */
  requires?: {posture?: 'opened' | 'half-opened' | 'closed' | 'flat'; minWidthDp?: number};
  /** The app's own tree, for the layer probe after a failed operation.
   * `flutter`: the app is a debug or profile Flutter build; when a control
   * is missing from the UiAutomator tree, the driver reads the address of
   * the app's Dart VM service from the device log, forwards that port to
   * loopback for the length of the read and asks the framework whether its
   * semantics tree holds the identifier. Read-only; only the answer is
   * kept. Without it the probe reports the app's tree as unread. */
  appTree?: 'flutter';
} & ({
  avd: string; apk: string; headless?: boolean; deviceSerial?: never;
  /** Owned emulator only: boot the named snapshot of a dedicated AVD that
   * `npx 9l-prepare-biometric-avd` prepared (a lock screen and an
   * enrolled fingerprint, saved unlocked), still read-only, and offer
   * app.fingerprint(). The driver never sees, sets or enters a PIN; a
   * snapshot that boots locked or without an enrolled fingerprint is a
   * setup mismatch (biometrics-unavailable). */
  biometrics?: {snapshot: string};
} | {
  /** Experimental attachment: installed, single-base APK only. Never resets,
   * reinstalls or terminates the app. Installs the pinned automation helpers. */
  deviceSerial: string; avd?: never; apk?: never; headless?: never; biometrics?: never;
});

// AF_UNIX paths on macOS hold 103 bytes, but the emulator cannot connect to
// a console socket path of 103 bytes; 102 works (#389).
const maxConsoleSocketBytes = 102;
/** A driver failure that names its own reason, kept as an open failure's
 * cause; anything else (another error's text) is never passed on. */
const ownReason = (error: unknown) => {
  if (!(error instanceof Error) || !/^9lives Android: [a-z0-9_]{1,80}$/.test(error.message)) return undefined;
  const cause = new Error(error.message);
  cause.stack = `Error: ${error.message}`;
  return cause;
};
// One fixed script per call; every interpolated value is validated by the
// caller's option checks. The device shell runs it; nothing else does.
const shellArgs = (script: string) => ['shell', 'sh', '-c', `'${script}'`];
/** The host-local lease that gives one owner exclusive use of a device.
 * The driver and installInPlace both take it, so an installation cannot
 * replace the app under a running test or interleave with another installer. */
export function androidLeasePath(serial: string) {
  return join(homedir(), '.9lives', 'android-leases', `9l-android-${createHash('sha256').update(serial).digest('hex')}.lock`);
}
const elementKey = 'element-6066-11e4-a52e-4f735466cecf';
// The emulator reports its allocated console port to a private local socket
// before boot. This ties adb's serial to our child without relying on custom
// Android properties (which modern images may silently omit).
async function reportedConsole(path: string, c: TargetContext, start: () => ChildProcess) {
  const sockets = new Set<import('node:net').Socket>();
  const server = createServer();
  const signal = AbortSignal.any([c.signal, AbortSignal.timeout(timeout(c))]);
  let abort = () => {};
  let child: ChildProcess | undefined;
  let exited = () => {};
  try {
    await new Promise<void>((yes, no) => { server.once('error', no); server.listen(path, yes); });
    return await new Promise<string>((yes, no) => {
      abort = () => no(failure('console_handshake_aborted'));
      signal.addEventListener('abort', abort, {once: true});
      server.once('error', no);
      server.on('connection', socket => {
        sockets.add(socket); let value = '';
        socket.on('error', () => no(failure('console_handshake_failed')));
        socket.on('data', bytes => {
          value += bytes.toString('ascii');
          if (value.length > 8) no(failure('console_handshake_failed'));
        });
        socket.on('end', () => {
          const port = value.trim();
          if (/^[0-9]{4}$/.test(port) && Number(port) >= 5554 && Number(port) <= 5682 && Number(port) % 2 === 0) yes(port);
          else no(failure('foreign_emulator'));
        });
      });
      if (signal.aborted) abort(); else {
        child = start();
        exited = () => no(failure('emulator_exited_before_console'));
        child.once('error', exited);
        child.once('exit', exited);
        if (child.exitCode !== null || child.signalCode !== null) exited();
      }
    });
  } finally {
    signal.removeEventListener('abort', abort);
    child?.removeListener('error', exited);
    child?.removeListener('exit', exited);
    for (const socket of sockets) socket.destroy();
    if (server.listening) await new Promise<void>(yes => server.close(() => yes()));
  }
}
/** Optional local Android adapter. Appium/UiAutomator2 owns native automation;
 * Go still owns scheduling/deadlines/receipts and this worker owns all handles.
 * No emulator, server, action or assertion is retried. */
export function androidTargetDriver(options: AndroidTargetOptions): TargetDriver {
  if ('agentAPK' in options || 'agentSHA256' in options || 'snapshot' in options) throw failure('invalid_configuration');
  return createAndroidDriver(options);
}

export type NativeAndroidTargetOptions = Pick<AndroidTargetOptions,
  'appId' | 'sdkRoot' | 'appPackage' | 'activity' | 'expected' | 'requires' | 'headless'> & {
  avd: string; apk: string; apkSHA256: string;
  /** Test ID aliases for exact accessible button labels. No implicit fallback. */
  buttonLabels?: Record<string, string>;
  /** Exact accessible text or a read-only literal prefix or substring. */
  textLabels?: TextLabels;
  /** Require stable ICMP replies from the emulator's host alias before launch and reset. */
  requireHostGateway?: boolean;
  /** Restart adbd as root on the owned disposable emulator before starting instrumentation. */
  emulatorRoot?: boolean;
  /** Emulator renderer request. Defaults to SwiftShader. Auto delegates to the emulator. */
  gpu?: 'host' | 'swiftshader' | 'auto';
  /** Dedicated clean AVD only. Pin the saved guest boot to detect silent cold boots. */
  snapshot?: {name: string; bootIdSHA256: string};
} & (
  // Omit both to use the driver installed by the matching CLI.
  {agentAPK: string; agentSHA256: string} | {agentAPK?: never; agentSHA256?: never}
);

/** Experimental self-instrumentation, only on an owned read-only emulator. */
export function nativeAndroidTargetDriver(options: NativeAndroidTargetOptions): TargetDriver {
  const allowed = ['appId', 'sdkRoot', 'appPackage', 'activity', 'expected', 'requires', 'headless',
    'avd', 'apk', 'apkSHA256', 'agentAPK', 'agentSHA256', 'buttonLabels', 'textLabels', 'requireHostGateway', 'emulatorRoot', 'gpu', 'snapshot'];
  if (Object.keys(options).some(key => !allowed.includes(key)) || typeof options.avd !== 'string' ||
      (options.gpu !== undefined && !['host', 'auto', 'swiftshader'].includes(options.gpu)) ||
      (options.emulatorRoot !== undefined && typeof options.emulatorRoot !== 'boolean') ||
      (options.requireHostGateway !== undefined && typeof options.requireHostGateway !== 'boolean') ||
      !options.apk || !options.apkSHA256 || options.appPackage === agentPackage) throw failure('invalid_configuration');
  // Keep the configuration used by a parked driver immutable to its caller.
  options = structuredClone(options);
  const {snapshot, buttonLabels, textLabels, requireHostGateway} = options;
  if (snapshot !== undefined && (!snapshot || typeof snapshot !== 'object' || Array.isArray(snapshot) ||
      Object.keys(snapshot).length !== 2 || !Object.hasOwn(snapshot, 'name') || !Object.hasOwn(snapshot, 'bootIdSHA256') ||
      typeof snapshot.name !== 'string' || !/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/.test(snapshot.name) ||
      typeof snapshot.bootIdSHA256 !== 'string' || !/^[a-f0-9]{64}$/.test(snapshot.bootIdSHA256))) throw failure('invalid_configuration');
  const settings = {gpu: options.gpu, emulatorRoot: options.emulatorRoot, buttonLabels, textLabels, requireHostGateway, snapshot: snapshot && {...snapshot}};
  if (!('agentAPK' in options) && !('agentSHA256' in options)) {
    const installed = installedDriver('android');
    return createAndroidDriver(options, {agentAPK: installed.path, agentSHA256: installed.sha256, ...settings});
  }
  if (typeof options.agentAPK !== 'string' || !isAbsolute(options.agentAPK) ||
      typeof options.agentSHA256 !== 'string' || !/^[a-f0-9]{64}$/.test(options.agentSHA256)) throw failure('invalid_configuration');
  return createAndroidDriver(options, {agentAPK: options.agentAPK, agentSHA256: options.agentSHA256, ...settings});
}

// Only these local stages have a public phase. In particular, adb install
// codes may refine the local error but never enter the receipt.
const nativePhases: Partial<Record<string, SetupPhase>> = {
  configuration: 'artifact', agent_artifact: 'agent-artifact', emulator_boot: 'boot', guest_boot: 'bootstatus',
  snapshot_boot: 'snapshot-boot', snapshot_packages: 'snapshot-packages', emulator_root: 'emulator-root',
  displays: 'displays', apk_install: 'install', build_identity: 'build-identity', agent_install: 'agent-install',
  host_gateway: 'gateway', agent_start: 'instrumentation', clear_app_data: 'clear-data',
  app_launch: 'launch', input_focus: 'focus', runtime_identity: 'metadata',
};

/** How long the global configuration must stay unchanged before an owned
 * emulator's launch, the most the wait may take, and the read interval.
 * Tests shorten the window; nothing else changes it. */
export const launchSettle = {quietMs: 1500, boundMs: 60_000, pollMs: 200};

/** On an owned emulator under Appium, the most `open` and `activate` wait for
 * the input dispatcher to focus a window, and how long a window other than
 * the app's (or an unreadable dump) must hold before they return anyway.
 * Tests shorten both; nothing else changes them. */
export const inputFocusWait = {boundMs: 60_000, settleMs: 2_000};

// The owned AVD's device profile, read from its config.ini on the host. An
// unreadable or unusual profile waits for the configuration alone.
async function avdDeviceName(avd: string, env: NodeJS.ProcessEnv): Promise<string | undefined> {
  try {
    const home = env.ANDROID_AVD_HOME ?? join(env.ANDROID_USER_HOME ?? env.ANDROID_EMULATOR_HOME ?? join(homedir(), '.android'), 'avd');
    const path = /^path=(.+)$/m.exec(await readFile(join(home, `${avd}.ini`), 'utf8'))?.[1]?.trim();
    return path && isAbsolute(path) ? parseAvdDeviceName(await readFile(join(path, 'config.ini'), 'utf8')) : undefined;
  } catch { return undefined; }
}

function createAndroidDriver(options: AndroidTargetOptions, native?: {agentAPK: string; agentSHA256: string} &
    Pick<NativeAndroidTargetOptions, 'buttonLabels' | 'textLabels' | 'requireHostGateway' | 'emulatorRoot' | 'gpu' | 'snapshot'>): TargetDriver {
  const physical = options.deviceSerial !== undefined;
  const controls = structuredClone(options.controls ?? {});
  if (!/^[a-zA-Z0-9_-]{1,64}$/.test(options.appId) ||
      (physical ? !/^[a-zA-Z0-9_.:-]{1,128}$/.test(options.deviceSerial!) || options.deviceSerial!.startsWith('emulator-') || options.avd !== undefined || options.apk !== undefined
        : !/^[a-zA-Z0-9_.-]{1,100}$/.test(options.avd!)) ||
      !/^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z0-9_]+)+$/.test(options.appPackage) ||
      !/^[a-zA-Z0-9_.]+$/.test(options.activity) || (options.apkSHA256 === undefined ? options.expected?.apk === undefined : !/^[a-f0-9]{64}$/.test(options.apkSHA256))) throw failure('invalid_configuration');
  const expected = options.expected;
  if (expected !== undefined && (Object.keys(expected).some(k => !['apk', 'versionCode', 'versionName', 'signerSHA256'].includes(k)) || Object.keys(expected).length === 0 ||
      (expected.apk !== undefined && (typeof expected.apk !== 'string' || !expected.apk)) ||
      (expected.versionCode !== undefined && !/^[0-9]{1,10}$/.test(expected.versionCode)) ||
      (expected.versionName !== undefined && !/^[A-Za-z0-9._+-]{1,64}$/.test(expected.versionName)) ||
      (expected.signerSHA256 !== undefined && !/^[a-f0-9]{64}$/.test(expected.signerSHA256)))) throw failure('invalid_configuration');
  // Resolved at open: the declared artifact's digest wins over apkSHA256.
  let expectedDigest = options.apkSHA256 ?? '';
  if (Object.keys(controls).length > 128) throw failure('invalid_controls');
  const expectedWindows = options.baseline?.windows ?? 1;
  const backPresses = options.recovery?.back ?? 0;
  if ((options.baseline !== undefined && (Object.keys(options.baseline).some(k => k !== 'windows') || !Number.isInteger(expectedWindows) || expectedWindows < 1 || expectedWindows > 16)) ||
      (options.recovery !== undefined && (Object.keys(options.recovery).some(k => k !== 'back') || !Number.isInteger(backPresses) || backPresses < 1 || backPresses > 16)) ||
      ((options.baseline !== undefined || options.recovery !== undefined) && !physical) ||
      (options.diagnostics !== undefined && (!options.diagnostics || typeof options.diagnostics !== 'object' || Array.isArray(options.diagnostics) ||
        Object.keys(options.diagnostics).length === 0 || Object.keys(options.diagnostics).some(k => !['gestures', 'failureCapture', 'onPhone'].includes(k)) ||
        (options.diagnostics.gestures !== undefined && typeof options.diagnostics.gestures !== 'boolean') ||
        (options.diagnostics.failureCapture !== undefined && typeof options.diagnostics.failureCapture !== 'boolean') ||
        (options.diagnostics.onPhone !== undefined && (typeof options.diagnostics.onPhone !== 'boolean' || options.diagnostics.failureCapture !== true || !physical))))) throw failure('invalid_configuration');
  if (options.appTree !== undefined && options.appTree !== 'flutter') throw failure('invalid_configuration');
  const diagnostics = options.diagnostics?.gestures === true;
  // An attached phone captures only with its own confirmation.
  const failureCapture = options.diagnostics?.failureCapture === true && (!physical || options.diagnostics.onPhone === true);
  const biometrics = options.biometrics;
  if (biometrics !== undefined && (physical || !biometrics || typeof biometrics !== 'object' || Object.keys(biometrics).some(k => k !== 'snapshot') ||
      typeof biometrics.snapshot !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(biometrics.snapshot))) throw failure('invalid_configuration');
  const requires = options.requires;
  if (requires !== undefined && (Object.keys(requires).some(k => !['posture', 'minWidthDp'].includes(k)) || Object.keys(requires).length === 0 ||
      (requires.posture !== undefined && !['opened', 'half-opened', 'closed', 'flat'].includes(requires.posture)) ||
      (requires.minWidthDp !== undefined && (!Number.isInteger(requires.minWidthDp) || requires.minWidthDp < 1 || requires.minWidthDp > 10000)))) throw failure('invalid_configuration');
  for (const [id, control] of Object.entries(controls)) {
    const declared = control ? matchers.filter(k => (control as Record<string, unknown>)[k] !== undefined) : [];
    const literal = declared.length === 1 ? (control as Record<string, unknown>)[declared[0]] : undefined;
    if (!testIdPattern.test(id) || !control ||
        Object.keys(control).some(k => !(matchers as readonly string[]).includes(k) && k !== 'className' && k !== 'selected') ||
        typeof literal !== 'string' || !/^[^\x00-\x1f\x7f]{1,128}$/.test(literal) || (declared[0] !== 'hint' && literal.includes('\\')) ||
        (control.className !== undefined && !/^android\.(view|widget)\.[A-Za-z]{1,64}$/.test(control.className)) ||
        (control.selected !== undefined && typeof control.selected !== 'boolean')) throw failure('invalid_controls');
  }
  // Explicit roots win; omitted ones come from the same discovery doctor reports.
  const defaults = options.sdkRoot === undefined || options.toolsRoot === undefined ? androidDefaults() : {};
  const sdkRoot = options.sdkRoot ?? defaults.sdkRoot, toolsRoot = options.toolsRoot ?? defaults.toolsRoot;
  if (!sdkRoot) throw failure('sdk_not_found');
  if (!native && !toolsRoot) throw failure('tools_not_found');
  const sdk = resolve(sdkRoot), tools = toolsRoot ? resolve(toolsRoot) : '';
  const sdkTools = androidToolPaths(sdk), tooling = androidToolingPaths(tools);
  const adb = sdkTools.adb, emulatorPath = sdkTools.emulator;
  // Explicit environment allowlist: no application/provider credentials reach
  // Appium, adb or the emulator. Go --pass-env remains necessary for test data.
  const env: NodeJS.ProcessEnv = {};
  // The AVD and user-config locations are paths, not credentials: without
  // them an emulator whose AVDs live outside ~/.android/avd is not found.
  for (const key of ['PATH', 'HOME', 'TMPDIR', 'JAVA_HOME', 'SYSTEMROOT', 'ANDROID_AVD_HOME', 'ANDROID_USER_HOME', 'ANDROID_EMULATOR_HOME']) if (process.env[key]) env[key] = process.env[key];
  env.ANDROID_HOME = sdk; env.ANDROID_SDK_ROOT = sdk;
  let agent: DeviceChannel | undefined;
  let emulator: ChildProcess | undefined, server: ChildProcess | undefined;
  let directory: string | undefined, consoleDirectory: string | undefined, serial = '', base = '', session = '';
  let closing: Promise<void> | undefined, opening: Promise<void> | undefined, closed = false, evidence: AndroidRuntime | undefined;
  const controller = new AbortController();
  const owner = randomUUID();
  let lease: string | undefined, helperOwned = false, systemPort = 0;
  const policies = new Map<string, string>();
  const mockStore = '/data/local/tmp/mock_apps.json';
  const mockBackup = `/data/local/tmp/9l-${owner}-mock-apps.json`;
  let mockStorePresent: boolean | undefined, mockPermission: string | undefined;
  const shell = shellArgs;
  // Device-state reads filter on the device and stay in memory. They never
  // request, store or bypass a credential, and never change lock settings.
  // A failed device read during cancellation, past the deadline or after
  // close is that interruption, never a reading of the device.
  const interrupted = (c: TargetContext) => c.signal.aborted || Date.now() >= c.deadlineMs || closed;
  const readDeviceState = async (c: TargetContext) => parseDeviceState(await adbRun(shell(`(dumpsys window; dumpsys power) 2>/dev/null | grep -E "${deviceStatePattern}" | head -c 4096`), c));
  // A dump that yields neither a window nor a focus line was not observed
  // (unavailable or empty); it is never read as zero windows. Nor was one cut
  // at the byte bound: only output ending in the completion marker counts.
  // The window list comes from `dumpsys window windows`; the focus line is
  // in `dumpsys window displays` (API 35 prints it only there), and the
  // first focus line read wins.
  const windowsEnd = '9l-windows-end';
  const readWindows = async (c: TargetContext): Promise<WindowObservation | undefined> => {
    const dump = await adbRun(shell(`{ { dumpsys window windows; dumpsys window displays; } 2>/dev/null | grep -E "${windowPattern}"; echo ${windowsEnd}; } | head -c 8192`), c);
    if (!dump.endsWith(windowsEnd)) return undefined;
    const windows = parseWindows(dump.slice(0, -windowsEnd.length), options.appPackage);
    return windows.windows === 0 && windows.focus === 'unknown' ? undefined : windows;
  };
  // The input dispatcher's focus, read whole or not at all, like the windows.
  const inputEnd = '9l-input-end';
  const readInputFocus = async (c: TargetContext): Promise<InputFocus> => {
    const dump = await adbRun(shell(`{ dumpsys input 2>/dev/null | grep -E -A4 "${inputFocusPattern}"; echo ${inputEnd}; } | head -c 4096`), c);
    return dump.endsWith(inputEnd) ? parseInputFocus(dump.slice(0, -inputEnd.length), options.appPackage) : 'unknown';
  };
  // A relaunched app takes touches only once the dispatcher focuses its
  // window; before that a tap is reported done and lands nowhere (#276).
  // Read again only while a wait and a read, half again as slow as the
  // slowest so far, still fit the bound; a focus that never comes fails the
  // operation by name rather than leaving later taps to go missing, and the
  // name says what the dispatcher last showed: another window, none, or a
  // dump that could not be read.
  const untilInputFocus = async (c: TargetContext) => {
    let slowest = 0;
    for (;;) {
      const started = Date.now();
      const focus = await readInputFocus(c);
      if (focus === 'app') return;
      slowest = Math.max(slowest, Date.now() - started);
      if (Date.now() + 100 + slowest * 1.5 >= c.deadlineMs) throw failure(`relaunch_focus_${focus}`);
      await delay(100, undefined, {signal: c.signal});
      if (Date.now() >= c.deadlineMs) throw failure(`relaunch_focus_${focus}`);
    }
  };
  // Appium reports a session or activateApp done without reading the input
  // dispatcher, and a tap sent while it focuses no window is reported done
  // and lands nowhere (#276). Wait for the app as above, but fail only when
  // that state was read or the phase ran out during a read: another window
  // (a permission dialog the test will answer) or an unreadable dump, held
  // for the short settle, proceeds. Every read gets only what is left of the
  // phase. A read that runs out of time or answers after it is no reading: it
  // neither accepts focus nor claims there was none. When the operation ends
  // first, or with the phase, running out is the operation's deadline.
  const untilTakesInput = async (c: TargetContext) => {
    const phaseEndMs = Date.now() + inputFocusWait.boundMs;
    const bound = {...c, deadlineMs: Math.min(c.deadlineMs, phaseEndMs)};
    let slowest = 0, heldSince: number | undefined;
    for (;;) {
      const started = Date.now();
      let focus: InputFocus;
      try { focus = await readInputFocus(bound); } catch (error) {
        // Cancellation, the operation's own bound and a closed driver keep
        // their meaning, and an adb failure its reason.
        check(c);
        if (!ranOutOfTime(error)) throw error;
        throw failure(c.deadlineMs <= phaseEndMs ? 'deadline' : 'relaunch_focus_unknown');
      }
      // Read the clock before the check: past the operation's own bound, the
      // check then always names it.
      const now = Date.now();
      check(c);
      if (now >= bound.deadlineMs) throw failure('relaunch_focus_unknown');
      if (focus === 'app') return;
      slowest = Math.max(slowest, now - started);
      if (focus === 'none') heldSince = undefined;
      else if (now - (heldSince ??= now) >= inputFocusWait.settleMs) return;
      const ended = () => {
        if (focus === 'none') throw failure('relaunch_focus_none');
      };
      if (now + 100 + slowest * 1.5 >= bound.deadlineMs) return ended();
      await delay(100, undefined, {signal: c.signal});
      const over = Date.now() >= bound.deadlineMs;
      check(c);
      if (over) return ended();
    }
  };
  // With diagnostics, the window state before the last gesture; a read that
  // fails leaves the gesture to proceed and the observation absent. The
  // observation stays as diagnostic metadata, but any operation other than a
  // visibility read between the gesture and a hidden assertion disarms the
  // observer heuristic: it describes a dismissal sequence (gesture, then the
  // control should be gone), nothing else.
  // A touch's requested point stays with its observation, so a failure
  // after the touch (the hidden assertion) still reports where it was sent;
  // any other input to the app replaces or drops it, before it can fail: a
  // tap that never resolves its control was not sent to the earlier point.
  let lastGesture: WindowObservation | undefined, lastPoint: {x: number; y: number} | undefined, armed = false;
  const observeGesture = async (c: TargetContext, point?: {x: number; y: number}) => {
    if (!diagnostics) return;
    lastPoint = point;
    try { lastGesture = await readWindows(c); } catch { lastGesture = undefined; }
    armed = lastGesture !== undefined;
  };
  const disarm = () => { armed = false; };
  const dropPoint = () => { lastPoint = undefined; };
  // A baseline reading is clean only when every component was observed as
  // declared; a difference is a dirty reason; anything else is unknown and
  // can neither classify the state nor count as a restored baseline.
  const readBaseline = async (c: TargetContext): Promise<'clean' | 'unknown' | 'foreign-focus' | 'extra-window' | 'ime-showing'> => {
    const windows = await readWindows(c);
    if (!windows) return 'unknown';
    const ime = parseIme(await adbRun(shell(`dumpsys input_method 2>/dev/null | grep -E "${imePattern}" | head -c 1024`), c));
    if (windows.focus === 'foreign') return 'foreign-focus';
    if (windows.windows > expectedWindows) return 'extra-window';
    if (ime === 'shown') return 'ime-showing';
    return windows.focus === 'app' && windows.windows === expectedWindows && ime === 'hidden' ? 'clean' : 'unknown';
  };
  const dirty = (reading: Awaited<ReturnType<typeof readBaseline>>): reading is 'foreign-focus' | 'extra-window' | 'ime-showing' => reading !== 'clean' && reading !== 'unknown';
  let setupRecord: TargetSetupRecord | undefined;
  // The display the session targets. Screenshots name it explicitly, so a
  // multi-display device never answers with its first display by default.
  // The recorded size and density are the display's current logical layout
  // (rotation and density overrides applied) when the dump reports one, and
  // its physical metrics otherwise. Read before any session can launch the
  // app, so a mismatch changes nothing.
  let display: DisplayInfo | undefined, posture: Posture = 'unknown';
  // A dump cut at its byte bound may have lost a display, so it names none:
  // only output ending in the completion marker is discovery data.
  const displaysEnd = '9l-displays-end';
  const readActiveDisplay = async (c: TargetContext, requireLogical: boolean) => {
    const output = await adbRun(shell(`{ dumpsys display 2>/dev/null | grep -E "${displayPattern}"; echo ${displaysEnd}; } | head -c 32768`), c);
    const dump = output.endsWith(displaysEnd) ? output.slice(0, -displaysEnd.length) : '';
    const active = activeDisplay(parseDisplays(dump));
    if (!active) return undefined;
    const logical = parseLogicalDisplays(dump).get(active.id);
    if (logical) return {...active, ...logical};
    // Physical dimensions do not follow rotation. Only setup metadata may use them.
    return requireLogical ? undefined : active;
  };
  const readDisplays = async (c: TargetContext) => {
    display = await readActiveDisplay(c, false);
    posture = parsePosture(await adbRun(shell(`dumpsys device_state 2>&1 | grep -E "${posturePattern}" | head -c 2048`), c));
    if (requires?.posture !== undefined && posture !== requires.posture) throw new TargetSetupError({classification: 'mismatch', reason: 'posture', stage: 'open'});
    if (requires?.minWidthDp !== undefined && (!display || Math.floor(display.width * 160 / display.density) < requires.minWidthDp)) throw new TargetSetupError({classification: 'mismatch', reason: 'display-width', stage: 'open'});
  };
  // A PNG of the targeted display, in memory; output over maxBytes fails.
  // Closing the driver cancels a pending capture, as it does a request.
  const screencap = (c: TargetContext, maxBytes: number, target = display) => new Promise<Buffer>((yes, no) => execFile(adb, ['-s', serial, 'exec-out', 'screencap', '-p', ...(target ? ['-d', target.id] : [])], {
    signal: AbortSignal.any([c.signal, controller.signal]), timeout: timeout(c), maxBuffer: maxBytes, env, encoding: 'buffer',
  }, (error, stdout) => {
    if (error || !Buffer.isBuffer(stdout) || stdout.length <= 8 || stdout.length > maxBytes || stdout.subarray(0, 8).toString('latin1') !== '\x89PNG\r\n\x1a\n') return no(failure('screenshot_failed'));
    yes(stdout);
  }));
  // The digest's PNG stays in memory and leaves only as its SHA-256.
  const screenDigest = async (c: TargetContext, target = display) => {
    const png = await screencap(c, 64 * 1024 * 1024, target);
    if (!validDisplayPng(png)) throw failure('screenshot_failed');
    return createHash('sha256').update(png).digest('hex');
  };
  const installedPath = async (c: TargetContext, pkg = options.appPackage) => {
    const path = await adbRun(['shell', 'pm', 'path', pkg], c);
    // Split builds require a digest of the entire installation; fail closed.
    if (!/^package:(\/data\/app\/[A-Za-z0-9_./=+~\-]+\/base\.apk)$/.test(path)) throw failure('unsupported_installed_build');
    return path.slice(8);
  };
  // A wrong or stale installed build is a setup mismatch, not a driver fault.
  const installedBuild = async (c: TargetContext) => {
    if (await adbRun(['get-state'], c) !== 'device' || await adbRun(['shell', 'getprop', 'ro.kernel.qemu'], c) === '1') throw failure('not_physical_device');
    const digest = await adbRun(['shell', 'sha256sum', await installedPath(c)], c);
    if (digest.split(/\s+/)[0] !== expectedDigest) throw new TargetSetupError({classification: 'mismatch', reason: 'build-digest', stage: 'open'});
  };
  // apksigner prints only certificate facts; the first signer's digest is kept.
  const signerOf = async (apk: string, c: TargetContext) => {
    const signer = parseSigner(await command(sdkTools.apksigner, ['verify', '--print-certs', apk], c, env));
    if (!signer) throw failure('unreadable_signer');
    return signer;
  };
  let versionCode = 'unknown', versionName = 'unknown', signer = 'unknown';
  let apkNeeds: {minSdk: number; abis: string[]} | undefined;
  // One `adb install` of the owned emulator's APK: undefined on success,
  // else adb's INSTALL_FAILED_ code (or `unknown`). Its output stays in
  // memory; only that fixed token is read from it.
  const installOwned = (apk: string, c: TargetContext) => new Promise<string | undefined>((yes, no) => execFile(adb, ['-s', serial, 'install', '--no-streaming', '-r', apk], {
    signal: c.signal, timeout: timeout(c), maxBuffer: 64 * 1024, env,
  }, (error, stdout, stderr) => {
    if (interrupted(c)) return no(failure('device_command_failed'));
    if (!error) return yes(undefined);
    yes(/\bINSTALL_FAILED_[A-Z_]{1,48}\b/.exec(`${stdout}\n${stderr}`)?.[0] ?? 'unknown');
  }));
  // Version from the package manager; the signer from the local APK (owned
  // emulator) or, when declared, from the installed base APK pulled into the
  // attempt's private scratch directory and removed with it.
  const buildIdentity = async (c: TargetContext, localAPK?: string) => {
    ({versionCode, versionName} = parsePackageVersion(await adbRun(shell(`dumpsys package ${options.appPackage} 2>/dev/null | grep -E "${packagePattern}" | head -c 2048`), c)));
    if (expected?.versionCode !== undefined && versionCode !== expected.versionCode) throw new TargetSetupError({classification: 'mismatch', reason: 'build-version', stage: 'open'});
    if (expected?.versionName !== undefined && versionName !== expected.versionName) throw new TargetSetupError({classification: 'mismatch', reason: 'build-version', stage: 'open'});
    if (localAPK) signer = await signerOf(localAPK, c);
    else if (expected?.signerSHA256 !== undefined) {
      const pulled = join(directory!, 'installed.apk');
      await adbRun(['pull', await installedPath(c), pulled], c);
      if (createHash('sha256').update(await readFile(pulled)).digest('hex') !== expectedDigest) throw failure('pulled_build_changed');
      signer = await signerOf(pulled, c);
      await rm(pulled, {force: true});
    }
    if (expected?.signerSHA256 !== undefined && signer !== expected.signerSHA256) throw new TargetSetupError({classification: 'mismatch', reason: 'build-signer', stage: 'open'});
  };
  const children = () => [emulator, server].filter((child): child is ChildProcess => !!child);
  const check = (c: TargetContext) => {
    timeout(c);
    if (closed || children().some(child => child.exitCode !== null || child.signalCode !== null)) throw failure('runtime_unavailable');
  };
  const adbRun = (args: string[], c: TargetContext) => command(adb, ['-s', serial, ...args], c, env);
  const requireGateway = (c: TargetContext, stage: 'open' | 'reset') => waitForHostGateway(c, async budget => {
    // Ends the wait when the emulator itself is gone.
    check(budget);
    try { return await adbRun(shell(hostGatewayProbe), budget); } catch (error) {
      if (interrupted(budget)) throw error;
      return 'adb-failed';
    }
  }, stage);
  // For the layer probe: how the last lookup and the last command ended, and
  // the class and bounds each control last had. Driver memory only.
  let flutterRead: Promise<void> | undefined;
  let flutterForward: AndroidForward | undefined;
  let probing = false, commandFailed = false, lookupBefore: TargetLayerEvidence['lookupBefore'] = 'none';
  type Seen = {className: string; bounds: string};
  const seen = new Map<string, Seen>();
  const request = async (path: string, c: TargetContext, method = 'GET', body?: unknown, limit = 64 * 1024): Promise<any> => {
    check(c);
    const signal = AbortSignal.any([c.signal, controller.signal, AbortSignal.timeout(timeout(c))]);
    let response: Response;
    try {
      response = await fetch(`${base}${path}`, {method, signal, headers: {'content-type': 'application/json'}, ...(body === undefined ? {} : {body: JSON.stringify(body)})});
    } catch { if (!probing) commandFailed = true; throw failure('transport_failed'); }
    // Bound every response before parsing; never retain or surface server text.
    const reader = response.body?.getReader();
    if (!reader) throw failure('invalid_response');
    const route = path.endsWith('/elements') ? 'find' : path.endsWith('/clear') ? 'clear' : path.endsWith('/value') ? 'value' : 'other';
    const chunks: Uint8Array[] = []; let size = 0;
    for (;;) {
      const {done, value} = await reader.read();
      if (done) break;
      size += value.length;
      if (size > limit) { await reader.cancel(); throw failure(`response_limit_${route}`); }
      chunks.push(value);
    }
    let data: any;
    try { data = JSON.parse(Buffer.concat(chunks).toString('utf8')); } catch { throw failure('invalid_response'); }
    if (!response.ok || !data || !Object.hasOwn(data, 'value') || data.value?.error) {
      const known = ['invalid element state', 'invalid selector', 'no such element', 'stale element reference', 'unknown command', 'unsupported operation', 'timeout', 'unknown error'];
      const code = known.includes(data?.value?.error) ? data.value.error.replaceAll(' ', '_') : 'unknown';
      if (!probing) commandFailed = true;
      throw failure(`driver_command_failed_${code}`);
    }
    check(c);
    if (!probing) commandFailed = false;
    return data.value;
  };
  const endpoint = (path: string, c: TargetContext, method = 'GET', body?: unknown, limit?: number) => {
    if (!session) throw failure('session_unavailable');
    return request(`/session/${session}${path}`, c, method, body, limit);
  };
  // UiAutomator2's page source: the whole display's hierarchy as XML. Read
  // only for an opted-in failure capture; JSON escaping can double its size.
  const viewTree = async (c: TargetContext) => {
    const value = await endpoint('/source', c, 'GET', undefined, 2 * failureCaptureLimits.viewTreeBytes + 1024);
    if (typeof value !== 'string' || Buffer.byteLength(value) > failureCaptureLimits.viewTreeBytes || !/^\s*</.test(value)) throw failure('invalid_view_tree');
    return value;
  };
  // The control as one generated, package-scoped XPath. It finds hint
  // aliases (UiSelector has no hint matcher) and reads content-invalid,
  // which UiAutomator2 exposes in its hierarchy but not as an element attribute.
  const xpathOf = (id: string) => {
    const control = Object.hasOwn(controls, id) ? controls[id] : undefined;
    let path = `//*[@package=${xpathLiteral(options.appPackage)}]`;
    if (!control) return `${path}[@resource-id=${xpathLiteral(id)} or @resource-id=${xpathLiteral(`${options.appPackage}:id/${id}`)}]`;
    if (control.hint !== undefined) path += `[@hint=${xpathLiteral(control.hint)}]`;
    else if (control.text !== undefined) path += `[@text=${xpathLiteral(control.text)}]`;
    else if (control.accessibilityId !== undefined) path += `[@content-desc=${xpathLiteral(control.accessibilityId)}]`;
    else if (control.accessibilityIdContains !== undefined) path += `[contains(@content-desc, ${xpathLiteral(control.accessibilityIdContains)})]`;
    else {
      const suffix = xpathLiteral(control.accessibilityIdSuffix!);
      path += `[substring(@content-desc, string-length(@content-desc) - string-length(${suffix}) + 1) = ${suffix}]`;
    }
    if (control.className) path += `[@class=${xpathLiteral(control.className)}]`;
    if (control.selected !== undefined) path += `[@selected="${control.selected}"]`;
    return path;
  };
  // One fixed query per control. A test ID matches the app's prefixed
  // resource name or the same name reported bare, both in one query, so a
  // control reported both ways is ambiguous rather than a first match.
  // UiSelector regexes match the whole value, across line breaks.
  const query = (id: string) => {
    const control = Object.hasOwn(controls, id) ? controls[id] : undefined;
    if (control?.hint !== undefined) return {using: 'xpath', value: xpathOf(id)};
    let selector = `new UiSelector().packageName(${selectorString(options.appPackage)})`;
    if (!control) selector += `.resourceIdMatches(${selectorString(`(?:${quoted(`${options.appPackage}:id/`)})?${quoted(id)}`)})`;
    else {
      if (control.accessibilityIdSuffix !== undefined) selector += `.descriptionMatches(${selectorString(`(?s).*${quoted(control.accessibilityIdSuffix)}`)})`;
      else if (control.accessibilityIdContains !== undefined) selector += `.descriptionContains(${selectorString(control.accessibilityIdContains)})`;
      else selector += control.accessibilityId === undefined ? `.text(${selectorString(control.text!)})` : `.description(${selectorString(control.accessibilityId)})`;
      if (control.className) selector += `.className(${selectorString(control.className)})`;
      if (control.selected !== undefined) selector += `.selected(${control.selected})`;
    }
    return {using: '-android uiautomator', value: selector};
  };
  const elements = (result: unknown): string[] => {
    if (!Array.isArray(result) || result.length > 512 || result.some(value => typeof value?.[elementKey] !== 'string' || !/^[a-zA-Z0-9_-]{1,128}$/.test(value[elementKey]))) throw failure('invalid_elements');
    return result.map(value => value[elementKey]);
  };
  // The session asks UiAutomator2 to answer a lookup with each match's
  // class and rectangle too, so the layer probe knows where a control last
  // was without another request. Neither is content, and neither leaves
  // this driver.
  const shape = (value: any): Seen | undefined => {
    const r = value?.rect, className = value?.['attribute/className'];
    return typeof className === 'string' && /^[A-Za-z0-9_.$]{1,128}$/.test(className) &&
      [r?.x, r?.y, r?.width, r?.height].every(n => Number.isInteger(n) && Math.abs(n) <= 65_535) ? {className, bounds: `[${r.x},${r.y}][${r.x + r.width},${r.y + r.height}]`} : undefined;
  };
  const matches = async (id: string, c: TargetContext): Promise<string[]> => {
    if (!testIdPattern.test(id)) throw failure('invalid_resource_id');
    let result: unknown;
    try { result = await endpoint('/elements', c, 'POST', query(id)); } catch (error) { if (!probing) lookupBefore = 'failed'; throw error; }
    const found = elements(result);
    if (!probing) {
      lookupBefore = 'ok';
      const last = found.length === 1 ? shape((result as unknown[])[0]) : undefined;
      if (last) { seen.delete(id); seen.set(id, last); if (seen.size > 256) seen.delete(seen.keys().next().value!); }
    }
    return found;
  };
  const resolveOne = async (id: string, c: TargetContext) => {
    const result = await matches(id, c);
    if (result.length !== 1) throw failure(result.length ? 'ambiguous_resource_id' : 'missing_resource_id');
    return result[0];
  };
  // The element a fill resolved, kept for its submit: a text alias no longer
  // matches once the fill replaced that text.
  const handle = (id: string): TargetHandle => { let filledRef: string | undefined; return {
    tap: async c => { dropPoint(); const ref = await resolveOne(id, c); await observeGesture(c); await endpoint(`/element/${ref}/click`, c, 'POST', {}); },
    // A user's fill: a touch focuses the field (so checks an app runs on
    // focus changes run), then its text is replaced. Setting text alone
    // never focused it.
    fill: async (value, c) => {
      disarm(); dropPoint();
      filledRef = undefined;
      const ref = await resolveOne(id, c);
      // Only a text field is tapped: a tap on a control a selector wrongly
      // named (a button) would run its action before the fill could fail.
      // A text field reports an EditText class, or an input type in the
      // hierarchy (UiAutomator2 reads it only there) on this same element.
      const kind = await endpoint(`/element/${ref}/attribute/class`, c);
      if (!(typeof kind === 'string' && editableClasses.includes(kind)) &&
          !elements(await endpoint('/elements', c, 'POST', {using: 'xpath', value: `${xpathOf(id)}[@input-type and @input-type!="0"]`})).includes(ref)) throw failure('not_editable');
      await endpoint(`/element/${ref}/click`, c, 'POST', {});
      await endpoint(`/element/${ref}/clear`, c, 'POST', {});
      await endpoint(`/element/${ref}/value`, c, 'POST', {text: value});
      filledRef = ref;
    },
    // The input method's done action goes to whichever field has focus, so
    // it is sent only while this field reports focus, never to another one.
    submit: async c => {
      disarm(); dropPoint();
      const ref = filledRef ?? await resolveOne(id, c);
      const focused = await endpoint(`/element/${ref}/attribute/focused`, c);
      if (focused !== true && focused !== 'true') throw failure('field_not_focused');
      await endpoint('/execute/sync', c, 'POST', {script: 'mobile: performEditorAction', args: [{action: 'done'}]});
    },
    // A control that vanished since it was observed is not visible; two
    // matches are still ambiguous.
    visible: async c => {
      const found = await matches(id, c);
      if (found.length > 1) throw failure('ambiguous_resource_id');
      if (found.length === 0) return false;
      const value = await endpoint(`/element/${found[0]}/displayed`, c);
      if (typeof value !== 'boolean') throw failure('invalid_property'); return value;
    },
    text: async c => {
      disarm();
      const value = await endpoint(`/element/${await resolveOne(id, c)}/text`, c);
      if (typeof value !== 'string' || Buffer.byteLength(value) > 4096) throw failure('invalid_property'); return value;
    },
    state: async (name, c) => {
      disarm();
      const value = await endpoint(`/element/${await resolveOne(id, c)}/attribute/${name}`, c);
      if (value !== 'true' && value !== 'false' && typeof value !== 'boolean') throw failure('unavailable_state');
      return value === true || value === 'true';
    },
    // The node's content-invalid flag: an input reporting a validation
    // error. UiAutomator2 reads it only through its hierarchy, so the flag
    // is the set of nodes the same criteria match with it set, and no single
    // request returns both the control and its flag. The read is bracketed:
    // the control resolves to one element before and after it, the same
    // element both times (element IDs are stable per node), and a flagged
    // result is that element. A control that vanished, was replaced or
    // became ambiguous in between is a failed read, never a state.
    invalid: async c => {
      disarm();
      const before = await resolveOne(id, c);
      const flagged = elements(await endpoint('/elements', c, 'POST', {using: 'xpath', value: `${xpathOf(id)}[@content-invalid="true"]`}));
      const after = await resolveOne(id, c);
      if (after !== before || flagged.some(ref => ref !== before)) throw failure('stale_element_reference');
      return flagged.length === 1;
    },
    // The node's accessibility error text (Flutter's errorText,
    // TextView.setError), which UiAutomator2 exposes as the hierarchy's
    // `error` attribute only. Read like content-invalid: bracketed between
    // two resolutions of the control, compared inside the XPath, so the
    // text itself never comes back.
    hasError: async (text: string, c: TargetContext) => {
      disarm();
      if (typeof text !== 'string' || !text || Buffer.byteLength(text) > 1024) throw refused('invalid_value');
      const before = await resolveOne(id, c);
      const flagged = elements(await endpoint('/elements', c, 'POST', {using: 'xpath', value: `${xpathOf(id)}[@error=${xpathLiteral(text)}]`}));
      const after = await resolveOne(id, c);
      if (after !== before || flagged.some(ref => ref !== before)) throw failure('stale_element_reference');
      return flagged.length === 1;
    },
    // One supported UiAutomator2 gesture inside the resolved element; the
    // driver reports whether more content exists, which is not retained.
    scroll: async (direction, percent, c) => {
      dropPoint();
      const ref = await resolveOne(id, c);
      await observeGesture(c);
      await endpoint('/execute/sync', c, 'POST', {script: 'mobile: scrollGesture', args: [{elementId: ref, direction, percent}]});
    },
    bounds: async c => { disarm(); return rect(await endpoint(`/element/${await resolveOne(id, c)}/rect`, c)); },
  };}
  const pixel = (value: unknown): value is number => Number.isInteger(value) && (value as number) >= 0 && (value as number) <= 65_535;
  const offset = (value: unknown): value is number => Number.isInteger(value) && (value as number) >= -65_535 && (value as number) <= 65_535;
  // Only finite numbers are rounded: a null or boolean field is a malformed
  // response, never a zero. Origins may be negative for a partly scrolled-out control.
  const rect = (value: any): TargetRect => {
    const fields = [value?.x, value?.y, value?.width, value?.height];
    if (!fields.every(field => typeof field === 'number' && Number.isFinite(field))) throw failure('invalid_property');
    const r = {x: Math.round(value.x), y: Math.round(value.y), width: Math.round(value.width), height: Math.round(value.height)};
    if (!offset(r.x) || !offset(r.y) || !pixel(r.width) || !pixel(r.height)) throw failure('invalid_property');
    return r;
  };
  const keyboardShown = async (c: TargetContext) => {
    check(c);
    const ime = parseIme(await adbRun(shell(`dumpsys input_method 2>/dev/null | grep -E "${imePattern}" | head -c 1024`), c));
    if (ime === 'unknown') throw failure('unavailable_state');
    return ime === 'shown';
  };
  // Brought to the front with the launcher intent, which matches the task's
  // root intent: a bare `am start -n` stacks a second instance of a
  // standard-launch activity on top of the one the session started.
  const launch = ['shell', 'am', 'start', '-W', '-a', 'android.intent.action.MAIN', '-c', 'android.intent.category.LAUNCHER',
    '-n', `${options.appPackage}/${options.activity}`];
  // On API 35 the dispatcher can focus an undrawn activity. After am's
  // own wait expires, observe only that same resumed activity and process.
  // Never send another intent. A replacement, unreadable state or lost
  // agent fails closed, even if a window from the same package has focus.
  let launchFailure: string | undefined;
  const waitForLateFrame = async (c: TargetContext) => {
    const bound = {...c, deadlineMs: Math.min(c.deadlineMs, Date.now() + 10_000)};
    let identity: string | undefined;
    const read = async () => {
      check(bound);
      const output = await adbRun(shell(`{ set -o pipefail; dumpsys activity activities 2>/dev/null | grep -Eo "${drawPattern}" && echo 9l-draw-end; } | head -c 8192`), bound);
      check(bound);
      const state = launchDraw(output, options.appPackage, options.activity);
      if (!state || (identity && identity !== state.identity)) {
        launchFailure = 'launch-activity-unverified';
        throw failure('launch_failed');
      }
      identity = state.identity;
      return state.drawn;
    };
    while (!await read()) {
      if (timeout(bound) <= 150) throw failure('launch_failed');
      await delay(150, undefined, {signal: bound.signal});
    }
    launchFailure = 'launch-window-unverified';
    await untilInputFocus(bound);
    check(bound);
    if ((await current().call(bound, 'snapshot'))[0] !== 'true' || !await read()) throw failure('launch_failed');
  };
  // After boot completed, an owned emulator still changes the system
  // configuration for a few seconds: the network's MCC/MNC and the device
  // profile's emulation overlay, whose resources arrive about half a second
  // after it is enabled. Each change relaunches a standard activity, and a
  // relaunch during a fill replaces the field. Launch only once the profile's
  // overlay (when the image has one) is enabled and the global configuration
  // has not changed for a quiet window. Never on a phone.
  const untilConfigurationSettles = async (c: TargetContext) => {
    // A monotonic clock measures the quiet window and bounds the wait, so a
    // host clock change can neither end it early nor hold it open.
    const started = performance.now();
    const device = await avdDeviceName(options.avd!, env);
    // The overlay's own change counts: its resources arrive after it is enabled.
    let reading: string | undefined, quietSince = started;
    for (;;) {
      check(c);
      const state = parseConfigurationState(await adbRun(shell(configurationScript(device)), c), device);
      check(c);
      if (!state) {
        launchFailure = 'launch-configuration-unsettled';
        throw failure('launch_failed');
      }
      const now = performance.now();
      if (`${state.sequence} ${state.overlay}` !== reading || state.overlay === 'disabled') {
        reading = `${state.sequence} ${state.overlay}`;
        quietSince = now;
      } else if (now - quietSince >= launchSettle.quietMs) return;
      if (now - started >= launchSettle.boundMs || timeout(c) <= launchSettle.pollMs) {
        launchFailure = 'launch-configuration-unsettled';
        throw failure('launch_failed');
      }
      await delay(launchSettle.pollMs, undefined, {signal: c.signal});
    }
  };
  const startActivity = (c: TargetContext) => command(adb, ['-s', serial, ...launch], c, env, 'both');
  const openActivity = async (c: TargetContext, clean: boolean) => {
    check(c);
    let output: string;
    try { output = await startActivity(c); }
    catch (error) {
      if (!interrupted(c)) launchFailure = 'launch-command-failed';
      throw error;
    }
    check(c);
    const report = launchReport(output, options);
    if (report !== 'ok') {
      launchFailure = report;
      if (!clean || report !== 'launch-am-timeout') throw failure('launch_failed');
      launchTimings.enter('late-frame');
      await waitForLateFrame(c);
      launchFailure = undefined;
    } else {
      enter('input_focus');
      await untilInputFocus(c);
    }
    check(c);
  };
  // A reported launch can precede input focus. Wait for both before
  // returning control to a test that may immediately tap (#276, #244).
  const relaunch = async (c: TargetContext) => {
    if (!launchReported(await startActivity(c))) throw failure('relaunch_failed');
    await untilInputFocus(c);
  };
  const appCommand = (script: 'mobile: activateApp', c: TargetContext) =>
    endpoint('/execute/sync', c, 'POST', {script, args: [{appId: options.appPackage}]});
  const cleanup = async () => {
    agent?.close();
    await Promise.all([stop(emulator), stop(server)]);
    // Aborting HTTP alone cannot stop an already dispatched native action.
    // Only the exclusively leased automation helper is stopped on a phone.
    if (physical && lease) {
      const c = {signal: new AbortController().signal, deadlineMs: Date.now() + 15000};
      if (helperOwned) {
        for (const pkg of ['io.appium.uiautomator2.server', 'io.appium.uiautomator2.server.test']) {
          await adbRun(['shell', 'am', 'force-stop', pkg], c);
        }
        const alive = await adbRun(['shell', 'sh', '-c', "'pidof io.appium.uiautomator2.server io.appium.uiautomator2.server.test || true'"], c);
        if (alive) throw failure('helper_cleanup_failed');
        // UiAutomator2 uses its default on-device server port. A different
        // target on this phone may belong to another ADB client.
        if (systemPort) await releaseForward(adbRun, c, serial, {local: `tcp:${systemPort}`, remote: 'tcp:6790'});
        if (flutterForward) await releaseForward(adbRun, c, serial, flutterForward);
        if (mockPermission) await adbRun(['shell', 'appops', 'set', 'io.appium.settings', 'android:mock_location', mockPermission], c);
        if (mockStorePresent !== undefined) {
          await adbRun(shell(mockStorePresent ? `cp ${mockBackup} ${mockStore} && rm ${mockBackup}` : `rm -f ${mockStore}`), c);
          mockStorePresent = undefined;
        }
        for (const [key, value] of policies) {
          await adbRun(['shell', 'settings', value === 'null' ? 'delete' : 'put', 'global', key, ...(value === 'null' ? [] : [value])], c);
          if (await adbRun(['shell', 'settings', 'get', 'global', key], c) !== value) throw failure('policy_restore_failed');
        }
      }
      if (mockStorePresent === true) await adbRun(shell(`rm -f ${mockBackup}`), c);
      mockStorePresent = undefined;
      await rm(lease, {recursive: true}); lease = undefined;
    }
    if (consoleDirectory) await rm(consoleDirectory, {recursive: true, force: true});
    if (directory) await rm(directory, {recursive: true, force: true});
  };
  const close = () => closing ??= (async () => {
    closed = true;
    controller.abort(); agent?.close();
    await Promise.all([stop(emulator), stop(server), flutterRead]);
    await opening?.catch(() => {});
    await cleanup();
  })();
  // Independent of either agent. A running process alone says nothing
  // about main-thread health, so only report a stopped or missing app.
  const appProcess = async (c: TargetContext): Promise<TargetLayerEvidence['appProcess']> => {
    try {
      const state = await adbRun(shell(`p=$(pidof -s ${options.appPackage}) || { echo gone; exit 0; }; s=$(cat "/proc/$p/stat" 2>/dev/null) || exit 0; s=\${s##*) }; echo "state \${s%% *}"`), c);
      if (state === 'gone') return 'gone';
      if (state === 'state T' || state === 'state t') return 'stopped';
    } catch { /* unread */ }
    return 'unread';
  };
  const clearAppData = async (c: TargetContext, mode: 'reset' | 'clear', onCleared?: () => void) => {
    // One adb round trip on the owned native emulator. The package is validated
    // above and && prevents a failed stop from proceeding to clear.
    const pkg = options.appPackage;
    if (mode === 'reset' && !native) await adbRun(['shell', 'am', 'force-stop', pkg], c);
    const args = mode === 'reset' && native
      ? shell(`am force-stop ${pkg} && pm clear ${pkg}`)
      : ['shell', 'pm', 'clear', pkg];
    if (await adbRun(args, c) !== 'Success') throw failure('reset_failed');
    check(c);
    // A queued data-clear broadcast can force-stop a just-launched app
    // even after pm reports Success. Drain it before any am start.
    onCleared?.();
    const barrier = await adbRun(['shell', 'am', 'wait-for-broadcast-barrier', '--flush-broadcast-loopers'], c);
    if (barrier.split(/\r?\n/).at(-1) !== 'Test barrier passed') throw failure('clear_barrier_failed');
    check(c);
  };
  const timings = new OpenTimings();
  const launchTimings = new OpenTimings<LaunchPart>();
  let stage = 'configuration';
  let phase: SetupPhase | undefined;
  const enter = (next: string, part = nativePhases[next]) => {
    stage = next;
    if (native && part) {
      if (phase === 'launch' && part !== 'launch') launchTimings.finish();
      phase = part;
      timings.enter(part);
    }
  };
  const driver = {
    kind: 'android', appId: options.appId, version: targetVersion, capabilities: targetCapabilities,
    runtime: () => evidence,
    open(context, clean = false) {
      if (opening || closed) return Promise.reject(failure('already_open_or_closed'));
      const c = {...context, signal: AbortSignal.any([context.signal, controller.signal])};
      opening = (async () => {
        check(c);
        enter('configuration');
        let installDetail = '';
        try {
          let apkBytes: Buffer | undefined;
          if (expected?.apk !== undefined) {
            const artifact = resolve(expected.apk);
            const info = await stat(artifact);
            if (!info.isFile() || info.size > 256 * 1024 * 1024) throw failure('invalid_expected_apk');
            const digest = createHash('sha256').update(await readFile(artifact)).digest('hex');
            // Two declarations that disagree are a configuration error, not a device finding.
            if (options.apkSHA256 !== undefined && digest !== options.apkSHA256) throw failure('expected_apk_digest_conflict');
            expectedDigest = digest;
          }
          if (!physical) {
            const apk = resolve(options.apk!);
            const info = await stat(apk);
            if (!info.isFile() || info.size > 256 * 1024 * 1024) throw failure('invalid_apk');
            apkBytes = await readFile(apk);
            if (createHash('sha256').update(apkBytes).digest('hex') !== expectedDigest) throw new TargetSetupError({classification: 'mismatch', reason: 'build-digest', stage: 'open'});
          }
          const scratch = process.env.NINELIVES_TARGET_SCRATCH_DIR;
          if (!scratch) throw failure('missing_owned_scratch');
          directory = await mkdtemp(join(scratch, 'android-'));
          check(c);
          env.TMPDIR = directory;
          const agentAPK = join(directory, 'agent.apk');
          if (native) {
            enter('agent_artifact');
            const info = await stat(native.agentAPK);
            if (!info.isFile() || info.size > 8 * 1024 * 1024) throw failure('invalid_agent');
            const bytes = await readFile(native.agentAPK);
            if (createHash('sha256').update(bytes).digest('hex') !== native.agentSHA256) throw failure('agent_digest_mismatch');
            await writeFile(agentAPK, bytes, {mode: 0o400});
            const badging = await command(sdkTools.aapt2, ['dump', 'badging', agentAPK], c, env);
            if (/^package: name='([^']+)'/.exec(badging)?.[1] !== agentPackage) throw failure('agent_package_mismatch');
            enter('configuration');
          } else {
            const appiumPkg = JSON.parse(await readFile(tooling.appium, 'utf8'));
            const driverPkg = JSON.parse(await readFile(tooling.uiautomator2, 'utf8'));
            if (appiumPkg.version !== androidVersions.appium || driverPkg.version !== androidVersions.uiautomator2) throw failure('driver_version_mismatch');
            env.APPIUM_HOME = directory;
            await mkdir(join(directory, 'node_modules'));
            for (const pkg of ['appium', 'appium-uiautomator2-driver']) await symlink(join(tools, 'node_modules', pkg), join(directory, 'node_modules', pkg), 'dir');
            await writeFile(join(directory, 'package.json'), JSON.stringify({private: true, dependencies: {appium: androidVersions.appium, 'appium-uiautomator2-driver': androidVersions.uiautomator2}}));
          }
          const installedAPK = join(directory, 'fixture.apk');
          if (apkBytes) {
            await writeFile(installedAPK, apkBytes, {mode: 0o400});
            const badging = await command(sdkTools.aapt2, ['dump', 'badging', installedAPK], c, env);
            if (/^package: name='([^']+)'/.exec(badging)?.[1] !== options.appPackage) throw failure('apk_package_mismatch');
            // What the device must offer: checked against it before install,
            // so a build that cannot run there is a setup mismatch, not an
            // install error.
            // aapt2 prints `minSdkVersion:'N'`; older tools printed `sdkVersion:'N'`.
            const minSdk = /^(?:minSdkVersion|sdkVersion):'([0-9]{1,3})'/m.exec(badging)?.[1];
            apkNeeds = {minSdk: minSdk === undefined ? 1 : Number(minSdk),
              abis: [...(/^native-code:(.*)$/m.exec(badging)?.[1] ?? '').matchAll(/'([a-z0-9_-]{1,32})'/g)].map(m => m[1])};
          }
          // The emulator atomically reserves its own available console port.
          // Its private handshake binds the reported adb serial to this child.
          check(c);
          if (physical) {
            stage = 'device_attach';
            serial = options.deviceSerial!;
            const lock = androidLeasePath(serial);
            // Never recover a stale lease automatically: a killed worker may have
            // left automation running. Manual inspection is required in that case.
            await mkdir(dirname(lock), {recursive: true, mode: 0o700});
            await mkdir(lock, {mode: 0o700}); lease = lock;
            await installedBuild(c);
            // Version and signer are checked before any device change or session.
            enter('build_identity');
            await buildIdentity(c);
            stage = 'device_state';
            // A phone that cannot be read before the test is in an unknown
            // state, not an open failure; cancellation, the deadline and a
            // closed driver still propagate.
            let state: Awaited<ReturnType<typeof readDeviceState>>;
            try { state = await readDeviceState(c); } catch (error) {
              if (interrupted(c)) throw error;
              throw new TargetSetupError({classification: 'unknown', reason: 'device-state-unknown', stage: 'open'});
            }
            if (state === 'locked' || state === 'screen-off') throw new TargetSetupError({classification: 'blocked', reason: state === 'locked' ? 'device-locked' : 'screen-off', stage: 'open'});
            enter('displays');
            await readDisplays(c);
            stage = 'device_attach';
            if (await adbRun(['shell', 'sh', '-c', "'pidof io.appium.uiautomator2.server io.appium.uiautomator2.server.test || true'"], c)) throw failure('device_automation_in_use');
            for (const key of ['hidden_api_policy_pre_p_apps', 'hidden_api_policy_p_apps', 'hidden_api_policy']) {
              const value = await adbRun(['shell', 'settings', 'get', 'global', key], c);
              if (!/^(null|-1|0|1|2)$/.test(value)) throw failure('unsupported_policy');
              policies.set(key, value);
            }
            // The pinned Android driver sets mock-location permission on its
            // Settings helper even with skipDeviceInitialization. Preserve the
            // one helper permission and its private index without reading content.
            if (await adbRun(shell('if pm path io.appium.settings >/dev/null 2>&1; then echo present; else echo absent; fi'), c) === 'present') {
              const op = await adbRun(['shell', 'appops', 'get', 'io.appium.settings', 'android:mock_location'], c);
              mockPermission = /(?:MOCK_LOCATION|mock_location): (allow|deny|ignore|default|foreground)/.exec(op)?.[1];
              if (!mockPermission && /^No operations\./.test(op)) mockPermission = 'default';
              if (!mockPermission) throw failure('unsupported_mock_permission');
            }
            const backup = await adbRun(shell(`if [ -f ${mockStore} ]; then cp ${mockStore} ${mockBackup} && echo present; else echo absent; fi`), c);
            if (!['present', 'absent'].includes(backup)) throw failure('mock_backup_failed');
            mockStorePresent = backup === 'present';
            // Leave only recovery metadata if the host worker is killed. A stale
            // lease blocks reuse rather than silently abandoning device changes.
            await writeFile(join(lease, 'recovery.json'), JSON.stringify({policies: Object.fromEntries(policies), mockPermission, mockStorePresent, mockBackup}), {mode: 0o600});
          } else {
            enter('emulator_boot');
            // The engine gives a short private directory for the console
            // socket, in /tmp when the temporary path is long; a worker
            // started by an older engine uses its scratch directory.
            const sockets = process.env.NINELIVES_TARGET_SOCKET_DIR;
            if (sockets) consoleDirectory = await mkdtemp(join(sockets, 'android-'));
            const consoleSocket = join(consoleDirectory ?? directory, 'c');
            if (Buffer.byteLength(consoleSocket) > maxConsoleSocketBytes) throw failure('scratch_path_too_long');
            const port = await reportedConsole(consoleSocket, c, () => {
              // Both opt-in paths discard all writes. Ordinary tests still cold boot.
              const resume = native?.snapshot?.name ?? biometrics?.snapshot;
              // Skip only the boot animation on native cold starts. Guest boot,
              // gateway, barrier and focus checks remain mandatory when requested.
              const bootArgs = resume ? ['-snapshot', resume, '-no-snapshot-save']
                : native ? ['-no-snapshot', '-no-boot-anim'] : ['-no-snapshot'];
              const gpu = native?.gpu === 'host' || native?.gpu === 'auto' ? native.gpu : 'swiftshader_indirect';
              emulator = spawn(emulatorPath, ['-avd', options.avd!, '-read-only', ...bootArgs, '-no-audio', '-report-console', `unix:${consoleSocket}`, ...(options.headless === false ? [] : ['-no-window']), '-gpu', gpu], {env, stdio: 'ignore'});
              emulator.on('error', () => {});
              return emulator;
            });
            // The handshake is over and its socket closed.
            if (consoleDirectory) { await rm(consoleDirectory, {recursive: true, force: true}); consoleDirectory = undefined; }
            serial = `emulator-${port}`;
            if (native) enter('guest_boot');
            for (;;) {
              check(c);
              try {
                const booted = await adbRun(['shell', 'getprop', 'sys.boot_completed'], c);
                if (booted === '1') {
                  break;
                }
              } catch (error) { check(c); if (error instanceof Error && error.message.endsWith('foreign_emulator')) throw error; }
              await delay(250, undefined, {signal: c.signal});
            }
            if (native?.snapshot) {
              // A missing/incompatible snapshot can silently fall back to a
              // cold boot. Check the guest before installing either package.
              enter('snapshot_boot');
              const boot = await adbRun(['shell', 'cat', '/proc/sys/kernel/random/boot_id'], c);
              if (!/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(boot) ||
                  createHash('sha256').update(boot).digest('hex') !== native.snapshot.bootIdSHA256) {
                throw failure('snapshot_not_restored');
              }
              enter('snapshot_packages');
              const packages = (await adbRun(['shell', 'pm', 'list', 'packages', '-u'], c)).split(/\r?\n/);
              if (!packages.includes('package:android') || packages.some(line => !/^package:[A-Za-z0-9_.]+$/.test(line)) ||
                  packages.includes('package:' + options.appPackage) || packages.includes('package:' + agentPackage)) {
                throw failure('snapshot_packages_invalid');
              }
            }
            if (biometrics) {
              // The snapshot must resume unlocked with a fingerprint enrolled;
              // the driver has no PIN to unlock it with.
              stage = 'biometrics';
              let state: Awaited<ReturnType<typeof readDeviceState>>;
              try { state = await readDeviceState(c); } catch (error) { if (interrupted(c)) throw error; state = 'unknown'; }
              const enrolled = [...(await adbRun(shell('dumpsys fingerprint 2>/dev/null | head -c 4096'), c)).matchAll(/"count":([0-9]{1,4})/g)].reduce((sum, m) => sum + Number(m[1]), 0);
              if (state !== 'unlocked' || enrolled < 1) throw new TargetSetupError({classification: 'mismatch', reason: 'biometrics-unavailable', stage: 'open'});
            }
            if (native?.emulatorRoot) {
              enter('emulator_root');
              // Restarting adbd after connecting instrumentation would break its reverse socket.
              const identity = ['shell', 'cat', '/proc/sys/kernel/random/boot_id'];
              const before = await adbRun(identity, c);
              if (!/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(before)) throw failure('unknown_boot');
              await adbRun(['root'], c);
              await adbRun(['wait-for-device'], c);
              if (await adbRun(identity, c) !== before || await adbRun(['shell', 'id', '-u'], c) !== '0')
                throw failure('emulator_root_unavailable');
            }
            enter('displays');
            await readDisplays(c);
            enter('apk_install');
            if (apkNeeds) {
              // An unreadable property decides nothing; the install itself is the check then.
              const sdk = await adbRun(['shell', 'getprop', 'ro.build.version.sdk'], c);
              if (/^[0-9]{1,3}$/.test(sdk) && apkNeeds.minSdk > Number(sdk)) throw new TargetSetupError({classification: 'mismatch', reason: 'build-sdk', stage: 'open'});
              const abis = (await adbRun(['shell', 'getprop', 'ro.product.cpu.abilist'], c)).split(',').map(abi => abi.trim()).filter(Boolean);
              if (apkNeeds.abis.length > 0 && abis.length > 0 && !apkNeeds.abis.some(abi => abis.includes(abi))) throw new TargetSetupError({classification: 'mismatch', reason: 'build-abi', stage: 'open'});
            }
            // The AVD may already hold the package: a newer build (a
            // downgrade) or one with another signer cannot be updated in
            // place. On this read-only, discarded emulator it is uninstalled
            // and the declared APK installed fresh; the AVD is unchanged.
            let code = await installOwned(installedAPK, c);
            if (code === 'INSTALL_FAILED_VERSION_DOWNGRADE' || code === 'INSTALL_FAILED_UPDATE_INCOMPATIBLE') {
              await adbRun(['uninstall', options.appPackage], c);
              code = await installOwned(installedAPK, c);
            }
            // Only adb's own failure code is named; nothing else it printed is kept.
            if (code !== undefined) {
              if (code !== 'unknown') installDetail = `_${code.slice('INSTALL_FAILED_'.length).toLowerCase()}`;
              throw failure('apk_install_failed');
            }
            enter('build_identity');
            await buildIdentity(c, installedAPK);
          }
          if (native) {
            enter('agent_install');
            const sockets = process.env.NINELIVES_TARGET_SOCKET_DIR;
            if (!sockets || !isAbsolute(sockets)) throw failure('missing_owned_scratch');
            const socket = androidAgentSocket(sockets);
            if (Buffer.byteLength(socket) > maxConsoleSocketBytes) throw failure('scratch_path_too_long');
            if (await installOwned(agentAPK, c) !== undefined) throw failure('agent_install_failed');
            for (const [pkg, expected] of [[options.appPackage, expectedDigest], [agentPackage, native.agentSHA256]]) {
              const digest = await adbRun(['shell', 'sha256sum', await installedPath(c, pkg)], c);
              if (digest.split(/\s+/)[0] !== expected) throw failure('installed_digest_mismatch');
            }
            if (native.requireHostGateway) {
              enter('host_gateway');
              await requireGateway(c, 'open');
              check(c);
            }
            enter('agent_start');
            agent = await connectAndroidAgent(socket, adb, serial, options.appPackage, env, c, adbRun, child => { server = child; });
            check(c);
            // An in-place APK install can preserve data from the base AVD.
            // Clear only the verified app on this disposable emulator.
            if (clean) {
              enter('clear_app_data');
              await clearAppData(c, 'clear', () => enter('clear_app_data', 'broadcast-barrier'));
            }
            enter('app_launch');
            if (!physical) {
              launchTimings.enter('settle');
              await untilConfigurationSettles(c);
            }
            launchTimings.enter('start');
            await openActivity(c, clean);
          } else {
            const appiumPort = await freePort();
            base = `http://127.0.0.1:${appiumPort}/${owner}`;
            check(c);
            stage = 'server_start';
            server = spawn(process.execPath, [tooling.appiumEntry, '--address', '127.0.0.1', '--port', String(appiumPort), '--base-path', `/${owner}`, '--use-drivers', 'uiautomator2', '--log-level', 'error', '--log-no-colors'], {env, cwd: directory, stdio: 'ignore'});
            server.on('error', () => {});
            for (;;) {
              check(c);
              try { if ((await request('/status', c)).ready === true) break; } catch { check(c); }
              await delay(100, undefined, {signal: c.signal});
            }
            stage = 'session_start';
            systemPort = await freePort();
            helperOwned = physical;
            const value = await request('/session', c, 'POST', {capabilities: {alwaysMatch: {
              platformName: 'Android', 'appium:automationName': 'UiAutomator2',
              'appium:udid': serial, 'appium:appPackage': options.appPackage, 'appium:appActivity': options.activity,
              'appium:systemPort': systemPort, 'appium:noReset': true, 'appium:autoLaunch': true,
              'appium:printPageSourceOnFindFailure': false, 'appium:skipLogcatCapture': true,
              'appium:newCommandTimeout': 60, 'appium:uiautomator2ServerReadTimeout': 15000,
              'appium:showChromedriverLog': false, 'appium:suppressKillServer': true,
              // A deterministic synthetic fixture uses UiAutomator2's empty IME.
              // This does not qualify software-keyboard interaction or layout.
              ...(!physical ? {'appium:hideKeyboard': true} : {}),
              ...(physical ? {
                'appium:fullReset': false, 'appium:dontStopAppOnReset': true,
                'appium:forceAppLaunch': false, 'appium:shouldTerminateApp': false,
                'appium:skipDeviceInitialization': true, 'appium:skipUnlock': true,
                'appium:autoGrantPermissions': false,
              } : {}),
              'appium:settings[waitForIdleTimeout]': 1000,
              // Each lookup answers with the match's class and rectangle as well.
              'appium:settings[shouldUseCompactResponses]': false, 'appium:settings[elementResponseAttributes]': 'rect,attribute/className',
            }, firstMatch: [{}]}});
            stage = 'session_identity';
            const returnedUDID = value.capabilities?.['appium:udid'] ?? value.capabilities?.udid;
            if (value.capabilities?.['appium:udid'] !== undefined && value.capabilities?.udid !== undefined && value.capabilities['appium:udid'] !== value.capabilities.udid) throw failure('foreign_session');
            if (typeof value.sessionId !== 'string' || !/^[a-zA-Z0-9-]{1,128}$/.test(value.sessionId) || returnedUDID !== serial) throw failure('foreign_session');
            session = value.sessionId;
            if (!physical) {
              stage = 'input_focus';
              await untilTakesInput(c);
            }
          }
          enter('runtime_identity');
          let identity: {emulator: string} | {device: 'physical'; deviceHash: string};
          if (physical) {
            await installedBuild(c);
            await adbRun(launch, c);
            stage = 'baseline';
            let reading = await readBaseline(c);
            if (dirty(reading) && backPresses > 0) {
              // Declared, recorded and bounded: Back until the baseline is
              // observed again. An unknown reading after Back is not a
              // restored baseline.
              const reason = reading;
              let presses = 0;
              // A failed Back or a failed read after one leaves an unknown,
              // unrestored baseline: the presses already completed stay on the
              // record. Cancellation, the deadline and a closed driver still propagate.
              while (dirty(reading) && presses < backPresses) {
                check(c);
                try { await adbRun(['shell', 'input', 'keyevent', 'KEYCODE_BACK'], c); } catch (error) {
                  if (interrupted(c)) throw error;
                  reading = 'unknown';
                  break;
                }
                presses++;
                await delay(500, undefined, {signal: c.signal});
                try { reading = await readBaseline(c); } catch (error) {
                  if (interrupted(c)) throw error;
                  reading = 'unknown';
                }
              }
              const recovery = {method: 'back' as const, presses, restored: reading === 'clean'};
              if (reading !== 'clean') throw new TargetSetupError({classification: 'dirty', reason, stage: 'open', recovery});
              setupRecord = {classification: 'dirty', reason, stage: 'open', recovery};
            } else if (dirty(reading)) throw new TargetSetupError({classification: 'dirty', reason: reading, stage: 'open'});
            identity = {device: 'physical', deviceHash: createHash('sha256').update(serial).digest('hex')};
          } else {
            // Read within 10 s from both streams, else from the package revision.
            const bounded = {...c, deadlineMs: Math.min(c.deadlineMs, Date.now() + 10_000)};
            const version = await emulatorVersion(() => command(emulatorPath, ['-version'], bounded, env, 'both'),
              () => readFile(join(sdk, 'emulator', 'source.properties'), 'utf8'), () => check(c));
            if (!version) throw failure('unknown_emulator_version');
            identity = {emulator: version};
          }
          const metadata = {
            appPackage: options.appPackage, apkSHA256: expectedDigest, versionCode, versionName, signer,
            api: await adbRun(['shell', 'getprop', 'ro.build.version.sdk'], c),
            release: await adbRun(['shell', 'getprop', 'ro.build.version.release'], c),
            abi: await adbRun(['shell', 'getprop', 'ro.product.cpu.abi'], c),
            display: display?.id ?? 'unknown', displayWidth: String(display?.width ?? 0), displayHeight: String(display?.height ?? 0), density: String(display?.density ?? 0), posture,
            worker: createHash('sha256').update(`${owner}:${process.pid}`).digest('hex'),
          };
          if (native) {
            if (!('emulator' in identity)) throw failure('foreign_session');
            const runtime = {...metadata, emulator: identity.emulator, deviceProtocol, agentSHA256: native.agentSHA256};
            if (!validAndroidRuntime(runtime)) throw failure('invalid_runtime_metadata');
            check(c);
            evidence = runtime;
          } else evidence = {...metadata, ...identity, ...androidVersions};
          launchTimings.finish();
          timings.finish();
        } catch (error) {
          launchTimings.finish();
          timings.finish();
          closed = true; await cleanup();
          if (error instanceof TargetSetupError) {
            if (native && !error.record.phase) throw new TargetSetupError({...error.record, phase}, error.cause);
            throw error;
          }
          // The stage stays the reason; the driver's own, more specific
          // reason (emulator_exited_before_console...) becomes its cause.
          const reason = failure(`open_failed_${stage}${installDetail}`);
          const cause = ownReason(error);
          if (cause && cause.message !== reason.message) reason.cause = cause;
          throw reason;
        }
      })();
      return opening;
    },
    async reset(c) {
      disarm();
      if (physical) throw failure('reset_unsupported_on_attached_device');
      check(c);
      if (!session && !agent) throw failure('session_unavailable');
      if (native?.requireHostGateway) {
        await requireGateway(c, 'reset');
        check(c);
      }
      await clearAppData(c, 'reset');
      await relaunch(c);
    },
    async observeTestId(id, c) { return (await matches(id, c)).slice(0, 2).map(() => handle(id)); },
    setup: () => setupRecord,
    async back(c) { await observeGesture(c); await endpoint('/back', c, 'POST', {}); },
    async keyboardShown(c) { disarm(); return keyboardShown(c); },
    // Back dismisses a shown keyboard without touching the selected input
    // method; the result is read back rather than assumed.
    async hideKeyboard(c) {
      disarm();
      if (!await keyboardShown(c)) return;
      dropPoint();
      await endpoint('/back', c, 'POST', {});
      // Read again only while a wait and a read, half again as slow as the
      // slowest so far, still fit the bound. A wait that overruns it anyway
      // (a loaded host) ends on the last reading, which showed the keyboard.
      let slowest = 0;
      for (;;) {
        const started = Date.now();
        if (!await keyboardShown(c)) return;
        slowest = Math.max(slowest, Date.now() - started);
        if (Date.now() + 100 + slowest * 1.5 >= c.deadlineMs) throw failure('keyboard_not_hidden');
        await delay(100, undefined, {signal: c.signal});
        if (Date.now() >= c.deadlineMs) throw failure('keyboard_not_hidden');
      }
    },
    async tapAt(point, c) {
      if (!pixel(point.x) || !pixel(point.y)) throw failure('invalid_point');
      await observeGesture(c, {x: point.x, y: point.y});
      await endpoint('/actions', c, 'POST', {actions: [{type: 'pointer', id: 'finger1', parameters: {pointerType: 'touch'}, actions: [
        {type: 'pointerMove', duration: 0, x: point.x, y: point.y}, {type: 'pointerDown', button: 0}, {type: 'pause', duration: 50}, {type: 'pointerUp', button: 0},
      ]}]});
    },
    async screenDigest(c) { check(c); return screenDigest(c); },
    async viewport(c): Promise<TargetSize> {
      disarm();
      const r = rect(await endpoint('/window/rect', c));
      if (r.width === 0 || r.height === 0) throw failure('invalid_property');
      return {width: r.width, height: r.height};
    },
    // Terminate is a force-stop of the configured package only; data, the
    // installation and device settings are untouched. Activate relaunches it.
    // The driver's own force-stop of the configured package, then a bounded
    // wait until no process of it is left: Appium's terminateApp gave up after
    // its own short exit check on a slow emulator.
    async terminate(c) {
      disarm();
      check(c);
      await adbRun(['shell', 'am', 'force-stop', options.appPackage], c);
      for (;;) {
        if (await adbRun(shell(`pidof ${options.appPackage} || true`), c) === '') return;
        if (Date.now() + 250 >= c.deadlineMs) throw failure('terminate_failed');
        await delay(250, undefined, {signal: c.signal});
      }
    },
    async activate(c) {
      disarm();
      await appCommand('mobile: activateApp', c);
      if (!physical) await untilTakesInput(c);
    },
    // The focused window's package, from the same filtered window dump the
    // baseline reads: the app's, another package's (system UI, a permission
    // controller, Settings) or none. An unreadable dump is not a state.
    async foreground(c) {
      disarm();
      check(c);
      const windows = await readWindows(c);
      if (!windows || windows.focus === 'unknown') throw failure('unavailable_state');
      return windows.focus;
    },
    // Owned emulator: the serial its console handshake established; attached
    // phone: the serial the spec configured. Only while the session is open.
    deviceSerial: () => session && !closed ? serial : undefined,
    // The emulator's virtual sensor through its console: a touch, a short
    // hold and a lift. Present only on an owned emulator with biometrics.
    // The console exits 0 even when it refuses a command and prints `KO`.
    ...(biometrics && !physical ? (() => {
      const touch = async (finger: number, c: TargetContext) => {
        disarm();
        check(c);
        if (!Number.isInteger(finger) || finger < 1 || finger > 10) throw refused('invalid_value');
        // A prompt drops a touch that arrives while it is still animating in,
        // though the sensor service already reports the session: wait, within
        // the bound, until two captures 250 ms apart are equal. The touch is
        // made once; it is never repeated.
        for (let previous = ''; ;) {
          if (Date.now() + 1500 >= c.deadlineMs) throw failure('display_not_settled');
          const current = await screenDigest(c);
          if (current === previous) break;
          previous = current;
          await delay(250, undefined, {signal: c.signal});
        }
        const sensor = async (action: 'touch' | 'remove') => {
          if (/(^|\n)KO\b/.test(await command(adb, ['-s', serial, 'emu', 'finger', action, String(finger)], c, env, 'both'))) throw failure('fingerprint_failed');
        };
        await sensor('touch');
        // Held about as long as a person rests a finger on the sensor.
        await delay(1000, undefined, {signal: c.signal});
        await sensor('remove');
      };
      // Finger 1 is the one the prepared snapshot enrolled; finger 2 is not enrolled.
      return {fingerprint: touch, biometric: (outcome: BiometricOutcome, c: TargetContext) => touch(outcome === 'match' ? 1 : 2, c)};
    })() : {}),
    // After a completed assertion failure: did the phone become unavailable?
    // Read-only; an owned emulator cannot lock itself. With diagnostics, a
    // hidden assertion that failed although the app lost a window since the
    // last gesture is the accessibility snapshot disagreeing with the window
    // manager: observer staleness, attributed to neither the app nor the tap.
    async recheck(c, failed) {
      if (!session) return undefined;
      check(c);
      if (physical) {
        let state: Awaited<ReturnType<typeof readDeviceState>>;
        try { state = await readDeviceState(c); } catch (error) {
          // A phone that cannot be read (disconnected, adb gone) has an unknown
          // state; cancellation, the deadline and a closed driver still propagate.
          if (interrupted(c)) throw error;
          state = 'unknown';
        }
        if (state === 'unknown') return {classification: 'unknown', reason: 'device-state-unknown', stage: 'recheck'};
        if (state !== 'unlocked') return {classification: 'blocked', reason: state === 'locked' ? 'device-locked' : 'screen-off', stage: 'recheck'};
      }
      // Heuristic, opt-in and limited to a dismissal sequence: UiAutomator2
      // does not say which window an element belongs to, so a hidden
      // assertion that fails right after a gesture while the app lost a
      // window is attributed to the snapshot, not proven. The diagnostic
      // keeps the counts either way.
      if (diagnostics && armed && failed.operation === 'assert-hidden' && lastGesture && lastGesture.windows > 0) {
        const now = await readWindows(c);
        if (now && now.windows < lastGesture.windows) return {classification: 'observer', reason: 'window-gone-element-displayed', stage: 'recheck'};
      }
      return undefined;
    },
    // Metadata only: what was asked, how long it took, and the app's windows
    // before the last gesture and now. Nothing is retried and no cause is claimed.
    async diagnose(f, c) {
      if (!diagnostics) return undefined;
      const point = f.point ?? lastPoint;
      const record: TargetDiagnostic = {operation: f.operation, reason: f.reason, elapsedMs: f.elapsedMs, windowsBefore: lastGesture?.windows ?? -1, windowsAfter: -1,
        ...(point ? {x: point.x, y: point.y, point: true as const} : {}), ...(lastGesture ? {focusBefore: lastGesture.focus} : {})};
      if (closed || !session) return record;
      // Diagnostic reads must not replace the operation's command outcome.
      const operationFailed = commandFailed;
      try {
        const after = await readWindows(c);
        if (after) { record.windowsAfter = after.windows; record.focusAfter = after.focus; }
        const r = rect(await endpoint('/window/rect', c));
        if (r.width > 0 && r.height > 0) { record.viewportWidth = r.width; record.viewportHeight = r.height; }
      } catch { /* partial record */ }
      finally { commandFailed = operationFailed; }
      return record;
    },
    // Which layer failed: read-only probes after a failed operation, each
    // bounded and none repeating the operation. The UiAutomator2 server is
    // asked directly on its forwarded port, so its answer does not depend
    // on Appium; the control is looked up as every operation looks it up; a
    // control that is gone is looked for where it last was; the hierarchy
    // is dumped once and its bytes are dropped unread. Evidence is closed
    // tokens; the app's tree is compared in memory and never kept.
    async probe(f, c) {
      if (!session || closed || probing) return undefined;
      const signal = AbortSignal.any([c.signal, controller.signal]);
      const result: TargetLayerEvidence = {server: 'unread', agent: 'unread', command: commandFailed ? 'failed' : 'none', lookupBefore,
        control: f.control === undefined ? 'none' : 'unread', twin: 'unread', snapshot: 'unread', appTree: 'unread', appProcess: 'unread'};
      const left = () => c.deadlineMs - Date.now();
      const within = (ms: number): TargetContext => ({signal, deadlineMs: Math.min(c.deadlineMs, Date.now() + ms)});
      const appState = appProcess(within(Math.min(3000, left() - 500))).then(state => { result.appProcess = state; });
      const answers = async (url: string) => {
        try {
          const response = await fetch(url, {redirect: 'error', signal: AbortSignal.any([c.signal, controller.signal, AbortSignal.timeout(Math.max(1, Math.min(3000, left())))])});
          await response.body?.cancel();
          return response.ok;
        } catch { return false; }
      };
      probing = true;
      try {
        const serverUp = !children().some(child => child.exitCode !== null || child.signalCode !== null);
        const [serverAnswers, agentAnswers] = await Promise.all([serverUp ? answers(`${base}/status`) : false, answers(`http://127.0.0.1:${systemPort}/status`)]);
        result.server = serverAnswers ? 'alive' : 'unreachable';
        result.agent = agentAnswers ? 'alive' : 'unreachable';
        // Everything below goes through both.
        if (!serverAnswers || !agentAnswers) { await appState; return result; }
        const id = f.control;
        if (id !== undefined && left() > 500) {
          // A lookup the agent refuses is a failed lookup; one that is only
          // slower than its share of the bound decides nothing.
          const share = within(3000);
          try {
            const now = (await matches(id, share)).length;
            result.control = now === 0 ? 'absent' : now === 1 ? 'present' : 'ambiguous';
          } catch { if (Date.now() + 50 < share.deadlineMs && !c.signal.aborted) result.control = 'failed'; }
        }
        if (id !== undefined && result.control === 'absent' && left() > 500) {
          try {
            const last = seen.get(id);
            if (!last) result.twin = 'none';
            else {
              const there: unknown = await endpoint('/elements', within(2000), 'POST', {using: 'xpath', value: `//*[@package=${xpathLiteral(options.appPackage)}][@bounds="${last.bounds}"]`});
              elements(there);
              const shapes = (there as unknown[]).map(shape);
              result.twin = shapes.length === 0 ? 'none' : shapes.some(found => found?.className === last.className) ? 'same-type' : 'other-type';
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
          // A control addressed through a `controls` alias is not named by
          // an identifier the app's tree could hold.
          if (signal.aborted || flutterForward || options.appTree !== 'flutter' || id === undefined || Object.hasOwn(controls, id) || result.control !== 'absent' || left() < 1000) return;
          result.appTree = 'unavailable';
          try {
            // The address the engine of this app's running process logged:
            // the log is read for that process only, so another Flutter
            // app on the device, or an earlier run of this one, is never
            // asked for its tree.
            const address = vmServiceAddress(await adbRun(shell(`p=$(pidof -s ${options.appPackage}) && logcat -d --pid="$p" -s flutter 2>/dev/null | grep -F "Dart VM service is listening on" | tail -n 1 | head -c 512`), within(left() - 500)));
            if (!address || signal.aborted || left() < 500) return;
            // Once adb starts, let it report the allocated port even if close
            // aborts the read. Cleanup owns its own deadline for the same reason.
            const remote = `tcp:${address.port}`;
            const forwarded = allocatedPort(await adbRun(['forward', 'tcp:0', remote], {
              signal: new AbortController().signal, deadlineMs: Math.min(c.deadlineMs - 500, Date.now() + 2000),
            }));
            if (!forwarded) return;
            flutterForward = {local: `tcp:${forwarded}`, remote};
            result.appTree = await flutterHasIdentifier(Number(forwarded), address.path, id, within(left() - 500));
          } catch { /* unavailable */ } finally {
            if (flutterForward) {
              try {
                const cleanupContext = {signal: new AbortController().signal, deadlineMs: Date.now() + 5000};
                await releaseForward(adbRun, cleanupContext, serial, flutterForward);
                flutterForward = undefined;
              } catch { /* phone cleanup checks the mapping before releasing the lease */ }
            }
          }
        };
        flutterRead = appTree();
        await Promise.all([snapshot(), flutterRead, appState]);
        return result;
      } finally { probing = false; }
    },
    // Opt-in only. Each item is read once, in memory, within the SDK's
    // bound; one that fails, times out or is too large is left out. Nothing
    // is written here: the SDK attaches what it validates.
    async captureFailure(c) {
      if (!failureCapture || closed || !session) return undefined;
      const capture: TargetFailureCapture = {};
      try { capture.screenshot = await screencap(c, failureCaptureLimits.screenshotBytes); } catch { /* skipped */ }
      try { capture.viewTree = await viewTree(c); } catch { /* skipped */ }
      return capture;
    },
    close,
  } satisfies TargetDriver;
  if (!native) return driver;
  const {kind, appId, version, capabilities, open, reset, runtime} = driver;
  const current = () => {
    if (!agent || closed) throw failure('session_unavailable');
    return agent;
  };
  // Keep the setup evidence immutable. The activity can rotate after open
  // and again between a viewport observation and a coordinate action.
  const viewport = async (c: TargetContext): Promise<TargetSize> => {
    check(c);
    current();
    const live = await readActiveDisplay(c, true);
    if (!live?.on || !live.width || !live.height) throw failure('display_unavailable');
    return {width: live.width, height: live.height};
  };
  const owned: TargetDriver = {kind, appId, version, capabilities, open, openClean: c => open(c, true), reset, runtime, close,
    openTimings: () => timings.snapshot(),
    ...(native ? {launchTimings: () => launchTimings.snapshot()} : {}),
    setup: () => opening && !evidence && phase
      ? {stage: 'open', phase, classification: 'unknown', reason: launchFailure ?? 'device-state-unknown'} : undefined,
    deviceSerial: () => agent && !closed ? serial : undefined,
    async terminate(c) {
      current();
      await driver.terminate(c);
    },
    async activate(c) {
      current();
      check(c);
      await relaunch(c);
    },
    async back(c) {
      check(c);
      // Focus can include multiple displays. Also require an active window owned by the app.
      if ((await current().call(c, 'snapshot'))[0] !== 'true' || await readInputFocus(c) !== 'app')
        throw failure('window_changed');
      check(c);
      await adbRun(['shell', 'input', 'keyevent', 'KEYCODE_BACK'], c);
    },
    viewport,
    async screenDigest(c) {
      check(c);
      current();
      const live = await readActiveDisplay(c, false);
      if (!live?.on) throw failure('display_unavailable');
      check(c);
      const digest = await screenDigest(c, live);
      check(c);
      return digest;
    },
    async tapAt(point, c) {
      const {x, y} = point;
      if (!pixel(x) || !pixel(y)) throw failure('invalid_point');
      const {width, height} = await viewport(c);
      if (x >= width || y >= height) throw failure('invalid_point');
      // Confirm our app has a readable active window before this explicit coordinate input.
      if ((await current().call(c, 'snapshot'))[0] !== 'true') throw failure('window_changed');
      check(c);
      await adbRun(['shell', 'input', 'tap', String(x), String(y)], c);
    },
    ...deviceAgentActions(current, appProcess, 'android', native.buttonLabels, native.textLabels)};
  let bootID = '';
  const boot = async (c: TargetContext) => {
    check(c);
    const id = await adbRun(['shell', 'cat', '/proc/sys/kernel/random/boot_id'], c);
    if (!/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(id)) throw failure('unknown_boot');
    check(c);
    return id;
  };
  const verify = async (c: TargetContext) => {
    if (!bootID || await boot(c) !== bootID) throw failure('foreign_emulator');
    await current().syncClock(c);
  };
  return managed(owned, [options, native, sdk, env], {
    async prepare(c) { bootID = await boot(c); },
    async screenshot(c) {
      check(c);
      return screencap(c, failureCaptureLimits.screenshotBytes);
    },
    async reset(c) {
      await verify(c);
      for (const [pkg, path, digest, limit] of [
        [options.appPackage, options.apk!, expectedDigest, 256 << 20],
        [agentPackage, native.agentAPK, native.agentSHA256, 8 << 20],
      ] as const) {
        const file = await stat(path);
        if (!file.isFile() || file.size > limit || createHash('sha256').update(await readFile(path)).digest('hex') !== digest ||
            (await adbRun(['shell', 'sha256sum', await installedPath(c, pkg)], c)).split(/\s+/)[0] !== digest)
          throw failure('installed_digest_mismatch');
      }
      if (expected?.apk && resolve(expected.apk) !== resolve(options.apk!)) throw failure('unverified_build');
      if (native.requireHostGateway) await requireGateway(c, 'reset');
      const pkg = options.appPackage;
      await verify(c);
      await clearAppData(c, 'reset');
      await adbRun(['shell', 'cmd', 'appops', 'reset', pkg], c);
      // Filter on-device. No notification bodies or permission names leave the guest.
      const state = await adbRun(shell(`dumpsys package ${pkg} | awk "/User 0:/{u=1} u && /runtime permissions:/{r=1} r && /granted=true/{g=1} END{if(u && !g)print 1}"`), c);
      const notifications = await adbRun(shell(`keys=$(cmd notification list) || exit 1; case "$keys" in *"|${pkg}|"*) echo pending;; *) echo clear;; esac`), c);
      if (state !== '1' || notifications !== 'clear') throw failure('reset_failed');
      for (const [property, value] of [['ro.build.version.sdk', evidence?.api], ['ro.build.version.release', evidence?.release],
        ['ro.product.cpu.abi', evidence?.abi]] as const) {
        if (await adbRun(['shell', 'getprop', property], c) !== value) throw failure('runtime_changed');
      }
      await readDisplays(c);
      if (!display?.on || display.id !== evidence?.display || String(display.width) !== evidence.displayWidth ||
          String(display.height) !== evidence.displayHeight || String(display.density) !== evidence.density || posture !== evidence.posture)
        throw failure('display_changed');
      await verify(c);
      await relaunch(c);
    },
  });
}

// Device screenshots use non-interlaced direct color or grayscale. Check
// chunk framing, checksums and actual scanlines before accepting a sample.
// The compressed size alone cannot bound the size of the decoded image.
function validDisplayPng(png: Buffer): boolean {
  // screencap already checked the signature and the 64 MiB input limit.
  let stride = 0, height = 0, compressed = 0, ended = false;
  const data: Buffer[] = [];
  for (let at = 8, count = 0; at + 12 <= png.length && ++count <= 16384;) {
    const length = png.readUInt32BE(at), end = at + 8 + length;
    if (end + 4 > png.length || crc32(png.subarray(at + 4, end)) !== png.readUInt32BE(end)) return false;
    const type = png.toString('latin1', at + 4, at + 8);
    if (at === 8) {
      if (type !== 'IHDR' || length !== 13) return false;
      const width = png.readUInt32BE(16), depth = png[24], color = png[25];
      height = png.readUInt32BE(20);
      const channels = [1, 0, 3, 0, 2, 0, 4][color];
      if (!width || !height || !channels || (depth !== 8 && depth !== 16) || png[26] || png[27] || png[28]) return false;
      stride = 1 + width * channels * (depth / 8);
      if (stride * height > 128 * 1024 * 1024) return false;
    } else if (type === 'IDAT') {
      if (ended) return false;
      compressed += length;
      data.push(png.subarray(at + 8, end));
    } else if (type === 'IEND') {
      if (length || end + 4 !== png.length || !compressed) return false;
      try {
        const input = Buffer.concat(data, compressed);
        // Node returns the engine with info:true, which older typings omit.
        const {buffer, engine} = inflateSync(input, {info: true, maxOutputLength: stride * height}) as unknown as
          {buffer: Buffer; engine: {bytesWritten: number}};
        if (engine.bytesWritten !== input.length || buffer.length !== stride * height) return false;
        for (let i = 0; i < buffer.length; i += stride) if (buffer[i] > 4) return false;
        return true;
      } catch { return false; }
    } else {
      if (!/^[a-z][A-Za-z][A-Z][A-Za-z]$/.test(type)) return false;
      if (data.length) ended = true;
    }
    at = end + 4;
  }
  return false;
}

const maxApkBytes = 256 * 1024 * 1024;

/** Install or update an app on an explicitly selected device without
 * uninstalling or clearing its data. The APK's signing certificate must
 * match the installed app's, read through the local apksigner; a different
 * signer refuses before any device change. Returns the installed identity
 * for the project's reviewed build metadata. Never runs inside a test. */
export async function installInPlace(options: {sdkRoot?: string; deviceSerial: string; apk: string; timeoutMs?: number}) {
  if (!/^[a-zA-Z0-9_.:-]{1,128}$/.test(options.deviceSerial) || options.deviceSerial.startsWith('emulator-') || !options.apk) throw failure('invalid_configuration');
  const sdkRoot = options.sdkRoot ?? androidDefaults().sdkRoot;
  if (!sdkRoot) throw failure('sdk_not_found');
  const sdk = resolve(sdkRoot), {adb, aapt2, apksigner} = androidToolPaths(sdk);
  const env: NodeJS.ProcessEnv = {ANDROID_HOME: sdk, ANDROID_SDK_ROOT: sdk};
  for (const key of ['PATH', 'HOME', 'TMPDIR', 'JAVA_HOME', 'SYSTEMROOT']) if (process.env[key]) env[key] = process.env[key];
  const c: TargetContext = {signal: new AbortController().signal, deadlineMs: Date.now() + Math.min(Math.max(options.timeoutMs ?? 300_000, 1_000), 900_000)};
  const apk = resolve(options.apk);
  const info = await stat(apk);
  if (!info.isFile() || info.size > maxApkBytes) throw failure('invalid_apk');
  // One private snapshot is hashed, inspected, verified and installed, so a
  // build or download replacing the caller's file meanwhile changes nothing.
  const bytes = await readFile(apk);
  if (bytes.length > maxApkBytes) throw failure('invalid_apk');
  const apkSHA256 = createHash('sha256').update(bytes).digest('hex');
  const scratch = await mkdtemp(join(process.env.TMPDIR ?? homedir(), '9l-install-'));
  try {
    const snapshot = join(scratch, 'app.apk');
    await writeFile(snapshot, bytes, {mode: 0o600});
    const badging = await command(aapt2, ['dump', 'badging', snapshot], c, env);
    const appPackage = /^package: name='([a-zA-Z][a-zA-Z0-9_]*(?:\.[a-zA-Z0-9_]+)+)'/m.exec(badging)?.[1];
    if (!appPackage) throw failure('unreadable_package');
    const signer = parseSigner(await command(apksigner, ['verify', '--print-certs', snapshot], c, env));
    if (!signer) throw failure('unreadable_signer');
    const run = (args: string[]) => command(adb, ['-s', options.deviceSerial, ...args], c, env);
    // The same exclusive lease a test takes: never install under a running
    // test or beside another installer. Only the lease this call created is released.
    const lock = androidLeasePath(options.deviceSerial);
    await mkdir(dirname(lock), {recursive: true, mode: 0o700});
    try { await mkdir(lock, {mode: 0o700}); } catch { throw failure('device_in_use'); }
    try {
      if (await run(['get-state']) !== 'device' || await run(['shell', 'getprop', 'ro.kernel.qemu']) === '1') throw failure('not_physical_device');
      // pm path exits nonzero for an absent package: a first installation, not a transport failure.
      const path = await run(shellArgs(`pm path ${appPackage} 2>/dev/null || true`));
      if (path) {
        if (!/^package:(\/data\/app\/[A-Za-z0-9_./=+~\-]+\/base\.apk)$/.test(path)) throw failure('unsupported_installed_build');
        const pulled = join(scratch, 'installed.apk');
        await run(['pull', path.slice(8), pulled]);
        const installed = parseSigner(await command(apksigner, ['verify', '--print-certs', pulled], c, env));
        if (installed !== signer) throw failure('signer_mismatch');
      }
      await run(['install', '--no-streaming', '-r', snapshot]);
      const installedPath = await run(['shell', 'pm', 'path', appPackage]);
      if (!/^package:(\/data\/app\/[A-Za-z0-9_./=+~\-]+\/base\.apk)$/.test(installedPath)) throw failure('unsupported_installed_build');
      const digest = (await run(['shell', 'sha256sum', installedPath.slice(8)])).split(/\s+/)[0];
      if (digest !== apkSHA256) throw failure('installed_build_changed');
      const version = parsePackageVersion(await run(shellArgs(`dumpsys package ${appPackage} 2>/dev/null | grep -E "${packagePattern}" | head -c 2048`)));
      return {appPackage, apkSHA256, signer, ...version};
    } finally {
      await rm(lock, {recursive: true, force: true});
    }
  } finally {
    await rm(scratch, {recursive: true, force: true});
  }
}
