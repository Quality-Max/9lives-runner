import { researchMetadata, Study, timings } from '../studies';
import { Comparison } from './comparison';

export const metadata = researchMetadata(timings);

export default function FlutterTimings() {
  return <Study study={timings}>
    <Comparison />
    <section>
      <h2>Where did the time go?</h2>
      <p>All ten Android activation attempts passed. The prototype finished the steps in a median of 21.7 seconds, compared with 52.5 for Appium Flutter. From launch to exit the medians were 55.2 and 57.6 seconds. The full command ranges overlapped at 54.0–58.3 and 57.3–57.8 seconds.</p>
      <p>9lives cold-booted an emulator for each invocation. Appium started a fresh session on a running emulator. Runner startup, session work and teardown also count toward the full command, so we can’t attribute the entire gap to boot time.</p>
      <p>Switch to Android login above and the order flips. The prototype finished its steps about 14 seconds sooner, yet the command finished 13.5 seconds later.</p>
    </section>
    <section>
      <h2>What changed across six flows?</h2>
      <p>The prototype had a shorter median for test steps in all 11 comparisons where both stacks passed at least once. Only three of those advantages survived timing the full command, all on Android. Activation was the only one with five passes on both sides.</p>
      <table>
        <caption>Completed runs across 120 attempts</caption>
        <thead><tr><th>Platform</th><th>9lives prototype</th><th>Appium</th></tr></thead>
        <tbody>
          <tr><th scope="row">Android</th><td>27/30</td><td>30/30</td></tr>
          <tr><th scope="row">iOS</th><td>30/30</td><td>25/30</td></tr>
        </tbody>
      </table>
      <p>The three failed Android prototype runs coincided with failed host connectivity checks and an app connectivity error. All five Appium XCUITest attempts to save and sign out on iOS timed out waiting for confirmation. We excluded that comparison from the timing counts. The cause remains open.</p>
    </section>
    <section>
      <h2>How we measured</h2>
      <p>We used one private Flutter app with a local backend on an M5 Pro Mac running macOS 27.2.1 and Xcode 27.2. We ran five attempts per stack and flow on an Android API 35 emulator and an iPhone 17 Simulator with iOS 26.5. The prototype created a fresh Simulator for each run. Appium used a running one.</p>
      <p>These experimental 9lives drivers came from a modified 0.9.0 trial. They used custom controls, a private adapter and host assistance. The tools ran in blocks, with Android Appium about two hours earlier. The results describe this setup only. Readers can check the calculations, but the app and adapter are private.</p>
      <details>
        <summary>Timer boundaries and CSV fields</summary>
        <p>Each run used a fresh account. Provisioning and Appium server startup were outside the command timer. <code>wall_s</code> measures the command directly through exit. <code>flow_ms</code> includes app and backend waits. It includes a module import for Appium and excludes an extra final assertion for the prototype.</p>
        <p>Waits and checks differed across stacks. Setup columns measure different operations. Adding their medians cannot reconstruct a full command. Blanks mark missing or unfinished timers. The x3 and x4 labels identify the Android and iOS prototypes. Attempt numbers are independent within each group.</p>
      </details>
      <a className="download" href="/research/flutter.csv" download>Download 120 Flutter attempts · CSV ↓</a>
    </section>
    <section>
      <h2>What did the released drivers do?</h2>
      <p>In a separate 0.10.0 series, login and onboarding passed 10/10 times on each platform. Android included a host gateway check. Broader trials completed just two of nine Android scenarios and two of eight applicable iOS scenarios, including a host-assisted deep link. We have no matching Appium control for the release.</p>
      <a className="download" href="/research/release-login.csv" download>Download 20 release login attempts · CSV ↓</a>
      <p>Before changing CI, we’d run a single scenario alongside the existing suite, match device startup policies and assertions, and randomize run order. We’d count every blocked attempt in the time it takes to get a correct verdict.</p>
    </section>
  </Study>;
}
