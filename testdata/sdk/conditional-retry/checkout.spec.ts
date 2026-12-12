import {test, expect} from '@9l/playwright';

test('a temporary outage recovers on retry', async ({page}, info) => {
  const status = info.retry === 0 ? 'Offline' : 'Ready';
  await page.setContent(`<p hidden>Old status</p><p>${status}</p>`);
  await expect(page.locator('p'), 'temporary outage').toHaveText('Ready', {timeout: 500});
});

test('a rejected order stays failed', async ({page}) => {
  await page.setContent('<p role="status">Order rejected</p>');
  await expect(page.getByRole('status')).toHaveText('Order confirmed', {timeout: 500});
});
