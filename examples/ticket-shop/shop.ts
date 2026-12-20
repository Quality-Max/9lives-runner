import {createServer} from 'node:http';
import {readFileSync} from 'node:fs';
import {once} from 'node:events';
import {join} from 'node:path';

const page = readFileSync(join(__dirname, 'shop.html'));
const price = 2500;

export async function openShop(fault?: string) {
  const orders = new Map<string, {number: number, totalCents: number}>();
  const server = createServer((request, response) => {
    const [path, query] = (request.url ?? '').split('?', 2);
    if (request.method === 'GET' && path === '/') {
      response.writeHead(200, {'Content-Type': 'text/html; charset=utf-8'});
      return response.end(page);
    }
    function json(status: number, data: unknown) {
      response.writeHead(status, {'Content-Type': 'application/json', 'Cache-Control': 'no-store'});
      response.end(JSON.stringify(data));
    }
    if (path !== '/orders') return json(404, {});
    if (request.method === 'GET') return json(200, [...orders.values()]);
    const key = request.headers['idempotency-key'];
    if (request.method !== 'POST' || typeof key !== 'string' || !key) return json(400, {});

    const previous = orders.get(key);
    if (previous && fault !== 'duplicate') return json(200, previous);
    if (!previous && orders.size && fault !== 'oversell') return json(409, {});

    const discounted = new URLSearchParams(query).get('code') === 'SAVE5' && fault !== 'discount';
    const order = {number: orders.size + 1, totalCents: discounted ? price - 500 : price};
    orders.set(previous ? key + '-duplicate' : key, order);
    // A duplicate write can hide behind a perfectly normal confirmation.
    json(201, previous ?? order);
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('No local port');
  return {
    url: 'http://127.0.0.1:' + address.port,
    async close() {
      server.close();
      server.closeAllConnections();
      await once(server, 'close');
    },
  };
}
