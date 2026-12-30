/** What a scan says it covered when the page does not behave: real pages, real browser. */
const assert = require('node:assert/strict');
const { test } = require('node:test');
const http = require('node:http');
const { scanUrl, MAX_REQUEST_FAILURES } = require('../../dist/scan-url.js');

const page = (body) => `<!doctype html><html lang="en"><head><title>Coverage fixture</title></head><body><h1>Fixture</h1>${body}</body></html>`;

async function serve(t, routes) {
  const server = http.createServer((req, res) => {
    const route = routes[req.url];
    if (route === 'hang') return;
    if (route === undefined) {
      res.writeHead(204);
      res.end();
      return;
    }
    res.writeHead(200, { 'content-type': 'text/html' });
    res.end(route);
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise((resolve) => {
    server.closeAllConnections();
    server.close(resolve);
  }));
  return `http://127.0.0.1:${server.address().port}`;
}

const status = (result, check) => result.coverage.checks.find((entry) => entry.check === check);

// The two slow pages each wait for a 30 second browser limit, so run them together.
test('scan coverage', { concurrency: true }, async (t) => {
  await Promise.all([
    t.test('a page that keeps polling is still covered once it has loaded', async (t) => {
      const origin = await serve(t, { '/': page(`<script>setInterval(() => fetch('/poll'), 100)</script>`), '/poll': 'ok' });
      const result = await scanUrl({ url: `${origin}/`, allowPrivateNetwork: true, checks: ['seo', 'performance', 'security_headers'] });
      assert.deepEqual(result.coverage.page, { served: true, httpStatus: 200, loaded: true, networkIdle: false });
      assert.equal(result.coverage.complete, true, JSON.stringify(result.coverage));
    }),
    t.test('a page that never finishes loading is incomplete, except for its headers', async (t) => {
      const origin = await serve(t, { '/': page('<img src="/hang" alt="slow">'), '/hang': 'hang' });
      const result = await scanUrl({ url: `${origin}/`, allowPrivateNetwork: true, checks: ['seo', 'weight', 'security_headers'] });
      assert.equal(result.coverage.complete, false);
      assert.equal(status(result, 'seo').status, 'incomplete');
      assert.match(status(result, 'weight').reason, /did not finish loading/);
      assert.equal(status(result, 'security_headers').status, 'completed');
    }),
    t.test('a failure behind many harmless ones is reported', async (t) => {
      const origin = await serve(t, {
        '/': page(`<script>for (let i = 0; i < 40; i += 1) fetch('http://127.0.0.1:1/' + i + (i < 39 ? '?_rsc=1' : '')).catch(() => {})</script>`),
      });
      const result = await scanUrl({ url: `${origin}/`, allowPrivateNetwork: true, checks: ['console'] });
      assert.ok(result.findings.some((finding) => finding.category === 'network' && finding.url === 'http://127.0.0.1:1/39'));
      assert.equal(result.coverage.complete, true);
    }),
    t.test('failures beyond the observation limit leave the console check incomplete', async (t) => {
      const origin = await serve(t, {
        '/': page(`<script>for (let i = 0; i < ${MAX_REQUEST_FAILURES + 5}; i += 1) fetch('http://127.0.0.1:1/' + i).catch(() => {})</script>`),
      });
      const result = await scanUrl({ url: `${origin}/`, allowPrivateNetwork: true, checks: ['console'] });
      assert.equal(status(result, 'console').status, 'incomplete');
      assert.match(status(result, 'console').reason, /were not examined/);
    }),
  ]);
});
