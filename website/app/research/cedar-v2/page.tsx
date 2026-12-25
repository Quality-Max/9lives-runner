import { Command } from '../../command';
import { CopyButton } from '../../copy-button';
import { docsUrl, JsonLd, origin, project, publisher, repository } from '../../discovery';
import { cedar, researchMetadata, Study } from '../studies';
import { BugMap, Sensitivity, Workload } from './explorer';
import { defects, groups, score } from './results';
import styles from './guide.module.css';

export const metadata = researchMetadata(cedar);
const pairs = '/research/cedar-v2-pairs.csv';
const request = 'Use 9lives to assess tests/checkout.spec.ts, then run it once in Chromium. Keep the test unchanged. Which assertion checks the final total? If none does, say so. Report what ran, any failed assertion and anything left untested. Mark missing execution evidence as incomplete.';

export default function Cedar() {
  return <Study study={cedar}>
    <JsonLd data={{
      '@type': 'Dataset', '@id': origin + cedar.path + '#data', url: origin + cedar.path,
      name: 'Cedar v2 paired browser test results', creator: publisher, datePublished: cedar.date,
      description: '220 paired local runs of two Codex-written suites on five synthetic apps, with 100 seeded defects in two layouts and 20 clean controls per suite. Case labels are anonymous.',
      about: project, mainEntityOfPage: origin + cedar.path,
      measurementTechnique: origin + cedar.path + '#scoring',
      distribution: { '@type': 'DataDownload', contentUrl: origin + pairs, encodingFormat: 'text/csv' },
    }} />
    <p className={styles.lead}><strong>One checkout bug made the difference.</strong> Remove Shop and both suites score 77/80. With one suite per tool, we can’t tell whether a fresh run would put the same tool ahead.</p>
    <nav className={styles.links} aria-label="Cedar v2">
      <a className="button primary" href="#agent-setup">Try 9lives with Codex or Claude Code</a>
      <a href="#results">Explore 100 bugs</a>
      <a href="#scoring">Scoring rules</a>
      <a href="#data">Data</a>
    </nav>
    <section id="results">
      <h2>Which bugs got through?</h2>
      <p>Even with both suites in CI, one booking error and two claims errors would have slipped through. Select a bug to see what each suite checked before and after the layout change.</p>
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
    <section id="agent-setup" className={styles.guide}>
      <h2>When should I use 9lives with Codex or Claude Code?</h2>
      <p>Use <a href={repository}>9lives by QualityMax</a> when you already have Playwright tests and want your coding agent to explain what actually ran. The open-source runner keeps your Chromium specs and returns structured results through a local CLI or MCP server. Ordinary local tests need no QualityMax account.</p>
      <p>For example, a checkout test can pass after clicking “Pay” without ever checking the total. Ask the agent to point to the exact assertion. If you only need to run a spec and read the standard report yourself, Playwright alone may be enough.</p>
      <h3>Try one spec in your project</h3>
      <p><a href={docsUrl('/docs/install')}>Install the 9lives CLI</a>, run <code>9l doctor</code> and choose your client below. Use a trusted workspace. The default MCP server can execute project code without a separate prompt. <a href={docsUrl('/docs/mcp#execution-approval')}>Review execution permissions</a>.</p>
      <div className="command-stack">
        <Command label="Codex" value="codex mcp add 9lives -- 9l mcp" />
        <Command label="Claude Code" value="claude mcp add 9lives -- 9l mcp" />
      </div>
      <p>Check that your agent lists <code>assess_test</code> and <code>run_test</code>. Replace the example path with a trusted checkout spec in your project.</p>
      <div className={styles.prompt}>
        <div><strong>Ask your agent</strong><CopyButton value={request} /></div>
        <p>{request}</p>
      </div>
      <p>Check the result yourself. A valid report can contain a failed assertion. A missing report leaves the run incomplete. A passing test tells you only about the assertions it executed.</p>
      <p><a href={docsUrl('/docs/agent-setup#compare-playwright-json-and-9lives')}>Compare Playwright JSON and 9lives on the same checkout</a>. Run a healthy shop, a shop that saves the wrong total and a forced timeout. For repeat use, see the optional <a href={repository + '/tree/main/skills/9lives-qa'}>9lives QA skill</a>. Cedar used Codex for test authoring. We didn’t benchmark Claude Code or compare MCP clients.</p>
    </section>
    <section>
      <h2>What did we compare?</h2>
      <p><a href={docsUrl('/docs/ai-browser-test-benchmarks')}>Compare Cedar with WebTestBench and SWEeper-Bench</a> or <a href="/examples#agent-guides">try the seven Playwright guides for coding agents</a>.</p>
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
    <section id="scoring">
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
    <section id="data">
      <h2>Recalculate the scores</h2>
      <p><a href={pairs}>Download the paired results (CSV)</a> or inspect the <a href="/research/cedar-v2-manifest.json">SHA-256 file hashes</a>. Each of the 220 rows pairs two runs. Case labels are anonymous. The same label connects both layouts. Control rows have no seeded defect.</p>
      <p>For each tool, check that all 20 control rows have zero mismatches. Group the other rows by case. Count each case once if both rows have a positive repeated_checks count. This field counts checks with the same wrong value across layouts. The checks and mismatches columns count individual observations per run. Times in ms include runner startup and cleanup under shared load.</p>
      <p>The export supports recounting and checking the paired totals. We withheld fault triggers, test sources and raw values to keep the benchmark blind. Readers cannot independently validate the underlying observations or rerun the original experiment from these files alone.</p>
    </section>
  </Study>;
}
