/* eslint-disable @next/next/no-html-link-for-pages -- Root navigation must request HTML to avoid the installer redirect. */
import type { Metadata } from 'next';
import { JsonLd, origin, publisher } from '../discovery';
import { Brand } from '../brand';
import { SiteFooter } from '../site-footer';
import { ThemeToggle } from '../theme-toggle';
import { Replay } from './replay';
import styles from './page.module.css';

const title = 'Mosaicast · Catch a wrong track with 9lives';
const description = 'Replay a native music player test and see why a visible Pause button can hide a wrong song title. Run the same TypeScript test on Android and iOS.';
const preview = '/mosaicast/preview.png';
const example = 'https://github.com/Quality-Max/9lives-runner/tree/main/demo/mosaicast';

export const metadata: Metadata = {
  title, description, alternates: { canonical: '/mosaicast' },
  openGraph: { title, description, url: '/mosaicast', images: [preview] },
  twitter: { card: 'summary_large_image', title, description, images: [preview] },
};

export default function Mosaicast() {
  return <>
    <JsonLd data={{ '@type': 'WebPage', name: title, description, url: origin + '/mosaicast',
      image: origin + preview, publisher, isBasedOn: example }} />
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="site-header wrap">
      <div className="brand-lockup"><Brand /><a className="product-logo" href="/" aria-label="9lives home">9<span>lives</span></a></div>
      <nav aria-label="Demo"><a href="#evidence">Run results</a><a href={example}>Test on GitHub ↗</a></nav>
      <ThemeToggle />
    </header>
    <main id="main" className="wrap">
      <Replay />
      <section id="evidence" className={styles.evidence} aria-labelledby="results">
        <div>
          <p className="eyebrow">9lives 0.10.1 · Experimental native drivers</p>
          <h2 id="results">One test on two platforms</h2>
          <p>The test taps the same controls on both platforms. It uses the app’s Back button on iOS and sends Android’s Back key through adb on the test emulator.</p>
          <p>These are saved results from Mosaicast’s offline demo. The test checks the player UI. It never contacts a Yamaha receiver or checks audio output.</p>
          <a className="text-link" href={example}>Get the test, build instructions and results ↗</a>
        </div>
        <table>
          <caption>One attempt per run</caption>
          <thead><tr><th>Target</th><th>Build</th><th>Title check</th></tr></thead>
          <tbody>
            <tr><th scope="row">iOS 27 Simulator</th><td>Original</td><td>Passed</td></tr>
            <tr><th scope="row">Android 15 emulator</th><td>Original</td><td>Passed</td></tr>
            <tr><th scope="row">iOS 27 Simulator</th><td>Injected bug</td><td>Failed as expected</td></tr>
          </tbody>
        </table>
      </section>
    </main>
    <SiteFooter />
  </>;
}
