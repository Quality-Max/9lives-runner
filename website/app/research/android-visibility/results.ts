import { summarize } from '../android-stability/summary';
import { blocks } from './blocks';

export const comparison = summarize(blocks);
export const scheduled = blocks.length * 4;
export const matched = comparison.matched;
export const wins = comparison.counts.sdk;

// The study test independently recomputes these values from the public CSVs.
export const results = [
  { tool: '9lives', passed: 100, median: 6.53025, p90: 9.1054, first: 8.291, later: 6.0579, suite: 51.196 },
  { tool: 'Appium + WebdriverIO', passed: 100, median: 11.9869, p90: 14.9552, first: 14.6895, later: 11.7184, suite: 82.09 },
] as const;
export const saved = (100 * (1 - results[0].median / results[1].median)).toFixed(1);
export const ready = [
  { build: 'Before', median: 82.9594165, p90: 163.247167 },
  { build: 'After', median: 41.397854, p90: 103.162125 },
] as const;
