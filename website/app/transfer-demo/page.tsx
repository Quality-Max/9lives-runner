/* eslint-disable @next/next/no-html-link-for-pages -- Request the HTML homepage rather than the shell installer. */
import type { Metadata } from 'next';
import { Brand } from '../brand';
import { JsonLd, origin, publisher, repository } from '../discovery';
import { SiteFooter } from '../site-footer';
import { ThemeToggle } from '../theme-toggle';
import { rows } from './recorded';
import { Replay } from './replay';
import evidence from './runs.json';
import styles from './page.module.css';

const title = 'Would your test catch $999? · 9lives';
const description = 'Step through one Playwright test in Chromium, an Android emulator and iOS Simulator. Compare the receipt text across six recorded runs.';
const url = '/transfer-demo';
const preview = '/transfer/defect.png';
const example = repository + '/tree/' + evidence.commit + '/demo/transfer';

export const metadata: Metadata = {
  title, description, alternates: { canonical: url },
  openGraph: { title, description, url, images: [preview] },
  twitter: { card: 'summary_large_image', title, description, images: [preview] },
};

export default function TransferPage() {
  return <>
    <JsonLd data={{ '@type': 'WebPage', name: title, description, url: origin + url,
      image: origin + preview, publisher, isBasedOn: example }} />
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="site-header wrap">
      <div className="brand-lockup"><Brand /><a className="product-logo" href="/" aria-label="9lives home">9<span>lives</span></a></div>
      <nav aria-label="Transfer demo">
        <a href="#evidence">Run results</a>
        <a href={example}>Reproduce on GitHub ↗</a>
      </nav>
      <ThemeToggle />
    </header>
    <main id="main" className="wrap">
      <div className={styles.intro}>
        <p className="eyebrow">9lives / Playwright Test</p>
        <h1>Would your test catch <span>$999?</span></h1>
        <p>We entered $5 in three apps. Replay the recorded checks to see what slipped through.</p>
      </div>
      <noscript>Enable JavaScript to step through the test or <a href="#evidence">read all six saved results below</a>.</noscript>
      <Replay />
      <section id="evidence" className={styles.evidence} aria-labelledby="results-heading">
        <div>
          <p className="eyebrow">20 December 2026 · Local builds</p>
          <h2 id="results-heading">Line 53 caught the bug.</h2>
          <p>Line 50 checked whether each receipt appeared. Line 53 compared its text with the expected message. All three broken builds failed there.</p>
          <p>We show one completed run per build and target with 9lives CLI and SDK 0.11.0. The transfers are simulated. Both native drivers are experimental.</p>
          <a href={example}>Run the example locally ↗</a>
          <a href="/research/transfer-defect">When a failed run misses the bug →</a>
        </div>
        <div>
          <table>
            <caption>Recorded outcomes</caption>
            <thead><tr><th scope="col">Target</th><th scope="col">Original</th><th scope="col">Injected bug</th></tr></thead>
            <tbody>{rows.map(({ platform, healthy, defect }) =>
              <tr key={platform}><th scope="row">{platform}</th>
                {[healthy, defect].map(run =>
                  <td key={run.build}>{run.status}{run.failure && <code>{run.failure.operation}</code>}</td>)}
              </tr>)}</tbody>
          </table>
          <details>
            <summary>Inspect all six results as JSON</summary>
            <p>These fields come from the original test. We used a separate copy to capture the video. A report with <code>validated: true</code> can contain a failed assertion. A missing required report makes a run incomplete. The runner did not independently verify assertion coverage.</p>
            <pre tabIndex={0}><code>{JSON.stringify(evidence, null, 2)}</code></pre>
            <a download="9lives-transfer.json" href={'data:application/json;charset=utf-8,' + encodeURIComponent(JSON.stringify(evidence, null, 2))}>Download results ↓</a>
          </details>
        </div>
      </section>
    </main>
    <SiteFooter />
  </>;
}
