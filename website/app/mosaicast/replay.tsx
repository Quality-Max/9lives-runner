'use client';

import Image from 'next/image';
import { useEffect, useState } from 'react';
import styles from './page.module.css';

const steps = [
  { label: 'Player', image: 'player', text: 'Start in demo mode and tap Browse on the paused player.' },
  { label: 'Browse', image: 'browse', text: 'Open the album “Low tide hours” from the demo library.' },
  { label: 'Album', image: 'album', text: 'Only eight of eleven tracks are visible. Tap Next page.' },
  { label: 'Select', image: 'selection', text: 'Tap “Last light”, the final track on page two, then go back.' },
  { label: 'Check', image: 'result', text: 'Read the title on the player after returning from the album.' },
];
const last = steps.length - 1;

export function Replay() {
  const [bug, setBug] = useState(true);
  const [step, setStep] = useState(last);
  const [playing, setPlaying] = useState(false);
  const current = steps[step];
  const result = step === last;
  const title = bug ? 'Wrong selection' : 'Last light';

  useEffect(() => {
    if (!playing) return;
    const timer = setTimeout(() => {
      setStep(step + 1);
      if (step + 1 === last) setPlaying(false);
    }, 2400);
    return () => clearTimeout(timer);
  }, [playing, step]);

  function select(index: number) {
    setPlaying(false);
    setStep(index);
  }

  return <section className={styles.demo} aria-labelledby="question">
    <div className={styles.intro}>
      <p className="eyebrow">Mosaicast · Native test replay</p>
      <h1 id="question">Did the player show <span>the right song?</span></h1>
      <p>9lives selects “Last light” in Mosaicast. Both builds show Pause. We deliberately changed one to show the wrong title.</p>
    </div>

    <div className={styles.console}>
      <div role="group" aria-label="Compare builds" className={styles.switcher}>
        {['Original', 'Injected bug'].map((name, i) =>
          <button key={name} aria-pressed={bug === Boolean(i)} onClick={() => { setBug(Boolean(i)); select(last); }}>{name}</button>)}
      </div>
      <div className={styles.checks} data-result={result} aria-live="polite">
        <div><span>Pause visible</span><strong>{result ? '✓ Passed' : 'Pending'}</strong></div>
        <div><span>Title is “Last light”</span><strong className={result && bug ? styles.failed : ''}>
          {result ? bug ? '✕ Failed' : '✓ Passed' : 'Pending'}
        </strong></div>
        <pre><code>{"await app.getByTestId('now-playing-title')\n  .toHaveText("}<b>{"'Last light'"}</b>);</code></pre>
        <p>{result ? <>Player showed <strong>“{title}”</strong></> : current.text}</p>
      </div>
      <div className={styles.steps} role="group" aria-label="Replay steps">
        {steps.map(({ label }, i) => <button key={label} aria-current={step === i ? 'step' : undefined}
          onClick={() => select(i)}>{label}</button>)}
      </div>
      <button className={styles.play} onClick={() => {
        if (result) setStep(0);
        setPlaying(!playing);
      }}>{playing ? 'Ⅱ Pause replay' : result ? '▶ Replay test' : '▶ Continue replay'}</button>
    </div>

    <figure className={styles.stage}>
      <Image unoptimized loading="eager" width={786} height={1704}
        src={`/mosaicast/${result && bug ? 'wrong' : current.image}.webp`}
        alt={result ? `Mosaicast player showing “${title}” with the Pause button` : current.text} />
      <figcaption>iOS Simulator · Step {step + 1} of {steps.length}</figcaption>
    </figure>
  </section>;
}
