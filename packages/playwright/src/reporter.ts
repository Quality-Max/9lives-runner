import {batchIntentAttachment, decisions} from './device-batch';
import {createHash} from 'node:crypto';
import {closeSync, openSync, writeSync} from 'node:fs';
import type {Reporter, FullConfig, Suite, TestCase, TestError, TestResult, TestStep, FullResult} from '@playwright/test/reporter';
import {capabilities, engineEventsPath, engineIdentity, maxEvents, maxFrameBytes, skipPinKey, selectedTarget, targetStepFile, targetVersion} from './protocol';
import {validIOSRuntime, iosRuntimeType} from './ios-runtime';
import {validAndroidRuntime, androidRuntimeType} from './android-runtime';
import {validTargetSetup, targetSetupType, validTargetDiagnostic, targetDiagnosticType, validTargetLayer, targetLayerType, failureCaptureAttachments} from './target-setup';

import {originAttachment, validOrigin, maxOrigins, maxOriginCount} from './origin-evidence';

function insideAssertion(step: TestStep) {
  for (let ancestor = step.parent; ancestor; ancestor = ancestor.parent) {
    if (ancestor.category === 'expect') return true;
  }
  return false;
}

// A typed target step fails only with "9lives target stopped: <reason>", where
// the reason is the fixture's own token, optionally followed by the one fixed
// detail the fixture writes (the accepted range of an invalid timeout). Only
// the token crosses the bridge; any other error text, or none, sends no reason.
function targetStopReason(error: TestError | undefined) {
  return /^(?:Error: )?9lives target stopped: ([a-z_]{1,64})(?: \(accepted 1-[0-9]{1,7} ms\))?$/.exec(error?.message ?? '')?.[1];
}

// The status a test's author declared, before any attempt ran. Playwright
// applies skip and fixme to test.expectedStatus while it loads the file, but a
// declared fail (test.fail('title', ...), a suite-level test.fail() or
// test.fail(true)) is only an annotation until the worker starts the test.
// Skip and fixme take precedence over fail, as they do in Playwright.
function declaredStatus(test: TestCase) {
  const types = new Set((test.annotations ?? []).map(annotation => annotation.type));
  if (test.expectedStatus === 'skipped' || types.has('skip') || types.has('fixme')) return 'skipped';
  return types.has('fail') ? 'failed' : test.expectedStatus;
}

// Worker logs, error messages, step titles, URLs and attachment bodies never enter
// the protocol. IDs are hashes; Go persists only this bounded metadata stream.
export default class EngineReporter implements Reporter {
  private identity = engineIdentity();
  private target = process.env.NINELIVES_TARGET ? selectedTarget() : undefined;
  // Exclusive create: the file must be new for this attempt, never appended to.
  private events = openSync(engineEventsPath(), 'wx', 0o600);
  private seq = 0;
  private stepSeq = 0;
  private suite?: Suite;
  // The expected status of each test before any attempt ran. Playwright
  // updates test.expectedStatus and test.annotations when an attempt ends, so
  // both are read once, in onBegin (see declaredStatus). A test_begin
  // frame carries the declaration (test.fail('title', ...) or a suite-level
  // modifier) and test_end the final value; Go reads a difference as a
  // modifier that ran during the attempt, in the body or in an after hook.
  private declared = new Map<string, string>();
  private terminal = false;
  private overflow = false;

  printsToStdio() { return true; }
  private testId(test: TestCase) { return createHash('sha256').update(test.id).digest('hex'); }
  private emit(type: string, fields: Record<string, unknown> = {}) {
    if (this.terminal || this.overflow) return;
    if (this.seq >= maxEvents - 1) {
      this.overflow = true;
      writeSync(this.events, JSON.stringify({...this.identity, seq: ++this.seq, type: 'engine_error'}) + '\n');
      return;
    }
    const frame = JSON.stringify({...this.identity, ...(this.target ? {targetId: this.target.id} : {}), seq: ++this.seq, type, ...fields}) + '\n';
    if (Buffer.byteLength(frame) > maxFrameBytes) {
      this.overflow = true;
      writeSync(this.events, JSON.stringify({...this.identity, seq: this.seq, type: 'engine_error'}) + '\n');
      return;
    }
    writeSync(this.events, frame);
  }
  onBegin(_config: FullConfig, suite: Suite) {
    this.suite = suite;
    for (const test of suite.allTests()) this.declared.set(test.id, declaredStatus(test));
    this.emit('hello', {capabilities: this.target ? [...capabilities, targetVersion] : capabilities, totalTests: suite.allTests().length, ...(this.target ? {targetVersion} : {})});
    if (this.target) {
      for (const test of suite.allTests()) {
        if (test.parent.project()?.name !== this.target.name) { this.emit('engine_error'); return; }
        this.emit('required_test', {testId: this.testId(test)});
      }
    }
  }
  onTestBegin(test: TestCase, result: TestResult) {
    this.emit('test_begin', {testId: this.testId(test), retry: result.retry, expectedStatus: this.declared.get(test.id) ?? declaredStatus(test)});
  }
  onStepEnd(test: TestCase, result: TestResult, step: TestStep) {
    // expect.poll, toPass and custom matchers report the assertions they run,
    // on every retry, as expect steps beneath their own, sometimes inside a
    // test.step. A retrying assertion counts once, including the assertions
    // inside it; its own step carries the final outcome.
    if (step.category === 'expect' && insideAssertion(step)) return;
    const categories: Record<string, string> = {'test.step': 'action', expect: 'assertion', 'pw:api': 'browser', fixture: 'fixture'};
    const typed = this.target && step.category === 'test.step' && step.location?.file === targetStepFile && step.title.startsWith('9l target ') ? step.title.slice('9l target '.length) : undefined;
    // "<operation>" or "<operation> <control>": the control is the test ID
    // the fixture named, an identifier only. Anything else keeps the whole
    // remainder as the operation, which the engine rejects as unknown. Only a
    // failed step names its control, so passing evidence carries no test ID.
    const named = typed === undefined ? undefined : /^([a-z][a-z-]{0,63}) ([A-Za-z0-9_][A-Za-z0-9_.-]{0,63})$/.exec(typed);
    const operation = named ? named[1] : typed, control = step.error ? named?.[2] : undefined;
    const reason = operation && step.error ? targetStopReason(step.error) : undefined;
    this.emit('step_end', {
      testId: this.testId(test), retry: result.retry, stepId: `step-${++this.stepSeq}`,
      category: operation ? operation.startsWith('assert-') ? 'assertion' : 'action' : step.category === 'test.step' && step.title === '9l goal' ? 'goal' : categories[step.category] ?? 'other', status: step.error ? 'failed' : 'passed',
      ...(operation ? {operation} : {}),
      ...(control ? {control} : {}),
      ...(reason ? {reason} : {}),
    });
  }
  onTestEnd(test: TestCase, result: TestResult) {
    const originSummaries = result.attachments.filter(attachment => attachment.name === originAttachment);
    const intents = result.attachments.filter(a => a.name === batchIntentAttachment);
    const intent = intents[0];
    if (intent && (intents.length !== 1 || (this.target?.kind !== 'android' && this.target?.kind !== 'ios') ||
        intent.contentType !== 'text/plain' || intent.path !== undefined || !intent.body?.equals(Buffer.from('batch')))) {
      this.emit('engine_error'); return;
    }
    // Internal intent is not a user artifact and consumes no artifact slot.
    const artifacts = result.attachments.filter(a => a.name !== originAttachment && a.name !== batchIntentAttachment);
    if (artifacts.length > 32) { this.emit('engine_error'); return; }
    if (originSummaries.length) {
      const [attachment] = originSummaries;
      if (originSummaries.length !== 1 || !attachment.body || attachment.body.length > maxFrameBytes || attachment.contentType !== 'application/json') {
        this.emit('engine_error'); return;
      }
      try {
        const {version, runId, jobId, attemptId, testId, retry, entries, truncated, blocked} = JSON.parse(attachment.body.toString('utf8'));
        if (version !== this.identity.version || runId !== this.identity.runId || jobId !== this.identity.jobId ||
            attemptId !== this.identity.attemptId || testId !== this.testId(test) || retry !== result.retry ||
            typeof truncated !== 'boolean' || typeof blocked !== 'boolean' || !Array.isArray(entries) || entries.length > maxOrigins) {
          this.emit('engine_error'); return;
        }
        const count = (n: unknown) => typeof n === 'number' && Number.isInteger(n) && n >= 0 && n <= maxOriginCount;
        const origins = entries.map(({origin, count: observed, blocked: refused}) => {
          if (!validOrigin(origin) || !count(observed) || !count(refused)) throw new Error('invalid origin entry');
          return {origin, count: observed, blocked: refused};
        });
        this.emit('test_origins', {testId, retry, origins, truncated, blocked});
      } catch {
        this.emit('engine_error'); return;
      }
    }
    // Bounded classifications from a native target only: at most one made
    // before the test ran (a recovered baseline) and one from a recheck.
    const setups = result.attachments.filter(attachment => attachment.name === '9l.target-setup');
    const stages = setups.map(attachment => { try { return JSON.parse(attachment.body?.toString('utf8') ?? '')?.stage; } catch { return undefined; } });
    if (result.attachments.filter(attachment => attachment.name === '9l.target-diagnostic').length > 1 ||
        result.attachments.filter(attachment => attachment.name === '9l.target-layer').length > 1 || setups.length > 2 || (setups.length === 2 && !(stages[0] === 'open' && stages[1] === 'recheck'))) { this.emit('engine_error'); return; }
    // An opted-in failure capture: on a failed native test only, at most one
    // file of each kind. Its body never enters the stream; like any other
    // attachment it is counted below as retained: false.
    for (const kind of Object.values(failureCaptureAttachments)) {
      const captured = result.attachments.filter(attachment => attachment.name === kind.name);
      if (captured.length === 0) continue;
      if (captured.length > 1 || !this.target || this.target.kind === 'web' || (result.status !== 'failed' && result.status !== 'timedOut') ||
          captured[0].contentType !== kind.contentType || captured[0].body !== undefined || !captured[0].path) { this.emit('engine_error'); return; }
    }
    for (const attachment of result.attachments) {
      if (attachment.name === '9l.target-diagnostic') {
        if (!this.target || this.target.kind === 'web' || attachment.contentType !== targetDiagnosticType || !attachment.body || attachment.body.length > 1024) { this.emit('engine_error'); return; }
        let diagnostic: unknown;
        try { diagnostic = JSON.parse(attachment.body.toString('utf8')); } catch { this.emit('engine_error'); return; }
        if (!validTargetDiagnostic(diagnostic)) { this.emit('engine_error'); return; }
        this.emit('target_diagnostic', {testId: this.testId(test), retry: result.retry, diagnostic});
        continue;
      }
      // Which layer a failed operation stopped at: closed tokens from a
      // native driver's probes, one record per test.
      if (attachment.name === '9l.target-layer') {
        if (!this.target || this.target.kind === 'web' || attachment.contentType !== targetLayerType || !attachment.body || attachment.body.length > 1024) { this.emit('engine_error'); return; }
        let layer: unknown;
        try { layer = JSON.parse(attachment.body.toString('utf8')); } catch { this.emit('engine_error'); return; }
        if (!validTargetLayer(layer)) { this.emit('engine_error'); return; }
        this.emit('target_layer', {testId: this.testId(test), retry: result.retry, layer});
        continue;
      }
      if (attachment.name === '9l.target-setup') {
        if (!this.target || this.target.kind === 'web' || attachment.contentType !== targetSetupType || !attachment.body || attachment.body.length > 512) { this.emit('engine_error'); return; }
        let setup: unknown;
        try { setup = JSON.parse(attachment.body.toString('utf8')); } catch { this.emit('engine_error'); return; }
        if (!validTargetSetup(setup)) { this.emit('engine_error'); return; }
        this.emit('target_setup', {testId: this.testId(test), retry: result.retry, setup});
        continue;
      }
      if (attachment.name === '9l.ios-runtime') {
        if (this.target?.kind !== 'ios' || attachment.contentType !== iosRuntimeType || !attachment.body || attachment.body.length > 2048) { this.emit('engine_error'); return; }
        let iosRuntime: unknown;
        try { iosRuntime = JSON.parse(attachment.body.toString('utf8')); } catch { this.emit('engine_error'); return; }
        if (!validIOSRuntime(iosRuntime)) { this.emit('engine_error'); return; }
        this.emit('ios_runtime', {testId: this.testId(test), retry: result.retry, iosRuntime});
        continue;
      }
      if (attachment.name !== '9l.android-runtime') continue;
      if (this.target?.kind !== 'android' || attachment.contentType !== androidRuntimeType || !attachment.body || attachment.body.length > 2048) { this.emit('engine_error'); return; }
      let runtime: unknown;
      try { runtime = JSON.parse(attachment.body.toString('utf8')); } catch { this.emit('engine_error'); return; }
      if (!validAndroidRuntime(runtime)) { this.emit('engine_error'); return; }
      this.emit('target_runtime', {testId: this.testId(test), retry: result.retry, runtime});
    }
    const reuse = result.attachments.filter(a => a.name === '9l.device-reuse');
    // A worker can exit before fixture teardown. Preserve the failed
    // test's own flow identity without claiming a successful open.
    const decision = reuse[0];
    if (decision && (reuse.length !== 1 || decision.contentType !== 'text/plain' || decision.path !== undefined ||
        !decision.body || decision.body.length > 32 || !decisions.some(value => value === decision.body!.toString('utf8')))) {
      this.emit('engine_error'); return;
    }
    let deviceReuse = decision?.body?.toString('utf8');
    const missingRuntime = !result.attachments.some(a => a.name === '9l.android-runtime' || a.name === '9l.ios-runtime');
    if (intent && (!decision && result.status === 'passed' || deviceReuse === 'fresh')) {
      this.emit('engine_error'); return;
    }
    if (result.status !== 'passed' && ((!decision && (intent || process.env.NINELIVES_DEVICE_REUSE)) ||
        (deviceReuse === 'reused' && missingRuntime))) deviceReuse = 'unverified';
    this.emit('test_end', {
      ...(deviceReuse ? {deviceReuse} : {}),
      testId: this.testId(test), retry: result.retry, status: result.status, expectedStatus: test.expectedStatus,
      artifacts: artifacts.map((attachment, index) => ({
        id: `artifact-${index + 1}`,
        kind: attachment.contentType.startsWith('image/') ? 'image' : attachment.contentType === 'application/json' ? 'json' : 'other',
        retained: false,
      })),
    });
  }
  onError() { this.emit('engine_error'); }
  onStdOut() {} // Do not mix test logs with evidence or retain arbitrary payloads.
  onStdErr() {}
  onEnd(result: FullResult) {
    // Individual outcomes are separate bounded frames, even for large suites.
    for (const test of this.suite?.allTests() ?? []) {
      const outcome = test.outcome();
      this.emit('test_result', {testId: this.testId(test), outcome, ...(outcome === 'skipped' ? {skipKey: skipPinKey(test.titlePath())} : {})});
    }
    this.emit('end', {status: result.status});
    this.terminal = true;
    closeSync(this.events);
  }
}
