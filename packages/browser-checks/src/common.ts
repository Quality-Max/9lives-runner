import { createHash } from 'node:crypto';
import { mkdir, readFile, realpath, stat, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { createRequire } from 'node:module';
import path from 'node:path';
import { assertNodeRunsPlaywright, browserInstallCommand, playwrightCommand } from './doctor';
import type { Browser, BrowserContext, BrowserType, Page, Request, Response, Route } from 'playwright';
import type { MeasuredDocument } from './coverage';
import type { RuleId } from './rules';
import { SAFE_REJECTION, assertSafeNetworkUrl, type NetworkPolicyOptions } from './network-policy';
import { startPolicyProxy } from './policy-proxy';

export type Viewport = {
  width: number;
  height: number;
};

export type Severity = 'critical' | 'high' | 'medium' | 'low' | 'info';

export type Finding = {
  severity: Severity;
  category: string;
  /** The kind of problem, the same on every page. Results written before it existed have none. */
  rule: RuleId;
  /** This occurrence of the rule, comparable between scans of the same page. */
  instance?: string;
  /** What `instance` is made from. Removed before a finding is returned. */
  key?: Array<string | undefined>;
  message: string;
  evidence?: unknown;
  url?: string;
  /**
   * Distinct URLs a grouped finding was observed on, in order of first sight
   * and capped at `MAX_GROUPED_URLS`. Replaces `url` when one page-wide
   * behaviour was seen on several URLs; see `dedupeFindings`.
   */
  urls?: string[];
  /** Distinct URLs the cap left out of `urls`. Absent means none. */
  omittedUrls?: number;
  selector?: string;
  suggestion?: string;
  /** Copy-paste, verifiable reproduction step (curl one-liner or DevTools steps). */
  repro?: string;
  /** How many times this exact finding was observed. Absent means once. */
  occurrences?: number;
  /**
   * Fingerprint of the finding as it is worded, the only identity in results
   * saved before `rule` and `instance` existed. See `findingFingerprint`.
   */
  id?: string;
};

export const SEVERITY_RANK: Record<Severity, number> = {
  critical: 0,
  high: 1,
  medium: 2,
  low: 3,
  info: 4,
};

export type Grade = 'A' | 'B' | 'C' | 'D' | 'F';

/** Points each finding costs the score, by severity. Charged once per deduplicated finding. */
export const SEVERITY_WEIGHTS: Readonly<Record<Severity, number>> = {
  critical: 35,
  high: 20,
  medium: 10,
  low: 4,
  info: 0,
};

/** The lowest score each grade starts at. A score below D is an F. */
export const GRADE_THRESHOLDS: Readonly<Record<Grade, number>> = { A: 90, B: 75, C: 60, D: 40, F: 0 };

export function gradeFromScore(score: number): Grade {
  for (const grade of ['A', 'B', 'C', 'D'] as const) {
    if (score >= GRADE_THRESHOLDS[grade]) return grade;
  }
  return 'F';
}

export type Scoring = {
  /** The score is `scale.max` minus the summed weights of the findings, never below `scale.min`. */
  scale: { min: number; max: number };
  weights: Record<Severity, number>;
  /** The lowest score each grade starts at. */
  grades: Record<Grade, number>;
  grade: Grade;
  /** The same rule in one sentence, for a reader who has only the JSON. */
  formula: string;
};

/**
 * Say how a score was reached, next to the number.
 *
 * A bare `score: 0` on a page with no critical or high finding read as a
 * broken scan in a field report; it was ten medium accessibility findings at
 * ten points each. The scale, the weights and the grade cut-offs appeared
 * nowhere in the output, so checking the number meant finding this file. They
 * travel with the result instead, and the Markdown report prints them.
 */
export function describeScoring(score: number): Scoring {
  return {
    scale: { min: 0, max: 100 },
    weights: { ...SEVERITY_WEIGHTS },
    grades: { ...GRADE_THRESHOLDS },
    grade: gradeFromScore(score),
    formula: '100 minus the weight of every finding after deduplication, floored at 0',
  };
}

export const DEFAULT_VIEWPORT: Viewport = { width: 1366, height: 900 };

export function validateHttpUrl(url: string): string {
  const parsed = new URL(url);
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('URL must use http or https');
  }
  return parsed.toString();
}

type PlaywrightModule = Pick<typeof import('playwright'), 'chromium' | 'firefox' | 'webkit'>;

/**
 * Load the project's own Playwright installation.
 *
 * The 9l binary runs these checks from an embedded copy outside the project,
 * so Playwright is resolved from the working directory, where `9l` was started,
 * exactly as a test run uses the project's installation. `@playwright/test`
 * re-exports the browser types for projects that only install the test runner.
 */
export function loadPlaywright(root = process.cwd()): PlaywrightModule {
  assertNodeRunsPlaywright(root);
  // The package's own installation is the fallback for its tests and other
  // callers in this repository.
  for (const load of [createRequire(path.join(root, 'package.json')), require]) {
    for (const name of ['playwright', '@playwright/test']) {
      let resolved: string;
      try {
        resolved = load.resolve(name);
      } catch {
        continue;
      }
      return load(resolved) as PlaywrightModule;
    }
  }
  throw new Error('Playwright is not installed in this project. Run 9l doctor in the project directory for the exact install commands.');
}

export function browserType(name = 'chromium'): BrowserType {
  const playwright = loadPlaywright();
  if (name === 'firefox') return playwright.firefox;
  if (name === 'webkit') return playwright.webkit;
  return playwright.chromium;
}

// Roles a user operates or must be able to identify. A nameless one of these is
// exactly what an accessibility tree should surface, so it is flagged rather
// than dropped.
export const ROLES_REQUIRING_A_NAME: ReadonlySet<string> = new Set([
  'alertdialog',
  'application',
  'button',
  'checkbox',
  'columnheader',
  'combobox',
  'dialog',
  'doc-backlink',
  'doc-biblioentry',
  'doc-biblioref',
  'doc-glossref',
  'doc-noteref',
  'doc-pagebreak',
  'doc-part',
  'graphics-document',
  'graphics-symbol',
  'grid',
  'heading',
  'img',
  'link',
  'listbox',
  'marquee',
  'menuitem',
  'menuitemcheckbox',
  'menuitemradio',
  'meter',
  'option',
  'progressbar',
  'radio',
  'radiogroup',
  'region',
  'rowheader',
  'searchbox',
  'slider',
  'spinbutton',
  'switch',
  'tab',
  'table',
  'tabpanel',
  'textbox',
  'tooltip',
  'tree',
  'treegrid',
  'treeitem',
]);

/**
 * Replace Playwright's missing-browser banner with the command that fixes it.
 *
 * The browser comes from the project's own Playwright, so the install command
 * is the project's: run in the directory 9l was started in, it installs the
 * build that Playwright version needs.
 */
export function missingBrowserError(error: unknown, browserName: string): Error | undefined {
  const message = error instanceof Error ? error.message : String(error);
  if (!/Executable doesn't exist/.test(message)) return undefined;
  return new Error(
    `The ${browserName} build for this project's Playwright is not installed. ` +
      `Install the matching build with: ${browserInstallCommand(browserName)}. ` +
      `On Linux, if system libraries are missing, rerun the same command with --with-deps.`
  );
}

/**
 * Say why an installed browser did not start, without Playwright's launch log.
 *
 * That log holds local paths and a page of launch arguments, and names no next
 * step. The cause is read from it and only a shared-library file name is kept.
 */
export function browserLaunchError(error: unknown, browserName: string): Error {
  const message = error instanceof Error ? error.message : String(error);
  const install = browserInstallCommand(browserName);
  const library = /error while loading shared libraries: (lib[\w.+-]{1,80})/.exec(message)?.[1];
  if (library || /missing dependencies to run browsers/i.test(message)) {
    return new Error(
      `The installed ${browserName} cannot start because system libraries are missing${library ? ` (${library})` : ''}. ` +
        `On Linux, install them with: ${install.replace(' install ', ' install --with-deps ')}.`
    );
  }
  if (/\bspawn [^\n]*\b(?:EACCES|EPERM)\b/.test(message)) {
    return new Error(
      `The operating system denied starting the installed ${browserName}. ` +
        'Check that its files are executable and that no sandbox or security policy blocks it, then run 9l doctor.'
    );
  }
  return new Error(
    `The installed ${browserName} did not start; its files may be damaged or built for another system. ` +
      `Reinstall the matching build with: ${install.replace(' install ', ' install --force ')}.`
  );
}

export class DeniedAccessError extends Error {}

/** A page that answered 401 or 403: nothing about the requested page was observed. */
export function deniedAccessError(status: number, authenticated: boolean): DeniedAccessError {
  const denied = `The target denied access (HTTP ${status}), so the requested page was not checked.`;
  const save = playwrightCommand('open --save-storage=<file> <url>');
  return new DeniedAccessError(
    authenticated
      ? `${denied} The supplied storage state may have expired or lack permission for this page. Sign in again and save a new one: ${save}.`
      : `${denied} If it needs a login, sign in once and save the session inside the working directory: ${save}. ` +
          'Then pass --storage-state <file> --acknowledge-private-content (MCP: storage_state_path and acknowledge_private_content:true). Keep that file out of version control.'
  );
}

/** Why a navigation got no page. Never echoes the URL, its query or Playwright's call log. */
function navigationError(error: unknown): Error {
  const message = error instanceof Error ? error.message : '';
  const unreachable = 'Target could not be reached.';
  if (error instanceof Error && error.name === 'TimeoutError') {
    return new Error(`${unreachable} It did not finish loading within 30 seconds. Check that the application has finished starting and responds at this URL.`);
  }
  if (/Download is starting/.test(message)) {
    return new Error('The target answered with a file download, not a page. Use the URL of a page that a browser displays.');
  }
  if (/net::ERR_CERT_/.test(message)) {
    return new Error(`${unreachable} Its TLS certificate is not trusted. Use a certificate this machine trusts, or the application's http:// URL for local development.`);
  }
  if (/net::ERR_SSL_/.test(message)) {
    return new Error(`${unreachable} The TLS handshake failed. Check whether this port serves http:// rather than https://.`);
  }
  if (/net::ERR_|NS_ERROR_|Navigation failed/.test(message)) {
    return new Error(
      `${unreachable} Start the application and check its URL and published port. ` +
        'A redirect to a private address, or to another local origin or port, is also refused; open that address directly.'
    );
  }
  return new Error('The browser could not load the target. Check that its URL opens in a browser, then try again.');
}

/** Runs one navigation of the page under check; every failure has a fixed message. */
export type LoadDocument = (navigate: () => Promise<Response | null>) => Promise<Response | null>;

/**
 * Refuse to report on a main document that answered 401 or 403.
 *
 * Checking the first load alone is not enough: a scan reloads the page, and a
 * session or a rate limit can end in between. The status also has to come from
 * the response itself, because a denied answer can end the navigation with an
 * unrelated error (a download, or a timeout on a body that never ends).
 *
 * Only the main frame's document counts. Denied frames, subresources and
 * checked links stay findings of the page that was loaded.
 */
function watchDocumentAccess(page: Page, authenticated: boolean): { load: LoadDocument; assertPermitted: () => void } {
  const isDenied = (status: number) => status === 401 || status === 403;
  const withoutHash = (url: string) => url.replace(/#.*$/, '');
  let loading: { first?: Request; deny: (error: Error) => void } | undefined;
  let latest: { status: number; url: string } | undefined;
  let displayed: number | undefined;

  // A navigation the page started itself counts once its document is shown;
  // one that is not shown, such as a refused download, leaves the page as it was.
  const noteDisplayed = () => {
    if (latest && isDenied(latest.status) && withoutHash(page.url()) === withoutHash(latest.url)) displayed ??= latest.status;
  };
  page.on('response', (response) => {
    const request = response.request();
    if (!request.isNavigationRequest()) return;
    try {
      if (request.frame() !== page.mainFrame()) return;
    } catch {
      return; // A navigation without a frame yet belongs to another page.
    }
    let first = request;
    for (let previous = first.redirectedFrom(); previous; previous = first.redirectedFrom()) first = previous;
    latest = { status: response.status(), url: response.url() };
    if (loading) {
      loading.first ??= first;
      if (loading.first === first && isDenied(latest.status)) loading.deny(deniedAccessError(latest.status, authenticated));
    }
    noteDisplayed();
  });
  page.on('framenavigated', (frame) => {
    if (frame === page.mainFrame()) noteDisplayed();
  });

  const assertPermitted = () => {
    if (displayed !== undefined) throw deniedAccessError(displayed, authenticated);
  };
  return {
    assertPermitted,
    async load(navigate) {
      const denied = new Promise<never>((_resolve, reject) => {
        loading = { deny: reject };
      });
      denied.catch(() => undefined);
      const navigation = navigate();
      navigation.catch(() => undefined);
      try {
        const response = await Promise.race([navigation, denied]);
        if (response && isDenied(response.status())) throw deniedAccessError(response.status(), authenticated);
        assertPermitted();
        return response;
      } catch (error) {
        throw error instanceof DeniedAccessError ? error : navigationError(error);
      } finally {
        loading = undefined;
      }
    },
  };
}

/**
 * The bare refusal names no next step. It covers both a name that did not
 * resolve and one that resolved privately, and has to keep reading the same
 * for both, so the advice covers both too and discloses neither.
 */
function withDestinationAdvice(error: unknown): unknown {
  if (!(error instanceof Error) || error.message !== SAFE_REJECTION) return error;
  return new Error(
    `${SAFE_REJECTION} The host did not resolve, or it is a private or reserved address. Check its spelling. ` +
      'For an application on this machine use http://localhost:<port> with --allow-private-network (MCP: allow_private_network:true).'
  );
}

export function browserContextOptions(viewport?: Viewport) {
  return { viewport: viewport ?? DEFAULT_VIEWPORT, serviceWorkers: 'block' as const };
}

export async function withPage<T>(
  options: {
    url: string;
    viewport?: Viewport;
    browser?: 'chromium' | 'firefox' | 'webkit';
    headed?: boolean;
    allowPrivateNetwork?: boolean;
    storageStatePath?: string;
    acknowledgePrivateContent?: boolean;
    intercept?: RequestInterceptor;
  },
  fn: (page: Page, browser: Browser, load: LoadDocument, response: Response | null) => Promise<T>
): Promise<T> {
  const initialUrl = await assertSafeNetworkUrl(options.url, { allowPrivateNetwork: options.allowPrivateNetwork }).catch((error) => {
    throw withDestinationAdvice(error);
  });
  if (options.storageStatePath && options.acknowledgePrivateContent !== true) {
    throw new Error(
      'Authenticated inspection requires acknowledgePrivateContent:true because the result may contain private page content.'
    );
  }
  const storageStatePath = options.storageStatePath
    ? await resolveWorkspaceStorageStatePath(options.storageStatePath)
    : undefined;
  const browserName = options.browser ?? 'chromium';
  const launcher = browserType(browserName);
  const policy = { allowPrivateNetwork: options.allowPrivateNetwork, privateNetworkOrigin: initialUrl.origin };
  // Every connection the browser makes, redirects included, goes through the
  // policy proxy; `<-loopback>` keeps loopback destinations from bypassing it.
  const proxy = await startPolicyProxy(policy);
  let browser: Browser;
  try {
    browser = await launcher.launch({
      headless: !options.headed,
      proxy: { server: proxy.server, bypass: '<-loopback>' },
    });
  } catch (error) {
    await proxy.close();
    throw missingBrowserError(error, browserName) ?? browserLaunchError(error, browserName);
  }
  try {
    let context: BrowserContext;
    try {
      context = await browser.newContext({
        ...browserContextOptions(options.viewport),
        ...(storageStatePath ? { storageState: storageStatePath } : {}),
      });
    } catch (error) {
      if (storageStatePath) {
        throw new Error(
          'storageStatePath must contain valid Playwright storage-state JSON. ' +
            `Sign in and save a new one: ${playwrightCommand('open --save-storage=<file> <url>')}.`
        );
      }
      throw error;
    }
    await enforceBrowserNetworkPolicy(context, policy, options.intercept);
    const page = await context.newPage();
    page.setDefaultTimeout(15_000);
    const { load, assertPermitted } = watchDocumentAccess(page, storageStatePath !== undefined);
    const response = await load(() => page.goto(validateHttpUrl(options.url), { waitUntil: 'domcontentloaded', timeout: 30_000 }));
    try {
      return await fn(page, browser, load, response);
    } finally {
      // Replaces a result, or an error caused by the page changing underneath
      // a check, when the document it describes was a denied one.
      assertPermitted();
    }
  } finally {
    await browser.close();
    await proxy.close();
  }
}

const MAX_STORAGE_STATE_BYTES = 10 * 1024 * 1024;

/**
 * Resolve a caller-selected workspace file without allowing reads outside the
 * workspace.
 *
 * Every caller-supplied path the server reads goes through here: the auth state,
 * and the scan baseline. A second path input reaching the filesystem on its own
 * terms is how traversal and symlink escapes get reintroduced one feature at a
 * time, so the guard takes the label rather than the check being copied.
 */
async function resolveWorkspaceFile(requestedPath: string, label: string, maxBytes: number): Promise<string> {
  if (path.isAbsolute(requestedPath)) {
    throw new Error(`${label} must be relative to the active workspace.`);
  }

  const workspaceRoot = await realpath(process.cwd());
  let resolved: string;
  try {
    resolved = await realpath(path.resolve(workspaceRoot, requestedPath));
  } catch {
    throw new Error(`${label} must name an existing workspace file.`);
  }
  assertWithin(workspaceRoot, resolved, `${label} escapes the active workspace.`);
  let metadata;
  try {
    metadata = await stat(resolved);
  } catch {
    throw new Error(`${label} must name an existing workspace file.`);
  }
  if (!metadata.isFile()) {
    throw new Error(`${label} must name a regular file.`);
  }
  if (metadata.size > maxBytes) {
    throw new Error(`${label} exceeds the ${Math.round(maxBytes / (1024 * 1024))} MB safety limit.`);
  }
  return resolved;
}

/** Resolve a caller-selected Playwright auth state without allowing reads outside the workspace. */
export async function resolveWorkspaceStorageStatePath(requestedPath: string): Promise<string> {
  return await resolveWorkspaceFile(requestedPath, 'storageStatePath', MAX_STORAGE_STATE_BYTES);
}

const MAX_BASELINE_BYTES = 10 * 1024 * 1024;

/**
 * Load a previous scan result to compare against.
 *
 * A baseline is just an earlier result, so it can be handed over inline by a
 * caller that still holds one or named as a workspace file by a pipeline that
 * persisted one. The file path is confined exactly as the auth state is.
 */
export type Baseline = {
  findings?: unknown;
  /** Where the baseline's own page was measured; see `MeasuredDocument`. */
  coverage?: { page?: { document?: MeasuredDocument } };
  /** The baseline does not record how the page was looked at, so nothing can be called fixed. */
  unrecorded?: boolean;
  /** The baseline keeps no wording, as an accepted one does. */
  wordless?: boolean;
};

export async function loadBaseline(baseline: string | Baseline): Promise<{ findings: Finding[]; document?: MeasuredDocument; unrecorded: boolean; wordless?: true }> {
  let parsed: unknown = baseline;
  if (typeof baseline === 'string') {
    const resolved = await resolveWorkspaceFile(baseline, 'baseline', MAX_BASELINE_BYTES);
    try {
      parsed = JSON.parse(await readFile(resolved, 'utf8'));
    } catch {
      throw new Error('baseline must contain the JSON result of a previous scan.');
    }
  }

  const findings = (parsed as { findings?: unknown } | null)?.findings;
  if (!Array.isArray(findings)) {
    throw new Error('baseline must contain the JSON result of a previous scan, including its findings array.');
  }
  const { coverage, unrecorded, wordless } = parsed as Baseline;
  return { findings: findings as Finding[], document: coverage?.page?.document, unrecorded: unrecorded === true, ...(wordless === true ? { wordless } : {}) };
}

/**
 * Sees each request the network policy permitted, before it is sent, and
 * returns true when it answered or ended the request itself. It must not throw.
 */
export type RequestInterceptor = (route: Route) => Promise<boolean>;

export async function enforceBrowserNetworkPolicy(
  context: Pick<BrowserContext, 'route' | 'routeWebSocket'>,
  options: NetworkPolicyOptions,
  intercept?: RequestInterceptor
): Promise<void> {
  await context.route('**/*', async (route) => {
    try {
      await assertSafeNetworkUrl(route.request().url(), options);
      if (await intercept?.(route)) return;
      await route.continue();
    } catch {
      await route.abort('blockedbyclient');
    }
  });
  await context.routeWebSocket('**/*', async (webSocket) => {
    try {
      await assertSafeNetworkUrl(webSocket.url(), options);
      webSocket.connectToServer();
    } catch {
      await webSocket.close({ code: 1008, reason: 'Blocked by local safety policy.' });
    }
  });
}

export async function writeTempFile(prefix: string, extension: string, content: string): Promise<string> {
  const dir = path.join(tmpdir(), '9lives-browser-checks');
  await mkdir(dir, { recursive: true });
  const safePrefix = prefix.replace(/[^a-zA-Z0-9_-]/g, '-').slice(0, 40) || 'artifact';
  const file = path.join(dir, `${safePrefix}-${Date.now()}-${Math.random().toString(36).slice(2)}.${extension}`);
  await writeFile(file, content, 'utf8');
  return file;
}

/** How many distinct URLs a grouped finding lists before counting the rest in `omittedUrls`. */
export const MAX_GROUPED_URLS = 5;

export type DedupeOptions = {
  /**
   * Findings that describe one page-wide behaviour rather than one URL. They
   * merge across URLs: one finding per severity, category and message, with
   * the distinct URLs in `urls` (capped at `MAX_GROUPED_URLS`, the remainder
   * counted in `omittedUrls`), no `url`, and `occurrences` for every
   * observation. Every other finding keeps its URL as part of its identity.
   */
  acrossUrls?: (finding: Finding) => boolean;
};

/**
 * Collapse repeated observations of the same problem into one finding.
 *
 * A page that fires the same doomed request three times used to produce three
 * byte-identical findings — and, because the score charges a penalty per
 * finding, one misconfigured SDK firing on every render cost 3× the identical
 * misconfiguration firing once. Findings that agree on severity, category,
 * message, URL, and selector describe one problem, so they become one finding
 * whose `occurrences` says how often it was seen. The first observation keeps
 * its evidence and repro; the count is the only thing repetition adds.
 *
 * A finding the caller marks as page-wide (`acrossUrls`) is one problem
 * whatever URL it was seen on: a router aborting superseded prefetches does so
 * for every link it prefetches, and eleven findings that differ only in URL
 * say the same thing eleven times. Those merge on message alone and list
 * their URLs instead of carrying one each.
 *
 * A finding that already has an `id` was told apart from its lookalikes by its
 * own check and only merges with the same `id`: two failed requests whose
 * display URLs match because the query was removed are two problems.
 */
export function dedupeFindings(findings: Finding[], options: DedupeOptions = {}): Finding[] {
  const byKey = new Map<string, Finding>();
  const urlsByKey = new Map<string, Set<string>>();
  for (const finding of findings) {
    const grouped = options.acrossUrls?.(finding) === true;
    const key = JSON.stringify([
      finding.severity,
      finding.category,
      finding.message,
      grouped ? null : finding.url,
      finding.selector,
      grouped,
      finding.id,
    ]);
    const existing = byKey.get(key);
    if (existing) {
      existing.occurrences = (existing.occurrences ?? 1) + 1;
    } else {
      const copy = { ...finding };
      if (grouped) delete copy.url;
      byKey.set(key, copy);
    }
    if (grouped && finding.url) {
      const urls = urlsByKey.get(key) ?? new Set<string>();
      urls.add(finding.url);
      urlsByKey.set(key, urls);
    }
  }
  for (const [key, urls] of urlsByKey) {
    const finding = byKey.get(key) as Finding;
    const distinct = Array.from(urls);
    finding.urls = distinct.slice(0, MAX_GROUPED_URLS);
    if (distinct.length > MAX_GROUPED_URLS) finding.omittedUrls = distinct.length - MAX_GROUPED_URLS;
  }
  return Array.from(byKey.values());
}

/**
 * A stable identity for a problem, so the same problem hashes the same across
 * runs and two scans can be compared by machine.
 *
 * Severity is deliberately excluded. A finding whose severity is reclassified —
 * as prefetch aborts were, from medium to info — is still the same problem, and
 * a diff that reported it as one finding fixed and another appearing would be
 * describing a change nobody made. `occurrences` is excluded for the same
 * reason: seeing a problem four times instead of three is not a different
 * problem.
 *
 * The message is compared verbatim apart from whitespace and case, which means
 * a finding that embeds a count ("6 render-blocking resources") gets a new
 * identity when that count moves. That is the conservative direction: it shows
 * up as one fixed and one new rather than silently reporting "unchanged" for a
 * finding whose text no longer matches.
 *
 * A finding grouped across URLs by `dedupeFindings` has no `url`, so its
 * identity is its category and message: the same whichever prefetch the page
 * happened to abort first, and whether it aborted three or eleven.
 */
export function findingFingerprint(finding: Pick<Finding, 'category' | 'message' | 'url' | 'selector'>): string {
  const normalize = (value: string | undefined) => (value ?? '').replace(/\s+/g, ' ').trim().toLowerCase();
  const material = JSON.stringify([
    normalize(finding.category),
    normalize(finding.message),
    normalize(finding.url),
    normalize(finding.selector),
  ]);
  return createHash('sha256').update(material).digest('hex').slice(0, 12);
}

/** Attach a fingerprint to every finding that does not already carry one. */
export function withFingerprints(findings: Finding[]): Finding[] {
  return findings.map((finding) => ({ ...finding, id: finding.id ?? findingFingerprint(finding) }));
}

export type FindingChange = {
  id: string;
  instance?: string;
  severity: Severity;
  message: string;
  previousSeverity: Severity;
  previousMessage: string;
};

export type FindingDelta = {
  fixed: Finding[];
  new: Finding[];
  unchanged: Finding[];
  /**
   * Baseline findings absent from this scan that it cannot show to be gone, for
   * example because their check did not fully run. They are neither fixed nor unchanged. Absent means none.
   */
  notCompared?: Finding[];
  /** Unchanged findings now reported with another severity, count or wording. Absent means none. */
  changed?: FindingChange[];
  /** One line a human or a CI log can read without opening the arrays. */
  verdict: string;
};

/**
 * Compare a scan against a baseline scan of the same URL.
 *
 * The workflow `scan_url` is documented for — scan, change something, scan
 * again, decide — is a comparison, and doing it by eye across two JSON blobs
 * makes "did my change introduce anything new?" depend on the reader's
 * diligence. It also blocks CI: a pipeline can gate on "new findings since
 * baseline" but not on "findingCount > 0" once known-benign findings exist.
 *
 * `covered` says whether this scan fully ran the check behind a baseline
 * finding. Without that, a check that was skipped or stopped would report all
 * of its earlier findings as fixed.
 *
 * Findings are matched by `instance`. A baseline saved before that existed is
 * matched by `id`, which lowercases paths and changes with a finding's wording.
 * Set `worded` to false for an accepted baseline without messages. In that
 * case, only a severity change counts as a change.
 */
export function diffFindings(
  current: Finding[],
  baseline: Finding[],
  covered: (finding: Finding) => boolean = () => true,
  gap = 'the check did not fully run',
  worded = true
): FindingDelta {
  const byInstance = [...current, ...baseline].every((finding) => finding.instance);
  const keyOf = (finding: Finding) => (byInstance ? finding.instance : finding.id) as string;
  const now = withFingerprints(current);
  const nowKeys = new Set(now.map(keyOf));
  const before = new Map(withFingerprints(baseline).map((finding) => [keyOf(finding), finding]));

  const fresh = now.filter((finding) => !before.has(keyOf(finding)));
  const unchanged = now.filter((finding) => before.has(keyOf(finding)));
  const absent = [...before].filter(([key]) => !nowKeys.has(key)).map(([, finding]) => finding);
  const fixed = absent.filter(covered);
  const notCompared = absent.filter((finding) => !covered(finding));
  // An address in the text differs between two previews without being a change.
  const wording = (finding: Finding) => finding.message.replace(/\b(?:https?|wss?):\/\/\S+/gi, '<url>');
  const changed = unchanged.flatMap((finding): FindingChange[] => {
    const previous = before.get(keyOf(finding)) as Finding;
    if (previous.severity === finding.severity && (!worded || wording(previous) === wording(finding))) return [];
    return [{
      id: finding.id as string,
      ...(finding.instance ? { instance: finding.instance } : {}),
      severity: finding.severity,
      message: finding.message,
      previousSeverity: previous.severity,
      previousMessage: worded ? previous.message : 'the accepted baseline keeps no wording',
    }];
  });
  const worse = changed.filter((change) => SEVERITY_RANK[change.severity] < SEVERITY_RANK[change.previousSeverity]).length;

  const count = (items: Finding[], noun: string) => `${items.length} ${noun}${items.length === 1 ? '' : 's'}`;
  const unknown = notCompared.length > 0 ? ` ${count(notCompared, 'baseline finding')} not compared: ${gap}.` : '';
  const escalated = worse > 0 ? ` ${worse} unchanged finding${worse === 1 ? ' is' : 's are'} more severe than in the baseline.` : '';
  const verdict =
    (fresh.length === 0
      ? `No new findings since baseline${fixed.length > 0 ? `; ${count(fixed, 'finding')} fixed` : ''}.`
      : `${count(fresh, 'new finding')} since baseline${fixed.length > 0 ? `, ${count(fixed, 'finding')} fixed` : ''}.`) + escalated + unknown;

  return { fixed, new: fresh, unchanged, ...(notCompared.length > 0 ? { notCompared } : {}), ...(changed.length > 0 ? { changed } : {}), verdict };
}

export function scoreFromFindings(findings: Finding[]): number {
  const penalty = findings.reduce((sum, finding) => sum + SEVERITY_WEIGHTS[finding.severity], 0);
  return Math.max(0, Math.min(100, 100 - penalty));
}

export function cssEscape(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
}

function assertWithin(root: string, candidate: string, message: string): void {
  const relative = path.relative(root, candidate);
  if (!relative || relative === '..' || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative)) {
    throw new Error(message);
  }
}
