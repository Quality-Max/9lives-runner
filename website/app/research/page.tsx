import { JsonLd, origin, publisher } from '../discovery';
import { results } from './react-native-typescript/results';
import { results as paired } from './android-stability/results';
import { results as latest, matched } from './android-visibility/results';
import { researchMetadata, timings, transfer, nativeTS, stability, visibility, androidGpu, cedar } from './studies';

const description = 'Which bugs do web tests catch? How long do mobile tests take? Explore our benchmarks, inspect individual runs and try the public demo.';
export const metadata = researchMetadata({ path: '/research', title: '9lives Research', description });

function Orbits() {
  return <svg className="orbits" aria-hidden="true" viewBox="-230 -155 460 310" fill="none">
    <circle r="105" stroke="currentColor" strokeDasharray="2 7" opacity=".55" />
    {[0, 60, 120].map(angle => <g key={angle} transform={'rotate(' + (angle - 15) + ')'}>
      {[0, 1, 2, 3].map(n => <ellipse key={n} rx={143 - n * 4} ry={41 + n * 3} opacity={.85 - n * .2} stroke="currentColor" />)}
      <circle cx="112" cy="-25.5" r="5" fill={angle === 60 ? 'var(--sea)' : 'currentColor'} />
    </g>)}
    <circle r="28" fill="var(--accent-primary)" />
    <text y="12" textAnchor="middle" fill="white" fontSize="36" fontWeight="700">9</text>
  </svg>;
}

export default function Research() {
  return <>
    <JsonLd data={{ '@type': 'CollectionPage', name: '9lives Research', description, publisher,
      url: origin + '/research', hasPart: [cedar, androidGpu, visibility, stability, nativeTS, transfer, timings].map(
        study => ({ '@type': 'TechArticle', headline: study.title, url: origin + study.path })) }} />
    <header className="research-intro">
      <div>
        <p className="eyebrow">QualityMax engineering</p>
        <h1>9lives <span>Research</span></h1>
        <p className="intro">{description}</p>
      </div>
      <Orbits />
    </header>
    <section aria-labelledby="cases">
      <div className="case-heading"><h2 id="cases">Case studies</h2><time dateTime={cedar.date}>24 Dec 2026</time></div>
      <div className="cases">
        <a className="latest-case" href={cedar.path}>
          <div className="preview" aria-hidden="true">
            <span>Hidden bugs caught · 5 web apps</span>
            <div className="preview-line"><span>9lives</span><i style={{width: '97%'}} /><strong>97/100</strong></div>
            <div className="preview-line"><span>e2e.com</span><i style={{width: '96%'}} /><strong>96/100</strong></div>
          </div>
          <div className="case-copy">
            <p className="eyebrow">{cedar.label}</p>
            <h3>{cedar.title}</h3>
            <p>{cedar.description}</p>
            <strong>See all five scores and the method →</strong>
          </div>
        </a>
        <a className="latest-case" href={androidGpu.path}>
          <div className="preview" aria-hidden="true">
            <span>Full session totals · 98 pairs</span>
            <div className="preview-line"><span>9lives</span><i style={{width: '77.2%'}} /><strong>85.4 min</strong></div>
            <div className="preview-line"><span>Appium</span><i style={{width: '100%'}} /><strong>110.5 min</strong></div>
          </div>
          <div className="case-copy">
            <p className="eyebrow">{androidGpu.label}</p>
            <h3>{androidGpu.title}</h3>
            <p>{androidGpu.description}</p>
            <strong>Compare both apps and download the timings →</strong>
          </div>
        </a>
        <a className="latest-case visibility-feature" href={visibility.path}>
          <div className="preview" aria-hidden="true">
            <span>Matched median · {matched} pairs</span>
            {latest.map(r => <div className="preview-line" key={r.tool}>
              <span>{r.tool === '9lives' ? '9lives' : 'Appium + WDIO'}</span>
              <i style={{width: 100 * r.median / latest[1].median + '%'}} />
              <strong>{r.median.toFixed(2)} s</strong>
            </div>)}
          </div>
          <div className="case-copy">
            <p className="eyebrow">{visibility.label}</p>
            <h3>{visibility.title}</h3>
            <p>{visibility.description}</p>
            <strong>Inspect the pairs and both visibility tests →</strong>
          </div>
        </a>
        <a className="latest-case" href={stability.path}>
          <div className="preview" aria-hidden="true">
            <span>Matched median · 96 pairs</span>
            {paired.map(r => <div className="preview-line" key={r.tool}>
              <span>{r.tool === '9lives' ? '9lives' : 'Appium + WDIO'}</span>
              <i style={{width: 100 * r.median / paired[1].median + '%'}} />
              <strong>{r.median.toFixed(2)} s</strong>
            </div>)}
          </div>
          <div className="case-copy">
            <p className="eyebrow">{stability.label}</p>
            <h3>{stability.title}</h3>
            <p>{stability.description}</p>
            <strong>Inspect all 25 blocks and the follow-up →</strong>
          </div>
        </a>
        <a className="latest-case" href={nativeTS.path}>
          <div className="preview" aria-hidden="true">
            <span>Earlier study · 12 pairs</span>
            {results.map(r => <div className="preview-line" key={r.tool}>
              <span>{r.tool === '9lives' ? '9lives' : 'Appium + WDIO'}</span>
              <i style={{width: 100 * r.median / Math.max(...results.map(item => item.median)) + '%'}} />
              <strong>{r.median.toFixed(2)} s</strong>
            </div>)}
          </div>
          <div className="case-copy">
            <p className="eyebrow">{nativeTS.label}</p>
            <h3>{nativeTS.title}</h3>
            <p>{nativeTS.description}</p>
            <strong>Inspect timing and incomplete runs →</strong>
          </div>
        </a>
        <a href={timings.path}>
          <div className="preview" aria-hidden="true">
            <span>Median gap · Android activation</span>
            <div className="preview-line"><span>Test steps</span><i style={{width: '100%'}} /><strong>30.8 s</strong></div>
            <div className="preview-line"><span>Full command</span><i style={{width: '7.79%'}} /><strong>2.4 s</strong></div>
          </div>
          <div className="case-copy">
            <p className="eyebrow">{timings.label}</p>
            <h3>{timings.title}</h3>
            <p>{timings.description}</p>
            <strong>Explore 120 attempts →</strong>
          </div>
        </a>
        <a href={transfer.path}>
          <div className="preview" aria-hidden="true">
            <div className="verdicts">
              {['Blocked', 'Detected', 'Blocked'].map((state, i) => <div key={i}>
                <span>Run 0{i + 1}</span><b>{state}</b>
              </div>)}
            </div>
          </div>
          <div className="case-copy">
            <p className="eyebrow">{transfer.label}</p>
            <h3>{transfer.title}</h3>
            <p>{transfer.description}</p>
            <strong>Inspect 14 runs →</strong>
          </div>
        </a>
      </div>
    </section>
  </>;
}
