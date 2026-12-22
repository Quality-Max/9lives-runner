import { runInNewContext } from 'node:vm';
import { expect, it } from 'vitest';
import { christmasBootstrap } from './theme-bootstrap';

it.each([
  [new Date(2026, 10, 30, 23, 59), undefined],
  [new Date(2026, 11, 1), 'true'],
  [new Date(2026, 11, 31, 23, 59), 'true'],
  [new Date(2027, 0, 1), undefined],
])('selects the Christmas homepage by local date at %s', (date, expected) => {
  const dataset: Record<string, string> = {};
  runInNewContext(christmasBootstrap, {
    document: { documentElement: { dataset } },
    Date: class extends Date { constructor() { super(date.getTime()); } },
  });
  expect(dataset.christmas).toBe(expected);
});
