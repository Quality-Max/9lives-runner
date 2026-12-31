/** Which findings are the same problem, whatever they say and wherever the page is deployed (#92). */
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { EnvironmentMap, sameDocument, withInstances } = require('../dist/identity.js');
const { diffFindings, withFingerprints } = require('../dist/common.js');
const { renderReport } = require('../dist/report.js');
const { analyzeCookies } = require('../dist/checks/cookies.js');
const { analyzeVitals } = require('../dist/checks/vitals.js');
const { failedRequestFindings } = require('../dist/checks/request-failures.js');
const { analyzeWeight } = require('../dist/checks/weight.js');

const at = (base, name = 'shop') => new EnvironmentMap([{ name, base }]);
const identify = (findings, environment = new EnvironmentMap()) => withInstances(withFingerprints(findings), environment);
const link = (url, extra = {}) => ({ severity: 'medium', category: 'links', rule: 'links/http-error', message: 'Link returned HTTP 404.', url, ...extra });
const instanceOf = (finding, environment) => identify([finding], environment)[0].instance;

test('only a URL inside a declared address is reduced to its name', () => {
  const map = new EnvironmentMap([
    { name: 'shop', base: 'https://previews.example.test/pr-1/' },
    { name: 'admin', base: 'https://previews.example.test/pr-1/admin/' },
    { name: 'api', base: 'https://api-1.example.test/' },
  ]);
  for (const [url, logical] of [
    ['https://previews.example.test/pr-1/Cart/Items', '{shop}/Cart/Items'],
    ['https://previews.example.test/pr-1', '{shop}/'],
    ['https://previews.example.test/pr-1/admin/users', '{admin}/users'],
    ['https://API-1.example.test:443/v1', '{api}/v1'],
    ['wss://api-1.example.test/live', '{api}socket:/live'],
    ['https://previews.example.test/', 'https://previews.example.test/'],
    // Another preview, another scheme, port or application is not this one.
    ['https://previews.example.test/pr-10/cart', 'https://previews.example.test/pr-10/cart'],
    ['http://api-1.example.test/v1', 'http://api-1.example.test/v1'],
    ['https://api-1.example.test:8443/v1', 'https://api-1.example.test:8443/v1'],
    ['https://api-1.example.test.evil.test/v1', 'https://api-1.example.test.evil.test/v1'],
    ['https://api-1.example.test/v1?token=canary#canary', '{api}/v1'],
    ['https://user:canary@cdn.example.test/a?token=canary', 'https://cdn.example.test/a'],
    ['not a url', 'not a url'],
  ]) {
    assert.equal(map.logicalUrl(url), logical, url);
  }
  assert.equal(
    map.logicalText("from origin 'https://api-1.example.test' failed (https://previews.example.test/pr-1/App.js:10:5)."),
    "from origin '{api}/' failed ({shop}/App.js:10:5)."
  );
});

test('a nested deployment maps the page origin in browser diagnostics but never claims links to the host root', () => {
  const first = at('https://one.example.test/shop/');
  const second = at('https://two.example.test/shop/');
  assert.equal(first.logicalText("from origin 'https://one.example.test'"), "from origin '{shop}origin'");
  assert.equal(first.logicalText('failed https://one.example.test/'), 'failed https://one.example.test/');
  for (const suffix of ['', '/', '/?page=2']) {
    assert.notEqual(instanceOf(link('https://one.example.test' + suffix), first),
      instanceOf(link('https://two.example.test' + suffix), second));
  }
  assert.equal(instanceOf(link('https://one.example.test/shop/'), first),
    instanceOf(link('https://two.example.test/shop/'), second));
});

test('an instance is equal across declared previews and distinct everywhere else', () => {
  const first = instanceOf(link('https://pr-1.example.test/Docs'), at('https://pr-1.example.test/'));
  assert.match(first, /^[0-9a-f]{16}$/);
  assert.equal(instanceOf(link('https://pr-2.example.test/Docs'), at('https://pr-2.example.test/')), first);
  assert.equal(instanceOf(link('https://pr-2.example.test/Docs?token=canary'), at('https://pr-2.example.test/')), first);

  assert.notEqual(instanceOf(link('https://pr-2.example.test/docs'), at('https://pr-2.example.test/')), first, 'path case');
  assert.notEqual(instanceOf(link('https://pr-2.example.test/Docs'), at('https://pr-2.example.test/', 'admin')), first, 'application');
  assert.notEqual(instanceOf(link('https://pr-2.example.test/Docs')), instanceOf(link('https://pr-1.example.test/Docs')), 'undeclared hosts');
  assert.notEqual(instanceOf(link('https://pr-1.example.test/Docs', { rule: 'links/no-answer' }), at('https://pr-1.example.test/')), first, 'rule');
});

test('wording, count and severity belong to neither the rule nor the instance', () => {
  const vitals = (lcpMs) => identify(analyzeVitals({ lcpMs, clsScore: 0, fcpMs: 1, ttfbMs: 1 }, 'https://a.example.test/').findings);
  const [slow] = vitals(2600);
  const [slower] = vitals(9000);
  assert.deepEqual([slow.rule, slow.severity, slower.severity], ['performance/largest-contentful-paint', 'low', 'high']);
  assert.equal(slower.instance, slow.instance);
  assert.notEqual(slower.id, slow.id);

  const cookie = (name) => ({ name, domain: 'a.example.test', path: '/', secure: true, httpOnly: false, sameSite: 'Lax' });
  const cookies = (...names) => identify(analyzeCookies({ pageUrl: 'https://a.example.test/', cookies: names.map(cookie), requestUrls: [] }));
  const delta = diffFindings(cookies('a', 'b'), cookies('a'));
  assert.deepEqual([delta.new.length, delta.fixed.length, delta.unchanged.length], [0, 0, 1]);
  assert.deepEqual([delta.changed[0].previousMessage, delta.changed[0].message], ['1 cookie is missing HttpOnly.', '2 cookies are missing HttpOnly.']);

  const escalated = diffFindings([slower], [slow]);
  assert.equal(escalated.verdict, 'No new findings since baseline. 1 unchanged finding is more severe than in the baseline.');
  const report = renderReport({ url: 'https://a.example.test/', score: 80, checks: ['performance'], findingCount: 1, findings: [slower], delta: escalated });
  assert.match(report, /- Changed \(low → high\): Largest Contentful Paint is 9000ms .* Before: Largest Contentful Paint is 2600ms/);
  assert.doesNotMatch(diffFindings([slow], [slower]).verdict, /more severe/);
  // An accepted baseline keeps no wording, so only another severity is a change.
  const wordless = (before) => diffFindings([slower], [{ ...before, message: 'Rule title' }], () => true, undefined, false);
  assert.equal(wordless(slower).changed, undefined);
  assert.equal(wordless(slow).changed.length, 1);
  assert.doesNotMatch(wordless(slow).changed[0].previousMessage, /Rule title/);
});

test('the measured page is recorded when it is not the requested one, without any value', () => {
  const map = at('https://pr-1.example.test/');
  const base = 'https://pr-1.example.test';
  for (const [requested, loaded, checked, expected] of [
    [base, `${base}/`, `${base}/`, undefined],
    [`${base}/orders?view=canary`, `${base}/orders?view=canary`, `${base}/orders?view=canary`, undefined],
    [`${base}/orders`, `${base}/orders#`, `${base}/orders`, undefined],
    [`${base}/orders`, `${base}/login`, `${base}/login`, { project: 'shop', route: '/login', scheme: 'https' }],
    [`${base}/orders`, `${base}/login?next=canary#canary`, `${base}/login?next=canary#canary`, { project: 'shop', route: '/login', scheme: 'https', unnamed: ['query', 'fragment'] }],
    [`${base}/orders`, `${base}/login;jsessionid=canary`, `${base}/login;jsessionid=canary`, { project: 'shop', route: '/login', scheme: 'https', unnamed: ['path parameter'] }],
    [`${base}/orders?view=1`, `${base}/orders?view=2`, `${base}/orders?view=2`, { project: 'shop', route: '/orders', scheme: 'https', unnamed: ['query'] }],
    [`${base}/orders`, `${base}/orders`, `${base}/login`, { project: 'shop', route: '/login', scheme: 'https', moved: true }],
    [`${base}/orders`, 'https://user:canary@sso.example.test/in', 'https://user:canary@sso.example.test/in', { page: 'https://sso.example.test/in', scheme: 'https' }],
    [`${base}/orders`, 'chrome-error://chromewebdata/', 'chrome-error://chromewebdata/', { moved: true }],
  ]) {
    const measured = map.measured(requested, loaded, checked);
    assert.deepEqual(measured, expected, checked);
    assert.equal(sameDocument(measured, measured), expected === undefined || (!expected.moved && !expected.unnamed), checked);
  }
  const login = { project: 'shop', route: '/login', scheme: 'https' };
  assert.equal(sameDocument(login, { ...login }), true);
  for (const other of [undefined, { ...login, route: '/Login' }, { ...login, project: 'admin' }, { ...login, scheme: 'http' }, { ...login, unnamed: ['query'] }]) {
    assert.equal(sameDocument(login, other), false);
  }
});

test('findings the key cannot tell apart stay separate and are numbered the same way each time', () => {
  const high = link('https://a.example.test/x', { severity: 'high', message: 'one' });
  const low = link('https://a.example.test/x', { severity: 'low', message: 'two' });
  const [a, b] = identify([high, low]);
  const [d, c] = identify([low, high]);
  assert.notEqual(a.instance, b.instance);
  assert.deepEqual([c.instance, d.instance], [a.instance, b.instance]);
});

test('a secret reaches neither the key, which is removed, nor the instance', () => {
  const message = (secret) => ({ severity: 'high', category: 'console', rule: 'console/error', message: 'x', key: [`login failed: token=${secret}`] });
  const [one] = identify([message('canary-1')]);
  assert.equal(one.key, undefined);
  assert.equal(instanceOf(message('canary-2')), one.instance);
  assert.notEqual(instanceOf({ ...message('canary-1'), key: ['logout failed: token=canary-1'] }), one.instance);
});

test('a failed request is identified by method, path and status, not by the console sentence', () => {
  const failed = (url, extra = {}) => ({ url, method: 'GET', status: 404, console: ['Failed to load resource: the server responded with a status of 404 (Not Found)'], ...extra });
  const ids = (requests, base) => identify(failedRequestFindings(requests, 'https://p.example.test/'), at(base)).map((finding) => finding.instance);
  const [first] = ids([failed('https://pr-1.example.test/API?q=canary')], 'https://pr-1.example.test/');
  // HTTP/2 has no reason phrase.
  const [second] = ids([failed('https://pr-2.example.test/API?q=other', { console: ['Failed to load resource: the server responded with a status of 404 ()'] })], 'https://pr-2.example.test/');
  assert.equal(second, first);
  for (const other of [failed('https://pr-1.example.test/api'), failed('https://pr-1.example.test/API', { method: 'POST' }),
    failed('https://pr-1.example.test/API', { status: 500, console: ['Failed to load resource: the server responded with a status of 500 ()'] })]) {
    assert.notEqual(ids([other], 'https://pr-1.example.test/')[0], first);
  }
  assert.equal(new Set(ids([failed('https://pr-1.example.test/API?q=1'), failed('https://pr-1.example.test/API?q=2')], 'https://pr-1.example.test/')).size, 2);
});

test('a failed request keeps its instance when a differently cased sibling moves or disappears', () => {
  const base = 'https://shop.example.test';
  const byPath = (paths) => {
    const requests = paths.map((path) => ({ url: base + path, method: 'GET', status: 404, console: [] }));
    return Object.fromEntries(identify(failedRequestFindings(requests, base)).map((f) => [new URL(f.url).pathname, f.instance]));
  };
  const both = byPath(['/Docs', '/docs']);
  assert.notEqual(both['/Docs'], both['/docs']);
  assert.deepEqual(byPath(['/docs', '/Docs']), both);
  assert.equal(byPath(['/docs'])['/docs'], both['/docs']);
});

test('a weight group follows its mapped service only for resources under the mapping', () => {
  function group(host, paths, mapped = true) {
    const base = 'https://' + host;
    const environment = mapped ? at(base + '/dist/', 'cdn') : new EnvironmentMap();
    const resources = paths.map((path) => ({ url: base + path, resourceType: 'script', contentLength: 1024 }));
    const { findings } = analyzeWeight({ pageUrl: 'https://shop.example.test/', resources, renderBlocking: [], environment });
    return instanceOf(findings.find((f) => f.rule === 'weight/third-party-origin'), environment);
  }
  const a = 'static.one.test', b = 'static.two.test';
  assert.equal(group(a, ['/dist/a.js']), group(b, ['/dist/b.js', '/dist/c.js']));
  assert.notEqual(group(a, ['/dist/a.js'], false), group(b, ['/dist/a.js'], false));
  assert.notEqual(group(a, ['/dist/a.js', '/other']), group(b, ['/dist/a.js', '/other']));
  assert.notEqual(group(a, ['/other']), group(b, ['/other']));
});

test('a measured redirect drops path values inside a mapped application too', () => {
  const base = 'https://shop.example.test';
  for (const suffix of ['/array/canary/config.js', '/cart%3Btoken=canary']) {
    const doc = at(base).measured(base, base + suffix, base + suffix);
    assert.ok(!JSON.stringify(doc).includes('canary'));
    assert.equal(sameDocument(doc, doc), false);
  }
});

test('a baseline from before instances is matched by id, also when paths differ only in case', () => {
  const current = identify([link('https://a.example.test/Docs'), link('https://a.example.test/docs')]);
  const legacy = [{ severity: 'medium', category: 'links', message: 'Link returned HTTP 404.', url: 'https://a.example.test/docs' }];
  assert.equal(diffFindings(current, legacy).unchanged.length, 2);
  assert.equal(diffFindings(current, []).new.length, 2);
  // With instances the two are told apart.
  const delta = diffFindings(current, identify([link('https://a.example.test/docs')]));
  assert.deepEqual([delta.new.map((finding) => finding.url), delta.unchanged.length], [['https://a.example.test/Docs'], 1]);
});
