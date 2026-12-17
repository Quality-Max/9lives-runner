import { docsUrl } from '../../discovery';
import { demo, Guide, metadataFor, Sample, source } from '../guide';

const topic = {
  path: '/playwright-ios',
  title: 'Test native apps in iOS Simulator with Playwright | 9lives',
  heading: 'Can I run a TypeScript test in iOS Simulator?',
  description: 'Use the experimental 9lives XCTest driver with Playwright Test on a Mac. Prepare iOS Simulator, build the sample app and check its displayed receipt.',
};
export const metadata = metadataFor(topic);

export default function IOS() {
  return <Guide topic={topic}>
    <p>9lives can run a Playwright Test scenario against a native app in iOS Simulator using the experimental XCTest driver. Qualification is limited to one documented Mac. Real iPhones and hosted CI remain unqualified.</p>
    <p><a href={docsUrl('/docs/native-ios')}>Follow the native XCTest quickstart →</a></p>
    <h2>Which Mac and runtime do I need?</h2>
    <p>Follow the <a href={demo + '#add-native-targets'}>transfer demo setup</a> on Apple silicon with full Xcode, an iPhone 16 device type and a compatible Simulator runtime. Set <code>NINELIVES_IOS_OS</code> to the installed runtime version. Review the <a href={source + 'docs/device-protocol.md'}>native driver requirements</a> before building.</p>
    <Sample label="From the prepared 9lives repository">{`9l driver install ios
9l driver doctor ios
node scripts/build-ios-fixture.cjs`}</Sample>
    <h2>How do I check the result?</h2>
    <p>Follow the <a href={demo + '#run-the-same-assertion-twice'}>two-run example</a> with only <code>--target ios:finance</code>. Allow time for a cold boot. The healthy app displays “Sent $5”. Look for a failed text assertion against “Sent $999” on the deliberately altered build.</p>
    <h2>What about navigation?</h2>
    <p>Use controls exposed by your app. In <a href="/mosaicast">Mosaicast</a>, the iOS test taps the app’s Back button while the Android test uses the system Back key. Both check the same song title on return.</p>
  </Guide>;
}
