'use client';

import { useEffect, useState } from 'react';
import { repository } from '../discovery';
import { lines } from '../transfer-example';
import { rows } from './recorded';
import evidence from './runs.json';
import styles from './page.module.css';

const lineNumbers = [48, 49, 50, 53];
const spec = repository + '/blob/' + evidence.commit + '/demo/transfer/transfer.spec.ts#L41-L54';

export function Replay() {
  const [broken, setBroken] = useState(true);
  const [step, setStep] = useState(2);
  const [playback, setPlayback] = useState<'idle' | 'playing' | 'paused'>('idle');
  const playing = playback === 'playing';
  const compared = step === 3;

  useEffect(() => {
    if (!playing) return;
    const timer = setTimeout(() => {
      setStep(step + 1);
      if (step === 2) setPlayback('idle');
    }, step === 2 ? 2600 : 1500);
    return () => clearTimeout(timer);
  }, [playing, step]);

  function select(index: number) {
    setPlayback('idle');
    setStep(index);
  }

  const message = [
    'The test enters $5 in each app. Android also asks for a recipient, Ada.',
    'Send worked in every app. No assertion has checked the receipts yet.',
    broken ? 'Visibility passed three times. Every amount is wrong.'
      : 'All three receipts are visible. The test hasn’t checked the amounts yet.',
    broken ? 'The text check caught $6, $6 and $999. Each should have been $5.'
      : 'All three receipts match, including Ada’s name on Android.',
  ][step];

  return <section className={styles.demo} aria-label="Transfer test replay">
    <div className={styles.toolbar}>
      <div role="group" aria-label="Choose a build" className={styles.switcher}>
        {['Original', 'Injected bug'].map((name, i) =>
          <button key={name} aria-pressed={broken === Boolean(i)}
            onClick={() => { setPlayback('idle'); setBroken(Boolean(i)); }}>{name}</button>)}
      </div>
      <button className={styles.play} onClick={() => {
        if (playback === 'idle') setStep(0);
        setPlayback(playing ? 'paused' : 'playing');
      }}>
        <span aria-hidden="true">{playing ? 'Ⅱ' : '▶'}</span>
        {playing ? 'Pause replay' : playback === 'paused' ? 'Continue replay' : 'Replay $5 test'}
      </button>
    </div>
    <div className={styles.stage}>
      {rows.map(({ name, target, expected, actual, healthy, defect }) => {
        const run = broken ? defect : healthy;
        const receipt = broken ? actual : expected;
        const failed = compared && run.status === 'failed';
        return <article className={styles.ticket} key={target}>
          <h3>{name}<span aria-hidden="true">9L</span></h3>
          <div className={styles.amount}>
            <span>{step === 0 ? 'Input' : 'Receipt'}</span>
            <strong key={step === 0 ? 'input' : receipt}>{step === 0 ? '$5' : receipt}</strong>
          </div>
          <div className={styles.expected}>Expected <code>{expected}</code></div>
          <div className={styles.verdict}>
            <code>{['fill', 'tap', 'toBeVisible', 'toHaveText'][step]}</code>
            <b key={step + run.build} data-verdict={failed ? 'fail' : step >= 2 ? 'pass' : 'pending'}>
              {step < 2 ? 'Done' : failed ? 'Fail' : 'Pass'}
            </b>
          </div>
        </article>;
      })}
    </div>
    <div className={styles.explain}>
      <p role="status">{message}</p>
      <button onClick={() => select(compared ? 2 : 3)}>
        {compared ? 'Check visibility only' : 'Check the amount'} <span aria-hidden="true">→</span>
      </button>
    </div>
    <figure className={styles.source}>
      <figcaption><span>transfer.spec.ts · select a line</span><a href={spec}>Full spec ↗</a></figcaption>
      <div role="group" aria-label="Step through the shared TypeScript">
        {lines.map((line, index) =>
          <button key={line} aria-current={step === index ? 'step' : undefined} onClick={() => select(index)}>
            <span>{lineNumbers[index]}</span>
            <code>{line.split(/('.*?'|await|fill|tap|toBeVisible|toHaveText)/g).map((token, i) =>
              i % 2 ? <b key={i} className={token.startsWith("'") ? styles.literal : styles.keyword}>{token}</b> : token)}
            </code>
          </button>)}
      </div>
    </figure>
    <p className={styles.caption}>Shared steps only. Android also checks the confirmation box. <a href="/transfer/native.mp4">Watch the earlier recording ↗</a></p>
  </section>;
}
