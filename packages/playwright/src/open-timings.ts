import type {SetupPhase} from './target-setup';

// One open per driver. Repeated phases (e.g. APK verification) accumulate.
// Only fixed keys and durations leave the clock, never command output.
export class OpenTimings {
  private phase?: SetupPhase;
  private since = 0;
  private readonly totals: Partial<Record<SetupPhase, number>> = {};

  constructor(private readonly now = () => performance.now()) {}

  private record(phase?: SetupPhase) {
    const time = Math.round(this.now());
    if (this.phase) {
      this.totals[this.phase] = (this.totals[this.phase] ?? 0) + time - this.since;
    }
    this.phase = phase;
    this.since = time;
  }

  enter(phase: SetupPhase) { this.record(phase); }
  finish() { this.record(); }
  snapshot() { return {...this.totals}; }
}
