import './timing-table.css';
import { timing } from '../maestro-timing';
import { Guide, metadataFor, Sample } from '../../guide';
import { count, guide, study, tokens } from '../tokens';

const { run, defect, mcpRun, screen } = tokens;
const timingEvidence = 'https://github.com/Quality-Max/9lives-runner/blob/main/docs/benchmarks/2026-12-19/maestro-timing.json';

function TimingRows({ study }: { study: (typeof timing)[keyof typeof timing] }) {
  return (['9lives', 'Maestro'] as const).map(tool => <tr key={tool}>
    <th scope="row">{tool}</th>
    <td>{study.completed[tool]}/{study.pairs}</td>
    <td>{study.coldRunSeconds[tool].median.toFixed(2)} / {study.coldRunSeconds[tool].p90.toFixed(2)}</td>
    <td>{study.inAppSeconds[tool].median.toFixed(2)} / {study.inAppSeconds[tool].p90.toFixed(2)}</td>
  </tr>);
}

const topic = {
  path: '/compare/maestro',
  title: '9lives vs Maestro for mobile UI testing',
  heading: 'Should I write mobile checks in TypeScript or YAML?',
  description: 'Compare a Maestro YAML flow with a 9lives TypeScript assertion. See how each can check the visible song title after a player starts.',
};
export const metadata = metadataFor(topic);

export default function Maestro() {
  return <Guide topic={topic}>
    <p><a href="https://docs.maestro.dev/">Maestro</a> lets you describe UI flows in YAML. 9lives uses TypeScript fixtures in Playwright Test. Choose the format your team can maintain and review alongside the rest of its tests.</p>
    <h2>What does each check prove?</h2>
    <p>Suppose a music player has already started playback. If the track list is still visible, a text-only check could match the wrong row. This illustrative Maestro step uses a <a href="https://docs.maestro.dev/api-reference/selectors">combined selector</a> for the title and ID.</p>
    <Sample label="Maestro · illustrative flow step">{`- assertVisible:
    id: "now-playing-title"
    text: "Last light"`}</Sample>
    <p>The <a href="/mosaicast">9lives Mosaicast example</a> scopes the check to a specific control. The app must expose that identifier.</p>
    <Sample label="9lives · TypeScript assertion">{`await app.getByTestId('now-playing-title').toHaveText('Last light');`}</Sample>
    <p>In either tool, scope the assertion to the player. A title check verifies the displayed track. It cannot verify the audio itself.</p>
    <h2>What does a coding agent write and read with each tool?</h2>
    <p>We gave both tools the same transfer flow on one Android emulator and counted estimated tokens with the experimental <a href={guide}>9lives token meter</a>. From the command line they were level. <code>9l run</code> wrote {run.nine.written} and read {run.nine.read}. <code>maestro test</code> with a device flag wrote {run.maestro.written} and read {run.maestro.read}. On a build that shows the wrong amount, 9lives read {defect.nine.read} and Maestro read {defect.maestro.read}.</p>
    <p>Over MCP, 9lives ran the flow in {mcpRun.nine.calls} call that wrote {mcpRun.nine.written} and read {mcpRun.nine.read}. Maestro listed devices and then ran the flow, {mcpRun.maestro.calls} calls that wrote {mcpRun.maestro.written} and read {mcpRun.maestro.read}. Reading one screen returned {count(screen.nine.read)} from 9lives and {count(screen.maestro.read)} from Maestro. Each server&apos;s instructions and tool definitions were about the same size, {count(mcpRun.nine.context)} and {count(mcpRun.maestro.context)}.</p>
    <p>Each number is one run on a five-control screen. It estimates tokens and does not report a provider&apos;s billed usage. We maintain 9lives. Read the <a href={study}>method and limits</a>, then meter your own flow.</p>
    <h2>How long did the same transfer check take?</h2>
    <p>We scheduled 20 cold-start pairs per platform on one Mac, alternating which tool ran first. Both tools used the same app build within each platform. We required a passing test and one matching receipt from the app. Timing uses only pairs in which both tools met those requirements. The Android series resumed after an interrupted run, which still counts toward the 20 scheduled runs for each tool.</p>
    {([['Android 15 Pixel 6 emulator', timing.android], ['iOS 18.6 iPhone 16 Simulator', timing.ios]] as const).map(([platform, study]) =>
      <table className="maestro-timing" key={platform}>
        <caption>{platform}<span>{study.completePairs} of {study.pairs} complete pairs</span></caption>
        <thead>
          <tr>
            <th scope="col">Tool</th>
            <th scope="col">Verified runs</th>
            <th scope="col">Cold run<span>Median / p90 (s)</span></th>
            <th scope="col">In-app<span>Median / p90 (s)</span></th>
          </tr>
        </thead>
        <tbody><TimingRows study={study} /></tbody>
      </table>
    )}
    <p>Cold run time includes device startup, app installation and teardown. In-app time starts when the transfer screen is created and ends when the correct receipt appears. The two platforms use different synthetic transfer flows. These measurements describe this lab setup. See the <a href={timingEvidence}>timing data and method</a>.</p>
    <h2>How should I evaluate a switch?</h2>
    <p>Keep a working YAML flow as a baseline. Try a <a href="/playwright-mobile-testing">shared TypeScript scenario</a> on one healthy build and one with an incorrect title. Compare the work to set up devices, the failures reported and the readability of the checks. The 9lives native drivers are experimental.</p>
  </Guide>;
}
