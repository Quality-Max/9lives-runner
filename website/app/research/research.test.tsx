// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import AndroidStability from './android-stability/page';
import Cedar from './cedar-v2/page';
import AndroidGpu from './android-gpu/page';
import AndroidVisibility from './android-visibility/page';
import { blocks as visibilityBlocks } from './android-visibility/blocks';
import * as latest from './android-visibility/results';
import { blocks, type Block } from './android-stability/blocks';
import { Explorer } from './android-stability/explorer';
import { summarize, summary } from './android-stability/summary';
import { results as paired, confirmation, scheduled as planned, matched, wins as faster, saved } from './android-stability/results';
import Research from './page';
import AndroidComparison from './react-native-typescript/page';
import { results, scheduled, pairs, wins } from './react-native-typescript/results';
import { timings, transfer, nativeTS, stability, visibility, androidGpu, cedar } from './studies';
import FlutterTimings from './flutter-driver-timings/page';
import { comparisons } from './flutter-driver-timings/timings';
import TransferDefect from './transfer-defect/page';

afterEach(cleanup);

function data(file: string) {
  // The study exports use plain, comma-free fields.
  return readFileSync('public/research/' + file + '.csv', 'utf8').trim().split(/\r?\n/).slice(1).map(line => line.split(','));
}

it('links to all case studies from the index and sitemap', () => {
  render(<Research />);
  for (const study of [timings, transfer, nativeTS, stability, visibility, androidGpu, cedar]) {
    expect(screen.getByText(study.title).closest('a')?.getAttribute('href')).toBe(study.path);
    expect(readFileSync('public/sitemap.xml', 'utf8')).toContain('https://9lives.run' + study.path + '</loc>');
  }
});

it('reports totals that match the five apps and states the model limitation', () => {
  render(<Cedar />);
  const rows = within(screen.getByRole('table', { name: /Defects detected/ })).getAllByRole('row');
  expect(rows).toHaveLength(7);
  for (const column of [0, 1]) {
    const cells = rows.slice(1).map(row => within(row).getAllByRole('cell')[column].textContent);
    expect(cells.at(-1)).toBe(cells.slice(0, 5).reduce((sum, n) => sum + Number(n), 0) + '/100');
  }
  expect(screen.getByText(/did not record exact Codex builds/)).toBeTruthy();
});

it('connects agent discovery to visible setup instructions and the published evidence', () => {
  const { container } = render(<Cedar />);
  const url = 'https://9lives.run' + cedar.path;
  const index = readFileSync('public/llms.txt', 'utf8');
  expect(index).toContain('(' + url + ')');
  expect(index).toContain('(' + url + '#agent-setup)');
  for (const link of within(screen.getByRole('navigation', { name: 'Cedar v2' })).getAllByRole('link')) {
    expect(container.querySelector(link.getAttribute('href')!)?.querySelector('h2')).toBeTruthy();
  }
  const guide = within(container.querySelector<HTMLElement>('#agent-setup')!);
  const docs = readFileSync('../docs/agent-setup.md', 'utf8');
  for (const agent of ['codex', 'claude']) {
    const command = agent + ' mcp add 9lives -- 9l mcp';
    expect(docs).toContain(command);
    expect(guide.getByText(command)).toBeTruthy();
    expect(guide.getByRole('button', { name: 'Copy ' + command })).toBeTruthy();
  }
  const comparison = new URL(guide.getByRole<HTMLAnchorElement>('link', { name: /Compare Playwright JSON/ }).href);
  expect(comparison.origin).toBe('https://docs.9lives.run');
  const { pages } = JSON.parse(readFileSync('.docs/content.json', 'utf8'));
  expect(pages[comparison.pathname].ids).toContain(comparison.hash.slice(1));
  expect(guide.getByText(/without a separate prompt/)).toBeTruthy();
  expect(guide.getByText(/didn’t benchmark Claude Code/)).toBeTruthy();
  const schemas = Array.from(container.querySelectorAll('script[type="application/ld+json"]'), node => JSON.parse(node.textContent!));
  const dataset = schemas.find(item => item['@type'] === 'Dataset');
  expect(dataset.creator.name).toBe('QualityMax');
  expect(dataset.url).toBe(url);
  expect(dataset['@id']).toBe(url + '#data');
  const csv = screen.getByRole('link', { name: /Download the paired results/ });
  expect(dataset.distribution.contentUrl).toBe('https://9lives.run' + csv.getAttribute('href'));
});

it('reconstructs the paired Cedar outcomes from both layouts and the controls', () => {
  const rows = data('cedar-v2-pairs');
  expect(rows).toHaveLength(220);
  const controls = rows.filter(row => row[1] === 'control');
  expect(controls).toHaveLength(20);
  expect(controls.every(row => row[4] === '0' && row[8] === '0')).toBe(true);
  const cases = new Set(rows.map(row => row[1]));
  cases.delete('control');
  expect(cases.size).toBe(100);
  const outcomes = [0, 0, 0, 0];
  for (const id of cases) {
    const pair = rows.filter(row => row[1] === id);
    expect(pair.map(row => row[2]).sort()).toEqual(['changed', 'original']);
    expect(pair[0][0]).toBe(pair[1][0]);
    const hit = (index: number) => Number(pair.every(row => Number(row[index]) > 0));
    outcomes[hit(5) + 2 * hit(9)]++;
  }
  expect(outcomes).toEqual([3, 1, 0, 96]);
});

it('publishes the full GPU benchmark schedule and counts only matched sessions for timing', () => {
  const sessions = data('android-gpu-sessions');
  expect(sessions).toHaveLength(200);
  const journeys = data('android-gpu-journeys');
  for (const [tool, passed, incomplete, unstarted] of [['native', 400, 0, 0], ['appium', 392, 2, 6]] as const) {
    const scheduled = journeys.filter(row => row[3] === tool);
    expect(scheduled).toHaveLength(400);
    expect(scheduled.filter(row => row[10] === 'pass')).toHaveLength(passed);
    expect(scheduled.filter(row => row[9] === 'reset' && row[10] === 'incomplete')).toHaveLength(incomplete);
    expect(scheduled.filter(row => row[10] === 'not_run')).toHaveLength(unstarted);
  }
  const totals = ['native', 'appium'].map(tool => {
    const matched = sessions.filter(row => row[3] === tool && row[19] === '1');
    expect(matched).toHaveLength(98);
    return matched.reduce((sum, row) => sum + Number(row[6]), 0);
  });
  expect((100 * (1 - totals[0] / totals[1])).toFixed(1)).toBe('22.8');
  expect(androidGpu.description).toContain('22.8% less time across 98 matched pairs');
  const tokens = ['native', 'appium'].map(tool => {
    const matched = sessions.filter(row => row[3] === tool && row[19] === '1');
    const count = journeys.filter(row => row[3] === tool && row[14] === '1').length;
    return (matched.reduce((sum, row) => sum + Number(row[12]) + Number(row[13]), 0) / count).toFixed(1);
  });
  render(<AndroidGpu />);
  expect(screen.getAllByRole('link').filter(link => link.hasAttribute('download'))).toHaveLength(2);
  expect(screen.getByRole('link', { name: 'Benchmark setup and workload manifest' }).getAttribute('href'))
    .toBe('/research/android-gpu-method.md');
  expect(screen.getByText(/^The same 9lives MCP server/).textContent).toContain(
    `Compact requests and replies together averaged ${tokens[0]} tokens per matched journey with 9lives and ${tokens[1]} with Appium`);

  const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1);
  expect(rows).toHaveLength(4);
  const groups = [
    ['music', 'host', 'Mosaicast', 'Host'],
    ['music', 'swift', 'Mosaicast', 'SwiftShader'],
    ['lynx', 'host', 'QM-Lynx', 'Host'],
    ['lynx', 'swift', 'QM-Lynx', 'SwiftShader'],
  ];
  const seconds = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2, useGrouping: false });
  for (const [i, [app, gpu, name, renderer]] of groups.entries()) {
    const group = sessions.filter(row => row[0] === app && row[1] === gpu);
    const [native, appium] = ['native', 'appium'].map(tool => {
      const attempts = group.filter(row => row[3] === tool);
      expect(attempts.map(row => Number(row[2])).sort((a, b) => a - b))
        .toEqual(Array.from({ length: 25 }, (_, block) => block + 1));
      return attempts.filter(row => row[19] === '1');
    });
    expect(native.map(row => row[2]).sort()).toEqual(appium.map(row => row[2]).sort());
    const [nativeStats, appiumStats] = [native, appium].map(sample => {
      const times = sample.map(row => Number(row[6])).sort((a, b) => a - b);
      return {
        summary: `${seconds.format(median(times))} / ${seconds.format(times[Math.ceil(0.9 * times.length) - 1])}`,
        total: times.reduce((sum, time) => sum + time, 0),
      };
    });
    const saved = (100 * (1 - nativeStats.total / appiumStats.total)).toFixed(1);
    const row = within(rows[i]);
    expect(row.getByRole('rowheader').textContent).toBe(name);
    expect(row.getAllByRole('cell').map(cell => cell.textContent))
      .toEqual([renderer, String(native.length), nativeStats.summary, appiumStats.summary, saved + '%']);
  }
});

function median(values: number[]) {
  const times = [...values].sort((a,b) => a - b);
  return (times[Math.floor((times.length - 1) / 2)] + times[Math.floor(times.length / 2)]) / 2;
}

it('matches every visibility study slot and both timing distributions to the paired CSV', () => {
  const rows = data('android-visibility-paired');
  expect(rows).toHaveLength(200);
  expect(visibilityBlocks).toHaveLength(25);
  for (const [i, block] of visibilityBlocks.entries()) {
    expect(block.order).toBe(i % 2 ? 'BAAB' : 'ABBA');
    expect(block.first).toBe([0,3].includes(i % 4) ? 'sdk' : 'wdio');
    for (const tool of ['sdk', 'wdio'] as const) {
      const slots = rows.filter(r => Number(r[0]) === i + 1 && r[1] === tool);
      expect(slots.map(r => Number(r[2]))).toEqual([1,2,3,4]);
      expect(slots.map(r => r[3]).join('')).toBe(block.order);
      expect(slots.map(r => Number(r[5]))).toEqual(block[tool]);
      expect(slots.every(r => r[11] === (tool === block.first ? '1' : '2'))).toBe(true);
    }
  }
  for (const [i, stat] of latest.results.entries()) {
    const sample = rows.filter(r => r[1] === (i ? 'wdio' : 'sdk'));
    expect(sample.filter(r => r[4] === 'pass' && [10,13,14].every(k => r[k] === '1'))).toHaveLength(stat.passed);
    const times = sample.map(r => Number(r[5])).sort((a,b) => a - b);
    expect(median(times)).toBeCloseTo(stat.median, 6);
    expect(times[89]).toBe(stat.p90);
    const first = sample.filter(r => r[2] === '1');
    expect(median(first.map(r => Number(r[5])))).toBeCloseTo(stat.first, 6);
    expect(median(first.map(r => Number(r[12])))).toBeCloseTo(stat.suite, 6);
    expect(median(sample.filter(r => r[2] !== '1').map(r => Number(r[5])))).toBeCloseTo(stat.later, 6);
    expect(sample.reduce((n,r) => n + Number(r[9]), 0)).toBe(750 + (i ? 1300 : 1169));
  }
  expect(latest.comparison).toMatchObject({matched: 100, blockWins: 25, counts: {sdk: 100}, pairGap: 5.50675, blockGap: 22.5529});
  render(<AndroidVisibility />);
  expect(screen.getByText('100 of 100 pairs')).toBeTruthy();
  for (const file of ['paired','ready','transition']) {
    expect(document.querySelector('a[download][href="/research/android-visibility-' + file + '.csv"]')).toBeTruthy();
  }
});

it('separates stationary checks after warm-up from the transition pilot', () => {
  const checks = data('android-visibility-ready');
  expect(checks).toHaveLength(220);
  const pilot = data('android-visibility-transition');
  expect(pilot).toHaveLength(16);
  const waits = latest.ready.map(stat => {
    const build = stat.build.toLowerCase();
    const timed = checks.filter(r => r[0] === build && r[3] === '0').map(r => Number(r[4])).sort((a,b) => a-b);
    expect(timed).toHaveLength(100);
    expect(median(timed)).toBeCloseTo(stat.median, 7);
    expect(timed[89]).toBeCloseTo(stat.p90, 6);
    const runs = pilot.filter(r => r[0] === build);
    expect(runs.map(r => r[1]+r[2]+r[3])).toEqual(['11A','12B','13B','14A','21B','22A','23A','24B']);
    return runs.map(r => (Number(r[5]) + Number(r[7])) / 1000);
  });
  expect(waits.map(series => median(series).toFixed(2))).toEqual(['1.09', '1.19']);
  expect(waits[1].filter((value,i) => value < waits[0][i])).toHaveLength(4);
});

it('displays successful medians and pass counts from all 120 attempts, including the empty iOS group', () => {
  render(<FlutterTimings />);
  const chart = within(screen.getByRole('region', { name: 'Compare driver timings' }));
  const attempts = data('flutter');
  expect(attempts).toHaveLength(120);
  expect(comparisons).toHaveLength(12);
  for (const { os, flow, prototype, appium } of comparisons) {
    fireEvent.click(chart.getByRole('button', { name: os }));
    fireEvent.change(chart.getByRole('combobox'), { target: { value: flow } });
    for (const [prefix, result] of [['9lives', prototype], ['Appium', appium]] as const) {
      const group = attempts.filter(([platform, task, stack]) => platform === os && task === flow && stack.startsWith(prefix));
      expect(group).toHaveLength(5);
      const passed = group.filter(row => row[4] === 'passed');
      expect(result.passed).toBe(passed.length);
      expect(chart.getAllByText(passed.length + '/5 passed').length).toBeGreaterThanOrEqual(2);
      for (const [key, column, scale] of [['steps', 5, 1000], ['command', 6, 1]] as const) {
        const times = passed.map(row => Number(row[column]) / scale).sort((a, b) => a - b);
        if (!times.length) {
          expect(result[key]).toBeNull();
          expect(chart.getAllByText('No data')).toHaveLength(2);
          expect(chart.getByText(/timed out waiting/)).toBeTruthy();
        } else {
          const median = (times[Math.floor((times.length - 1) / 2)] + times[Math.floor(times.length / 2)]) / 2;
          expect(result[key]).toBeCloseTo(median, 5);
          expect(chart.getByText(result[key]!.toFixed(1) + ' s')).toBeTruthy();
        }
      }
    }
  }
  expect(chart.queryByText(/timed out waiting/)).toBeNull();
  expect(data('release-login')).toHaveLength(20);
});

it('distinguishes a receipt assertion from earlier failures and separates the diagnostic runs', () => {
  render(<TransferDefect />);
  expect(screen.getByLabelText('One TypeScript test on Android, iOS and Chromium').tagName).toBe('VIDEO');
  expect(screen.getByText(/recorded demo used extra pauses/)).toBeTruthy();
  const runs = data('transfer');
  const android = runs.filter(row => row[2] === 'Android' && row[4] === 'tagged');
  expect(android.filter(row => row[6] === 'blocked')).toHaveLength(4);
  const trace = within(screen.getByRole('region', { name: 'Three failures, one detection' }));
  const broken = android.filter(row => row[1] === 'defect');
  expect(broken).toHaveLength(3);
  broken.forEach((row, i) => {
    const item = trace.getAllByRole('listitem')[i];
    expect(item.textContent).toContain(row[7] + ' ' + row[8]);
    expect(item.textContent).toContain(row[10] === 'assertion_failed' ? 'Detected' : 'Blocked');
  });
  const diagnostic = runs.filter(row => row[4] === 'two_pauses');
  for (const [build, expected] of [['healthy', 'Passed'], ['defect', 'Detected']]) {
    expect(diagnostic.filter(row => row[1] === build).map(row => row[6])).toEqual([expected, expected]);
  }
  expect(screen.getByRole('link', {name: /14 transfer runs/}).getAttribute('href')).toBe('/research/transfer.csv');
});

it('reconstructs the paired Android timings and all completion counts from the CSV', () => {
  render(<AndroidComparison />);
  const rows = data('react-native-typescript');
  expect(rows).toHaveLength(2 * scheduled);
  const median = (a: number[]) => {
    const sorted = a.sort((a,b) => a-b);
    return (sorted[Math.floor((a.length-1)/2)] + sorted[Math.floor(a.length/2)]) / 2;
  };
  const complete = [1,2,3,4].filter(b => {
    const block = rows.filter(r => Number(r[0]) === b);
    expect(block).toHaveLength(8);
    return block.every(r => r[4] === 'pass' && r[10] === '1' && r[13] === '1');
  });
  for (const r of rows) expect(r[14] === '1').toBe(complete.includes(Number(r[0])));
  for (const [index,tool] of ['sdk','wdio'].entries()) {
    const group = rows.filter(r => r[1] === tool);
    expect(group).toHaveLength(scheduled);
    const usable = group.filter(r => r[14] === '1');
    const flow = (rows: string[][]) => rows.map(r => Number(r[5]));
    const all = flow(usable).sort((a,b) => a-b);
    const series = results[index];
    expect(series.passed).toBe(group.filter(r => r[4] === 'pass').length);
    expect(series.median).toBeCloseTo(median(all), 3);
    expect(series.p90).toBe(all[Math.ceil(.9*all.length)-1]);
    expect(series.first).toBeCloseTo(median(flow(usable.filter(r=>r[2]==='1'))),3);
    expect(series.later).toBeCloseTo(median(flow(usable.filter(r=>r[2]!=='1'))),3);
    expect(series.a).toBeCloseTo(median(flow(usable.filter(r=>r[3]==='A'))),3);
    expect(series.b).toBeCloseTo(median(flow(usable.filter(r=>r[3]==='B'))),3);
    expect(series.suite).toBeCloseTo(median(usable.filter(r=>r[2]==='1').map(r=>Number(r[12]))),3);
  }
  expect(pairs).toHaveLength(4*complete.length);
  for (const [block, slot, scenario, a, b] of pairs) {
    const pair = rows.filter(r => Number(r[0]) === block && Number(r[2]) === slot && r[3] === scenario && r[14]==='1');
    expect(pair.map(r=>Number(r[5]))).toEqual([a,b]);
  }
  expect(screen.getByText(new RegExp('less time in ' + wins + ' of ' + pairs.length))).toBeTruthy();
  expect(screen.getByRole('link', {name:/Download all 32/}).getAttribute('href')).toBe('/research/react-native-typescript.csv');
});

it('audits all 200 paired slots and the separate 100-slot confirmation', () => {
  const rows = data('android-stability-paired');
  const solo = data('android-stability-confirmation');
  expect(planned).toBe(100);
  expect(rows).toHaveLength(planned * 2);
  expect(solo).toHaveLength(planned);
  expect(blocks).toHaveLength(25);
  const medianOf = (group: string[][], column = 5) => median(group.map(row => Number(row[column])));
  let n = 0, wins = 0;
  for (const [i, block] of blocks.entries()) {
    const slots = rows.filter(r => Number(r[0]) === i + 1);
    expect(slots).toHaveLength(8);
    const complete = slots.every(r => r[4] === 'pass' && r[10] === '1' && r[13] === '1');
    expect(complete).toBe(i !== 9);
    expect(block.order).toBe(i % 2 === 0 ? 'ABBA' : 'BAAB');
    expect(block.first).toBe([0,3].includes(i % 4) ? 'sdk' : 'wdio');
    for (let j = 0; j < 4; j++) {
      const pair = slots.filter(r => Number(r[2]) === j + 1);
      expect(pair).toHaveLength(2);
      for (const tool of ['sdk','wdio'] as const) {
        const r = pair.find(row => row[1] === tool)!;
        expect(r[3]).toBe(block.order[j]);
        expect(r[11]).toBe(tool === block.first ? '1' : '2');
        expect(r[14] === '1').toBe(complete);
        expect(block[tool][j]).toBe(r[4] === 'pass' ? Number(r[5]) : r[4]);
      }
      if (complete) {
        n++;
        if (Number(block.sdk[j]) < Number(block.wdio[j])) wins++;
      }
    }
  }
  expect([n, wins]).toEqual([matched, faster]);
  expect([matched, faster, saved]).toEqual([96, 93, '36.3']);
  // Paired gaps straight from the CSV: Appium minus 9lives, only in blocks where all eight slots are usable.
  const timed = rows.filter(r => r[14] === '1');
  const flow = (tool: string, block: string, slot?: string) =>
    timed.filter(r => r[1] === tool && r[0] === block && (!slot || r[2] === slot)).reduce((sum, r) => sum + Number(r[5]), 0);
  const blockIds = [...new Set(timed.map(r => r[0]))];
  const pairGaps = timed.filter(r => r[1] === 'sdk').map(r => flow('wdio', r[0], r[2]) - Number(r[5]));
  const blockGaps = blockIds.map(b => flow('wdio', b) - flow('sdk', b));
  expect([pairGaps.length, blockIds.length, blockGaps.filter(g => g > 0).length]).toEqual([96, 24, 24]);
  expect(median(pairGaps)).toBeCloseTo(4.94795, 4);
  expect(median(blockGaps)).toBeCloseTo(19.9514, 4);
  expect(summary).toMatchObject({ matched: pairGaps.length, timedBlocks: blockIds.length, blockWins: 24, starts: 25 });
  expect(summary.counts).toEqual({ sdk: 93, wdio: 3, tie: 0, excluded: 4 });
  expect(summary.pairGap).toBeCloseTo(median(pairGaps), 6);
  expect(summary.blockGap).toBeCloseTo(median(blockGaps), 6);
  for (const tool of ['sdk', 'wdio']) for (const scenario of ['A', 'B'] as const) {
    expect(rows.filter(r => r[1] === tool && r[3] === scenario)).toHaveLength(50);
    expect(summary.perScenario[scenario]).toBe(50);
  }
  expect(rows.filter(r => r[4] !== 'pass').map(r => r.slice(0,5))).toEqual([
    ['10','sdk','2','A','incomplete'], ['10','sdk','3','A','not_run'], ['10','sdk','4','B','not_run'],
  ]);
  for (const [index, stats] of [...paired, confirmation].entries()) {
    const group = index === 2 ? solo : rows.filter(r => r[1] === (index === 0 ? 'sdk' : 'wdio'));
    expect(group).toHaveLength(planned);
    expect(new Set(group.map(r => [r[0],r[2]].join('/'))).size).toBe(planned);
    const usable = group.filter(r => index === 2 || r[14] === '1');
    const times = usable.map(r => Number(r[5])).sort((a,b) => a - b);
    expect(usable.every(r => r[4] === 'pass' && Number(r[5]) > 0 && r[10] === '1' && r[13] === '1')).toBe(true);
    expect(stats.passed).toBe(group.filter(r => r[4] === 'pass').length);
    expect(stats.median).toBeCloseTo(medianOf(usable), 3);
    expect(stats.p90).toBe(times[Math.ceil(.9 * times.length) - 1]);
    expect(stats.suite).toBeCloseTo(medianOf(usable.filter(r => r[2] === '1'), 12), 3);
    if ('started' in stats) {
      expect(stats.started).toBe(group.filter(r => r[4] !== 'not_run').length);
      expect(stats.first).toBeCloseTo(medianOf(usable.filter(r => r[2] === '1')), 3);
      expect(stats.later).toBeCloseTo(medianOf(usable.filter(r => r[2] !== '1')), 3);
    }
  }
  expect(solo.every(r => r[1] === 'sdk')).toBe(true);
  expect(solo.reduce((sum,r) => sum + Number(r[7]), 0)).toBe(1050);
  expect(solo.reduce((sum,r) => sum + Number(r[8]), 0)).toBe(950);
});

it('opens on the interrupted block and lets the reader inspect every pair', () => {
  render(<AndroidStability />);
  const chart = within(screen.getByRole('region', {name: /100 scheduled pairs/}));
  expect(chart.getByText('Interrupted')).toBeTruthy();
  expect(chart.getAllByText('Not started')).toHaveLength(2);
  const select = chart.getByRole('combobox', {name:'Block'});
  expect(chart.getByText(/Block 10 .*Excluded from timing/)).toBeTruthy();
  fireEvent.click(chart.getByRole('button', {name:'Next'}));
  expect(chart.getByText(/Block 11 .*Included in timing/)).toBeTruthy();
  fireEvent.change(select, {target: {value:'24'}});
  expect((chart.getByRole('button', {name:'Next'}) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(chart.getByRole('button', {name:'Previous'}));
  expect(chart.getByText(/Block 24 /)).toBeTruthy();
  fireEvent.change(select, {target: {value:'0'}});
  expect(chart.getByText('9.32 s')).toBeTruthy();
  expect((chart.getByRole('button', {name:'Previous'}) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole('link',{name:/200 rows/}).getAttribute('href')).toBe('/research/android-stability-paired.csv');
  expect(screen.getByRole('link',{name:/100 rows/}).getAttribute('href')).toBe('/research/android-stability-confirmation.csv');
  for (const [label, count] of [['9lives faster', 93], ['Appium faster', 3], ['Excluded', 4]] as const) {
    expect(chart.getByText(label + ' · ' + count)).toBeTruthy();
  }
  expect(chart.queryByText(/Same time/)).toBeNull();
  const cells = [...document.querySelectorAll('.block-grid i')].map(cell => cell.className);
  expect(cells).toHaveLength(100);
  for (const [verdict, count] of Object.entries(summary.counts)) expect(cells.filter(c => c === verdict)).toHaveLength(count);
  const speed = screen.getByRole('region', {name:/96 matched pairs/});
  expect(within(speed).getByText('4.95 s')).toBeTruthy();
  expect(within(speed).getByText('19.95 s')).toBeTruthy();
  expect(speed.textContent).toContain('less in-app time in 24 of 24 blocks');
  expect(speed.textContent).toContain('across 96 pairs and 24 blocks');
  expect(screen.getByText(/We scheduled 100 journeys per tool, 50 each of scenarios A and B. Each of 25 cold starts/)).toBeTruthy();
  expect(screen.getByText(/24 complete blocks for timing/)).toBeTruthy();
  const followUp = screen.getByRole('region', {name:/100\/100 verified/});
  expect(followUp.textContent).toContain('6.64 s');
  expect(followUp.textContent).toContain('Appium did not run alongside it');
});

const synthetic: Block[] = [
  { order: 'ABBA', first: 'sdk', sdk: [1, 2, 3, 4], wdio: [2, 2, 1, 6] },
  // Appium is interrupted after a pair that 9lives won. The whole block still leaves the timing.
  { order: 'BAAB', first: 'wdio', sdk: [1, 1, 1, 1], wdio: [5, 'incomplete', 'not_run', 'not_run'] },
  // Equal sums that floating-point addition would split.
  { order: 'ABBA', first: 'wdio', sdk: [0.15, 0.15, 0.3, 0.1], wdio: [0.1, 0.2, 0.3, 0.1] },
];

it('drops incomplete or invalid time grids from both paired samples', () => {
  for (const wdio of [[1, 2, 3], [1, 2, 3, NaN], [1, 2, 3, 0]]) {
    expect(summarize([{ ...synthetic[0], wdio }])).toMatchObject({
      matched: 0, counts: { excluded: 4 }, pairGap: null, blockGap: null,
    });
  }
});

it('shows ties separately and excludes a whole block when Appium is interrupted', () => {
  const { container } = render(<Explorer blocks={synthetic} />);
  const chart = within(screen.getByRole('region', {name: 'All 12 scheduled pairs'}));
  expect(chart.getByText(/Block 2 · Appium ran first · Excluded from timing/)).toBeTruthy();
  expect(chart.getByText('Interrupted')).toBeTruthy();
  expect(chart.getAllByText('Not started')).toHaveLength(2);
  expect(chart.getByText('5.00 s')).toBeTruthy();
  const cells = [...container.querySelectorAll('.block-grid > div')].map(block => [...block.children].map(cell => cell.className));
  expect(cells).toEqual([
    ['sdk', 'tie', 'wdio', 'sdk'],
    ['excluded', 'excluded', 'excluded', 'excluded'],
    ['wdio', 'sdk', 'tie', 'tie'],
  ]);
  for (const label of ['9lives faster · 3', 'Appium faster · 2', 'Same time · 3', 'Excluded · 4']) expect(chart.getByText(label)).toBeTruthy();
  fireEvent.click(chart.getByRole('button', {name: 'Next'}));
  expect(chart.getByText(/Block 3 · Appium ran first · Included in timing/)).toBeTruthy();
  fireEvent.change(chart.getByRole('combobox', {name: 'Block'}), {target: {value: '0'}});
  expect(chart.getByText(/Block 1 · 9lives ran first · Included in timing/)).toBeTruthy();

  const totals = summarize(synthetic);
  expect(totals).toMatchObject({ matched: 8, timedBlocks: 2, blockWins: 1, starts: 3, perScenario: { A: 6, B: 6 } });
  // Pair gaps -2, -0.05, 0, 0, 0, 0.05, 1, 2. The block gaps are 1 and an exact 0.
  expect(totals.pairGap).toBe(0);
  expect(totals.blockGap).toBe(0.5);
});

it('reports no timing rather than NaN when every block is excluded', () => {
  const totals = summarize([synthetic[1], { ...synthetic[0], sdk: [1, 'incomplete', 'not_run', 'not_run'] }]);
  expect(totals).toMatchObject({ matched: 0, timedBlocks: 0, blockWins: 0, pairGap: null, blockGap: null });
  expect(totals.counts).toEqual({ sdk: 0, wdio: 0, tie: 0, excluded: 8 });
});

it('shows both layouts and clean controls in the Cedar map', () => {
  render(<Cedar />);
  const map = within(screen.getByRole('group', {name: 'Bug map'}));
  expect(map.getAllByRole('radio')).toHaveLength(100);
  const csv = data('cedar-v2-pairs');
  function compare(app: string, id: string) {
    const rows = csv.filter(r => r[0] === app && r[1] === id);
    if (id !== 'control') rows.sort((a, b) => b[2].localeCompare(a[2]));
    const cells = map.getAllByRole('cell').map(cell => cell.textContent);
    expect(cells).toEqual([3, 7].flatMap(offset => rows.flatMap(r => r.slice(offset, offset + 4))));
  }
  compare('shop', 'D058');
  fireEvent.click(map.getByRole('radio', { name: 'Claims, D023, Both missed' }));
  compare('claims', 'D023');
  fireEvent.change(map.getByLabelText('Inspect'), { target: { value: 'Rooms' } });
  compare('rooms', 'control');
  fireEvent.change(map.getByLabelText('Inspect'), { target: { value: 'D001' } });
  compare('claims', 'D001');
});

it('recounts every app exclusion and switches workload measures', () => {
  render(<Cedar />);
  const select = screen.getByLabelText('Leave out');
  for (const app of ['Rooms', 'Stock', 'Plans', 'Claims']) {
    fireEvent.change(select, { target: { value: app } });
    expect(screen.getByText('+1.25 percentage points')).toBeTruthy();
  }
  fireEvent.change(select, { target: { value: 'Shop' } });
  expect(screen.getAllByText('77/80 · 96.25%')).toHaveLength(2);
  fireEvent.change(select, { target: { value: '' } });
  expect(screen.getByText('97/100 · 97%')).toBeTruthy();
  expect(screen.getByText('96/100 · 96%')).toBeTruthy();
  expect(screen.getByText('1340')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Median time' }));
  expect(screen.getByText('12.26 s')).toBeTruthy();
  expect(screen.queryByText('1340')).toBeNull();
});
