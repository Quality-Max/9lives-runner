/**
 * What makes two findings the same problem, apart from how they are worded.
 *
 * `rule` names the kind of problem and is a constant next to the code that
 * reports it. `instance` is one occurrence of a rule: the element, request or
 * message it is about. Wording, counts, measurements and severity are in
 * neither, so a finding that only changed one of those is still recognised.
 *
 * Preview deployments serve one application from different addresses. A caller
 * declares which address stands for which application, and only a URL inside a
 * declared address is reduced to that name. Every other host stays part of the
 * instance: two hosts are never assumed to be the same application.
 *
 * Changing a rule name, or what goes into a key, changes identities in saved
 * baselines: raise `scanRules` in cmd/9l/scan_comparison.go with it.
 */
import { createHash } from 'node:crypto';
import { SEVERITY_RANK, type Finding } from './common';
import type { MeasuredDocument } from './coverage';
import { displayPath, safeUrlForDisplay } from './network-policy';
import { redactSensitiveText } from './redact';

/** An application or service, and the address this scan reaches it at. */
export type EnvironmentMapping = { name: string; base: string };

export class EnvironmentMap {
  private readonly entries: Array<{ name: string; origin: string; path: string }>;

  constructor(mappings: readonly EnvironmentMapping[] = []) {
    this.entries = mappings
      .map(({ name, base }) => {
        const url = new URL(base);
        return { name, origin: url.origin, path: url.pathname.endsWith('/') ? url.pathname : `${url.pathname}/` };
      })
      // A service nested in another one's address is the more specific answer.
      .sort((a, b) => b.path.length - a.path.length);
  }

  /** The URL without its query and fragment, by declared name where one applies. Path case is kept. */
  logicalUrl(raw: string): string {
    let url: URL;
    try {
      url = new URL(raw);
    } catch {
      return raw;
    }
    const socket = url.protocol === 'ws:' || url.protocol === 'wss:';
    const origin = `${url.protocol.replace(/^ws/, 'http')}//${url.host}`;
    const declared = this.locate(origin, url.pathname);
    if (declared) return `{${declared.project}}${socket ? 'socket:' : ''}${declared.route}`;
    url.username = '';
    url.password = '';
    url.search = '';
    url.hash = '';
    return url.toString();
  }

  private locate(origin: string, pathname: string): { project: string; route: string } | undefined {
    for (const entry of this.entries) {
      if (entry.origin !== origin) continue;
      const path = `${pathname}/` === entry.path ? entry.path : pathname;
      if (path.startsWith(entry.path)) return { project: entry.name, route: `/${path.slice(entry.path.length)}` };
    }
    return undefined;
  }

  /** Group a resource by service only if the specific resource is mapped. */
  resourceGroup(raw: string): string {
    const url = new URL(raw);
    const mapped = this.locate(url.origin, url.pathname);
    return mapped ? `{${mapped.project}}` : url.origin;
  }

  /**
   * What was measured, given the page's address after it loaded and again after
   * the last check. Undefined when both are the requested address.
   */
  measured(requested: string, loaded: string, checked: string): MeasuredDocument | undefined {
    const address = (raw: string) => {
      const url = new URL(raw);
      url.username = '';
      url.password = '';
      return url.toString().replace(/#$/, '');
    };
    const [wanted, first, last] = [requested, loaded, checked].map(address);
    if (first === wanted && last === wanted) return undefined;
    const url = new URL(last);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return { moved: true };
    // A session can be in the path as well: /login;jsessionid=...
    const pathname = displayPath(url.pathname);
    const unnamed: NonNullable<MeasuredDocument['unnamed']> = [];
    if (url.search) unnamed.push('query');
    if (url.hash) unnamed.push('fragment');
    if (pathname !== url.pathname) unnamed.push('path parameter');
    return {
      ...(this.locate(url.origin, pathname) ?? { page: safeUrlForDisplay(`${url.origin}${pathname}`) }),
      scheme: url.protocol.slice(0, -1),
      ...(unnamed.length > 0 ? { unnamed } : {}),
      ...(first !== last ? { moved: true } : {}),
    };
  }

  /** The same for every URL inside a text. */
  logicalText(text: string): string {
    return text.replace(/\b(?:https?|wss?):\/\/[^\s"'`<>]+/gi, (match, offset: number) => {
      const url = match.replace(/[.,;:)\]}]+$/, '');
      // CORS diagnostics name an origin even for a nested deployment.
      // A link or request to the root of that host is outside the mapping.
      if (/\borigin\s+['"]?$/i.test(text.slice(Math.max(0, offset - 32), offset))) {
        const outer = this.entries.filter((entry) => entry.origin === url.toLowerCase()).pop();
        if (outer && outer.path !== '/') return `{${outer.name}}origin` + match.slice(url.length);
      }
      return this.logicalUrl(url) + match.slice(url.length);
    });
  }
}

/** Whether two scans measured one document. A part that was not recorded leaves that open. */
export function sameDocument(a: MeasuredDocument | undefined, b: MeasuredDocument | undefined): boolean {
  if (!a || !b) return !a && !b;
  const open = (document: MeasuredDocument) => document.moved === true || (document.unnamed?.length ?? 0) > 0;
  return !open(a) && !open(b) && a.project === b.project && a.route === b.route && a.page === b.page && a.scheme === b.scheme;
}

/**
 * Give every finding its rule's instance fingerprint.
 *
 * A check says what its finding is about in `key`; without one it is the
 * finding's URL and selector. The key is redacted before it is hashed, so an
 * instance neither depends on a recognised credential nor lets one be guessed.
 * Findings whose keys are equal are numbered, worst first: they stay separate
 * findings, although which is which cannot be told.
 */
export function withInstances(findings: Finding[], environment: EnvironmentMap): Finding[] {
  const material = (finding: Finding) => {
    const key = finding.key ?? [finding.url && environment.logicalUrl(finding.url), finding.selector];
    return JSON.stringify([
      finding.rule,
      ...key.map((part) => (part === undefined ? null : redactSensitiveText(environment.logicalText(part)).replace(/\s+/g, ' ').trim())),
    ]);
  };
  const seen = new Map<string, number>();
  const instances = new Map<Finding, string>();
  const ordered = [...findings].sort(
    (a, b) => SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] || (a.id ?? '').localeCompare(b.id ?? '')
  );
  for (const finding of ordered) {
    const text = material(finding);
    const ordinal = (seen.get(text) ?? 0) + 1;
    seen.set(text, ordinal);
    instances.set(finding, createHash('sha256').update(ordinal === 1 ? text : `${text}#${ordinal}`).digest('hex').slice(0, 16));
  }
  return findings.map((finding) => {
    const { key: _key, ...rest } = finding;
    return { ...rest, instance: instances.get(finding) };
  });
}
