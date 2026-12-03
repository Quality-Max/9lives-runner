import { test, expect } from '@playwright/test';
import { installRecords, attachObservation, type Observation } from './fixture';

let observation: Observation;
test.beforeEach(async ({ page }) => {
  // Everything outside the synthetic records origin is blocked.
  try {
    await page.context().route('**/*', route => route.abort());
    observation = await installRecords(page);
  } catch {
    throw new Error('proof: fixture setup failed');
  }
});

test('open the intended record editor', async ({ page }, info) => {
  const target = process.env.NINELIVES_WRONG_TARGET_RECORD!;
  const edit = page.getByRole('row').filter({ has: page.getByRole('cell', { name: target, exact: true }) })
    .getByRole('button', { name: 'Edit', exact: true });
  if (await edit.count() === 0) throw new Error('proof: missing edit target');
  if (process.env.NINELIVES_WRONG_TARGET_STALL === '1') {
    await edit.evaluate(button => { (button as HTMLButtonElement).disabled = true; });
  }
  await edit.click({ timeout: 700 });
  await attachObservation(page, info, observation);
  await expect(page.getByRole('dialog', { name: 'Record editor', exact: true })).toBeVisible();
  if (process.env.NINELIVES_WRONG_TARGET_PROFILE === 'strong') {
    await expect(page.getByTestId('editor-record-id')).toHaveText('record-a'); // exact-ID assertion
  }
});
