// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import TransferPage from './page';
import { Replay } from './replay';
import evidence from './runs.json';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function press(name: RegExp) {
  fireEvent.click(screen.getByRole('button', { name }));
}

it('lets readers step through the simplified code and open the exact recorded spec', () => {
  render(<Replay />);
  const steps = within(screen.getByRole('group', {name: /simplified TypeScript/})).getAllByRole('button');
  expect(steps.map(step => step.querySelector('code')?.textContent)).toEqual([
    "await amount.fill('5');",
    'await send.tap();',
    'await receipt.toBeVisible();',
    "await receipt.toHaveText('Sent $5');",
  ]);
  expect(screen.getByText("receipt.toHaveText('Sent $5 to Ada')")).toBeTruthy();
  for (const [i, verdict] of ['Done', 'Done', 'Pass', 'Fail'].entries()) {
    fireEvent.click(steps[i]);
    expect(screen.getByRole('button', {current: 'step'})).toBe(steps[i]);
    expect(screen.getAllByText(verdict)).toHaveLength(3);
  }
  expect(screen.getByRole('link', {name: /Full spec/}).getAttribute('href'))
    .toContain('/blob/' + evidence.commit + '/demo/transfer/transfer.spec.ts#L41-L54');
});

it('keeps the same wrong receipts as the check changes from visibility to text', () => {
  render(<Replay />);
  const receipts = screen.getAllByRole('article');
  for (const [i, expected] of ['Sent $6', 'Sent $6 to Ada', 'Sent $999'].entries()) {
    expect(within(receipts[i]).getByText(expected)).toBeTruthy();
    expect(within(receipts[i]).getByText('Pass')).toBeTruthy();
  }
  press(/Check the amount/);
  expect(screen.getAllByText('Fail')).toHaveLength(3);
  expect(screen.getByText('Sent $999')).toBeTruthy();
  expect(screen.getByRole('button', {current: 'step'}).textContent).toContain('toHaveText');
  press(/^Original$/);
  expect(screen.getAllByText('Pass')).toHaveLength(3);
  expect(screen.queryByText('Sent $999')).toBeNull();
  expect(screen.getByRole('status').textContent).toContain('All three receipts match');
  press(/Injected bug/);
  press(/Check visibility only/);
  expect(screen.getAllByText('Pass')).toHaveLength(3);
  expect(screen.getByRole('status').textContent).toContain('Every amount is wrong');
});

it('can pause on the misleading green check and finish without replaying the tap', () => {
  vi.useFakeTimers();
  render(<Replay />);
  press(/Replay \$5 test/);
  expect(screen.getAllByText('Input')).toHaveLength(3);
  act(() => vi.advanceTimersToNextTimer());
  expect(screen.getByRole('status').textContent).toContain('Send worked');
  act(() => vi.advanceTimersToNextTimer());
  press(/Pause replay/);
  act(() => vi.advanceTimersByTime(9000));
  expect(screen.getAllByText('Pass')).toHaveLength(3);
  press(/Continue replay/);
  act(() => vi.advanceTimersToNextTimer());
  expect(screen.getAllByText('Fail')).toHaveLength(3);
  expect(screen.getByRole('button', {name: /Replay \$5 test/})).toBeTruthy();
});

it('cancels playback on manual code selection or build changes', () => {
  vi.useFakeTimers();
  render(<Replay />);
  press(/Replay \$5 test/);
  press(/toHaveText/);
  act(() => vi.advanceTimersByTime(9000));
  expect(screen.getAllByText('Fail')).toHaveLength(3);
  press(/Replay \$5 test/);
  act(() => vi.advanceTimersToNextTimer());
  press(/^Original$/);
  act(() => vi.advanceTimersByTime(9000));
  expect(screen.getByRole('status').textContent).toContain('Send worked');
  expect(screen.getAllByText('Done')).toHaveLength(3);
});

it('ties each replay to one executed test and the receipt assertion on the broken build', () => {
  render(<TransferPage />);
  expect(evidence.runs).toHaveLength(6);
  for (const target of ['web:finance', 'android:finance', 'ios:finance']) {
    const runs = evidence.runs.filter(run => run.target === target);
    for (const run of runs) {
      expect(run).toMatchObject({attempt: 1, validated: true, executedTests: 1, skippedTests: 0});
    }
    const checks = target === 'android:finance' ? 4 : 3;
    expect(runs.find(r => r.build === 'healthy')).toMatchObject({
      status: 'passed', exitCode: 0, targetAssertions: checks,
    });
    expect(runs.find(r => r.build === 'defect')).toMatchObject({status: 'failed', exitCode: 1, targetAssertions: checks - 1,
      failure: {operation: 'assert-text', control: 'receipt', class: 'assertion', reason: 'assertion_failed'}});
  }
  expect(screen.getAllByText('assert-text')).toHaveLength(3);
});
