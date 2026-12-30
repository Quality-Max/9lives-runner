const {test} = require('node:test');
const assert = require('node:assert/strict');
const {parseDeviceState, parseWindows, parseIme} = require('../dist/android-device');

// Excerpts shaped like the filtered dumpsys lines; the driver never keeps them.
test('keyguard and wakefulness markers classify the device without guessing', () => {
  assert.equal(parseDeviceState('    KeyguardServiceDelegate\n      showing=true occluded=false\n    mInputRestricted=true\nmWakefulness=Awake'), 'locked');
  assert.equal(parseDeviceState('      showing=false aodShowing=false\n    mInputRestricted=false\nmWakefulness=Awake'), 'unlocked');
  assert.equal(parseDeviceState('mShowingLockscreen=true mDreamingLockscreen=false'), 'locked');
  assert.equal(parseDeviceState('isStatusBarKeyguard=false mKeyguardShowing=false'), 'unlocked');
  // aodShowing alone is not a keyguard marker.
  assert.equal(parseDeviceState('aodShowing=true'), 'unknown');
  assert.equal(parseDeviceState('      showing=false aodShowing=true\nmWakefulness=Dozing'), 'screen-off');
  assert.equal(parseDeviceState('mWakefulness=Asleep'), 'screen-off');
  assert.equal(parseDeviceState(''), 'unknown');
  assert.equal(parseDeviceState('mWakefulness=Awake'), 'unknown');
});

// The driver filters dumpsys on the device with deviceStatePattern; the
// parser must see the standalone keyguard line that filter keeps.
test('the on-device filter keeps every line the keyguard parser needs', () => {
  const {deviceStatePattern} = require('../dist/android-device');
  const filter = text => text.split('\n').filter(line => new RegExp(deviceStatePattern).test(line)).join('\n');
  const locked = ['WINDOW MANAGER POLICY STATE (dumpsys window policy)', '    KeyguardServiceDelegate', '      showing=true', '      occluded=false', '    mAodShowing=false', 'POWER MANAGER (dumpsys power)', '  mWakefulness=Awake'].join('\n');
  assert.equal(parseDeviceState(filter(locked)), 'locked');
  assert.equal(parseDeviceState(filter(locked.replace('showing=true', 'showing=false'))), 'unlocked');
  assert.equal(parseDeviceState(filter('    KeyguardServiceDelegate\n      aodShowing=true\n  mWakefulness=Awake')), 'unknown');
});

test('app windows are counted by package and focus is classified', () => {
  const text = [
    '  Window #0 Window{1a2b3c u0 NavigationBar0}:',
    '  Window #1 Window{4d5e6f u0 com.example.app/com.example.app.MainActivity}:',
    '  Window #2 Window{7a8b9c u0 com.example.app/com.example.app.MainActivity}:',
    '  Window #3 Window{0d1e2f u0 com.example.apple/com.example.apple.Main}:',
    '  Window #4 Window{3a4b5c u0 InputMethod}:',
    '  mCurrentFocus=Window{7a8b9c u0 com.example.app/com.example.app.MainActivity}',
  ].join('\n');
  assert.deepEqual(parseWindows(text, 'com.example.app'), {windows: 2, focus: 'app'});
  assert.deepEqual(parseWindows(text.replace(/mCurrentFocus=.*/, 'mCurrentFocus=Window{aa u0 com.android.systemui/.Dialog}'), 'com.example.app'), {windows: 2, focus: 'foreign'});
  assert.deepEqual(parseWindows(text.replace(/mCurrentFocus=.*/, 'mCurrentFocus=null'), 'com.example.app'), {windows: 2, focus: 'none'});
  assert.deepEqual(parseWindows('  Window #1 Window{4d5e6f u0 com.example.app/com.example.app.MainActivity}:', 'com.example.app'), {windows: 1, focus: 'unknown'});
  assert.deepEqual(parseWindows('', 'com.example.app'), {windows: 0, focus: 'unknown'});
  // API 35 (emulator, 2026-11-02): `dumpsys window windows` has no focus line;
  // the filtered `dumpsys window displays` that follows it carries one.
  const api35 = [
    '  Window #8 Window{5ff890f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:',
    '  Window #9 Window{cf8af0f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:',
    '  Window #10 Window{7601ca0 u0 com.android.systemui.wallpapers.ImageWallpaper}:',
    '  mCurrentFocus=Window{5ff890f u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}',
  ].join('\n');
  assert.deepEqual(parseWindows(api35, 'dev.ninelives.fixture'), {windows: 2, focus: 'app'});
  // A folded phone (API 37, 2026-11-02): one focus line per display, the
  // powered-off inner display first with none. The app's focus wins.
  const folded = ['  Window #14 Window{b95f91 u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}:', '  mCurrentFocus=null',
    '  mCurrentFocus=Window{b95f91 u0 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity}'].join('\n');
  assert.deepEqual(parseWindows(folded, 'dev.ninelives.fixture'), {windows: 1, focus: 'app'});
  assert.deepEqual(parseWindows(folded.replace(/u0 dev[^\n]*MainActivity\}$/m, 'u0 com.android.systemui/.Dialog}'), 'dev.ninelives.fixture'), {windows: 1, focus: 'foreign'});
  assert.deepEqual(parseWindows('  mCurrentFocus=null\n  mCurrentFocus=null', 'dev.ninelives.fixture'), {windows: 0, focus: 'none'});
});

test('keyboard visibility reads mInputShown, and the empty input method as hidden', () => {
  assert.equal(parseIme('  mInputShown=true mImeWindowVis=0x2'), 'shown');
  assert.equal(parseIme('  mInputShown=false'), 'hidden');
  assert.equal(parseIme('mImeWindowVis=0x0'), 'unknown');
  // The empty input method an owned emulator runs draws no window: a focused
  // field leaves it reported as shown, but nothing covers the app, and a Back
  // to close it would reach the app.
  assert.equal(parseIme('  mCurMethodId=io.appium.settings/.EmptyIME\n  mInputShown=true'), 'hidden');
  assert.equal(parseIme('  mCurMethodId=io.appium.settings/.EmptyIME\n  mInputShown=false'), 'hidden');
  // API 36 names the selected method mSelectedMethodId, in a per-user section.
  assert.equal(parseIme('      mSelectedMethodId=io.appium.settings/.EmptyIME\n      mInputShown=true'), 'hidden');
  assert.equal(parseIme('      mSelectedMethodId=com.google.android.inputmethod.latin/com.android.inputmethod.latin.LatinIME\n      mInputShown=true'), 'shown');
  assert.equal(parseIme('  mCurMethodId=io.appium.settings/.EmptyIME'), 'unknown');
  // Any other method, including another Appium one, keeps its reading.
  assert.equal(parseIme('  mCurMethodId=com.google.android.inputmethod.latin/com.android.inputmethod.latin.LatinIME\n  mInputShown=true'), 'shown');
  assert.equal(parseIme('  mCurMethodId=io.appium.settings/.UnicodeIME\n  mInputShown=true'), 'shown');
  assert.equal(parseIme('  mCurMethodId=io.appium.settings/.EmptyIMEx\n  mInputShown=true'), 'shown');
});

const {parseDisplays, activeDisplay, parsePosture} = require('../dist/android-device');

test('physical displays are read with id, size, density and power state; the active one is the single powered display', () => {
  const inner = 'DisplayDeviceInfo{"Built-in Screen": uniqueId="local:4619827259835644672", 1812 x 2176, modeId 1, defaultModeId 1, supportedModes [...], colorMode 0, supportedColorModes [0], hdrCapabilities ..., allmSupported false, gameContentTypeSupported false, density 374, 374.0 x 374.0 dpi, appVsyncOff 1000000, presDeadline 11111111, touch INTERNAL, rotation 0, type INTERNAL, address {port=0, model=...}, deviceProductInfo ..., state ON, frameRateOverride ..., brightnessMinimum 0.0, brightnessMaximum 1.0, brightnessDefault 0.4, FLAG_DEFAULT_DISPLAY, FLAG_ROTATES_WITH_CONTENT, FLAG_SECURE, FLAG_SUPPORTS_PROTECTED_BUFFERS, FLAG_TRUSTED}';
  const cover = 'DisplayDeviceInfo{"Built-in Screen": uniqueId="local:4619827259835644673", 904 x 2316, modeId 2, density 420, state OFF, FLAG_ROTATES_WITH_CONTENT}';
  const displays = parseDisplays([inner, cover].join('\n'));
  assert.deepEqual(displays, [
    {id: '4619827259835644672', width: 1812, height: 2176, density: 374, on: true},
    {id: '4619827259835644673', width: 904, height: 2316, density: 420, on: false},
  ]);
  assert.equal(activeDisplay(displays).id, '4619827259835644672');
  assert.equal(activeDisplay(parseDisplays([inner.replace('state ON', 'state OFF'), cover.replace('state OFF', 'state ON')].join('\n'))).id, '4619827259835644673');
  assert.equal(activeDisplay(parseDisplays([inner, cover.replace('state OFF', 'state ON')].join('\n'))), undefined, 'two powered displays cannot be chosen between');
  assert.equal(activeDisplay(parseDisplays(cover)).id, '4619827259835644673', 'a single display is the target whatever its state');
  assert.deepEqual(parseDisplays('DisplayDeviceInfo{"Overlay #1": uniqueId="overlay:1", 1080 x 1920, density 320, state ON}'), [], 'only local displays');
  assert.deepEqual(parseDisplays(''), []);
  // A device's cached mInfo= record repeats its top-level one: one display, still choosable.
  const repeated = parseDisplays([inner, cover, `      mInfo=${inner}`].join('\n'));
  assert.equal(repeated.length, 2);
  assert.equal(activeDisplay(repeated).id, '4619827259835644672');
});

test('fold posture comes from the committed device state only', () => {
  assert.equal(parsePosture("  Committed state: DeviceState{identifier=2, name='OPENED', app_accessible=true}"), 'opened');
  assert.equal(parsePosture("  Committed state: DeviceState{identifier=1, name='HALF_OPENED'}"), 'half-opened');
  assert.equal(parsePosture('mCommittedState=DeviceState{identifier=0, name=CLOSED}'), 'closed');
  assert.equal(parsePosture("Committed state: DeviceState{identifier=4, name='REAR_DISPLAY'}"), 'unknown');
  assert.equal(parsePosture("Committed state: DeviceState{identifier=3, name='UNFOLDED'}"), 'unknown', 'no substring matching');
  assert.equal(parsePosture("Committed state: DeviceState{identifier=5, name='FOLDED'}"), 'unknown');
  assert.equal(parsePosture("Can't find service: device_state"), 'flat');
  assert.equal(parsePosture(''), 'unknown');
});

const {parsePackageVersion, parseSigner} = require('../dist/android-device');

test('package versions and the signer digest are read from tool output only', () => {
  assert.deepEqual(parsePackageVersion('    versionCode=29 minSdk=24 targetSdk=35\n    versionName=1.4.0\n'), {versionCode: '29', versionName: '1.4.0'});
  assert.deepEqual(parsePackageVersion('    versionName=1.4.0 (debug)\n'), {versionCode: 'unknown', versionName: 'unknown'});
  assert.deepEqual(parsePackageVersion(''), {versionCode: 'unknown', versionName: 'unknown'});
  assert.equal(parseSigner(`Signer #1 certificate DN: CN=9l Synthetic Fixture\nSigner #1 certificate SHA-256 digest: ${'f'.repeat(64)}\nSigner #1 certificate SHA-1 digest: ${'1'.repeat(40)}`), 'f'.repeat(64));
  assert.equal(parseSigner('DOES NOT VERIFY'), undefined);
  // A certificate DN quoting a digest line cannot supply the signer.
  assert.equal(parseSigner(`Signer #1 certificate DN: CN=Signer #1 certificate SHA-256 digest: ${'e'.repeat(64)}\nSigner #1 certificate SHA-256 digest: ${'f'.repeat(64)}`), 'f'.repeat(64));
  assert.equal(parseSigner(`Signer #1 certificate DN: CN=Signer #1 certificate SHA-256 digest: ${'e'.repeat(64)}`), undefined);
  // A field only counts at the start of its own line.
  assert.deepEqual(parsePackageVersion('    versionName=debug versionName=1.4.0\n'), {versionCode: 'unknown', versionName: 'unknown'});
  assert.deepEqual(parsePackageVersion('    versionName=build-versionCode=28\n'), {versionCode: 'unknown', versionName: 'unknown'});
  assert.deepEqual(parsePackageVersion('    flags=[ versionCode=28 ]\n    versionName=1.4.0\n'), {versionCode: 'unknown', versionName: '1.4.0'});
});

const {parseLogicalDisplays} = require('../dist/android-device');

test('the logical layout follows rotation and density overrides, per physical display', () => {
  const base = '    mBaseDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0", FLAG_TRUSTED, real 1080 x 2400, largest app 1080 x 2400, smallest app 1080 x 2400, mode 1, rotation 0, state ON, type INTERNAL, uniqueId "local:4619827259835644672", app 1080 x 2400, density 420 (420.0 x 420.0) dpi, layerStack 0}';
  const override = '    mOverrideDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0", FLAG_TRUSTED, real 2400 x 1080, largest app 2400 x 1080, smallest app 2400 x 1080, mode 1, rotation 1, state ON, type INTERNAL, uniqueId "local:4619827259835644672", app 2400 x 1080, density 440 (440.0 x 440.0) dpi, layerStack 0}';
  assert.deepEqual([...parseLogicalDisplays(base).entries()], [['4619827259835644672', {width: 1080, height: 2400, density: 420}]]);
  assert.deepEqual(parseLogicalDisplays([base, override].join('\n')).get('4619827259835644672'), {width: 2400, height: 1080, density: 440});
  assert.deepEqual(parseLogicalDisplays([override, base].join('\n')).get('4619827259835644672'), {width: 2400, height: 1080, density: 440}, 'the override wins whatever the order');
  assert.equal(parseLogicalDisplays('mBaseDisplayInfo=DisplayInfo{"Overlay", uniqueId "overlay:1", app 100 x 100, density 160}').size, 0);
  // The current app size, not the nominal largest/smallest range before it.
  const portrait = '    mOverrideDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0", FLAG_TRUSTED, real 1080 x 2400, largest app 2400 x 2400, smallest app 1080 x 1080, mode 1, rotation 0, state ON, type INTERNAL, uniqueId "local:4619827259835644672", app 1080 x 2265, density 420 (420.0 x 420.0) dpi, layerStack 0}';
  assert.deepEqual(parseLogicalDisplays(portrait).get('4619827259835644672'), {width: 1080, height: 2265, density: 420});
});

const {emulatorVersion, parseEmulatorVersion, parsePackageRevision} = require('../dist/android-device');

test('the emulator version comes from -version on either stream, else the package revision', async () => {
  const properties = 'Pkg.UserSrc=false\nPkg.Revision=37.2.13\nPkg.Path=emulator\n';
  const ok = () => {};
  // macOS prints it on stdout, Linux among INFO lines on stderr: the full version is kept.
  assert.equal(await emulatorVersion(async () => 'Android emulator version 37.2.13.0 (build_id 16740729) (CL:N/A)', async () => properties, ok), '37.2.13.0');
  assert.equal(await emulatorVersion(async () => 'INFO         | Android emulator version 37.2.13.0 (build_id 16740729)', async () => properties, ok), '37.2.13.0');
  // A nonzero exit, a timeout (both reject) or no version line falls back to the package revision.
  assert.equal(await emulatorVersion(async () => { throw new Error('exit 1'); }, async () => properties, ok), '37.2.13');
  assert.equal(await emulatorVersion(async () => '', async () => properties, ok), '37.2.13');
  // Missing or malformed properties leave the version unknown, so open rejects.
  assert.equal(await emulatorVersion(async () => '', async () => { throw new Error('ENOENT'); }, ok), undefined);
  for (const bad of ['Pkg.Revision=', 'Pkg.Revision=latest', 'Pkg.Revision=37.2.13-rc1', 'Revision=37.2.13']) {
    assert.equal(await emulatorVersion(async () => '', async () => bad, ok), undefined, bad);
  }
  // Cancellation, the deadline or a closed driver propagates instead of falling back.
  const stop = () => { throw new Error('9lives Android: runtime_unavailable'); };
  await assert.rejects(emulatorVersion(async () => { throw new Error('aborted'); }, async () => properties, stop), /runtime_unavailable/);
  assert.equal(parseEmulatorVersion('Android emulator version 37.2.13.0.1.2'), '37.2.13.0');
  assert.equal(parsePackageRevision(properties), '37.2.13');
});

// `dumpsys input` on API 35 after a reset, filtered as the driver filters it
// (grep -A4 on the FocusedWindows header).
test('the input dispatcher focus names the app, another window, none or unknown', () => {
  const {parseInputFocus, inputFocusPattern} = require('../dist/android-device');
  const focused = owner => `  FocusedWindows:\n    displayId=0, name='b1216c3 ${owner}'\n  FocusRequests:\n    displayId=0, name='b1216c3 ${owner}' result='OK'\n`;
  assert.equal(parseInputFocus(focused('dev.ninelives.fixture/dev.ninelives.fixture.MainActivity'), 'dev.ninelives.fixture'), 'app');
  assert.equal(parseInputFocus(focused('com.google.android.apps.nexuslauncher/com.google.android.apps.nexuslauncher.NexusLauncherActivity'), 'dev.ninelives.fixture'), 'other');
  // A system window titled without a package path, and a package that only shares a prefix.
  assert.equal(parseInputFocus(focused('NotificationShade'), 'dev.ninelives.fixture'), 'other');
  assert.equal(parseInputFocus(focused('dev.ninelives.fixture.other/x.Main'), 'dev.ninelives.fixture'), 'other');
  // The app on any display wins; a header with no window line is none.
  assert.equal(parseInputFocus(`  FocusedWindows:\n    displayId=2, name='a1 other.app/x.Main'\n    displayId=0, name='b2 dev.ninelives.fixture/dev.ninelives.fixture.MainActivity'\n`, 'dev.ninelives.fixture'), 'app');
  assert.equal(parseInputFocus('  FocusedWindows: <none>\n  FocusRequests: <none>\n', 'dev.ninelives.fixture'), 'none');
  assert.equal(parseInputFocus('  FocusedWindows:\n  FocusRequests:\n', 'dev.ninelives.fixture'), 'none');
  // An entry that was cut or cannot be read is no absence of focus.
  assert.equal(parseInputFocus("  FocusedWindows:\n    displayId=0, name='b1216", 'dev.ninelives.fixture'), 'unknown');
  // Without the block, nothing was read.
  assert.equal(parseInputFocus('', 'dev.ninelives.fixture'), 'unknown');
  assert.equal(parseInputFocus('  FocusedApplications:\n    displayId=0, name=\'ActivityRecord{9fd10d2 u0 dev.ninelives.fixture/.MainActivity t10}\'\n', 'dev.ninelives.fixture'), 'unknown');
  assert.ok(new RegExp(inputFocusPattern, 'm').test('  FocusedWindows:'));
});

test('a relaunch counts only when am start reports it', () => {
  const {launchReported} = require('../dist/android-device');
  const intent = 'Starting: Intent { act=android.intent.action.MAIN cat=[android.intent.category.LAUNCHER] cmp=dev.ninelives.fixture/.MainActivity }';
  assert.equal(launchReported(`${intent}\nStatus: ok\nLaunchState: COLD\nActivity: dev.ninelives.fixture/.MainActivity\nTotalTime: 523\nWaitTime: 530\nComplete`), true);
  assert.equal(launchReported(`${intent}\nWarning: Activity not started, intent has been delivered to currently running top-most instance.\nStatus: ok\nLaunchState: UNKNOWN (0)\nActivity: dev.ninelives.fixture/.MainActivity\nWaitTime: 12\nComplete`), true);
  assert.equal(launchReported(`${intent}\nStatus: timeout\nLaunchState: UNKNOWN (0)\nComplete`), false);
  assert.equal(launchReported(`${intent}\nError: Activity class {dev.ninelives.fixture/dev.ninelives.fixture.MainActivity} does not exist.`), false);
  assert.equal(launchReported(`${intent}\nError: Activity not started, unknown error code -96\nStatus: ok`), false);
  assert.equal(launchReported(''), false);
});

test('only an unambiguous am wait for the requested component qualifies for a late draw check', () => {
  const {launchReport} = require('../dist/android-device');
  const {validTargetSetup} = require('../dist/target-setup');
  const target = {appPackage: 'dev.ninelives.fixture', activity: '.MainActivity'};
  const late = 'Status: timeout\nLaunchState: UNKNOWN (-1)\nActivity: dev.ninelives.fixture/dev.ninelives.fixture.MainActivity\nWaitTime: 10500\nComplete';
  assert.equal(launchReport(late, target), 'launch-am-timeout');
  assert.equal(launchReport(late.replace('timeout', 'ok'), target), 'ok');
  for (const [report, reason] of [
    [late.replace('fixture/', 'fixture.other/'), 'launch-activity-mismatch'],
    [late.replace('UNKNOWN (-1)', 'HOT'), 'launch-invalid-report'],
    ['Warning: Activity not started\n' + late, 'launch-invalid-report'],
    [late.replace('10500', 'unreadable'), 'launch-invalid-report'],
    [late + '\nError type 3', 'launch-rejected'],
    [late + '\n  java.lang.SecurityException: private', 'launch-rejected'],
    [late.replace('timeout', 'ok') + '\nStatus: timeout', 'launch-invalid-report'],
    [late.replace('timeout', 'ok').replace('Complete', ''), 'launch-invalid-report'],
  ]) {
    assert.equal(launchReport(report, target), reason);
    const setup = {stage: 'open', phase: 'launch', classification: 'unknown', reason};
    assert.ok(validTargetSetup(setup));
    assert.ok(!validTargetSetup({...setup, phase: 'focus'}));
    assert.ok(!validTargetSetup({...setup, reason: 'launch-private'}));
  }
});

const {parseAvdDeviceName, parseConfigurationState, configurationScript} = require('../dist/android-device');
const config = (s) => `  mGlobalConfiguration={1.0 310mcc260mnc [en_US] ldltr sw411dp w411dp h914dp 420dpi nrml long port finger -keyb/v/h -nav/h winConfig={ mBounds=Rect(0, 0 - 1080, 2400) mRotation=ROTATION_0} as.3 s.${s} fontWeightAdjustment=0}`;

test('the AVD device profile is a plain name or nothing', () => {
  assert.equal(parseAvdDeviceName('hw.device.manufacturer=Google\nhw.device.name=pixel_6\n'), 'pixel_6');
  assert.equal(parseAvdDeviceName('hw.device.name = pixel_9_pro_fold\r\n'), 'pixel_9_pro_fold');
  assert.equal(parseAvdDeviceName('hw.device.name=pixel_6;reboot\n'), undefined);
  assert.equal(parseAvdDeviceName('hw.device.name=Nexus 5\n'), undefined);
  assert.equal(parseAvdDeviceName(''), undefined);
});

test('the configuration read names its sequence and the profile overlay, or nothing', () => {
  assert.deepEqual(parseConfigurationState(`${config(64)}\n9l-overlay\n[x] com.android.internal.emulation.pixel_6\n`, 'pixel_6'), {sequence: '64', overlay: 'enabled'});
  assert.deepEqual(parseConfigurationState(`${config(36)}\n9l-overlay\n[ ] com.android.internal.emulation.pixel_6\n`, 'pixel_6'), {sequence: '36', overlay: 'disabled'});
  // An image without the profile's overlay waits on the configuration alone.
  assert.deepEqual(parseConfigurationState(`${config(20)}\n9l-overlay\n`, 'pixel_6'), {sequence: '20', overlay: 'absent'});
  assert.deepEqual(parseConfigurationState(`${config(20)}\n9l-overlay\n`), {sequence: '20', overlay: 'absent'});
  // Missing, repeated or foreign lines are unreadable, never settled.
  assert.equal(parseConfigurationState('9l-overlay\n', 'pixel_6'), undefined);
  assert.equal(parseConfigurationState(`${config(20)}\n`, 'pixel_6'), undefined);
  assert.equal(parseConfigurationState(`${config(20)}\n${config(21)}\n9l-overlay\n`, 'pixel_6'), undefined);
  assert.equal(parseConfigurationState(`${config(20)}\n9l-overlay\n[x] com.android.internal.emulation.pixel_7\n`, 'pixel_6'), undefined);
  assert.equal(parseConfigurationState(`${config(20)}\n9l-overlay\n[x] com.android.internal.emulation.pixel_6\n`), undefined);
  assert.equal(parseConfigurationState('  mGlobalConfiguration={1.0 ?mcc0mnc}\n9l-overlay\n'), undefined);
  // The device filter is a fixed shape the profile name cannot escape.
  assert.match(configurationScript('pixel_6'), /emulation\\.pixel_6\\\$" \| head -c 256$/);
  assert.doesNotMatch(configurationScript(), /overlay list/);
  assert.doesNotMatch(configurationScript('pixel_6'), /'/);
});
