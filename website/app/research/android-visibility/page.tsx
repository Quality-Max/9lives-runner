import { researchMetadata, Study, stability, visibility } from '../studies';
import { Explorer } from '../android-stability/explorer';
import { blocks } from './blocks';
import { comparison, matched, ready, results, saved, scheduled, wins } from './results';

export const metadata = researchMetadata(visibility);

const metrics = [
  ['Median journey', 'median'], ['Journey p90', 'p90'], ['First after boot', 'first'],
  ['Later in session', 'later'], ['Four journeys with setup', 'suite'],
] as const;

export default function AndroidVisibility() {
  return <Study study={visibility}>
    <section className="experiment" aria-labelledby="paired">
      <h2 id="paired">9lives vs Appium across {matched} pairs</h2>
      <p className="key">Median journey time · Android 15 · shorter is faster</p>
      {results.map(r => <div className="reading" key={r.tool}>
        <span>{r.tool}</span>
        <div aria-hidden="true"><i style={{width: 100 * r.median / results[1].median + '%'}} /></div>
        <strong>{r.median.toFixed(2)} s</strong>
      </div>)}
      <p>9lives finished sooner in <strong>{wins} of {matched} pairs</strong>. Its median was {saved}% lower. Both tools verified {scheduled}/{scheduled} journeys without retries.</p>
      <dl className="differences">
        <div><dt>Median saving within a pair</dt><dd>{comparison.pairGap?.toFixed(2)} s</dd></div>
        <div><dt>Median saving over four in-app journeys</dt><dd>{comparison.blockGap?.toFixed(2)} s</dd></div>
      </dl>
      <p className="key">We subtracted 9lives time from Appium time in each pair. The four-journey figure sums those differences per cold start before taking the median. It excludes boot and setup.</p>
    </section>

    <section>
      <h2>One read instead of two</h2>
      <p>To check a visible element, the SDK used to ask the Android agent to count matches, then ask for visibility. The agent already checks uniqueness when it answers <code>visible</code>. Removing the first request saves a second search through the app’s accessibility tree. A tap still looks up its own target.</p>
      <p>We compared the <a href="https://github.com/Quality-Max/9lives-runner/commit/0bb364b642e34a2efa356ac858301f4d4044f907">previous SDK</a> and the <a href="https://github.com/Quality-Max/9lives-runner/commit/87596eb69cb14236e8588d604448dfa720b66e8c">local build used above</a> on the same stationary sign-in screen. Median <code>toBeVisible</code> time fell by 50.1%.</p>
      <table>
        <caption>Already visible element · 100 timed checks per build</caption>
        <thead><tr><th scope="col">SDK</th><th scope="col">Median</th><th scope="col">p90</th></tr></thead>
        <tbody>{ready.map(r => <tr key={r.build}><th scope="row">{r.build}</th><td>{r.median.toFixed(2)} ms</td><td>{r.p90.toFixed(2)} ms</td></tr>)}</tbody>
      </table>
      <p>The order was before, after, after, before. Each start had five warm-up checks followed by 50 timed checks. We kept all 220 rows in the CSV.</p>
      <a className="download" href="/research/android-visibility-ready.csv" download>Download the stationary checks · 220 rows ↓</a>
      <h3>What if the screen is still changing?</h3>
      <p>In a separate pilot we timed two visibility waits while closing a guide and opening the runs tab. The new SDK was faster in only four of eight pairs. The median of the two waits combined rose from 1.09 to 1.19 seconds. Host load varied. We cannot claim a consistent improvement during that transition or attribute the full Appium gap to this change.</p>
      <a className="download" href="/research/android-visibility-transition.csv" download>Download the transition pilot · 16 rows ↓</a>
    </section>

    <section>
      <h2>What did the full journeys include?</h2>
      <p>Each tool ran two scenarios 50 times each across 25 cold starts. Both signed in and opened a failed run. A reran the failed subset. B recovered from HTTP 503 and reran the full set. Both checked the new run ID and counts, then verified the sign-in form after HTTP 401.</p>
      <table>
        <caption>Android emulator · medians except for p90</caption>
        <thead><tr><th scope="col">Measurement</th><th scope="col">9lives</th><th scope="col">Appium + WDIO</th></tr></thead>
        <tbody>
          <tr><th scope="row">Verified</th>{results.map(r => <td key={r.tool}>{r.passed}/{scheduled}</td>)}</tr>
          {metrics.map(([label, key]) => <tr key={key}><th scope="row">{label}</th>
            {results.map(r => <td key={r.tool}>{r[key].toFixed(2)} s</td>)}</tr>)}
        </tbody>
      </table>
      <p>The app clock ran from email focus to the return of the sign-in form. The last assertion had to pass outside that interval. Both suite timers included boot and installation. Only 9lives included emulator shutdown.</p>
      <p>Both tools made the same 750 required requests. Background traffic differed, with 1,169 requests for 9lives and 1,300 for Appium. After the experiment we found 39 pairs with matching request types, counts, methods and statuses. 9lives finished sooner in all 39, with medians of 6.62 s and 12.21 s respectively. The main result includes all 100 pairs.</p>
      <a className="download" href="/research/android-visibility-paired.csv" download>Download all paired journeys · 200 rows ↓</a>
    </section>
    <Explorer blocks={blocks} />
    <section>
      <h2>How to interpret these results</h2>
      <p>We maintain 9lives. We used one private React Native 0.81.5 APK on one Mac with an ARM64 Android 15 emulator, SwiftShader and a local HTTP service backed by SQLite. The <a href={stability.path}>previous study</a> included an agent interruption. It did not recur here. Its cause remains unknown.</p>
      <details>
        <summary>Versions, schedule and calculations</summary>
        <p>Playwright Test 1.66.0 with a local <code>@9l/playwright</code> build ran against Appium 3.8.0, UiAutomator2 8.7.0 and WebdriverIO 10.2.0. Both used the same test IDs, 12-second lookup settings and visibility checks before taps. WebdriverIO implicit waits could extend explicit polling.</p>
        <p>Each stack executed 1,050 text checks and 950 visibility checks. We checked app timestamps, required HTTP sequences, UI steps and SDK receipts. Tools ran sequentially. 9lives ran first on starts 1 and 4 of each four-block cycle. Scenario order alternated between ABBA and BAAB. Four journeys shared a session, so only 25 starts per tool were independent at most.</p>
        <p>Match by block and slot. Use <code>flow_s</code> for in-app time, <code>suite_s</code> once per block per tool for setup-inclusive time and rank ⌈0.9 × N⌉ for p90. The two visibility experiments used separate sessions and timers. Neither contributes to the paired sample.</p>
      </details>
    </section>
  </Study>;
}
