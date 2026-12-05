import http, {type IncomingMessage} from 'node:http';
import net from 'node:net';
import {pipeline, type Duplex} from 'node:stream';
import {validOrigin} from './origin-evidence';

const hopHeaders = [
  'connection', 'keep-alive', 'proxy-authenticate', 'proxy-authorization',
  'proxy-connection', 'te', 'trailer', 'transfer-encoding', 'upgrade',
];

function endToEnd(message: IncomingMessage): string[] {
  const local = new Set([...hopHeaders, ...(message.headers.connection ?? '').toLowerCase().split(',').map(token => token.trim())]);
  return message.rawHeaders.flatMap((header, index, headers) =>
    index % 2 === 0 && !local.has(header.toLowerCase()) && header.toLowerCase() !== 'host' ? [header, headers[index + 1]] : []);
}

function remoteHost(url: URL): string {
  return url.hostname.replace(/^\[|\]$/g, '');
}

// One Chromium proxy per worker. Redirects stay in Chromium and every new
// HTTP request or HTTPS tunnel must pass this check before opening upstream.
export async function startOriginProxy(allowed: ReadonlySet<string>, blocked: (origin: string) => void) {
  function permits(url: URL, protocol: string): boolean {
    if (url.protocol !== protocol) return false;
    if (url.username || url.password) {
      blocked('');
      return false;
    }
    if (validOrigin(url.origin) && allowed.has(url.origin)) return true;
    blocked(url.origin);
    return false;
  }

  const agent = new http.Agent({keepAlive: true});
  const sockets = new Set<Duplex>();
  function track(socket: Duplex) {
    sockets.add(socket);
    socket.once('close', () => sockets.delete(socket));
  }

  const server = http.createServer((request, response) => {
    const url = URL.parse(request.url ?? '');
    if (!url || !permits(url, 'http:')) return response.destroy();

    const upstream = http.request({
      hostname: remoteHost(url), port: url.port || 80, method: request.method,
      path: url.pathname + url.search, headers: [...endToEnd(request), 'Host', url.host], agent,
    });
    response.once('close', () => {
      if (!response.writableFinished) upstream.destroy();
    });
    upstream.once('error', () => response.destroy());
    upstream.once('response', origin => {
      response.writeHead(origin.statusCode ?? 502, origin.statusMessage, endToEnd(origin));
      pipeline(origin, response, () => {});
    });
    request.once('error', () => upstream.destroy());
    request.pipe(upstream);
  });
  server.on('connection', track);
  server.on('clientError', (_error, socket) => socket.destroy());
  // Chromium uses CONNECT even for plain WebSockets. The inner HTTP
  // parser admits only a matching WebSocket upgrade, never an HTTP request.
  const authorities = new WeakMap<Duplex, URL>();
  const upgrades = http.createServer((_request, response) => response.destroy());
  upgrades.on('clientError', (_error, socket) => socket.destroy());
  upgrades.on('connect', (_request, socket) => socket.destroy());
  function upgrade(request: IncomingMessage, socket: Duplex, head: Buffer, url: URL | null | undefined) {
    if (!url || request.method !== 'GET' || request.headers.upgrade?.toLowerCase() !== 'websocket' ||
        !permits(url, 'ws:')) return socket.destroy();
    const upstream = http.request({
      hostname: remoteHost(url), port: url.port || 80, path: url.pathname + url.search,
      headers: [...endToEnd(request), 'Host', url.host, 'Connection', 'Upgrade', 'Upgrade', 'websocket'], agent: false,
    });
    socket.on('error', () => upstream.destroy());
    upstream.once('error', () => socket.destroy());
    upstream.once('response', response => {
      response.destroy();
      socket.destroy();
    });
    upstream.once('upgrade', (response, remote, pending) => {
      track(remote);
      const headers = [...endToEnd(response), 'Connection', 'Upgrade', 'Upgrade', 'websocket'];
      socket.write('HTTP/1.1 101 Switching Protocols\r\n' +
        headers.flatMap((header, index) => index % 2 === 0 ? [header + ': ' + headers[index + 1]] : []).join('\r\n') +
        '\r\n\r\n');
      if (pending.length) socket.write(pending);
      if (head.length) remote.write(head);
      remote.on('error', () => socket.destroy());
      remote.once('close', () => socket.destroy());
      socket.once('close', () => remote.destroy());
      remote.pipe(socket);
      socket.pipe(remote);
    });
    socket.once('close', () => upstream.destroy());
    upstream.end();
  }
  upgrades.on('upgrade', (request, socket, head) => {
    const authority = authorities.get(socket);
    const target = request.url?.startsWith('/') && URL.parse(request.url, authority);
    upgrade(request, socket, head, target && target.origin === authority?.origin ? target : null);
  });
  server.on('upgrade', (request, socket, head) => upgrade(request, socket, head, URL.parse(request.url ?? '')));
  server.on('connect', (request, socket, head) => {
    const authority = /^(\[[0-9a-f:.]+\]|[a-z0-9_.-]+):(\d{1,5})$/i.exec(request.url ?? '');
    const port = Number(authority?.[2]);
    const secure = authority && URL.parse('https://' + authority[0]);
    const plain = authority && URL.parse('ws://' + authority[0]);
    if (!secure || !plain || !port) {
      blocked('');
      return socket.destroy();
    }
    if (!allowed.has(secure.origin) && !allowed.has(plain.origin)) {
      blocked(secure.origin);
      return socket.destroy();
    }
    socket.on('error', () => socket.destroy());
    socket.write('HTTP/1.1 200 Connection Established\r\n\r\n');
    const timeout = setTimeout(() => socket.destroy(), 30_000).unref();
    socket.once('close', () => clearTimeout(timeout));
    const begin = (first: Buffer) => {
      clearTimeout(timeout);
      if (first[0] !== 0x16) {
        authorities.set(socket, plain);
        socket.pause();
        socket.unshift(first);
        upgrades.emit('connection', socket);
        socket.resume();
        return;
      }
      // An opaque TLS tunnel is only opened for HTTPS. WSS-only policy
      // cannot be distinguished from HTTPS here and fails closed.
      if (!permits(secure, 'https:')) return socket.destroy();
      const upstream = net.connect({host: remoteHost(secure), port, timeout: 30_000});
      track(upstream);
      upstream.once('timeout', () => upstream.destroy());
      upstream.once('connect', () => {
        upstream.setTimeout(0);
        upstream.write(first);
        upstream.pipe(socket);
        socket.pipe(upstream);
      });
      upstream.on('error', () => socket.destroy());
      socket.on('error', () => upstream.destroy());
      upstream.once('close', () => socket.destroy());
      socket.once('close', () => upstream.destroy());
    };
    if (head.length) begin(head);
    else socket.once('data', begin);
  });

  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      server.removeListener('error', reject);
      resolve();
    });
  });
  return {
    address: 'http://127.0.0.1:' + (server.address() as net.AddressInfo).port,
    async close() {
      const closed = new Promise<void>(resolve => server.close(() => resolve()));
      for (const socket of sockets) socket.destroy();
      agent.destroy();
      await closed;
    },
  };
}
