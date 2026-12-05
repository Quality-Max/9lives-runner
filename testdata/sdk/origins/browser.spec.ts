import {expect, test} from '@9l/playwright';

const main = process.env.ORIGIN_FIXTURE_MAIN!;
const other = process.env.ORIGIN_FIXTURE_OTHER!;
const websocket = (url: string) => url.replace(/^http:/, 'ws:');

test.use({storageState: {cookies: [], origins: [
  {origin: main, localStorage: [{name: 'synthetic-state-name', value: 'synthetic-state-canary'}]},
]}});

test('observes browser origins without retaining URL contents', async ({page}) => {
  await page.goto(main + '/synthetic-private-path?synthetic-private-query');
  expect(await page.evaluate(() => localStorage.getItem('synthetic-state-name'))).toBe('synthetic-state-canary');
  const results = await page.evaluate(async ({other, allowed, refused}) => {
    const connect = (url: string) => new Promise<string>(resolve => {
      const socket = new WebSocket(url);
      socket.onopen = () => { resolve('opened'); socket.close(); };
      socket.onerror = () => resolve('blocked');
      socket.onclose = () => resolve('blocked');
    });
    const [external, allowedSocket, refusedSocket, worker] = await Promise.all([
      fetch(other + '/private-fetch?canary').then(r => r.text(), () => 'blocked'),
      connect(allowed + '/private-socket?canary'),
      connect(refused + '/private-socket?canary'),
      navigator.serviceWorker.register('/sw.js').then(
        registration => registration ? navigator.serviceWorker.ready.then(() => 'active') : 'blocked', () => 'blocked'),
    ]);
    return {external, allowedSocket, refusedSocket, worker};
  }, {other, allowed: websocket(main), refused: websocket(other)});
  const enforcing = process.env.ORIGIN_FIXTURE_BLOCK === 'yes';
  expect(results).toEqual({external: enforcing ? 'blocked' : 'fixture',
    allowedSocket: 'opened', refusedSocket: enforcing ? 'blocked' : 'opened', worker: enforcing ? 'blocked' : 'active'});
});
