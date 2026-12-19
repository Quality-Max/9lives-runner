// @vitest-environment jsdom
import { readFileSync } from 'node:fs';
import { cleanup, render, screen } from '@testing-library/react';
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
