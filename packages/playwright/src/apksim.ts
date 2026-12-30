// Experimental: Google's host-process Android simulator (`android apksim`).
// It has no virtual machine and runs one app at a time, so the agent cannot
// live in its own package as it does on an emulator. A copy of the pinned
// agent is repackaged for each attempt to instrument the app under test.
import {spawn, type ChildProcess} from 'node:child_process';
import {createHash, randomBytes, randomUUID} from 'node:crypto';
import {access, chmod, mkdir, mkdtemp, readFile, rm, stat, symlink, writeFile} from 'node:fs/promises';
import {homedir} from 'node:os';
import {isAbsolute, join, resolve} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {agentPackage, androidAgentSocket, androidFailure as failure} from './android-agent';
import {parsePackageVersion, parseSigner} from './android-device';
import {androidDefaults, androidToolPaths} from './android-env';
import {command, freePort, stop, timeout} from './android-process';
import {validAndroidRuntime, type AndroidRuntime} from './android-runtime';
import {connectDeviceAgent, deviceAgentActions, type TextLabels} from './device-agent';
import {deviceProtocol, DeviceDisconnectedError, DeviceReplyError, type DeviceChannel} from './device-protocol';
import {installedDriver} from './installed-driver';
import {OpenTimings} from './open-timings';
import {targetVersion} from './protocol';
import {targetCapabilities, TargetSetupError, type SetupPhase, type TargetContext, type TargetDriver} from './targets';

export type NativeApksimTargetOptions = {
  appId: string; appPackage: string; activity: string;
  /** A trusted APK. The simulator runs its code as a process of this user. */
  apk: string; apkSHA256: string;
  /** The Android SDK root. Defaults to androidDefaults(). */
  sdkRoot?: string;
  /** Test ID aliases for exact accessible button labels. No implicit fallback. */
  buttonLabels?: Record<string, string>;
  /** Exact accessible text or a read-only literal prefix or substring. */
  textLabels?: TextLabels;
} & (
  // Omit both to use the driver installed by the matching CLI.
  {agentAPK: string; agentSHA256: string} | {agentAPK?: never; agentSHA256?: never}
);

const maxAPKBytes = 256 * 1024 * 1024;
const instance = '9l';
// AF_UNIX paths hold 103 bytes on macOS. The engine sizes its socket
// directory for the control socket below.
const maxSocketBytes = 103;
const sha256 = (bytes: Buffer | string) => createHash('sha256').update(bytes).digest('hex');

/** The agent's manifest, instrumenting the app instead of the agent itself.
 * @internal */
export const apksimAgentManifest = (appPackage: string) => `<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="${agentPackage}" android:versionCode="1" android:versionName="1">
  <uses-sdk android:minSdkVersion="33" android:targetSdkVersion="35" />
  <application android:allowBackup="false" android:label="9lives agent" />
  <instrumentation android:name="${agentPackage}.Agent" android:targetPackage="${appPackage}" />
</manifest>
`;

/** Experimental: one app on `android apksim`, never an emulator or a phone.
 * The Android CLI and its simulator pack must already be installed; nothing
 * is downloaded. Operations it cannot perform are unsupported. */
export function nativeApksimTargetDriver(options: NativeApksimTargetOptions): TargetDriver {
  const allowed = ['appId', 'appPackage', 'activity', 'apk', 'apkSHA256', 'sdkRoot', 'buttonLabels', 'textLabels', 'agentAPK', 'agentSHA256'];
  if (!options || typeof options !== 'object' || Object.keys(options).some(key => !allowed.includes(key)) ||
      !/^[a-zA-Z0-9_-]{1,64}$/.test(options.appId) || typeof options.apk !== 'string' || !options.apk ||
      typeof options.apkSHA256 !== 'string' || !/^[a-f0-9]{64}$/.test(options.apkSHA256) ||
      typeof options.appPackage !== 'string' || options.appPackage.length > 200 || options.appPackage === agentPackage ||
      !/^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z0-9_]+)+$/.test(options.appPackage) ||
      typeof options.activity !== 'string' || !/^\.?[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z0-9_]+)*$/.test(options.activity) || options.activity.length > 200)
    throw failure('invalid_configuration');
  options = structuredClone(options);
  let pinned: {path: string; sha256: string};
  if (!('agentAPK' in options) && !('agentSHA256' in options)) pinned = installedDriver('android');
  else {
    if (typeof options.agentAPK !== 'string' || !isAbsolute(options.agentAPK) ||
        typeof options.agentSHA256 !== 'string' || !/^[a-f0-9]{64}$/.test(options.agentSHA256)) throw failure('invalid_configuration');
    pinned = {path: options.agentAPK, sha256: options.agentSHA256};
  }
  const sdkRoot = options.sdkRoot ?? androidDefaults().sdkRoot;
  if (!sdkRoot) throw failure('sdk_not_found');
  const sdk = resolve(sdkRoot), {adb, aapt2, apksigner, buildTools} = androidToolPaths(sdk);
  const {appPackage} = options;
  // A bare class name is relative to the package, as in a manifest.
  const activity = options.activity.includes('.') ? options.activity : `.${options.activity}`;
  // Tools get the same allowlist as the other Android drivers.
  const env: NodeJS.ProcessEnv = {ANDROID_HOME: sdk, ANDROID_SDK_ROOT: sdk};
  for (const key of ['PATH', 'HOME', 'JAVA_HOME', 'ANDROID_USER_HOME']) if (process.env[key]) env[key] = process.env[key];
  const cliHome = join(homedir(), '.android'), cli = join(cliHome, 'bin', 'android-cli');

  const controller = new AbortController(), timings = new OpenTimings();
  const worker = sha256(`${randomUUID()}:${process.pid}`);
  let scratch: string | undefined, home: string | undefined, sockets = '';
  let simulator: ChildProcess | undefined, instrumentation: ChildProcess | undefined, agent: DeviceChannel | undefined;
  let serial = '', evidence: AndroidRuntime | undefined;
  let opening: Promise<void> | undefined, closing: Promise<void> | undefined, closed = false;
  let phase: SetupPhase | undefined;
  const enter = (next: SetupPhase) => { phase = next; timings.enter(next); };
  const ended = (child?: ChildProcess) => !child || child.exitCode !== null || child.signalCode !== null;
  const check = (c: TargetContext) => {
    timeout(c);
    if (closed || (simulator && ended(simulator))) throw failure('runtime_unavailable');
  };
  const run = (args: string[], c: TargetContext) => command(adb, ['-s', serial, ...args], c, env, 'both');
  const bounded = (c: TargetContext): TargetContext => ({...c, signal: AbortSignal.any([c.signal, controller.signal])});
  const current = () => {
    if (!agent || closed) throw failure('session_unavailable');
    return agent;
  };

  const verified = async (path: string, digest: string, limit: number, copy: string) => {
    const info = await stat(path);
    if (!info.isFile() || info.size > limit) return false;
    const bytes = await readFile(path);
    if (sha256(bytes) !== digest) return false;
    await writeFile(copy, bytes, {mode: 0o400});
    return true;
  };

  // The code is the pinned agent's own classes.dex. Only the manifest's
  // instrumentation target differs, so the copy needs its own signature. The
  // key exists for this attempt only; its password never reaches argv.
  const repackageAgent = async (source: string, c: TargetContext) => {
    const work = join(scratch!, 'agent');
    await mkdir(work, {mode: 0o700});
    const at = (name: string) => join(work, name);
    await writeFile(at('AndroidManifest.xml'), apksimAgentManifest(appPackage));
    await Promise.all([
      command(aapt2, ['link', '-I', join(sdk, 'platforms', 'android-35', 'android.jar'), '--manifest', at('AndroidManifest.xml'), '-o', at('base.apk')], c, env),
      command('/usr/bin/unzip', ['-q', source, 'classes.dex', '-d', work], c, env),
    ]);
    const password = at('password'), keystore = at('key.p12');
    await writeFile(password, randomBytes(24).toString('hex') + '\n', {mode: 0o600});
    const keytool = process.env.JAVA_HOME ? join(process.env.JAVA_HOME, 'bin', 'keytool') : 'keytool';
    await Promise.all([
      command('/usr/bin/zip', ['-q', '-j', at('base.apk'), at('classes.dex')], c, env)
        .then(() => command(join(buildTools, 'zipalign'), ['-f', '4', at('base.apk'), at('aligned.apk')], c, env)),
      command(keytool, ['-genkeypair', '-keystore', keystore, '-storetype', 'PKCS12', '-storepass:file', password, '-alias', 'agent',
        '-keyalg', 'EC', '-groupname', 'secp256r1', '-validity', '2', '-dname', 'CN=NineLives'], c, env),
    ]);
    const signed = at('agent.apk');
    await command(apksigner, ['sign', '--ks', keystore, '--ks-pass', `file:${password}`, '--v4-signing-enabled', 'false', '--out', signed, at('aligned.apk')], c, env);
    await Promise.all([rm(password), rm(keystore)]);
    return signed;
  };

  // The simulator keeps app data and app logs under HOME. A private one
  // makes them part of the attempt, removed with it. Only the installed CLI
  // and its packs are shared, through links. The app inherits this environment, so it
  // carries no caller variables.
  const boot = async (c: TargetContext) => {
    home = await mkdtemp(join(sockets, 'sim-'));
    if (Buffer.byteLength(join(home, '.apksim', 'run', instance, 'control.sock')) > maxSocketBytes) throw failure('scratch_path_too_long');
    await mkdir(join(home, '.android'), {mode: 0o700});
    for (const part of ['bin', 'cli']) await symlink(join(cliHome, part), join(home, '.android', part), 'dir');
    const port = await freePort();
    timeout(c);
    simulator = spawn(cli, ['--no-metrics', 'apksim', '--', 'adbd', '--port', String(port), '--headless', '--instance', instance, '--no-register'],
      {env: {PATH: '/usr/bin:/bin:/usr/sbin:/sbin', HOME: home, TMPDIR: home, ANDROID_CLI_APKSIM: '1'}, stdio: 'ignore'});
    simulator.on('error', () => {});
    serial = `127.0.0.1:${port}`;
    for (;;) {
      check(c);
      try {
        await command(adb, ['connect', serial], c, env);
        if (await run(['shell', 'getprop', 'ro.droidsim'], c) === '1') return;
      } catch { check(c); }
      await delay(100, undefined, {signal: c.signal});
    }
  };

  // The installed bytes are read from this attempt's private directory. A
  // match also proves that adb reached this simulator and no other.
  const install = async (path: string, pkg: string, digest: string, c: TargetContext) => {
    await run(['install', '-r', path], c);
    const installed = /^package:(\/data\/app\/[A-Za-z0-9_.=~-]+\/base\.apk)$/.exec(await run(['shell', 'pm', 'path', pkg], c))?.[1];
    if (!installed || sha256(await readFile(join(home!, '.apksim', 'run', instance, installed))) !== digest) throw failure('installed_digest_mismatch');
  };

  // Starting instrumentation starts the app. The agent connects first, then
  // launches the activity once; an app that exits closes the connection.
  const startSession = async (c: TargetContext) => {
    enter('instrumentation');
    const identity = randomUUID(), socket = androidAgentSocket(sockets);
    if (Buffer.byteLength(socket) > maxSocketBytes) throw failure('scratch_path_too_long');
    agent = await connectDeviceAgent(socket, identity, appPackage, c, () => {
      instrumentation = spawn(adb, ['-s', serial, 'shell', 'am', 'instrument', '-w', '-e', 'socket', socket, '-e', 'session', identity,
        '-e', 'target', appPackage, '-e', 'activity', activity, `${agentPackage}/.Agent`], {env, stdio: 'ignore'});
      return instrumentation;
    });
    await agent.syncClock(c);
    enter('launch');
    for (;;) {
      check(c);
      try { if ((await agent.call(c, 'snapshot'))[0] === 'true') return; }
      catch (error) {
        if (error instanceof DeviceDisconnectedError && !c.signal.aborted && Date.now() < c.deadlineMs) throw failure('app_exited_at_launch');
        if (!(error instanceof DeviceReplyError) || !['missing', 'changed'].includes(error.code)) throw error;
      }
      await delay(50, undefined, {signal: c.signal});
    }
  };

  // The agent finishes when its peer closes, which ends the app with it.
  const endSession = async () => {
    agent?.close();
    agent = undefined;
    const child = instrumentation;
    if (!ended(child)) await Promise.race([new Promise<void>(yes => child!.once('exit', () => yes())), delay(3000)]);
    await stop(child);
    instrumentation = undefined;
  };

  const cleanup = async () => {
    await endSession();
    await stop(simulator, 5000);
    if (serial) {
      const c = {signal: new AbortController().signal, deadlineMs: Date.now() + 3000};
      await command(adb, ['disconnect', serial], c, env).catch(() => {});
    }
    for (const path of [home, scratch]) if (path) await rm(path, {recursive: true, force: true, maxRetries: 5, retryDelay: 100});
  };

  const metadata = async (apk: string, version: string, c: TargetContext) => {
    const [dump, certificates, api, release, abi, size, density] = await Promise.all([
      run(['shell', 'dumpsys', 'package', appPackage], c), command(apksigner, ['verify', '--print-certs', apk], c, env),
      run(['shell', 'getprop', 'ro.build.version.sdk'], c), run(['shell', 'getprop', 'ro.build.version.release'], c),
      run(['shell', 'getprop', 'ro.product.cpu.abi'], c), run(['shell', 'wm', 'size'], c), run(['shell', 'wm', 'density'], c),
    ]);
    const display = /^Physical size: ([0-9]{1,5})x([0-9]{1,5})$/m.exec(size);
    const runtime = {
      appPackage, apkSHA256: options.apkSHA256, ...parsePackageVersion(dump), signer: parseSigner(certificates) ?? 'unknown',
      api, release, abi, device: 'apksim', simulator: version, deviceProtocol, agentSHA256: pinned.sha256, worker,
      display: 'unknown', displayWidth: display?.[1] ?? '0', displayHeight: display?.[2] ?? '0',
      density: /^Physical density: ([0-9]{1,4})$/m.exec(density)?.[1] ?? '0', posture: 'unknown',
    };
    if (!validAndroidRuntime(runtime)) throw failure('invalid_runtime_metadata');
    return runtime;
  };

  const actions = deviceAgentActions(current, async () => ended(instrumentation) ? 'gone' : 'unread', 'android', options.buttonLabels, options.textLabels);

  const open = (context: TargetContext) => {
    if (opening || closed) return Promise.reject(failure('already_open_or_closed'));
    const c = bounded(context);
    return opening = (async () => {
      let stage = 'configuration';
      try {
        enter('artifact');
        const supported = (process.platform === 'darwin' && process.arch === 'arm64') || (process.platform === 'linux' && process.arch === 'x64');
        if (!supported) throw failure('unsupported_host');
        const root = process.env.NINELIVES_TARGET_SCRATCH_DIR;
        sockets = process.env.NINELIVES_TARGET_SOCKET_DIR ?? '';
        // adb shell joins its arguments. Refuse an unsafe socket path even
        // when invoked without the matching engine's short-path fallback.
        if (!root || !isAbsolute(sockets) || /[^A-Za-z0-9_./-]/.test(sockets) || resolve(sockets) !== sockets)
          throw failure('missing_owned_scratch');
        scratch = await mkdtemp(join(root, 'apksim-'));
        await chmod(scratch, 0o700);
        env.TMPDIR = scratch;
        const apk = join(scratch, 'app.apk'), source = join(scratch, 'pinned.apk');
        if (!await verified(resolve(options.apk), options.apkSHA256, maxAPKBytes, apk))
          throw new TargetSetupError({classification: 'mismatch', reason: 'build-digest', stage: 'open', phase});
        const badging = await command(aapt2, ['dump', 'badging', apk], c, env);
        if (/^package: name='([^']+)'/.exec(badging)?.[1] !== appPackage) throw failure('apk_package_mismatch');
        enter('tools');
        // Check for the pack first: the CLI would otherwise download it.
        await access(cli).catch(() => { throw failure('android_cli_not_installed'); });
        const version = await command(cli, ['--no-metrics', '--version'], c, env);
        if (!/^[0-9]{1,5}(\.[0-9]{1,12}){1,3}$/.test(version)) throw failure('unknown_android_cli_version');
        await access(join(cliHome, 'cli', 'packs', version, 'apksim', 'bin', 'apksim')).catch(() => { throw failure('apksim_pack_not_installed'); });
        enter('agent-artifact');
        if (!await verified(pinned.path, pinned.sha256, 8 * 1024 * 1024, source)) throw failure('agent_digest_mismatch');
        stage = 'agent_artifact';
        const repackaged = await repackageAgent(source, c);
        stage = 'simulator_boot';
        enter('boot');
        await boot(c);
        stage = 'apk_install';
        enter('install');
        const sdkLevel = await run(['shell', 'getprop', 'ro.build.version.sdk'], c), abi = await run(['shell', 'getprop', 'ro.product.cpu.abi'], c);
        const minSDK = /^(?:minSdkVersion|sdkVersion):'([0-9]{1,3})'/m.exec(badging)?.[1];
        const abis = [...(/^native-code:(.*)$/m.exec(badging)?.[1] ?? '').matchAll(/'([a-z0-9_-]{1,32})'/g)].map(match => match[1]);
        if (minSDK && Number(minSDK) > Number(sdkLevel)) throw new TargetSetupError({classification: 'mismatch', reason: 'build-sdk', stage: 'open', phase});
        if (abis.length && !abis.includes(abi)) throw new TargetSetupError({classification: 'mismatch', reason: 'build-abi', stage: 'open', phase});
        await install(apk, appPackage, options.apkSHA256, c);
        stage = 'agent_install';
        enter('agent-install');
        await install(repackaged, agentPackage, sha256(await readFile(repackaged)), c);
        stage = 'app_launch';
        await startSession(c);
        stage = 'runtime_identity';
        enter('metadata');
        const runtime = await metadata(apk, version, c);
        check(c);
        evidence = runtime;
        timings.finish();
      } catch (error) {
        timings.finish();
        closed = true;
        await cleanup();
        if (error instanceof TargetSetupError) throw error;
        const reason = failure(`open_failed_${stage}`);
        // Only the driver's own fixed reason is passed on.
        if (error instanceof Error && /^9lives Android: [a-z0-9_]{1,80}$/.test(error.message)) reason.cause = new Error(error.message);
        throw reason;
      }
    })();
  };

  return {
    kind: 'android', appId: options.appId, version: targetVersion, capabilities: targetCapabilities,
    open,
    // Every open starts an empty instance, so it is always clean.
    openClean: open,
    // Clearing data waits forever while the app runs, so its session ends first.
    async reset(context) {
      const c = bounded(context);
      check(c);
      current();
      await endSession();
      if (await run(['shell', 'pm', 'clear', appPackage], c) !== 'Success') throw failure('reset_failed');
      await startSession(c);
    },
    runtime: () => evidence,
    openTimings: () => timings.snapshot(),
    setup: () => opening && !evidence && phase ? {stage: 'open', phase, classification: 'unknown', reason: 'device-state-unknown'} : undefined,
    resolveExactLabel: actions.resolveExactLabel,
    observeTestId: actions.observeTestId,
    observeTestIdVisibility: actions.observeTestIdVisibility,
    screenElements: actions.screenElements,
    fillOnlyField: actions.fillOnlyField,
    probe: actions.probe,
    close: () => closing ??= (async () => {
      closed = true;
      controller.abort();
      agent?.close();
      await opening?.catch(() => {});
      await cleanup();
    })(),
  };
}
