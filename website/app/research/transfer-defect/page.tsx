import { TransferDemo } from '../../transfer-demo';
import { researchMetadata, Study, transfer } from '../studies';

export const metadata = researchMetadata(transfer);
const source = 'https://github.com/Quality-Max/9lives-runner/tree/v0.10.0/demo/transfer';

export default function TransferDefect() {
  return <Study study={transfer}>
    <section className="experiment" aria-labelledby="outcomes">
      <h2 id="outcomes">Three failures, one detection</h2>
      <p className="key">Android · Broken fixture · Original v0.10.0 test</p>
      <ol className="trace">
        <li><span>01</span><code>tap send</code><b>Blocked</b></li>
        <li><span>02</span><code>assert-text receipt</code><b>Detected</b></li>
        <li><span>03</span><code>fill recipient</code><b>Blocked</b></li>
      </ol>
      <p className="key">Only run 02 read the receipt. It expected “Sent $5 to Ada” and saw “Sent $6 to Ada”.</p>
    </section>
    <section>
      <h2>What counts as a detection?</h2>
      <p>Our local demo sends a simulated $5. No money changes hands. The healthy fixture returns $5. The deliberately broken fixture returns $6 on Chromium and Android, and $999 on iOS Simulator.</p>
      <p>The healthy build must pass. On a broken build we count a detection only when the receipt text assertion fails on the wrong amount. A failure during input or tapping leaves the receipt untested. We call that run blocked.</p>
      <pre><code>{`const expected = android ? 'Sent $5 to Ada' : 'Sent $5';
await app.getByTestId('receipt').toHaveText(
  expected, 15_000, {poll: false}
);`}</code></pre>
      <a href={source + '/transfer.spec.ts'}>Read the tagged test ↗</a>
    </section>
    <section>
      <h2>How often did we get an answer?</h2>
      <table>
        <caption>Original test · 10 target executions</caption>
        <thead><tr><th>Target</th><th>Healthy passes</th><th>Defects caught</th><th>Blocked</th></tr></thead>
        <tbody>
          <tr><th scope="row">Chromium</th><td>1/1</td><td>1/1</td><td>0</td></tr>
          <tr><th scope="row">Android</th><td>1/3</td><td>1/3</td><td>4</td></tr>
          <tr><th scope="row">iOS Simulator</th><td>1/1</td><td>1/1</td><td>0</td></tr>
        </tbody>
      </table>
      <p>Chromium and iOS each returned two correct verdicts. Four of six Android runs stopped early, three during a fill and one during a tap. Two of those blocked runs were on the healthy build. No broken build passed.</p>
    </section>
    <section>
      <h2>What changed with two pauses?</h2>
      <TransferDemo />
      <p>The recorded demo used extra pauses and screenshots. To investigate, we made a fresh copy of the Android test with just two 450 ms waits. One followed visibility of the amount field. The other followed amount entry, before tapping Send.</p>
      <p>Both healthy runs passed and both broken runs caught the error. These four later attempts cannot establish why the earlier runs stopped. We’d next vary the pauses independently, record input focus and field values, then retest without fixed waits.</p>
    </section>
    <section>
      <h2>Reproduce the experiment</h2>
      <p>Use the <a href={source}>tagged setup guide ↗</a> with the 0.10.0 CLI, SDK and experimental native drivers. We used Playwright 1.66.0, Chromium, a disposable Android API 35 emulator and an iPhone 16 Simulator with iOS 26.5 on Apple Silicon.</p>
      <ol>
        <li>Run the healthy and defect fixtures on all three targets with one worker and one attempt per invocation.</li>
        <li>Repeat on Android in this order — healthy, defect, defect, healthy. Then add the two pauses to a copy and run healthy, defect, defect, healthy again.</li>
        <li>Check each validated result for one executed test. Inspect the failed operation, control and reason. A validated record can contain a failed test.</li>
      </ol>
      <p>In the data, <code>tagged</code> marks the original test and <code>two_pauses</code> marks the follow-up. Attempt numbers indicate order within each build and target. Runs with matching numbers were separate executions.</p>
      <a className="download" href="/research/transfer.csv" download>Download all 14 transfer runs · CSV ↓</a>
      <a className="download" href="/research/paced.patch" download>Download the two pauses · Patch ↓</a>
    </section>
  </Study>;
}
