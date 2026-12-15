// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import Research from './page';
import AndroidComparison from './react-native-typescript/page';
import { results, scheduled, pairs, wins } from './react-native-typescript/results';
import { timings, transfer, nativeTS } from './studies';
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
  for (const study of [timings, transfer, nativeTS]) {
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
