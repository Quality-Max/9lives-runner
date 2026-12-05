import {createHash} from 'node:crypto';
import {test as base, type TestInfo} from '@playwright/test';
import {engineIdentity} from './protocol';
import {instrument, openProveChannel} from './prove';
import {startOriginProxy} from './origin-proxy';

import {originAttachment, originOf, validOrigin, maxOrigins, maxOriginCount} from './origin-evidence';

// Never pass an untrusted URL or any part other than its serialized origin to
// the reporter. Both distinct origins and counts have explicit bounds.
class Origins {
  entries = new Map<string, {origin: string; count: number; blocked: number}>();
  truncated = false;
  blocked = false;

  record(origin: string, field: 'count' | 'blocked') {
    if (field === 'blocked') this.blocked = true;
    if (!validOrigin(origin)) {
      this.truncated = true;
      return;
    }
    let entry = this.entries.get(origin);
    if (!entry) {
      if (this.entries.size === maxOrigins) {
        this.truncated = true;
        return;
      }
      entry = {origin, count: 0, blocked: 0};
      this.entries.set(origin, entry);
    }
    if (entry[field] === maxOriginCount) this.truncated = true;
    else entry[field]++;
  }

  attach(info: TestInfo) {
    info.attachments.push({
      name: originAttachment, contentType: 'application/json',
      body: Buffer.from(JSON.stringify({
        ...engineIdentity(), testId: createHash('sha256').update(info.testId).digest('hex'), retry: info.retry,
        entries: [...this.entries.values()], truncated: this.truncated, blocked: this.blocked,
      })),
    });
  }
}

function allowlist(): Set<string> | undefined {
  const raw = process.env.NINELIVES_BROWSER_ORIGINS;
  if (raw === undefined) return undefined;
  const list: unknown = JSON.parse(raw);
  if (!Array.isArray(list) || list.length > maxOrigins || !list.every(validOrigin)) {
    throw new Error('9lives received an invalid browser origin policy');
  }
  return new Set(list);
}

type OriginConnectionPolicy = {
  address: string;
  summary?: Origins;
};

export const browserTest = base.extend<{_nineLivesOrigins: Origins | undefined}, {
  _nineLivesOriginProxy: OriginConnectionPolicy | undefined;
}>({
  _nineLivesOriginProxy: [async ({browserName, connectOptions}, use) => {
    const allowed = allowlist();
    if (!allowed?.size) return use(undefined);
    if (browserName !== 'chromium' || connectOptions) {
      throw new Error('9lives browser origin policy requires locally launched Chromium');
    }
    const proxy: OriginConnectionPolicy = {address: ''};
    const listener = await startOriginProxy(allowed, origin => proxy.summary?.record(origin, 'blocked'));
    proxy.address = listener.address;
    try { await use(proxy); }
    finally { await listener.close(); }
  }, {scope: 'worker', box: true}],
  launchOptions: [async ({launchOptions, _nineLivesOriginProxy: proxy}, use) => {
    if (!proxy) return use(launchOptions);
    if (launchOptions.proxy || launchOptions.ignoreDefaultArgs === true ||
        launchOptions.args?.some(arg => /^--(?:proxy-|no-proxy|enable-quic)/.test(arg))) {
      throw new Error('9lives browser origin policy requires control of Chromium proxy options');
    }
    await use({...launchOptions, args: [
      ...(launchOptions.args ?? []), '--proxy-server=' + proxy.address,
      '--proxy-bypass-list=<-loopback>', '--disable-quic',
    ]});
  }, {scope: 'worker', box: true}],
  // Auto fixture does not depend on a browser. Its teardown runs after the
  // context fixture and records an empty summary for tests without a context.
  _nineLivesOrigins: [async ({
    _nineLivesOriginProxy: proxy, proxy: contextProxy, clientCertificates, contextOptions, launchOptions, serviceWorkers,
  }, use, info) => {
    if (proxy && (contextProxy || contextOptions.proxy || clientCertificates?.length || contextOptions.clientCertificates?.length)) {
      throw new Error('9lives browser origin policy cannot use a second proxy or Playwright client-certificate proxying');
    }
    if (proxy && serviceWorkers !== 'block') {
      throw new Error('9lives browser origin policy requires service workers to be blocked');
    }
    if (proxy && !launchOptions.args?.includes('--proxy-server=' + proxy.address)) {
      throw new Error('9lives browser origin policy requires the SDK Chromium launch options');
    }
    const summary = process.env.NINELIVES_BROWSER_ORIGINS === undefined ? undefined : new Origins();
    if (proxy) proxy.summary = summary;
    try { await use(summary); }
    finally {
      if (proxy) proxy.summary = undefined;
      summary?.attach(info);
    }
  }, {auto: true, box: true}],
  serviceWorkers: async ({serviceWorkers}, use) => {
    await use(allowlist()?.size ? 'block' : serviceWorkers);
  },
  context: async ({context, _nineLivesOrigins: summary}, use, info) => {
    const channel = openProveChannel(process.env, info);
    const allowed = allowlist();
    const enforcing = !!allowed?.size;
    const observe = (url: string) => {
      const origin = originOf(url);
      if (origin) summary?.record(origin, 'count');
    };
    try {
      if (channel) await instrument(context, channel, {originPolicy: enforcing});
      if (summary) {
        context.on('request', request => observe(request.url()));
        if (enforcing) {
          // Playwright dispatches the most recently registered route first.
          // Let allowed requests reach prove's fault handler with fallback.
          await context.route('**/*', route => {
            const origin = originOf(route.request().url());
            if (!origin || allowed.has(origin)) return route.fallback();
            summary.record(origin, 'blocked');
            return route.abort('blockedbyclient');
          });
          await context.routeWebSocket('**/*', socket => {
            const origin = originOf(socket.url());
            if (origin) summary.record(origin, 'count');
            if (origin && allowed.has(origin)) socket.connectToServer();
            else {
              if (origin) summary.record(origin, 'blocked');
              return socket.close({code: 1008, reason: 'Blocked by 9lives origin policy'});
            }
          });
        } else {
          context.on('page', page => page.on('websocket', socket => observe(socket.url())));
        }
      }
      await use(context);
    } finally {
      channel?.close();
    }
  },
});
