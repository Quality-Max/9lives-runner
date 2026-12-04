import {createHash} from 'node:crypto';
import {closeSync, openSync, writeSync} from 'node:fs';
import {isAbsolute, join} from 'node:path';
import type {BrowserContext, Request, Route} from '@playwright/test';
import {engineIdentity} from './protocol';

// `9l prove` runs a spec once to observe its fetch/XHR requests, then once per
// injected network fault. Go owns the plan, budgets and verdicts; this module
// only records what the browser context did and applies the one named fault.
// Records go to a private per-test file that Go names and removes. They never
// enter the 9l.engine/1 stream, whose metadata excludes URLs by design.
export const proveProtocol = '9l.prove/1';
// Must match prove.Kinds in internal/prove/prove.go.
export const faultKinds = ['abort', 'http-500', 'empty-json', 'http-401', 'http-403', 'http-429', 'malformed-json', 'redirect-cross-origin', 'delay'] as const;
export type FaultKind = typeof faultKinds[number];
export type Target = {method: string; origin: string; path: string};
export type Fault = Target & {id: string; kind: FaultKind};

const maxRecords = 2000;
const maxRecordBytes = 4096;
const maxPathBytes = 2048;
const faultKeys = ['id', 'kind', 'method', 'origin', 'path'];

// Only fetch and XHR over http(s) are candidates. Query strings and fragments
// are dropped: one fault covers every request to the same method, origin and path.
export function requestTarget(request: Pick<Request, 'method' | 'url' | 'resourceType'>): Target | undefined {
  const type = request.resourceType();
  if (type !== 'fetch' && type !== 'xhr') return undefined;
  let url: URL;
  try { url = new URL(request.url()); } catch { return undefined; }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return undefined;
  const target = {method: request.method(), origin: url.origin, path: url.pathname};
  return validTarget(target) ? target : undefined;
}

function validTarget(target: Target) {
  return /^[A-Z]{1,16}$/.test(target.method) && /^https?:\/\/[^/?#@\s]+$/.test(target.origin)
    && target.path.startsWith('/') && Buffer.byteLength(target.path) <= maxPathBytes
    && !/[\u0000-\u001f\u007f?#]/.test(target.path);
}

export function matches(fault: Target, target: Target | undefined) {
  return !!target && target.method === fault.method && target.origin === fault.origin && target.path === fault.path;
}

// The fault is Go-authored, but it crosses a process boundary: accept exactly
// the closed schema or refuse to run.
export function readFault(raw: string): Fault {
  let value: unknown;
  try { value = JSON.parse(raw); } catch { value = undefined; }
  const fault = value as Fault;
  if (!value || typeof value !== 'object' || Array.isArray(value)
    || Object.keys(value).sort().join() !== [...faultKeys].sort().join()
    || typeof fault.id !== 'string' || !/^fault-[1-9][0-9]{0,3}$/.test(fault.id)
    || !(faultKinds as readonly string[]).includes(fault.kind)
    || typeof fault.method !== 'string' || typeof fault.origin !== 'string' || typeof fault.path !== 'string'
    || !validTarget(fault)) {
    throw new Error('9lives prove received an invalid fault');
  }
  return fault;
}

export class ProveChannel {
  private records = 0;
  private closed = false;
  constructor(private fd: number, readonly fault?: Fault) {}

  record(fields: Record<string, unknown>) {
    if (this.closed || this.records >= maxRecords) return;
    let line = JSON.stringify(fields) + '\n';
    // A record that does not fit marks the file instead of being truncated.
    if (++this.records === maxRecords || Buffer.byteLength(line) > maxRecordBytes) {
      line = JSON.stringify({type: 'overflow'}) + '\n';
      this.records = maxRecords;
    }
    writeSync(this.fd, line);
  }
  close() {
    if (this.closed) return;
    this.closed = true;
    closeSync(this.fd);
  }
}

// Returns undefined outside `9l prove`, so ordinary runs are untouched.
export function openProveChannel(env: NodeJS.ProcessEnv, testInfo: {testId: string; retry: number}): ProveChannel | undefined {
  if (env.NINELIVES_PROVE === undefined) return undefined;
  if (env.NINELIVES_PROVE !== proveProtocol) {
    throw new Error('9lives prove requires a supported Go engine; run this spec with 9l prove');
  }
  engineIdentity(env);
  const dir = env.NINELIVES_PROVE_DIR;
  if (!dir || !isAbsolute(dir)) throw new Error('9lives prove requires an engine evidence directory');
  const fault = env.NINELIVES_PROVE_FAULT === undefined ? undefined : readFault(env.NINELIVES_PROVE_FAULT);
  // One exclusive file per worker process and test attempt; never appended to.
  const name = createHash('sha256').update(`${process.pid}\0${testInfo.testId}\0${testInfo.retry}`).digest('hex').slice(0, 32);
  const channel = new ProveChannel(openSync(join(dir, `${name}.ndjson`), 'wx', 0o600), fault);
  // The handshake names the test attempt with the same hashed ID the engine
  // reporter uses, so Go can judge each test separately and notice retries.
  const testId = createHash('sha256').update(testInfo.testId).digest('hex');
  channel.record({type: 'hello', protocol: proveProtocol, mode: fault ? 'fault' : 'observe', testId, retry: testInfo.retry});
  // Only an engine that asks gets this record: an older one rejects records
  // outside its schema. It tells Go which kinds this build can apply.
  if (!fault && env.NINELIVES_PROVE_CAPABILITIES === '1') channel.record({type: 'capabilities', faults: [...faultKinds]});
  return channel;
}

// redirect-cross-origin sends the page to a fixed origin on a reserved,
// never-resolving name (RFC 2606), so following the redirect always fails
// and no application host is contacted; DNS may still be asked for the name.
export const redirectLocation = 'http://redirect.invalid/';
// delay holds the response this long before letting it through: longer than
// Playwright's default 30s test timeout and 5s expect timeout, so a test that
// waits for the response fails unless its own timeouts are longer. The hold
// ends early when the context closes, so it never outlives the test.
export const delayHoldMs = 35_000;

const statusFaults: Partial<Record<FaultKind, {status: number; headers?: Record<string, string>}>> = {
  'http-500': {status: 500},
  'http-401': {status: 401},
  'http-403': {status: 403},
  'http-429': {status: 429, headers: {'retry-after': '1'}},
  'redirect-cross-origin': {status: 302, headers: {location: redirectLocation}},
};

// Holds for one context. Each hold resolves after ms, or as soon as the
// context closes. One close listener serves every hold, so a page that polls
// the delayed request never piles up listeners. The timers never keep the
// worker process alive on their own.
function holds(context: Pick<BrowserContext, 'once'>) {
  const waiting = new Set<() => void>();
  let closed = false;
  context.once('close', () => {
    closed = true;
    for (const release of [...waiting]) release();
  });
  return (ms: number) => new Promise<void>(resolve => {
    if (closed) return resolve();
    const release = () => { clearTimeout(timer); waiting.delete(release); resolve(); };
    const timer = setTimeout(release, ms);
    timer.unref?.();
    waiting.add(release);
  });
}

// The fault cannot replace a response the upstream never gave. The request is
// aborted rather than sent again: the upstream may already have acted on it.
function unreachable(route: Route, channel: ProveChannel, fault: Fault) {
  channel.record({type: 'not-applicable', fault: fault.id, reason: 'unreachable'});
  return route.abort('failed').catch(() => {});
}

// The replacement body for a JSON object or array, or undefined when the
// response is neither. malformed-json keeps the first half of the trimmed
// text: any proper prefix of an object or array leaves a bracket unclosed.
export function replaceJSON(kind: 'empty-json' | 'malformed-json', text: string): string | undefined {
  let value: unknown;
  try { value = JSON.parse(text); } catch { return undefined; }
  if (value === null || typeof value !== 'object') return undefined;
  if (kind === 'empty-json') return Array.isArray(value) ? '[]' : '{}';
  const trimmed = text.trim();
  return trimmed.slice(0, Math.max(1, Math.floor(trimmed.length / 2)));
}

function isJSON(contentType: string | undefined) {
  const media = (contentType ?? '').split(';')[0].trim().toLowerCase();
  return media.endsWith('/json') || media.endsWith('+json');
}

export async function instrument(context: BrowserContext, channel: ProveChannel, options: {holdMs?: number; originPolicy?: boolean} = {}) {
  const fault = channel.fault;
  const holdMs = options.holdMs ?? delayHoldMs;
  if (!fault) {
    // Observation is passive: listeners only, so the baseline run is unchanged.
    context.on('request', request => {
      const target = requestTarget(request);
      if (target) channel.record({type: 'request', ...target, resourceType: request.resourceType()});
    });
    context.on('response', response => {
      const target = requestTarget(response.request());
      if (target) channel.record({type: 'response', ...target, status: response.status(), json: isJSON(response.headers()['content-type'])});
    });
    return;
  }
  const hold = fault.kind === 'delay' ? holds(context) : undefined;
  // Registered when the context is created, so routes the test adds later run
  // first; a request the test fulfills itself is never faulted.
  await context.route('**/*', async route => {
    if (!matches(fault, requestTarget(route.request()))) return route.fallback();
    // Credit a fault only once Playwright has delivered it: a request the
    // page already cancelled rejects here, and must not count as applied.
    const applied = () => channel.record({type: 'applied', fault: fault.id});
    if (fault.kind === 'abort') return route.abort('failed').then(applied);
    const status = statusFaults[fault.kind];
    if (status) return route.fulfill({...status, body: ''}).then(applied);
    if (hold) {
      // The request is dispatched first, so the application receives it as
      // usual; only its response is held. The hold is the fault, so it is
      // credited as soon as it starts, and the response follows once it ends
      // unless the test is already over. A redirect is held and delivered as
      // it came, not followed here, so the browser follows it itself and the
      // page sees the same redirect as without the fault.
      let response;
      try {
        response = await route.fetch({maxRedirects: 0});
      } catch {
        return unreachable(route, channel, fault);
      }
      applied();
      await hold(holdMs);
      return route.fulfill({response}).catch(() => {});
    }
    const kind = fault.kind as 'empty-json' | 'malformed-json';
    // The JSON faults need the real response first; say why when it cannot
    // be replaced: the upstream was unreachable, or the body was not an
    // object or array.
    let response;
    try {
      response = await route.fetch(options.originPolicy ? {maxRedirects: 0} : undefined);
    } catch {
      return unreachable(route, channel, fault);
    }
    const body = replaceJSON(kind, await response.text().catch(() => ''));
    if (body === undefined) {
      channel.record({type: 'not-applicable', fault: fault.id, reason: 'not-json'});
      return route.fulfill({response});
    }
    return route.fulfill({response, body}).then(applied);
  });
}
