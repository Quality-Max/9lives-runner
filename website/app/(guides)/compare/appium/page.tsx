import { results, matched } from '../../../research/android-visibility/results';
import { Guide, metadataFor, source } from '../../guide';
import { count, guide, study, tokens } from '../tokens';

const { run, mcpRun, screen } = tokens;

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
    <h2>What does a coding agent write and read with each tool?</h2>
    <p>We gave both stacks the same transfer flow on one Android emulator and counted estimated tokens with the experimental <a href={guide}>9lives token meter</a>. From the command line, <code>9l run</code> wrote {run.nine.written} and read {run.nine.read}. Appium through WebdriverIO with <code>logLevel: &apos;error&apos;</code> wrote {run.wdio.written} and read {run.wdio.read}. At WebdriverIO&apos;s default log level the same run read {count(run.wdioDefaultLog.read)}.</p>
    <p>Over MCP, 9lives ran the flow in {mcpRun.nine.calls} call that wrote {mcpRun.nine.written} and read {mcpRun.nine.read}. <code>appium-mcp</code> has no test of its own, so a script made {mcpRun.appium.calls} calls in place of a model. They wrote {mcpRun.appium.written} and read {mcpRun.appium.read}. Its instructions and tool definitions put {count(mcpRun.appium.context)} estimated tokens in context, against {count(mcpRun.nine.context)} for 9lives. Reading one screen returned {count(screen.nine.read)} from 9lives, {count(screen.appiumLocators.read)} from the <code>appium-mcp</code> locator tool and {count(screen.appiumSource.read)} from its page source.</p>
    <p>Each number is one run on a five-control screen. It estimates tokens and does not report a provider&apos;s billed usage. The Appium server was already running and is not counted. We maintain 9lives. Read the <a href={study}>method and limits</a>, then meter your own flow.</p>
  </Guide>;
}
