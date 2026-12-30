import {batchIntentAttachment, DeviceBatch, type DeviceOptions} from './device-batch';
import {test as base, type Locator, type Page, type TestInfo} from '@playwright/test';
import {DeviceDisconnectedError, DeviceReplyError} from './device-protocol';
import {browserTest} from './origins';
import {setTimeout as delay} from 'node:timers/promises';
import {createHash} from 'node:crypto';
import {mkdtemp, rm, writeFile} from 'node:fs/promises';
import {join} from 'node:path';
import {engineIdentity, selectedTarget, targetStepFile, targetVersion} from './protocol';
import {validIOSRuntime, iosRuntimeType, type IOSRuntime} from './ios-runtime';
import type {AgentMilestone} from './ios-agent';
import type {LaunchPart} from './open-timings';
import {validAndroidRuntime, androidRuntimeType, type AndroidRuntime} from './android-runtime';
import {TargetSetupError, targetSetupType, validTargetSetup, targetDiagnosticType, validTargetDiagnostic, failureCaptureLimits, failureCaptureAttachments,
  targetLayerType, validTargetLayer, validTargetLayerEvidence, classifyLayer, layerProbeMs, type TargetSetupRecord, type SetupPhase, type TargetDiagnostic, type TargetLayer, type TargetLayerEvidence} from './target-setup';
export {TargetSetupError, validTargetSetup, validTargetDiagnostic, failureCaptureLimits, failureCaptureAttachments, validTargetLayer, validTargetLayerEvidence, classifyLayer, failureLayers, layerEvidence,
  type TargetSetupRecord, type SetupClassification, type SetupPhase, type TargetDiagnostic, type WindowObservation, type TargetLayer, type TargetLayerEvidence, type FailureLayer} from './target-setup';

export const targetCapabilities = ['open', 'reset', 'test-id', 'tap', 'fill', 'visible', 'text', 'state',
  'back', 'keyboard', 'scroll', 'tap-at', 'bounds', 'viewport', 'terminate', 'activate', 'screen-digest',
  'foreground', 'device-serial', 'fingerprint', 'biometric', 'answer-alert'] as const;
export type ScrollDirection = 'up' | 'down' | 'left' | 'right';
/** Integer device coordinates: physical pixels on Android, points on iOS, CSS pixels in the web viewport. */
export type TargetPoint = {x: number; y: number};
export type TargetRect = TargetPoint & {width: number; height: number};
export type TargetSize = {width: number; height: number};
export type TargetIdentity = {kind: 'web' | 'android-fake' | 'android' | 'ios'; appId: string};
export type TargetContext = {signal: AbortSignal; deadlineMs: number};
/** `invalid`: the control reports a validation error (Android's
 * content-invalid; on the web aria-invalid or failed constraint validation). */
export type TargetState = 'enabled' | 'checked' | 'invalid';
export type TargetForeground = 'app' | 'foreign' | 'none';
/** What a person presents at a biometric prompt: the enrolled face or
 * finger, or one that is not enrolled. */
export type BiometricOutcome = 'match' | 'nomatch';
/** Conditions checked together on one visible control. */
export type ControlState = Readonly<{enabled?: boolean; checked?: boolean}>;
function stateGuard(when: ControlState): ControlState {
  const {enabled, checked} = when ?? {};
  if (!when || typeof when !== 'object' || Object.keys(when).some(k => k !== 'enabled' && k !== 'checked') ||
      (enabled === undefined && checked === undefined) ||
      (enabled !== undefined && typeof enabled !== 'boolean') ||
      (checked !== undefined && typeof checked !== 'boolean')) throw stopped('unsupported_state');
  return {enabled, checked};
}

/** Per-call bound, capped by Go's worker deadline. */
export type TargetOperationOptions = {timeoutMs?: number};
export const validAlertWait = (ms: number) => Number.isSafeInteger(ms) && ms >= 0 && ms <= 10000;
/** Opt-in failure capture: the target display's image as PNG bytes and the
 * native view hierarchy as XML, each optional. Screen content: a driver
 * returns it only when its user opted in. */
export type TargetFailureCapture = {screenshot?: Uint8Array; viewTree?: string};

/** Handles stay in the worker. Drivers must stop pending work on abort/close,
 * honor the context deadline, must not retry mutations, and must never act on
 * an arbitrary first match. */
export interface TargetHandle {
  /** Check visibility and all requested flags on the same control observation. */
  matchesState?(when: ControlState, context: TargetContext): Promise<boolean>;
  /** Recheck the guard in the device command itself, immediately before the single tap. */
  tapWhen?(when: ControlState, context: TargetContext): Promise<void>;
  tap(context: TargetContext): Promise<void>;
  fill(value: string, context: TargetContext): Promise<void>;
  visible(context: TargetContext): Promise<boolean>;
  text(context: TargetContext): Promise<string>;
  state(name: 'enabled' | 'checked', context: TargetContext): Promise<boolean>;
  /** Whether the control reports a validation error. A handle without it
   * fails `toHaveState('invalid', …)` as unsupported_state. */
  invalid?(context: TargetContext): Promise<boolean>;
  /** Whether the control reports exactly this validation error text: the
   * accessibility error of a native field, the error message an element
   * names on the web. The driver compares on its side and answers only
   * true or false; the text it read is never returned. A handle without it
   * fails `toHaveError` as unsupported_state. */
  hasError?(text: string, context: TargetContext): Promise<boolean>;
  /** Press the keyboard's action key in this field, as a user finishing it
   * would: Enter on the web, the input method's done action on Android. A
   * handle without it fails `fill(value, {submit: true})` as
   * unsupported_operation. */
  submit?(context: TargetContext): Promise<void>;
  /** A driver that can check the field and deliver both parts in one
   * device request. Never fall back to a second write on failure. */
  fillAndSubmit?(value: string, context: TargetContext): Promise<void>;
  /** One bounded scroll gesture inside this element; percent of its size. */
  scroll?(direction: ScrollDirection, percent: number, context: TargetContext): Promise<void>;
  bounds?(context: TargetContext): Promise<TargetRect>;
  /** What `text()` returns: the text a user reads in this control. A driver
   * whose `text` already reads that (a native control's text) omits it; the
   * web driver reads a field's current value and an element's visible text,
   * where `text`, kept for toHaveText, reads textContent. */
  readText?(context: TargetContext): Promise<unknown>;
}
export interface NativeElement {
  kind: string; id: string; label: string;
  x: number; y: number; width: number; height: number;
  enabled: boolean; scrollable: boolean; clickable: boolean;
}
export interface TargetDriver extends TargetIdentity {
  /** Only a unique, exact label from the active native alias table. */
  resolveExactLabel?(label: string): string | undefined;
  /** Native driver primitives. Screen data is transient and never included in receipts. */
  /** Explicit system UI operations on disposable simulators/emulators only. */
  keyboardDone?(context: TargetContext): Promise<boolean>;
  browserState?(context: TargetContext): Promise<'app' | 'browser' | 'other'>;
  browserAddress?(context: TargetContext, fixturePackage?: string): Promise<{id: string; value: string} | undefined>;
  focusAddress?(context: TargetContext): Promise<void>;
  notificationVisible?(title: string, context: TargetContext): Promise<boolean>;
  tapNotification?(title: string, context: TargetContext): Promise<void>;
  allowNotifications?(context: TargetContext): Promise<boolean>;
  screenElements?(context: TargetContext): Promise<NativeElement[]>;
  fillOnlyField?(value: string, context: TargetContext, submit?: boolean): Promise<void>;
  touch?(point: TargetPoint, context: TargetContext, to?: TargetPoint): Promise<void>;
  version: typeof targetVersion;
  capabilities: readonly string[];
  open(context: TargetContext): Promise<void>;
  /** Establish clean app data before the first launch, within the open deadline. */
  openClean?(context: TargetContext): Promise<void>;
  reset(context: TargetContext): Promise<void>;
  /** Observe at most two matches; two means ambiguous and must fail. */
  observeTestId(id: string, context: TargetContext): Promise<readonly TargetHandle[]>;
  /** One fresh lookup checking both uniqueness and visibility. False means
   * absent or hidden in a readable window. An unreadable window must throw. */
  observeTestIdVisibility?(id: string, context: TargetContext): Promise<boolean | 'ambiguous'>;
  // Optional operations. A driver without one fails the operation with the
  // stable reason unsupported_operation; it never substitutes another action.
  /** Platform back: Android's Back key, the browser's history. */
  back?(context: TargetContext): Promise<void>;
  /** Software keyboard visibility; an unreadable state throws. Android and iOS. */
  keyboardShown?(context: TargetContext): Promise<boolean>;
  /** Dismiss the keyboard without changing the input method or acting on
   * the app. A keyboard that stays up fails. Android and iOS. */
  hideKeyboard?(context: TargetContext): Promise<void>;
  /** Answer the system alert in front of the app with the named button,
   * once. No alert within the bound, or no such button, fails. iOS only. */
  answerAlert?(button: string, context: TargetContext): Promise<void>;
  /** Native iOS only. A missing dialog is a negative observation. */
  answerAlertIfShown?(button: string, context: TargetContext, waitMs: number): Promise<boolean>;
  /** Native iOS only. Return whether the optional password sheet was declined. */
  declineSavePassword?(context: TargetContext, waitMs?: number): Promise<boolean>;
  /** One touch down/up at device coordinates. */
  tapAt?(point: TargetPoint, context: TargetContext): Promise<void>;
  viewport?(context: TargetContext): Promise<TargetSize>;
  /** Which window has input focus: the app's, another package's (a system
   * dialog, a permission prompt, Settings) or none. Read-only. Android only. */
  foreground?(context: TargetContext): Promise<TargetForeground>;
  /** The serial of the device the open session targets, for spec-side adb
   * commands. Never written to receipts. Android only. */
  deviceSerial?(): string | undefined;
  /** Touch and lift the virtual fingerprint sensor with an enrolled (or
   * deliberately unenrolled) finger. Owned emulators with declared
   * biometrics only. */
  fingerprint?(finger: number, context: TargetContext): Promise<void>;
  /** Present a matching or non-matching biometric at the system prompt:
   * Face ID or Touch ID on an owned Simulator, enrolled finger 1 or
   * unenrolled finger 2 on an owned emulator. Declared biometrics only. */
  biometric?(outcome: BiometricOutcome, context: TargetContext): Promise<void>;
  /** SHA-256 of a screenshot of the target display, computed in memory. The
   * image itself is never returned, written or attached. */
  screenDigest?(context: TargetContext): Promise<string>;
  /** Stop the configured app, keeping its data. Android and native iOS. */
  terminate?(context: TargetContext): Promise<void>;
  /** Bring the configured app to the foreground, launching it if stopped.
   * Native iOS also waits for its first frame. Android and native iOS. */
  activate?(context: TargetContext): Promise<void>;
  close(): Promise<void>;
  runtime?(): AndroidRuntime | IOSRuntime | undefined;
  /** During native startup, the last open phase on failure or interruption. After a
   * successful open, only a declared recovery that restored the baseline. */
  setup?(): TargetSetupRecord | undefined;
  /** Local elapsed milliseconds per phase after native open settles. Excludes teardown. */
  openTimings?(): Readonly<Partial<Record<SetupPhase, number>>>;
  /** Native Android: how the `launch` phase in `openTimings()` was spent:
   * waiting for the emulator's configuration, starting the activity, and
   * confirming a frame drawn after Android's own wait expired. */
  launchTimings?(): Readonly<Partial<Record<LaunchPart, number>>>;
  /** Native iOS: local elapsed milliseconds of each observation inside the
   * `server` phase, from entering that phase. Readable while open runs. A
   * missing one was not observed, which alone does not mean it did not happen. */
  agentTimings?(): Readonly<Partial<Record<AgentMilestone, number>>>;
  /** After a completed assertion failure, while the driver is still open:
   * classify the device state (a locked phone, for example) so the failure
   * reads as inconclusive setup, never as an application defect. It must only
   * read state; it never acts on the device. Its own errors are ignored. */
  recheck?(context: TargetContext, failed: {operation: string}): Promise<TargetSetupRecord | undefined>;
  /** Opt-in: describe a failed operation as bounded metadata, captured before
   * fixture teardown. Read-only; errors are ignored; one record per test. */
  diagnose?(failure: {operation: string; reason: string; elapsedMs: number; point?: TargetPoint}, context: TargetContext): Promise<TargetDiagnostic | undefined>;
  /** After a failed operation, while the driver is still open: probe the
   * layers between the test and the control it addressed (the server, the
   * device agent, the tree, the control by identifier and by position, the
   * app's own tree when declared) and answer with what each probe observed.
   * `control` is the test ID the operation addressed, if any. Read-only and
   * bounded; it never acts on the app and never repeats the operation. The
   * SDK derives the layer from the evidence; errors and answers after the
   * bound are ignored. One record per test. */
  probe?(failure: {operation: string; reason: string; control?: string}, context: TargetContext): Promise<TargetLayerEvidence | undefined>;
  /** Opt-in (the driver's own option decides; without it, answer undefined
   * and read nothing): after a failed test, while the driver is still open,
   * capture the target display and the view hierarchy once. Read-only; an
   * item that fails or exceeds its limit is left out; errors and answers
   * after the bound are ignored and never change the outcome. */
  captureFailure?(context: TargetContext): Promise<TargetFailureCapture | undefined>;
}

const defaultOperationMs = 5_000;
const defaultAssertionMs = 5_000;
const maxOperationMs = 60_000;
// Native devices can take tens of seconds to relaunch, clear app data or
// settle a cold start. Lifecycle operations default to a minute; native
// operations and assertions accept up to three minutes.
const nativeLifecycleMs = 60_000;
const nativeMaxMs = 180_000;
// Cold Simulator boot and installation can take five minutes on hosted Macs.
// Only an explicit open timeout opts in to more time. The attempt still wins.
const iosOpenMs = 300_000;
const iosOpenMaxMs = 600_000;
const maxObservations = 200;
// An operation is aborted and rejected at its deadline. If it is still pending
// after this grace, the session closes its driver to cancel it.
const settleMs = 250;
const stepLocation = {file: targetStepFile, line: 1, column: 1};
/** A test ID that names its control in the step title, and from there in
 * receipts: an identifier, never free text. Other IDs (with spaces, `@` or
 * other characters that could carry data) name no control. */
export const controlPattern = /^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$/;

class TargetStopped extends Error {
  constructor(readonly reason: string, cause?: unknown, detail?: string) {
    super(`9lives target stopped: ${reason}${detail ? ` (${detail})` : ''}`, cause === undefined ? undefined : {cause});
  }
}
const stopped = (reason: string, cause?: unknown, detail?: string) => new TargetStopped(reason, cause, detail);
/** @internal A call the driver refuses before asking the device: it does not
 * have the operation or cannot take the argument. The reason reaches the
 * receipt as it is, and no layer is probed: a healthy screen would otherwise
 * make the spec's own mistake read as the app's. */
export const refused = (reason: 'unsupported_operation' | 'unsupported_state' | 'invalid_value'): Error => stopped(reason);
const recheckMs = 5_000;
const probedReasons = ['operation_failed', 'assertion_failed', 'missing_test_id', 'ambiguous_test_id', 'invalid_property', 'operation_timeout'];
// A closed metadata record; the reporter forwards it as one target_setup frame.
const attachSetup = (record: TargetSetupRecord) => base.info().attach('9l.target-setup', {body: Buffer.from(JSON.stringify(record)), contentType: targetSetupType});
const attachDiagnostic = (record: TargetDiagnostic) => base.info().attach('9l.target-diagnostic', {body: Buffer.from(JSON.stringify(record)), contentType: targetDiagnosticType});
const attachLayer = (record: TargetLayer) => base.info().attach('9l.target-layer', {body: Buffer.from(JSON.stringify(record)), contentType: targetLayerType});
const boundedText = (value: unknown, max: number): value is string => typeof value === 'string' && Buffer.byteLength(value) <= max;
const pngSignature = Buffer.from('\x89PNG\r\n\x1a\n', 'latin1');
const validScreenshot = (value: unknown): value is Uint8Array => value instanceof Uint8Array && value.length > pngSignature.length &&
  value.length <= failureCaptureLimits.screenshotBytes && Buffer.from(value.buffer, value.byteOffset, pngSignature.length).equals(pngSignature);
// Markup, not arbitrary text: it starts with a tag and holds no NUL.
const validViewTree = (value: unknown): value is string => boundedText(value, failureCaptureLimits.viewTreeBytes) && /^\s*</.test(value) && !value.includes('\u0000');

type FailureCaptureInfo = Pick<TestInfo, 'status' | 'expectedStatus' | 'timeout' | 'outputPath' | 'attach'>;
// Set by TargetApp's static block; module-private, so only the fixture runs it.
let idle: (app: TargetApp) => boolean;
let captureFailureOf: (app: TargetApp, info: FailureCaptureInfo) => Promise<void>;
/** Set by the engine per attempt: "1" when it keeps a failure capture. */
const failureCaptureKeptEnv = 'NINELIVES_FAILURE_CAPTURE_KEPT';

// The versioned capability list describes the protocol, not the methods
// implemented by a particular driver. Keep public spellings at this boundary.
const operationMethods = {
  open: 'open', openClean: 'openClean', reset: 'reset', getByTestId: 'observeTestId',
  resolveExactLabel: 'resolveExactLabel', back: 'back', toHaveKeyboard: 'keyboardShown', hideKeyboard: 'hideKeyboard',
  tapAt: 'tapAt', viewport: 'viewport', screenDigest: 'screenDigest',
  terminate: 'terminate', activate: 'activate', foreground: 'foreground',
  fingerprint: 'fingerprint', biometric: 'biometric', deviceSerial: 'deviceSerial',
  answerAlert: 'answerAlert', answerAlertIfShown: 'answerAlertIfShown', declineSavePassword: 'declineSavePassword',
} as const satisfies Record<string, keyof TargetDriver>;
/** App operations. openClean denotes open({clean: true}). Handle-specific actions depend on the matched element. */
export type TargetOperation = keyof typeof operationMethods;
type DriverOperation = typeof operationMethods[TargetOperation];

/** Deterministic shared operations; browser/device handles stay in the worker. */
export class TargetApp {
  private controller = new AbortController();
  private timer: NodeJS.Timeout;
  private busy = false;
  private reason = 'canceled';
  private closing?: Promise<void>;
  private diagnosed = false;
  private probed = false;
  private captured = false;
  private externalAbort = () => this.stop('canceled');

  constructor(private driver: TargetDriver, expected: TargetIdentity, private options: {deadlineMs: number; signal?: AbortSignal}) {
    if (driver.version !== targetVersion || driver.kind !== expected.kind || driver.appId !== expected.appId ||
        driver.capabilities.length !== targetCapabilities.length || driver.capabilities.some((cap, index) => cap !== targetCapabilities[index])) {
      throw stopped('unsupported_driver_contract');
    }
    if (!Number.isSafeInteger(options.deadlineMs)) throw stopped('invalid_deadline');
    this.timer = setTimeout(() => this.stop('deadline'), Math.max(0, Math.min(2 ** 31 - 1, options.deadlineMs - Date.now())));
    options.signal?.addEventListener('abort', this.externalAbort, {once: true});
    if (options.signal?.aborted || options.deadlineMs <= Date.now()) this.stop(options.signal?.aborted ? 'canceled' : 'deadline');
  }

  /** Stop the session permanently. Releasing closes the owned driver now, which
   * also cancels transports without AbortSignal support (notably Playwright
   * actions). A settled failure keeps the driver until teardown, so Playwright
   * can still capture failure artifacts. */
  private stop(reason: string, release = true) {
    if (!this.controller.signal.aborted) {
      this.reason = reason;
      this.controller.abort();
    }
    if (release) this.release();
  }

  private release() {
    if (this.closing) return;
    this.closing = Promise.resolve().then(() => this.driver.close());
    void this.closing.catch(() => {});
  }

  async close() {
    clearTimeout(this.timer);
    this.options.signal?.removeEventListener('abort', this.externalAbort);
    this.stop('closed');
    try { await this.closing; } catch { throw stopped('cleanup_failed'); }
  }

  /** Permanently stop this session, including a pending mutation. */
  cancel() { this.stop('canceled'); }

  private openSetup(operation: string): TargetSetupRecord | undefined {
    if (operation !== 'open' || (this.driver.kind !== 'ios' && this.driver.kind !== 'android')) return;
    try {
      const setup = this.driver.setup?.();
      if (validTargetSetup(setup) && setup.classification === 'unknown' && setup.phase) return {...setup};
    } catch { /* a missing diagnostic must not mask the original failure */ }
  }

  /** Opt-in failure diagnostics: ask the driver once per test, while it is
   * still open, and attach only a validated record. Never changes the outcome. */
  private async diagnose(operation: string, reason: string, elapsedMs: number, point?: TargetPoint) {
    // A released driver (an Android deadline or cancellation) still answers
    // with what it knows; the driver decides what it can read.
    if (this.diagnosed || !this.driver.diagnose) return;
    this.diagnosed = true;
    // Bounded like the recheck: a hook still running at the bound is
    // abandoned and its late record discarded, so the failure reports on time.
    const bound = Math.min(this.options.deadlineMs, Date.now() + recheckMs);
    const signal = AbortSignal.timeout(Math.max(1, bound - Date.now()));
    const late = Symbol('late');
    let record: TargetDiagnostic | typeof late | undefined;
    try {
      record = await Promise.race([
        this.driver.diagnose({operation, reason, elapsedMs, ...(point ? {point} : {})}, {signal, deadlineMs: bound}),
        new Promise<typeof late>(resolve => signal.addEventListener('abort', () => resolve(late), {once: true})),
      ]);
    } catch { record = undefined; }
    if (record === late) return;
    if (record !== undefined && validTargetDiagnostic(record)) await attachDiagnostic(record);
  }

  /** Which layer failed: ask a native driver once per test, after the
   * operation that failed and while the driver is still open, for what its
   * probes observe, and attach the classified record. A released driver (the
   * attempt's deadline or a cancellation closed it) has no session left to
   * probe; an operation that ran out of its own time is probed before its
   * driver is released. Never changes the outcome. */
  private async probeLayer(operation: string, reason: string, control?: string, error?: unknown) {
    // Only a failure the device can explain: a call the fixture refused for
    // its own arguments, or an operation the driver does not have, is the
    // spec's and needs no probe.
    if (!probedReasons.includes(reason)) return;
    // A state answer that is not a boolean is the driver's own fault. The
    // screen cannot explain it, and a healthy one would blame the app.
    if (operation === 'assert-state' && reason === 'invalid_property') return;
    if (this.probed || this.closing || this.driver.kind === 'web' || typeof this.driver.probe !== 'function') return;
    this.probed = true;
    const started = Date.now(), bound = Math.min(this.options.deadlineMs, started + layerProbeMs);
    if (bound - started < 1) return;
    const signal = AbortSignal.timeout(bound - started);
    const late = Symbol('late');
    let evidence: unknown;
    try {
      evidence = await Promise.race([
        this.driver.probe({operation, reason, ...(control !== undefined && controlPattern.test(control) ? {control} : {})}, {signal, deadlineMs: bound}),
        new Promise<typeof late>(resolve => signal.addEventListener('abort', () => resolve(late), {once: true})),
      ]);
    } catch { return; }
    const finished = Date.now();
    if (evidence === late || signal.aborted || finished >= bound || this.closing || !validTargetLayerEvidence(evidence)) return;
    // Keep the agent's own closed code for a refused Android fill, never its
    // error object. A transport failure or a missing control has none.
    const agentCode = this.driver.kind === 'android' && operation === 'fill' && reason === 'operation_failed' &&
      evidence.command === 'failed' && error instanceof DeviceReplyError ? error.code : undefined;
    const record: TargetLayer = {operation, reason, layer: classifyLayer(evidence), probeMs: Math.max(0, finished - started), ...evidence,
      ...(agentCode === undefined ? {} : {agentCode})};
    if (validTargetLayer(record)) await attachLayer(record);
  }

  // Only the target fixture can reach this, through captureFailureOf below:
  // a spec cannot call it early, out of turn or twice. Once the test body
  // has ended and before the driver closes, a test that failed (status
  // `failed` or `timedOut`) on a driver that opted in, in an attempt whose
  // engine keeps the capture, attaches one PNG of the target display and one
  // view-tree XML, each validated against failureCaptureLimits, as
  // Playwright file attachments. A released driver (a deadline or
  // cancellation closed it), an operation still pending, a hook that fails,
  // answers late or returns anything out of bounds attaches nothing. It
  // never throws and never changes the outcome.
  async #attachFailureCapture(info: FailureCaptureInfo) {
    try {
      // Native targets only: the web has Playwright's own failure screenshots.
      if (this.captured || this.driver.kind === 'web' || typeof this.driver.captureFailure !== 'function') return;
      this.captured = true;
      if ((info.status !== 'failed' && info.status !== 'timedOut') || info.expectedStatus !== 'passed' || this.closing || this.busy) return;
      // Go says whether this attempt keeps it (--failure-details
      // --keep-attachments); a capture that would only be deleted is not taken.
      if (process.env[failureCaptureKeptEnv] !== '1') return;
      // Teardown has its own Playwright time slot, shared with close and any
      // afterEach hook: the capture takes at most half of the test's timeout.
      const share = info.timeout > 0 ? Math.floor(info.timeout / 2) : failureCaptureLimits.ms;
      const bound = Math.min(this.options.deadlineMs, Date.now() + Math.min(failureCaptureLimits.ms, share));
      if (bound - Date.now() < 1) return;
      const signal = AbortSignal.timeout(Math.max(1, bound - Date.now()));
      // A hook that ignores its signal is abandoned shortly after the bound.
      const abandon = AbortSignal.timeout(Math.max(1, bound - Date.now()) + settleMs);
      const late = Symbol('late');
      const capture: unknown = await Promise.race([
        this.driver.captureFailure({signal, deadlineMs: bound}),
        new Promise<typeof late>(resolve => abandon.addEventListener('abort', () => resolve(late), {once: true})),
      ]);
      if (capture === late || !capture || typeof capture !== 'object') return;
      const {screenshot, viewTree} = capture as Record<string, unknown>;
      const items: {name: string; contentType: string; file: string; body: Buffer}[] = [];
      if (validScreenshot(screenshot)) items.push({...failureCaptureAttachments.screenshot, body: Buffer.from(screenshot)});
      if (validViewTree(viewTree)) items.push({...failureCaptureAttachments.viewTree, body: Buffer.from(viewTree, 'utf8')});
      if (items.length === 0) return;
      // Attached by path, so Playwright copies each into its own output, where
      // 9l can retain it; the staging copy is removed.
      let staging: string | undefined;
      try {
        staging = await mkdtemp(join(info.outputPath(), '.9l-failure-capture-'));
        for (const item of items) {
          const path = join(staging, item.file);
          await writeFile(path, item.body, {mode: 0o600});
          await info.attach(item.name, {path, contentType: item.contentType});
        }
      } finally {
        if (staging) await rm(staging, {recursive: true, force: true}).catch(() => {});
      }
    } catch { /* what was attached stays; the rest is skipped */ }
  }

  static {
    idle = app => !app.busy && !app.controller.signal.aborted;
    captureFailureOf = (app, info) => app.#attachFailureCapture(info);
  }

  private get maxMs() { return (this.driver.kind === 'android' || this.driver.kind === 'ios') ? nativeMaxMs : maxOperationMs; }
  private get openDefaultMs() {
    if (this.driver.kind === 'ios') return iosOpenMs;
    return this.driver.kind === 'android' ? nativeMaxMs : defaultOperationMs;
  }

  /** The stop reason for a bound that ran out: operation_timeout for the
   * call's own bound, deadline for the attempt's (Go's worker deadline). */
  private boundReason(deadlineMs: number) { return deadlineMs < this.options.deadlineMs ? 'operation_timeout' : 'deadline'; }

  private async perform<T>(operation: string, body: (context: TargetContext) => Promise<T>, timeoutMs = defaultOperationMs, maxTimeoutMs = this.maxMs, deadlineReason = () => 'operation_timeout', point?: TargetPoint, control?: string): Promise<T> {
    // The SDK location marks this as a typed target step for the reporter;
    // an identifier-shaped test ID after the operation names its control.
    const named = control !== undefined && controlPattern.test(control) ? ` ${control}` : '';
    return base.step(`9l target ${operation}${named}`, async () => {
      if (this.controller.signal.aborted) throw stopped(this.reason);
      if (this.busy) { this.stop('concurrent_operation'); throw stopped(this.reason); }
      if (!Number.isSafeInteger(timeoutMs) || timeoutMs < 1 || timeoutMs > maxTimeoutMs) {
        // The accepted range is named locally; only the reason crosses the bridge.
        this.stop('invalid_timeout', false); throw stopped(this.reason, undefined, `accepted 1-${maxTimeoutMs} ms`);
      }
      this.busy = true;
      const deadlineMs = Math.min(this.options.deadlineMs, Date.now() + timeoutMs);
      const startedAt = Date.now();
      const signal = this.controller.signal;
      const work = Promise.resolve().then(() => { signal.throwIfAborted(); return body({signal, deadlineMs}); });
      let settled = false;
      void work.then(() => { settled = true; }, () => { settled = true; });
      // Abort and reject at the deadline: a late result never succeeds. The
      // native close stops native work; web retains its artifact-preservation grace.
      // A native operation that ran out of its own time, not the attempt's,
      // keeps its driver for the layer probe: an app that stopped running
      // ends as a timeout, and only a live driver can say so. The catch
      // below probes and then releases it.
      let held = false;
      const expire = () => {
        this.stop(deadlineMs < this.options.deadlineMs ? deadlineReason() : 'deadline', false);
        if (this.driver.kind === 'android' || this.driver.kind === 'ios') {
          // A completed mismatch or missing control can reach this timer
          // too. Keep the same probe as on a normal polling exit.
          held = probedReasons.includes(this.reason) &&
            !this.closing && !this.probed && typeof this.driver.probe === 'function';
          if (!held) this.release();
        } else setTimeout(() => { if (!settled) this.release(); }, settleMs);
      };
      const timer = setTimeout(expire, Math.max(0, deadlineMs - Date.now()));
      let interruptedSetup: TargetSetupRecord | undefined;
      let abort: () => void = () => {};
      try {
        const result = await Promise.race([
          work,
          new Promise<never>((_, reject) => {
            abort = () => {
              reject(stopped(this.reason));
              // Both timers abort here, before teardown can clear the phase.
              if (this.reason === 'operation_timeout' || this.reason === 'deadline') interruptedSetup = this.openSetup(operation);
            };
            signal.addEventListener('abort', abort, {once: true});
            if (signal.aborted) abort();
          }),
        ]);
        // A driver completion can run before an overdue timer. Enforce the
        // bound here too, so late success or transport failure cannot win.
        if (!signal.aborted && Date.now() >= deadlineMs) expire();
        if (signal.aborted) throw stopped(this.reason);
        return result;
      } catch (error) {
        // Keep the first reason (deadline, cancellation, a missing control...)
        // and the local cause. Neither crosses the engine bridge.
        // The request's timer has the same deadline as ours and can fire
        // first, a tick before the clock reaches it. That is this bound, not
        // a lost agent. A request that had an earlier limit is not.
        const expired = error instanceof DeviceDisconnectedError && error.expiredDeadlineMs === deadlineMs;
        if (!signal.aborted && (expired || Date.now() >= deadlineMs)) expire();
        // The operation is over: its timer must not fire while diagnostics
        // or a recheck run, or it would release the driver under them.
        clearTimeout(timer);
        const elapsedMs = Math.max(0, Date.now() - startedAt);
        if (signal.aborted) {
          if (held) {
            held = false;
            // The aborted call ends a moment after the abort; the driver
            // must see it end before it is asked how its last command ended.
            await Promise.race([work.then(() => {}, () => {}), new Promise(resolve => setTimeout(resolve, 250))]);
            try { await this.probeLayer(operation, this.reason, control); } finally { this.release(); }
          }
          if (interruptedSetup) await attachSetup(interruptedSetup);
          // The driver may already be released (an Android deadline closes
          // it); the driver answers with what it still knows, or nothing.
          await this.diagnose(operation, this.reason, elapsedMs, point);
          throw error instanceof TargetStopped ? error : stopped(this.reason, error);
        }
        if (error instanceof TargetSetupError) {
          // The driver classified the device/app state before the operation
          // could establish anything about the application.
          this.stop(`setup_${error.record.classification}`, false);
          await attachSetup(error.record);
          throw stopped(this.reason, error);
        }
        this.stop(error instanceof TargetStopped ? error.reason : 'operation_failed', false);
        if (this.reason === 'operation_failed' && this.driver.kind === 'android') {
          const setup = this.openSetup(operation);
          if (setup) await attachSetup(setup);
        }
        // A gesture diagnostic reads the viewport and changes the driver's
        // last command. Collect the failed operation's evidence first.
        await this.probeLayer(operation, this.reason, control, error);
        await this.diagnose(operation, this.reason, elapsedMs, point);
        throw error instanceof TargetStopped ? error : stopped(this.reason, error);
      } finally {
        clearTimeout(timer);
        signal.removeEventListener('abort', abort);
        this.busy = false;
      }
    }, {location: stepLocation});
  }

  /** Request a clean first launch. Unsupported drivers fail before starting a session. */
  open({clean, timeoutMs}: TargetOperationOptions & {clean?: boolean} = {}) { return this.perform('open', async context => {
    if (clean !== undefined && typeof clean !== 'boolean') throw stopped('invalid_value');
    if (clean) await this.optional('openClean')(context);
    else await this.driver.open(context);
    if (this.driver.kind === 'android') {
      const runtime = this.driver.runtime?.();
      if (!validAndroidRuntime(runtime)) throw stopped('missing_android_runtime');
      await base.info().attach('9l.android-runtime', {body: Buffer.from(JSON.stringify(runtime)), contentType: androidRuntimeType});
    }
    if (this.driver.kind === 'ios') {
      const runtime = this.driver.runtime?.();
      if (!validIOSRuntime(runtime)) throw stopped('missing_ios_runtime');
      await base.info().attach('9l.ios-runtime', {body: Buffer.from(JSON.stringify(runtime)), contentType: iosRuntimeType});
    }
    const recovered = this.driver.setup?.();
    if (recovered !== undefined) {
      if (!validTargetSetup(recovered) || !recovered.recovery?.restored) throw stopped('invalid_setup_record');
      await attachSetup(recovered);
    }
  }, timeoutMs === undefined ? this.openDefaultMs : timeoutMs,
    this.driver.kind === 'ios' ? iosOpenMaxMs : this.maxMs); }
  // Defaults apply only to an omitted timeout; any other non-integer,
  // including null, stops as invalid_timeout.
  reset(options: TargetOperationOptions = {}) { return this.perform('reset', context => this.driver.reset(context), options.timeoutMs === undefined ? this.lifecycleMs : options.timeoutMs); }
  private get lifecycleMs() { return (this.driver.kind === 'android' || this.driver.kind === 'ios') ? nativeLifecycleMs : defaultOperationMs; }

  /** Poll a check until it holds or the next read could overrun the bound.
   * Held, or not held after at least one completed observation (with the
   * last failed read, if any); failed reads alone throw their own error, and
   * a bound reached before any completed read is a deadline. Ambiguity,
   * invalid input and cancellation are never transient. */
  private async poll(context: TargetContext, attempt: (context: TargetContext) => Promise<boolean>, timeoutMs: number,
      observations = maxObservations, falseSeen = () => {}, mode: 'assertion' | 'lookup' | 'visibility' = 'assertion'): Promise<{held: boolean; last?: unknown}> {
    const interval = Math.max(25, Math.ceil(timeoutMs / maxObservations));
    // Even an instant negative read can leave the next timer racing the
    // operation timeout. Leave up to 25 ms for a lookup or query to return.
    // Native assertions need more room since an abort closes the stream.
    const native = this.driver.kind === 'android' || this.driver.kind === 'ios';
    const margin = mode !== 'assertion' ? 25 : native ? 250 : 0;
    let last: unknown, slowest = 0, observedFalse = false;
    for (let poll = 0; poll < observations; poll++) {
      context.signal.throwIfAborted();
      const started = Date.now();
      try {
        if (await attempt(context)) return {held: true};
        observedFalse = true; falseSeen();
      } catch (error) {
        // A query answers only from reads that completed: any failed read
        // (a lost transport, a driver-level ambiguity) ends it.
        if (mode !== 'assertion' || error instanceof TargetStopped || context.signal.aborted) throw error;
        last = error;
        // Do not spend the remaining assertion budget polling a dead agent.
        // Preserve any completed mismatch through the normal exit below.
        if (error instanceof DeviceDisconnectedError) break;
      }
      slowest = Math.max(slowest, Date.now() - started);
      // An immediate read error also needs time to propagate. Starting a
      // final retry with no headroom can turn a series of rejected reads
      // into a timer failure. A genuinely stalled read still times out.
      const reserve = Math.min(observedFalse ? margin : 25, timeoutMs / 10);
      if (poll + 1 >= observations || Date.now() + interval + Math.max(reserve, slowest * 1.5) >= context.deadlineMs) break;
      await delay(interval, undefined, {signal: context.signal});
      if (reserve && Date.now() + reserve >= context.deadlineMs) break;
    }
    if (observedFalse) return {held: false, last};
    // Failed reads alone establish nothing. Keep their operation failure
    // distinct from an executed false comparison.
    if (last !== undefined) throw last;
    throw stopped(this.boundReason(context.deadlineMs));
  }

  /** Poll a check to its bound. A completed false observation is an assertion
   * failure even if a later read stalls; a bound reached before any completed
   * check is a deadline; failed reads alone keep their own operation error.
   * `refusal` gives the agent's refusal when the last read ended in one and
   * nothing was compared: the state is unsupported, not different.
   * After a completed failure, the driver may reclassify the device state. */
  private async assertLoop(operation: string, attempt: (context: TargetContext) => Promise<boolean>, timeoutMs = defaultAssertionMs, control?: string, observations = maxObservations, refusal: () => unknown = () => undefined) {
    let observedFalse = false;
    try {
      return await this.perform(operation, async context => {
        const unsupported = () => refusal() === undefined ? undefined : stopped('unsupported_state', refusal());
        let result;
        try { result = await this.poll(context, attempt, timeoutMs, observations, () => { observedFalse = true; }); }
        catch (error) { throw (error === refusal() ? unsupported() : undefined) ?? error; }
        if (!result.held) throw unsupported() ?? stopped('assertion_failed', result.last);
      }, timeoutMs, this.maxMs, () => observedFalse ? 'assertion_failed' : 'operation_timeout', undefined, control);
    } catch (error) {
      // A completed mismatch on a device the driver can still read: ask it
      // whether the device became unavailable (locked, screen off) during
      // the readiness poll. A positive answer reclassifies the failure as
      // setup; the assertion step stays failed and the test still fails.
      if (!(error instanceof TargetStopped) || error.reason !== 'assertion_failed' || !this.driver.recheck || this.closing) throw error;
      // The hook gets a bounded signal; a stalled hook cannot keep the
      // assertion pending, and a result after the bound, cancellation or
      // close is discarded so it never rewrites the recorded failure.
      const bound = Math.min(this.options.deadlineMs, Date.now() + recheckMs);
      const signal = AbortSignal.timeout(Math.max(1, bound - Date.now()));
      let record: TargetSetupRecord | undefined;
      try {
        record = await Promise.race([
          this.driver.recheck({signal, deadlineMs: bound}, {operation}),
          new Promise<undefined>(resolve => signal.addEventListener('abort', () => resolve(undefined), {once: true})),
        ]);
      } catch { record = undefined; }
      if (record === undefined || signal.aborted || this.closing) throw error;
      if (!validTargetSetup(record) || record.stage !== 'recheck' || record.recovery) throw error;
      this.reason = `setup_${record.classification}`;
      await attachSetup(record);
      throw stopped(this.reason, error);
    }
  }

  /** Local driver support. Check after open for negotiated methods. Never runs a step. */
  supports(operation: TargetOperation): boolean {
    return typeof operation === 'string' && Object.hasOwn(operationMethods, operation) &&
      typeof this.driver[operationMethods[operation]] === 'function';
  }

  private optional<K extends DriverOperation>(name: K): NonNullable<TargetDriver[K]> {
    const method = this.driver[name];
    if (typeof method !== 'function') throw stopped('unsupported_operation');
    return method.bind(this.driver) as NonNullable<TargetDriver[K]>;
  }

  /** Platform back: Android's Back key, the browser's history. */
  back(options: TargetOperationOptions = {}) { return this.perform('back', context => this.optional('back')(context), options.timeoutMs); }
  /** Dismiss the software keyboard, keeping the selected input method. On
   * iOS only where the keyboard can close without a control of the app (an
   * iPad hide key); an iPhone keyboard that stays up fails. */
  hideKeyboard(options: TargetOperationOptions = {}) { return this.perform('hide-keyboard', context => this.optional('hideKeyboard')(context), options.timeoutMs); }
  /** Answer the system alert in front of the app, such as a permission
   * request or a save-password sheet, with the button named exactly as
   * shown (`'Allow'`, `'Not Now'`). Waits within the bound for an alert,
   * taps that button once and waits for the alert to close; never another
   * button and never an alert the test did not ask for. iOS only; elsewhere
   * unsupported_operation. Recorded as an executed action; the button text
   * is not recorded. */
  answerAlert(button: string, options: TargetOperationOptions = {}) {
    return this.perform('answer-alert', async context => {
      if (typeof button !== 'string' || !button || button.length > 64 || /[\u0000-\u001f]/.test(button)) throw stopped('invalid_value');
      await this.optional('answerAlert')(button, context);
    }, options.timeoutMs);
  }
  /** Native iOS only. Check once by default. A present dialog must have
   * the requested button and dismiss successfully, even in optional mode. */
  answerAlertIfShown(button: string, options: TargetOperationOptions & {waitMs?: number} = {}) {
    return this.perform('answer-alert', async context => {
      const {waitMs = 0} = options;
      if (typeof button !== 'string' || !button || button.length > 64 || /[\u0000-\u001f]/.test(button) ||
          !validAlertWait(waitMs)) throw stopped('invalid_value');
      return this.optional('answerAlertIfShown')(button, context, waitMs);
    }, options.timeoutMs === undefined ? 15000 : options.timeoutMs);
  }
  /** Native iOS only. Look for an English Save Password prompt for four
   * seconds by default. Return true after a verified dismissal, false when absent. */
  declineSavePassword(options: TargetOperationOptions & {waitMs?: number} = {}) {
    return this.perform('answer-alert', async context => {
      const {waitMs} = options;
      if (waitMs !== undefined && !validAlertWait(waitMs)) throw stopped('invalid_value');
      return this.optional('declineSavePassword')(context, waitMs);
    }, options.timeoutMs === undefined ? 15000 : options.timeoutMs);
  }
  /** Assert the software keyboard is shown or hidden. Android and iOS. */
  toHaveKeyboard(visible: boolean, timeoutMs?: number) {
    if (typeof visible !== 'boolean') return this.assertLoop('assert-keyboard', async () => { throw stopped('invalid_value'); }, timeoutMs);
    return this.assertLoop('assert-keyboard', async context => await this.optional('keyboardShown')(context) === visible, timeoutMs);
  }
  /** One touch down/up at device coordinates, for example outside a pane.
   * Coordinates are integers inside the viewport, checked against the
   * driver's viewport when it reports one; nothing is retried. */
  tapAt(point: TargetPoint, options: TargetOperationOptions = {}) {
    return this.perform('tap-at', async context => {
      if (!validPoint(point)) throw stopped('invalid_point');
      if (typeof this.driver.viewport === 'function') {
        const size = await this.driver.viewport(context);
        if (!validSize(size)) throw stopped('invalid_property');
        if (point.x >= size.width || point.y >= size.height) throw stopped('invalid_point');
      }
      await this.optional('tapAt')({x: point.x, y: point.y}, context);
    }, options.timeoutMs, this.maxMs, () => 'operation_timeout', validPoint(point) ? {x: point.x, y: point.y} : undefined);
  }
  viewport(options: TargetOperationOptions = {}) {
    return this.perform('viewport', async context => {
      const size = await this.optional('viewport')(context);
      if (!validSize(size)) throw stopped('invalid_property');
      return {width: size.width, height: size.height};
    }, options.timeoutMs);
  }
  /** A digest of the active display's current image, for settling checks
   * (equal samples do not prove readiness). The image is never retained. */
  screenDigest(options: TargetOperationOptions = {}) {
    return this.perform('screen-digest', async context => {
      const digest = await this.optional('screenDigest')(context);
      if (typeof digest !== 'string' || !/^[a-f0-9]{64}$/.test(digest)) throw stopped('invalid_property');
      return digest;
    }, options.timeoutMs);
  }
  /** Stop the configured app without clearing its data. Android and native iOS. */
  terminate(options: TargetOperationOptions = {}) { return this.perform('terminate', context => this.optional('terminate')(context), options.timeoutMs === undefined ? this.lifecycleMs : options.timeoutMs); }
  /** Bring the configured app back to the foreground. Android and native
   * iOS, where it also waits for the first frame. Assert the expected screen
   * afterwards: the foreground alone proves nothing about it. */
  activate(options: TargetOperationOptions = {}) { return this.perform('activate', context => this.optional('activate')(context), options.timeoutMs === undefined ? this.lifecycleMs : options.timeoutMs); }

  /** Which window has input focus: the app's, another package's (a system
   * dialog, permission prompt or Settings) or none. Read-only; package
   * scoping of every action is unchanged. Recorded as an executed action,
   * never an assertion. Android only. */
  foreground(options: TargetOperationOptions = {}) {
    return this.perform('foreground', async context => {
      const value: unknown = await this.optional('foreground')(context);
      if (value !== 'app' && value !== 'foreign' && value !== 'none') throw stopped('invalid_property');
      return value as TargetForeground;
    }, options.timeoutMs);
  }

  /** Touch the emulator's fingerprint sensor with finger 1-10, as a person
   * would at a biometric prompt. Only an owned emulator whose driver
   * declares biometrics has a sensor to touch; elsewhere this fails as
   * unsupported_operation before touching the device. Recorded as an
   * executed action: a biometric sign-in still needs an assertion. */
  fingerprint(finger: number, options: TargetOperationOptions = {}) {
    return this.perform('fingerprint', async context => {
      if (!Number.isInteger(finger) || finger < 1 || finger > 10) throw stopped('invalid_value');
      await this.optional('fingerprint')(finger, context);
    }, options.timeoutMs);
  }

  /** Present the enrolled face or finger (`match`), or one that is not
   * enrolled (`nomatch`), at the system's biometric prompt, as a person
   * would. Face ID or Touch ID on an owned iOS Simulator and finger 1 or 2
   * on an owned Android emulator, where the driver declares biometrics;
   * elsewhere this fails as unsupported_operation before touching the
   * device. Call it once the prompt is on screen. Recorded as an executed
   * action, never an assertion: the sign-in it leads to still needs one. */
  biometric(outcome: BiometricOutcome, options: TargetOperationOptions = {}) {
    return this.perform('biometric', async context => {
      if (outcome !== 'match' && outcome !== 'nomatch') throw stopped('invalid_value');
      await this.optional('biometric')(outcome, context);
    }, options.timeoutMs);
  }

  /** The serial of the device the open session targets, for adb commands a
   * spec issues itself; those are outside the driver's cleanup and evidence.
   * Not a device operation and never recorded. Android only. */
  deviceSerial() {
    if (this.controller.signal.aborted) throw stopped(this.reason);
    if (typeof this.driver.deviceSerial !== 'function') throw stopped('unsupported_operation');
    const serial: unknown = this.driver.deviceSerial();
    if (typeof serial !== 'string' || !/^[a-zA-Z0-9_.:-]{1,128}$/.test(serial)) throw stopped('session_unavailable');
    return serial;
  }

  /** Local lookup only. Never interpret an unknown label as an identifier. */
  resolveExactLabel(label: string): string | undefined {
    return this.driver.resolveExactLabel?.(label);
  }

  getByTestId(id: string) {
    const validateId = () => {
      if (!boundedText(id, 128) || !id || /[\x00-\x1f]/.test(id)) throw stopped('invalid_test_id');
    };
    const observe = async (context: TargetContext) => {
      validateId();
      const matches = await this.driver.observeTestId(id, context);
      context.signal.throwIfAborted();
      if (!Array.isArray(matches) || matches.length > 1) throw stopped('ambiguous_test_id');
      // Only an empty observation is absence; a reported match without a
      // handle (null, undefined, a hole) is malformed lookup evidence.
      if (matches.length === 1 && (!(0 in matches) || typeof matches[0] !== 'object' || matches[0] === null)) throw stopped('invalid_property');
      return matches[0];
    };
    const observeVisibility = async (context: TargetContext) => {
      if (!this.driver.observeTestIdVisibility) {
        const handle = await observe(context);
        return handle ? visibility(handle, context) : false;
      }
      validateId();
      const result: unknown = await this.driver.observeTestIdVisibility(id, context);
      context.signal.throwIfAborted();
      if (result === 'ambiguous') throw stopped('ambiguous_test_id');
      if (typeof result !== 'boolean') throw stopped('invalid_property');
      return result;
    };
    // An action waits, within its own bound, for its control to appear (a
    // screen still loading after a navigating tap), as Playwright's web
    // actions do, then acts once. Only the read-only lookup repeats; the
    // action itself is never retried. Ambiguity, invalid input and failed
    // lookups end the wait at once; a control still absent before the bound
    // is missing_test_id, unless Go's worker deadline cut the wait short:
    // that is `deadline`, as for a query, since the wait never ran its course.
    const step = <T>(operation: string,
        body: (context: TargetContext, required: (state?: 'visible') => Promise<TargetHandle>) => Promise<T>, timeoutMs?: number) => {
      // Only a completed negative lookup can explain a timeout between
      // reads. A pending read or the action itself still has its own timeout.
      let waitingForControl = false;
      return this.perform(operation, async context => {
        const checkBound = () => {
          context.signal.throwIfAborted();
          if (Date.now() >= context.deadlineMs) throw stopped(this.boundReason(context.deadlineMs));
        };
        const required = async (state?: 'visible') => {
          let found: TargetHandle | undefined;
          const result = await this.poll(context, async () => {
            waitingForControl = false;
            found = await observe(context);
            checkBound();
            if (!found || state !== 'visible') return found !== undefined;
            const shown = await visibility(found, context);
            checkBound();
            return shown;
          }, Math.max(1, context.deadlineMs - Date.now()), maxObservations, () => { waitingForControl = true; }, 'lookup');
          if (!result.held || !found) throw stopped(context.deadlineMs >= this.options.deadlineMs ? 'deadline' : 'missing_test_id');
          checkBound();
          return found;
        };
        return body(context, required);
      }, timeoutMs, undefined, () => waitingForControl ? 'missing_test_id' : 'operation_timeout', undefined, id);
    };
    const assertion = (operation: string, check: (handle: TargetHandle, context: TargetContext) => Promise<boolean>,
        timeoutMs?: number, {poll = true}: {poll?: boolean} = {}) =>
      this.assertLoop(operation, async context => {
        const handle = await observe(context);
        return handle ? check(handle, context) : false;
      }, timeoutMs, id, poll === false ? 1 : maxObservations);
    return {
      tap: (options: TargetOperationOptions & {when?: ControlState} = {}) => {
        const when = options.when === undefined ? undefined : stateGuard(options.when);
        return step('tap', async (context, required) => {
          const handle = await required();
          if (!when) return handle.tap(context);
          if (when.enabled === false || !handle.tapWhen) throw stopped('unsupported_operation');
          await handle.tapWhen(when, context);
        }, options.timeoutMs);
      },
      toMatchState: (conditions: ControlState, timeoutMs?: number) => {
        const when = stateGuard(conditions);
        return assertion('assert-state', async (handle, context) => {
          if (!handle.matchesState) throw stopped('unsupported_operation');
          try {
            const result = await handle.matchesState(when, context);
            if (typeof result !== 'boolean') throw stopped('invalid_property');
            return result;
          } catch (error) {
            // A legacy agent or an ambiguous match cannot authorize a future tap.
            if (error instanceof DeviceReplyError) {
              if (error.code === 'invalid') throw stopped('unsupported_operation', error);
              if (error.code === 'unsupported') throw stopped('unsupported_state', error);
              if (error.code === 'ambiguous') throw stopped('ambiguous_test_id', error);
            }
            throw error;
          }
        }, timeoutMs);
      },
      /** Focus the field, replace its text and, with `submit`, press the
       * keyboard's action key in it, as a user would: checks an app runs
       * when the field gains or loses focus, or on its done action, run. */
      fill: (value: string, options: TargetOperationOptions & {submit?: boolean} = {}) => step('fill', async (context, required) => {
        if (!boundedText(value, 4096) || (options.submit !== undefined && typeof options.submit !== 'boolean')) throw stopped('invalid_value');
        const handle = await required();
        if (options.submit && typeof handle.fillAndSubmit === 'function') return handle.fillAndSubmit(value, context);
        if (options.submit && typeof handle.submit !== 'function') throw stopped('unsupported_operation');
        await handle.fill(value, context);
        if (options.submit) await handle.submit!(context);
      }, options.timeoutMs),
      /** One bounded scroll gesture inside this control, by a fraction of its size. */
      scroll: (direction: ScrollDirection, options: TargetOperationOptions & {percent?: number} = {}) => step('scroll', async (context, required) => {
        const percent = options.percent ?? 0.5;
        if (!['up', 'down', 'left', 'right'].includes(direction) || typeof percent !== 'number' || !(percent > 0 && percent <= 1)) throw stopped('invalid_value');
        const handle = await required();
        if (typeof handle.scroll !== 'function') throw stopped('unsupported_operation');
        await handle.scroll(direction, percent, context);
      }, options.timeoutMs),
      /** The control's rectangle in device coordinates. */
      bounds: (options: TargetOperationOptions = {}) => step('bounds', async (context, required) => {
        const handle = await required();
        if (typeof handle.bounds !== 'function') throw stopped('unsupported_operation');
        const rect = await handle.bounds(context);
        if (!validRect(rect)) throw stopped('invalid_property');
        return {x: rect.x, y: rect.y, width: rect.width, height: rect.height};
      }, options.timeoutMs),
      /** Whether the control is visible, without ending the session when it
       * is not: one observation, or with timeoutMs a poll until it appears.
       * Absent counts as not visible; ambiguity and reads that never
       * complete still fail. Recorded as an executed action, never an
       * assertion, so it cannot stand in for one. */
      isVisible: (options: TargetOperationOptions = {}) => {
        const polling = options.timeoutMs !== undefined;
        const bound = polling ? options.timeoutMs as number : defaultOperationMs;
        return step('query-visible', async context => {
          const result = await this.poll(context, observeVisibility, bound, polling ? maxObservations : 1, () => {}, 'visibility');
          // A poll that Go's worker deadline cut short has not answered:
          // the requested wait never ran to its end.
          if (!result.held && polling && context.deadlineMs >= this.options.deadlineMs) throw stopped('deadline');
          return result.held;
        }, bound);
      },
      /** The control's text, read once after it appears, for a value a later
       * step needs (a code shown on screen, a generated identifier). It waits
       * within its bound like an action; absence is missing_test_id and
       * ambiguity fails. Recorded as an executed action, never an assertion;
       * the text is returned to the spec and never recorded, so a value a
       * spec puts in its own error message is the spec's to keep private. */
      text: (options: TargetOperationOptions = {}) => step('query-text', async (context, required) => {
        // Waits like an action, but for a control that is shown: a hidden
        // control is not one a user can read, and native drivers report
        // off-screen nodes as absent, so every driver answers alike.
        const found = await required('visible');
        const value: unknown = found.readText ? await found.readText(context) : await found.text(context);
        if (!boundedText(value, 4096)) throw stopped('invalid_property');
        return value;
      }, options.timeoutMs),
      toBeVisible: (timeoutMs?: number) => this.assertLoop('assert-visible', observeVisibility, timeoutMs, id),
      /** Passes when the control is absent or not displayed. */
      toBeHidden: (timeoutMs?: number) => this.assertLoop('assert-hidden', async context => !await observeVisibility(context), timeoutMs, id),
      /** For a synchronous result, poll: false makes one bounded observation.
       * A missing control or a mismatch fails that assertion immediately. */
      toHaveText: (value: string, timeoutMs?: number, options?: {poll?: boolean}) => {
        if (!boundedText(value, 4096)) return assertion('assert-text', async () => { throw stopped('invalid_value'); }, timeoutMs);
        return assertion('assert-text', async (handle, context) => {
          const actual = await handle.text(context);
          return boundedText(actual, 4096) && actual === value;
        }, timeoutMs, {poll: options?.poll});
      },
      /** Passes when the control reports exactly this validation error, such
       * as a field's "Enter an email address". Compared by the driver; only
       * the result is kept, never the text. */
      toHaveError: (text: string, timeoutMs?: number) => {
        if (!boundedText(text, 1024) || text === '') return assertion('assert-error', async () => { throw stopped('invalid_value'); }, timeoutMs);
        return assertion('assert-error', async (handle, context) => {
          if (typeof handle.hasError !== 'function') throw stopped('unsupported_state');
          const matched: unknown = await handle.hasError(text, context);
          if (typeof matched !== 'boolean') throw stopped('invalid_property');
          return matched;
        }, timeoutMs);
      },
      toHaveState: (name: TargetState, value: boolean, timeoutMs?: number) => {
        if (!['enabled', 'checked', 'invalid'].includes(name) || typeof value !== 'boolean') return assertion('assert-state', async () => { throw stopped('unsupported_state'); }, timeoutMs);
        // A refusal can belong to a screen that is still changing, so polling
        // goes on and only the last read counts. A value that was compared
        // once is a mismatch, whatever a later read answers.
        let compared = false, refusal: unknown;
        return this.assertLoop('assert-state', async context => {
          refusal = undefined;
          const handle = await observe(context);
          if (!handle) return false;
          if (name === 'invalid' && typeof handle.invalid !== 'function') throw stopped('unsupported_state');
          let actual: unknown;
          try { actual = name === 'invalid' ? await handle.invalid!(context) : await handle.state(name, context); }
          catch (error) {
            if (!compared && error instanceof DeviceReplyError && error.code === 'unsupported') refusal = error;
            throw error;
          }
          if (typeof actual !== 'boolean') throw stopped('invalid_property');
          compared = true;
          return actual === value;
        }, timeoutMs, id, maxObservations, () => refusal);
      },
    };
  }
}

// A driver's visibility answer counts only as a boolean: a missing or
// malformed return proves neither visible nor hidden.
const visibility = async (handle: TargetHandle, context: TargetContext) => {
  const visible: unknown = await handle.visible(context);
  if (typeof visible !== 'boolean') throw stopped('invalid_property');
  return visible;
};
const coordinate = (value: unknown): value is number => Number.isInteger(value) && (value as number) >= 0 && (value as number) <= 65_535;
// A rectangle origin may be negative: a control scrolled partly above or
// left of the viewport still has geometry. Tap coordinates and sizes do not.
const offset = (value: unknown): value is number => Number.isInteger(value) && (value as number) >= -65_535 && (value as number) <= 65_535;
const validPoint = (value: unknown): value is TargetPoint => !!value && typeof value === 'object' && coordinate((value as TargetPoint).x) && coordinate((value as TargetPoint).y);
const validSize = (value: unknown): value is TargetSize => !!value && typeof value === 'object' && coordinate((value as TargetSize).width) && coordinate((value as TargetSize).height) && (value as TargetSize).width > 0 && (value as TargetSize).height > 0;
const validRect = (value: unknown): value is TargetRect => !!value && typeof value === 'object' && offset((value as TargetRect).x) && offset((value as TargetRect).y) && coordinate((value as TargetRect).width) && coordinate((value as TargetRect).height);

const remaining = (context: TargetContext) => { context.signal.throwIfAborted(); return Math.max(1, context.deadlineMs - Date.now()); };

function locatorHandle(locator: Locator): TargetHandle {
  // Strict locators re-resolve a replaced node (re-renders, hydration) but
  // throw rather than choose when more than one element matches.
  return {
    tap: async context => { await locator.click({timeout: remaining(context)}); },
    fill: async (value, context) => { await locator.fill(value, {timeout: remaining(context)}); },
    submit: async context => { await locator.press('Enter', {timeout: remaining(context)}); },
    visible: async context => { remaining(context); return locator.isVisible(); },
    text: async context => await locator.textContent({timeout: remaining(context)}) ?? '',
    // A field's current value (textContent is its default), a select's chosen
    // option, and otherwise the visible text, without scripts or hidden
    // children. A password field is refused rather than read.
    readText: async context => {
      const read = await locator.evaluate(element => {
        if (element instanceof HTMLInputElement) return element.type === 'password' ? null : element.value;
        if (element instanceof HTMLTextAreaElement) return element.value;
        if (element instanceof HTMLSelectElement) return element.selectedOptions[0]?.text ?? '';
        return element instanceof HTMLElement ? element.innerText : element.textContent ?? '';
      }, undefined, {timeout: remaining(context)});
      if (read === null) throw stopped('unsupported_state');
      return read;
    },
    state: async (name, context) => name === 'enabled' ? locator.isEnabled({timeout: remaining(context)}) : locator.isChecked({timeout: remaining(context)}),
    invalid: async context => locator.evaluate(element => {
      const aria = element.getAttribute('aria-invalid');
      return (aria !== null && aria !== '' && aria !== 'false') || element.matches(':invalid');
    }, undefined, {timeout: remaining(context)}),
    // An invalid element's error: the text of the element its
    // aria-errormessage names, or the browser's constraint-validation
    // message. Compared in the page; only the boolean leaves it.
    hasError: async (text, context) => locator.evaluate((element, expected) => {
      const aria = element.getAttribute('aria-invalid');
      const invalid = (aria !== null && aria !== '' && aria !== 'false') || element.matches(':invalid');
      if (!invalid) return false;
      const named = element.getAttribute('aria-errormessage');
      const messages = (named ?? '').split(/\s+/).filter(Boolean).map(id => element.ownerDocument.getElementById(id))
        .map(node => node?.innerText.trim() ?? '');
      const validation = 'validationMessage' in element ? String((element as HTMLInputElement).validationMessage) : '';
      return messages.includes(expected) || validation === expected;
    }, text, {timeout: remaining(context)}),
    scroll: async (direction, percent, context) => {
      remaining(context);
      await locator.evaluate((element, {direction, percent}) => {
        const dx = direction === 'left' ? -1 : direction === 'right' ? 1 : 0;
        const dy = direction === 'up' ? -1 : direction === 'down' ? 1 : 0;
        element.scrollBy({left: dx * element.clientWidth * percent, top: dy * element.clientHeight * percent, behavior: 'instant'});
      }, {direction, percent}, {timeout: remaining(context)});
    },
    bounds: async context => {
      const box = await locator.boundingBox({timeout: remaining(context)});
      if (!box) throw new Error('control has no box');
      return {x: Math.round(box.x), y: Math.round(box.y), width: Math.round(box.width), height: Math.round(box.height)};
    },
  };
}

/** Ordinary Playwright handles implement the web side of the shared contract. */
export function webTargetDriver(page: Page, appId: string, lifecycle: {
  open(page: Page, context: TargetContext): Promise<void>;
  reset(page: Page, context: TargetContext): Promise<void>;
}): TargetDriver {
  return {
    version: targetVersion, capabilities: targetCapabilities, kind: 'web', appId,
    open: context => lifecycle.open(page, context), reset: context => lifecycle.reset(page, context),
    close: () => page.close({runBeforeUnload: false}),
    back: async context => { await page.goBack({timeout: remaining(context)}); },
    tapAt: async (point, context) => { remaining(context); await page.mouse.click(point.x, point.y); },
    viewport: async context => {
      // viewport: null disables emulation; the page still has a real size.
      remaining(context);
      const size = page.viewportSize() ?? await page.evaluate(() => ({width: window.innerWidth, height: window.innerHeight}));
      return {width: Math.round(size.width), height: Math.round(size.height)};
    },
    screenDigest: async context => createHash('sha256').update(await page.screenshot({timeout: remaining(context), animations: 'allow', caret: 'initial'})).digest('hex'),
    observeTestId: async (id, context) => {
      remaining(context);
      const locator = page.getByTestId(id);
      const count = await locator.count();
      const handle = locatorHandle(locator);
      return count === 0 ? [] : count === 1 ? [handle] : [handle, handle];
    },
  };
}

export type TargetFixtures = {app: TargetApp};
type TargetOptions = DeviceOptions & {
  web?: Parameters<typeof webTargetDriver>[2];
  /** Construct only; acquire resources in the driver's bounded open method. */
  native?: (target: TargetIdentity, info: TestInfo) => TargetDriver;
};

/** Go selects one configured project per job. The native fixture has no page,
 * context or browser dependency, including when the default config uses them.
 * Specs load without 9l (listing, editors); using `app` requires 9l run --sdk --target. */
export function createTargetTest(options: TargetOptions) {
  // A factory only reads its options and the installed agent, so one that
  // throws rejected the configuration before any device or app was reached.
  // Record that apart from their failures. The error stays local, unchanged.
  const construct = async (create: NonNullable<TargetOptions['native']>, target: TargetIdentity, info: TestInfo) => {
    try { return create(target, info); } catch (error) {
      if (target.kind === 'android' || target.kind === 'ios') {
        await attachSetup({classification: 'mismatch', reason: 'driver-configuration', stage: 'open'});
      }
      throw error;
    }
  };
  const resolve = () => { engineIdentity(); return selectedTarget(); };
  const useApp = async (target: ReturnType<typeof selectedTarget>, driver: TargetDriver, use: (app: TargetApp) => Promise<void>, info: TestInfo, lease?: ReturnType<DeviceBatch['lease']>) => {
    let app: TargetApp | undefined;
    try {
      app = new TargetApp(driver, target, {deadlineMs: Number(process.env.NINELIVES_TARGET_DEADLINE_MS)});
      await use(app);
      // The test has ended; a failed one may leave an opted-in capture.
      await captureFailureOf(app, info);
      if (lease && info.status === 'passed' && idle(app)) lease.park();
    } finally {
      if (app) await app.close();
      else { try { await driver.close(); } catch { throw stopped('cleanup_failed'); } }
    }
  };
  const owned = (target: ReturnType<typeof selectedTarget>, info: TestInfo) => {
    if (info.retry !== 0 || info.project.name !== target.name) throw stopped('repeated_or_foreign_target');
  };
  if (process.env.NINELIVES_TARGET?.startsWith('web:')) {
    return browserTest.extend<TargetFixtures>({app: async ({page}, use, info) => {
      const target = resolve();
      owned(target, info);
      if (!options.web) throw stopped('unsupported_target');
      await useApp(target, webTargetDriver(page, target.appId, options.web), use, info);
    }});
  }
  const mode = process.env.NINELIVES_DEVICE_REUSE ?? options.deviceReuse ?? 'fresh';
  if (!['fresh', 'batch'].includes(mode)) throw stopped('invalid_device_reuse');
  if (process.env.NINELIVES_DEVICE_REUSE || mode === 'batch' || options.cleanBaseline || options.failureScreenshot || options.onDeviceEvent) {
    return base.extend<TargetFixtures, {deviceBatch: DeviceBatch}>({
      deviceBatch: [async ({}, use) => {
        const batch = new DeviceBatch(options);
        try { await use(batch); } finally { await batch.dispose(); }
      }, {scope: 'worker', timeout: 150_000}],
      app: async ({deviceBatch}, use, info) => {
        const target = resolve();
        owned(target, info);
        if (!options.native || !['android', 'ios'].includes(target.kind)) throw stopped('unsupported_target');
        // The reporter runs outside this worker and cannot see SDK options.
        // Send intent per test before constructing or acquiring its driver.
        if (mode === 'batch') await info.attach(batchIntentAttachment, {contentType: 'text/plain', body: 'batch'});
        const owner = JSON.stringify([engineIdentity(), target.id, process.pid, info.workerIndex,
          process.env.NINELIVES_TARGET_SCRATCH_DIR, process.env.NINELIVES_TARGET_SOCKET_DIR]);
        let recorded = false;
        const record = async (decision: string) => {
          recorded = true;
          await info.attach('9l.device-reuse', {contentType: 'text/plain', body: decision});
        };
        const lease = deviceBatch.lease(await construct(options.native, target, info), owner, mode === 'batch', record);
        try { await useApp(target, lease.driver, use, info, lease); }
        finally { if (!recorded) await record(lease.decision()); }
      },
    });
  }
  return base.extend<TargetFixtures>({app: async ({}, use, info) => {
    const target = resolve();
    owned(target, info);
    if ((target.kind !== 'android-fake' && target.kind !== 'android' && target.kind !== 'ios') || !options.native) throw stopped('unsupported_target');
    await useApp(target, await construct(options.native, target, info), use, info);
  }});
}
