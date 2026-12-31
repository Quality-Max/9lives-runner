/** Fault injection on loopback fixtures: which requests receive a fault, and what is left alone (#87). */
const assert = require('node:assert/strict');
const http = require('node:http');
const test = require('node:test');
const { runFaultScenario } = require('../../dist/fault-scenario.js');

async function serve(t, script) {
  const hits = [];
  const server = http.createServer((request, response) => {
    hits.push(`${request.method} ${request.url}`);
    if (request.url.startsWith('/page')) {
      response.writeHead(200, { 'content-type': 'text/html' });
      return response.end(`<!doctype html><title>t</title><p id="out" data-testid="out">start</p><input data-testid="in" value="kept"><button>Go</button><script>
        const out = document.getElementById('out'), say = (text) => { out.textContent = text; };
        const input = document.querySelector('input'), go = (run) => document.querySelector('button').addEventListener('click', run);
        ${script}</script>`);
    }
    if (request.url === '/moved') {
      response.writeHead(302, { location: '/api' });
      return response.end();
    }
    response.writeHead(request.url === '/down' ? 500 : 200, { 'content-type': 'application/json', 'access-control-allow-origin': '*' });
    response.end('["real"]');
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => { server.closeAllConnections(); return new Promise((resolve) => server.close(resolve)); });
  return { origin: `http://127.0.0.1:${server.address().port}`, hits };
}

const out = (value) => ({ target: { testId: 'out' }, state: 'text', value });
const click = { action: 'click', target: { role: 'button', name: 'Go' } };
const run = (origin, fault, more = {}) => runFaultScenario({
  url: `${origin}/page`, allowPrivateNetwork: true, fault: { method: 'GET', path: '/api', ...fault }, steps: [], expect: [out('start')], timeoutMs: 1500, ...more,
});

test('a status, an empty body and a failed connection reach the page and not the server', async (t) => {
  const { origin, hits } = await serve(t, "fetch('/api?token=abc').then(async (r) => say(r.status + ':' + await r.text()), () => say('failed'));");
  for (const [fault, text] of [
    [{ kind: 'status', status: 429 }, '429:{}'], [{ kind: 'empty', body: '[]' }, '200:[]'], [{ kind: 'empty' }, '200:'], [{ kind: 'abort' }, 'failed'],
  ]) {
    const seen = await run(origin, fault, { expect: [out(text)] });
    assert.deepEqual(seen.observed, ['matches'], text);
    assert.equal(seen.requests.injected, 1);
    assert.deepEqual(seen.requests.samples, [{ method: 'GET', url: `${origin}/api`, resourceType: 'fetch', outcome: 'injected' }]);
  }
  assert.ok(!hits.some((hit) => hit.includes('/api')), 'the server saw a faulted request');
});

test('a delay is met by a page that waits and by one that gives up', async (t) => {
  const waits = await serve(t, "fetch('/api').then(() => say('loaded'));");
  assert.deepEqual((await run(waits.origin, { kind: 'delay', delayMs: 400 }, { expect: [out('loaded')] })).observed, ['matches']);
  assert.ok(waits.hits.includes('GET /api'));
  const gives = await serve(t, "fetch('/api', { signal: AbortSignal.timeout(200) }).catch(() => say('gave up'));");
  const seen = await run(gives.origin, { kind: 'delay', delayMs: 20000 }, { expect: [out('gave up')] });
  assert.deepEqual(seen.observed, ['matches']);
  assert.equal(seen.requests.injected, 1);
  assert.ok(!gives.hits.includes('GET /api'));
});

test('another method, path, origin, a document and a redirected request do not match', async (t) => {
  const { origin } = await serve(t, "fetch('/api', { method: 'POST' }); fetch('/apis'); fetch('/moved');");
  for (const fault of [{}, { path: '/page' }, { path: '/apis', origin: 'http://127.0.0.1:1' }]) {
    const seen = await run(origin, { kind: 'abort', ...fault });
    assert.equal(seen.stopped, 'no_match');
    assert.equal(seen.requests.matched, 0);
    assert.deepEqual(seen.observed, []);
  }
  assert.equal((await run(origin, { kind: 'abort', path: '/api*' })).requests.samples[0].url, `${origin}/apis`);
});

test('a request the network policy refuses is blocked, not faulted', async (t) => {
  const other = await serve(t, '');
  const { origin } = await serve(t, `fetch('${other.origin}/api').then((r) => say('got ' + r.status), () => say('blocked'));`);
  const seen = await run(origin, { kind: 'status', status: 503, origin: other.origin });
  assert.equal(seen.stopped, 'no_match');
  assert.deepEqual(other.hits, []);
  await assert.rejects(run(origin, { kind: 'abort' }, { allowPrivateNetwork: false }), /not permitted by the local safety policy/);
});

test('times lets an automatic retry through, and lifting the fault lets a manual one through', async (t) => {
  const auto = await serve(t, "const load = () => fetch('/api').then((r) => r.ok ? say('ok') : setTimeout(load, 50)); load();");
  const seen = await run(auto.origin, { kind: 'status', status: 500, times: 2 }, { expect: [out('ok')] });
  assert.deepEqual(seen.observed, ['matches']);
  assert.deepEqual([seen.requests.matched, seen.requests.injected, seen.requests.passedThrough], [3, 2, 1]);

  const manual = await serve(t, "go(() => fetch('/api').then((r) => say(r.ok ? 'ok' : 'error')));");
  const again = await run(manual.origin, { kind: 'status', status: 500 }, { steps: [click], expect: [out('error')], recovery: { steps: [click], expect: [out('ok')] } });
  assert.deepEqual(again.recovery, { stepsCompleted: 1, observed: ['matches'], stability: 'held' });
  assert.equal(again.requests.afterLift, 1);
});

test('a state the page leaves shortly after the fault does not count', async (t) => {
  const { origin } = await serve(t, "go(() => fetch('/api').then(() => setTimeout(() => { input.value = ''; }, 200)));");
  const seen = await run(origin, { kind: 'status', status: 500 }, { steps: [click], expect: [{ target: { testId: 'in' }, state: 'value', value: 'kept' }] });
  assert.deepEqual(seen.observed, ['differs']);
  assert.equal(seen.stability, 'unmet');
});

test('a group is held, unmet or undetermined within its timeout', async (t) => {
  const { origin } = await serve(t, "fetch('/api').catch(() => say('failed'));");
  const timed = async (timeoutMs, text) => (await run(origin, { kind: 'abort' }, { timeoutMs, expect: [out(text)] })).stability;
  assert.equal(await timed(2000, 'failed'), 'held');
  assert.equal(await timed(300, 'failed'), 'undetermined');
  assert.equal(await timed(300, 'other'), 'unmet');
  const flaps = await serve(t, "fetch('/api').catch(() => { let on = false; setInterval(() => say((on = !on) ? 'failed' : 'gone'), 150); });");
  assert.notEqual((await run(flaps.origin, { kind: 'abort' }, { expect: [out('failed')] })).stability, 'held');
});

test('an unusable page, step or target is reported as such', async (t) => {
  const { origin } = await serve(t, "fetch('/api'); document.body.append(document.querySelector('button').cloneNode(true));");
  assert.equal((await run(origin, { kind: 'abort' }, { url: `${origin}/down` })).stopped, 'page_not_served');
  assert.equal((await run(origin, { kind: 'abort' }, { steps: [{ action: 'click', target: { testId: 'none' } }] })).stopped, 'step_failed');
  assert.deepEqual((await run(origin, { kind: 'abort' }, { expect: [{ target: { role: 'button' }, state: 'visible' }] })).observed, ['ambiguous']);
});
