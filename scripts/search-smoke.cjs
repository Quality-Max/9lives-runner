// Exercise the deployed HTML contract without hydration or a search-engine account.
const assert = require('node:assert/strict');

module.exports = async function checkSearchPages(browser, base) {
  const { origin, docsOrigin, sitemapUrls } = await import('../website/scripts/indexnow.mjs');
  const context = await browser.newContext({ javaScriptEnabled: false, viewport: { width: 375, height: 812 } });
  try {
    const page = await context.newPage();
    const local = path => new URL(base).origin + path;
    const urls = [
      ...sitemapUrls(await (await context.request.get(local('/sitemap.xml'))).text()),
      ...sitemapUrls(await (await context.request.get(local('/docs-sitemap.xml'))).text(), docsOrigin),
    ];
    // The local build serves both hosts. Only the docs overview has a different local path.
    const route = url => url === docsOrigin + '/' ? '/docs' : new URL(url).pathname;
    if (['localhost', '127.0.0.1'].includes(new URL(base).hostname)) {
      // Exercise the production host rules on the local Next server without leaving CI.
      for (const site of [origin, docsOrigin]) {
        const headers = { Host: new URL(site).host };
        const fetchPath = path => context.request.get(local(path), { headers, maxRedirects: 0 });
        const robots = await fetchPath('/robots.txt');
        assert.ok((await robots.text()).includes('Sitemap: ' + site + '/sitemap.xml'));
        const listed = sitemapUrls(await (await fetchPath('/sitemap.xml')).text(), site);
        assert.deepEqual(listed, urls.filter(url => new URL(url).origin === site));
        if (site === docsOrigin) {
          const home = await fetchPath('/');
          assert.equal(home.status(), 200);
          assert.match(await home.text(), /<h1[^>]*>9lives documentation<\/h1>/);
        } else {
          for (const url of urls.filter(url => new URL(url).origin === docsOrigin)) {
            const redirect = await fetchPath(route(url) + '?ref=guide');
            assert.equal(redirect.status(), 301, url);
            assert.equal(redirect.headers().location, url + '?ref=guide');
          }
        }
      }
    }
    const llms = await (await context.request.get(local('/llms.txt'))).text();
    const titles = new Set();
    const guides = new Set();
    const linked = new Set();
    const articles = new Set();
    const navigation = new Set();
    for (const url of urls) {
      const path = route(url);
      const response = await page.goto(local(path), { waitUntil: 'load' });
      assert.equal(response.status(), 200, path);
      assert.equal(response.url(), local(path), path);
      const attribute = (selector, key = 'content') => page.locator(selector).getAttribute(key, { timeout: 2000 });
      assert.equal(new URL(await attribute('link[rel="canonical"]', 'href')).href, url);
      assert.equal(new URL(await attribute('meta[property="og:url"]')).href, url);
      const image = new URL(await attribute('meta[property="og:image"]'));
      assert.equal(image.origin, origin);
      const preview = await context.request.head(local(image.pathname));
      assert.equal(preview.status(), 200, image.pathname);
      assert.match(preview.headers()['content-type'], /^image\//);
      assert.ok(await attribute('meta[name="description"]'), path);
      assert.ok(await attribute('meta[name="twitter:card"]'), path);
      assert.equal(await page.locator('h1').count(), 1, path);
      const title = await page.title();
      assert.ok(title && !titles.has(title), path);
      titles.add(title);
      const data = await page.locator('script[type="application/ld+json"]').allTextContents();
      assert.ok(data.length, path);
      for (const text of data) {
        const record = JSON.parse(text);
        assert.equal(record['@context'], 'https://schema.org');
        for (const item of record['@graph'] || []) {
          if (item['@type'] === 'VideoObject') {
            assert.match(item.uploadDate, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]\d{2}:\d{2})$/);
            assert.ok(Number.isFinite(Date.parse(item.uploadDate)));
          }
        }
        assert.ok((record['@graph'] || [record]).some(item => item['@type'] && item.url === url), path);
      }
      if (path === '/') {
        for (const link of await page.locator('nav[aria-label="9lives guides"] a').all()) {
          const href = await link.getAttribute('href');
          const target = new URL(href, origin).href;
          assert.ok(urls.includes(target), target);
          linked.add(route(target));
        }
      }
      if (path === '/examples') {
        const article = page.getByRole('article');
        const setup = await article.getByRole('link', { name: 'Set up the ticket shop' }).getAttribute('href');
        assert.equal(setup, docsOrigin + '/docs/ticket-shop');
        assert.ok(urls.includes(setup));
        assert.match(await article.innerText(), /npm run test:faults/);
        for (const [label, file] of [
          ['GitHub Actions', '.github/workflows/ticket-shop.yml'],
          ['GitLab CI job', 'examples/ticket-shop/.gitlab-ci.yml'],
          ['VS Code tasks', 'examples/ticket-shop/.vscode/tasks.json'],
        ]) {
          const link = article.getByRole('link', { name: label, exact: true });
          assert.equal(await link.getAttribute('href'), 'https://github.com/Quality-Max/9lives-runner/blob/main/' + file);
        }
      }
      if (path === '/docs') {
        for (const link of await page.locator('#docs-menu details a').all()) {
          const target = new URL(await link.getAttribute('href'), docsOrigin).href;
          assert.ok(urls.includes(target), target);
          navigation.add(route(target));
        }
      }
      if (await page.locator('main.docs-main').count()) {
        articles.add(path);
        const source = await attribute('.docs-support a[href^="/docs-source/"]', 'href');
        const markdown = await context.request.get(local(source));
        assert.equal(markdown.status(), 200, source);
        assert.match(await markdown.text(), /^# /, source);
      }
      if (await page.locator('main.guide, main.docs-main').count()) {
        if (linked.has(path) || !path.startsWith('/docs/')) {
          guides.add(path);
          assert.ok(llms.includes('(' + url + ')'), path);
        }
        assert.equal(new URL(await attribute('nav a[aria-current="page"]', 'href'), url).href, url);
        assert.ok(await page.locator('article p').count() > 1, path);
        await page.evaluate(() => document.fonts.ready);
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), path);
      }
    }
    assert.ok(navigation.has('/docs/native-ios') && navigation.has('/docs/native-android'));
    assert.deepEqual(articles, navigation, 'Every documentation page must appear in navigation and the sitemap');
    assert.ok(guides.has('/examples'));
    assert.ok(guides.has('/docs/quickstart') && guides.has('/playwright-mobile-testing'));
    assert.deepEqual(guides, linked, 'Footer guides and sitemap must agree');
    console.log('PASS:', urls.length, 'canonical pages with HTML metadata, JSON-LD and social images');
  } finally { await context.close(); }
};
