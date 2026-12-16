import { results, matched } from '../../../research/android-visibility/results';
import { Guide, metadataFor, source } from '../../guide';

const topic = {
  path: '/compare/appium',
  title: '9lives vs Appium for native mobile testing',
  heading: 'When should I use 9lives or keep Appium?',
  description: 'Compare TypeScript fixtures, native drivers and device support. Inspect paired Android measurements for 9lives and Appium with WebdriverIO.',
};
export const metadata = metadataFor(topic);

export default function Appium() {
  return <Guide topic={topic}>
    <p>Keep Appium if you depend on its WebDriver clients or devices outside the 9lives test matrix. Try 9lives if you want to share a TypeScript assertion across Chromium, an Android emulator and iOS Simulator using Playwright Test.</p>
    <h2>Can I keep my existing tests?</h2>
    <p>Keep ordinary Playwright specs for Chromium. The experimental native drivers use an <a href="/playwright-mobile-testing">app fixture</a> and require matching app controls. For WebdriverIO helpers, review the <a href={source + 'docs/native-steps.md'}>supported NativeSteps subset</a> before moving any calls.</p>
    <p>An attached Android phone requires the separate <a href={source + 'docs/android-driver.md'}>Appium path</a> in 9lives. Only one phone was qualified. Real iPhone execution remains unqualified.</p>
    <h2>How did the Android runs compare?</h2>
    <p>In our <a href="/research/android-visibility">{matched} paired journeys</a>, median in-app time was {results[0].median.toFixed(2)} seconds for 9lives and {results[1].median.toFixed(2)} seconds for Appium with WebdriverIO. Both completed every journey. These times exclude startup and setup.</p>
    <p>We used one private React Native app on one Android 15 emulator on a Mac. Four journeys shared a session. In an <a href="/research/android-stability">earlier study</a>, 9lives verified 97 of 100 journeys and Appium verified all 100. Measure both completion and elapsed time on your own app before switching.</p>
  </Guide>;
}
