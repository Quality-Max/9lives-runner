/**
 * A scan loads the page, then reloads it and reports on that second load. A
 * page that was denied on any of those loads must not produce a report, however
 * the browser words the failure, while denied parts of a permitted page stay
 * findings of that page.
 */
const assert = require('node:assert/strict');
const test = require('node:test');
const http = require('node:http');
const { inspectPage } = require('../../dist/inspect-page.js');
const { scanUrl } = require('../../dist/scan-url.js');

const html = (response, status, body) => {
  response.writeHead(status, { 'content-type': 'text/html; charset=utf-8' });
  response.end(`<!doctype html><html lang="en"><title>Fixture</title><h1>Fixture</h1>${body ?? ''}`);
};
const denials = {
  page: (response, status) => html(response, status, 'fixture-page-canary'),
  challenge: (response, status) => {
    response.writeHead(status, { 'www-authenticate': 'Basic realm="fixture-page-canary"' });
    response.end();
  },
  // Chromium reports this one as "Download is starting".
  download: (response, status) => {
    response.writeHead(status, { 'content-type': 'application/octet-stream', 'content-disposition': 'attachment; filename=fixture-page-canary' });
    response.end('x');
  },
  // And this one as a timeout.
  unfinished: (response, status) => {
    response.writeHead(status, { 'content-type': 'text/html' });
    response.write('<h1>fixture-page-canary');
  },
};

/** Serve `routes[path](response, visit)`, where visit counts requests for that path from 1. */
async function withServer(routes, run) {
  const visits = {};
  const server = http.createServer((request, response) => {
    const route = new URL(request.url, 'http://fixture').pathname;
    visits[route] = (visits[route] ?? 0) + 1;
    if (routes[route]) routes[route](response, visits[route], request);
    else html(response, 404);
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  try {
    await run(`http://127.0.0.1:${server.address().port}`, visits);
  } finally {
    server.closeAllConnections();
    await new Promise((resolve) => server.close(resolve));
  }
}

const target = (origin, path = '/') => ({ url: `${origin}${path}?token=fixture-query-canary`, allowPrivateNetwork: true });
const deniedWith = (status) => (error) => {
  assert.match(error.message, new RegExp(`^The target denied access \\(HTTP ${status}\\), so the requested page was not checked\\.`));
  assert.match(error.message, /--storage-state <file>/);
  assert.doesNotMatch(error.message, /canary|127\.0\.0\.1|Call log/);
  return true;
};

for (const status of [401, 403]) {
  for (const [kind, deny] of Object.entries(denials)) {
    test(`a ${status} ${kind} on the first load or on the scan's reload gives no report`, async () => {
      await withServer({
        '/': (response) => deny(response, status),
        '/later': (response, visit) => (visit === 1 ? html(response, 200) : deny(response, status)),
      }, async (origin, visits) => {
        const started = Date.now();
        await assert.rejects(() => inspectPage(target(origin)), deniedWith(status));
        await assert.rejects(() => scanUrl({ ...target(origin), checks: ['console'] }), deniedWith(status));
        await assert.rejects(() => scanUrl({ ...target(origin, '/later'), checks: ['console'] }), deniedWith(status));
        assert.equal(visits['/later'], 2, 'a denied reload is not retried');
        assert.ok(Date.now() - started < 25_000, 'a denial does not wait for the navigation timeout');
      });
    });
  }

  test(`a ${status} on the navigation after a failed reload gives no report`, async () => {
    await withServer({
      // A permitted download fails the reload for certain, so the scan navigates again.
      '/': (response, visit) => (visit === 1 ? html(response, 200) : visit === 2 ? denials.download(response, 200) : denials.page(response, status)),
    }, async (origin, visits) => {
      await assert.rejects(() => scanUrl({ ...target(origin), checks: ['console'] }), deniedWith(status));
      assert.equal(visits['/'], 3);
    });
  });

  test(`a page that takes itself to a ${status} document while it loads gives no report`, async () => {
    await withServer({
      '/': (response, visit) => html(response, 200, visit === 1 ? '' : '<script>location.replace("/denied")</script>'),
      '/denied': (response) => denials.page(response, status),
    }, async (origin) => {
      await assert.rejects(() => scanUrl({ ...target(origin), checks: ['console'] }), deniedWith(status));
    });
  });
}

test('a redirect that ends in a denied document gives no report', async () => {
  await withServer({
    '/': (response, visit) => (visit === 1 ? html(response, 200) : response.writeHead(302, { location: '/denied' }).end()),
    '/denied': (response) => denials.page(response, 403),
  }, async (origin) => {
    await assert.rejects(() => scanUrl({ ...target(origin), checks: ['console'] }), deniedWith(403));
  });
});

test('control: denied frames, subresources, links and downloads do not deny the page', async () => {
  await withServer({
    '/': (response) => html(response, 200, '<iframe src="/frame" title="Frame"></iframe><script src="/script.js"></script><a href="/link">Link</a>'),
    '/frame': (response) => denials.page(response, 401),
    '/script.js': (response) => denials.page(response, 403),
    '/link': (response) => denials.page(response, 403),
    '/export': (response) => html(response, 200, '<script>addEventListener("load", () => setTimeout(() => { location = "/file"; }, 50))</script>'),
    '/file': (response) => denials.download(response, 403),
  }, async (origin, visits) => {
    const report = await scanUrl({ ...target(origin), checks: ['console', 'links'] });
    assert.ok(report.findings.some((finding) => finding.category === 'console' && /403/.test(finding.message)));
    assert.ok(report.findings.some((finding) => finding.message === 'Link returned HTTP 403.'));
    assert.equal((await inspectPage(target(origin))).title, 'Fixture');
    assert.equal(typeof (await scanUrl({ ...target(origin, '/export'), checks: ['console'] })).score, 'number');
    assert.ok(visits['/frame'] && visits['/file'], 'the denied parts were requested');
  });
});

test('control: a login page answering 200, other error pages and a recovered reload are still reported', async () => {
  await withServer({
    '/private': (response) => response.writeHead(302, { location: '/login' }).end(),
    '/login': (response) => html(response, 200, '<input type="password" aria-label="Password">'),
    '/broken': (response) => html(response, 503),
    '/flaky': (response, visit) => (visit === 2 ? denials.download(response, 200) : html(response, 200)),
  }, async (origin) => {
    assert.match((await inspectPage(target(origin, '/private'))).url, /\/login$/);
    for (const path of ['/private', '/broken', '/flaky', '/missing']) {
      const report = await scanUrl({ ...target(origin, path), checks: ['seo'] });
      assert.equal(typeof report.score, 'number', path);
    }
  });
});

test('a permitted download is not a page, and its error names no target detail', async () => {
  await withServer({ '/': (response) => denials.download(response, 200) }, async (origin) => {
    await assert.rejects(() => inspectPage(target(origin)), {
      message: 'The target answered with a file download, not a page. Use the URL of a page that a browser displays.',
    });
  });
});
