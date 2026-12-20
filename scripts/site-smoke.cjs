// Browser qualification of the marketing pages and the narrow embedding contract.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { createServer } = require('node:http');
const { readFileSync, existsSync, mkdirSync } = require('node:fs');
const { resolve, extname } = require('node:path');
const root = resolve(__dirname, '..');
const config = require('../website/vercel.json');
function policy(path) {
  const matches = config.headers.filter(r => new RegExp(`^${r.source}$`).test(path)).flatMap(r => r.headers).filter(h => h.key === 'Content-Security-Policy');
  assert.equal(matches.length, 1);
  return matches[0].value;
}
(async () => {
  mkdirSync(resolve(root, '.context'), { recursive: true });
  const server = createServer((req, res) => {
    const path = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
    const file = resolve(root, 'docs/explainer', '.' + (path === '/' ? '/index.html' : path));
    if (!file.startsWith(resolve(root, 'docs/explainer') + '/') || !existsSync(file)) return res.writeHead(404).end();
    const type = { '.html': 'text/html', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2', '.png': 'image/png', '.webm': 'video/webm', '.mp4': 'video/mp4', '.vtt': 'text/vtt', '.webp': 'image/webp' }[extname(file)];
    res.writeHead(200, { 'content-type': type || 'application/octet-stream' });
    res.end(readFileSync(file));
  });
  await new Promise(done => server.listen(0, '127.0.0.1', done));
  const browser = await chromium.launch();
  try {
    await require('./search-smoke.cjs')(browser, process.argv[2] || 'http://localhost:3000/');
    await require('./docs-smoke.cjs')(browser, process.argv[2] || 'http://localhost:3000/');
    for (const [name, url] of [['home', process.argv[2] || 'http://localhost:3000/'], ['overview', `http://127.0.0.1:${server.address().port}/`]]) {
      const context = await browser.newContext({ colorScheme: 'light', permissions: ['clipboard-read', 'clipboard-write'] });
      const page = await context.newPage();
      let errors = 0;
      page.on('pageerror', () => errors++);
      page.on('console', message => { if (message.type() === 'error') errors++; });
      page.on('response', response => { if (response.status() >= 400) errors++; });
      await page.goto(url, { waitUntil: 'networkidle' });
      const theme = () => page.locator('html').getAttribute('data-theme');
      assert.equal(await theme(), 'light');
      await page.emulateMedia({ colorScheme: 'dark' });
      await page.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
      await page.getByRole('button', { name: 'Dark theme', exact: true }).click();
      assert.equal(await theme(), 'light');
      await page.reload({ waitUntil: 'networkidle' });
      assert.equal(await theme(), 'light');
      assert.equal(await page.getByRole('button', { name: 'Dark theme', exact: true }).getAttribute('aria-pressed'), 'false');
      for (const selected of ['light', 'dark']) {
        if (await theme() !== selected) await page.getByRole('button', { name: 'Dark theme', exact: true }).click();
        for (const width of [320, 390, 768, 1366, 1920]) {
          await page.setViewportSize({ width, height: 1000 });
          assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${name} ${selected} overflow at ${width}`);
          await page.evaluate(() => document.fonts.ready);
          assert.ok(await page.evaluate(() => document.fonts.check('16px "DM Sans"') && document.fonts.check('16px "Space Grotesk"')));
          assert.equal(await page.locator('.qualitymax-brand img:visible').count(), 2);
          // decode() can wait forever on a lazy image outside the viewport.
          // Exercise the product's actual loading behavior before decoding.
          for (const img of await page.locator('img:visible').all()) {
            await img.scrollIntoViewIfNeeded();
            await page.waitForFunction(el => el.complete, await img.elementHandle());
            await img.evaluate(el => el.decode());
          }
          await page.evaluate(() => window.scrollTo({top: 0, behavior: 'instant'}));
        }
        await page.setViewportSize({ width: 1440, height: 1000 });
        await page.screenshot({ path: resolve(root, `.context/9lives-${name}-${selected}.png`) });
        await page.setViewportSize({ width: 390, height: 844 });
        await page.screenshot({ path: resolve(root, `.context/9lives-${name}-${selected}-mobile.png`), fullPage: true });
      }
      assert.equal(await page.locator('.passing-results').isVisible(), true);
      await page.locator('label[for="defect-build"]').click();
      assert.equal(await page.locator('.broken-results').isVisible(), true);
      assert.equal(await page.locator('.passing-results').isVisible(), false);
      assert.match(await page.locator('.broken-results').innerText(), /Sent \$999/);
      await page.locator('label[for="healthy-build"]').click();
      assert.equal(await page.locator('.passing-results').isVisible(), true);
      const recordings = page.locator('video');
      assert.equal(await recordings.count(), name === 'home' ? 3 : 2);
      if (name === 'home') {
        const android = page.locator('#android-demo video');
        assert.equal(await android.count(), 1);
        assert.equal(await android.getAttribute('preload'), 'none');
      }
      for (const recording of await recordings.all()) {
        await recording.evaluate(async video => {
          const image = new Image();
          image.src = video.poster;
          await image.decode();
          video.muted = true;
          await video.play();
        });
        await page.waitForFunction(video => video.currentTime > 0 && video.videoWidth > 0, await recording.elementHandle());
        await recording.evaluate(video => video.pause());
      }
      assert.equal(await page.getByRole('link', { name: 'Connect your agent' }).getAttribute('href'), 'https://docs.9lives.run/docs/agent-setup');
      await page.getByRole('link', { name: /Run your first test/i }).click();
      assert.equal(new URL(page.url()).hash, '#start');
      const command = 'curl -fsSL https://9lives.run/install.sh | sh';
      await page.getByRole('button', { name: `Copy ${command}`, exact: true }).click();
      await page.getByRole('button', { name: `Copy ${command}`, exact: true }).getByText('Copied', { exact: true }).waitFor();
      assert.equal(await page.evaluate(() => navigator.clipboard.readText()), command);
      for (const chapter of ['locator', 'coverage', 'flow', 'live', 'proof']) {
        const link = page.locator(`.story-card[href$="demo.html#${chapter}"]`);
        await link.click();
        assert.equal(await page.locator(`#journey-${chapter}`).getAttribute('aria-selected'), 'true', `deep link ${chapter}`);
        await page.goBack({ waitUntil: 'networkidle' });
      }
      if (name === 'home') {
        await page.getByRole('link', { name: /Try the \$5 demo/ }).click();
        await page.waitForURL('**/transfer-demo', { waitUntil: 'networkidle' });
        const tickets = page.getByRole('article');
        assert.deepEqual(await tickets.locator('strong').allTextContents(), ['Sent $6', 'Sent $6 to Ada', 'Sent $999']);
        assert.equal(await tickets.getByText('Pass', { exact: true }).count(), 3);
        await page.getByRole('button', { name: /Check the amount/ }).click();
        assert.equal(await tickets.getByText('Fail', { exact: true }).count(), 3);
        await page.getByRole('button', { name: 'Original' }).click();
        assert.equal(await tickets.getByText('Pass', { exact: true }).count(), 3);
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
        await page.goBack({ waitUntil: 'networkidle' });

        // Homepage navigation runs without a deployed leaderboard store.
        await page.route('**/api/hunt-board', route => route.fulfill({json:{winners:[]}}));
        await page.getByRole('link', { name: 'Play The Great Little Hunt' }).click();
        await page.waitForURL('**/hunt.html');
        await page.getByRole('button', { name: 'Join the hunt' }).waitFor();
        assert.ok(await page.getByLabel('Player name').isVisible());
      }
      assert.equal(errors, 0, `${name} errors`);
      await context.close();
      const blocked = await browser.newContext({ colorScheme: 'dark' });
      await blocked.addInitScript(() => Object.defineProperty(window, 'localStorage', { get() { throw new DOMException('Blocked', 'SecurityError'); } }));
      const privatePage = await blocked.newPage();
      await privatePage.goto(url, { waitUntil: 'networkidle' });
      await privatePage.getByRole('button', { name: 'Dark theme', exact: true }).click();
      await privatePage.emulateMedia({ colorScheme: 'light' });
      await privatePage.emulateMedia({ colorScheme: 'dark' });
      assert.equal(await privatePage.locator('html').getAttribute('data-theme'), 'light', 'Explicit blocked-storage choice wins');
      await blocked.close();
    }
    for (const parentOrigin of ['https://qualitymax.io', 'https://www.qualitymax.io', 'https://unrelated.example']) {
      const context = await browser.newContext();
      await context.route('**/*', async route => {
        const url = new URL(route.request().url());
        if (url.origin === parentOrigin) return route.fulfill({ contentType: 'text/html', headers: { 'content-security-policy': "default-src 'self'; frame-src https://9lives.run" }, body: '<iframe title="9lives" src="https://9lives.run/demo.html#proof"></iframe>' });
        if (url.origin === 'https://9lives.run') return route.fulfill({ contentType: 'text/html', headers: { 'content-security-policy': policy('/demo.html') }, body: readFileSync(resolve(root, 'website/public/demo.html'), 'utf8') });
        return route.abort();
      });
      const page = await context.newPage();
      await page.goto(parentOrigin);
      if (parentOrigin.includes('qualitymax.io')) {
        const tab = page.frameLocator('iframe').locator('#journey-proof');
        await tab.waitFor();
        assert.equal(await tab.getAttribute('aria-selected'), 'true');
      } else {
        await page.waitForTimeout(300);
        assert.equal(await page.frameLocator('iframe').locator('#journey-proof').count(), 0, 'Unrelated origins cannot embed');
      }
      await context.close();
    }
    const page = await browser.newPage({ viewport: { width: 1200, height: 630 } });
    await page.goto('file://' + resolve(root, 'website/public/og.svg'));
    await page.screenshot({ path: resolve(root, 'website/public/og.png') });
    console.log('PASS: 20 responsive views, both pages/themes/fonts/logos, theme persistence and blocked storage, clipboard, game banner, all five chapter deep links, two approved embed origins and one rejected origin.');
  } finally { await browser.close(); await new Promise(done => server.close(done)); }
})().catch(error => { console.error(error); process.exitCode = 1; });
