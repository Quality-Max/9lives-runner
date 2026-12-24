import { cedar, researchMetadata, Study } from '../studies';
import { BugMap, Sensitivity, Workload } from './explorer';
import { defects, groups, score } from './results';

export const metadata = researchMetadata(cedar);

export default function Cedar() {
  return <Study study={cedar}>
    <section>
      <h2>What would have shipped?</h2>
      <p>Both suites caught the same 96 bugs. The 9lives suite caught one more at checkout. Even with both suites in CI, one booking error and two claims errors would have slipped through.</p>
      <BugMap />
      <table>
        <caption>Defects detected in both layouts, out of 20 per app</caption>
        <thead><tr><th scope="col">App</th><th scope="col">9lives</th><th scope="col">e2e.com</th></tr></thead>
        <tbody>{groups.map(({ app, cases }) =>
          <tr key={app}><th scope="row">{app}</th><td>{score(cases, 'lives')}</td><td>{score(cases, 'e2e')}</td></tr>
        )}</tbody>
        <tfoot><tr><th scope="row">Total</th><td>{score(defects, 'lives')}/100</td><td>{score(defects, 'e2e')}/100</td></tr></tfoot>
      </table>
      <p>Each suite passed all 20 clean controls. We recorded zero false alarms, execution errors or inconsistent verdicts in either suite.</p>
    </section>
    <section>
      <h2>What did we compare?</h2>
      <p>QualityMax builds 9lives. We also designed Cedar, chose the faults and graded both submissions. This is a first-party study of two test suites. We wanted to know which seeded business errors each suite would expose after a change to the interface.</p>
      <p>We used five synthetic apps with a shared frontend. Each contributed 20 defects and carried equal weight. Shop covers checkout, Rooms covers reservations, Stock covers inventory transfers, Plans covers subscription billing and Claims covers expense approvals. Each defect counts once regardless of severity.</p>
      <p>Before scoring, we checked every defect with a reference scenario on clean and faulty versions of both layouts. All 400 reference checks passed. Those checks are separate from the 440 scored runs.</p>
    </section>
    <section>
      <h2>What could the authors see?</h2>
      <p>Two fresh Codex sessions received the same written rules and clean apps on separate local servers. Each worked in its own directory on one shared machine. We restricted access by instruction. The operating system did not enforce separation. The authors could read the visible rules, inspect the clean HTML and practice through the browser. The submitted tests had to use the UI.</p>
      <p>Each author had nine minutes and 15 practice runs. The authors reported using all 15, with 7 min 57 s for 9lives and 8 min 9 s for e2e.com. The 9lives author reported two failed practice attempts in Claims before a successful one. Practice attempts are excluded from the clean-control count.</p>
      <p>We froze the suites before scoring and verified their file hashes after replay. Across one clean pass through all five apps the suites recorded 4,346 and 2,027 checks respectively. Several checks can observe the same result. They earn no extra points.</p>
    </section>
    <section>
      <h2>Why 100 bugs took 440 runs</h2>
      <p>We enabled one defect per faulty run. Each suite saw 100 defects × 2 layouts plus 5 apps × 2 layouts × 2 clean repeats. The changed layout moved controls, changed IDs and wrapped button text. Every trial started a fresh server and process. Both tools used the same shuffled schedule, with three pairs running concurrently, one worker per invocation, a 60-second outer limit and no retries.</p>
      <p>Each app had to pass all four controls. Check identifiers and expected values had to stay fixed across versions. We awarded one point if the same check returned the same incorrect value on both layouts. A mismatch on only one layout earned zero. Any control failure, execution error, timeout or change in expectations invalidated the entire score.</p>
      <p>We used Node.js 24.18.0, Playwright 1.65.1 and Chromium 159.0.8154.6. The runners were 9lives 0.11.1 and e2e 0.26.1 with @e2e-dev/web 0.17.2. We did not record exact Codex builds, reasoning settings or generation costs. QualityMax Cloud was outside this comparison.</p>
    </section>
    <section>
      <h2>How much does one point tell us?</h2>
      <p>The suites agreed on 99 of 100 defects. Both caught 96, only 9lives caught 1, only e2e.com caught 0 and both missed 3. The paired difference is (1 − 0) / 100, or one percentage point. Running both together would still have caught 97.</p>
      <Sensitivity />
      <p>As a sensitivity check, leave Shop out and the scores tie at 77/80. Leave out any other app and the difference is 1/80, or 1.25 percentage points. All of the observed gap comes from one app.</p>
      <p>We have one independently written suite per tool. The 440 runs reuse those suites, and defects within an app can share a workflow. Treating every run as an independent experiment would exaggerate precision. We cannot estimate how often a new author would reproduce the gap. Zero false alarms in 20 controls per suite gives no guarantee on other apps.</p>
      <p>To test whether the difference persists, a follow-up would need repeated fresh authors, pinned models and reasoning settings, independently chosen apps and a scoring plan fixed before authoring.</p>
    </section>
    <section>
      <h2>Did more checks catch more bugs?</h2>
      <p>In Claims, e2e.com made 587 checks per run and 9lives made 100. Both caught the same 18 bugs. In Rooms, 9lives made more than five times as many checks as e2e.com. Both caught the same 19.</p>
      <Workload />
    </section>
    <section>
      <h2>Recalculate the scores</h2>
      <p><a href="/research/cedar-v2-pairs.csv">Download the paired results (CSV)</a> or inspect the <a href="/research/cedar-v2-manifest.json">SHA-256 file hashes</a>. Each of the 220 rows pairs two runs. Case labels are anonymous. The same label connects both layouts. Control rows have no seeded defect.</p>
      <p>For each tool, check that all 20 control rows have zero mismatches. Group the other rows by case. Count each case once if both rows have a positive repeated_checks count. This field counts checks with the same wrong value across layouts. The checks and mismatches columns count individual observations per run. Times in ms include runner startup and cleanup under shared load.</p>
      <p>The export supports recounting and checking the paired totals. We withheld fault triggers, test sources and raw values to keep the benchmark blind. Readers cannot independently validate the underlying observations or rerun the original experiment from these files alone.</p>
    </section>
  </Study>;
}
