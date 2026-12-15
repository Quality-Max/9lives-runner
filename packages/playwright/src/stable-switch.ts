import {setTimeout as delay} from 'node:timers/promises';
import {controlPattern, type NativeElement, type TargetContext, type TargetDriver, type TargetPoint, type TargetRect} from './targets';

/** The driver operations this helper uses. A native iOS driver built with
 * the installed agent provides all of them. */
export type StableSwitchDriver = Pick<TargetDriver, 'observeTestId' | 'screenElements' | 'touch' | 'viewport'>;

export type StableSwitchOptions = {
  /** The switch's accessibility identifier: exactly one element must carry it. */
  id: string;
  /** The checked state the single touch must produce. A switch already in
   * this state is refused before any touch. */
  to: boolean;
  /** Identifiers of fixed overlays (a footer, a toolbar) that may cover the
   * switch. The on-screen keyboard always counts as one. */
  occluders?: readonly string[];
  /** Consecutive reads whose rectangle must agree, 2-10. Default 3. */
  stableReads?: number;
  /** Largest per-coordinate movement, in points, between agreeing reads, 0-4. Default 1. */
  tolerance?: number;
  /** Pause between reads, 20-1000 ms. Default 100. */
  intervalMs?: number;
  /** Longest wait for stable, uncovered geometry, 100-30000 ms. Default 3000. */
  settleMs?: number;
  /** Oldest snapshot a touch may be aimed from, measured from the start of
   * the read, 20-2000 ms. Default 500. */
  maxAgeMs?: number;
  /** Bound for the checked state to reach `to` after the touch, 100-10000 ms. Default 2000. */
  verifyMs?: number;
};

export type StableSwitchResult = {
  /** Snapshots read before the touch. */
  reads: number;
  /** Milliseconds from the first read to the touch. */
  waitedMs: number;
  /** Where the single touch landed: the centre of the last stable rectangle. */
  point: TargetPoint;
  before: boolean;
  after: boolean;
};

export type StableSwitchCode = 'invalid_value' | 'unsupported_operation' | 'invalid_property' | 'missing_control' |
  'ambiguous_control' | 'changed_identity' | 'disabled_control' | 'occluded' | 'geometry_unstable' |
  'stale_geometry' | 'already_in_state' | 'state_changed' | 'state_not_verified';

/** A closed failure code. `touched` says whether the one touch was sent. */
export class StableSwitchError extends Error {
  constructor(readonly code: StableSwitchCode, readonly touched: boolean) {
    super(`9lives stable switch: ${code}`);
    this.name = 'StableSwitchError';
  }
}

const integer = (value: unknown, min: number, max: number, fallback: number) => {
  if (value === undefined) return fallback;
  if (!Number.isSafeInteger(value) || (value as number) < min || (value as number) > max) throw new StableSwitchError('invalid_value', false);
  return value as number;
};
const coordinate = (n: unknown) => Number.isSafeInteger(n) && Math.abs(n as number) <= 100_000;
const rectOf = (e: NativeElement): TargetRect => ({x: e.x, y: e.y, width: e.width, height: e.height});
const overlaps = (a: TargetRect, b: TargetRect) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
const near = (a: TargetRect, b: TargetRect, tolerance: number) =>
  Math.abs(a.x - b.x) <= tolerance && Math.abs(a.y - b.y) <= tolerance &&
  Math.abs(a.width - b.width) <= tolerance && Math.abs(a.height - b.height) <= tolerance;

/**
 * Set a native switch with one explicit touch once its geometry has settled.
 *
 * Opt-in and separate from `tapAt` and `getByTestId().tap()`, which keep their
 * behavior. After a scroll a row can keep moving after it first enters the
 * viewport, so a snapshot taken at once and one taken when the gesture
 * settles can place it differently. This helper refreshes the same unique
 * switch until `stableReads` consecutive snapshots agree within `tolerance`,
 * the whole switch lies inside the viewport and outside every declared
 * occluder and the keyboard, then touches the centre of the last snapshot
 * once and waits for the checked state to read `to`.
 *
 * It refuses, without touching: a missing or ambiguous identifier, a switch
 * whose kind or label changes between reads (a different control), a
 * disabled switch, a stable switch that is covered or clipped, geometry
 * still moving when the settle bound or the context deadline arrives (each
 * read is bounded by it, and a read that completes late decides nothing), a
 * checked state that changed while settling (`state_changed`) and a
 * snapshot older than `maxAgeMs` at touch time, measured after the state
 * re-read. After the touch, each checked state is verified against the
 * same unique switch kind and label. A state that never reads `to` within
 * `verifyMs` fails as `state_not_verified`. The touch is never repeated.
 * The label is compared in memory and never returned.
 *
 * A direct driver call outside the `TargetApp` step recorder, like the other
 * explicit native operations. Follow it with an assertion on the app.
 */
export async function setSwitchWhenStable(driver: StableSwitchDriver, options: StableSwitchOptions, context: TargetContext): Promise<StableSwitchResult> {
  if (typeof options?.to !== 'boolean') throw new StableSwitchError('invalid_value', false);
  if (typeof driver?.touch !== 'function') throw new StableSwitchError('unsupported_operation', false);
  const verifyMs = integer(options.verifyMs, 100, 10_000, 2000);
  const {reading, verify, intervalMs, ensureFresh} = await settleSwitch(driver, options, context, verifyMs, options.to);
  const {rect, reads, waitedMs, checked: before} = reading;
  const point = {x: rect.x + Math.floor(rect.width / 2), y: rect.y + Math.floor(rect.height / 2)};
  ensureFresh();
  await driver.touch(point, context);
  // Exactly one touch. From here only reads repeat, never input.
  const end = Math.min(Date.now() + verifyMs, context.deadlineMs);
  const unverified = new StableSwitchError('state_not_verified', true);
  for (;;) {
    let after: boolean | undefined;
    try { after = await verify(end, unverified); } catch (error) {
      context.signal.throwIfAborted();
      if (error instanceof StableSwitchError) throw error;
    }
    if (Date.now() >= end) throw unverified;
    if (after === options.to) return {reads, waitedMs, point, before, after};
    if (Date.now() + intervalMs >= end) throw unverified;
    await delay(intervalMs, undefined, {signal: context.signal});
  }
}

type GeometryOptions = Omit<StableSwitchOptions, 'to' | 'verifyMs'>;

/** Read the stable accessibility row without touching it. A composite row
 * may describe a switch whose actual gesture target is a separate control.
 * Preserve the accessibility enabled flag and leave input to the caller. */
export async function waitForStableSwitchBounds(driver: StableSwitchDriver, options: GeometryOptions, context: TargetContext) {
  const {reading, ensureFresh} = await settleSwitch(driver, options, context, 0);
  ensureFresh();
  return reading;
}

async function settleSwitch(driver: StableSwitchDriver, options: GeometryOptions, context: TargetContext, verifyMs: number, to?: boolean) {
  if (!options || typeof options !== 'object' || typeof options.id !== 'string' || !controlPattern.test(options.id))
    throw new StableSwitchError('invalid_value', false);
  const occluders = options.occluders ?? [];
  if (!Array.isArray(occluders) || occluders.length > 8 ||
      occluders.some(id => typeof id !== 'string' || !controlPattern.test(id) || id === options.id)) throw new StableSwitchError('invalid_value', false);
  const stableReads = integer(options.stableReads, 2, 10, 3);
  const tolerance = integer(options.tolerance, 0, 4, 1);
  const intervalMs = integer(options.intervalMs, 20, 1000, 100);
  const settleMs = integer(options.settleMs, 100, 30_000, 3000);
  const maxAgeMs = integer(options.maxAgeMs, 20, 2000, 500);
  if (!driver || typeof driver.screenElements !== 'function' ||
      typeof driver.viewport !== 'function' || typeof driver.observeTestId !== 'function') throw new StableSwitchError('unsupported_operation', false);

  const id = options.id;
  const screenElements = driver.screenElements.bind(driver);
  const checked = async (c: TargetContext, touched = false) => {
    const handles = await driver.observeTestId(id, c);
    if (!Array.isArray(handles)) throw new StableSwitchError('invalid_property', touched);
    if (handles.length === 0) throw new StableSwitchError('missing_control', touched);
    if (handles.length > 1) throw new StableSwitchError('ambiguous_control', touched);
    const value: unknown = await handles[0].state('checked', c);
    if (typeof value !== 'boolean') throw new StableSwitchError('invalid_property', touched);
    return value;
  };

  context.signal.throwIfAborted();
  const size = await driver.viewport(context);
  if (!size || !coordinate(size.width) || !coordinate(size.height) || size.width <= 0 || size.height <= 0) throw new StableSwitchError('invalid_property', false);
  const screen: TargetRect = {x: 0, y: 0, width: size.width, height: size.height};
  const before = await checked(context);
  if (before === to) throw new StableSwitchError('already_in_state', false);

  // Reserve the verification bound: the wait never eats the time needed to
  // read the result of the touch.
  const started = Date.now();
  const waitEnd = Math.min(started + settleMs, context.deadlineMs - verifyMs);
  let identity: {kind: string; label: string} | undefined;
  const inspect = (elements: NativeElement[], touched: boolean) => {
    if (!Array.isArray(elements)) throw new StableSwitchError('invalid_property', touched);
    const covers: TargetRect[] = [];
    const matches: NativeElement[] = [];
    for (const e of elements) {
      if (!e || typeof e !== 'object' || ![e.x, e.y, e.width, e.height].every(coordinate) ||
          typeof e.kind !== 'string' || typeof e.id !== 'string' || typeof e.label !== 'string') throw new StableSwitchError('invalid_property', touched);
      if (e.id === id && e.kind !== 'Keyboard') matches.push(e);
      else if (e.kind === 'Keyboard' || occluders.includes(e.id)) covers.push(rectOf(e));
    }
    if (matches.length === 0) throw new StableSwitchError('missing_control', touched);
    if (matches.length > 1) throw new StableSwitchError('ambiguous_control', touched);
    const control = matches[0];
    if (identity === undefined) {
      if (control.kind !== 'Switch') throw new StableSwitchError('changed_identity', touched);
      identity = {kind: control.kind, label: control.label};
    } else if (control.kind !== identity.kind || control.label !== identity.label) throw new StableSwitchError('changed_identity', touched);
    return {control, covers};
  };
  let window: TargetRect[] = [];
  let reads = 0;
  // A read bounded by `end` as well as the caller's context. A read our own
  // bound cut short is reported as `expired`, never as a device failure.
  const bounded = async <T>(end: number, expired: StableSwitchError, read: (c: TargetContext) => Promise<T>): Promise<T> => {
    context.signal.throwIfAborted();
    if (Date.now() >= end) throw expired;
    const c = {signal: AbortSignal.any([context.signal, AbortSignal.timeout(Math.max(1, end - Date.now()))]), deadlineMs: end};
    let value: T;
    try { value = await read(c); } catch (error) {
      context.signal.throwIfAborted();
      // The timeout can fire just before Date.now() reaches the deadline.
      if (c.signal.aborted || Date.now() >= end) throw expired;
      throw error;
    }
    context.signal.throwIfAborted();
    if (c.signal.aborted || Date.now() >= end) throw expired;
    return value;
  };
  const unstable = () => new StableSwitchError('geometry_unstable', false);
  for (;;) {
    const readStarted = Date.now();
    const elements = await bounded(waitEnd, unstable(), screenElements);
    reads++;
    const {control, covers} = inspect(elements, false);
    const current = rectOf(control);
    if (current.width <= 0 || current.height <= 0) throw new StableSwitchError('invalid_property', false);
    // Every read in the window agrees with every other: a slow drift of
    // `tolerance` per read never adds up to a stable result.
    window = window.every(r => near(r, current, tolerance)) ? [...window, current].slice(-stableReads) : [current];
    if (window.length >= stableReads) {
      if (typeof control.enabled !== 'boolean') throw new StableSwitchError('invalid_property', false);
      if (to !== undefined && !control.enabled) throw new StableSwitchError('disabled_control', false);
      const inside = current.x >= 0 && current.y >= 0 && current.x + current.width <= screen.width && current.y + current.height <= screen.height;
      if (!inside || covers.some(r => overlaps(r, current))) throw new StableSwitchError('occluded', false);
      // The state may have changed while we waited (the app, a sync, a stray
      // gesture). A touch would then set the opposite of `to`.
      if (await bounded(waitEnd, unstable(), checked) !== before) throw new StableSwitchError('state_changed', false);
      const ensureFresh = () => {
        context.signal.throwIfAborted();
        if (Date.now() >= waitEnd) throw unstable();
        if (Date.now() - readStarted > maxAgeMs) throw new StableSwitchError('stale_geometry', false);
      };
      const reading = {rect: current, enabled: control.enabled, checked: before, reads, waitedMs: Date.now() - started};
      const verify = async (end: number, expired: StableSwitchError) => {
        const value = await bounded(end, expired, c => checked(c, true));
        // A row can be replaced while keeping its identifier and checked state.
        const elements = await bounded(end, expired, screenElements);
        inspect(elements, true);
        return value;
      };
      return {reading, verify, intervalMs, ensureFresh};
    }
    await delay(Math.max(0, Math.min(intervalMs, waitEnd - Date.now())), undefined, {signal: context.signal});
  }
}
