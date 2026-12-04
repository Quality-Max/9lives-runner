import {expect, test} from '@9l/playwright';

test('checks response status and body after browser routing', async ({page}) => {
  await page.goto(process.env.ORIGIN_FIXTURE_MAIN!);
  const result = await page.evaluate(async () => {
    const response = await fetch('/proof-endpoint');
    return {status: response.status, text: await response.text()};
  });
  expect(result.status).toBe(200);
  expect(JSON.parse(result.text)).toEqual({ok: true});
});
