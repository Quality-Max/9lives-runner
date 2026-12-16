// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { Replay } from './replay';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function press(name: RegExp) {
  fireEvent.click(screen.getByRole('button', { name }));
}

it('keeps Pause green while the title and player screenshot change together', () => {
  render(<Replay />);
  expect(screen.getByText('✕ Failed')).toBeTruthy();
  expect(screen.getByText('✓ Passed')).toBeTruthy();
  expect(screen.getByRole('img').getAttribute('src')).toBe('/mosaicast/wrong.webp');
  press(/^Original$/);
  expect(screen.getAllByText('✓ Passed')).toHaveLength(2);
  expect(screen.getByRole('img').getAttribute('src')).toBe('/mosaicast/result.webp');
  press(/^Select$/);
  expect(screen.getAllByText('Pending')).toHaveLength(2);
  expect(screen.getByRole('img').getAttribute('src')).toBe('/mosaicast/selection.webp');
  press(/Injected bug/);
  expect(screen.getByText('✕ Failed')).toBeTruthy();
});

it('pauses, continues and stops on the selected result', () => {
  vi.useFakeTimers();
  render(<Replay />);
  press(/Replay test/);
  press(/Pause replay/);
  act(() => vi.advanceTimersByTime(12000));
  expect(screen.getByText(/Step 1 of 5/)).toBeTruthy();
  press(/Continue replay/);
  for (let i = 2; i <= 5; i++) {
    act(() => vi.advanceTimersToNextTimer());
    expect(screen.getByText(new RegExp(`Step ${i} of 5`))).toBeTruthy();
  }
  expect(screen.getByText('✕ Failed')).toBeTruthy();
  expect(screen.getByRole('button', { name: /Replay test/ })).toBeTruthy();
});
