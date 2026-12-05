import {expect, test} from '@9l/playwright';

test('applies the origin policy to Chromium redirect hops', async ({page}) => {
  const main = process.env.ORIGIN_FIXTURE_MAIN!;
  const blocked = process.env.ORIGIN_FIXTURE_BLOCK === 'yes';

  await page.goto(main + '/same-origin-redirect');
  await expect(page.locator('body')).toHaveText('fixture');
  await expect(page).toHaveURL(main + '/redirect-same-landing');

  const post = page.evaluate(async () => {
    const response = await fetch('/post-redirect', {method: 'POST', body: 'synthetic-body'});
    return {redirected: response.redirected, text: await response.text()};
  });
  const navigate = () => page.goto(main + '/redirect');
  if (blocked) {
    await expect(post).rejects.toThrow();
    await expect(page.goto(main + '/redirect-chain')).rejects.toThrow();
    await expect(page.goto(main + '/https-redirect')).rejects.toThrow();
  } else {
    await expect(post).resolves.toEqual({redirected: true, text: 'POST synthetic-body'});
    const response = await navigate();
    expect(response?.request().redirectedFrom()?.url()).toBe(main + '/redirect');
    await expect(page.locator('body')).toHaveText('fixture');
  }
});
