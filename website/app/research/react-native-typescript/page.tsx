import { researchMetadata, Study, nativeTS } from '../studies';
import { results, pairs, scheduled, wins } from './results';

export const metadata = researchMetadata(nativeTS);

const metrics = [
  ['Flow median', 'median'], ['Flow p90', 'p90'], ['First after boot', 'first'],
  ['Later in session', 'later'], ['A · failed subset', 'a'], ['B · retry all', 'b'],
  ['Four flows with setup', 'suite'],
] as const;

export default function TypeScriptComparison() {
  const [sdk, wdio] = results;
  return <Study study={nativeTS}>
    <section className="experiment" aria-labelledby="speed">
      <h2 id="speed">Time inside the app</h2>
      <p className="key">Median · matched scenarios · shorter is faster</p>
      {results.map(r => <div className="reading" key={r.tool}>
        <span>{r.tool}</span>
        <div><i style={{width: 100 * r.median / Math.max(sdk.median, wdio.median) + '%'}} /></div>
        <strong>{r.median.toFixed(2)} s</strong>
      </div>)}
      <p>9lives took less time in {wins} of {pairs.length} matched pairs. Across all {scheduled} scheduled scenarios per tool, 9lives verified {sdk.passed} and Appium with WebdriverIO verified {wdio.passed}. Only blocks completed by both contribute to the chart.</p>
    </section>
    <section>
      <h2>Which clock matters?</h2>
      <p>In block 2, the second 9lives flow signed in and the guide passed its visibility check. The tap to dismiss it failed. Two later flows could not start. The logs do not establish why the tap failed. We kept the failed and unstarted slots in the counts and excluded that entire block from both timing samples.</p>
      <p>We timed the journey from focus on the email field until the sign-in form returned after session expiry. For a CI job we also timed a cold boot, setup and all four journeys through process exit.</p>
      <table>
        <caption>Android emulator · seconds</caption>
        <thead><tr><th>Measurement</th><th>9lives</th><th>Appium + WebdriverIO</th></tr></thead>
        <tbody>
          <tr><th scope="row">Verified flows</th>{results.map(r => <td key={r.tool}>{r.passed}/{scheduled}</td>)}</tr>
          {metrics.map(([label, key]) => <tr key={key}><th scope="row">{label}</th>
            {results.map(r => <td key={r.tool}>{r[key].toFixed(2)}</td>)}</tr>)}
        </tbody>
      </table>
      <p>Each stack had four cold starts. The next three flows shared that emulator and started new sessions in the app. A slow first flow can change the p90 considerably in this small sample.</p>
      <details>
        <summary>Inspect all {pairs.length} matched pairs</summary>
        <table>
          <caption>Block, slot and scenario · seconds</caption>
          <thead><tr><th>Pair</th><th>9lives</th><th>Appium + WebdriverIO</th></tr></thead>
          <tbody>{pairs.map(([block,slot,scenario,a,b]) =>
            <tr key={block + '-' + slot}><th scope="row">{block}.{slot} · {scenario}</th><td>{a.toFixed(2)}</td><td>{b.toFixed(2)}</td></tr>)}</tbody>
        </table>
      </details>
      <a className="download" href="/research/react-native-typescript.csv" download>Download all 32 scheduled flows · CSV ↓</a>
    </section>
    <section>
      <h2>What did each test check?</h2>
      <p>The shared sequence signs in, dismisses a guide, opens a failed run and checks the original result. A reruns the failed subset. B handles a controlled HTTP 503, retries the list and reruns the whole suite. Both check the new run ID, status and counts, then verify the sign-in screen after HTTP 401.</p>
      <p>We used the same test IDs and a visibility check before each tap. A complete block per tool includes 42 text checks, 38 visibility checks and eight field fills. The audit also checked the HTTP sequence and app timestamps. The 9lives CLI had to validate the Playwright execution receipt.</p>
      <h3>9lives · Playwright Test</h3>
      <pre><code>{`const el = app.getByTestId(id);
await el.toBeVisible(12000);
await el.tap({timeoutMs: 12000});`}</code></pre>
      <h3>Appium · WebdriverIO</h3>
      <pre><code>{`const el = driver.$('id=' + id);
await el.waitForDisplayed({timeout: 12000});
await el.click();`}</code></pre>
      <p>These are the tap helpers. The 9lives test uses the public <code>createTargetTest</code> fixture and <code>toHaveText</code>. WebdriverIO uses <code>setValue</code> and polls <code>getText</code> with <code>waitUntil</code>. WebdriverIO also uses a 12-second implicit element timeout, so a failed lookup can extend an explicit wait. The two stacks have different polling and driver costs.</p>
      <a href="https://github.com/Quality-Max/9lives-runner/blob/main/demo/transfer/README.md">Try the public transfer example ↗</a>
    </section>
    <section>
      <h2>How we ran it</h2>
      <p>We used 9lives CLI and @9l/playwright 0.10.0, Playwright Test 1.66.0, Appium 3.8.0, UiAutomator2 8.7.0 and WebdriverIO 10.2.0. Both stacks used an ARM64 Android API 35 emulator with SwiftShader on one Apple M5 Pro. The instrumented React Native 0.81.5 app used synthetic accounts and a local HTTP service with SQLite.</p>
      <p>Both tools ran ABBA, BAAB, ABBA and BAAB. The SDK went first in blocks 1 and 4. We kept every scheduled row and used only complete paired blocks for timing. No failed test was retried. One preliminary SDK test without the visibility check stopped at the guide. After adding the check to both stacks, one two-flow pilot per stack passed. We excluded all three setup trials.</p>
      <p>The SDK starts and closes its emulator inside the process. The Appium harness starts the emulator before launching the server and closes it after the process exits. The full timer includes boot for both and emulator teardown only for 9lives. The app clock excludes the final assertion, which still had to pass.</p>
      <p>We maintain 9lives. This comparison covers one private test build, two journeys and a local backend. The CSV lets you check the calculations. The app and its service are private. Device fleets, iOS, production networks and other wait policies need separate measurements.</p>
      <details>
        <summary>How to read the CSV</summary>
        <p>Each row is one slot. The tool codes are sdk for 9lives and wdio for Appium with WebdriverIO. Filter on matched = 1 for timing. Compare flow_s within block and slot. The layout_s interval starts at the previous sign-in form layout. For suite_s use one row per tool and block. The p90 is the value at rank ⌈0.9 × N⌉, starting at rank one. Blank times indicate incomplete flows.</p>
      </details>
    </section>
  </Study>;
}
