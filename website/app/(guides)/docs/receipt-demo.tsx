'use client';

import { useState } from 'react';
import { Check, CircleCheck, CircleX, X } from 'lucide-react';
import { fullSpec } from '../../transfer-example';
import { rows } from '../../transfer-demo/recorded';

export function ReceiptDemo() {
  const [target, setTarget] = useState('ios:finance');
  const [broken, setBroken] = useState(true);
  const selected = rows.find(item => item.target === target)!;
  const build = broken ? 'defect' : 'healthy';
  const run = selected[build];
  const passed = run.status === 'passed';
  const actual = broken ? selected.actual : selected.expected;
  return <section className="receipt-demo" aria-label="Recorded transfer results">
    <div className="receipt-bar">
      <div role="group" aria-label="Platform">{rows.map(item =>
        <button type="button" aria-pressed={item.target === target} key={item.target}
          onClick={() => setTarget(item.target)}>{item.name}</button>)}</div>
      <div role="group" aria-label="Recorded build">
        <button type="button" aria-pressed={!broken} onClick={() => setBroken(false)}>Healthy</button>
        <button type="button" aria-pressed={broken} onClick={() => setBroken(true)}>Defect</button>
      </div>
    </div>
    <div className="receipt-scene" data-passed={passed} aria-live="polite">
      <div className="receipt-detail">
        <a href={fullSpec}>transfer.spec.ts ↗</a>
        <div className="receipt-check"><code><b>await</b> receipt.<em>toBeVisible</em>();</code><Check size={16}/></div>
        <div className="receipt-check"><code><b>await</b> receipt.<em>toHaveText</em>(<br/>{'  '}<span>&apos;{selected.expected}&apos;</span><br/>);</code>{passed ? <Check size={16}/> : <X size={16}/>}</div>
        <div className="receipt-verdict">{passed ? <CircleCheck size={17}/> : <CircleX size={17}/>}
          <strong>{passed ? 'Passed' : 'Failed'}</strong> {passed ? 'Amount matches' : run.failure?.operation}
        </div>
        <p>Expected <strong>{selected.expected}</strong><br/>Received <strong>{actual}</strong></p>
      </div>
      <div className="receipt-art" aria-hidden="true">
        <div className={'receipt-screen ' + target.split(':')[0]}>
          <div className="receipt-notch"/>
          <div className="receipt-paper">
            <div className="receipt-seal"><Check size={19} strokeWidth={3}/></div>
            <small>Transfer receipt</small>
            <strong>{actual.replace('Sent ', '').split(' ')[0]}</strong>
            <span>{target === 'android:finance' ? 'To Ada' : 'Sent'}</span>
            <div className="receipt-bars" />
          </div>
        </div>
      </div>
    </div>
    <div className="receipt-caption">Recorded · {selected.platform} <span>{run.validated && 'Validated receipt'} · {run.executedTests} test</span></div>
  </section>;
}
