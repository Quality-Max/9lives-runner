import { demo, Guide, metadataFor, Sample, source } from '../guide';

const topic = {
  path: '/playwright-mobile-testing',
  title: 'Playwright Test for native mobile apps and web | 9lives',
  heading: 'Can I share a Playwright test across web and native apps?',
  description: 'Check the same receipt in Chromium, on an Android emulator and in iOS Simulator with a 9lives TypeScript fixture and experimental native drivers.',
};
export const metadata = metadataFor(topic);

export default function MobileGuide() {
  return <Guide topic={topic}>
    <p>Yes, if your apps expose matching controls. With 9lives, Playwright Test runs the TypeScript scenario. The <code>app</code> fixture drives Chromium and uses experimental native drivers for Android emulators and iOS Simulator.</p>
    <h2>Which parts of a test can I reuse?</h2>
    <p>Use <code>createTargetTest</code> from <code>@9l/playwright</code> to configure each platform. Share test IDs, actions and assertions. Keep browser APIs such as <code>page.route()</code> in web tests. An existing spec that uses <code>page</code> needs adaptation for native controls.</p>
    <Sample label="Receipt check from the transfer demo">{`const android = info.project.name === 'android:finance';
const expected = android ? 'Sent $5 to Ada' : 'Sent $5';
await app.getByTestId('receipt').toHaveText(expected, 15_000, {poll: false});`}</Sample>
    <p>In the <a href={source + 'demo/transfer/transfer.spec.ts'}>full test</a>, Android asks for a recipient. After sending a simulated $5, all three targets check the displayed amount. The broken builds show $6 on web and Android and $999 on iOS. The check catches those amounts without making a claim about a bank balance.</p>
    <p><a href="/transfer-demo">Try the interactive demo</a> · <a href="/transfer/native.mp4">Watch both outcomes</a> · <a href={demo}>Run the open-source example</a></p>
    <h2>Do I need an Appium server?</h2>
    <p>The experimental <a href="/playwright-android">Android instrumentation</a> and <a href="/playwright-ios">iOS XCTest</a> drivers work without Appium. Check the <a href={source + 'docs/targets.md'}>shared API</a> before moving a test that relies on platform-specific features.</p>
    <p>For an attached Android phone, review the separate <a href="/compare/appium">Appium option</a>. For a YAML-based suite, see <a href="/compare/maestro">how the same check looks in Maestro</a>.</p>
  </Guide>;
}
