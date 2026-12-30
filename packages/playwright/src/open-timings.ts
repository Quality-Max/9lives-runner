import type {SetupPhase} from './target-setup';

/** The parts of the native Android `launch` phase, in order. Local only: the
 * receipt keeps the single `launch` phase. */
export const launchParts = ['settle', 'start', 'late-frame'] as const;
export type LaunchPart = typeof launchParts[number];

// One open per driver. Repeated phases (e.g. APK verification) accumulate.
// Only fixed keys and durations leave the clock, never command output.
export class OpenTimings<Part extends string = SetupPhase> {
  private phase?: Part;
  private since = 0;
  private readonly totals: Partial<Record<Part, number>> = {};

  constructor(private readonly now = () => performance.now()) {}

  private record(phase?: Part) {
    const time = Math.round(this.now());
    if (this.phase) {
      this.totals[this.phase] = (this.totals[this.phase] ?? 0) + time - this.since;
    }
    this.phase = phase;
    this.since = time;
  }

  enter(phase: Part) { this.record(phase); }
  finish() { this.record(); }
  snapshot() { return {...this.totals}; }
}
