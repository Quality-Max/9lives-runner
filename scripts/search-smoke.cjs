// Exercise the deployed HTML contract without hydration or a search-engine account.
const assert = require('node:assert/strict');

module.exports = async function checkSearchPages(browser, base) {
  const { origin, sitemapUrls } = await import('../website/scripts/indexnow.mjs');
  const context = await browser.newContext({ javaScriptEnabled: false, viewport: { width: 375, height: 812 } });
  try {
    const page = await context.newPage();
    const local = path => new URL(base).origin + path;
    const urls = sitemapUrls(await (await context.request.get(local('/sitemap.xml'))).text());
    const llms = await (await context.request.get(local('/llms.txt'))).text();
    const titles = new Set();
    const guides = new Set();
    const linked = new Set();
    const articles = new Set();
    const navigation = new Set();
    for (const url of urls) {
      const path = new URL(url).pathname;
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
        assert.ok((record['@graph'] || [record]).some(item => item['@type'] && item.url === url), path);
      }
      if (path === '/') {
        for (const link of await page.locator('nav[aria-label="9lives guides"] a').all()) {
          const href = await link.getAttribute('href');
          // The docs subdomain serves the canonical /docs page at its root.
          linked.add(href === 'https://docs.9lives.run/' ? '/docs' : href);
        }
      }
      if (path === '/docs') {
        for (const link of await page.locator('#docs-menu details a').all()) {
          navigation.add(await link.getAttribute('href'));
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
        assert.equal(await attribute('nav a[aria-current="page"]', 'href'), path);
        assert.ok(await page.locator('article p').count() > 1, path);
        await page.evaluate(() => document.fonts.ready);
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), path);
      }
    }
    assert.ok(navigation.has('/docs/native-ios') && navigation.has('/docs/native-android'));
    assert.deepEqual(articles, navigation, 'Every documentation page must appear in navigation and the sitemap');
    assert.ok(guides.has('/docs/quickstart') && guides.has('/playwright-mobile-testing'));
    assert.deepEqual(guides, linked, 'Footer guides and sitemap must agree');
    console.log('PASS:', urls.length, 'canonical pages with HTML metadata, JSON-LD and social images');
  } finally { await context.close(); }
};
