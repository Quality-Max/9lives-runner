// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import Appium from './appium/page';
import Maestro from './maestro/page';
import { guide, study, tokens } from './tokens';

afterEach(cleanup);

type Operation = { operation: string, calls: number, written: number, read: number };
type Label = {
  label: string, calls: number, written: { tokens: number }, read: { tokens: number },
  instructionsAndDefinitions?: { tokens: number }, operations: Operation[],
};
const recorded: { estimator: string, tasks: { labels: Label[] }[] } =
  JSON.parse(readFileSync('../docs/benchmarks/2026-12-18/token-study.json', 'utf8'));
const [passing, failing, reading] = recorded.tasks.map(task =>
  (name: string) => task.labels.find(label => label.label === name)!);

const command = (label: Label) => ({ written: label.written.tokens, read: label.read.tokens });
// What the model reads from a session's calls, apart from the instructions and definitions it holds in context.
const session = (label: Label) => {
  const context = label.instructionsAndDefinitions!.tokens;
  return { calls: label.calls, written: label.written.tokens, read: label.read.tokens - context, context };
};
const tool = (label: Label, name: string) => {
  const { written, read } = label.operations.find(operation => operation.operation === name)!;
  return { written, read };
};

it('quotes the recorded token study on the comparison pages', () => {
  expect(recorded.estimator).toBe('9l-est/1');
  expect(tokens.run).toEqual({
    nine: command(passing('9lives-cli')), maestro: command(passing('maestro-cli')),
    wdio: command(passing('appium-wdio')), wdioDefaultLog: command(passing('appium-wdio-info')),
  });
  expect(tokens.defect).toEqual({
    nine: command(failing('9lives-cli')), maestro: command(failing('maestro-cli')), wdio: command(failing('appium-wdio')),
  });
  expect(tokens.mcpRun).toEqual({
    nine: session(passing('9lives-mcp')), maestro: session(passing('maestro-mcp')), appium: session(passing('appium-mcp')),
  });
  expect(tokens.screen).toEqual({
    nine: tool(reading('9lives-mcp'), 'inspect_screen'), maestro: tool(reading('maestro-mcp'), 'inspect_screen'),
    appiumLocators: tool(reading('appium-mcp'), 'generate_locators'),
    appiumSource: tool(reading('appium-mcp'), 'appium_get_page_source'),
  });
});

it('links each comparison to the meter guide and the limits of its study', () => {
  for (const [Page, numbers] of [[Maestro, ['419', '1,883', '2,883']], [Appium, ['3,397', '9,961', '1,508']]] as const) {
    const { container } = render(<Page />);
    const section = screen.getByRole('heading', { name: 'What does a coding agent write and read with each tool?' });
    expect(screen.getByRole('link', { name: '9lives token meter' }).getAttribute('href')).toBe(guide);
    expect(screen.getByRole('link', { name: 'method and limits' }).getAttribute('href')).toBe(study);
    const text = container.querySelector('article')!.textContent!;
    expect(text.indexOf(section.textContent!)).toBeGreaterThan(0);
    for (const number of numbers) expect(text).toContain(number);
    expect(text).toContain('does not report a provider\'s billed usage');
    expect(text).toContain('We maintain 9lives.');
    cleanup();
  }
});

type TimingRun = {
  tool: '9lives' | 'Maestro';
  status: string;
  completePair: boolean;
  coldRunSeconds: number | null;
  inAppSeconds: number | null;
};
type TimingStudy = {
  pairs: number;
  completePairs: number;
  runs: TimingRun[];
  coldRunSeconds: Record<TimingRun['tool'], { median: number; p90: number }>;
  inAppSeconds: Record<TimingRun['tool'], { median: number; p90: number }>;
};

it('reports timing only for complete pairs and shows the full verification denominator', () => {
  const timing: Record<'android' | 'ios', TimingStudy> =
    JSON.parse(readFileSync('../docs/benchmarks/2026-12-19/maestro-timing.json', 'utf8'));
  render(<Maestro />);
  for (const [platform, study] of [['Android', timing.android], ['iOS', timing.ios]] as const) {
    const table = screen.getByRole('table', { name: new RegExp(platform) });
    expect(table.querySelector('caption')?.textContent).toContain(
      `${study.completePairs} of ${study.pairs} complete pairs`,
    );
    expect(study.runs).toHaveLength(study.pairs * 2);
    for (const tool of ['9lives', 'Maestro'] as const) {
      const row = within(table).getByRole('row', { name: new RegExp(tool) });
      const runs = study.runs.filter(run => run.tool === tool);
      expect(runs).toHaveLength(study.pairs);
      const verified = runs.filter(run => run.status === 'passed').length;
      expect(row.textContent).toContain(`${verified}/${study.pairs}`);
      for (const clock of ['coldRunSeconds', 'inAppSeconds'] as const) {
        const times = runs.filter(run => run.completePair).map(run => run[clock]!).sort((a, b) => a - b);
        expect(times).toHaveLength(study.completePairs);
        const median = (times[Math.floor((times.length - 1) / 2)] + times[Math.floor(times.length / 2)]) / 2;
        const p90 = times[Math.ceil(0.9 * times.length) - 1];
        const reported = study[clock][tool];
        expect(Math.abs(reported.median - median)).toBeLessThan(0.005001);
        expect(Math.abs(reported.p90 - p90)).toBeLessThan(0.005001);
        expect(row.textContent).toContain(`${reported.median.toFixed(2)} / ${reported.p90.toFixed(2)}`);
      }
    }
  }
});
