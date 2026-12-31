const assert = require('node:assert/strict');
const test = require('node:test');
const http = require('node:http');
const path = require('node:path');
const { mkdtemp, rm, writeFile } = require('node:fs/promises');
const { scanUrl } = require('../../dist/scan-url.js');

const status = (result) => result.coverage.checks.find((entry) => entry.check === 'links');

/** An account page whose links answer only to its session, and a scan of it. */
async function account(t) {
  const requested = [];
  const server = http.createServer((request, response) => {
    const signedIn = (request.headers.cookie || '').includes('session=granted');
    requested.push(`${request.url} ${signedIn ? 'session' : 'anonymous'}`);
    if (request.url === '/') {
      response.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
      response.end('<!doctype html><html lang="en"><head><title>Account</title></head><body><main><h1>Account</h1>' +
        '<a href="/orders">Orders</a><a href="/orders/latest">Latest</a><a href="/goodbye">Leave</a><a href="/logout">Sign out</a>' +
        '<a href="/orders/7/delete">Delete order</a><a href="/api/user/update?plan=free">Downgrade</a><a href="/deleteAccount">Close account</a></main></body></html>');
      return;
    }
    if (request.url === '/goodbye') {
      response.writeHead(302, { location: '/session/ended' });
      response.end();
      return;
    }
    response.writeHead(signedIn ? 200 : 401, { 'content-type': 'text/plain' });
    response.end(signedIn ? 'ok' : 'unauthorized');
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    server.closeAllConnections();
    return new Promise((resolve) => server.close(resolve));
  });

  const directory = await mkdtemp(path.join(process.cwd(), '.auth-links-test-'));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const statePath = path.join(directory, 'state.json');
  await writeFile(statePath, JSON.stringify({
    cookies: [{ name: 'session', value: 'granted', domain: '127.0.0.1', path: '/', expires: -1, httpOnly: true, secure: false, sameSite: 'Lax' }],
    origins: [],
  }));
  const session = { storageStatePath: path.relative(process.cwd(), statePath), acknowledgePrivateContent: true };
  const scan = async (args) => {
    requested.length = 0;
    const result = await scanUrl({ url: `http://127.0.0.1:${server.address().port}/`, allowPrivateNetwork: true, ...args });
    return { result, links: [...new Set(requested)].filter((entry) => !/^\/(favicon\.ico)? /.test(entry)).sort() };
  };
  return { session, scan, requested };
}

test('a scan with a stored session requests no link unless links is named', async (t) => {
  const { session, scan, requested } = await account(t);
  for (const checks of [undefined, []]) {
    const { result, links } = await scan({ ...session, checks });
    assert.ok(requested.includes('/ session'), 'the page itself was loaded with the session');
    assert.deepEqual(links, [], 'a link was requested');
    assert.deepEqual(status(result), { check: 'links', status: 'not_run', reason: 'links with a storage state run only when named in checks' });
    assert.equal(result.findings.some((finding) => finding.category === 'links'), false);
    assert.equal(result.coverage.checks.filter((entry) => entry.status === 'completed').length, 8, 'every other check ran');
  }
  // A list without links never asked for it.
  const { result, links } = await scan({ ...session, checks: ['seo'] });
  assert.deepEqual([links, status(result)], [[], undefined]);
});

test('a baseline that did check the links is not called fixed by a default session scan', async (t) => {
  const { session, scan } = await account(t);
  const gone = { severity: 'medium', category: 'links', rule: 'links/http-error', message: 'Link returned HTTP 404.', url: 'http://127.0.0.1/gone', id: 'abc', instance: '0123456789abcdef' };
  const { result } = await scan({ ...session, baseline: { findings: [gone] } });
  assert.deepEqual(result.delta.fixed, []);
  assert.deepEqual(result.delta.notCompared.map((finding) => finding.id), ['abc']);
  // Control: a scan that was asked to check the links, and did, shows the fix.
  const checked = (await scan({ ...session, checks: ['links'], baseline: { findings: [gone] } })).result;
  assert.deepEqual(checked.delta.fixed.map((finding) => finding.id), ['abc']);
});

test('naming links checks them as the signed-in user, except names that sign out or change data', async (t) => {
  const { session, scan } = await account(t);
  const { result, links } = await scan({ ...session, checks: [' Links '] });
  // Neutral names are requested, and so is where a redirect leads: the documented risk of asking.
  assert.deepEqual(links, ['/goodbye session', '/orders session', '/orders/latest session', '/session/ended session']);
  assert.equal(status(result).status, 'completed');
  const skipped = result.findings.filter((finding) => finding.rule === 'links/not-requested');
  assert.deepEqual(skipped.map((finding) => new URL(finding.url).pathname).sort(), ['/api/user/update', '/deleteAccount', '/logout', '/orders/7/delete']);
  assert.equal(result.findings.some((finding) => finding.severity !== 'info'), false);

  const none = await scan({ ...session, checks: ['links', 'seo'], maxLinks: 0 });
  assert.deepEqual([none.links, status(none.result)], [[], { check: 'links', status: 'not_run', reason: 'max_links is 0' }]);
});

test('an anonymous default scan still checks links', async (t) => {
  const { scan } = await account(t);
  const { result, links } = await scan({});
  assert.deepEqual(links, ['/goodbye anonymous', '/orders anonymous', '/orders/latest anonymous', '/session/ended anonymous']);
  assert.equal(status(result).status, 'completed');
  assert.equal(result.findings.filter((finding) => finding.rule === 'links/http-error').length, 3, 'protected links answer 401 without the session');
  const none = await scan({ maxLinks: 0 });
  assert.deepEqual([none.links, status(none.result).reason], [[], 'max_links is 0']);
});
