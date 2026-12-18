import {createHash} from 'node:crypto';
import {setTimeout as delay} from 'node:timers/promises';
import type {TargetContext, TargetDriver, SetupPhase} from './targets';

export const batchIntentAttachment = '9l.device-reuse-intent';
export const decisions = ['fresh', 'first', 'reused', 'incompatible', 'reset-failed', 'baseline-failed',
  'unverified', 'external-state'] as const;
type Decision = typeof decisions[number];
export type DeviceEvent =
  | {event: 'open'; decision: Decision; phases: Partial<Record<SetupPhase, number>>; ms: number}
  | {event: 'reset' | 'teardown'; ms: number; installMs?: number};
export type DeviceOptions = {
  deviceReuse?: 'fresh' | 'batch';
  /** App-owned clean-state indicator. No indicator means no reuse. */
  cleanBaseline?: {testId: string; text: string};
  failureScreenshot?: boolean;
  onDeviceEvent?: (event: DeviceEvent) => void;
};

type Lifecycle = {
  key: string;
  prepare(c: TargetContext): Promise<void>;
  reset(c: TargetContext): Promise<number | void>;
  screenshot(c: TargetContext): Promise<Uint8Array>;
};
// Capability registration, not a device registry. Only the two native
// constructors can opt in. Never infer ownership from a serial or kind.
const lifecycle = new WeakMap<TargetDriver, Lifecycle>();
export function managed(driver: TargetDriver, configuration: unknown, hooks: Omit<Lifecycle, 'key'>) {
  const key = createHash('sha256').update(JSON.stringify(configuration)).digest('hex');
  lifecycle.set(driver, {key, ...hooks});
  return driver;
}

async function baseline(driver: TargetDriver, expected: NonNullable<DeviceOptions['cleanBaseline']>, c: TargetContext, check: () => void) {
  const end = Math.min(c.deadlineMs, Date.now() + 10_000);
  const probe = {...c, deadlineMs: end};
  while (Date.now() < end) {
    // A lease can close while waiting for a retry or any individual read.
    check();
    const matches = await driver.observeTestId(expected.testId, probe);
    check();
    if (matches.length > 1) break;
    if (matches.length && await matches[0].visible(probe)) {
      check();
      if (await matches[0].text(probe) === expected.text) return;
      break;
    }
    await delay(100, undefined, {signal: c.signal});
  }
  throw new Error('9lives: clean baseline not established');
}

// One slot per Playwright worker fixture. Acquisition happens inside the
// bounded open step. Never recover after control has passed to test code.
export class DeviceBatch {
  private slot?: {driver: TargetDriver; key: string};
  private closing?: Promise<void>;
  private busy = false;
  private next: Decision = 'first';

  constructor(private options: DeviceOptions) {}

  private report(event: DeviceEvent) {
    try { this.options.onDeviceEvent?.(event); } catch { /* diagnostic only */ }
  }

  async dispose() {
    const old = this.slot;
    if (!old) return this.closing;
    this.slot = undefined;
    const start = performance.now();
    try { await (this.closing = old.driver.close()); }
    finally { this.report({event: 'teardown', ms: Math.round(performance.now() - start)}); }
  }

  lease(candidate: TargetDriver, owner: string, batch: boolean, record?: (decision: Decision) => Promise<void>) {
    if (this.busy) throw new Error('9lives: device in use');
    const hooks = lifecycle.get(candidate);
    if (!hooks) throw new Error('9lives: requires an owned native driver');
    const expected = this.options.cleanBaseline && {...this.options.cleanBaseline};
    if (expected && (!/^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$/.test(expected.testId) ||
        typeof expected.text !== 'string' || !expected.text || expected.text.length > 256)) throw new Error('9lives: invalid baseline');
    this.busy = true;
    const key = JSON.stringify([owner, hooks.key, expected]);
    let driver = candidate;
    let started = false, ready = false, park = false, closed = false, external = false;
    let decision: Decision = !batch ? 'fresh' : !expected ? 'unverified' : this.next;
    const acquire = async (c: TargetContext, clean: boolean) => {
      if (started || closed) throw new Error('9lives: already opened or closed');
      started = true;
      const check = () => {
        if (closed || c.signal.aborted || Date.now() >= c.deadlineMs) throw new Error('9lives: canceled');
      };
      check();
      if (this.slot && batch && expected && this.slot.key === key) {
        const start = performance.now();
        driver = this.slot.driver;
        decision = 'reset-failed';
        let installMs: number | void = undefined;
        try {
          const reset = {...c, deadlineMs: Math.min(c.deadlineMs, Date.now() + 45_000)};
          installMs = await lifecycle.get(driver)!.reset(reset);
          check();
          decision = 'baseline-failed';
          await baseline(driver, expected, reset, check);
          if (Date.now() >= reset.deadlineMs) throw new Error('9lives: reset deadline');
          check();
          decision = 'reused';
          ready = true;
          return;
        } catch { check(); }
        finally { this.report({event: 'reset', installMs: installMs || undefined, ms: Math.round(performance.now() - start)}); }
      } else if (this.slot) decision = 'incompatible';
      await this.dispose();
      check();
      driver = candidate;
      this.slot = {driver, key};
      const start = performance.now();
      try {
        if (batch || clean) await driver.openClean!(c);
        else await driver.open(c);
        check();
        if (batch && expected) {
          await hooks.prepare(c);
          check();
        }
        if (expected) await baseline(driver, expected, c, check);
        check();
        ready = true;
      } finally {
        this.report({event: 'open', decision, phases: driver.openTimings?.() ?? {}, ms: Math.round(performance.now() - start)});
      }
    };
    const open = async (c: TargetContext, clean = false) => {
      await acquire(c, clean);
      // Publish before the runtime attachment and before the test can
      // act. A worker crash may prevent fixture teardown entirely.
      await record?.(decision);
    };
    const close = async () => {
      if (closed) return;
      closed = true;
      this.next = external ? 'external-state' : 'first';
      try {
        if (!(park && batch && expected && ready && !external)) await this.dispose();
      } finally { this.busy = false; }
    };
    // A separate facade per test. TargetApp.close always invalidates its
    // own handles, including when the physical process stays alive.
    const facade = new Proxy(candidate, {
      get: (_, property) => {
        if (property === 'close') return close;
        if (property === 'open') return open;
        if (property === 'openClean') return (c: TargetContext) => open(c, true);
        if (property === 'captureFailure' && this.options.failureScreenshot === true && ready && !closed) {
          return async (c: TargetContext) => {
            if (closed) throw new Error('9lives: expired lease');
            return {screenshot: await lifecycle.get(driver)!.screenshot(c)};
          };
        }
        const value = Reflect.get(driver, property);
        if (typeof value !== 'function') return value;
        return (...args: unknown[]) => {
          if (closed) throw new Error('9lives: expired lease');
          if (['browserState', 'browserAddress', 'focusAddress', 'answerAlert', 'answerAlertIfShown',
            'notificationVisible', 'tapNotification', 'allowNotifications', 'declineSavePassword', 'deviceSerial'].includes(String(property))) external = true;
          return value.apply(driver, args);
        };
      },
    });
    return {driver: facade, park: () => { park = true; }, decision: () => decision};
  }
}
