'use client';

import { useState } from 'react';
import { comparisons } from './timings';

export function Comparison() {
  const [os, setOS] = useState('Android');
  const [flow, setFlow] = useState('Activation');
  const rows = comparisons.filter(row => row.os === os);
  const { prototype, appium } = rows.find(row => row.flow === flow)!;
  const stacks = [
    { name: '9lives prototype', result: prototype },
    { name: os === 'Android' ? 'Appium Flutter' : 'Appium XCUITest', result: appium },
  ];

  return <section className="experiment" aria-label="Compare driver timings">
    <div className="controls">
      <div role="group" aria-label="Platform">
        {['Android', 'iOS'].map(name =>
          <button key={name} type="button" aria-pressed={name === os} onClick={() => setOS(name)}>{name}</button>
        )}
      </div>
      <label>Flow
        <select value={flow} onChange={event => setFlow(event.target.value)}>
          {rows.map(row => <option key={row.flow}>{row.flow}</option>)}
        </select>
      </label>
    </div>
    <div aria-live="polite" aria-atomic="true">
      {(['steps', 'command'] as const).map(clock => <div key={clock} className="clock">
        <h3>{clock === 'steps' ? 'Test steps' : 'Full command'}</h3>
        {stacks.map(({ name, result }) => {
          const value = result[clock];
          return <div key={name} className="reading">
            <span>{name} <small>{result.passed}/5 passed</small></span>
            <div aria-hidden="true">{value !== null && <i style={{ width: value / 90 * 100 + '%' }} />}</div>
            <strong>{value === null ? 'No data' : value.toFixed(1) + ' s'}</strong>
          </div>;
        })}
      </div>)}
      {!appium.passed && <p className="notice">All five Appium runs timed out waiting for confirmation. No successful median is available.</p>}
    </div>
    <p className="key">Medians of successful attempts only. All bars start at zero and use the same 90-second scale. Each stack had five attempts per flow.</p>
  </section>;
}
