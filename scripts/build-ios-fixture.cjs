// Synthetic, local UIKit app. Compilation/signing output is never persisted.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {spawnSync}=require('node:child_process');
const {iosAppDigest}=require('../packages/playwright/dist/ios');
const root=path.resolve(__dirname,'..');
const modes=['healthy','defect','missing','ambiguous','label-only','biometric','login','isolation','restart','save-password'];
function command(file,args) {
  const result=spawnSync(file,args,{cwd:root,encoding:'utf8',timeout:120000,maxBuffer:1<<20});
  assert.equal(result.status,0,`${path.basename(file)} fixture command failed`);return result.stdout.trim();
}
assert.equal(process.platform,'darwin','iOS fixtures require Xcode on macOS');
const sdk=command('/usr/bin/xcrun',['--sdk','iphonesimulator','--show-sdk-path']);
const sdkVersion=command('/usr/bin/xcrun',['--sdk','iphonesimulator','--show-sdk-version']);
assert.match(sdkVersion,/^[0-9.]+$/);
const bundleId='dev.ninelives.iosfixture';
for(const mode of modes) {
  const directory=path.join(root,'.context/ios-fixture',mode),app=path.join(directory,'Finance.app');
  fs.rmSync(directory,{recursive:true,force:true});fs.mkdirSync(app,{recursive:true});
  fs.writeFileSync(path.join(app,'Info.plist'),`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>${bundleId}</string><key>CFBundleExecutable</key><string>Finance</string><key>CFBundleName</key><string>Finance</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleShortVersionString</key><string>1.0</string><key>CFBundleVersion</key><string>1</string><key>DTPlatformName</key><string>iphonesimulator</string><key>DTSDKName</key><string>iphonesimulator${sdkVersion}</string><key>MinimumOSVersion</key><string>18.5</string><key>UIDeviceFamily</key><array><integer>1</integer></array><key>CFBundleSupportedPlatforms</key><array><string>iPhoneSimulator</string></array><key>UIApplicationSceneManifest</key><dict>
<key>UIApplicationSupportsMultipleScenes</key><false/>
<key>UISceneConfigurations</key><dict><key>UIWindowSceneSessionRoleApplication</key><array><dict>
<key>UISceneConfigurationName</key><string>Default</string>
<key>UISceneDelegateClassName</key><string>SceneDelegate</string>
</dict></array></dict></dict>
<key>UILaunchScreen</key><dict/>${mode==='biometric'?'<key>NSFaceIDUsageDescription</key><string>Sign in to the fixture</string>':''}</dict></plist>`);
  const linker = [];
  if (mode === 'isolation' || mode === 'save-password') {
    // Simulated entitlements, read from the binary by the Simulator only. The
    // ad hoc signature carries no identity, team or profile. isolation needs an
    // application identifier for a private Keychain group. save-password names
    // an associated domain, for which iOS can offer to save a password: the
    // reserved .invalid name is never registered publicly, and developer mode
    // requests a direct lookup instead of Apple's association service.
    const entitlement = path.join(directory, 'fixture.plist');
    fs.writeFileSync(entitlement, `<plist version="1.0"><dict>
<key>application-identifier</key><string>TEST9LIVES.${bundleId}</string>
${mode === 'isolation' ? `<key>keychain-access-groups</key><array><string>TEST9LIVES.${bundleId}</string></array>`
    : '<key>com.apple.developer.team-identifier</key><string>TEST9LIVES</string><key>com.apple.developer.associated-domains</key><array><string>webcredentials:ninelives-fixture.invalid?mode=developer</string></array>'}
</dict></plist>`);
    linker.push('-Xlinker','-sectcreate','-Xlinker','__TEXT','-Xlinker','__entitlements','-Xlinker',entitlement);
  }
  command('/usr/bin/xcrun',['--sdk','iphonesimulator','clang','-arch',process.arch==='arm64'?'arm64':'x86_64','-isysroot',sdk,'-mios-simulator-version-min=18.5','-fobjc-arc','-framework','UIKit','-framework','Foundation','-framework','LocalAuthentication','-framework','UserNotifications','-framework','Security',...linker,...(mode==='save-password'?['-DSYSTEM_SAVE_SHEET']:[]),`-DFIXTURE_MODE=@"${mode}"`,'testdata/ios/Finance.m','-o',path.join(app,'Finance')]);
  // An answered sheet must come from iOS: this build cannot present one.
  if (mode === 'save-password') assert(!fs.readFileSync(path.join(app,'Finance')).includes('Save Password'), 'fixture imitates the system sheet');
  command('/usr/bin/codesign',['--force','--sign','-',app]);
  fs.writeFileSync(path.join(directory,'build.json'),JSON.stringify({app,bundleId,appSHA256:iosAppDigest(app)}));
}
console.log(`Built ${modes.length} private Simulator fixture variants`);
