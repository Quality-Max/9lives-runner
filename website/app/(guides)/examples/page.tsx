import { docsUrl } from '../../discovery';
import { demo, Guide, metadataFor, Sample, source } from '../guide';

const topic = {
  path: '/examples',
  title: 'Playwright examples for checkout, Android and iOS | 9lives',
  heading: 'Playwright examples for web and mobile',
  description: 'Catch a duplicate booking, a wrong transfer amount or a wrong song. Run the tests locally or connect GitHub Actions, GitLab CI, VS Code and coding agents.',
};
export const metadata = metadataFor(topic);

const shop = source + 'examples/ticket-shop/';

export default function Examples() {
  return <Guide topic={topic}>
    <p>A checkout can confirm the right price and save the wrong one. A player can show a pause button and play the wrong track. Each example pairs a working app with a change the test should catch.</p>
    <p><a href="#checkout">Checkout and retries</a> · <a href="#mobile">Android and iOS</a> · <a href="#integrations">CI and coding agents</a></p>

    <h2 id="checkout">Can a retry sell the same ticket twice?</h2>
    <p>The local ticket shop has one seat left. The first request reaches the server and saves the order. Playwright drops the response so the buyer sees a retry button. The test checks the order list both before and after the retry.</p>
    <Sample label="Lose the first response after the server saves the order">{`await page.route('**/orders?*', async route => {
  const response = await route.fetch();
  await response.dispose();
  await route.abort('failed');
}, {times: 1});`}</Sample>
    <p>Two more tests check that a $5 discount changes the saved total from $25 to $20 and that exactly one of two buyers gets the last seat. The second buyer must see “Sold out”.</p>
    <p><a href={shop + 'tests/booking.spec.ts'}>Read all three tests</a> · <a href={docsUrl('/docs/ticket-shop')}>Set up the ticket shop</a></p>
    <p>With Git, Node 24 and the <a href={docsUrl('/docs/install')}>9lives CLI</a> installed, fetch the example and run it in Chromium. It uses synthetic orders on your machine.</p>
    <Sample label="Run the working shop, then check all three defects">{`git clone --depth 1 --filter=blob:none --sparse https://github.com/Quality-Max/9lives-runner.git
cd 9lives-runner
git sparse-checkout set examples/ticket-shop
cd examples/ticket-shop
npm ci --ignore-scripts
npm exec -- playwright install chromium
9l doctor
npm test
npm run test:faults`}</Sample>
    <p>Open <code>tickets.html</code> for the regular run. The <a href={shop + 'check-faults.mjs'}>fault check</a> starts with three passing tests. It then changes one behavior at a time and requires only the matching test to fail an assertion.</p>

    <h2 id="mobile">What can you check on Android and iOS?</h2>
    <p><strong>Money transfers.</strong> Send a simulated $5. Check the amount on the receipt in Chromium, on an Android emulator and in iOS Simulator. Try the <a href="/transfer-demo">recorded transfer</a> and <a href={demo}>run the shared TypeScript spec</a>.</p>
    <p><strong>Music selection.</strong> Pick “Last light” on page two in Mosaicast’s offline demo. The pause button still appears when the wrong track opens. <a href="/mosaicast">Replay the selection</a> or <a href={source + 'demo/mosaicast/demo.spec.ts'}>read the native test</a>.</p>
    <Sample label="Check the selected track in Mosaicast">{`await app.getByTestId('now-playing-title').toHaveText('Last light');`}</Sample>
    <p>Both native drivers are experimental. The <a href="/playwright-mobile-testing">mobile guide</a> explains how the shared <code>app</code> fixture works. Browser request interception stays in the web example.</p>

    <h2 id="integrations">Run the ticket shop in CI or from your editor</h2>
    <p><a href={source + '.github/workflows/ticket-shop.yml'}>GitHub Actions</a> runs the suite when the example changes. The <a href={shop + '.gitlab-ci.yml'}>GitLab CI job</a> adds the regular test results to the pipeline as JUnit. Both use the same <a href={shop + 'ci-linux.sh'}>Linux script</a>. See <a href={docsUrl('/docs/ci')}>how to adapt CI to your project</a>.</p>
    <p><a href={shop + '.vscode/tasks.json'}>VS Code tasks</a> run the shop or the three defects. Open the ticket shop folder as your workspace after installing dependencies.</p>
    <p>For a coding agent, start the <a href={docsUrl('/docs/mcp')}>MCP server</a> in the trusted ticket shop directory. Ask the agent to check the actual run as well as read the spec.</p>
    <Sample label="Prompt for an agent with 9lives MCP">{`Use assess_test on tests/booking.spec.ts. How does the test detect a duplicate booking?
Use run_test on the same file. Require three passes and zero skips. Report any missing evidence. Leave the tests unchanged.`}</Sample>
    <h2 id="agent-guides">What should a coding agent check?</h2>
    <ul>
      <li><a href={docsUrl('/docs/agent-results')}>Compare reporters and get agent-ready Playwright results</a></li>
      <li><a href={docsUrl('/docs/run-one-playwright-spec')}>Explain a single failing Playwright spec</a></li>
      <li><a href={docsUrl('/docs/which-playwright-tests-ran')}>Verify which tests actually ran</a></li>
      <li><a href={docsUrl('/docs/playwright-mcp-options')}>Choose a local Playwright MCP server</a></li>
      <li><a href={docsUrl('/docs/missing-playwright-report')}>Distinguish a missing CI report from an assertion failure</a></li>
      <li><a href={docsUrl('/docs/checkout-total-assertion')}>Check whether checkout asserts the saved total</a></li>
      <li><a href={docsUrl('/docs/local-browser-regression')}>Run local regression tests with Codex or Claude Code</a></li>
      <li><a href={docsUrl('/docs/ai-browser-test-benchmarks')}>Compare evidence on AI-written browser tests</a></li>
    </ul>
  </Guide>;
}
