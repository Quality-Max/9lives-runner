'use strict';
// Qualification-only facts the Android smoke reads from its owned emulator
// with adb, outside the accessibility reads the driver uses. Fixed words,
// counts and lengths only; device output is matched here and never kept.
const {execFile} = require('node:child_process');
const {setTimeout: delay} = require('node:timers/promises');
// The driver's own reading of the dispatcher's focused window.
const {parseInputFocus} = require('../../../packages/playwright/dist/android-device');

// The synthetic fixture app appends one fixed-format line to its private
// files/handled when its activity is created, when it draws its content, when
// its window gains or loses focus, when a touch reaches its window (named by
// the watched control it landed on, or `other`) and when a watched click
// handler runs (testdata/android/MainActivity.java). reset() deletes the file
// with the app's other data, so the log covers the time since the last reset.
// It tells a failed text assertion apart: a tap that never reached the app,
// one that landed elsewhere, one whose handler did not run, a handler that
// ran with other field contents, or a read that did not see what the app
// drew. Only lines in the fixture's grammar are kept; anything else is counted.
const grammar = /^(create|drawn|drawn in|drawn out|focus in|focus out|touch (down|up|cancel) (recipient|amount|send|email|validate|login|sign-in|other)|click send \d{1,4} \d{1,4}|click validate (invalid|valid) \d{1,4}|click login \d{1,4}|click sign-in)$/;
const maxEvents = 40;

/** The matching lines in order, at most 40, how many did not match, and
 * whether the last line was cut short. */
function parseAppLog(text) {
  const events = [];
  let other = 0, truncated = false;
  for (const line of String(text).split('\n')) {
    if (!line) continue;
    if (!grammar.test(line)) { other++; continue; }
    if (events.length === maxEvents) { truncated = true; continue; }
    events.push(line);
  }
  const partial = String(text) !== '' && !String(text).endsWith('\n');
  return {log: 'read', events, ...(other ? {other} : {}), ...(truncated ? {truncated} : {}), ...(partial ? {partial} : {})};
}

/** How a read that did not answer ended: an answer over the bound, the file
 * did not exist, the time ran out, or the device or package could not be
 * read (after an operation timeout the driver has already stopped the
 * emulator). */
function classify(error, stderr) {
  if (error.code === 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER') return 'oversized';
  if (error.killed) return 'timeout';
  if (/No such file/.test(String(stderr))) return 'missing';
  return 'unreachable';
}

/** Read the app's log; never rejects, since a missing log is a fact. */
function readAppLog(adb, serial, appPackage, timeoutMs = 5000) {
  return new Promise(resolve => {
    execFile(adb, ['-s', serial, 'shell', 'run-as', appPackage, 'cat', 'files/handled'],
      {timeout: timeoutMs, maxBuffer: 8192, encoding: 'utf8'},
      (error, stdout, stderr) => resolve(error ? {log: classify(error, stderr)} : parseAppLog(stdout)));
  });
}

/** Which window had input focus: the app's own, another one (a system
 * dialog, the launcher) or unknown. Never the window's name. */
function frontWindow(adb, serial, appPackage, timeoutMs = 5000) {
  return new Promise(resolve => {
    execFile(adb, ['-s', serial, 'shell', 'dumpsys window | grep -m1 mCurrentFocus='],
      {timeout: timeoutMs, maxBuffer: 4096, encoding: 'utf8'},
      (error, stdout) => {
        const owner = error ? undefined : /mCurrentFocus=Window\{\S+ \S+ ([^\s/}]+)/.exec(stdout)?.[1];
        resolve(owner === undefined ? 'unknown' : owner === appPackage ? 'app' : 'other');
      });
  });
}

// The words Android's input dispatcher uses for why it did or did not focus a
// requested window.
const requestResults = {OK: 'ok', NO_WINDOW: 'no-window', NOT_FOCUSABLE: 'not-focusable', NOT_VISIBLE: 'not-visible'};

// Printed after the dump, so an answer that was cut short is not read.
const dispatcherEnd = '9l-dispatcher-end';

/** What the input dispatcher focuses, and how it answered the latest request
 * to focus the app's window. The window manager can name the app as focused
 * (frontWindow) while the dispatcher focuses nothing, and only the dispatcher
 * decides where a touch goes (#276). `none` for a request is a reading too:
 * the whole block was seen and names no request for the app. An answer
 * without its end, or a block that is cut or cannot be read, is `unknown`. */
function parseDispatcher(text, appPackage) {
  const answer = String(text).trimEnd();
  if (!answer.endsWith(dispatcherEnd)) return {focus: 'unknown', request: 'unknown'};
  const lines = answer.slice(0, -dispatcherEnd.length).split('\n');
  const start = lines.findIndex(line => /^ *FocusRequests:/.test(line));
  let request = 'unknown';
  if (start >= 0 && /^ *FocusRequests: <none>\s*$/.test(lines[start])) request = 'none';
  else if (start >= 0) {
    let unread = false, mine;
    let at = start + 1;
    for (; /^ +displayId=/.test(lines[at] ?? ''); at++) {
      const found = /^ +displayId=[0-9]+, name='[0-9a-f]+ ([^ '/]+)[^']*' result='([A-Z_]+)'/.exec(lines[at]);
      if (!found) unread = true;
      else if (found[1] === appPackage) mine ??= requestResults[found[2]] ?? 'unknown';
    }
    // Another line of the dump after the entries proves the block ended
    // there and not at the filter's context (`--`) or the sample's end.
    const ended = /^ *[^\s-]/.test(lines[at] ?? '');
    request = mine ?? (ended && !unread ? 'none' : 'unknown');
  }
  return {focus: parseInputFocus(lines.join('\n'), appPackage), request};
}

/** The dispatcher's facts from the device; a failed read is `unknown`. */
function dispatcherFocus(adb, serial, appPackage, timeoutMs = 5000) {
  return new Promise(resolve => {
    execFile(adb, ['-s', serial, 'shell', `dumpsys input | grep -E -A8 "^ *(FocusedWindows|FocusRequests):"; echo ${dispatcherEnd}`],
      {timeout: timeoutMs, maxBuffer: 16384, encoding: 'utf8'},
      (error, stdout) => resolve(parseDispatcher(error ? '' : stdout, appPackage)));
  });
}

/** Measurement only (#276): after a test already failed because its relaunched
 * app never took input focus, whether one more launch brings it. The test's
 * outcome is decided and no control in the app is touched. `focused` and
 * `unfocused` are readings within the bound; `unread` when the last one
 * failed, came late or could not be read. `not-launched` is Android's answer,
 * `launch-unanswered` the lack of one. */
async function launchAgain(adb, serial, component, {launchMs = 15000, focusMs = 10000} = {}) {
  const started = Date.now();
  const ended = result => ({result, ms: Date.now() - started});
  const launch = await new Promise(resolve => {
    execFile(adb, ['-s', serial, 'shell', 'am', 'start', '-W', '-n', component], {timeout: launchMs, maxBuffer: 16384, encoding: 'utf8'},
      (error, stdout) => resolve(error ? 'launch-unanswered' : /^Status: ok\s*$/m.test(stdout) && !/^Error:/m.test(stdout) ? 'ok' : /^(Status|Error):/m.test(stdout) ? 'not-launched' : 'launch-unanswered'));
  });
  if (launch !== 'ok') return ended(launch);
  const until = Date.now() + focusMs;
  let slowest = 0;
  for (;;) {
    const sent = Date.now();
    const {focus} = await dispatcherFocus(adb, serial, component.split('/')[0], Math.max(1, Math.min(5000, until - sent)));
    const now = Date.now();
    if (now >= until) return ended('unread');
    if (focus === 'app') return ended('focused');
    slowest = Math.max(slowest, now - sent);
    if (now + 200 + slowest * 1.5 >= until) return ended(focus === 'unknown' ? 'unread' : 'unfocused');
    await delay(200);
    if (Date.now() >= until) return ended(focus === 'unknown' ? 'unread' : 'unfocused');
  }
}

/** The driver's own fixed-word reason behind a failed target step, and that
 * reason's cause (an open names its stage and keeps the specific reason as
 * the cause). Takes the thrown error or Playwright's copy of it, whose
 * messages start with the error's name. Any other text is left out. */
function driverReasons(error) {
  const own = value => /^(?:Error: )?9lives Android: ([a-z_]{1,80})$/.exec(typeof value?.message === 'string' ? value.message : '')?.[1];
  const driverReason = own(error?.cause), driverCause = driverReason && own(error.cause.cause);
  return {...(driverReason ? {driverReason} : {}), ...(driverCause ? {driverCause} : {})};
}

module.exports = {parseAppLog, readAppLog, frontWindow, parseDispatcher, dispatcherFocus, launchAgain, driverReasons};
