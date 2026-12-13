import Image from 'next/image';
import { Brand } from './brand';
import { CopyButton } from './copy-button';
import { ThemeToggle } from './theme-toggle';

const installCommand = 'curl -fsSL https://9lives.run/install.sh | sh';
const pathCommand = 'export PATH="$HOME/.local/share/9lives-runner/bin:$PATH"';
const runCommand = '9l run tests/checkout.spec.ts --timeout 2m --attempts 1 --format json';
const dashboardCommand = '9l dashboard';
const scanCommand = '9l scan https://your-app.dev --format markdown';
const mcpCommand = 'claude mcp add 9lives -- 9l mcp';
const repository = 'https://github.com/Quality-Max/9lives-runner';
const productHunt = 'https://www.producthunt.com/products/9lives';
const launchThread = 'https://x.com/QualityMaxApp/status/2120111022962884739';
const documentation = 'https://github.com/Quality-Max/9lives-runner/blob/main/docs/run-existing-project.md';
const migrationGuide = 'https://github.com/Quality-Max/9lives/blob/main/docs/MIGRATING_TO_GO.md';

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
  { title: 'QualityMax Cloud', copy: 'Hosted test management, execution, and quality intelligence.', href: 'https://qualitymax.io' },
  { title: 'qmax-code', copy: 'A QA terminal that can run standalone or connect to QualityMax.', href: 'https://github.com/Quality-Max/qmax-code' },
  { title: 'QualityMax Grader', copy: 'An offline A–F quality grade for Playwright specs.', href: 'https://github.com/Quality-Max/qualitymax-grader' },
  { title: 'Free QA Skills', copy: 'Open skills for test quality, accessibility, security, and more.', href: 'https://github.com/Quality-Max/free-qa-skills' },
];

function Command({ label, value }: { label: string; value: string }) {
  return <div className="command-card"><span className="command-label">{label}</span><div><code>{value}</code><CopyButton value={value} /></div></div>;
}

const transferGuide = `${repository}/blob/main/demo/transfer/README.md`;

function Recording({ name }: { name: 'healthy' | 'defect' }) {
  const path = `/transfer/${name}`;
  const healthy = name === 'healthy';
  return <figure className="recording">
    <video controls playsInline muted preload="none" poster={`${path}.png`} aria-describedby={`${name}-caption`}
      aria-label={healthy ? 'A $5 transfer on three targets' : 'Catching an incorrect transfer amount'}>
      <source src={`${path}.webm`} type="video/webm" />
      <source src={`${path}.mp4`} type="video/mp4" />
    </video>
    <figcaption id={`${name}-caption`}>
      {healthy
        ? 'One spec sends $5. Chromium, Android and iOS each show $5 and pass the receipt check.'
        : 'The same spec sends $5. Web and Android show $6. iOS shows $999. All three assertions fail.'}
      {' '}<a href={transferGuide}>Run the example →</a>
    </figcaption>
  </figure>;
}

export default function Home() {
  return <>
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="site-header wrap">
      <div className="brand-lockup"><Brand /><a className="product-logo" href="#main" aria-label="9lives home">9<span>lives</span></a></div>
      <nav aria-label="Primary navigation"><a href="#framework">Framework</a><a href="#dashboard">Dashboard</a><a href="#demo">Demo</a><a href="#cloud">Cloud</a><a href="#start">Get started</a><a href={documentation}>Quickstart</a><a href={repository}>GitHub <span aria-hidden="true">↗</span></a></nav>
      <ThemeToggle />
    </header>
    <main id="main">
      <section className="hero wrap" aria-labelledby="hero-title">
        <div className="hero-content">
          <p className="eyebrow">Open-source testing for coding agents</p>
          <h1 id="hero-title">One test framework for <span>web, Android and iOS.</span></h1>
          <p className="hero-copy">Give your agent one CLI to run Playwright tests and native mobile tests. Share a scenario across platforms and get a validated execution receipt for each target.</p>
          <div className="actions"><a className="button primary" href="#start">Run it yourself <span aria-hidden="true">↓</span></a><a className="button secondary" href={`${repository}/blob/main/docs/agent-setup.md`}>Connect your agent ↗</a></div>
          <p className="small-note">Local execution · No account required · Apache-2.0</p>
          <p className="small-note">Native Android emulator and iOS Simulator drivers are experimental.</p>
        </div>
        <Recording name="healthy" />
      </section>
      <div className="principles wrap"><span>Existing Playwright specs</span><span>Shared TypeScript fixture</span><span>Explicit assertions</span><span>JSON receipts</span></div>

      <section className="section wrap" id="framework" aria-labelledby="framework-heading">
        <div className="section-heading"><p className="eyebrow">One spec, three targets</p><h2 id="framework-heading">Check the same outcome on every platform.</h2><p>Keep existing browser tests. For a shared journey, use <code>createTargetTest</code> from <code>@9l/playwright</code>. Map test IDs to controls in each app, then use the same <code>app</code> fixture to fill, tap and assert.</p></div>
        <div className="status-grid">
          <article><span className="badge">Web</span><h3>Playwright in Chromium</h3><p>Run a spec with your existing configuration. Connect Codex or Claude Code through MCP to inspect a page, assess a test and reproduce a failure.</p><a className="text-link" href={documentation}>Run a Playwright project →</a></article>
          <article><span className="badge">Android / experimental</span><h3>Android emulator</h3><p>Build the native driver locally with a JDK and Android SDK. Run a trusted APK on a configured emulator and check its native controls.</p><code>9l driver install android</code></article>
          <article><span className="badge">iOS / experimental</span><h3>iOS Simulator</h3><p>Use Xcode on macOS to build the native driver and exercise a trusted Simulator app. The driver uses XCTest to interact with the app.</p><code>9l driver install ios</code></article>
        </div>
        <div className="boundary"><strong>Give the agent the right commands.</strong><p>Use the shell for <code>9l driver list</code>, <code>9l driver doctor</code> and <code>9l run --sdk --target</code>. MCP’s <code>run_test</code> cannot select mobile targets. Request JSON with <code>--format json</code> and check every job before reporting success.</p><a href={`${repository}/blob/main/docs/device-protocol.md#install-and-check-drivers`}>Driver setup →</a> · <a href={`${repository}/blob/main/docs/agent-prompts.md#native-mobile-tests`}>Agent prompts →</a> · <a href={`${repository}/blob/main/docs/compatibility.md`}>Compatibility →</a></div>
      </section>

      <section className="section wrap" id="failure" aria-labelledby="failure-heading">
        <div className="dashboard-grid">
          <div className="section-heading">
            <p className="eyebrow">Recorded with 9lives 0.9.0</p>
            <h2 id="failure-heading">The transfer went through. Was the amount right?</h2>
            <p>We planted a wrong amount in each demo app. Every tap succeeded. The final text assertion caught the error on all three targets.</p>
            <p>The clips align screenshots from real runs by test step. The apps use simulated transfers.</p>
            <a className="text-link" href={`${repository}/blob/main/demo/transfer/transfer.spec.ts`}>Read the shared spec →</a>
          </div>
          <Recording name="defect" />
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
            <a className="text-link" href={`${repository}/blob/main/docs/cli.md#local-dashboard`}>Read the dashboard guide <span aria-hidden="true">→</span></a>
          </div>
          <figure className="dashboard-preview">
            <a href="/dashboard/runs.webp" aria-label="Open the full-size run list screenshot"><Image src="/dashboard/runs.webp" alt="Dashboard with a passing checkout run and a failed run with a View failures link" width={1290} height={755} unoptimized /></a>
            <a href="/dashboard/assertion.webp" aria-label="Open the full-size assertion screenshot"><Image src="/dashboard/assertion.webp" alt="Failed checkout assertion expected Order confirmed: 1 item and received Order missing" width={1191} height={524} unoptimized /></a>
            <figcaption>Two recorded checkout runs. The failing test shows the source line and the expected and actual text.</figcaption>
          </figure>
        </div>
      </section>

      <section className="section wrap" id="demo" aria-labelledby="demo-heading">
        <div className="section-heading"><p className="eyebrow">Browser examples</p><h2 id="demo-heading">See what a test actually catches.</h2><p>Follow a locator repair, find a missing assertion, or inspect a real agent run and checked application fix. Choose where to begin.</p></div>
        <div className="story-grid">{stories.map(story => <a className="story-card" key={story.id} href={`/demo.html#${story.id}`}><span className="story-number">{story.number} <span aria-hidden="true">↗</span></span><h3>{story.title}</h3><p>{story.copy}</p><span className="story-label">{story.label}</span></a>)}</div>
        <p className="section-note">Seven Chromium executions on a synthetic profile app show how the fix was checked. Opening the demo does not run an agent. <a href="/demo.html#proof">Inspect a real test run →</a> The first three tabs explain the workflow. The last two show recorded execution. Full traces scroll, highlights stay easy to find, and evidence extracts are downloadable.</p>
      </section>

      <div className="wrap">
        <a className="hunt-banner" href="/hunt.html" aria-label="Play The Great Little Hunt" aria-describedby="hunt-banner-description">
          <Image src="/hunt/replays/cats-healthy/frame-0.png" alt="" width={850} height={600} unoptimized />
          <div className="hunt-banner-copy">
            <strong>The Great Little Hunt</strong>
            <p id="hunt-banner-description">Find the hidden cats and see how 9lives and Jev catch a scoring bug.</p>
          </div>
          <span className="hunt-banner-cta">Play <span aria-hidden="true">→</span></span>
        </a>
      </div>

      <section className="section wrap" id="workflow" aria-labelledby="workflow-heading">
        <div className="section-heading"><p className="eyebrow">Browser tools for coding agents</p><h2 id="workflow-heading">Reproduce a failure. Check the fix.</h2><p>9lives gives a coding agent execution tools. Your reviewed tests decide which behavior matters.</p></div>
        <div className="workflow-grid">{workflow.map(step => <article key={step.number}><span className="step-number">{step.number}</span><h3>{step.title}</h3><p>{step.copy}</p><code>{step.tool}</code></article>)}</div>
        <div className="boundary"><strong>A pass has a precise meaning.</strong><p>A passing receipt means the test’s assertions passed and the execution report was validated. Confirmation shows the test distinguishes two revisions. A caught fault means an assertion failed under that fault. None establishes full requirement coverage.</p><a href={`${repository}/blob/main/docs/README.md`}>Read the contracts and limits →</a></div>
      </section>

      <section className="section wrap start-section" id="start" aria-labelledby="start-heading">
        <div className="section-heading"><p className="eyebrow">Start locally</p><h2 id="start-heading">Run your first spec.</h2><p>The Go runner uses your project’s installed Playwright and configuration. The SDK is optional for browser tests. For native targets, install the matching SDK and follow the <a href={transferGuide}>shared test guide</a>. You can run ordinary specs without an AI model or QualityMax account.</p><p className="small-note">Native CLI · x64 &amp; ARM64 · Chromium qualified · Experimental Android &amp; iOS Simulator</p></div>
        <div className="command-stack"><Command label="01 / Install the CLI on macOS or Linux" value={installCommand} /><Command label="02 / Add the binary to PATH" value={pathCommand} /><Command label="03 / Run one existing Playwright spec" value={runCommand} /><p className="small-note">Replace the spec path with your own. Your project needs Playwright dependencies and browsers. <a href={`${repository}/blob/main/docs/install.md#windows`}>Windows ZIP installation</a> · <a href={`${repository}/blob/main/docs/run-existing-project.md`}>Quickstart</a> · <a href={`${repository}/blob/main/demo/first-run/README.md`}>Runnable example</a></p></div>
        <div className="agent-card"><div><p className="eyebrow">Inside your coding agent</p><h3>Connect the tools through MCP.</h3><p>The 9lives MCP server exposes run, assess, heal, confirm, page inspection, and reproduction tools. Start a page check with <code>scan_url</code>. Use the QA skill for requirements and source provenance. Codex and Claude setup live in the agent guide.</p><a className="text-link" href={`${repository}/blob/main/docs/agent-setup.md`}>Set up your agent →</a></div><div><Command label="Example / Claude Code" value={mcpCommand} /><p className="small-note">Optional SDK: named steps and bounded goals. Goals still need explicit assertions; goal completion is unverified.</p><a className="text-link" href={`${repository}/blob/main/docs/goals.md`}>Read goal contracts →</a></div></div>
      </section>

      <section className="section wrap" id="page-checks" aria-labelledby="page-checks-heading">
        <div className="section-heading"><p className="eyebrow">Before the reproduction</p><h2 id="page-checks-heading">Inspect the page. Find the next test.</h2><p>One Chromium load gives nine categories of observations. <code>inspect_page</code> ranks controls and locators; <code>generate_playwright_repro</code> writes a reviewable spec for a finding.</p></div>
        <div className="check-grid">{pageChecks.map(([name, copy]) => <article key={name}><h3>{name}</h3><p>{copy}</p></article>)}</div>
        <Command label="Scan a public page" value={scanCommand} />
        <p className="section-note">Scans are observations, not test results. Load timings are from one cold visit; INP is not measured. Authenticated pages need explicit consent, and loopback targets need <code>--allow-private-network</code>. <a href={`${repository}/blob/main/docs/scan.md`}>Page-check guide →</a></p>
      </section>

      <section className="section wrap" id="status" aria-labelledby="status-heading">
        <div className="section-heading"><p className="eyebrow">Current capabilities</p><h2 id="status-heading">Choose a qualified starting point.</h2></div>
        <div className="status-grid"><article><span className="badge">Available</span><h3>Local execution &amp; assessment</h3><p>Plans, bounded runs, cancellation, terminal receipts, advisory static assessment, page checks, and a built-in MCP server. Existing Playwright specs stay usable.</p></article><article><span className="badge">Experimental</span><h3>Healing, confirmation, fault testing &amp; mobile</h3><p>Supported locator repairs are verified in isolation. Confirmation compares revisions. Fault testing challenges fetch/XHR paths. Native driver checks cover the documented Android emulator and iOS Simulator fixtures.</p></article><article><span className="badge">Planned</span><h3>Broader behavioral verification</h3><p>Independent verification currently covers HTTP postconditions. Broader checks, verified replay and wider mobile qualification are planned. Other browser engines are unqualified.</p></article></div>
        <details className="legacy-note"><summary>Using the original Python package?</summary><p>Python remains in maintenance mode for existing workflows, with no removal date set. Use Go for new Playwright projects. Check <code>9l --version</code> when both distributions are installed.</p><code>uv tool install 9lives</code><p><a href={migrationGuide}>Read the migration guide</a> · <a href="https://github.com/Quality-Max/9lives">Python source</a></p></details>
      </section>

      <section className="section wrap" id="cloud" aria-labelledby="cloud-heading">
        <div className="section-heading"><p className="eyebrow">9lives + QualityMax Cloud</p><h2 id="cloud-heading">Bring the framework into a hosted workflow.</h2><p>QualityMax runs 9lives in hosted coding-agent sessions and reads its execution receipts alongside QualityMax-managed test results. Use the platform for hosted test management, execution, and team workflows.</p><p>Local execution stays available without an account. Local passing results and cloud-verified results are reported separately; hosted sessions use their own qualified runner version.</p></div>
        <div className="actions"><a className="button primary" href="https://qualitymax.io">Explore QualityMax Cloud ↗</a><a className="text-link" href={`${repository}/blob/main/docs/qualitymax-coding-sessions.md`}>Read the integration contract →</a></div>
      </section>

      <section className="section wrap" id="ecosystem" aria-labelledby="ecosystem-heading"><div className="section-heading"><p className="eyebrow">Built by QualityMax</p><h2 id="ecosystem-heading">Open source, with room to contribute.</h2><p>9lives is part of the QualityMax ecosystem. Help improve tests, qualify more devices, or contribute to the framework. Choose the companion tools for hosted management, a QA terminal, and separate quality reviews.</p></div><div className="ecosystem-grid">{ecosystem.map(item => <a href={item.href} key={item.title}><h3>{item.title}<span aria-hidden="true">↗</span></h3><p>{item.copy}</p></a>)}</div><p className="section-note">Featured in <a href="https://aiinqa.com/ai-in-qa-issue-18/" target="_blank" rel="noreferrer">AI in QA — Issue #18</a>. Find community <a href="/memes">memes</a> and examples in the repository. The original Python package is listed in <a href="https://github.com/cleder/awesome-python-testing" target="_blank" rel="noreferrer">awesome-python-testing</a>.</p></section>
      <section className="closing wrap"><p className="eyebrow">Build with 9lives</p><h2>Bring your project.<br />Keep the evidence.</h2><div className="actions"><a className="button primary" href={documentation}>Start with the quickstart ↗</a><a className="button secondary" href={repository}>Explore the repository ↗</a></div></section>
      <div className="wrap community-links">
        <a href={productHunt}>Product Hunt ↗</a> · <a href={launchThread}>Launch story ↗</a>
        <a className="rethera-radar" href="https://tech.rethera.de/">
          <Image className="brand-dark" src="/brand/rethera-dark.svg" alt="" width={97} height={24} unoptimized />
          <Image className="brand-light" src="/brand/rethera-light.svg" alt="" width={97} height={24} unoptimized />
          <span>Rethera lists 9lives in the Trial ring of its Tech Radar.</span>
        </a>
      </div>
    </main>
    <footer className="wrap"><div className="footer-top"><Brand /><p>9lives · Open-source testing framework<br /><span>Built by QualityMax. Apache-2.0.</span></p><a href={`${repository}/issues`}>Questions &amp; feedback ↗</a></div><nav aria-label="Legal information"><a href="https://qualitymax.io/legal">Imprint / Impressum</a><a href="https://qualitymax.io/privacy">Privacy / Datenschutz</a><a href="https://qualitymax.io/terms">Terms / Nutzungsbedingungen</a><button type="button" data-qm-cookie-settings hidden>Cookie Settings</button></nav><details><summary>QualityMax service contract information</summary><p><a href="https://qualitymax.io/legal/widerruf">Withdrawal / Widerruf</a> · <a href="https://qualitymax.io/cancel-contract">Cancel contract / Vertrag kündigen</a></p></details><p className="small-note">© 2026 QualityMax · Legal information is maintained on qualitymax.io.</p></footer>
  </>;
}
