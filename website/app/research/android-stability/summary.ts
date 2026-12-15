import { blocks as recorded, type Block, type Outcome } from './blocks';

// One source for the explorer cells, its key and the page totals.
export type Verdict = 'sdk' | 'wdio' | 'tie' | 'excluded';

const timed = (values: Outcome[]) => values.every(value => typeof value === 'number' && Number.isFinite(value) && value > 0);

// The CSV records 0.0001 s. Compare and add whole ticks so float error cannot split a tie.
const TICKS = 10_000;
const ticks = (seconds: number) => Math.round(seconds * TICKS);

// A failure on either side removes all four pairs of the block from timing.
type TimedBlock = Omit<Block, 'sdk' | 'wdio'> & { sdk: number[], wdio: number[] };
export const eligible = (block: Block): block is TimedBlock =>
  block.sdk.length === 4 && block.wdio.length === 4 && timed(block.sdk) && timed(block.wdio);

export function verdicts(block: Block): Verdict[] {
  if (!eligible(block)) return Array<Verdict>(4).fill('excluded');
  const wdio = block.wdio.map(ticks);
  return block.sdk.map(ticks).map((sdk, i) => sdk < wdio[i] ? 'sdk' : sdk > wdio[i] ? 'wdio' : 'tie');
}

// Median of tick gaps in seconds, or null when no block is eligible for timing.
function median(values: number[]) {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  return (sorted[Math.floor((sorted.length - 1) / 2)] + sorted[Math.floor(sorted.length / 2)]) / 2 / TICKS;
}

const total = (values: number[]) => values.reduce((sum, value) => sum + ticks(value), 0);

export function summarize(blocks: Block[]) {
  const counts: Record<Verdict, number> = { sdk: 0, wdio: 0, tie: 0, excluded: 0 };
  for (const block of blocks) for (const verdict of verdicts(block)) counts[verdict]++;
  const timedBlocks = blocks.filter(eligible);
  // Appium minus 9lives flow time, within each pair and over each block's four in-app journeys.
  const pairGaps = timedBlocks.flatMap(block => block.wdio.map((wdio, i) => ticks(wdio) - ticks(block.sdk[i])));
  const blockGaps = timedBlocks.map(block => total(block.wdio) - total(block.sdk));
  const scenario = (name: string) => blocks.reduce((sum, block) => sum + [...block.order].filter(s => s === name).length, 0);
  return {
    counts,
    starts: blocks.length,
    perScenario: { A: scenario('A'), B: scenario('B') },
    matched: pairGaps.length,
    timedBlocks: timedBlocks.length,
    pairGap: median(pairGaps),
    blockGap: median(blockGaps),
    blockWins: blockGaps.filter(gap => gap > 0).length,
  };
}

export const summary = summarize(recorded);
