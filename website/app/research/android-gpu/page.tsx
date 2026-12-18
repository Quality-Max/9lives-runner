import { androidGpu, researchMetadata, Study, visibility } from '../studies';

export const metadata = researchMetadata(androidGpu);

const sessions = [
  ['Mosaicast', 'Host', 25, '46.69 / 56.67', '65.67 / 70.86', '27.6%'],
  ['Mosaicast', 'SwiftShader', 25, '68.70 / 86.03', '92.77 / 109.18', '23.6%'],
  ['QM-Lynx', 'Host', 25, '35.46 / 43.46', '43.67 / 50.80', '17.9%'],
  ['QM-Lynx', 'SwiftShader', 23, '50.63 / 58.67', '59.74 / 73.66', '19.8%'],
] as const;

export default function AndroidGpu() {
  return <Study study={androidGpu}>
    <section>
      <h2>Full sessions on Android 15</h2>
      <p>Across 98 complete pairs, 9lives took 5,121 seconds and Appium took 6,633 seconds. 9lives finished first in 96 pairs. Both drivers executed 1,384 assertions in matched sessions.</p>
      <table>
        <caption>Seconds per session, median / p90. Time saved uses summed times across complete pairs.</caption>
        <thead><tr><th scope="col">App</th><th scope="col">Renderer</th><th scope="col">Pairs</th><th scope="col">9lives</th><th scope="col">Appium</th><th scope="col">Time saved</th></tr></thead>
        <tbody>{sessions.map(([app, renderer, pairs, native, appium, saved]) =>
          <tr key={app + renderer}><th scope="row">{app}</th><td>{renderer}</td><td>{pairs}</td><td>{native}</td><td>{appium}</td><td>{saved}</td></tr>
        )}</tbody>
      </table>
      <p>9lives passed 100 of 100 sessions. Appium passed 98 of 100. Both Appium failures occurred on the first QM-Lynx reset with SwiftShader, before any assertions. We kept both failures in the data and excluded those pairs from timing.</p>
      <p>Each driver had 400 scheduled journeys. 9lives started and passed all 400. Appium started 394 and passed 392. Two journeys ended during reset and six later journeys never started.</p>
    </section>
    <section>
      <h2>Host rendering helped both drivers</h2>
      <p>On this Apple M2 Pro, host rendering cut total 9lives session time by 31.8% on Mosaicast and 29.3% on QM-Lynx. Appium took 28.1% and 30.2% less time. These comparisons use blocks where both tools finished with both renderers.</p>
      <p>The SDK build under test adds <code>{"gpu: 'host'"}</code> to request host rendering and <code>{"gpu: 'auto'"}</code> to let the emulator choose. SwiftShader is the default. We confirmed the actual guest renderer through SurfaceFlinger before timing each set of journeys. We measured host and SwiftShader on one Mac.</p>
    </section>
    <section>
      <h2>The first reset still costs time</h2>
      <p>The median first reset took 6.66 seconds with 9lives and 2.32 seconds with Appium. Later resets took 1.63 and 1.28 seconds. 9lives used 48.4% less interaction time, or 13.5% less time with resets included. On QM-Lynx, the 9lives lead came from startup. Reset plus interaction time was higher on both renderers.</p>
      <p>The candidate combines force-stop and data clear in one ADB call. It still checks that Android drained the data-clear broadcast before relaunch, and that the app took input focus. Measuring the effect of batching itself would require interleaving sessions with the original and batched 9lives adapters.</p>
    </section>
    <section>
      <h2>Method and data</h2>
      <p>We used a local SDK candidate with the 9lives 0.10.3 CLI and agent, and compared it with Appium 3.8.0 and UiAutomator2 8.7.0. Each session started a separate headless Android 15 ARM64 emulator, then reused it for four resets and journeys. We ran 25 blocks per app and renderer, alternated driver order, and retained every result without retries.</p>
      <p>Mosaicast ran the offline player demo with five assertions per journey. QM-Lynx checked two sign-in fields on a React Native release build. Session timing covered the MCP request through cleanup and response. Build, queue and host provisioning time were outside the timer. The <a href={visibility.path}>visibility study</a> used different journeys, WebdriverIO and app-side timing.</p>
      <p>The same 9lives MCP server drove both backends. Compact requests and replies together averaged 97.7 tokens per matched journey with 9lives and 97.8 with Appium, using o200k_base. This measures protocol size. No model was called.</p>
      <p>Match by app, renderer, block and slot. Use <code>matched = 1</code> for driver comparisons and <code>both_gpu = 1</code> for renderer comparisons. Count session time once per boot.</p>
      <p><a href="/research/android-gpu-method.md">Benchmark setup and workload manifest</a></p>
      <p><a className="download" href="/research/android-gpu-sessions.csv" download>Download 200 session records ↓</a></p>
      <p><a className="download" href="/research/android-gpu-journeys.csv" download>Download 800 scheduled journey records ↓</a></p>
    </section>
  </Study>;
}
