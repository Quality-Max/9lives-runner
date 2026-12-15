'use client';

import { useState } from 'react';
import { blocks, type Outcome } from './blocks';

function format(value: Outcome) {
  if (value === 'not_run') return 'Not started';
  if (value === 'incomplete') return 'Interrupted';
  return value.toFixed(2) + ' s';
}

function outcome(a: Outcome, b: Outcome) {
  if (typeof a !== 'number' || typeof b !== 'number') return 'excluded';
  return a < b ? 'sdk' : 'wdio';
}

export function Explorer() {
  const [index, setIndex] = useState(9);
  const current = blocks[index];
  const excluded = current.sdk.some(v => typeof v !== 'number');
  return <section className="experiment block-view" aria-labelledby="block-title">
    <h2 id="block-title">All 100 scheduled pairs</h2>
    <p className="key">Each column is a cold start for each tool. The four squares run from the first journey at the top to the last at the bottom.</p>
    <div className="block-grid" aria-hidden="true">
      {blocks.map((block, i) => <div key={i} className={index === i ? 'selected' : ''}>
        {block.sdk.map((a, j) => <i key={j} className={block.sdk.some(v => typeof v !== 'number') ? 'excluded' : outcome(a, block.wdio[j])} />)}
      </div>)}
    </div>
    <div className="block-key">
      <span><i className="sdk" />9lives faster · 93</span>
      <span><i className="wdio" />Appium faster · 3</span>
      <span><i className="excluded" />Excluded · 4</span>
    </div>
    <div className="controls">
      <label>Block
        <select value={index} onChange={event => setIndex(Number(event.target.value))}>
          {blocks.map((_, i) => <option value={i} key={i}>{i + 1} of {blocks.length}</option>)}
        </select>
      </label>
      <div>
        <button type="button" disabled={index === 0} onClick={() => setIndex(index - 1)}>Previous</button>
        <button type="button" disabled={index === blocks.length - 1} onClick={() => setIndex(index + 1)}>Next</button>
      </div>
    </div>
    <div aria-live="polite" aria-atomic="true">
      <table>
        <caption>Block {index + 1} · {current.first === 'sdk' ? '9lives' : 'Appium'} ran first · {excluded ? 'Excluded from timing' : 'Included in timing'}</caption>
        <thead><tr><th scope="col">Slot / flow</th><th scope="col">9lives</th><th scope="col">Appium + WDIO</th></tr></thead>
        <tbody>
          {current.sdk.map((value, i) => <tr key={i}>
            <th scope="row">{i + 1} / {current.order[i]}</th>
            <td>{format(value)}</td><td>{format(current.wdio[i])}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
    <p className="key">A reruns only failed tests. B recovers from an HTTP 503 and reruns the full set.</p>
  </section>;
}
