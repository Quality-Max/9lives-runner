import { expect, test } from '@playwright/test';

test('a seeded shopper signs in', async ({ page }) => {
  await page.goto(process.env.BASE_URL!);
  await page.getByLabel('Name').fill('robin');
  await page.getByLabel('Password').fill(process.env.SHOPPER_PASSWORD!);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { name: 'Welcome, robin' })).toBeVisible();
});
