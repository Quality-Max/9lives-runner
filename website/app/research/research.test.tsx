// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import Research from './page';
import { timings, transfer } from './studies';
import FlutterTimings from './flutter-driver-timings/page';
import { comparisons } from './flutter-driver-timings/timings';
import TransferDefect from './transfer-defect/page';

afterEach(cleanup);

function data(file: string) {
  // The study exports use plain, comma-free fields.
  return readFileSync('public/research/' + file + '.csv', 'utf8').trim().split(/\r?\n/).slice(1).map(line => line.split(','));
}

it('links to both case studies from the index and sitemap', () => {
  render(<Research />);
  for (const study of [timings, transfer]) {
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
