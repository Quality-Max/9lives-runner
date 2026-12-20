import Link from 'next/link';
import { ArrowRight, ArrowUpRight, Bot, FileCheck2, Globe, Layers, Smartphone, TabletSmartphone, Terminal } from 'lucide-react';
import { Frame, docMeta } from './frame';
import { ReceiptDemo } from './receipt-demo';
import { CopyButton } from '../../copy-button';

const title = '9lives documentation';
export const metadata = docMeta('/docs', '9lives Docs | Playwright, Android and iOS testing');
const sections = [
  { id: 'start', heading: 'Choose a platform' },
  { id: 'example', heading: 'One test, three targets' },
  { id: 'install', heading: 'Install the CLI' },
  { id: 'explore', heading: 'Explore the toolkit' },
];
const platforms = [
  { slug: 'quickstart', label: 'Web', detail: 'Playwright · Chromium', icon: Globe },
  { slug: 'native-ios', label: 'iOS Simulator', detail: 'Native XCTest driver', icon: Smartphone },
  { slug: 'native-android', label: 'Android', detail: 'Native instrumentation', icon: TabletSmartphone },
];
const topics = [
  { slug: 'native-batch', label: 'Reuse a device', detail: 'Skip repeated boots when a clean app state can be verified between tests.', icon: Layers },
  { slug: 'mcp', label: 'Connect a coding agent', detail: 'Let an agent run a trusted spec through MCP and inspect the evidence.', icon: Bot },
  { slug: 'read-results', label: 'Understand a result', detail: 'Distinguish a failed assertion from a setup error or an incomplete run.', icon: FileCheck2 },
  { slug: 'cli', label: 'Look up a command', detail: 'Plan jobs, control deadlines, open the dashboard and export results.', icon: Terminal },
];
const install = 'curl -fsSL https://9lives.run/install.sh | sh\nexport PATH="$HOME/.local/share/9lives-runner/bin:$PATH"\n9l --version';

export default function Docs() {
  return <Frame path="/docs" title={title} sections={sections}>
    <p className="docs-lead">Run Playwright tests locally or in <Link href="/docs/ci">CI</Link>. Share a TypeScript test across web, Android and iOS Simulator. <Link href="/docs/agent-setup">Connect your coding agent</Link> to inspect results for each platform.</p>
    <h2 id="start">Choose a platform</h2>
    <div className="docs-platforms">{platforms.map(({ slug, label, detail, icon: Icon }) =>
      <a key={slug} href={'/docs/' + slug}>
        <Icon size={23}/><ArrowUpRight size={17} /><strong>{label}</strong><span>{detail}</span>
      </a>)}</div>
    <p className="docs-note">Both native drivers are experimental. They run without an Appium server. <Link href="/docs/compatibility">Check compatibility</Link></p>
    <h2 id="example">One test, three targets</h2>
    <p className="docs-intro">The same test sends $5 on each platform. Switch builds to see which check catches the wrong amount.</p>
    <ReceiptDemo />
    <div className="docs-actions"><Link href="/docs/transfer">Run the example <ArrowRight size={15}/></Link>
      <a href="https://9lives.run/transfer-demo">Watch the recording <ArrowUpRight size={15}/></a></div>
    <h2 id="install">Install the CLI</h2>
    <p className="docs-intro">On macOS or Linux, install the Go runner in your home directory. Existing browser specs can use your project’s Playwright installation without a 9lives account or SDK.</p>
    <figure className="doc-snippet"><figcaption>Terminal<CopyButton value={install}/></figcaption><pre><code>{install}</code></pre></figure>
    <div className="docs-actions"><Link href="/docs/quickstart">Run your first spec <ArrowRight size={15}/></Link>
      <Link href="/docs/install">Windows, SDK and manual installation <ArrowRight size={15}/></Link></div>
    <h2 id="explore">Explore the toolkit</h2>
    <p className="docs-intro"><Link href="/docs/testing-workflows">Compare workflows</Link> for your project or start with a task below.</p>
    <div className="docs-topics">{topics.map(({slug,label,detail,icon: Icon}) =>
      <a href={'/docs/' + slug} key={slug}><Icon size={20}/><strong>{label}</strong><span>{detail}</span></a>)}</div>
    <p className="docs-intro">Want to know whether a passing spec can catch a defect? Try <Link href="/docs/prove">injecting a network fault</Link>, <Link href="/docs/verify">checking the stored result</Link> or <Link href="/docs/confirm">comparing a fix across revisions</Link>.</p>
  </Frame>;
}
