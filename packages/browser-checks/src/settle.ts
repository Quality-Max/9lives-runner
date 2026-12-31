/** Expectations must hold together this long, so a state the page is about to leave does not count. */
export const HOLD_MS = 500;
/** The longest a state may go unread. A longer gap could hide a change, so it restarts the hold. */
export const MAX_GAP_MS = 250;
const POLL_MS = 50;

export type Clock = { now: () => number; sleep: (ms: number) => Promise<unknown> };
/**
 * `held`: met in every read for HOLD_MS. `unmet`: not met when the time ran out.
 * `undetermined`: met too late, or read too rarely, to tell.
 */
export type Settled<T> = { stability: 'held' | 'unmet' | 'undetermined'; last?: T };

const monotonic: Clock = { now: () => performance.now(), sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)) };

/** Reads repeatedly for at most timeoutMs. A read that ends later is not evidence, and is not waited for. */
export async function settle<T>(
  read: () => Promise<T>,
  isMet: (seen: T) => boolean,
  timeoutMs: number,
  clock: Clock = monotonic
): Promise<Settled<T>> {
  const deadline = clock.now() + timeoutMs;
  const expired = clock.sleep(timeoutMs).then(() => undefined);
  let last: { seen: T; met: boolean; started: number } | undefined;
  let metSince: number | undefined;
  while (clock.now() < deadline) {
    const started = clock.now();
    const result = await Promise.race([read().then((seen) => ({ seen })), expired]);
    const ended = clock.now();
    if (result === undefined || ended > deadline) break;
    const met = isMet(result.seen);
    if (!met) metSince = undefined;
    else if (metSince === undefined || last === undefined || ended - last.started > MAX_GAP_MS) metSince = ended;
    else if (started - metSince >= HOLD_MS) return { stability: 'held', last: result.seen };
    last = { seen: result.seen, met, started };
    await clock.sleep(Math.max(0, Math.min(POLL_MS, deadline - clock.now())));
  }
  // An old mismatch does not show what the page looked like at the end.
  const proven = last !== undefined && !last.met && deadline - last.started <= MAX_GAP_MS;
  return { stability: proven ? 'unmet' : 'undetermined', last: last?.seen };
}
