// A native driver's bounded classification of the device or app state. It
// crosses the worker bridge as closed metadata; no screen content, window
// titles, hierarchy or device identifiers are part of it.
export const targetSetupType = 'application/vnd.9l.target-setup+json';
export const setupClassifications = ['blocked', 'dirty', 'mismatch', 'observer', 'unknown'] as const;
export type SetupClassification = typeof setupClassifications[number];
/** Reasons per classification; Go rejects any other pair. */
export const setupReasons: Record<SetupClassification, readonly string[]> = {
  blocked: ['device-locked', 'screen-off', 'host-gateway-unreachable'],
  dirty: ['extra-window', 'foreign-focus', 'ime-showing'],
  /** The device is not in the posture or width the spec declared. */
  mismatch: ['posture', 'display-width', 'build-digest', 'build-version', 'build-signer', 'biometrics-unavailable', 'build-sdk', 'build-abi',
    /** The app was rejected: its installed tree, its tree's shape or limits,
     * its platform or bundle, or its runtime metadata. */
    'build-installed', 'build-tree', 'build-platform', 'runtime-metadata',
    /** The driver's factory rejected its options, before any device work. */
    'driver-configuration'],
  /** The accessibility snapshot still reported an element whose window the
   * window manager no longer lists: observer staleness, not the app. */
  observer: ['window-gone-element-displayed'],
  unknown: ['device-state-unknown', 'launch-command-failed', 'launch-rejected', 'launch-invalid-report',
    'launch-activity-mismatch', 'launch-am-timeout', 'launch-activity-unverified', 'launch-window-unverified', 'launch-configuration-unsettled',
    /** The last answer of a host-gateway check that never got a clear one. */
    'gateway-ping-error', 'gateway-route-changed', 'gateway-adb-failed', 'gateway-reply-unrecognized'],
};
/** The fixed parts of a driver's open; Go rejects any other value. */
export const setupPhases = ['tools', 'artifact', 'wda', 'runtime', 'create', 'boot', 'bootstatus', 'architecture', 'install', 'server', 'session', 'metadata',
  'agent-artifact', 'snapshot-boot', 'snapshot-packages', 'emulator-root', 'displays', 'build-identity', 'agent-install',
  'gateway', 'instrumentation', 'clear-data', 'broadcast-barrier', 'launch', 'focus'] as const;
export type SetupPhase = typeof setupPhases[number];
export type TargetSetupRecord = {
  classification: SetupClassification;
  reason: string;
  /** `open`: found before any application operation; `recheck`: found after a failed assertion. */
  stage: 'open' | 'recheck';
  /** The part of open that failed; only with stage `open` and no recovery. */
  phase?: SetupPhase;
  /** A user-declared, non-destructive recovery the driver took before the test ran. */
  recovery?: {method: 'back'; presses: number; restored: boolean};
};

export function validTargetSetup(value: unknown): value is TargetSetupRecord {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const r = value as Record<string, unknown>;
  const keys = Object.keys(r);
  if (keys.some(key => !['classification', 'reason', 'stage', 'phase', 'recovery'].includes(key)) || keys.length < 3) return false;
  if (!setupClassifications.includes(r.classification as SetupClassification) || typeof r.reason !== 'string' ||
      !setupReasons[r.classification as SetupClassification].includes(r.reason) || !['open', 'recheck'].includes(r.stage as string)) return false;
  if (r.reason.startsWith('launch-') && r.phase !== 'launch') return false;
  if (r.reason.startsWith('gateway-') && r.phase !== 'gateway') return false;
  if (r.reason === 'host-gateway-unreachable' && (r.stage !== 'open' || (r.phase !== 'gateway' && r.phase !== 'boot'))) return false;
  if (r.reason === 'driver-configuration' && (r.stage !== 'open' || r.phase !== undefined)) return false;
  if (r.classification === 'observer' && r.stage !== 'recheck') return false;
  if (r.phase !== undefined && (r.stage !== 'open' || r.recovery !== undefined || !setupPhases.includes(r.phase as SetupPhase))) return false;
  if (r.recovery === undefined) return true;
  const recovery = r.recovery as Record<string, unknown> | null;
  return !!recovery && typeof recovery === 'object' && !Array.isArray(recovery) && Object.keys(recovery).length === 3 &&
    recovery.method === 'back' && Number.isInteger(recovery.presses) && (recovery.presses as number) >= 0 && (recovery.presses as number) <= 16 &&
    typeof recovery.restored === 'boolean' && r.classification === 'dirty' && r.stage === 'open';
}

/** Thrown by a driver's open (or returned by its recheck) to classify the
 * device or app state instead of letting the failure read as an application
 * defect. The session stops with reason `setup_<classification>`. */
export class TargetSetupError extends Error {
  constructor(readonly record: TargetSetupRecord, cause?: unknown) {
    super(`9lives target setup ${record.classification}: ${record.reason}`, cause === undefined ? undefined : {cause});
    if (!validTargetSetup(record)) throw new Error('9lives target setup: invalid record');
  }
}

/** Opt-in, metadata-only description of a failed target operation: timing,
 * requested coordinates, viewport and the app's window count/focus at the
 * last mutation and after the failure. It states what was observed, never a
 * cause, and carries no screen content, hierarchy, text or identifiers. */
export const targetDiagnosticType = 'application/vnd.9l.target-diagnostic+json';
export type WindowObservation = {windows: number; focus: 'app' | 'foreign' | 'none' | 'unknown'};
export type TargetDiagnostic = {
  operation: string;
  reason: string;
  elapsedMs: number;
  x?: number; y?: number; point?: true;
  viewportWidth?: number; viewportHeight?: number;
  /** -1: not observed. */
  windowsBefore: number; windowsAfter: number;
  focusBefore?: WindowObservation['focus']; focusAfter?: WindowObservation['focus'];
};
export function validTargetDiagnostic(value: unknown): value is TargetDiagnostic {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const d = value as Record<string, unknown>;
  const pixel = (v: unknown) => Number.isInteger(v) && (v as number) >= 0 && (v as number) <= 65_535;
  const windows = (v: unknown) => Number.isInteger(v) && (v as number) >= -1 && (v as number) <= 1024;
  const focus = (v: unknown) => v === undefined || ['app', 'foreign', 'none', 'unknown'].includes(v as string);
  if (Object.keys(d).some(key => !['operation', 'reason', 'elapsedMs', 'x', 'y', 'point', 'viewportWidth', 'viewportHeight', 'windowsBefore', 'windowsAfter', 'focusBefore', 'focusAfter'].includes(key))) return false;
  return typeof d.operation === 'string' && /^[a-z-]{1,32}$/.test(d.operation) && typeof d.reason === 'string' && /^[a-z_]{1,64}$/.test(d.reason) &&
    Number.isInteger(d.elapsedMs) && (d.elapsedMs as number) >= 0 && (d.elapsedMs as number) <= 3_600_000 &&
    (d.point === undefined ? d.x === undefined && d.y === undefined : d.point === true && pixel(d.x) && pixel(d.y)) &&
    (d.viewportWidth === undefined ? d.viewportHeight === undefined : pixel(d.viewportWidth) && pixel(d.viewportHeight) && (d.viewportWidth as number) > 0 && (d.viewportHeight as number) > 0) &&
    windows(d.windowsBefore) && windows(d.windowsAfter) && focus(d.focusBefore) && focus(d.focusAfter);
}

/** The closed codes a 9lives device agent answers a refused request with. */
export const agentFailureCodes = ['invalid', 'expired', 'missing', 'ambiguous', 'unsupported', 'notHittable', 'changed', 'clickRefused',
  'focusRefused', 'focusLost', 'focusDetached', 'fieldChanged', 'windowChanged', 'fieldReplaced', 'writeRefused', 'readChanged', 'notPersisted'] as const;
export type AgentFailureCode = typeof agentFailureCodes[number];

/** Which layer between the test and its control a failed native operation
 * stopped at, with what read-only probes observed right after the failure,
 * while the session was still up. Closed tokens only: no screen content,
 * hierarchy, text, identifiers or error text. It explains a failure and never
 * changes its outcome. */
export const targetLayerType = 'application/vnd.9l.target-layer+json';
/** `automation`: the tool's server or the device agent did not answer, or
 * could not read the app's tree, while the app's process ran.
 * `app-accessibility`: the tree was read, the control is not in it, and the
 * app's own tree (Flutter semantics) has it. `test`: the control is in the
 * tree under another type or identifier, or the identifier matches more than
 * one. `app`: the app's process is gone, stopped, or its main thread did not
 * run; or every layer answered and the control is there, or neither tree has
 * it, so the failure is what the app showed (or what the test expected of
 * it). `unknown`: the probes do not decide. */
export const failureLayers = ['automation', 'app-accessibility', 'test', 'app', 'unknown'] as const;
export type FailureLayer = typeof failureLayers[number];
/** What a driver's probes observed. `unread` everywhere means the probe was
 * not made (not needed, not declared, or the bound ran out). */
export const layerEvidence = {
  /** The tool's own server (Appium) answered its status call. */
  server: ['alive', 'unreachable', 'unread'],
  /** The device agent (WebDriverAgent, the UiAutomator2 server) answered its
   * status call, asked directly, not through the server. */
  agent: ['alive', 'unreachable', 'unread'],
  /** Whether the failed operation ended on a command the agent answered
   * with an error, or did not answer. */
  command: ['failed', 'none'],
  /** The last element lookup that completed before the failure. */
  lookupBefore: ['ok', 'failed', 'none'],
  /** The control by its identifier, looked up again after the failure;
   * `none`: the operation addressed no control. */
  control: ['present', 'absent', 'ambiguous', 'failed', 'unread', 'none'],
  /** With the control absent: an element where it was last seen, of the same
   * or another type, or one that carries the identifier as its label. */
  twin: ['same-type', 'other-type', 'label', 'none', 'unread'],
  /** A snapshot of the whole tree, taken after the failure. */
  snapshot: ['ok', 'failed', 'unread'],
  /** With the control absent, for an app that declares it: the control by
   * the same identifier in the app's own tree (Flutter semantics);
   * `unavailable`: declared, but the tree could not be read. */
  appTree: ['present', 'absent', 'unavailable', 'unread'],
  /** The app's own process, read from outside the app. `running`: its main
   * thread reached its event loop's wait while it was watched. `blocked`:
   * the main thread stayed in one call the whole time. `busy`: it ran the
   * whole time without reaching the wait. `stopped`: the process is
   * suspended. `gone`: the app has no process. */
  appProcess: ['running', 'blocked', 'busy', 'stopped', 'gone', 'unread'],
} as const;
export type TargetLayerEvidence = {-readonly [K in keyof typeof layerEvidence]: typeof layerEvidence[K][number]};
/** `agentCode`: the code the native Android agent refused a failed `fill`
 * with. Absent when the agent sent no such reply (a lost connection, an
 * expired operation, a control that was never found) and for every other
 * operation. It never decides the layer. */
export type TargetLayer = {operation: string; reason: string; layer: FailureLayer; probeMs: number; agentCode?: AgentFailureCode} & TargetLayerEvidence;

/** One rule for every driver, repeated by Go when it validates the record. */
export function classifyLayer(e: TargetLayerEvidence): FailureLayer {
  if (e.server === 'unreachable') return 'automation';
  // An app that does not run its main thread answers nobody: an agent that
  // waits for the app's tree stops answering too, so the app is read first.
  if (e.appProcess === 'blocked' || e.appProcess === 'stopped') return 'app';
  // Without its agent a missing process says nothing: the device may be gone.
  if (e.appProcess === 'gone' && e.agent === 'alive') return 'app';
  // A main thread that ran the whole time may be what kept the agent waiting.
  if (e.agent === 'unreachable' || e.snapshot === 'failed' || e.control === 'failed') return e.appProcess === 'busy' ? 'unknown' : 'automation';
  // A successful lookup alone cannot rule out a snapshot or command failure.
  if (e.control === 'present') return e.snapshot === 'ok' && e.command !== 'failed' ? 'app' : 'unknown';
  if (e.control === 'ambiguous') return 'test';
  if (e.control !== 'absent') return 'unknown';
  // The identifier is on screen as a label: the test's address, not the app.
  if (e.twin === 'label') return 'test';
  // The app has the control and the OS tree does not carry its identifier,
  // even where an element still sits in its place.
  if (e.appTree === 'present') return 'app-accessibility';
  if (e.appTree === 'absent') return 'app';
  // Without the app's own tree an element in the control's place is a hint
  // only: the identifier matched there earlier in this test, and an
  // unrelated element can have the same place.
  return 'unknown';
}
export function validTargetLayerEvidence(value: unknown): value is TargetLayerEvidence {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const e = value as Record<string, unknown>, keys = Object.keys(layerEvidence) as (keyof typeof layerEvidence)[];
  return Object.keys(e).length === keys.length && keys.every(key => (layerEvidence[key] as readonly unknown[]).includes(e[key]));
}
export function validTargetLayer(value: unknown): value is TargetLayer {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const {operation, reason, layer, probeMs, ...rest} = value as Record<string, unknown>;
  const {agentCode, ...evidence} = rest;
  if ('agentCode' in rest && (!(agentFailureCodes as readonly unknown[]).includes(agentCode) ||
      operation !== 'fill' || reason !== 'operation_failed' || evidence.command !== 'failed')) return false;
  return typeof operation === 'string' && /^[a-z-]{1,32}$/.test(operation) && typeof reason === 'string' && /^[a-z_]{1,64}$/.test(reason) &&
    Number.isInteger(probeMs) && (probeMs as number) >= 0 && (probeMs as number) <= layerProbeMs &&
    validTargetLayerEvidence(evidence) && layer === classifyLayer(evidence) &&
    // A twin or the app's tree is looked for only when the control is absent.
    (evidence.control === 'absent' || (evidence.twin === 'unread' && evidence.appTree === 'unread'));
}
/** The bound on a driver's layer probe, capped by the attempt deadline. */
export const layerProbeMs = 8_000;

/** Bounds on a failure capture. A screenshot or view tree over its size is
 * dropped; the capture as a whole gets at most `ms`, and at most half the
 * test's own timeout, capped by the attempt deadline. */
export const failureCaptureLimits = {screenshotBytes: 8 * 1024 * 1024, viewTreeBytes: 2 * 1024 * 1024, ms: 10_000} as const;
/** The attachment names and content types of a failure capture. The view
 * tree is text, so a retained copy is redacted like other text evidence. */
export const failureCaptureAttachments = {
  screenshot: {name: '9l.failure-screenshot', contentType: 'image/png', file: 'screenshot.png'},
  viewTree: {name: '9l.failure-view-tree', contentType: 'text/xml', file: 'view-tree.xml'},
} as const;
