import {appendFileSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {setTimeout as delay} from 'node:timers/promises';
import {targetCapabilities, TargetSetupError, type TargetDriver, type TargetHandle, type TargetIdentity, type TargetContext, type TargetSetupRecord} from '@9l/playwright';
import {androidVersions, nativeAndroidTargetDriver} from '@9l/playwright/android';

// Protocol fixture only. This does not communicate with an Android device.
export function fakeFinance(target: TargetIdentity, mode: string): TargetDriver {
  // The real native factory with one label it must reject. It throws before it
  // reads the agent, an SDK or a device.
  if (mode === 'configuration') {
    return nativeAndroidTargetDriver({appId: target.appId, avd: 'synthetic', apk: '/synthetic/app.apk', apkSHA256: 'a'.repeat(64),
      appPackage: 'dev.ninelives.fixture', activity: '.MainActivity', agentAPK: '/synthetic/agent.apk', agentSHA256: 'b'.repeat(64),
      buttonLabels: {library: 'synthetic-private-label\r'}});
  }
  let amount = '', status = '', closed = false, keyboard = false, running = true;
  // Deterministic geometry for the operations fixture: a 400x800 screen, a
  // button at (40,40)-(240,120) and a scrollable list below it.
  const button = {x: 40, y: 40, width: 200, height: 80};
  const list = {x: 0, y: 160, width: 400, height: 600};
  const effect = (event: string) => {
    if (process.env.NINELIVES_TARGET_EFFECTS) appendFileSync(process.env.NINELIVES_TARGET_EFFECTS, event + '\n');
  };
  // Opt-in failure capture as a device driver returns it: a synthetic PNG and
  // view tree, one that never answers, or one over the SDK's size limits.
  const png = Buffer.concat([Buffer.from('\x89PNG\r\n\x1a\n', 'latin1'), Buffer.from('synthetic fake screen')]);
  const capture = async () => {
    effect('capture');
    if (mode === 'capture-stalled') return new Promise<undefined>(() => {});
    if (mode === 'capture-oversized') return {screenshot: Buffer.concat([png, Buffer.alloc(9 * 1024 * 1024)]), viewTree: `<hierarchy>${'x'.repeat(3 * 1024 * 1024)}</hierarchy>`};
    return {screenshot: png, viewTree: '<hierarchy><node resource-id="receipt" text="synthetic view tree"/><node text="token=synthetic-capture-secret"/></hierarchy>'};
  };
  return {
    ...target, version: mode === 'version' ? '9l.target/99' as '9l.target/7' : '9l.target/7',
    capabilities: mode === 'capabilities' ? [] : targetCapabilities,
    // Under an `android:` target the SDK requires runtime metadata: a fixed
    // synthetic record, which names no real emulator or build.
    runtime: () => target.kind === 'android' ? {appPackage: 'dev.ninelives.fixture', apkSHA256: 'a'.repeat(64), versionCode: '1', versionName: '1.0.0', signer: 'unknown',
      api: '35', release: '15', abi: 'arm64-v8a', display: 'unknown', displayWidth: '0', displayHeight: '0', density: '0', posture: 'unknown',
      emulator: '36.4.9', ...androidVersions, worker: 'b'.repeat(64)} : undefined,
    // Setup classifications a real device driver would make: a locked phone
    // before any operation, a leaked window recovered by a declared Back, and
    // a phone that locked while an assertion was polling.
    open: async context => {
      if (mode === 'open-failed') throw new Error('synthetic-open-detail');
      if (mode === 'open-timeout') await delay(3000, undefined, {signal: context.signal});
      if (mode === 'locked') throw new TargetSetupError({classification: 'blocked', reason: 'device-locked', stage: 'open'});
      if (mode === 'posture') throw new TargetSetupError({classification: 'mismatch', reason: 'posture', stage: 'open'});
      if (mode === 'stale-build') throw new TargetSetupError({classification: 'mismatch', reason: 'build-version', stage: 'open'});
    },
    screenDigest: async () => createHash('sha256').update(`fake screen ${status}`).digest('hex'),
    setup: (): TargetSetupRecord | undefined => {
      if (closed) return;
      if (mode === 'open-failed' || mode === 'open-timeout') {
        return {stage: 'open', classification: 'unknown', reason: 'device-state-unknown', phase: mode === 'open-failed' ? 'instrumentation' : 'gateway'};
      }
      if (mode === 'dirty-recovered' || mode === 'recovered-then-lock') {
        return {classification: 'dirty', reason: 'extra-window', stage: 'open', recovery: {method: 'back', presses: 2, restored: true}};
      }
    },
    recheck: async (_context, failed) => mode === 'lock-recheck' || mode === 'recovered-then-lock' ? {classification: 'blocked', reason: 'device-locked', stage: 'recheck'}
      : mode === 'observer' && failed.operation === 'assert-hidden' ? {classification: 'observer', reason: 'window-gone-element-displayed', stage: 'recheck'} : undefined,
    // Opt-in diagnostics as a device driver would record them: the dialog's
    // window was gone after the outside tap, while the snapshot still listed it.
    // A stalled hook (stalled-diagnose) never answers and ignores its signal.
    diagnose: async failure => mode === 'stalled-diagnose' ? new Promise<undefined>(() => {}) : mode === 'observer' ? {operation: failure.operation, reason: failure.reason, elapsedMs: failure.elapsedMs, ...(failure.point ? {x: failure.point.x, y: failure.point.y, point: true} : {}),
      viewportWidth: 400, viewportHeight: 800, windowsBefore: 2, windowsAfter: 1, focusBefore: 'app', focusAfter: 'app'} : undefined,
    ...(mode.startsWith('capture') ? {captureFailure: capture} : {}),
    // The layer probe as a device driver answers it: closed tokens saying the
    // agent is up and the identifier matches twice. One that never answers,
    // one that throws, and one that answers with what it saw instead of a
    // token (layer-content) leave no record. The layer cases look up `twice`,
    // which stops at once as ambiguous: a control that is merely missing
    // stops at its bound, where the driver may already be released.
    ...(mode.startsWith('layer') ? {probe: async failure => {
      effect(`probe ${failure.operation} ${failure.reason} ${failure.control ?? ''}`);
      if (mode === 'layer-stalled') return new Promise<undefined>(() => {});
      if (mode === 'layer-throws') throw new Error('synthetic probe failure');
      return {server: 'alive', agent: 'alive', command: 'none', lookupBefore: 'ok', control: 'ambiguous', snapshot: 'ok', appTree: 'unread', appProcess: 'running',
        twin: mode === 'layer-content' ? 'SecureTextField "synthetic-probe-secret"' as 'unread' : 'unread'};
    }} : {}),
    reset: async () => { amount = ''; status = ''; keyboard = false; }, close: async () => {
      closed = true;
      if (mode.startsWith('open-')) effect('close');
    },
    back: async () => { status = keyboard ? status : 'back'; keyboard = false; },
    keyboardShown: async () => keyboard,
    hideKeyboard: async () => { keyboard = false; },
    // An outside touch dismisses the open "modal" unless the app ignores it
    // (ignored-touch) or the snapshot keeps showing it (observer).
    tapAt: async point => {
      const inside = point.x >= button.x && point.x < button.x + button.width && point.y >= button.y && point.y < button.y + button.height;
      status = inside ? 'tapped' : mode === 'observer' || mode === 'ignored-touch' || mode === 'stalled-diagnose' ? status : '';
    },
    viewport: async () => ({width: 400, height: 800}),
    // A system window (a permission prompt) is in front in the foreign case.
    foreground: async () => mode === 'foreign' ? 'foreign' : 'app',
    // An emulator's virtual sensor: finger 1 is enrolled and signs in.
    fingerprint: async finger => { status = finger === 1 ? 'authenticated' : status; },
    biometric: async outcome => { status = outcome === 'match' ? 'authenticated' : status; },
    // A system permission alert offering Allow and Don't Allow.
    answerAlert: async button => {
      if (button !== 'Allow' && button !== 'Don’t Allow') throw new Error('9lives fake: missing_alert_button');
      status = button === 'Allow' ? 'notifications on' : 'notifications off';
    },
    terminate: async () => { running = false; status = ''; },
    activate: async () => { running = true; status = amount ? `draft ${amount}` : ''; },
    observeTestId: async (id: string) => {
      if (mode === 'ambiguous' || (mode === 'ambiguous-query' && id === 'button') || (mode.startsWith('layer') && id === 'twice')) return [null, null] as unknown as TargetHandle[];
      if (mode === 'malformed-handle') return [undefined] as unknown as TargetHandle[];
      if (mode === 'missing' || !running || !['amount', 'send', 'receipt', 'status', 'list', 'button', 'email'].includes(id)) return [];
      return [{
        tap: async (context: TargetContext) => {
          if (id !== 'send') throw new Error('unsupported');
          if (mode === 'cancel' || mode === 'deadline' || mode === 'timeout') { effect('started'); await delay(1000, undefined, {signal: context.signal}); }
          // Honors the abort signal but not the deadline: finishes 50ms after a 100ms bound.
          if (mode === 'late') { effect('started'); await delay(150, undefined, {signal: context.signal}); }
          context.signal.throwIfAborted();
          if (closed) throw new Error('closed');
          effect('mutation'); status = mode === 'defect' || mode === 'lock-recheck' || mode === 'recovered-then-lock' || (mode.startsWith('capture') && mode !== 'capture-pass') ? 'Sent $50' : `Sent $${amount}`;
        },
        fill: async value => { if (id !== 'amount') throw new Error('unsupported'); amount = value; keyboard = true; },
        visible: async () => mode === 'malformed-visibility' ? undefined as unknown as boolean : id === 'receipt' || id === 'status' ? !!status : true,
        text: async () => id === 'receipt' || id === 'status' ? status : amount,
        scroll: async (direction, percent) => { if (id !== 'list') throw new Error('unsupported'); status = `scrolled ${direction} ${percent}`; },
        bounds: async () => { if (id === 'button') return button; if (id === 'list') return list; throw new Error('unsupported'); },
        state: async name => { if (name !== 'enabled') throw new Error('unsupported'); return id === 'send' && !!amount; },
      }];
    },
  };
}
