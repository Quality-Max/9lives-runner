const assert = require('node:assert/strict');

module.exports = async function checkDocs(browser, base) {
  const context = await browser.newContext({ colorScheme: 'dark', permissions: ['clipboard-read', 'clipboard-write'] });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  page.setDefaultTimeout(10000);
  try {
    await page.goto(new URL('/docs', base).href, { waitUntil: 'networkidle' });
    const button = name => page.getByRole('button', { name, exact: true });
    const result = page.locator('.receipt-detail');
    for (const [platform, expected, actual] of [
      ['iOS Simulator', 'Sent $5', 'Sent $999'],
      ['Android', 'Sent $5 to Ada', 'Sent $6 to Ada'],
      ['Chromium', 'Sent $5', 'Sent $6'],
    ]) {
      await button(platform).click();
      await button('Defect').click();
      assert.match(await result.innerText(), /Failed\s+assert-text/);
      assert.ok((await result.innerText()).includes('Received ' + actual));
      await button('Healthy').click();
      assert.match(await result.innerText(), /Passed\s+Amount matches/);
      assert.ok((await result.innerText()).includes('Received ' + expected));
    }
    await page.keyboard.press('Control+k');
    const input = page.getByRole('searchbox');
    await input.fill('ticket shop');
    await page.locator('.docs-hits a[href="/docs/ticket-shop"]').first().waitFor();
    await input.fill('device reuse');
    await input.press('Escape');
    await page.getByRole('dialog', { name: 'Search documentation' }).waitFor({ state: 'hidden' });
    await button('Search documentation').click();
    await input.fill('XCTest');
    await page.locator('.docs-hits a').first().waitFor();
    assert.equal(await page.locator('.docs-hits a').first().getAttribute('href'), '/docs/native-ios');
    await input.press('Enter');
    await page.waitForURL('**/docs/native-ios', { waitUntil: 'networkidle' });
    await button('Copy').first().click();
    assert.match(await page.evaluate(() => navigator.clipboard.readText()), /9l driver install ios/);
    await button('Dark theme').click();
    await page.setViewportSize({ width: 375, height: 812 });
    await page.getByLabel('Documentation menu', {exact: true}).click();
    await page.getByRole('link', { name: 'Android emulator', exact: true }).click();
    await page.waitForURL('**/docs/native-android', { waitUntil: 'networkidle' });
    assert.equal(await page.locator('html').getAttribute('data-theme'), 'light');
    assert.match(await page.locator('article').innerText(), /9l driver install android/);
    assert.deepEqual(errors, []);
    console.log('PASS: recorded builds, search, guide links, copy, theme and mobile navigation');
  } finally { await context.close(); }
};
