import type { Locator, Page, Request, Route } from 'playwright';
import { browserContextOptions, DEFAULT_VIEWPORT, type RequestInterceptor, type Viewport, withPage } from './common';
import { safeUrlForDisplay } from './network-policy';
import { redactSensitiveText } from './redact';
import { settle, type Settled } from './settle';

/**
 * One declared fault and what the page showed under it. Go validates the
 * scenario before this runs and decides the verdict afterwards; this file only
 * injects, acts and reports what it saw. It never says that anything passed.
 */
export type Fault = {
  kind: 'status' | 'empty' | 'abort' | 'delay';
  method: string;
  /** The origin of the page unless the scenario names another one. */
  origin?: string;
  /** An exact path, or a prefix when it ends with `*`. */
  path: string;
  status?: number;
  body?: string;
  delayMs?: number;
  /** At most this many injections; later matches reach the server. */
  times?: number;
};

export type Target = { role?: string; name?: string; label?: string; testId?: string; text?: string };
export type Step = { action: 'fill' | 'click'; target: Target; value?: string };
export type ExpectedState = 'visible' | 'hidden' | 'enabled' | 'disabled' | 'value' | 'text';
export type Expectation = { target: Target; state: ExpectedState; value?: string };

export type FaultScenarioArgs = {
  url: string;
  viewport?: Viewport;
  allowPrivateNetwork?: boolean;
  fault: Fault;
  steps: Step[];
  expect: Expectation[];
  recovery?: { steps: Step[]; expect: Expectation[] };
  timeoutMs: number;
};

export type Observed =
  | 'visible' | 'hidden' | 'absent' | 'enabled' | 'disabled' | 'matches' | 'differs'
  /** Several elements fit the target, or it could not be read: not evidence. */
  | 'ambiguous' | 'unreadable';

export type RequestOutcome = 'injected' | 'passed_through' | 'after_lift' | 'unfinished';

export type FaultEvidence = {
  page: { httpStatus?: number };
  /** Why the scenario ended before its expectations were read. */
  stopped?: 'page_not_served' | 'step_failed' | 'no_match' | 'recovery_step_failed';
  stepsCompleted: number;
  requests: {
    matched: number;
    injected: number;
    passedThrough: number;
    afterLift: number;
    samples: Array<{ method: string; url: string; resourceType: string; outcome: RequestOutcome }>;
  };
  /** In the order of the declared expectations; empty when they were not read. */
  observed: Observed[];
  /** Whether the group held; absent when it was not read. */
  stability?: Group['stability'];
  recovery?: { stepsCompleted: number } & Partial<Group> & { observed: Observed[] };
  notes: { pageErrors: number; noText: boolean };
};

const READ_TIMEOUT_MS = 1_000;
const MAX_SAMPLES = 20;
const MAX_URL_LENGTH = 512;

/** What a sample can say about a request; Go accepts no other. A type not listed here is reported as other. */
const RESOURCE_TYPES: ReadonlySet<string> = new Set([
  'stylesheet', 'image', 'media', 'font', 'script', 'texttrack', 'xhr', 'fetch', 'eventsource', 'manifest', 'beacon', 'ping', 'cspreport', 'other',
]);

/**
 * The URL of a request without its query and credentials. Go derives the same
 * text from the declared fault (internal/faults/sample.go) and refuses another;
 * testdata/faults/sample-urls.json holds both to it.
 */
export function sampleUrl(raw: string): string {
  // safeUrlForDisplay treats a placeholder token such as "stub" differently. With
  // the prefix no token is one, so all are redacted alike.
  const url = safeUrlForDisplay(raw.replace(/(\/array\/)(?=[^/\s'"`<>]+\/config\b)/g, '$1-'));
  return redactSensitiveText(url).slice(0, MAX_URL_LENGTH);
}

/** Injects one fault into the requests that match it, after the network policy permitted them. */
export class FaultInjector {
  readonly requests: FaultEvidence['requests'] = { matched: 0, injected: 0, passedThrough: 0, afterLift: 0, samples: [] };
  private started = 0;
  private lifted = false;
  private stop!: () => void;
  private readonly stopped = new Promise<void>((resolve) => (this.stop = resolve));
  private first!: () => void;
  private readonly applied = new Promise<void>((resolve) => (this.first = resolve));

  constructor(private readonly fault: Fault, private readonly origin: string) {}

  readonly intercept: RequestInterceptor = async (route) => {
    const request = route.request();
    if (!this.matches(request)) return false;
    this.requests.matched += 1;
    const sample = {
      method: request.method(),
      url: sampleUrl(request.url()),
      resourceType: RESOURCE_TYPES.has(request.resourceType()) ? request.resourceType() : 'other',
      outcome: 'unfinished' as RequestOutcome,
    };
    if (this.requests.samples.length < MAX_SAMPLES) this.requests.samples.push(sample);
    if (this.lifted) {
      this.requests.afterLift += 1;
      sample.outcome = 'after_lift';
      return false;
    }
    if (this.fault.times !== undefined && this.started >= this.fault.times) {
      this.requests.passedThrough += 1;
      sample.outcome = 'passed_through';
      return false;
    }
    this.started += 1;
    const handled = await this.inject(route, () => {
      this.requests.injected += 1;
      sample.outcome = 'injected';
      this.first();
    });
    return handled;
  };

  /** Requests from here on reach the server, which is what a recovery needs. */
  lift(): void {
    this.lifted = true;
  }

  /** Ends held requests without touching them; the browser is about to close. */
  close(): void {
    this.stop();
  }

  async waitForInjection(timeoutMs: number): Promise<boolean> {
    let timer: NodeJS.Timeout | undefined;
    const timeout = new Promise<void>((resolve) => (timer = setTimeout(resolve, timeoutMs)));
    await Promise.race([this.applied, timeout]);
    clearTimeout(timer);
    return this.requests.injected > 0;
  }

  /** Documents are never replaced: without the page there is no recovery to observe. */
  private matches(request: Request): boolean {
    if (request.isNavigationRequest() || request.method() !== this.fault.method) return false;
    const url = new URL(request.url());
    if (url.origin !== (this.fault.origin ?? this.origin)) return false;
    const { path } = this.fault;
    return path.endsWith('*') ? url.pathname.startsWith(path.slice(0, -1)) : url.pathname === path;
  }

  /** Counts an injection only once the browser accepted it. Never throws: the caller would abort the route. */
  private async inject(route: Route, applied: () => void): Promise<boolean> {
    try {
      switch (this.fault.kind) {
        case 'status':
          await route.fulfill({ status: this.fault.status, contentType: 'application/json', body: '{}' });
          break;
        case 'empty':
          await route.fulfill({ status: 200, contentType: 'application/json', body: this.fault.body ?? '' });
          break;
        case 'abort':
          await route.abort('failed');
          break;
        case 'delay':
          return await this.delay(route, applied);
      }
      applied();
    } catch {
      await route.abort('failed').catch(() => undefined);
    }
    return true;
  }

  /**
   * Holds the request, then lets it reach the server. A page that gives up
   * earlier, with its own timeout, has met the delay too.
   */
  private async delay(route: Route, applied: () => void): Promise<boolean> {
    const request = route.request();
    const page = request.frame().page();
    let gaveUp!: () => void;
    const abandoned = new Promise<'abandoned'>((resolve) => (gaveUp = () => resolve('abandoned')));
    const onFailed = (failed: Request) => {
      if (failed === request) gaveUp();
    };
    page.on('requestfailed', onFailed);
    let timer: NodeJS.Timeout | undefined;
    const held = new Promise<'held'>((resolve) => (timer = setTimeout(() => resolve('held'), this.fault.delayMs)));
    const outcome = await Promise.race([held, abandoned, this.stopped.then(() => 'stopped' as const)]);
    clearTimeout(timer);
    page.off('requestfailed', onFailed);
    if (outcome === 'stopped') return true;
    if (outcome === 'held') await route.continue();
    else await route.abort('failed').catch(() => undefined);
    applied();
    return true;
  }
}

function locate(page: Page, target: Target): Locator {
  if (target.role !== undefined) {
    return page.getByRole(target.role as Parameters<Page['getByRole']>[0], target.name === undefined ? {} : { name: target.name, exact: true });
  }
  if (target.label !== undefined) return page.getByLabel(target.label, { exact: true });
  if (target.testId !== undefined) return page.getByTestId(target.testId);
  return page.getByText(target.text ?? '', { exact: true });
}

const collapse = (value: string) => value.replace(/\s+/g, ' ').trim();

async function observe(page: Page, expectation: Expectation): Promise<Observed> {
  try {
    const all = locate(page, expectation.target);
    const count = await all.count();
    if (count === 0) return 'absent';
    if (count > 1) {
      if (expectation.state !== 'hidden' || count > MAX_SAMPLES) return 'ambiguous';
      for (let index = 0; index < count; index += 1) {
        if (await all.nth(index).isVisible()) return 'visible';
      }
      return 'hidden';
    }
    if (!(await all.isVisible())) return 'hidden';
    const read = { timeout: READ_TIMEOUT_MS };
    switch (expectation.state) {
      case 'visible':
      case 'hidden':
        return 'visible';
      case 'enabled':
      case 'disabled':
        return (await all.isEnabled(read)) ? 'enabled' : 'disabled';
      case 'value':
        return (await all.inputValue(read)) === expectation.value ? 'matches' : 'differs';
      case 'text':
        return collapse((await all.textContent(read)) ?? '').includes(collapse(expectation.value ?? '')) ? 'matches' : 'differs';
    }
  } catch {
    return 'unreadable';
  }
}

export function isMet(state: ExpectedState, observed: Observed): boolean {
  if (state === 'hidden') return observed === 'hidden' || observed === 'absent';
  if (state === 'value' || state === 'text') return observed === 'matches';
  return observed === state;
}

type Group = { observed: Observed[]; stability: Settled<unknown>['stability'] };

/** Reads the group together until it held, or its time ran out. */
async function check(page: Page, expectations: Expectation[], timeoutMs: number): Promise<Group> {
  const { stability, last } = await settle(
    () => Promise.all(expectations.map((expectation) => observe(page, expectation))),
    (seen) => expectations.every((expectation, index) => isMet(expectation.state, seen[index])),
    timeoutMs
  );
  return { stability, observed: last ?? expectations.map(() => 'unreadable') };
}

/** Performs the steps in order and returns how many completed. */
async function perform(page: Page, steps: Step[], timeout: number): Promise<number> {
  for (const [index, step] of steps.entries()) {
    try {
      const target = locate(page, step.target);
      if (step.action === 'fill') await target.fill(step.value ?? '', { timeout });
      else await target.click({ timeout });
    } catch {
      return index;
    }
  }
  return steps.length;
}

/** A copy: a held request can still end while the browser closes. */
const snapshot = (evidence: FaultEvidence): FaultEvidence => structuredClone(evidence);

export async function runFaultScenario(args: FaultScenarioArgs): Promise<FaultEvidence> {
  const injector = new FaultInjector(args.fault, new URL(args.url).origin);
  const evidence: FaultEvidence = {
    page: {},
    stepsCompleted: 0,
    requests: injector.requests,
    observed: [],
    notes: { pageErrors: 0, noText: false },
  };
  const { viewport } = browserContextOptions(args.viewport ?? DEFAULT_VIEWPORT);
  return await withPage(
    { url: args.url, viewport, allowPrivateNetwork: args.allowPrivateNetwork, intercept: injector.intercept },
    async (page, _browser, _load, response) => {
      page.on('pageerror', () => (evidence.notes.pageErrors += 1));
      try {
        if (response) evidence.page.httpStatus = response.status();
        if (!response?.ok()) return snapshot({ ...evidence, stopped: 'page_not_served' as const });

        evidence.stepsCompleted = await perform(page, args.steps, args.timeoutMs);
        if (evidence.stepsCompleted < args.steps.length) return snapshot({ ...evidence, stopped: 'step_failed' as const });
        if (!(await injector.waitForInjection(args.timeoutMs + (args.fault.delayMs ?? 0)))) {
          return snapshot({ ...evidence, stopped: 'no_match' as const });
        }
        Object.assign(evidence, await check(page, args.expect, args.timeoutMs));
        evidence.notes.noText = await page
          .locator('body')
          .innerText({ timeout: READ_TIMEOUT_MS })
          .then((text) => text.trim() === '', () => false);

        // Recovering from a state that was not the declared one proves nothing.
        if (!args.recovery || evidence.stability !== 'held') return snapshot(evidence);
        injector.lift();
        evidence.recovery = { stepsCompleted: await perform(page, args.recovery.steps, args.timeoutMs), observed: [] };
        if (evidence.recovery.stepsCompleted < args.recovery.steps.length) {
          return snapshot({ ...evidence, stopped: 'recovery_step_failed' as const });
        }
        Object.assign(evidence.recovery, await check(page, args.recovery.expect, args.timeoutMs));
        return snapshot(evidence);
      } finally {
        injector.close();
      }
    }
  );
}
