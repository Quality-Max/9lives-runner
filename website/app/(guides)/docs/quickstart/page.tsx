import { Guide, metadataFor, Sample, source } from '../../guide';

const topic = {
  path: '/docs/quickstart',
  title: 'Run existing Playwright tests locally | 9lives quickstart',
  heading: 'How do I run an existing Playwright test with 9lives?',
  description: 'Install the 9lives CLI, run one Chromium spec with your existing Playwright configuration and read the JSON result. No SDK or account required.',
};
export const metadata = metadataFor(topic);

export default function Quickstart() {
  return <Guide topic={topic}>
    <p>Run <code>9l run</code> from your application’s project root. Keep the spec, assertions and Playwright configuration you already use. For an ordinary Chromium test you only need the CLI and your project dependencies.</p>
    <h2>Start with a known passing test</h2>
    <p>Use Node 22 or newer and install your project’s locked dependencies. Start the app or let Playwright’s <code>webServer</code> start it. Use a test environment with controlled data. If you need a sample, try the <a href={source + 'demo/first-run/README.md'}>first-run demo</a>.</p>
    <Sample label="macOS or Linux">{`curl -fsSL https://9lives.run/install.sh | sh
export PATH="$HOME/.local/share/9lives-runner/bin:$PATH"
npm exec playwright install chromium
9l doctor`}</Sample>
    <p>For Windows, manual downloads and checksums, see <a href={source + 'docs/install.md'}>installation options</a>. The older Python package also installs a command named <code>9l</code>. Check which executable your shell finds if commands are missing.</p>
    <h2>Plan and run one spec</h2>
    <p>Replace the path below with your spec. The plan lists jobs without executing assertions. If your configuration has several projects, select the Chromium project by its configured name with <code>--project</code>.</p>
    <Sample label="From the project root">{`9l plan tests/checkout.spec.ts --format json
9l run tests/checkout.spec.ts --timeout 2m --attempts 1 --format json`}</Sample>
    <h2>What counts as a pass?</h2>
    <p>Look for exit code 0, <code>outcome: &quot;passed&quot;</code> and <code>complete: true</code>. Review the checks in the spec. A passing button check can still miss a <a href="/mosaicast">wrong song title</a>.</p>
    <p>For missing browsers, configuration errors or explicit environment forwarding, use the <a href={source + 'docs/run-existing-project.md'}>troubleshooting guide</a>. To give a coding agent access to the runner, <a href="/docs/mcp">connect through MCP</a>.</p>
  </Guide>;
}
