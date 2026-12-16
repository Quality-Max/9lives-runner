import { repository } from './discovery';
import evidence from './transfer-demo/runs.json';

export const fullSpec = repository + '/blob/' + evidence.commit + '/demo/transfer/transfer.spec.ts#L41-L54';

// Display shorthand only. The recorded test sets timeouts and disables polling for the text check.
export const lines = [
  "await amount.fill('5');",
  "await send.tap();",
  "await receipt.toBeVisible();",
  "await receipt.toHaveText('Sent $5');",
];

export const results = [
  { name: 'Chromium', target: 'web:finance', expected: 'Sent $5', actual: 'Sent $6' },
  { name: 'Android', target: 'android:finance', expected: 'Sent $5 to Ada', actual: 'Sent $6 to Ada' },
  { name: 'iOS Simulator', target: 'ios:finance', expected: 'Sent $5', actual: 'Sent $999' },
] as const;
