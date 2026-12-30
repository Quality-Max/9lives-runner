// Correlation rules that need an exact event order or a list too long to stage
// in a page. test/browser/request-correlation.test.cjs covers the real events.
const assert = require('node:assert/strict');
const test = require('node:test');
const {
  correlateFailedRequests,
  failedRequestFindings,
  MAX_FAILED_REQUEST_FINDINGS,
  OMITTED_REQUESTS_MESSAGE,
  stripUrlQueries,
} = require('../dist/checks/request-failures.js');
const { dedupeFindings, diffFindings, findingFingerprint, scoreFromFindings } = require('../dist/common.js');

const PAGE = 'https://app.test/';
const EMPTY = 'net::ERR_EMPTY_RESPONSE';
const failure = (url, order, extra = {}) => ({ url, method: 'GET', resourceType: 'fetch', failure: EMPTY, failureOrder: order, ...extra });
const entry = (url, order, error = EMPTY) => ({ type: 'error', text: `Failed to load resource: ${error}`, location: { url }, fromBrowser: true, order });
const findingsOf = (messages, requests) => {
  const { failed, unrelated } = correlateFailedRequests(messages, requests);
  return { findings: failedRequestFindings(failed, PAGE), failed, unrelated };
};

test('a console entry left over from before the capture does not displace a real pair', () => {
  const url = 'https://app.test/api?a=1';
  const { failed, findings } = findingsOf([entry(url, 0), entry(url, 2)], [failure(url, 1)]);
  assert.equal(failed.length, 2);
  assert.deepEqual(failed.map((request) => [request.failure, request.console.length]), [[EMPTY, 1], [EMPTY, 1]]);
  // The leftover is the same problem, so it adds a count and not a finding.
  assert.equal(findings.length, 1);
  assert.equal(findings[0].occurrences, 2);
});

test('a request of another page load claims its late entry and is not reported', () => {
  const url = 'https://app.test/api';
  const { failed, unrelated } = findingsOf(
    [entry(url, 1), entry(url, 3), { ...entry('https://app.test/gone', 4), stale: true }],
    [failure(url, 0, { stale: true }), failure(url, 2)]
  );
  assert.equal(failed.length, 1);
  assert.equal(failed[0].console.length, 1);
  assert.equal(unrelated.length, 0);
});

test('a stale entry does not raise a current request, in either order', () => {
  const url = 'https://app.test/api';
  const current = (order) => failure(url, order, { failure: 'net::ERR_FAILED' });
  const stale = (order) => ({ ...entry(url, order, 'net::ERR_FAILED'), stale: true });
  for (const { failed, findings, unrelated } of [findingsOf([stale(0)], [current(1)]), findingsOf([stale(1)], [current(0)])]) {
    assert.deepEqual(failed.map((request) => request.console), [[]]);
    assert.deepEqual(findings.map((finding) => finding.severity), ['medium']);
    assert.equal(unrelated.length, 0);
  }
  // Nor does it take the place of the current request's own entry.
  const own = findingsOf([stale(0), entry(url, 2, 'net::ERR_FAILED')], [current(1)]);
  assert.deepEqual(own.failed.map((request) => request.console.length), [1]);
  assert.equal(own.findings[0].occurrences, undefined);
});

test('the reported document keeps an entry that arrives before its load begins', () => {
  const status = (order) => ({ ...entry(PAGE, order), text: 'Failed to load resource: the server responded with a status of 503 ()', stale: true });
  const page = { url: PAGE, method: 'GET', resourceType: 'document', status: 503, statusOrder: 3, documentOrder: 1 };
  assert.equal(findingsOf([status(4)], [page]).findings.length, 1);
  assert.equal(findingsOf([status(2)], [page]).findings.length, 1);
  // Before the document was requested, the entry is about the previous load.
  assert.equal(findingsOf([status(0)], [page]).findings.length, 0);
});

test('an entry that overtakes its event is still paired with it', () => {
  const url = 'https://app.test/api';
  const { findings, unrelated } = findingsOf([entry(url, 0)], [failure(url, 1)]);
  assert.equal(findings.length, 1);
  assert.equal(findings[0].occurrences, undefined);
  assert.equal(unrelated.length, 0);
});

test('a different error or status at the same URL is not the same failure', () => {
  const url = 'https://app.test/api';
  const { findings } = findingsOf([entry(url, 1, 'net::ERR_TIMED_OUT')], [failure(url, 0)]);
  assert.deepEqual(findings.map((finding) => finding.message).sort(), [`Request failed: ${EMPTY}`, 'Request failed: net::ERR_TIMED_OUT']);
});

test('text that page script logged is never taken for the browser\'s own entry', () => {
  const url = 'https://app.test/api';
  const { findings, unrelated } = findingsOf([{ ...entry(url, 1), fromBrowser: false }], [failure(url, 0)]);
  assert.equal(unrelated.length, 1);
  assert.equal(findings[0].severity, 'medium');
});

test('a report-only policy message is not evidence for a failed request', () => {
  const message = {
    type: 'error', fromBrowser: true, order: 0, location: { url: PAGE },
    text: `Loading the image 'https://cdn.test/a.png?k=1' violates the following Content Security Policy directive: "img-src 'self'". The policy is report-only, so the violation has been logged but no further action has been taken.`,
  };
  const { unrelated } = findingsOf([message], [failure('https://cdn.test/a.png?k=1', 1, { failure: 'net::ERR_FAILED' })]);
  assert.equal(unrelated.length, 1);
});

test('requests behind one display URL get distinct ids that hold no trace of the query', () => {
  const ids = (one, two) => findingsOf([], [failure(`https://app.test/api?key=${one}`, 0), failure(`https://app.test/api?key=${two}`, 1)]).findings;
  const first = ids('alpha', 'beta');
  assert.equal(first.length, 2);
  assert.equal(first[0].id, findingFingerprint(first[0]));
  assert.notEqual(first[0].id, first[1].id);
  // Deduplication and scoring keep them apart, and a changed query value, such
  // as a cache buster, is neither a new nor a fixed problem.
  const kept = dedupeFindings(first);
  assert.equal(kept.length, 2);
  assert.equal(scoreFromFindings(kept), 80);
  const delta = diffFindings(ids('gamma', 'delta'), first);
  assert.deepEqual([delta.new.length, delta.fixed.length, delta.unchanged.length], [0, 0, 2]);
  assert.doesNotMatch(JSON.stringify(first), /alpha|beta/);
});

test('a method keeps its id whatever arrives first and whether the other fails', () => {
  const url = 'https://app.test/api?key=marker';
  const get = (order) => failure(url, order, { failure: 'net::ERR_FAILED' });
  const post = (order) => failure(url, order, { failure: 'net::ERR_FAILED', method: 'POST' });
  const ids = (...requests) => Object.fromEntries(findingsOf([], requests).findings.map((finding) => [finding.evidence.method, finding.id]));
  const both = ids(get(0), post(1));
  assert.notEqual(both.GET, both.POST);
  assert.deepEqual(ids(post(0), get(1)), both);
  assert.deepEqual({ ...ids(get(0)), ...ids(post(0)) }, both);
  // GET keeps the ordinary fingerprint, so its existing baselines still match.
  const [plain] = findingsOf([], [get(0)]).findings;
  assert.equal(both.GET, findingFingerprint(plain));
  // Losing one of them names the right one.
  const all = findingsOf([], [get(0), post(1)]).findings;
  const delta = diffFindings(findingsOf([], [post(0)]).findings, all);
  assert.deepEqual([delta.new.length, delta.fixed.map((finding) => finding.evidence.method)], [0, ['GET']]);
  // The two exported issues can be told apart.
  assert.match(all[1].repro, /Observe POST request to/);
  assert.doesNotMatch(all[0].repro + all[1].repro, /different ones/);
});

test('telemetry credentials that are shown keep their id in any order', () => {
  const event = (key, order) => failure(`https://t.test/api/1/envelope/?sentry_key=${key}`, order);
  const ids = (...requests) => Object.fromEntries(findingsOf([], requests).findings.map((finding) => [finding.evidence.credential, finding.id]));
  const both = ids(event('stub', 0), event('dummy', 1));
  assert.equal(Object.keys(both).length, 2);
  assert.deepEqual(ids(event('dummy', 0), event('stub', 1)), both);
  assert.deepEqual({ ...ids(event('stub', 0)), ...ids(event('dummy', 0)) }, both);
});

test('a credential in a telemetry path is removed wherever the URL appears', () => {
  const key = 'phc_9aB8cD7eF6gH5';
  const url = `https://t.test/ingest/array/${key}/config.js`;
  const cors = {
    type: 'error', fromBrowser: true, order: 0, location: { url: PAGE },
    text: `Access to script at '${url}' from origin 'https://app.test' has been blocked by CORS policy: no header.`,
  };
  const { findings } = findingsOf([cors, entry(url, 2)], [failure(url, 1, { failure: 'net::ERR_FAILED' })]);
  assert.equal(findings.length, 1);
  assert.equal(findings[0].category, 'telemetry');
  assert.equal(findings[0].url, 'https://t.test/ingest/array/[REDACTED]/config.js');
  assert.equal(JSON.stringify(findings).includes(key), false);
  // One placeholder word does not make a key-like value safe to quote.
  const mixed = findingsOf([], [failure('https://t.test/api/1/envelope/?sentry_key=test_9aB8cD7eF6gH5', 0)]).findings;
  assert.doesNotMatch(JSON.stringify(mixed), /9aB8cD7eF6gH5/);
});

test('deeply nested URL text is safely shortened without aborting the scan', () => {
  const text = stripUrlQueries('http://'.repeat(2200) + 'example.test/?q=BLUE_MARKER');
  assert.match(text, /\[REDACTED\]/);
  assert.doesNotMatch(text, /BLUE_MARKER/);
});

test('a placeholder word cannot make adjacent telemetry data safe to display', () => {
  for (const url of [
    'https://t.test/array/test_BLUE_MARKER/config.js',
    'https://t.test/api/1/envelope/?sentry_key=test_BLUE_MARKER',
    'https://t.test/array/%ZZ_BLUE_MARKER/config.js',
  ]) {
    const { findings } = findingsOf([], [failure(url, 0)]);
    assert.equal(findings.length, 1);
    assert.equal(findings[0].category, 'telemetry');
    assert.equal(JSON.stringify(findings).includes('BLUE_MARKER'), false);
  }
});

test('telemetry events count as one problem per endpoint and credential', () => {
  const event = (key, seq, order) => failure(`https://t.test/api/1/envelope/?sentry_key=${key}&seq=${seq}`, order);
  const { findings } = findingsOf([], [event('0a1b2c3d', 1, 0), event('0a1b2c3d', 2, 1), event('9f8e7d6c', 1, 2)]);
  assert.deepEqual(findings.map((finding) => finding.occurrences), [2, undefined]);
  assert.notEqual(findings[0].id, findings[1].id);
  // A real key is named, never quoted.
  assert.doesNotMatch(JSON.stringify(findings), /0a1b2c3d|9f8e7d6c/);
});

test('a long list of failures is bounded, says so and does not depend on arrival', () => {
  const requests = Array.from({ length: MAX_FAILED_REQUEST_FINDINGS + 5 }, (_, i) => failure(`https://app.test/${i}`, i));
  const { findings } = findingsOf([], requests);
  assert.equal(findings.length, MAX_FAILED_REQUEST_FINDINGS + 1);
  assert.equal(findings.at(-1).message, OMITTED_REQUESTS_MESSAGE);
  assert.equal(findings.at(-1).occurrences, 5);
  const reversed = findingsOf([], [...requests].reverse()).findings;
  assert.deepEqual(reversed.map((finding) => finding.id), findings.map((finding) => finding.id));
});

test('page messages lose the query, fragment and userinfo of every URL in them', () => {
  const cases = [
    ['at https://u:p@a.test/x?k=marker#marker end', 'at https://a.test/x end'],
    [`{"url":"https://a.test/x?k=marker b marker","status":500}`, `{"url":"https://a.test/x","status":500}`],
    [`https://a.test/x?q='marker'&r="marker"`, 'https://a.test/x'],
    ['https://u:p@marker@a.test/x', 'https://a.test/x'],
    ['https://a.test/x,https://u:marker@b.test/y', 'https://a.test/x,https://b.test/y'],
    [`'https://a.test/x failed, then https://u:marker@b.test/y?marker'`, `'https://a.test/x failed, then https://b.test/y'`],
    ['WSS://a.test/s?marker', 'WSS://a.test/s'],
    [`it's https://a.test/#marker`, `it's https://a.test/`],
    ['mail me@a.test? no', 'mail me@a.test? no'],
  ];
  for (const [text, expected] of cases) assert.equal(stripUrlQueries(text), expected);
});

test('browser messages lose the query, fragment and userinfo of every URL in them', () => {
  assert.equal(
    stripUrlQueries(`Access to fetch at 'https://u:p@a.test/x?k=1#f' (redirected from 'wss://b.test/y?z=2') from origin 'https://c.test' failed`),
    `Access to fetch at 'https://a.test/x' (redirected from 'wss://b.test/y') from origin 'https://c.test' failed`
  );
});
