const source = 'https://github.com/Quality-Max/9lives-runner/blob/main/demo/transfer/transfer.spec.ts';

const lines = [
  "await app.getByTestId('amount').fill('5', {timeoutMs: 60_000});",
  "await app.getByTestId('send').tap({timeoutMs: 15_000});",
  "await app.getByTestId('receipt').toBeVisible(10_000);",
  "await app.getByTestId('receipt').toHaveText(expected, 15_000, {poll: false});",
];
const results = [
  ['Chromium', 'Sent $5', 'Sent $6'],
  ['Android', 'Sent $5 to Ada', 'Sent $6 to Ada'],
  ['iOS Simulator', 'Sent $5', 'Sent $999'],
];

export function SharedSpec() {
  return <div className="spec-example">
    <figure className="spec-source">
      <figcaption><span>transfer.spec.ts · excerpt</span><a href={source}>Full spec ↗</a></figcaption>
      <pre><code>{lines.map((line, i) => <span className="spec-line" key={line}>
        {line.split(/('.*?'|await|fill|tap|toBeVisible|toHaveText)/g).map((token, j) =>
          j % 2 ? <span key={j} className={token.startsWith("'") ? 'literal' : 'keyword'}>{token}</span> : token)}
        {i < lines.length - 1 ? '\n' : ''}
      </span>)}</code></pre>
      <p>The Android test also enters a recipient and verifies that the confirmation box is checked. Its expected receipt includes Ada’s name.</p>
    </figure>
    <fieldset className="receipt-switch">
      <legend>Compare recorded receipts</legend>
      <input type="radio" name="build" id="healthy-build" defaultChecked />
      <label htmlFor="healthy-build">Passing builds</label>
      <input type="radio" name="build" id="defect-build" />
      <label htmlFor="defect-build">Broken builds</label>
      {[false, true].map(broken => <div key={String(broken)} className={broken ? 'broken-results' : 'passing-results'}>
        {results.map(([platform, expected, actual]) => <div className="receipt-row" key={platform}>
          <div><strong>{platform}</strong><code>{broken ? actual : expected}</code></div>
          <b>{broken ? 'Fail' : 'Pass'}</b>
        </div>)}
      </div>)}
      <p>Saved examples from the demo. Switching builds does not run a test.</p>
    </fieldset>
  </div>;
}
