/**
 * What a scan actually did, next to what it found.
 *
 * "No findings" means two different things: the checks ran and found nothing,
 * or they never ran. Every requested check therefore ends as completed,
 * incomplete with a reason, or not run because the caller excluded it. This
 * module records facts only; the 9l binary turns them into a verdict.
 */
export type CheckStatus = 'completed' | 'incomplete' | 'not_run';

export type CheckCoverage = {
  check: string;
  status: CheckStatus;
  /** Why the check is not completed. */
  reason?: string;
  /** Declared bounds the check stayed within, so its result covers less than the whole page. */
  limits?: string[];
  /** For links: distinct HTTP links on the page, and how many of them max_links let the check examine. */
  total?: number;
  examined?: number;
};

/**
 * The document a scan measured, when it is not the requested address: after a
 * redirect, a script's navigation or a changed query or fragment. A 200 answer
 * can be a sign-in page, so only this tells which page the findings describe.
 */
export type MeasuredDocument = {
  /** The declared application and the route in it, or else the page's address. */
  project?: string;
  route?: string;
  page?: string;
  scheme?: string;
  /** URL parts that may choose the page. Their values are never recorded. */
  unnamed?: Array<'query' | 'fragment' | 'path parameter'>;
  /** The address changed again while the checks ran, or was no web page. */
  moved?: boolean;
};

export type ScanCoverage = {
  /** False when any requested check is incomplete. */
  complete: boolean;
  page: {
    /** The target answered with a status below 400. */
    served: boolean;
    httpStatus?: number;
    /** The load event fired. */
    loaded: boolean;
    /** The network went quiet; false for a page that keeps polling. */
    networkIdle: boolean;
    /** Absent when the requested address was measured. */
    document?: MeasuredDocument;
  };
  checks: CheckCoverage[];
};

type Outcome = Partial<Omit<CheckCoverage, 'check' | 'status'>> | void;

export class CoverageRecorder {
  private readonly entries = new Map<string, CheckCoverage>();
  private pageState: ScanCoverage['page'] = { served: false, loaded: false, networkIdle: false };

  constructor(private readonly requested: ReadonlySet<string>) {}

  page(httpStatus: number | undefined, loaded: boolean, networkIdle: boolean): void {
    this.pageState = { served: httpStatus !== undefined && httpStatus < 400, ...(httpStatus === undefined ? {} : { httpStatus }), loaded, networkIdle };
  }

  document(measured: MeasuredDocument | undefined): void {
    if (measured) this.pageState = { ...this.pageState, document: measured };
  }

  /**
   * Run one check if it was requested. A check that throws is incomplete and
   * the others still run; a returned `reason` marks it incomplete as well.
   */
  async run(check: string, body: () => Outcome | Promise<Outcome>, excluded?: string): Promise<void> {
    if (!this.requested.has(check)) return;
    if (excluded) {
      this.entries.set(check, { check, status: 'not_run', reason: excluded });
      return;
    }
    let outcome: Outcome;
    try {
      outcome = await body();
    } catch (error) {
      outcome = { reason: failureReason(error) };
    }
    const reason = outcome?.reason ?? this.pageReason(check);
    this.entries.set(check, { check, status: reason ? 'incomplete' : 'completed', ...outcome, ...(reason ? { reason } : {}) });
  }

  /** Whether the check looked at everything, so an absent finding is really absent. */
  covers(check: string): boolean {
    const entry = this.entry(check);
    return entry.status === 'completed' && (entry.total === undefined || entry.examined === entry.total);
  }

  result(): ScanCoverage {
    const checks = Array.from(this.requested, (check) => this.entry(check));
    return { complete: checks.every((entry) => entry.status !== 'incomplete'), page: this.pageState, checks };
  }

  private entry(check: string): CheckCoverage {
    return this.entries.get(check) ?? { check, status: this.requested.has(check) ? 'incomplete' : 'not_run', reason: 'the check never started' };
  }

  /** A check of an error page, or of a page that never loaded, did not check the requested page. */
  private pageReason(check: string): string | undefined {
    const { served, httpStatus, loaded } = this.pageState;
    if (!served) return httpStatus === undefined ? 'the page load returned no response' : `the target answered HTTP ${httpStatus}`;
    // The response headers are final before the page loads.
    if (!loaded && check !== 'security_headers') return 'the page did not finish loading in 30 seconds';
    return undefined;
  }
}

/** Name the kind of failure only: an error message can quote page content or URLs. */
function failureReason(error: unknown): string {
  const name = error instanceof Error ? error.name : '';
  const message = error instanceof Error ? error.message : '';
  if (name === 'TimeoutError') return 'the check timed out';
  if (/crashed|has been closed|Target closed/i.test(message)) return 'the page closed or crashed during the check';
  if (/context was destroyed|navigation/i.test(message)) return 'the page navigated away during the check';
  return 'the check stopped with an error';
}
