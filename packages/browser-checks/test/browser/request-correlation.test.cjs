/**
 * One failed request, one finding, one penalty, one exported issue (#88).
 *
 * Chromium reports a failed request through several events whose number, order
 * and text no stub can vouch for. Every case here is a real page and a local
 * server; nothing is sent to a tracker, the issue export is only rendered.
 */
const assert = require('node:assert/strict');
const test = require('node:test');
const http = require('node:http');
const { handleRequest } = require('../../dist/helper.js');

const SECRET = 'fixture-value-7731';

/** Scan a page; `rescan` scans it again with the first result as the baseline. */
async function scan(body, { headers = {}, status = 200, rescan = false, checks = ['console'] } = {}) {
  const server = http.createServer((req, res) => {
    const { pathname } = new URL(req.url, 'http://fixture');
    if (pathname === '/') {
      res.writeHead(status, { 'content-type': 'text/html', ...headers });
      return res.end(`<!doctype html><html lang="en"><body>${body}</body></html>`);
    }
    if (pathname.startsWith('/drop')) return req.socket.destroy();
    if (pathname === '/cut') {
      res.writeHead(500, { 'content-length': '100' });
      res.write('partial');
      return setTimeout(() => req.socket.destroy(), 50);
    }
    if (pathname === '/ok') {
      res.writeHead(200);
      return res.end('ok');
    }
    res.writeHead(404);
    return res.end();
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  try {
    const args = { url: `http://127.0.0.1:${server.address().port}/`, allowPrivateNetwork: true, checks };
    let response = await handleRequest({ version: 1, tool: 'scan_url', args, format: 'issue' });
    assert.equal(response.error, undefined);
    if (rescan) {
      args.baseline = response.result;
      response = await handleRequest({ version: 1, tool: 'scan_url', args, format: 'issue' });
      assert.equal(response.error, undefined);
    }
    return { ...response, findings: response.result.findings, issues: (response.text.match(/^## Summary$/gm) ?? []).length };
  } finally {
    server.closeAllConnections();
    await new Promise((resolve) => server.close(resolve));
  }
}

const script = (code) => `<script>const go = (url, options) => fetch(url, options).then((r) => r.text()).catch(() => {});(async () => {${code}})()</script>`;
const sources = (finding) => finding.evidence.observations.map((item) => item.source);

test('a console entry and a failure event for one request are one finding, penalty and issue', async () => {
  const { result, findings, issues, text } = await scan(script(`await go('/drop?q=${SECRET}')`));
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  const [finding] = findings;
  assert.equal(finding.category, 'network');
  assert.equal(finding.severity, 'high');
  assert.equal(finding.message, 'Request failed: net::ERR_EMPTY_RESPONSE');
  assert.match(finding.url, /\/drop$/);
  assert.deepEqual(sources(finding), ['network', 'console']);
  assert.equal(finding.occurrences, undefined);
  assert.match(finding.id, /^[0-9a-f]{12}$/);
  assert.equal(result.score, 80);
  assert.equal(issues, 1);
  assert.match(text, /4\. Open DevTools → Console and observe: Failed to load resource/);
  assert.equal(JSON.stringify(result).includes(SECRET) || text.includes(SECRET), false);
});

test('requests that differ only in the query stay separate, with stable ids', async () => {
  // The value changes on every load, as a cache buster or a session token does.
  const { result, findings, issues, text } = await scan(
    script(`await go('/drop?q=${SECRET}' + Math.random()); await go('/drop?q=other')`), { rescan: true }
  );
  assert.equal(findings.length, 2, JSON.stringify(findings, null, 2));
  assert.equal(new Set(findings.map((finding) => finding.url)).size, 1);
  assert.equal(new Set(findings.map((finding) => finding.id)).size, 2);
  assert.equal(result.score, 60);
  assert.equal(issues, 2);
  assert.match(text, /request 2 of 2 different ones/);
  assert.deepEqual([result.delta.new.length, result.delta.fixed.length, result.delta.unchanged.length], [0, 0, 2]);
  assert.equal(JSON.stringify(result).includes(SECRET) || text.includes(SECRET), false);
});

test('one request repeated is one finding that counts requests, not observations', async () => {
  const { result, findings, issues } = await scan(script(`for (let i = 0; i < 3; i++) await go('/drop?q=1')`));
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  assert.equal(findings[0].occurrences, 3);
  assert.equal(result.score, 80);
  assert.equal(issues, 1);
});

test('failures of the load that the scan discards are not reported', async () => {
  // Slow enough to fail after the scan has started its reload, and a new query
  // value per load, so the first load's request would pass for a second one.
  const { findings } = await scan(
    script(`await go('/drop?t=' + Math.random()); await Promise.all([1, 2, 3].map((n) => go('/drop/' + n + '?t=' + Math.random())))`)
  );
  assert.equal(findings.length, 4, JSON.stringify(findings, null, 2));
  assert.ok(findings.every((finding) => finding.occurrences === undefined && finding.evidence.observations.length === 2));
});

test('a page that answers with an HTTP error is reported once', async () => {
  const { findings } = await scan('', { status: 503 });
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  assert.equal(findings[0].evidence.status, 503);
  assert.equal(findings[0].evidence.resourceType, 'document');
  assert.equal(findings[0].occurrences, undefined);
});

test('URLs that page code logs or throws lose their query, fragment and userinfo', async () => {
  const logged = `https://${SECRET}:${SECRET}@api.invalid/orders?ref=${SECRET}#${SECRET}`;
  const { result, findings, issues, text } = await scan(
    script(
      `await go('/drop?ref=${SECRET}');
       console.error('Order failed: ' + location.origin + '/drop?ref=${SECRET}');
       console.warn('Retrying', '${logged}');
       console.error({ url: '${logged}' });
       setTimeout(() => { throw new Error('Cannot load "${logged}"') })`
    )
  );
  assert.equal(JSON.stringify(result).includes(SECRET), false, JSON.stringify(findings, null, 2));
  assert.equal(text.includes(SECRET), false);
  // The script's own message about the failed request is not the browser's.
  assert.deepEqual(findings.map((finding) => finding.category).sort(), ['console', 'console', 'console', 'console', 'network']);
  assert.equal(issues, 5);
  assert.ok(findings.some((finding) => /^error: Order failed: http:\/\/127\.0\.0\.1:\d+\/drop$/.test(finding.message)));
  assert.ok(findings.some((finding) => finding.message === 'error: Cannot load "https://api.invalid/orders"'));
});

test('a telemetry credential in the path is not in any part of the result', async () => {
  const key = 'phc_9aB8cD7eF6gH5';
  const { result, findings, text } = await scan(`<script src="/array/${key}/config.js"></script>`, { checks: [] });
  const telemetry = findings.filter((finding) => finding.category === 'telemetry');
  assert.equal(telemetry.length, 1, JSON.stringify(findings, null, 2));
  assert.match(telemetry[0].url, /\/array\/\[REDACTED\]\/config\.js$/);
  assert.equal(JSON.stringify(result).includes(key) || text.includes(key), false);
});

test('concurrent identical requests and another method are all accounted for', async () => {
  const { findings } = await scan(
    script(`await Promise.all([go('/drop'), go('/drop', { cache: 'no-store' })]); await go('/drop', { method: 'POST', body: 'x' })`)
  );
  assert.deepEqual(findings.map((finding) => [finding.evidence.method, finding.occurrences]).sort(), [['GET', 2], ['POST', undefined]]);
});

test('an HTTP error whose body is cut off is one failed request', async () => {
  const { result, findings } = await scan(script(`await go('/cut?q=${SECRET}')`));
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  assert.equal(findings[0].category, 'network');
  assert.equal(findings[0].evidence.status, 500);
  assert.deepEqual(sources(findings[0]), ['network', 'console', 'console']);
  assert.equal(result.score, 80);
});

test('two missing assets are two findings that name their URLs', async () => {
  const { findings } = await scan(script(`await go('/missing/a.js'); await go('/missing/b.js')`));
  assert.deepEqual(findings.map((finding) => new URL(finding.url).pathname).sort(), ['/missing/a.js', '/missing/b.js']);
  assert.ok(findings.every((finding) => finding.category === 'console' && finding.evidence.status === 404));
});

test('a content security policy refusal joins the request it refused', async () => {
  const { result, findings, text } = await scan(`<img alt="" src="http://cdn.invalid/a.png?q=${SECRET}">`, {
    headers: { 'content-security-policy': "img-src 'self'" },
  });
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  assert.equal(findings[0].message, 'Request failed: csp');
  assert.match(findings[0].evidence.observations[1].text, /violates the following Content Security Policy/);
  assert.equal(JSON.stringify(result).includes(SECRET) || text.includes(SECRET), false);
});

test('a CORS refusal joins the request it refused', async () => {
  // A sandboxed frame has an opaque origin, so its own server is cross-origin.
  const frame = `<script>fetch('/ok?q=${SECRET}').catch(() => {})</script>`.replaceAll('"', '&quot;');
  const { result, findings, text } = await scan(`<iframe title="f" sandbox="allow-scripts" srcdoc="${frame}"></iframe>`);
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  assert.equal(findings[0].message, 'Request failed: net::ERR_FAILED');
  assert.ok(findings[0].evidence.observations.some((item) => /blocked by CORS policy/.test(item.text)));
  assert.equal(JSON.stringify(result).includes(SECRET) || text.includes(SECRET), false);
});

test('telemetry keeps its classification and is charged once', async () => {
  const { result, findings, issues } = await scan(
    script(`await go('/drop/api/1/envelope/?sentry_key=stub&n=1'); await go('/drop/api/1/envelope/?sentry_key=stub&n=2')`)
  );
  assert.equal(findings.length, 1, JSON.stringify(findings, null, 2));
  assert.equal(findings[0].category, 'telemetry');
  assert.deepEqual(sources(findings[0]), ['network', 'console']);
  assert.equal(findings[0].occurrences, 2);
  assert.equal(result.score, 90);
  assert.equal(issues, 1);
});

test('an application error about the request stays its own finding', async () => {
  const { findings } = await scan(
    script(`await go('/drop'); console.error('Failed to load resource: net::ERR_EMPTY_RESPONSE')`)
  );
  assert.deepEqual(findings.map((finding) => finding.category).sort(), ['console', 'network']);
});
