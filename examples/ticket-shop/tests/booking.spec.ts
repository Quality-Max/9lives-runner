import {test, expect, type APIRequestContext} from '@playwright/test';
import {openShop} from '../shop';

// Each Playwright worker runs one test at a time. Give every test an empty store.
let url: string;
let closeShop: (() => Promise<void>) | undefined;
test.beforeEach(async () => {
  const shop = await openShop(process.env.SHOP_FAULT);
  url = shop.url;
  closeShop = shop.close;
});
test.afterEach(async () => {
  await closeShop?.();
  closeShop = undefined;
});

async function savedOrders(request: APIRequestContext) {
  const response = await request.get(url + '/orders');
  expect(response.status()).toBe(200);
  return response.json();
}

test('discount applies to the saved total', async ({page, request}) => {
  await page.goto(url);
  await page.getByLabel('Discount code').fill('SAVE5');
  await page.getByRole('button', {name: 'Book seat'}).click();
  await expect(page.getByRole('status')).toHaveText('Booking #1 confirmed for $20.00');
  expect(await savedOrders(request)).toEqual([{number: 1, totalCents: 2000}]);
});

test('retry after a lost response keeps the original booking', async ({page, request}) => {
  await page.goto(url);
  // Let the server commit. Drop only the first response on the way back.
  await page.route('**/orders?*', async route => {
    const response = await route.fetch();
    await response.dispose();
    await route.abort('failed');
  }, {times: 1});
  await page.getByRole('button', {name: 'Book seat'}).click();
  await expect(page.getByRole('status')).toHaveText('No confirmation. Try again.');
  const original = [{number: 1, totalCents: 2500}];
  expect(await savedOrders(request)).toEqual(original);

  await page.getByRole('button', {name: 'Retry booking'}).click();
  await expect(page.getByRole('status')).toHaveText('Booking #1 confirmed for $25.00');
  expect(await savedOrders(request)).toEqual(original);
});

test('two buyers compete for the last seat', async ({page, browser, request}) => {
  const other = await browser.newPage();
  try {
    await Promise.all([page.goto(url), other.goto(url)]);
    const results = await Promise.all([page, other].map(async buyer => {
      await buyer.getByRole('button', {name: 'Book seat'}).click();
      const confirmation = buyer.getByRole('status');
      await expect(confirmation).toHaveText(/confirmed|Sold out/);
      return confirmation.innerText();
    }));
    expect(results.sort()).toEqual(['Booking #1 confirmed for $25.00', 'Sold out']);
    expect(await savedOrders(request)).toEqual([{number: 1, totalCents: 2500}]);
  } finally {
    await other.close();
  }
});
