import { cedar, researchMetadata, Study } from '../studies';

export const metadata = researchMetadata(cedar);

const apps = [
  ['Shop', 20, 19],
  ['Rooms', 19, 19],
  ['Stock', 20, 20],
  ['Plans', 20, 20],
  ['Claims', 18, 18],
] as const;

export default function Cedar() {
  return <Study study={cedar}>
    <section>
      <h2>What would have shipped?</h2>
      <p>Both suites caught the same 96 bugs. The 9lives suite caught one more at checkout. Even with both suites in CI, one booking error and two claims errors would have slipped through.</p>
      <table>
        <caption>Defects detected in both layouts, out of 20 per app</caption>
        <thead><tr><th scope="col">App</th><th scope="col">9lives</th><th scope="col">e2e.com</th></tr></thead>
        <tbody>{apps.map(([app, lives, e2e]) =>
          <tr key={app}><th scope="row">{app}</th><td>{lives}</td><td>{e2e}</td></tr>
        )}</tbody>
        <tfoot><tr><th scope="row">Total</th><td>97/100</td><td>96/100</td></tr></tfoot>
      </table>
      <p>Each suite passed all 20 clean controls. We recorded zero false alarms, execution errors or inconsistent verdicts in either suite.</p>
    </section>
    <section>
      <h2>Two authors, one brief</h2>
      <p>We at QualityMax built Cedar and 9lives and ran this comparison. We gave two fresh Codex sessions the same brief and separate clean copies of five synthetic apps. We instructed each session to work only with its assigned tools and clean targets. Both sessions shared a machine.</p>
      <p>Each had nine minutes and 15 practice runs. The 9lives author used 7 minutes 57 seconds and the e2e.com author used 8 minutes 9 seconds. Both used all 15 runs. We froze each suite before scoring and allowed no retries or edits.</p>
    </section>
    <section>
      <h2>Why 100 bugs took 440 runs</h2>
      <p>We enabled one bug at a time. Each suite saw the same 100 faulty versions twice. The second layout changed IDs, rearranged controls and wrapped button text. We also ran four clean controls per app. Each trial had a 60-second limit.</p>
      <p>A point required the same check to report the same wrong value on both layouts while passing the clean controls. A crash or timeout earned no credit. Each bug counted once, even when several checks caught it.</p>
    </section>
    <section>
      <h2>How much does one point tell us?</h2>
      <p>We measured one authored suite per tool. The difference could come from which cases each author chose. All five apps share a frontend and focus on business rules. We would need repeated independent runs on more varied apps to estimate a consistent advantage.</p>
      <p>We ran 9lives 0.11.1 and e2e 0.26.1 with @e2e-dev/web 0.17.2 locally, using Playwright 1.65.1 and Chromium 159.0.8154.6. We did not record exact Codex builds, reasoning settings or generation costs. QualityMax Cloud was outside this comparison.</p>
    </section>
  </Study>;
}
