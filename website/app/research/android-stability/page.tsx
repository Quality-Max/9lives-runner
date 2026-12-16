import { researchMetadata, Study, stability, nativeTS } from '../studies';
import { confirmation, matched, results, saved, scheduled, wins } from './results';
import { Explorer } from './explorer';
import { summary } from './summary';

export const metadata = researchMetadata(stability);

const metrics = [
  ['Median journey', 'median'], ['Journey p90', 'p90'], ['First after boot', 'first'],
  ['Later in session', 'later'], ['Four journeys with setup', 'suite'],
] as const;

const seconds = (value: number | null) => value === null ? 'No data' : value.toFixed(2) + ' s';

export default function AndroidStability() {
  const { starts, perScenario, timedBlocks, pairGap, blockGap, blockWins } = summary;
  return <Study study={stability}>
    <p className="schedule">We scheduled {scheduled} journeys per tool, {perScenario.A} each of scenarios A and B. Each of {starts} cold starts had four slots in ABBA or BAAB order. We paired the same slots across tools.</p>

    <section className="experiment" aria-labelledby="paired">
      <h2 id="paired">Speed across {matched} matched pairs</h2>
      <p className="key">Median journey time · Android 15 · shorter is faster</p>
      {results.map(r => <div className="reading" key={r.tool}>
        <span>{r.tool}</span>
        <div aria-hidden="true"><i style={{width: 100 * r.median / results[1].median + '%'}} /></div>
        <strong>{r.median.toFixed(2)} s</strong>
      </div>)}
      <p>9lives finished sooner in <strong>{wins} of {matched} pairs</strong>. Its median took {saved}% less time. Appium with WebdriverIO completed three more scheduled journeys.</p>
      <dl className="differences">
        <div><dt>Median gap within a pair</dt><dd>{seconds(pairGap)}</dd></div>
        <div><dt>Median gap over four in-app journeys</dt><dd>{seconds(blockGap)}</dd></div>
      </dl>
      <p className="key">Each gap is Appium minus 9lives flow time in the same block, across {matched} pairs and {timedBlocks} blocks. 9lives took less in-app time in {blockWins} of {timedBlocks} blocks. The block gap adds the four flow times only. It leaves out the boot and setup counted in <code>suite_s</code>, and neither gap is the difference between the two medians above.</p>
    </section>

    <section>
      <h2>Why only {matched} pairs?</h2>
      <p>Both tools had 25 cold starts and four journeys per start. In block 10, 9lives completed the first journey. During the second, it closed the guide and lost contact with the Android agent while checking whether the runs tab was visible. We could not establish why the connection dropped. The last two journeys never started.</p>
      <p>We kept all {scheduled} slots per tool in the completion counts. For timing, we excluded all four pairs in that block, including the first successful pair. We never retried or replaced a failed test.</p>
      <table>
        <caption>Paired study · all scheduled slots for completion, {timedBlocks} complete blocks for timing. Times are medians except for p90.</caption>
        <thead><tr><th scope="col">Measurement</th><th scope="col">9lives</th><th scope="col">Appium + WDIO</th></tr></thead>
        <tbody>
          <tr><th scope="row">Started</th>{results.map(r => <td key={r.tool}>{r.started}/{scheduled}</td>)}</tr>
          <tr><th scope="row">Verified</th>{results.map(r => <td key={r.tool}>{r.passed}/{scheduled}</td>)}</tr>
          {metrics.map(([label, key]) => <tr key={key}><th scope="row">{label}</th>
            {results.map(r => <td key={r.tool}>{r[key].toFixed(2)} s</td>)}</tr>)}
        </tbody>
      </table>
      <a className="download" href="/research/android-stability-paired.csv" download>Download the paired study · 200 rows ↓</a>
    </section>

    <Explorer />

    <section className="experiment solo-study" aria-labelledby="solo">
      <p className="eyebrow">Separate follow-up · 9lives only</p>
      <h2 id="solo">{confirmation.passed}/{scheduled} verified on the reviewed driver</h2>
      <p>During review we found that a slow read could authorize a tap after the two-second observation limit. We checked the clock before and after the read, rebuilt the agent and ran another 25 cold starts. All 100 journeys completed without retries, with 1,050 text checks and 950 visibility checks.</p>
      <dl>
        <div><dt>Median journey</dt><dd>{confirmation.median.toFixed(2)} s</dd></div>
        <div><dt>Journey p90</dt><dd>{confirmation.p90.toFixed(2)} s</dd></div>
        <div><dt>Suite with setup</dt><dd>{confirmation.suite.toFixed(2)} s</dd></div>
      </dl>
      <p>The follow-up ran later under different host load. Appium did not run alongside it. We cannot use these times to estimate a speedup over Appium or conclude that the deadline change fixed the earlier disconnect.</p>
      <a className="download" href="/research/android-stability-confirmation.csv" download>Download the 9lives follow-up · 100 rows ↓</a>
    </section>

    <section>
      <h2>How to check the comparison</h2>
      <p>We maintain 9lives. Both TypeScript tests used the same private React Native 0.81.5 APK, synthetic accounts, a local HTTP service with SQLite and an ARM64 Android 15 emulator with SwiftShader on one Apple M5 Pro. The <a href={nativeTS.path}>earlier 16-slot study</a> used the published SDK. These two series used local builds.</p>
      <p>We paired Playwright Test 1.66.0 and <code>@9l/playwright</code> with the <a href="https://github.com/Quality-Max/9lives-runner/commit/ca1d71aef41ed56bbe5b0724c50ab6ab7a264e76">first agent revision</a>. The comparison used Appium 3.8.0, UiAutomator2 8.7.0 and WebdriverIO 10.2.0. The follow-up kept the same SDK and used the <a href="https://github.com/Quality-Max/9lives-runner/commit/0f471b3840d6370a95d44f8084ad0d948c8d64f1">reviewed agent</a>.</p>
      <p>Each test signs in, checks a failed run, requests a rerun, verifies the new ID and counts, then checks the return to sign-in after HTTP 401. Both tools used the same IDs and visibility checks before taps. Both used 12-second lookup settings. WebdriverIO also used implicit waits that could extend explicit polling.</p>
      <details>
        <summary>Timing, order and CSV fields</summary>
        <p>Odd blocks ran ABBA and even blocks ran BAAB. 9lives ran first on blocks 1 and 4 of each four-block cycle. Each tool ran sequentially. Journeys shared an emulator within a block, so they are not independent device starts.</p>
        <p>Filter the paired CSV on <code>matched = 1</code> and compare <code>flow_s</code> by block, slot and scenario. The app clock starts at email focus and stops when the sign-in form returns. The final assertion must still pass. We checked UI steps, timestamps, HTTP order and the SDK execution receipts. A successful suite requires all four journeys and a clean exit.</p>
        <p>For p90, sort the times and take rank ⌈0.9 × N⌉ starting at one. Use <code>suite_s</code> once per tool per block. It includes boot, installation and execution for both tools. Only 9lives includes emulator shutdown. Agent lifecycle monitoring began in block 13 for both tools.</p>
        <p>The CSVs let you verify the calculations. The results cover one app, one local backend and one emulator configuration. Real phones, iOS and production networks need separate measurements.</p>
      </details>
    </section>
  </Study>;
}
