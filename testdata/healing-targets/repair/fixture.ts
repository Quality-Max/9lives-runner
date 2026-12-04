import type { Page, TestInfo } from '@playwright/test';

type Layout = 'single' | 'forms' | 'entries' | 'reordered-entries';

// The app derives identity from the clicked control's owner. Its audit request
// carries no expectation or test verdict.
export async function installRepairApp(page: Page, layout: Layout, info: TestInfo) {
  const ids = layout === 'single' ? ['record-a']
    : layout === 'reordered-entries' ? ['record-b', 'record-a'] : ['record-a', 'record-b'];
  const action = layout === 'forms' ? 'saved' : layout === 'single' ? 'published' : 'editor-opened';
  const label = layout === 'forms' ? 'Save' : layout === 'single' ? 'Publish' : 'Edit';
  const events: { action: string; recordId: string }[] = [];
  const controls = ids.map(id => {
    const button = `<button type="button" data-testid="${id}"><span>${label}</span></button>`;
    return layout === 'forms'
      ? `<form data-record-id="${id}" aria-label="${id}">${button}</form>`
      : `<li data-record-id="${id}">Entry ${button}</li>`;
  }).join('');
  await page.route('**/*', route => route.abort());
  await page.route('http://repair.test/', route => route.fulfill({
    contentType: 'text/html',
    body: `
      ${layout === 'forms' ? controls : `<ul>${controls}</ul>`}
      <output data-testid="result" hidden></output>
      <script>
        for (const button of document.querySelectorAll('button')) button.onclick = async () => {
          const recordId = button.closest('[data-record-id]').dataset.recordId;
          await fetch('/action', {method: 'POST', body: recordId});
          const result = document.querySelector('output');
          result.textContent = recordId;
          result.hidden = false;
        };
      </script>`,
  }));
  await page.route('http://repair.test/action', async route => {
    const recordId = route.request().postData() || '';
    if (route.request().method() !== 'POST' || !ids.includes(recordId)) throw new Error('Invalid synthetic action');
    events.push({ action, recordId });
    await route.fulfill({ status: 204 });
  });
  await page.goto('http://repair.test/');
  const initialRecordIds = await page.locator('[data-record-id]').evaluateAll(owners =>
    owners.map(owner => owner.getAttribute('data-record-id')));
  const namedButtons = await page.getByRole('button', { name: label, exact: true }).count();
  const nestedSpans = await page.locator('button > span').count();
  return async () => {
    await info.attach('repair-observation', {
      contentType: 'application/json',
      body: JSON.stringify({ initialRecordIds, namedButtons, nestedSpans, events }),
    });
  };
}
