// Bounded readers of Android device state. They parse lines the driver
// already filtered on the device; nothing here keeps or returns the text.
// Every parser answers `unknown` when its markers are absent, so an
// unfamiliar Android build is reported as unknown, never guessed.

/** Keyguard and wakefulness markers from `dumpsys window` and `dumpsys power`. */
export const deviceStatePattern = 'mShowingLockscreen=|isStatusBarKeyguard=|(^| )showing=|mKeyguardShowing=|mDreamingLockscreen=|mInputRestricted=|mWakefulness=';
export type DeviceState = 'unlocked' | 'locked' | 'screen-off' | 'unknown';
export function parseDeviceState(text: string): DeviceState {
  const wakefulness = /mWakefulness=(\w+)/.exec(text)?.[1];
  if (wakefulness === 'Asleep' || wakefulness === 'Dozing') return 'screen-off';
  const markers = [...text.matchAll(/(?:^|[\s{,])(mShowingLockscreen|isStatusBarKeyguard|showing|mKeyguardShowing|mDreamingLockscreen|mInputRestricted)=(true|false)/g)];
  if (markers.length === 0) return 'unknown';
  return markers.some(([, , value]) => value === 'true') ? 'locked' : 'unlocked';
}

/** Window and focus markers from `dumpsys window windows`. */
export const windowPattern = 'Window #[0-9]+ Window\\{|mCurrentFocus=';
export type WindowState = {windows: number; focus: 'app' | 'foreign' | 'none' | 'unknown'};
/** Counts the windows titled with the app's package (its activity and its
 * dialogs; anonymous popups are not attributed) and classifies focus. */
export function parseWindows(text: string, appPackage: string): WindowState {
  const escaped = appPackage.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const windows = [...text.matchAll(new RegExp(`Window #[0-9]+ Window\\{[0-9a-f]+ u[0-9]+ ${escaped}(?:[/ }:]|$)`, 'gm'))].length;
  // One focus line per display: the app's focus on any display wins over
  // another display's, and a focused window over a display with none.
  const focus = [...text.matchAll(/mCurrentFocus=(null|Window\{[0-9a-f]+ u[0-9]+ ([^ /}]+)[^}]*\})/g)];
  if (!focus.length) return {windows, focus: 'unknown'};
  if (focus.some(line => line[2] === appPackage)) return {windows, focus: 'app'};
  return {windows, focus: focus.some(line => line[1] !== 'null') ? 'foreign' : 'none'};
}

/** The input dispatcher's focused windows, from `dumpsys input`: the windows
 * touches and keys go to. A window can be drawn, readable through
 * accessibility and focused by the window manager while the dispatcher has
 * not focused it yet; touches sent then never reach it (#276). */
export const inputFocusPattern = '^ *FocusedWindows:';
export type InputFocus = 'app' | 'other' | 'none' | 'unknown';
/** Classifies the dispatcher's focus: the app's window on any display wins,
 * then any other window; a block that names no window is `none`. Output
 * without the block, or with an entry that cannot be read, is `unknown`,
 * never a reading. */
export function parseInputFocus(text: string, appPackage: string): InputFocus {
  const lines = text.split('\n');
  const start = lines.findIndex(line => /^ *FocusedWindows:/.test(line));
  if (start < 0) return 'unknown';
  const owners: string[] = [];
  let unread = false;
  for (const line of lines.slice(start + 1)) {
    if (!/^ +displayId=/.test(line)) break;
    const window = /^ +displayId=[0-9]+, name='[0-9a-f]+ ([^ '/]+)/.exec(line);
    if (window) owners.push(window[1]);
    else unread = true;
  }
  if (owners.includes(appPackage)) return 'app';
  if (unread) return 'unknown';
  return owners.length ? 'other' : 'none';
}

function matchesComponent(value: string, pkg: string, activity: string) {
  const full = (name: string) => name.startsWith('.') ? pkg + name : name;
  const [owner, name, extra] = value.split('/');
  return owner === pkg && !!name && extra === undefined && full(name) === full(activity);
}

// The shell can exit successfully even for a rejected intent or an expired
// Android wait. Only a complete, unambiguous report can identify a late draw.
export function launchReport(output: string, expected?: {appPackage: string; activity: string}) {
  const lines = output.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  if (lines.some(line => /^(?:Error\b|Exception\b|SecurityException\b|Failure\b|java\.|android\.util\.AndroidException|adb:)/i.test(line)))
    return 'launch-rejected';
  const statuses = lines.filter(line => line.startsWith('Status:'));
  const [status] = statuses;
  if (statuses.length !== 1 || (status !== 'Status: ok' && status !== 'Status: timeout')) return 'launch-invalid-report';
  if (expected) {
    const targets = lines.filter(line => line.startsWith('Activity:'));
    if (targets.length !== 1 || !targets[0].startsWith('Activity: ') || lines.indexOf(status) >= lines.indexOf(targets[0]) ||
        lines.indexOf('Complete') <= lines.indexOf(targets[0]) || lines.lastIndexOf('Complete') !== lines.indexOf('Complete'))
      return 'launch-invalid-report';
    if (!matchesComponent(targets[0].slice('Activity: '.length), expected.appPackage, expected.activity)) return 'launch-activity-mismatch';
    // Never recover a delivery warning, partial output or an unfamiliar response.
    if (status === 'Status: timeout') {
      const fields = [...lines];
      if (fields[0].startsWith('Starting: Intent ')) fields.shift();
      fields.shift(); // Status
      if (/^LaunchState: (?:UNKNOWN \(-?\d{1,3}\)|COLD)$/.test(fields[0])) fields.shift();
      if (fields.shift() !== targets[0]) return 'launch-invalid-report';
      if (/^TotalTime: \d+$/.test(fields[0])) fields.shift();
      if (fields.length !== 2 || !/^WaitTime: \d+$/.test(fields[0]) || fields[1] !== 'Complete') return 'launch-invalid-report';
    }
  }
  return status === 'Status: ok' ? 'ok' : 'launch-am-timeout';
}

export function launchReported(output: string): boolean {
  return launchReport(output) === 'ok';
}

// API 35. Project only activity/process records and state flags on device.
// A later task's drawn flag must never qualify the top activity.
export const drawPattern = 'topResumedActivity=ActivityRecord[{][^}]+[}]|Hist +#[0-9]+: ActivityRecord[{][^}]+[}]|app=ProcessRecord[{][^}]+[}]|^ +state=[A-Z_]+|reportedDrawn=(true|false)';
export function launchDraw(output: string, pkg: string, activity: string) {
  const lines = output.split(/\r?\n/).map(line => line.trim());
  if (lines.at(-1) !== '9l-draw-end' || lines.filter(line => line.startsWith('topResumedActivity=')).length !== 1) return;
  const [top, hist, app, state, draw] = lines;
  const record = /^topResumedActivity=(ActivityRecord\{[a-f0-9]+ u0 (\S+) t\d+\})$/.exec(top);
  if (!record || !matchesComponent(record[2], pkg, activity) || /^Hist +#0: (.+)$/.exec(hist)?.[1] !== record[1]) return;
  const process = /^app=ProcessRecord\{[a-f0-9]+ \d+:([^/]+)\/u0a\d+\}$/.exec(app);
  if (process?.[1] !== pkg || state !== 'state=RESUMED' || !/^reportedDrawn=(true|false)$/.test(draw)) return;
  return {identity: record[1] + app, drawn: draw === 'reportedDrawn=true'};
}

/** The input method UiAutomator2's `hideKeyboard` capability selects on an
 * owned emulator. It draws no window, so it never covers the app, and it does
 * not consume Back: a Back sent to close it reaches the app instead. */
export const emptyIme = 'io.appium.settings/.EmptyIME';

/** Software keyboard visibility from `dumpsys input_method`: `mInputShown`,
 * except that the empty input method is never a shown keyboard, even while a
 * field has focus and Android reports it as shown. */
// API 35 prints the selected method as mCurMethodId; API 36 moved it into a
// per-user section as mSelectedMethodId. Either names the method in use.
export const imePattern = 'mInputShown=|mCurMethodId=|mSelectedMethodId=';
export type ImeState = 'shown' | 'hidden' | 'unknown';
export function parseIme(text: string): ImeState {
  const value = /mInputShown=(true|false)/.exec(text)?.[1];
  if (value === undefined) return 'unknown';
  if (/(?:^|\s)(?:mCurMethodId|mSelectedMethodId)=(\S+)/m.exec(text)?.[1] === emptyIme) return 'hidden';
  return value === 'true' ? 'shown' : 'hidden';
}

/** Physical displays from `dumpsys display`: the DisplayDeviceInfo lines carry
 * the physical id, size, density and power state; the logical DisplayInfo
 * lines carry the current app size and density after rotation and overrides. */
export const displayPattern = 'DisplayDeviceInfo\\{|mBaseDisplayInfo=|mOverrideDisplayInfo=';
export type DisplayInfo = {id: string; width: number; height: number; density: number; on: boolean};
export function parseDisplays(text: string): DisplayInfo[] {
  const displays: DisplayInfo[] = [];
  for (const [, body] of text.matchAll(/DisplayDeviceInfo\{([^\n]*)/g)) {
    const id = /uniqueId="?local:([0-9]{1,24})"?/.exec(body)?.[1];
    const size = /(?:^|[\s,])([0-9]{2,5}) x ([0-9]{2,5})(?:[\s,]|$)/.exec(body);
    const density = /density ([0-9]{2,4})(?:[\s,]|$)/.exec(body)?.[1];
    const state = /state (ON|OFF|DOZE|UNKNOWN|VR)(?:[\s,}]|$)/.exec(body)?.[1];
    // A device's cached `mInfo=DisplayDeviceInfo` repeats its top-level
    // record; the first record per physical id stands.
    if (!id || !size || !density || displays.some(display => display.id === id)) continue;
    displays.push({id, width: Number(size[1]), height: Number(size[2]), density: Number(density), on: state === 'ON'});
  }
  return displays;
}
/** The display to target: the one powered on when exactly one is. */
export function activeDisplay(displays: DisplayInfo[]): DisplayInfo | undefined {
  const on = displays.filter(display => display.on);
  return on.length === 1 ? on[0] : displays.length === 1 ? displays[0] : undefined;
}
/** Current logical layout per physical display id: the app size (which
 * follows rotation) and the effective density (which follows overrides).
 * An override entry replaces the base entry of the same display. */
export type LogicalDisplay = {width: number; height: number; density: number};
export function parseLogicalDisplays(text: string): Map<string, LogicalDisplay> {
  const logical = new Map<string, LogicalDisplay>();
  for (const [, kind, body] of text.matchAll(/(mBaseDisplayInfo|mOverrideDisplayInfo)=DisplayInfo\{([^\n]*)/g)) {
    const id = /uniqueId "local:([0-9]{1,24})"/.exec(body)?.[1];
    // Whole comma-delimited fields only: `largest app` and `smallest app`
    // carry the nominal range, not the current size.
    const app = /(?:^|, )app ([0-9]{2,5}) x ([0-9]{2,5})(?:,|$)/.exec(body);
    const density = /(?:^|, )density ([0-9]{2,4})(?:[\s,(]|$)/.exec(body)?.[1];
    if (!id || !app || !density || (kind === 'mBaseDisplayInfo' && logical.has(id))) continue;
    logical.set(id, {width: Number(app[1]), height: Number(app[2]), density: Number(density)});
  }
  return logical;
}

/** Fold posture from `dumpsys device_state`: the committed state's name. A
 * device without the service has no posture to report and is flat. */
export const posturePattern = 'Committed state:|mCommittedState=|No device state|not found|Can.t find service';
export const postures = ['opened', 'half-opened', 'closed', 'flat', 'unknown'] as const;
export type Posture = typeof postures[number];
export function parsePosture(text: string): Posture {
  if (/Can.t find service|not found|No device state/i.test(text) || text.trim() === '') return text.trim() === '' ? 'unknown' : 'flat';
  const name = /(?:Committed state:|mCommittedState=)[^\n]*?name='?([A-Z_]+)'?/.exec(text)?.[1];
  // The documented state names, matched exactly; anything else is unknown.
  return ({OPENED: 'opened', HALF_OPENED: 'half-opened', CLOSED: 'closed'} as Record<string, Posture>)[name ?? ''] ?? 'unknown';
}

/** Package version from `dumpsys package <pkg>`. Each field starts its own
 * (indented) line, so text inside another field's value never matches. */
export const packagePattern = 'versionCode=|versionName=';
export type PackageVersion = {versionCode: string; versionName: string};
export function parsePackageVersion(text: string): PackageVersion {
  const code = /^[ \t]*versionCode=([0-9]{1,10})(?:[ \t]|$)/m.exec(text)?.[1];
  const name = /^[ \t]*versionName=([A-Za-z0-9._+-]{1,64})[ \t]*$/m.exec(text)?.[1];
  return {versionCode: code ?? 'unknown', versionName: name ?? 'unknown'};
}
/** The first signer's certificate digest from `apksigner verify --print-certs`:
 * a complete output line, so a certificate DN quoting one never matches. */
export function parseSigner(text: string): string | undefined {
  return /^Signer #1 certificate SHA-256 digest: ([a-f0-9]{64})[ \t]*$/m.exec(text)?.[1];
}

/** The emulator's version: `emulator -version` (macOS prints the line on
 * stdout, Linux on stderr) or, when that command fails or prints none, the
 * emulator package's `Pkg.Revision`. An interruption (cancellation, the
 * deadline, a closed driver) propagates instead of falling back. */
export function parseEmulatorVersion(output: string): string | undefined {
  return /Android emulator version ([0-9]{1,3}(?:\.[0-9]{1,5}){0,3})/.exec(output)?.[1];
}
export function parsePackageRevision(properties: string): string | undefined {
  return /^Pkg\.Revision=([0-9]{1,3}(?:\.[0-9]{1,5}){0,3})\s*$/m.exec(properties)?.[1];
}
export async function emulatorVersion(run: () => Promise<string>, properties: () => Promise<string>, interrupted: () => void): Promise<string | undefined> {
  let version: string | undefined;
  try { version = parseEmulatorVersion(await run()); } catch { interrupted(); }
  return version ?? parsePackageRevision(await properties().catch(() => ''));
}

/** The AVD's device profile (`hw.device.name` in its config.ini), whose
 * emulation overlay the emulator enables a few seconds after Android reports
 * boot completed. Only a plain profile name is accepted. */
export function parseAvdDeviceName(config: string): string | undefined {
  return /^hw\.device\.name[ \t]*=[ \t]*([a-z0-9_]{1,64})[ \t]*$/m.exec(config)?.[1];
}

/** One read of the system configuration that relaunches activities when it
 * changes: the global configuration's sequence number and, for a named
 * device profile, whether its emulation overlay is listed and enabled. The
 * driver filters on the device: the configuration line, a marker, then the
 * overlay's own list line if present. */
export const configurationMarker = '9l-overlay';
export function configurationScript(device?: string): string {
  const overlay = device ? `cmd overlay list 2>/dev/null | grep -E "^ *\\[[ x]\\] com\\.android\\.internal\\.emulation\\.${device}\\$" | head -c 256` : 'true';
  return `dumpsys window 2>/dev/null | grep -E "^ *mGlobalConfiguration=" | head -c 2048; echo ${configurationMarker}; ${overlay}`;
}
export type ConfigurationState = {sequence: string; overlay: 'enabled' | 'disabled' | 'absent'};
export function parseConfigurationState(output: string, device?: string): ConfigurationState | undefined {
  const lines = output.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  const marker = lines.indexOf(configurationMarker);
  if (marker !== 1 || lines.lastIndexOf(configurationMarker) !== marker) return;
  const sequence = /^mGlobalConfiguration=\{.* s\.([0-9]{1,9})(?: [^{}]*)?\}$/.exec(lines[0])?.[1];
  if (!sequence) return;
  const rest = lines.slice(2);
  if (!device || rest.length === 0) return rest.length === 0 ? {sequence, overlay: 'absent'} : undefined;
  if (rest.length !== 1) return;
  const name = `com.android.internal.emulation.${device}`;
  if (rest[0] === `[x] ${name}`) return {sequence, overlay: 'enabled'};
  if (rest[0] === `[ ] ${name}`) return {sequence, overlay: 'disabled'};
  return;
}
