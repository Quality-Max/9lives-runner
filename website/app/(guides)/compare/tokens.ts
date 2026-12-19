import { docsUrl } from '../../discovery';

// Estimated tokens (9l-est/1), one run each on 2026-12-18. The comparison test
// checks every number against docs/benchmarks/2026-12-18/token-study.json.
export const guide = docsUrl('/docs/meter');
export const study = guide + '#one-measured-study';

type Count = { written: number, read: number };
type Session = Count & { calls: number, context: number };

export const tokens = {
  run: {
    nine: { written: 30, read: 71 }, maestro: { written: 16, read: 89 },
    wdio: { written: 8, read: 261 }, wdioDefaultLog: { written: 8, read: 3397 },
  },
  defect: {
    nine: { written: 34, read: 161 }, maestro: { written: 16, read: 217 }, wdio: { written: 8, read: 528 },
  },
  mcpRun: {
    nine: { calls: 1, written: 25, read: 46, context: 2635 },
    maestro: { calls: 2, written: 28, read: 419, context: 2883 },
    appium: { calls: 12, written: 385, read: 511, context: 9961 },
  },
  screen: {
    nine: { written: 28, read: 370 }, maestro: { written: 14, read: 1883 },
    appiumLocators: { written: 4, read: 1508 }, appiumSource: { written: 8, read: 3964 },
  },
} as const satisfies Record<string, Record<string, Count | Session>>;

export const count = (value: number) => value.toLocaleString('en-US');
