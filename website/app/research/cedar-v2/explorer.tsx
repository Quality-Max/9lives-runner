'use client';

import { useState } from 'react';
import { apps, defects, groups, medianSeconds, names, score, tools, type Tool } from './results';
import s from './explorer.module.css';

const outcomes = {
  both: ['✓', 'Both caught'],
  lives: ['◆', '9lives only'],
  e2e: ['○', 'e2e.com only'],
  neither: ['×', 'Both missed'],
} as const;

export function BugMap() {
  const [id, select] = useState(defects.find(d => d.lives !== d.e2e)?.id ?? defects[0].id);
  const item = defects.find(d => d.id === id);
  const controls = groups.find(group => group.app === id);
  const runs = item?.runs ?? controls?.controls ?? [];
  return <div className={s.panel} role="group" aria-label="Bug map">
    <div className={s.legend}>
      {Object.entries(outcomes).map(([key, [symbol, label]]) =>
        <div key={key}><span className={s[key]} aria-hidden="true">{symbol}</span>
          <strong>{defects.filter(d => d.outcome === key).length}</strong> {label}</div>)}
    </div>
    <p className="key">Each square is one bug. Select a square to see both layouts, or choose a clean app below.</p>
    <div role="radiogroup" aria-label="Seeded bugs">
      {groups.map(({ app, cases }) => <div className={s.row} key={app}>
        <strong>{app}</strong>
        <div className={s.tiles}>
          {cases.map(d => <label key={d.id} title={d.id + ' · ' + outcomes[d.outcome][1]}>
            <input type="radio" name="defect" checked={id === d.id} onChange={() => select(d.id)}
              aria-label={[app, d.id, outcomes[d.outcome][1]].join(', ')} />
            <span className={s[d.outcome]} aria-hidden="true">{outcomes[d.outcome][0]}</span>
          </label>)}
        </div>
      </div>)}
    </div>
    <div className={s.selection}>
      <label>Inspect
        <select value={id} onChange={event => select(event.target.value)}>
          <optgroup label="Clean controls">
            {apps.map(app => <option key={app} value={app}>{app} · clean</option>)}
          </optgroup>
          {groups.map(group => <optgroup key={group.app} label={group.app}>
            {group.cases.map(d => <option key={d.id} value={d.id}>{d.app} · {d.id}</option>)}
          </optgroup>)}
        </select>
      </label>
      <strong role="status">{item ? outcomes[item.outcome][1] : 'All controls passed'}</strong>
    </div>
    <table className={s.evidence}>
      <caption>{item ? item.app + ' · ' + item.id : id + ' · two clean runs per layout'}</caption>
      <thead><tr><th scope="col">Suite / layout</th><th scope="col">Checks</th><th scope="col">Wrong</th><th scope="col">Repeat</th><th scope="col">ms</th></tr></thead>
      {tools.map(tool => <tbody key={tool}>
        {runs.map((run, i) => <tr key={i}>
          <th scope="row">{names[tool]} <span>{run.layout}</span></th>
          <td>{run[tool].checks}</td><td>{run[tool].mismatches}</td>
          <td><strong>{run[tool].repeated}</strong></td><td>{run[tool].ms}</td>
        </tr>)}
      </tbody>)}
    </table>
    <p className="key"><strong>Wrong</strong> counts mismatches in that run. <strong>Repeat</strong> counts checks that returned the same wrong value on both layouts. Each bug earns at most one point.</p>
  </div>;
}

function Bar({ tool, fraction, children }: { tool: Tool, fraction: number, children: React.ReactNode }) {
  return <div className={s.bar}>
    <span>{names[tool]}</span>
    <div aria-hidden="true"><i style={{ width: fraction * 100 + '%' }} /></div>
    <strong>{children}</strong>
  </div>;
}

export function Sensitivity() {
  const [omit, setOmit] = useState('');
  const subset = defects.filter(d => d.app !== omit);
  const gap = (score(subset, 'lives') - score(subset, 'e2e')) * 100 / subset.length;
  return <div className={s.panel}>
    <div className={s.selection}>
      <label>Leave out
        <select value={omit} onChange={event => setOmit(event.target.value)}>
          <option value="">None · all apps</option>
          {apps.map(app => <option key={app}>{app}</option>)}
        </select>
      </label>
      <strong>{gap === 0 ? 'Tie' : '+' + gap + (gap === 1 ? ' percentage point' : ' percentage points')}</strong>
    </div>
    <div aria-live="polite">
      {tools.map(tool => {
        const count = score(subset, tool);
        return <Bar key={tool} tool={tool} fraction={count / subset.length}>
          {count}/{subset.length} · {count * 100 / subset.length}%
        </Bar>;
      })}
    </div>
    <p className="key">Bars run from 0 to 100%. Each exclusion removes the same 20 bugs from both scores.</p>
  </div>;
}

export function Workload() {
  const [time, setTime] = useState(false);
  const value = (runs: typeof groups[number]['runs'], tool: Tool) =>
    time ? medianSeconds(runs, tool) : runs[0][tool].checks;
  const max = Math.max(...groups.flatMap(({ runs }) => tools.map(tool => value(runs, tool))));
  return <div className={s.panel}>
    <div className="controls">
      <div>
        <button aria-pressed={!time} onClick={() => setTime(false)}>Checks per run</button>
        <button aria-pressed={time} onClick={() => setTime(true)}>Median time</button>
      </div>
    </div>
    {groups.map(({ app, runs }) => <div key={app}>
      <h3>{app}</h3>
      {tools.map(tool => {
        const n = value(runs, tool);
        return <Bar key={tool} tool={tool} fraction={n / max}>{time ? n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 }) + ' s' : n}</Bar>;
      })}
    </div>)}
    <p className="key">{time
      ? 'Median wall time across 44 runs per suite per app, including controls, startup and cleanup. The machine was shared, so these times cannot isolate runner speed.'
      : 'Each suite made the same number of checks on every run of a given app. Several checks can flag one defect.'} All bars start at zero and share one scale.</p>
  </div>;
}
