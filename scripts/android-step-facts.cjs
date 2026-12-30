'use strict';
// Per test, in stream order: its terminal status, how many target steps it
// ran and its first target step that did not pass (position, operation,
// status when not `failed`, and stop reason). Fixed words and counts from the
// engine-validated protocol stream; controls, titles and messages are not
// kept. A hosted failure often cannot be reproduced, so the Android smoke
// prints these on every result line, qualified or not.
const word = /^[a-z][a-z-]{0,39}$/;
const reasonWord = /^[a-z][a-z_]{0,63}$/;
// The statuses the engine accepts on each frame, kept by name (Playwright's
// `timedOut` is camel case); anything else is `other`.
const stepStatuses = new Set(['passed', 'failed']);
const testStatuses = new Set(['passed', 'failed', 'timedOut', 'skipped']);

function stepFacts(frames) {
  const tests = new Map();
  for (const frame of frames) {
    if (!frame || typeof frame.testId !== 'string') continue;
    if (!tests.has(frame.testId)) tests.set(frame.testId, {steps: 0});
    const entry = tests.get(frame.testId);
    if (frame.type === 'step_end' && typeof frame.operation === 'string') {
      entry.steps++;
      if (frame.status !== 'passed' && !entry.failed) {
        entry.failed = {
          step: entry.steps,
          operation: word.test(frame.operation) ? frame.operation : 'other',
          ...(frame.status !== 'failed' ? {status: stepStatuses.has(frame.status) ? frame.status : 'other'} : {}),
          ...(reasonWord.test(String(frame.reason ?? '')) ? {reason: frame.reason} : {}),
        };
      }
    }
    if (frame.type === 'test_end') entry.status = testStatuses.has(frame.status) ? frame.status : 'other';
  }
  return [...tests.values()].map(({status, steps, failed}) => ({status: status ?? 'none', steps, ...(failed ? {failed} : {})}));
}

// The fixture controls whose click handler writes to the app's log.
const handlerRan = /^click /, handlerTouched = /^touch down (send|validate|login|sign-in)$/;

/** Per test, in stream order: how many taps the driver reported done since
 * the last reset, which clears the app's log, against what the app logged.
 * `outcome` is `handled`, or how a missing tap was lost (#276): `unfocused`
 * (no touch, and the window never gained input focus), `missed` (no touch,
 * though it had gained focus) or `unhandled` (touched, but the click handler
 * did not run). `unread` when the log cannot decide: it was not read, was
 * cut, holds a line outside the fixture's grammar, or does not start with the
 * activity being created and drawn, as every log does after an install or a
 * reset. `logs` holds each test's
 * `readAppLog` answer; a test without one or without a reported tap has an
 * undefined entry. */
function tapFacts(frames, logs) {
  const taps = new Map();
  for (const frame of frames) {
    if (!frame || typeof frame.testId !== 'string') continue;
    if (!taps.has(frame.testId)) taps.set(frame.testId, 0);
    if (frame.type !== 'step_end') continue;
    // Reset may clear the log before the relaunched app fails to get focus.
    // In either case earlier taps cannot be checked against the new log.
    if (frame.operation === 'reset') taps.set(frame.testId, 0);
    if (frame.operation === 'tap' && frame.status === 'passed') taps.set(frame.testId, taps.get(frame.testId) + 1);
  }
  return [...taps.values()].map((reported, i) => {
    const app = logs[i];
    if (!reported || !app) return undefined;
    if (app.log !== 'read' || app.truncated || app.partial || app.other || !Array.isArray(app.events) ||
        app.events[0] !== 'create' || !app.events.some(event => /^drawn/.test(event))) return {reported, outcome: 'unread'};
    const handled = app.events.filter(event => handlerRan.test(event)).length;
    const touched = app.events.filter(event => handlerTouched.test(event)).length;
    const outcome = handled >= reported ? 'handled' : touched >= reported ? 'unhandled' : app.events.includes('focus in') ? 'missed' : 'unfocused';
    return {reported, handled, outcome};
  });
}

/** The #276 signature of a failed case, if it has one:
 * - `no-input-focus`: a launch, reset or activate stopped after the
 *   dispatcher was read focusing no window, or another one;
 * - `input-focus-unread`: it stopped in that wait without such a reading (a
 *   failed, late or unreadable read), which says nothing about focus;
 * - `lost-tap-*`: a tap was reported done and the app never handled it.
 * Takes a case's facts; isolation keeps each test's reasons under `tests`. */
function inputSignature({driverReason, driverCause, tests, taps}) {
  const stops = [{driverReason, driverCause}, tests?.first, tests?.second].map(facts => {
    const opened = facts?.driverReason === 'open_failed_input_focus';
    const reason = opened ? facts.driverCause : facts?.driverReason;
    if (reason === 'relaunch_focus_none' || reason === 'relaunch_focus_other') return 'no-input-focus';
    return opened || reason === 'relaunch_focus_unknown' ? 'input-focus-unread' : undefined;
  });
  if (stops.includes('no-input-focus')) return 'no-input-focus';
  const lost = (taps ?? []).find(tap => ['unfocused', 'missed', 'unhandled'].includes(tap?.outcome));
  return lost ? `lost-tap-${lost.outcome}` : stops.find(Boolean);
}

module.exports = {stepFacts, tapFacts, inputSignature};
