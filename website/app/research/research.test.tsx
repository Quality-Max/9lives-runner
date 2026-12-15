// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import AndroidStability from './android-stability/page';
import { blocks } from './android-stability/blocks';
import { results as paired, confirmation, scheduled as planned, matched, wins as faster, saved } from './android-stability/results';
import Research from './page';
import AndroidComparison from './react-native-typescript/page';
import { results, scheduled, pairs, wins } from './react-native-typescript/results';
import { timings, transfer, nativeTS, stability } from './studies';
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
  for (const study of [timings, transfer, nativeTS, stability]) {
    expect(screen.getByText(study.title).closest('a')?.getAttribute('href')).toBe(study.path);
    expect(readFileSync('public/sitemap.xml', 'utf8')).toContain('https://9lives.run' + study.path + '</loc>');
  }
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
  const medianOf = (group: string[][], column = 5) => {
    const times = group.map(row => Number(row[column])).sort((a,b) => a - b);
    return (times[Math.floor((times.length - 1) / 2)] + times[Math.floor(times.length / 2)]) / 2;
  };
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
  const followUp = screen.getByRole('region', {name:/100\/100 verified/});
  expect(followUp.textContent).toContain('6.64 s');
  expect(followUp.textContent).toContain('Appium did not run alongside it');
});
