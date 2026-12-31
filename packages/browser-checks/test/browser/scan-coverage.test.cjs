/** What a scan says it covered when the page does not behave: real pages, real browser. */
const assert = require('node:assert/strict');
const { test } = require('node:test');
const http = require('node:http');
const { scanUrl } = require('../../dist/scan-url.js');

const page = (body) => `<!doctype html><html lang="en"><head><title>Coverage fixture</title></head><body><h1>Fixture</h1>${body}</body></html>`;

async function serve(t, routes) {
  const server = http.createServer((req, res) => {
    if (req.url.startsWith('/missing/')) {
      res.writeHead(404);
      res.end();
      return;
    }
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
    t.test('a summary beyond 20 distinct failures cannot establish an individual delta', async (t) => {
      const failures = (n) => page(Array.from({ length: n }, (_, i) => `<img src="/missing/${i}">`).join(''));
      const origin = await serve(t, { '/full': failures(20), '/overflow': failures(22) });
      const scan = (route) => scanUrl({ url: origin + route, allowPrivateNetwork: true, checks: ['console'] });
      const full = await scan('/full');
      assert.equal(status(full, 'console').status, 'completed');
      assert.equal(full.findings.length, 20);
      const overflow = await scan('/overflow');
      assert.equal(status(overflow, 'console').status, 'incomplete');
      assert.equal(status(overflow, 'console').reason, 'additional failed requests were summarized');
      assert.equal(overflow.findings.length, 21);
      assert.equal(overflow.findings.find(f => f.message.startsWith('More requests failed'))?.occurrences, 2);
    }),
    t.test('many benign aborts do not hide a distinct real failure', async (t) => {
      const aborts = (last) => page(`<script>for (let i = 0; i < 40; i += 1) fetch('/hang', { signal: AbortSignal.timeout(50 + i), headers: i < 39 || ${last} ? { RSC: '1' } : {} }).catch(() => {})</script>`);
      const origin = await serve(t, { '/one': aborts(false), '/none': aborts(true), '/hang': 'hang' });
      const one = await scanUrl({ url: `${origin}/one`, allowPrivateNetwork: true, checks: ['console'] });
      assert.equal(status(one, 'console').status, 'completed');
      assert.ok(one.findings.some(f => f.category === 'network' && f.severity !== 'info'));
      const none = await scanUrl({ url: `${origin}/none`, allowPrivateNetwork: true, checks: ['console'] });
      assert.equal(none.coverage.complete, true, JSON.stringify(none.coverage));
      assert.ok(none.findings.every(f => f.category !== 'network' || f.severity === 'info'));
    }),
    t.test('a page with no LCP candidate was measured; one that painted nothing was not', async (t) => {
      const origin = await serve(t, {
        '/canvas': '<!doctype html><title>Canvas</title><canvas id="c"></canvas><script>const x = c.getContext("2d"); x.fillRect(0, 0, 200, 100)</script>',
        '/blank': '<!doctype html><title>Blank</title>',
      });
      const canvas = await scanUrl({ url: `${origin}/canvas`, allowPrivateNetwork: true, checks: ['performance'] });
      assert.equal(canvas.metrics.vitals.lcpMs, null);
      assert.equal(status(canvas, 'performance').status, 'completed');
      assert.match(status(canvas, 'performance').limits[0], /no Largest Contentful Paint candidate/);
      const blank = await scanUrl({ url: `${origin}/blank`, allowPrivateNetwork: true, checks: ['performance'] });
      assert.equal(status(blank, 'performance').status, 'incomplete');
    }),
  ]);
});
