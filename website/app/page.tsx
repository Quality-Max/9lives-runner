import { results, matched, scheduled, wins } from './research/android-visibility/results';
import { docsHome, docsUrl, HomeData, repository } from './discovery';
import { SharedSpec } from './shared-spec';
import { TransferDemo } from './transfer-demo';
import { SiteFooter } from './site-footer';
import Image from 'next/image';
import { Brand } from './brand';
import { Command } from './command';
import { ThemeToggle } from './theme-toggle';

const installCommand = 'curl -fsSL https://9lives.run/install.sh | sh';
const pathCommand = 'export PATH="$HOME/.local/share/9lives-runner/bin:$PATH"';
const runCommand = '9l run tests/checkout.spec.ts --timeout 2m --attempts 1 --format json';
const dashboardCommand = '9l dashboard';
const scanCommand = '9l scan https://your-app.dev --format markdown';
const mcpCommand = 'claude mcp add 9lives -- 9l mcp';
const productHunt = 'https://www.producthunt.com/products/9lives';
const launchThread = 'https://x.com/QualityMaxApp/status/2120111022962884739';
const migrationGuide = 'https://github.com/Quality-Max/9lives-python/blob/main/docs/MIGRATING_TO_GO.md';

const stories = [
  { id: 'locator', number: '01', title: 'A renamed button', copy: 'Repair a broken locator while keeping the original assertions.', label: 'Illustrated walkthrough' },
  { id: 'coverage', number: '02', title: 'A missing check', copy: 'See how a green test can miss the outcome that matters.', label: 'Illustrated walkthrough' },
  { id: 'flow', number: '03', title: 'Behind the agent', copy: 'Follow observed controls, bounded actions, and execution receipts.', label: 'Algorithm walkthrough' },
  { id: 'live', number: '04', title: 'A real agent run', copy: 'Inspect saved provider decisions and browser execution logs.', label: 'Recorded execution' },
  { id: 'proof', number: '05', title: 'Prove the fix', copy: 'Compare the same test before and after a fix. Then challenge it with faults.', label: 'Recorded execution' },
];
const workflow = [
  { number: '01', title: 'Reproduce the failure', tool: 'run_test', copy: 'Start with a reviewed Playwright spec and an assertion that fails on the broken application.' },
  { number: '02', title: 'Review the change', tool: 'Your coding agent', copy: 'Inspect the proposed application patch or locator repair. Keep the test’s intended behavior and assertions.' },
  { number: '03', title: 'Confirm the fix', tool: 'confirm_finding · experimental', copy: 'Run the same reproduction on each Git revision in isolation. Inspect the failing result before and the passing result after.' },
  { number: '04', title: 'Challenge the test', tool: '9l prove · experimental', copy: 'Inject supported fetch/XHR faults and rerun. See which faults caused an assertion failure and which survived.' },
];
const pageChecks = [
  ['console', 'JavaScript errors, warnings, and failed requests'],
  ['links', 'Broken and redirecting links'],
  ['accessibility', 'Alt text, control names, and heading structure'],
  ['performance', 'LCP, CLS, TTFB, and FCP from one cold page load'],
  ['seo', 'Page title and meta description'],
  ['security_headers', 'CSP, HSTS, and browser security headers'],
  ['cookies', 'Cookie flags, trackers, and tracking before consent'],
  ['mixed_content', 'HTTP resources and forms on HTTPS pages'],
  ['weight', 'Transfer bytes, requests, and oversized assets'],
];
const ecosystem = [
  { title: 'QualityMax Cloud', copy: 'Generate Playwright tests from a URL and review managed runs with your team.', href: 'https://qualitymax.io' },
  { title: 'qmax-code', copy: 'A QA terminal that can run standalone or connect to QualityMax.', href: 'https://github.com/Quality-Max/qmax-code' },
  { title: 'QualityMax Grader', copy: 'An offline A–F quality grade for Playwright specs.', href: 'https://github.com/Quality-Max/qualitymax-grader' },
  { title: 'Free QA Skills', copy: 'Open skills for test quality, accessibility, security, and more.', href: 'https://github.com/Quality-Max/free-qa-skills' },
];

const transferGuide = `${repository}/blob/main/demo/transfer/README.md`;

function DefectRecording() {
  return <figure className="recording">
    <video controls playsInline muted preload="none" poster="/transfer/defect.png" aria-describedby="defect-caption"
      aria-label="Catching an incorrect transfer amount">
      <source src="/transfer/defect.webm" type="video/webm" />
      <source src="/transfer/defect.mp4" type="video/mp4" />
    </video>
    <figcaption id="defect-caption">
      Chromium and Android display $6. iOS displays $999. All three text checks fail.{' '}
      <a href="/transfer/healthy.mp4">Compare the passing run</a> · <a href={transferGuide}>Run the example →</a>
    </figcaption>
  </figure>;
}

export default function Home() {
  return <>
    <HomeData />
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="site-header wrap">
      <div className="brand-lockup"><Brand /><a className="product-logo" href="#main" aria-label="9lives home">9<span>lives</span></a></div>
      <nav aria-label="Primary navigation"><a href="#framework">TypeScript</a><a href="#dashboard">Dashboard</a><a href="/transfer-demo">Demo</a><a href="/research">Research</a><a href="#cloud">Cloud</a><a href="#start">Get started</a><a href={docsHome}>Docs</a><a href={repository}>GitHub <span aria-hidden="true">↗</span></a></nav>
      <ThemeToggle />
    </header>
    <main id="main">
      <section className="hero wrap" aria-labelledby="hero-title">
        <div className="hero-content">
          <p className="christmas-greeting"><span aria-hidden="true">✦</span> Merry Christmas from 9lives</p>
          <p className="eyebrow">Open-source Playwright testing for coding agents</p>
          <h1 id="hero-title">One TypeScript test for <span>web, Android and iOS.</span></h1>
          <p className="hero-copy">Write a test once. Run it in Chromium and native mobile apps. Get structured results your AI agents can act on.</p>
          <p className="small-note hero-platforms">
            <span className="badge">Native mobile — Experimental</span>
            <a href={docsUrl('/docs/compatibility')}>Android emulators and iOS Simulator</a>
          </p>
          <div className="actions">
            <a className="button primary" href="/transfer-demo">Try the $5 demo <span aria-hidden="true">→</span></a>
            <a className="button secondary" href={docsUrl('/docs/agent-setup')}>Connect your agent</a>
            <a className="text-link" href="#start">Run your first test <span aria-hidden="true">↓</span></a>
          </div>
          <p className="small-note">CLI and MCP · No account required · Apache-2.0</p>
        </div>
        <TransferDemo />
      </section>

      <dl className="outcomes wrap" aria-label="How an agent reads the transfer result">
        <div><dt>passed</dt><dd>The receipt showed $5 and the report was valid.</dd></div>
        <div><dt>failed</dt><dd>The receipt appeared, but its text showed the wrong amount.</dd></div>
        <div><dt>incomplete</dt><dd>A required report is missing. The run can’t pass.</dd></div>
      </dl>

      <section className="section wrap" id="framework" aria-labelledby="framework-heading">
        <div className="section-heading">
          <p className="eyebrow">One spec, three targets</p>
          <h2 id="framework-heading">Does the receipt show $5?</h2>
          <p>The Send button works on every build. The last line catches the bug. Switch between the recorded results to see what each app displayed.</p>
        </div>
        <SharedSpec />
        <div className="spec-guide">
          <h3>What carries over from Playwright?</h3>
          <p>Keep your web specs and configuration. For a shared test, use <code>createTargetTest</code> from <code>@9l/playwright</code> and give the same control a matching test ID on each platform. Use <code>app.getByTestId()</code> for shared steps. Browser-only APIs like <code>page.route()</code> stay in web tests.</p>
          <a className="text-link" href="/transfer-demo">Step through the $5 test →</a>
          <a className="text-link" href="/playwright-mobile-testing">Mobile testing guide →</a>
          <a className="text-link" href={transferGuide}>Run the transfer example →</a>
          <a className="text-link" href={docsUrl('/docs/targets')}>Explore the shared API →</a>
        </div>
        <div className="status-grid">
          <article><span className="badge">Web</span><h3>Playwright in Chromium</h3><p>Use Playwright locators in the browser. Inspect a failed test in the trace viewer or let a coding agent reproduce it with MCP.</p><a className="text-link" href={docsUrl('/docs/quickstart')}>Run a Playwright project →</a></article>
          <article><span className="badge">Android / experimental</span><h3>Android emulator</h3><p>The Android driver uses instrumentation to interact with native controls. Bring a trusted APK, an Android 15 emulator, the Android SDK and a JDK.</p><code>9l driver install android</code></article>
          <article><span className="badge">iOS / experimental</span><h3>iOS Simulator</h3><p>On a Mac with Xcode, build the XCTest driver and run your test against a trusted Simulator build.</p><code>9l driver install ios</code></article>
        </div>
        <div className="boundary"><strong>How agents run mobile tests</strong><p>Check the drivers with <code>9l driver list</code> and <code>9l driver doctor</code>. If MCP lists <code>target</code> on <code>run_test</code>, call it once per project. Otherwise use <code>9l run --sdk --target</code> in a shell. Check each project’s receipt for the assertions that passed.</p><a href={docsUrl('/docs/device-protocol#install-and-check-drivers')}>Driver setup →</a> · <a href="/compare/appium">Compare with Appium →</a> · <a href={docsUrl('/docs/agent-prompts#native-mobile-tests')}>Agent prompts →</a> · <a href={docsUrl('/docs/compatibility')}>Compatibility →</a></div>
        <p className="section-note"><a href="#android-demo">Watch four Android runs at real speed ↓</a> · <a href="/mosaicast">Catch a wrong song in Mosaicast →</a> · <a href={docsHome}>Read the docs <span aria-hidden="true">→</span></a></p>
      </section>

      <section className="section wrap start-section" id="start" aria-labelledby="start-heading">
        <div className="section-heading"><p className="eyebrow">Start locally</p><h2 id="start-heading">Start with a Playwright spec.</h2><p>The CLI uses your local Playwright installation. The SDK is optional for browser tests. For a shared test, install the matching <code>@9l/playwright</code> version and configure each native target. Ordinary specs run without an AI model.</p><p><a className="text-link" href="/examples">Try checkout, retries and mobile examples →</a></p><p><a className="text-link" href={transferGuide}>Set up the shared TypeScript test →</a></p><p><a className="text-link" href="#cloud">Need shared runs? Explore QualityMax Cloud →</a></p><p className="small-note">Native CLI · x64 &amp; ARM64 · Chromium qualified · Experimental Android &amp; iOS Simulator</p></div>
        <div className="command-stack"><Command label="01 / Install the CLI on macOS or Linux" value={installCommand} /><Command label="02 / Add the binary to PATH" value={pathCommand} /><Command label="03 / Run one existing Playwright spec" value={runCommand} /><p className="small-note">Replace the spec path with your own. Your project needs Playwright dependencies and browsers. <a href={docsUrl('/docs/install#windows')}>Windows ZIP installation</a> · <a href={docsUrl('/docs/quickstart')}>Quickstart</a> · <a href={`${repository}/blob/main/demo/first-run/README.md`}>Runnable example</a></p></div>
        <div className="agent-card"><div><p className="eyebrow">Inside your coding agent</p><h3>Connect the tools through MCP.</h3><p>Ask Codex or Claude Code to assess a trusted spec and run it. On a shared test, check <code>status</code> for each target. A report with <code>validated: true</code> can still describe a failed assertion.</p><a className="text-link" href={docsUrl('/docs/agent-setup')}>Set up your agent →</a> · <a className="text-link" href={docsUrl('/docs/mcp')}>Read MCP results →</a><p><a className="text-link" href="/research/cedar-v2">9lives vs e2e.com · Which of 100 hidden bugs did the tests catch? →</a></p></div><div><Command label="Codex" value="codex mcp add 9lives -- 9l mcp" /><Command label="Claude Code" value={mcpCommand} /><p className="small-note">The SDK adds named steps and bounded goals. Keep explicit assertions because goal completion is unverified.</p><a className="text-link" href={docsUrl('/docs/goals')}>Read goal contracts →</a></div></div>
      </section>

      <section className="section wrap sdk-results" aria-labelledby="sdk-heading">
        <div className="section-heading">
          <p className="eyebrow">9lives Research · React Native on Android 15</p>
          <h2 id="sdk-heading">How does it compare with Appium?</h2>
          <p>Both tools completed all 100 journeys on the same APK without retries. A local 9lives build finished sooner in {wins} of {matched} matched pairs.</p>
          <a className="text-link" href="/research/android-visibility">Explore the comparison and visibility tests →</a>
        </div>
        <figure>
          <figcaption>Matched median · email focus to sign-in form return</figcaption>
          {results.map(r => <div key={r.tool}>
            <strong>{r.tool} <small> · {r.passed}/{scheduled} verified</small></strong><b>{r.median.toFixed(2)} s</b>
            <span><i style={{width: 100 * r.median / Math.max(...results.map(item => item.median)) + '%'}} /></span>
          </div>)}
          <p className="small-note">Android emulator · SwiftShader · 25 cold starts per stack. Counts include every scheduled scenario.</p>
        </figure>
      </section>

      <section className="section wrap dashboard-grid android-demo" id="android-demo" aria-labelledby="android-heading">
        <div className="section-heading">
          <p className="eyebrow">Android 15 · React Native</p>
          <h2 id="android-heading">Four test runs at real speed</h2>
          <p>Watch 9lives sign in to QualityMax Mobile, rerun a failed test and recover from a simulated HTTP 503. Each run ends when the session expires and the sign-in form returns.</p>
          <p>All four runs passed. The median was <strong>5.96 seconds</strong> from email focus to the return of the form. Recording began after setup.</p>
          <p>This separate recording used a development driver with host GPU rendering. The comparison above used the public SDK and SwiftShader. Both used test accounts and a local HTTP service.</p>
          <a className="text-link" href="https://youtube.com/shorts/1byQEvxdytQ" rel="noreferrer">Watch the Android demo on YouTube ↗</a>
        </div>
        <figure className="recording">
          <video controls playsInline preload="none" poster="/android/real-time.webp"
            aria-label="Four Android test runs at real speed" aria-describedby="android-caption">
            <source src="/android/real-time.webm" type="video/webm" />
            <source src="/android/real-time.mp4" type="video/mp4" />
            <track kind="captions" src="/android/real-time.en.vtt" srcLang="en" label="English" />
          </video>
          <figcaption id="android-caption">32 seconds · 42 UI checks · 71 HTTP requests</figcaption>
        </figure>
      </section>

      <section className="section wrap" id="failure" aria-labelledby="failure-heading">
        <div className="dashboard-grid">
          <div className="section-heading">
            <p className="eyebrow">Recorded with 9lives 0.11.0</p>
            <h2 id="failure-heading">Every tap worked. The amount was wrong.</h2>
            <p>We changed each app to display the wrong amount. The Send button still worked. Only the final text assertion caught the bug.</p>
            <p>In the passing run, all three apps display $5 and pass the receipt check. The transfers are simulated.</p>
            <a className="text-link" href={`${repository}/blob/main/demo/transfer/transfer.spec.ts`}>Read the shared spec →</a>
          </div>
          <DefectRecording />
        </div>
      </section>

      <section className="section wrap" id="dashboard" aria-labelledby="dashboard-heading">
        <div className="section-heading">
          <h2 id="dashboard-heading">Follow your test runs in the local dashboard.</h2>
          <p>Watch progress as a run executes. Open a saved run to see its timeline, job attempts, and test outcomes.</p>
        </div>
        <div className="dashboard-grid">
          <div className="command-stack">
            <Command label="From your Playwright project" value={dashboardCommand} />
            <p>Open the printed URL and start your tests in another terminal. The read-only dashboard refreshes automatically and runs on your machine.</p>
            <p>Click <strong>View failures</strong>, then select a test to jump to its details. For SDK runs, <code>--failure-details</code> captures test titles and assertion messages.</p>
            <p>Add <code>--view report.html</code> to <code>9l run</code> to save a standalone report.</p>
            <a className="text-link" href={docsUrl('/docs/cli#local-dashboard')}>Read the dashboard guide <span aria-hidden="true">→</span></a>
          </div>
          <figure className="dashboard-preview">
            <a href="/dashboard/runs.webp" aria-label="Open the full-size run list screenshot"><Image src="/dashboard/runs.webp" alt="Dashboard with a passing checkout run and a failed run with a View failures link" width={1290} height={755} unoptimized /></a>
            <a href="/dashboard/assertion.webp" aria-label="Open the full-size assertion screenshot"><Image src="/dashboard/assertion.webp" alt="Failed checkout assertion expected Order confirmed: 1 item and received Order missing" width={1191} height={524} unoptimized /></a>
            <figcaption>Two recorded checkout runs. The failing test shows the source line and the expected and actual text.</figcaption>
          </figure>
        </div>
      </section>

      <section className="section wrap" id="demo" aria-labelledby="demo-heading">
        <div className="section-heading"><p className="eyebrow">Browser examples</p><h2 id="demo-heading">See what a test actually catches.</h2><p>Follow a locator repair, spot a missing assertion or review how an agent verified a fix.</p></div>
        <div className="story-grid">{stories.map(story => <a className="story-card" key={story.id} href={`/demo.html#${story.id}`}><span className="story-number">{story.number} <span aria-hidden="true">↗</span></span><h3>{story.title}</h3><p>{story.copy}</p><span className="story-label">{story.label}</span></a>)}</div>
        <p className="section-note">Seven Chromium executions on a synthetic profile app show how the fix was checked. Opening the demo does not run an agent. <a href="/demo.html#proof">Inspect a real test run →</a> The last two tabs include recorded runs, traces and downloadable evidence.</p>
      </section>

      <div className="wrap">
        <a className="hunt-banner" href="/hunt.html" aria-label="Play The Great Little Hunt" aria-describedby="hunt-banner-description">
          <Image src="/hunt/replays/cats-healthy/frame-0.png" alt="" width={850} height={600} unoptimized />
          <div className="hunt-banner-copy">
            <strong>The Great Little Hunt</strong>
            <p id="hunt-banner-description">Find the hidden cats. See which assertion catches a scoring bug.</p>
          </div>
          <span className="hunt-banner-cta">Play <span aria-hidden="true">→</span></span>
        </a>
      </div>

      <section className="section wrap" id="workflow" aria-labelledby="workflow-heading">
        <div className="section-heading"><p className="eyebrow">Browser tools for coding agents</p><h2 id="workflow-heading">Reproduce a failure. Check the fix.</h2><p>An agent can compare two revisions using a test you review.</p></div>
        <div className="workflow-grid">{workflow.map(step => <article key={step.number}><span className="step-number">{step.number}</span><h3>{step.title}</h3><p>{step.copy}</p><code>{step.tool}</code></article>)}</div>
        <div className="boundary"><strong>A pass has a precise meaning.</strong><p>A passing receipt means the test’s assertions passed and the execution report was validated. Confirmation shows the test distinguishes two revisions. A caught fault means an assertion failed under that fault. None establishes full requirement coverage.</p><a href={docsUrl('/docs/testing-workflows')}>Read the contracts and limits →</a></div>
      </section>

      <section className="section wrap qtml" id="qtml" aria-labelledby="qtml-heading">
        <div>
          <p className="eyebrow">QTML · Experimental integration</p>
          <h2 id="qtml-heading">Which record did the test open?</h2>
          <p>Two records have an <strong>Edit</strong> button. A repaired test can open B and still pass if it only checks that an editor appeared.</p>
          <p><a href="https://github.com/Quality-Max/qtml">QTML (Quality Testing Meta Language)</a> describes the intended action, the required outcome and which repairs are allowed. In this example, the test must click <code>edit-a</code> and open <code>editor-a</code>.</p>
          <a className="text-link" href="https://github.com/Quality-Max/qtml/tree/master/examples/9lives">Explore QTML examples for Chromium, Android and iOS <span aria-hidden="true">→</span></a>
        </div>
        <figure>
          <figcaption>Three ways a locator repair can play out</figcaption>
          <table>
            <thead><tr><th scope="col">Clicked</th><th scope="col">Opened</th><th scope="col">Contract</th></tr></thead>
            <tbody>
              <tr><td>Edit B</td><td>Editor B</td><td>Wrong button</td></tr>
              <tr><td>Edit A</td><td>Editor B</td><td>Wrong record</td></tr>
              <tr><td>Edit A</td><td>Editor A</td><td><strong>Matches</strong></td></tr>
            </tbody>
          </table>
          <p>“An editor is visible” passes all three.</p>
          <a className="text-link" href={`${repository}/blob/main/docs/prove.md#wrong-target-fixture-experiment`}>Reproduce the wrong-target experiment <span aria-hidden="true">→</span></a>
        </figure>
      </section>

      <section className="section wrap" id="page-checks" aria-labelledby="page-checks-heading">
        <div className="section-heading"><p className="eyebrow">Before the reproduction</p><h2 id="page-checks-heading">Inspect the page. Find the next test.</h2><p>Use <code>scan_url</code> to check nine categories in one Chromium page load. <code>inspect_page</code> ranks controls and locators. <code>generate_playwright_repro</code> writes a reviewable spec for a finding.</p></div>
        <div className="check-grid">{pageChecks.map(([name, copy]) => <article key={name}><h3>{name}</h3><p>{copy}</p></article>)}</div>
        <Command label="Scan a public page" value={scanCommand} />
        <p className="section-note">Scans are observations, not test results. Load timings are from one cold visit; INP is not measured. Authenticated pages need explicit consent, and loopback targets need <code>--allow-private-network</code>. <a href={docsUrl('/docs/scan')}>Page-check guide →</a></p>
      </section>

      <section className="section wrap" id="status" aria-labelledby="status-heading">
        <div className="section-heading"><p className="eyebrow">Current capabilities</p><h2 id="status-heading">Choose a qualified starting point.</h2></div>
        <div className="status-grid"><article><span className="badge">Available</span><h3>Local execution &amp; assessment</h3><p>Run Playwright specs, inspect receipts, assess tests and check pages locally. Agents can run tests through the CLI or the built-in MCP server.</p></article><article><span className="badge">Experimental</span><h3>Healing, confirmation, fault testing &amp; mobile</h3><p>Verify a locator repair in isolation, compare revisions or inject faults into fetch and XHR requests. Native tests cover the documented emulator and Simulator fixtures.</p></article><article><span className="badge">Planned</span><h3>Broader behavioral verification</h3><p>Independent checks currently cover HTTP postconditions. More checks, verified replay and support for more devices are planned. Chromium is the only qualified browser.</p></article></div>
        <details className="legacy-note"><summary>Using the original Python package?</summary><p>Python remains in maintenance mode for existing workflows, with no removal date set. Use Go for new Playwright projects. Check <code>9l --version</code> when both distributions are installed.</p><code>uv tool install 9lives</code><p><a href={migrationGuide}>Read the migration guide</a> · <a href="https://github.com/Quality-Max/9lives-python">Python source</a></p></details>
      </section>

      <section className="section wrap" id="cloud" aria-labelledby="cloud-heading">
        <div className="section-heading"><p className="eyebrow">9lives + QualityMax Cloud</p><h2 id="cloud-heading">Run Playwright tests with your team.</h2><p>Give QualityMax Cloud a staging URL, review the generated Playwright test and run it in a managed sandbox. Your team can open the same execution and inspect the assertion, trace or screenshots when available.</p><p>Hosted coding sessions use their own qualified 9lives version and show local receipts separately from managed results. Local execution stays available without an account.</p><p>Try the <a href="https://github.com/Quality-Max/qualitymax/tree/main/examples/checkout">runnable checkout example</a>. A $5 discount appears at checkout but disappears from order history when you switch on the bug. <a href="https://docs.qualitymax.io/execution/#inspect-a-saved-run-with-mcp">Inspect a saved Cloud run</a> to see which assertion failed.</p></div>
        <div className="actions"><a className="button primary" href="https://docs.qualitymax.io/qualitymax-cloud/">Start with QualityMax Cloud ↗</a><a className="text-link" href={docsUrl('/docs/qualitymax-cloud')}>Compare local and hosted runs →</a><a className="text-link" href={docsUrl('/docs/qualitymax-coding-sessions')}>Read the integration contract →</a></div>
      </section>

      <section className="section wrap" id="ecosystem" aria-labelledby="ecosystem-heading"><div className="section-heading"><p className="eyebrow">Built by QualityMax</p><h2 id="ecosystem-heading">Open source, with room to contribute.</h2><p>9lives is part of the QualityMax ecosystem. Help improve tests, qualify more devices, or contribute to the framework. Choose the companion tools for hosted management, a QA terminal, and separate quality reviews.</p></div><div className="ecosystem-grid">{ecosystem.map(item => <a href={item.href} key={item.title}><h3>{item.title}<span aria-hidden="true">↗</span></h3><p>{item.copy}</p></a>)}</div><p className="section-note">Featured in <a href="https://aiinqa.com/ai-in-qa-issue-18/" target="_blank" rel="noreferrer">AI in QA — Issue #18</a>. Read <a href="/research">9lives Research</a> for native driver case studies. Find community <a href="/memes">memes</a> and examples in the repository. The original Python package is listed in <a href="https://github.com/cleder/awesome-python-testing" target="_blank" rel="noreferrer">awesome-python-testing</a>.</p></section>
      <section className="closing wrap"><p className="eyebrow">Build with 9lives</p><h2>Run one test.<br />Check every receipt.</h2><div className="actions"><a className="button primary" href={transferGuide}>Try all three targets ↗</a><a className="button secondary" href={repository}>Explore the repository ↗</a></div></section>
      <div className="wrap community-links">
        <a href={productHunt}>Product Hunt ↗</a> · <a href={launchThread}>Launch story ↗</a>
      </div>
    </main>
    <SiteFooter />
  </>;
}
