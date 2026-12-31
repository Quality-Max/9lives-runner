import {
  type Finding,
  type FindingDelta,
  ROLES_REQUIRING_A_NAME,
  type Scoring,
  type Severity,
  SEVERITY_RANK,
  describeScoring,
} from './common';
import type { ScanCoverage } from './coverage';
import { formatBytes } from './checks/signals';
import type { ScanMetrics } from './scan-url';

export type ScanResult = {
  url: string;
  score: number;
  /** How `score` was reached. Optional so a result written before it existed still renders. */
  scoring?: Scoring;
  checks: string[];
  /** What ran. Optional so a result written before it existed still renders. */
  coverage?: ScanCoverage;
  findingCount: number;
  findings: Finding[];
  metrics?: ScanMetrics;
  delta?: FindingDelta;
  screenshotPath?: string;
};

const SEVERITY_EMOJI: Record<Severity, string> = {
  critical: '🔴',
  high: '🔴',
  medium: '🟠',
  low: '🟡',
  info: '🔵',
};

const GRADE_EMOJI: Record<string, string> = {
  A: '🟢',
  B: '🟢',
  C: '🟡',
  D: '🟠',
  F: '🔴',
};

const CHECK_META: Array<{ check: string; label: string; categories: string[] }> = [
  { check: 'console', label: 'Console errors', categories: ['console', 'network', 'telemetry'] },
  { check: 'links', label: 'Broken links', categories: ['links'] },
  { check: 'accessibility', label: 'Accessibility', categories: ['accessibility'] },
  { check: 'performance', label: 'Performance', categories: ['performance'] },
  { check: 'seo', label: 'SEO', categories: ['seo'] },
  { check: 'security_headers', label: 'Security headers', categories: ['security_headers'] },
  { check: 'cookies', label: 'Cookies and trackers', categories: ['cookies'] },
  { check: 'mixed_content', label: 'Mixed content', categories: ['mixed_content'] },
  { check: 'weight', label: 'Page weight', categories: ['weight'] },
];

/**
 * A text meter. Wrapped in a code span by callers so Markdown renders it in a monospace font and
 * the bars stay aligned down the column.
 */
export function meter(value: number, max: number, width: number): string {
  if (max <= 0) return '░'.repeat(width);
  const filled = Math.max(0, Math.min(width, Math.round((value / max) * width)));
  return '█'.repeat(filled) + '░'.repeat(width - filled);
}

/** The score rule in one line, so the number above it can be checked by hand. */
function scoringLine(scoring: Scoring): string {
  const weights = (['critical', 'high', 'medium', 'low', 'info'] as const)
    .map((severity) => `${scoring.weights[severity]} per ${severity}`)
    .join(', ');
  const grades = (['A', 'B', 'C', 'D'] as const).map((grade) => `${grade} ≥ ${scoring.grades[grade]}`).join(', ');
  return `Score: ${scoring.scale.max} minus ${weights} finding, floored at ${scoring.scale.min}. Grades: ${grades}, else F.`;
}

/** Whether every requested check ran, then each one that did not or ran within a limit. */
function coverageLines(coverage: ScanCoverage | undefined): string[] {
  if (!coverage) return [];
  const completed = coverage.checks.filter((entry) => entry.status === 'completed').length;
  const lines = [`**Coverage:** ${coverage.complete ? '' : '⚠️ incomplete, '}${completed} of ${coverage.checks.length} checks completed`, ''];
  const details = coverage.checks.flatMap((entry) => {
    const status = entry.status === 'completed' ? [] : [`${entry.status === 'not_run' ? 'not run' : 'incomplete'}: ${entry.reason ?? 'no reason recorded'}`];
    return [...status, ...(entry.limits ?? [])].map((detail) => `- ${entry.check}: ${inlineText(detail)}`);
  });
  if (details.length > 0) lines.push(...details, '');
  return lines;
}

/** How many findings of each kind the comparison lists by name; the rest are counted. */
const MAX_DELTA_ITEMS = 10;

/**
 * What changed since the baseline. Accepted findings are the ones the baseline
 * already had: known and still there. Those the scan could not compare are
 * listed apart, because they are not known to be fixed.
 */
function deltaLines(delta: FindingDelta | undefined): string[] {
  if (!delta) return [];
  const lines = [`**Since baseline:** ${delta.verdict}`, ''];
  const groups: Array<[string, Finding[]]> = [
    ['New', delta.new],
    ['Fixed', delta.fixed],
    ['Accepted', delta.unchanged],
    ['Not compared', delta.notCompared ?? []],
  ];
  const changed = delta.changed ?? [];
  for (const [label, items] of groups) {
    for (const item of items.slice(0, MAX_DELTA_ITEMS)) {
      lines.push(`- ${label}: ${inlineText(item.message)}${item.url ? ` (${codeSpan(item.url)})` : ''}`);
    }
    if (items.length > MAX_DELTA_ITEMS) lines.push(`- ${label}: …and ${items.length - MAX_DELTA_ITEMS} more`);
  }
  // Changed findings are accepted ones that read differently now.
  for (const item of changed.slice(0, MAX_DELTA_ITEMS)) {
    const severity = item.severity === item.previousSeverity ? '' : ` (${item.previousSeverity} → ${item.severity})`;
    const before = item.message === item.previousMessage ? '' : ` Before: ${inlineText(item.previousMessage)}`;
    lines.push(`- Changed${severity}: ${inlineText(item.message)}${before}`);
  }
  if (changed.length > MAX_DELTA_ITEMS) lines.push(`- Changed: …and ${changed.length - MAX_DELTA_ITEMS} more`);
  if (groups.some(([, items]) => items.length > 0)) lines.push('');
  return lines;
}

/** A finding's URL lines: the one URL it has, or the list a grouped finding carries. */
function urlLines(finding: Finding): string[] {
  if (finding.url) return [codeSpan(finding.url)];
  if (!finding.urls?.length) return [];
  const lines = finding.urls.map((url) => `- ${codeSpan(url)}`);
  if (finding.omittedUrls) lines.push(`- …and ${finding.omittedUrls} more`);
  return lines;
}

function host(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

function worstSeverity(findings: Finding[]): Severity | null {
  if (findings.length === 0) return null;
  return findings.reduce<Severity>(
    (worst, f) => (SEVERITY_RANK[f.severity] < SEVERITY_RANK[worst] ? f.severity : worst),
    'info'
  );
}

function reproBlock(repro: string): string {
  // Multi-line repros are DevTools step lists; one-liners are shell commands.
  if (repro.includes('\n')) {
    return `**Reproduce:**\n\n${repro.split('\n').map(inlineMarkdown).join('\n')}\n`;
  }
  return `**Reproduce:**\n\n\`\`\`bash\n${repro.replaceAll('```', '` ` `')}\n\`\`\`\n`;
}

/** Render measured values that are context rather than defects. */
function measurementLines(metrics: ScanMetrics | undefined): string[] {
  if (!metrics?.vitals && !metrics?.weight) return [];

  const rows: string[] = [];
  const vitals = metrics.vitals;
  if (vitals) {
    const ms = (value: number | null) => (value === null ? 'not available' : `${value}ms`);
    rows.push(`| Largest Contentful Paint | ${ms(vitals.lcpMs)} |`);
    rows.push(`| Cumulative Layout Shift | ${vitals.clsScore === null ? 'not available' : vitals.clsScore.toFixed(3)} |`);
    rows.push(`| Time to First Byte | ${ms(vitals.ttfbMs)} |`);
    rows.push(`| First Contentful Paint | ${ms(vitals.fcpMs)} |`);
    rows.push('| Interaction to Next Paint | not measured — needs real user interaction |');
  }

  const weight = metrics.weight;
  if (weight) {
    const qualifier = weight.totalBytesComplete ? '' : ' (lower bound)';
    rows.push(`| Page transfer | ${formatBytes(weight.totalBytes)}${qualifier} across ${weight.requestCount} requests |`);
    const thirdParty = weight.thirdPartyOrigins.filter((origin) => origin.bytes > 0).slice(0, 3);
    if (thirdParty.length > 0) {
      const summary = thirdParty.map((origin) => `${cell(inlineText(origin.host))} ${formatBytes(origin.bytes)}`).join(', ');
      rows.push(`| Heaviest third parties | ${summary} |`);
    }
    const slowest = weight.slowestRequests[0];
    if (slowest) {
      rows.push(`| Slowest request | ${slowest.durationMs}ms — ${cell(inlineText(slowest.url))} |`);
    }
  }

  const lines = ['---', '', '## Measurements', '', '| Metric | Value |', '|--------|-------|', ...rows, ''];

  // Byte breakdown as a bar list: which resource types actually account for the page's weight.
  const byType = Object.entries(weight?.bytesByResourceType ?? {})
    .filter(([, bytes]) => bytes > 0)
    .sort((a, b) => b[1] - a[1])
    .slice(0, 6);
  if (byType.length > 0) {
    const widestType = Math.max(...byType.map(([type]) => type.length));
    const widestSize = Math.max(...byType.map(([, bytes]) => formatBytes(bytes).length));
    lines.push('Where the bytes went:');
    lines.push('');
    lines.push('```');
    for (const [type, bytes] of byType) {
      lines.push(
        `${type.padEnd(widestType)}  ${meter(bytes, byType[0][1], 16)}  ${formatBytes(bytes).padStart(widestSize)}`
      );
    }
    lines.push('```');
    lines.push('');
  }

  for (const note of vitals?.notes ?? []) {
    lines.push(`_${note}_`);
    lines.push('');
  }
  return lines;
}

/**
 * Render each finding as a self-contained, tracker-agnostic issue block.
 *
 * Findings already carry roughly what a ticket needs — message, repro,
 * suggestion, selector or URL, severity — but as report fields rather than
 * ticket fields, so filing one means rewriting all of it as prose. In the
 * session that motivated this, six findings became six hand-written tickets and
 * each needed the same transformation. Teams that must do that by hand file the
 * top one or two findings and drop the rest, which is where findings die.
 *
 * The blocks are separated by HTML comments rather than headings: a comment
 * renders as nothing in every tracker, so a block can be pasted straight into a
 * description without carrying the report's own structure with it.
 */
export function renderIssues(
  result: ScanResult,
  opts: { now?: Date; minSeverity?: Severity } = {}
): string {
  const date = (opts.now ?? new Date()).toISOString().slice(0, 10);
  const unfinished = (result.coverage?.checks ?? []).filter((entry) => entry.status === 'incomplete').map((entry) => entry.check);
  const preamble = unfinished.length > 0 ? `<!-- 9lives: scan incomplete; not fully checked: ${unfinished.join(', ')} -->\n` : '';
  const floor = opts.minSeverity ? SEVERITY_RANK[opts.minSeverity] : SEVERITY_RANK.info;
  const selected = [...result.findings]
    .filter((finding) => SEVERITY_RANK[finding.severity] <= floor)
    .sort((a, b) => SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] || a.category.localeCompare(b.category));

  if (selected.length === 0) {
    const qualifier = opts.minSeverity ? ` at or above ${opts.minSeverity}` : '';
    return `${preamble}<!-- 9lives: no findings${qualifier} for ${result.url} on ${date} -->\n`;
  }

  const blocks = selected.map((finding, index) => {
    // Where the problem is: a selector when the finding has one, the URL when it
    // does not, and nothing rather than a guess when it has neither.
    const locus = finding.selector
      ? `\`${finding.selector}\``
      : finding.url
        ? finding.url
        : finding.urls?.length
          ? finding.urls.join(', ') + (finding.omittedUrls ? ` and ${finding.omittedUrls} more` : '')
          : undefined;
    const lines: string[] = [];

    lines.push(`<!-- issue ${index + 1} of ${selected.length} · ${finding.severity} · ${finding.category} -->`);
    lines.push('');
    lines.push('## Summary');
    lines.push(locus ? `${finding.message} (${locus})` : finding.message);
    lines.push('');
    lines.push('## Steps to Reproduce');
    if (finding.repro) {
      // A multi-line repro is already a numbered list; a one-liner is a command.
      lines.push(finding.repro.includes('\n') ? finding.repro : `1. Run \`${finding.repro}\``);
    } else {
      lines.push(`1. Open ${result.url}`);
      if (locus) lines.push(`2. Inspect ${locus}`);
    }
    lines.push('');
    lines.push('## Expected Result');
    // The suggestion states the fix, which is the same information as the
    // expected end state. Without one there is nothing honest to assert beyond
    // the absence of the finding.
    lines.push(finding.suggestion ?? 'The scan reports no finding here.');
    lines.push('');
    lines.push('## Actual Result');
    lines.push(
      finding.occurrences && finding.occurrences > 1
        ? `${finding.message} Observed ${finding.occurrences} times on one page load.`
        : finding.message
    );
    lines.push('');
    lines.push('## Environment');
    lines.push(
      `Found by an automated scan (9lives \`scan_url\`, Chromium) against ${result.url} on ${date}. ` +
        `Severity ${finding.severity}, category ${finding.category}.`
    );
    return lines.join('\n');
  });

  return `${preamble}${blocks.join('\n\n---\n\n')}\n`;
}

/** Render a scan result as a shareable Markdown report. */
export function renderReport(result: ScanResult, opts: { now?: Date } = {}): string {
  const scoring = result.scoring ?? describeScoring(result.score);
  const grade = scoring.grade;
  const ranThese = new Set(result.checks);
  const date = (opts.now ?? new Date()).toISOString().slice(0, 10);

  const lines: string[] = [];
  lines.push(`# QA Scan — ${host(result.url)}`);
  lines.push('');
  // What changed and what was not checked come first: they decide whether the
  // grade and the tables below mean anything.
  lines.push(...deltaLines(result.delta));
  lines.push(...coverageLines(result.coverage));
  lines.push(
    `**Grade: ${GRADE_EMOJI[grade]} ${grade}  (${result.score} / 100)**   ·   ` +
      `${result.findingCount} ${result.findingCount === 1 ? 'issue' : 'issues'} found   ·   scanned ${date}`
  );
  lines.push('');
  lines.push(`\`${meter(result.score, 100, 24)}\` ${result.score} / 100`);
  lines.push('');
  lines.push(`_${scoringLine(scoring)}_`);
  lines.push('');
  // Category summary table — one row per check that actually ran, with a bar scaled to the noisiest
  // category so the shape of the result is readable before any row is.
  const counts = CHECK_META.filter((meta) => ranThese.has(meta.check)).map((meta) => ({
    meta,
    matched: result.findings.filter((f) => meta.categories.includes(f.category)),
  }));
  const busiest = Math.max(0, ...counts.map((entry) => entry.matched.length));
  const rows = counts.map(({ meta, matched }) => {
    const worst = worstSeverity(matched);
    const status = result.coverage?.checks.find((entry) => entry.check === meta.check)?.status ?? 'completed';
    const note = status === 'completed' ? '' : status === 'not_run' ? ' (not run)' : ' (incomplete)';
    const bar = busiest > 0 ? ` \`${meter(matched.length, busiest, 10)}\`` : '';
    return `| ${meta.label} |${bar} ${matched.length} | ${worst ? `${SEVERITY_EMOJI[worst]} ${worst}` : '—'}${note} |`;
  });
  if (rows.length) {
    lines.push('| Category | Issues | Worst |');
    lines.push('|----------|--------|:-----:|');
    lines.push(...rows);
    lines.push('');
  }

  lines.push(...measurementLines(result.metrics));

  if (result.findings.length === 0) {
    lines.push('---');
    lines.push('');
    lines.push(result.coverage?.complete === false ? '⚠️ No issues found, but the scan is incomplete.' : '✅ No issues found in the checks that ran.');
  } else {
    const sorted = [...result.findings].sort(
      (a, b) => SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] || a.category.localeCompare(b.category)
    );
    for (const f of sorted) {
      lines.push('---');
      lines.push('');
      const times = f.occurrences && f.occurrences > 1 ? ` (seen ${f.occurrences} times)` : '';
      lines.push(`## ${SEVERITY_EMOJI[f.severity]} ${f.severity} · ${inlineText(f.message)}${times}`);
      lines.push(...urlLines(f));
      if (f.selector) lines.push(`Selector: ${codeSpan(f.selector)}`);
      lines.push('');
      if (f.repro) {
        lines.push(reproBlock(f.repro));
      }
      if (f.suggestion) {
        lines.push(`**Fix:** ${inlineMarkdown(f.suggestion)}`);
        lines.push('');
      }
    }
  }

  if (result.screenshotPath) {
    lines.push(`Screenshot: ${codeSpan(result.screenshotPath)}`);
    lines.push('');
  }

  lines.push('---');
  lines.push('');
  lines.push('_Scanned by **9lives** · `9l scan <url>` · local, no account_');
  lines.push('');

  return lines.join('\n');
}

/**
 * The slice of an `inspect_page` result the Markdown renderer reads. Kept
 * structural rather than imported so the renderer states what it depends on:
 * the locator table, the testability verdict, and the warnings that say
 * whether the snapshot can be trusted.
 */
export type InspectResult = {
  title: string;
  url: string;
  headings: Array<{ level: number; text: string }>;
  interactive: Array<{
    tag: string;
    role?: string | null;
    name?: string;
    nameSource?: string;
    accessibleName?: string;
    type?: string;
    stability?: string;
    selector?: string;
    recommendedLocator?: string;
    locatorNote?: string;
  }>;
  forms: Array<{ index: number; action: string; method: string; fields: unknown[] }>;
  testability: {
    controls: number;
    stable: number;
    acceptable: number;
    fragile: number;
    none: number;
    score: number;
    note?: string;
  };
  warnings?: string[];
};

const STABILITY_EMOJI: Record<string, string> = {
  stable: '🟢',
  acceptable: '🟡',
  fragile: '🟠',
  none: '🔴',
};

const STABILITY_RANK: Record<string, number> = { stable: 0, acceptable: 1, fragile: 2, none: 3 };

/**
 * Page text as one line of plain Markdown text. A page chooses its console
 * messages, so without this one could add a heading, an image, a link or HTML
 * to a CI summary, or mention someone. Control and direction-changing
 * characters are dropped.
 */
export function inlineText(value: string): string {
  return value
    .replace(/\s+/g, ' ')
    .replace(/[\u0000-\u001f\u007f-\u009f\u200b\u200e\u200f\u202a-\u202e\u2060-\u2069\ufeff]/g, '')
    .trim()
    .replace(/[\\`*[\]<>]/g, '\\$&')
    .replace(/&(?=#|\w)/g, '&amp;')
    .replace(/(^|[^\w`])@(?=\w)/g, '$1&#64;');
}

/**
 * The same for text this package wrote around page text: simple code spans,
 * such as a selector in a reproduction step, stay code spans.
 */
function inlineMarkdown(value: string): string {
  return value
    .split(/((?<!`)`[^`\n]+`(?!`))/)
    .map((part, index) => {
      if (index % 2 === 1) return part;
      const text = inlineText(part);
      return text && `${/^\s/.test(part) ? ' ' : ''}${text}${/\s$/.test(part) ? ' ' : ''}`;
    })
    .join('');
}

/** Escape a value for a Markdown table cell without breaking its code span. */
export function cell(value: string): string {
  return value.replaceAll('|', '\\|').replaceAll('\n', ' ');
}

/**
 * Wrap a page-derived value in a Markdown code span it cannot break out of.
 *
 * Backslash escapes do not work inside code spans, so a backtick in the value
 * is handled the way CommonMark intends: the delimiter is one backtick longer
 * than the longest backtick run inside, and a value that starts or ends with a
 * backtick is padded so the delimiter stays unambiguous. The content is
 * preserved exactly — a selector stays copy-pasteable.
 */
export function codeSpan(value: string): string {
  const runs = value.match(/`+/g);
  const delimiter = '`'.repeat((runs ? Math.max(...runs.map((run) => run.length)) : 0) + 1);
  const padded = value.startsWith('`') || value.endsWith('`') ? ` ${value} ` : value;
  return `${delimiter}${padded}${delimiter}`;
}

/**
 * A short human label for a control: what it is, then what it is called.
 *
 * Only an accessible name goes in quotes. A name read off the `name` attribute
 * used to be quoted exactly like a label, so an unlabelled checkbox read as
 * named in the same report where `scan` flagged it as having no label.
 */
function controlLabel(control: InspectResult['interactive'][number]): string {
  const kind = control.role || (control.type ? `${control.tag}[${control.type}]` : control.tag);
  const accessibleName =
    control.accessibleName ?? (control.nameSource === 'name-attribute' ? '' : (control.name ?? ''));
  if (accessibleName) return `${kind} “${accessibleName}”`;
  const handle =
    control.nameSource === 'name-attribute' && control.name
      ? `[name=${control.name}]`
      : control.selector
        ? codeSpan(control.selector)
        : '';
  const label = handle ? `${kind} ${handle}` : kind;
  // Only a role that needs a name is missing one: an unnamed list, group or
  // test-id wrapper is not a defect, and saying so would read as one.
  return control.type?.toLowerCase() !== 'hidden' &&
    control.role &&
    ROLES_REQUIRING_A_NAME.has(control.role)
    ? `${label} (no accessible name)`
    : label;
}

/**
 * Render an `inspect_page` result as a shareable Markdown report.
 *
 * The scan renderer leads with the grade because "how bad is it?" is the scan
 * question. Here the question is "what do I write in my spec?", so the locator
 * table — best handle first, ready to paste — is the body of the report, and
 * the testability verdict above it says how far those locators can be trusted
 * before the first one is read.
 */
export function renderInspectReport(result: InspectResult, opts: { now?: Date } = {}): string {
  const date = (opts.now ?? new Date()).toISOString().slice(0, 10);
  const t = result.testability;

  const lines: string[] = [];
  lines.push(`# Page Inspection — ${host(result.url)}`);
  lines.push('');
  if (result.title) {
    // The one page-derived field the snapshot does not whitespace-collapse;
    // without this, a newline in document.title injects report structure.
    lines.push(`**${result.title.replace(/\s+/g, ' ').trim()}**`);
    lines.push('');
  }

  // Warnings go before any numbers they would undermine: a testability score
  // over an empty snapshot is not a verdict on the page.
  for (const warning of result.warnings ?? []) {
    lines.push(`> ⚠️ ${warning}`);
    lines.push('');
  }

  const shares = (['stable', 'acceptable', 'fragile'] as const)
    .map((key) => (t[key] > 0 ? `${t[key]} ${key}` : null))
    .filter((part): part is string => part !== null);
  if (t.none > 0) shares.push(`${t.none} without a handle`);
  lines.push(
    `**Testability: ${t.score} / 100**   ·   ${t.controls} ${t.controls === 1 ? 'control' : 'controls'}` +
      `${shares.length > 0 ? `: ${shares.join(' · ')}` : ''}   ·   inspected ${date}`
  );
  lines.push('');
  lines.push(`\`${meter(t.score, 100, 24)}\` ${t.score} / 100`);
  lines.push('');
  if (t.note) {
    lines.push(`_${t.note}_`);
    lines.push('');
  }

  if (result.interactive.length > 0) {
    lines.push('## Locators, best handle first');
    lines.push('');
    lines.push('| Control | Stability | Locator |');
    lines.push('|---------|:---------:|---------|');
    const ranked = [...result.interactive].sort(
      (a, b) => (STABILITY_RANK[a.stability ?? 'none'] ?? 3) - (STABILITY_RANK[b.stability ?? 'none'] ?? 3)
    );
    for (const control of ranked) {
      const stability = control.stability ?? 'none';
      const badge = `${STABILITY_EMOJI[stability] ?? '🔴'} ${stability}`;
      const locator = control.recommendedLocator ? codeSpan(cell(control.recommendedLocator)) : '—';
      lines.push(`| ${cell(controlLabel(control))} | ${badge} | ${locator} |`);
    }
    lines.push('');

    // One caveat can apply to thirty controls — an unlabelled input rarely
    // travels alone — so caveats group by their text instead of repeating it.
    const caveats = new Map<string, string[]>();
    for (const control of ranked) {
      if (!control.locatorNote) continue;
      const labels = caveats.get(control.locatorNote) ?? [];
      labels.push(controlLabel(control));
      caveats.set(control.locatorNote, labels);
    }
    if (caveats.size > 0) {
      lines.push('### Caveats');
      lines.push('');
      for (const [note, labels] of caveats) {
        const listed = labels.slice(0, 5).join(', ');
        const more = labels.length > 5 ? ` and ${labels.length - 5} more` : '';
        lines.push(`- **${cell(listed)}${more}** — ${note}`);
      }
      lines.push('');
    }
  } else {
    lines.push('No interactive controls found.');
    lines.push('');
  }

  if (result.headings.length > 0) {
    lines.push('## Headings');
    lines.push('');
    const shown = result.headings.slice(0, 40);
    for (const heading of shown) {
      lines.push(`${'  '.repeat(Math.max(0, heading.level - 1))}- H${heading.level} ${heading.text}`);
    }
    if (result.headings.length > shown.length) {
      lines.push(`- …and ${result.headings.length - shown.length} more`);
    }
    lines.push('');
  }

  if (result.forms.length > 0) {
    lines.push('## Forms');
    lines.push('');
    for (const form of result.forms) {
      const method = form.method ? form.method.toUpperCase() : 'GET';
      lines.push(
        `- Form ${form.index}: ${method} ${form.action || '(no action)'} — ${form.fields.length} ${form.fields.length === 1 ? 'field' : 'fields'}`
      );
    }
    lines.push('');
  }

  lines.push('---');
  lines.push('');
  lines.push('_Inspected by **9lives** · `9l inspect <url>` · local, no account_');
  lines.push('');

  return lines.join('\n');
}
