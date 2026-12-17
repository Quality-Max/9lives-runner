import { docsUrl } from '../../discovery';
import { demo, Guide, metadataFor, Sample, source } from '../guide';

const topic = {
  path: '/playwright-android',
  title: 'Test an Android app with Playwright Test | 9lives',
  heading: 'How do I test a native Android app without Appium?',
  description: 'Set up the experimental 9lives instrumentation driver on an Android emulator, build a sample APK and check a receipt with Playwright Test.',
};
export const metadata = metadataFor(topic);

export default function Android() {
  return <Guide topic={topic}>
    <p>Use the experimental 9lives instrumentation driver with an Android emulator. Playwright Test runs the TypeScript spec and <code>nativeAndroidTargetDriver</code> connects the app fixture to the Android agent.</p>
    <p><a href={docsUrl('/docs/native-android')}>Follow the native instrumentation quickstart →</a></p>
    <h2>Prepare the emulator</h2>
    <p>Start with the <a href={demo}>transfer project’s web setup</a> in the repository root. Install the matching CLI and SDK. Configure an API 35 virtual device and set <code>ANDROID_HOME</code>, <code>JAVA_HOME</code> and <code>NINELIVES_ANDROID_AVD</code> to match the <a href={source + 'docs/device-protocol.md#android-instrumentation'}>driver prerequisites</a>.</p>
    <Sample label="Build both Android fixtures">{`9l driver install android
9l driver doctor android
node scripts/build-android-fixture.cjs healthy
node scripts/build-android-fixture.cjs defect`}</Sample>
    <h2>What should fail?</h2>
    <p>Use the <a href={demo + '#run-the-same-assertion-twice'}>two-run example</a> with only <code>--target android:finance</code>. The healthy receipt reads “Sent $5 to Ada”. The defect shows “Sent $6 to Ada”. Confirm the failing operation is the text check. A device startup error would leave the amount untested.</p>
    <h2>Can I use a physical Android phone?</h2>
    <p>The native driver requires an emulator. The separate <a href={source + 'docs/android-driver.md'}>Appium and UiAutomator2 path</a> was qualified on documented emulators and one Android 17 phone. Broader device coverage remains unverified.</p>
    <p><a href="/research/android-visibility">Explore the Android timing data</a> · <a href="/research/transfer-defect">Inspect a blocked test and a failed assertion</a></p>
  </Guide>;
}
