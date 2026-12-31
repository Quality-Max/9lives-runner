"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.MAX_GAP_MS = exports.HOLD_MS = void 0;
exports.settle = settle;
/** Expectations must hold together this long, so a state the page is about to leave does not count. */
exports.HOLD_MS = 500;
/** The longest a state may go unread. A longer gap could hide a change, so it restarts the hold. */
exports.MAX_GAP_MS = 250;
const POLL_MS = 50;
const monotonic = { now: () => performance.now(), sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)) };
/** Reads repeatedly for at most timeoutMs. A read that ends later is not evidence, and is not waited for. */
async function settle(read, isMet, timeoutMs, clock = monotonic) {
    const deadline = clock.now() + timeoutMs;
    const expired = clock.sleep(timeoutMs).then(() => undefined);
    let last;
    let metSince;
    while (clock.now() < deadline) {
        const started = clock.now();
        const result = await Promise.race([read().then((seen) => ({ seen })), expired]);
        const ended = clock.now();
        if (result === undefined || ended > deadline)
            break;
        const met = isMet(result.seen);
        if (!met)
            metSince = undefined;
        else if (metSince === undefined || last === undefined || ended - last.started > exports.MAX_GAP_MS)
            metSince = ended;
        else if (started - metSince >= exports.HOLD_MS)
            return { stability: 'held', last: result.seen };
        last = { seen: result.seen, met, started };
        await clock.sleep(Math.max(0, Math.min(POLL_MS, deadline - clock.now())));
    }
    // An old mismatch does not show what the page looked like at the end.
    const proven = last !== undefined && !last.met && deadline - last.started <= exports.MAX_GAP_MS;
    return { stability: proven ? 'unmet' : 'undetermined', last: last?.seen };
}
