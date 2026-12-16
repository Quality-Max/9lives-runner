import { Guide, metadataFor, Sample, source } from '../../guide';

const topic = {
  path: '/docs/mcp',
  title: 'Playwright testing with the 9lives MCP server',
  heading: 'How can a coding agent check a Playwright result?',
  description: 'Connect an agent to the local 9lives MCP server. Run a Playwright spec, interpret passed, failed and incomplete results, and inspect target assertions.',
};
export const metadata = metadataFor(topic);

export default function AgentGuide() {
  return <Guide topic={topic}>
    <p>The local 9lives MCP server lets a coding agent call <code>run_test</code> and inspect a validated execution result. Only <code>passed</code> establishes that the spec passed. The assertions determine which behavior that covers.</p>
    <h2>Connect a trusted project</h2>
    <p>First <a href="/docs/quickstart">run a spec locally</a>. Start the host in the project root. The server uses standard input and output and needs no hosted account. Authorize only tests and environments you trust to run code in.</p>
    <Sample label="Claude Code">{'claude mcp add 9lives -- 9l mcp'}</Sample>
    <p>For other clients use command <code>9l</code> with argument <code>mcp</code>. Check the list of tools after connecting. Replace the example path with a reviewed test in your project.</p>
    <Sample label="Arguments for run_test">{'{ "spec": "tests/checkout.spec.ts" }'}</Sample>
    <h2>What should the agent report?</h2>
    <p><strong>Passed.</strong> Identify the assertion and what it checked. In the <a href="/mosaicast">music player example</a>, seeing Pause tells you nothing about which title the player shows.</p>
    <p><strong>Failed.</strong> Locate the failing operation. Distinguish a wrong value from a setup error before proposing a fix.</p>
    <p><strong>Incomplete.</strong> Treat missing evidence as unresolved. A model’s account of a completed goal cannot substitute for a passing test.</p>
    <h2>Can an agent run a mobile target?</h2>
    <p>Check whether <code>run_test</code> advertises <code>target</code>. If available, request one configured project per call and inspect its status, validation, executed tests and <code>targetAssertions</code>. Otherwise use the CLI with <code>9l run --sdk --target</code>. See the <a href={source + 'docs/mcp.md#run-one-sdk-target'}>Android example and response fields</a>.</p>
  </Guide>;
}
