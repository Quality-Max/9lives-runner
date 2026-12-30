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

/** The matching lines in order, at most 40, and how many did not match. */
function parseAppLog(text) {
  const events = [];
  let other = 0, truncated = false;
  for (const line of String(text).split('\n')) {
    if (!line) continue;
    if (!grammar.test(line)) { other++; continue; }
    if (events.length === maxEvents) { truncated = true; continue; }
    events.push(line);
  }
  return {log: 'read', events, ...(other ? {other} : {}), ...(truncated ? {truncated} : {})};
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

/** What the input dispatcher focuses, and how it answered the latest request
 * to focus the app's window: `none` when there is no such request. The window
 * manager can name the app as focused (frontWindow) while the dispatcher
 * focuses nothing, and only the dispatcher decides where a touch goes (#276). */
function parseDispatcher(text, appPackage) {
  const lines = String(text).split('\n');
  const start = lines.findIndex(line => /^ *FocusRequests:/.test(line));
  let request = start < 0 ? 'unknown' : 'none';
  for (const line of start < 0 ? [] : lines.slice(start + 1)) {
    const found = /^ +displayId=[0-9]+, name='[0-9a-f]+ ([^ '/]+)[^']*' result='([A-Z_]+)'/.exec(line);
    if (!found) break;
    if (found[1] === appPackage) { request = requestResults[found[2]] ?? 'unknown'; break; }
  }
  return {focus: parseInputFocus(String(text), appPackage), request};
}

/** The dispatcher's facts from the device; a failed read is `unknown`. */
function dispatcherFocus(adb, serial, appPackage, timeoutMs = 5000) {
  return new Promise(resolve => {
    execFile(adb, ['-s', serial, 'shell', 'dumpsys input | grep -E -A4 "^ *(FocusedWindows|FocusRequests):"'],
      {timeout: timeoutMs, maxBuffer: 16384, encoding: 'utf8'},
      (error, stdout) => resolve(parseDispatcher(error ? '' : stdout, appPackage)));
  });
}

/** Measurement only (#276): after a test already failed because its relaunched
 * app never took input focus, whether one more launch brings it. The test's
 * outcome is decided and no control in the app is touched. */
async function launchAgain(adb, serial, component, {launchMs = 15000, focusMs = 10000} = {}) {
  const started = Date.now();
  const launched = await new Promise(resolve => {
    execFile(adb, ['-s', serial, 'shell', 'am', 'start', '-W', '-n', component], {timeout: launchMs, maxBuffer: 16384, encoding: 'utf8'},
      (error, stdout) => resolve(!error && /^Status: ok\s*$/m.test(stdout)));
  });
  if (!launched) return {result: 'not-launched', ms: Date.now() - started};
  const until = Date.now() + focusMs;
  for (;;) {
    const {focus} = await dispatcherFocus(adb, serial, component.split('/')[0]);
    if (focus === 'app' || Date.now() >= until) return {result: focus === 'app' ? 'focused' : 'unfocused', ms: Date.now() - started};
    await delay(200);
  }
}

module.exports = {parseAppLog, readAppLog, frontWindow, parseDispatcher, dispatcherFocus, launchAgain};
