import { summary } from './summary';

// Display values are recomputed from both public CSVs in research.test.tsx.
export const scheduled = 100;
export const matched = summary.matched;
export const wins = summary.counts.sdk;
export const results = [
  { tool: '9lives', passed: 97, started: 98, median: 8.1106, p90: 11.2225, first: 9.9924, later: 7.3942, suite: 60.7705 },
  { tool: 'Appium + WebdriverIO', passed: 100, started: 100, median: 12.732, p90: 16.1718, first: 15.5791, later: 12.2317, suite: 92.5925 },
] as const;
export const confirmation = { passed: 100, median: 6.6434, p90: 8.9503, suite: 51.09 };
export const saved = (100 * (1 - results[0].median / results[1].median)).toFixed(1);
