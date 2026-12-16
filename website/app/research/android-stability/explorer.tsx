'use client';

import { useState } from 'react';
import { blocks as recorded, type Block, type Outcome } from './blocks';
import { eligible, summarize, verdicts } from './summary';

function format(value: Outcome) {
  if (value === 'not_run') return 'Not started';
  if (value === 'incomplete') return 'Interrupted';
  return value.toFixed(2) + ' s';
}

export function Explorer({ blocks = recorded }: { blocks?: Block[] }) {
  const { counts } = summarize(blocks);
  // Open on the first excluded block, so the reader sees why it left the timing.
  const [index, setIndex] = useState(() => Math.max(0, blocks.findIndex(block => !eligible(block))));
  const current = blocks[index];
  const excluded = !eligible(current);
  return <section className="experiment block-view" aria-labelledby="block-title">
    <h2 id="block-title">All {4 * blocks.length} scheduled pairs</h2>
    <p className="key">Each column is a cold start for each tool. The four squares run from the first journey at the top to the last at the bottom.</p>
    <div className="block-grid" aria-hidden="true">
      {blocks.map((block, i) => <div key={i} className={index === i ? 'selected' : ''}>
        {verdicts(block).map((verdict, j) => <i key={j} className={verdict} />)}
      </div>)}
    </div>
    <div className="block-key">
      <span><i className="sdk" />9lives faster · {counts.sdk}</span>
      <span><i className="wdio" />Appium faster · {counts.wdio}</span>
      {counts.tie > 0 && <span><i className="tie" />Same time · {counts.tie}</span>}
      <span><i className="excluded" />Excluded · {counts.excluded}</span>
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
