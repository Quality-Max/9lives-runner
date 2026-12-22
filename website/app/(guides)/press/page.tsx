import { Guide, metadataFor, demo, source } from '../guide';
import { repository } from '../../discovery';

const topic = {
  path: '/press',
  title: '9lives by QualityMax | Press kit, demos and research',
  heading: '9lives press kit',
  description: 'Find the 9lives project description, logo, demo recordings, source code and research methodology for coverage of the open-source testing framework.',
};
export const metadata = metadataFor(topic);

export default function Press() {
  return <Guide topic={topic}>
    <p>9lives by QualityMax is an open-source Playwright E2E testing framework for developers and coding agents. Write one TypeScript test for web, Android and iOS. The CLI and MCP server return structured results for each platform so agents can distinguish a failed assertion from a missing report. Native mobile is experimental. Local runs need no account.</p>
    <h2>What can I show?</h2>
    <p>One TypeScript scenario checks a simulated $5 transfer in Chromium, on an Android emulator and in iOS Simulator. The native drivers are experimental. The demo uses matching test IDs and deliberately altered receipts.</p>
    <p><a href="/transfer/native.mp4">Watch the 28-second recording</a> · <a href="/transfer/native.en.vtt">English captions</a> · <a href={demo}>Reproduce the test</a></p>
    <p><a href="/9lives-qualitymax-logo.png">9lives by QualityMax logo</a> · <a href="/og.png">Social preview</a> · <a href="/transfer/defect.png">Broken receipt screenshot</a></p>
    <h2>Where can I verify a claim?</h2>
    <p>Read the <a href="/research">engineering studies</a> for test conditions, incomplete runs and limits. The team maintains both the framework and these studies. The public transfer fixture is separate from the private React Native app used for Android timings.</p>
    <p><a href={repository}>Source code</a> · <a href={source + 'LICENSE'}>Apache-2.0 license</a> · <a href={source + 'docs/compatibility.md'}>Compatibility</a> · <a href={repository + '/issues'}>Ask a public technical question</a></p>
  </Guide>;
}
