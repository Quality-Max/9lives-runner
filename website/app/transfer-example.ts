export const lines = [
  "await app.getByTestId('amount').fill('5', {timeoutMs: 60_000});",
  "await app.getByTestId('send').tap({timeoutMs: 15_000});",
  "await app.getByTestId('receipt').toBeVisible(10_000);",
  "await app.getByTestId('receipt').toHaveText(expected, 15_000, {poll: false});",
];
export const results = [
  { name: 'Chromium', target: 'web:finance', expected: 'Sent $5', actual: 'Sent $6' },
  { name: 'Android', target: 'android:finance', expected: 'Sent $5 to Ada', actual: 'Sent $6 to Ada' },
  { name: 'iOS Simulator', target: 'ios:finance', expected: 'Sent $5', actual: 'Sent $999' },
] as const;
