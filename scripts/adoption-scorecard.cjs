#!/usr/bin/env node
// Summarizes a manual, consented adoption scorecard as aggregate counts.
//
//   node scripts/adoption-scorecard.cjs <scorecard.json>
//
// The scorecard is a local file that a maintainer fills in by hand; see
// docs/adoption-scorecard.md for its fields, consent and retention. This
// script reads that one file, writes Markdown to stdout, and opens no network
// connection. It prints no alias, and an error names a position and a known
// field but never a value or an unknown name, which could be private.
'use strict';
const fs = require('node:fs');

const MAX_BYTES = 256 * 1024;
const MAX_PROJECTS = 99;
const MIN_PUBLISHED = 5;
const MISSING = 'missing';
// `9l scan` and `9l run` are measured apart: a useful run is not a useful scan.
const FIRST = [['firstScan', 'scan'], ['firstRun', 'run']];
const WEEKS = [['week1', 7, 'Week one'], ['week4', 28, 'Week four']];

const SETUP_REASONS = ['install', 'browser', 'project-config', 'network-policy', 'authentication', 'app-start', 'unsupported-platform', 'other', MISSING];
const GATE_REASONS = ['false-findings', 'noisy-findings', 'slow', 'unreliable', 'no-value', 'priorities', 'other', MISSING];
const DROPOUT_REASONS = ['setup', ...GATE_REASONS, 'project-ended'];

class ScorecardError extends Error {}
const refuse = message => { throw new ScorecardError(message); };

function object(value, at, fields) {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) refuse(`${at} must be an object`);
  for (const field of fields) if (!Object.hasOwn(value, field)) refuse(`${at}.${field} is required`);
  if (Object.keys(value).length !== fields.length) refuse(`${at} has a field that is not in the scorecard`);
}
function choice(value, at, allowed) {
  if (!allowed.includes(value)) refuse(`${at} must be one of: ${allowed.join(', ')}`);
}
function count(value, at, max) {
  if (!Number.isSafeInteger(value) || value < 0 || value > max) refuse(`${at} must be a whole number from 0 to ${max}`);
}
function minutes(value, at, measurable) {
  if (value === null) return;
  if (!measurable) refuse(`${at} must be null without that result`);
  if (value !== MISSING && !(typeof value === 'number' && value >= 0 && value <= 10080)) refuse(`${at} must be 0 to 10080 minutes, "missing" or null`);
}
function reason(value, at, allowed, applies) {
  if (applies) choice(value, at, allowed);
  else if (value !== null) refuse(`${at} must be null when it does not apply`);
}

function validateFirst(first, at) {
  object(first, at, ['result', 'profile', 'minutes']);
  choice(first.result, `${at}.result`, ['useful', 'not-useful', 'not-reached', MISSING]);
  const useful = first.result === 'useful';
  if (useful || first.result === 'not-useful') choice(first.profile, `${at}.profile`, ['clean', 'existing', MISSING]);
  else if (first.profile !== null) refuse(`${at}.profile must be null without that result`);
  minutes(first.minutes, `${at}.minutes`, useful);
  if (useful && first.minutes === null) refuse(`${at}.minutes must be a time or "missing"`);
}

function validateProject(row, at) {
  object(row, at, ['alias', 'consent', 'day', 'setup', 'firstScan', 'firstRun', 'ci', 'week1', 'week4', 'findings', 'gate', 'dropout']);
  if (typeof row.alias !== 'string' || !/^P(?!00)[0-9]{2}$/.test(row.alias)) refuse(`${at}.alias must be P01 to P99`);
  if (row.consent !== true) refuse(`${at}.consent must be true; remove a row without consent`);
  count(row.day, `${at}.day`, 366);

  object(row.setup, `${at}.setup`, ['result', 'minutes', 'reason']);
  choice(row.setup.result, `${at}.setup.result`, ['succeeded', 'failed', 'pending', MISSING]);
  const ready = row.setup.result === 'succeeded';
  minutes(row.setup.minutes, `${at}.setup.minutes`, ready);
  if (ready && row.setup.minutes === null) refuse(`${at}.setup.minutes must be a time or "missing"`);
  reason(row.setup.reason, `${at}.setup.reason`, SETUP_REASONS, row.setup.result === 'failed');

  for (const [field] of FIRST) validateFirst(row[field], `${at}.${field}`);

  choice(row.ci, `${at}.ci`, ['activated', 'failed', 'not-attempted', MISSING]);

  if (row.findings !== MISSING) {
    object(row.findings, `${at}.findings`, ['actionable', 'false', 'noisy', 'unreviewed']);
    for (const key of Object.keys(row.findings)) count(row.findings[key], `${at}.findings.${key}`, 10000);
  }

  object(row.gate, `${at}.gate`, ['state', 'reason']);
  choice(row.gate.state, `${at}.gate.state`, ['enabled', 'disabled', 'never-enabled', MISSING]);
  reason(row.gate.reason, `${at}.gate.reason`, GATE_REASONS, row.gate.state === 'disabled');

  if (row.dropout !== null) {
    object(row.dropout, `${at}.dropout`, ['day', 'reason']);
    count(row.dropout.day, `${at}.dropout.day`, row.day);
    choice(row.dropout.reason, `${at}.dropout.reason`, DROPOUT_REASONS);
    if (row.gate.state === 'enabled') refuse(`${at}.gate.state cannot be enabled after a dropout`);
  }

  // A project cannot leave the retention denominators: once a week has ended its row needs
  // an answer, and a setup failure or a dropout is an answer of not-retained.
  for (const [field, last] of WEEKS) {
    const due = row.day >= last;
    choice(row[field], `${at}.${field}`, due ? ['retained', 'not-retained', MISSING] : ['not-due']);
    if (due && row.dropout && row.dropout.day <= last && row[field] !== 'not-retained') refuse(`${at}.${field} must be not-retained after a dropout`);
    if (due && ['failed', 'pending'].includes(row.setup.result) && row[field] !== 'not-retained') refuse(`${at}.${field} must be not-retained without a completed setup`);
  }
  // Nothing can be observed in use before setup succeeded.
  if (!ready) {
    const used = FIRST.some(([field]) => ['useful', 'not-useful'].includes(row[field].result)) || ['activated', 'failed'].includes(row.ci) || ['enabled', 'disabled'].includes(row.gate.state)
      || WEEKS.some(([field]) => row[field] === 'retained')
      || (row.findings !== MISSING && Object.values(row.findings).some(Boolean));
    if (used) refuse(`${at}.setup.result must be succeeded when use is recorded`);
  }
}

function validate(card) {
  object(card, 'scorecard', ['version', 'kind', 'withdrawn', 'projects']);
  if (card.version !== 1) refuse('scorecard.version must be 1');
  choice(card.kind, 'scorecard.kind', ['pilot', 'demonstration']);
  count(card.withdrawn, 'scorecard.withdrawn', MAX_PROJECTS);
  if (!Array.isArray(card.projects) || card.projects.length > MAX_PROJECTS) refuse(`scorecard.projects must be a list of at most ${MAX_PROJECTS}`);
  const aliases = new Set();
  card.projects.forEach((row, index) => {
    validateProject(row, `projects[${index}]`);
    if (aliases.has(row.alias)) refuse(`projects[${index}].alias is used twice`);
    aliases.add(row.alias);
  });
  return card;
}

function tally(values) {
  const counts = {};
  for (const value of values) counts[value] = (counts[value] ?? 0) + 1;
  return counts;
}
function times(values) {
  const known = values.filter(value => typeof value === 'number').sort((a, b) => a - b);
  const middle = Math.floor(known.length / 2);
  const median = !known.length ? null : known.length % 2 ? known[middle] : (known[middle - 1] + known[middle]) / 2;
  return {median, timed: known.length, of: values.length};
}
// Exactly one status per project, so the statuses always add up to enrolled.
function status(row) {
  if (row.setup.result === 'failed') return 'setupFailed';
  if (row.dropout) return 'droppedOut';
  if (row.setup.result === 'pending') return 'settingUp';
  return row.setup.result === MISSING ? MISSING : 'participating';
}

function summarize(card) {
  const rows = card.projects;
  const reported = rows.filter(row => row.findings !== MISSING);
  const sum = key => reported.reduce((total, row) => total + row.findings[key], 0);
  const findings = {actionable: sum('actionable'), false: sum('false'), noisy: sum('noisy'), unreviewed: sum('unreviewed')};
  return {
    kind: card.kind,
    enrolled: rows.length,
    withdrawn: card.withdrawn,
    status: tally(rows.map(status)),
    setup: tally(rows.map(row => row.setup.result)),
    setupMinutes: times(rows.filter(row => row.setup.result === 'succeeded').map(row => row.setup.minutes)),
    setupReasons: tally(rows.filter(row => row.setup.result === 'failed').map(row => row.setup.reason)),
    first: FIRST.map(([field, command]) => {
      const answers = rows.map(row => row[field]);
      return {
        command,
        counts: tally(answers.map(first => first.result === 'useful' ? `useful-${first.profile}` : first.result)),
        // Only clean-profile times: an existing install would flatter the median.
        minutes: times(answers.filter(first => first.result === 'useful' && first.profile === 'clean').map(first => first.minutes)),
      };
    }),
    ci: tally(rows.map(row => row.ci)),
    weeks: WEEKS.map(([field, , label]) => ({label, ...tally(rows.map(row => row[field]))})),
    findings: {...findings, total: Object.values(findings).reduce((a, b) => a + b, 0), projects: reported.length,
      projectsWithActionable: reported.filter(row => row.findings.actionable > 0).length},
    gate: tally(rows.map(row => row.gate.state)),
    gateReasons: tally(rows.filter(row => row.gate.state === 'disabled').map(row => row.gate.reason)),
    dropouts: rows.filter(row => row.dropout).length,
    dropoutReasons: tally(rows.filter(row => row.dropout).map(row => row.dropout.reason)),
  };
}

function markdown(s) {
  const n = value => value ?? 0;
  const rate = (part, whole) => whole ? `${part}/${whole} (${Math.round(100 * part / whole)}%)` : 'not measured';
  // `missing` is the part of the denominator without an answer.
  const measure = (name, part, whole, denominator, missing) =>
    `| ${name} | ${rate(part, whole)} | ${denominator} | ${whole - missing}/${whole} | ${missing} |`;
  const reasons = counts => Object.entries(counts).sort(([a, x], [b, y]) => y - x || a.localeCompare(b)).map(([key, value]) => `${value} ${key}`).join(', ') || 'none';
  const time = t => t.median === null ? `not measured (0 of ${t.of} timed)` : `${t.median} min median (${t.timed} of ${t.of} timed)`;
  const demo = s.kind === 'demonstration';
  const lines = [];
  if (demo) lines.push('# DEMONSTRATION DATA: adoption scorecard', '', '> Invented numbers that show the format. No project took part, and nothing here is observed adoption.');
  else {
    lines.push('# Adoption scorecard', '', '> Reported by consenting participants and recorded by hand. Not independently verified.', '>',
      '> The retention, deletion and reporting limits are a draft. A maintainer must approve them before any pilot.');
    if (s.enrolled < MIN_PUBLISHED) lines.push('>', `> Do not publish: fewer than ${MIN_PUBLISHED} projects, the draft limit, so counts can identify a participant.`);
  }
  lines.push('', `${s.enrolled} enrolled project(s). ${s.withdrawn} withdrew consent and are excluded from every count below. Deleting their data is a manual task that this script cannot check.`, '',
    '## Where the enrolled projects are', '', '| Status (one per project) | Projects |', '| --- | --- |',
    `| Set up and participating | ${n(s.status.participating)} |`,
    `| Still setting up | ${n(s.status.settingUp)} |`,
    `| Setup failed | ${n(s.status.setupFailed)} |`,
    `| Dropped out, setup not failed | ${n(s.status.droppedOut)} |`,
    `| Missing data | ${n(s.status.missing)} |`, '',
    '## Measures', '', '| Measure | Result | Denominator | Answers recorded | Missing |', '| --- | --- | --- | --- | --- |',
    measure('Setup succeeded', n(s.setup.succeeded), s.enrolled, 'enrolled', n(s.setup.missing)),
    ...s.first.map(({command, counts}) => measure(`First useful \`9l ${command}\`, clean profile`, n(counts['useful-clean']), s.enrolled, 'enrolled', n(counts.missing) + n(counts['useful-missing']))),
    measure('CI activated', n(s.ci.activated), s.enrolled, 'enrolled', n(s.ci.missing)));
  for (const week of s.weeks) {
    const due = n(week.retained) + n(week['not-retained']) + n(week.missing);
    lines.push(measure(`${week.label} retained`, n(week.retained), due, `enrolled, week ended; ${n(week['not-due'])} not due`, n(week.missing)));
  }
  const f = s.findings;
  const unreported = s.enrolled - f.projects;
  const everEnabled = n(s.gate.enabled) + n(s.gate.disabled);
  lines.push(
    measure('Projects with an actionable finding', f.projectsWithActionable, s.enrolled, 'enrolled', unreported),
    measure('Gate ever enabled', everEnabled, s.enrolled, 'enrolled', n(s.gate.missing)),
    measure('Gate disabled', n(s.gate.disabled), everEnabled, 'known to have enabled a gate', 0), '',
    'A missing answer is never counted as a success. It stays in every denominator of enrolled projects.',
    `The gate disabled rate is the exception: ${n(s.gate.missing)} project(s) with unknown gate history are left out, because nobody knows whether they had a gate to disable.`, '',
    '## Findings', '', `${f.total} finding(s) from ${f.projects} project(s); ${unreported} project(s) have no findings data.`, '',
    '| Finding | Share of all findings |', '| --- | --- |',
    `| Actionable | ${rate(f.actionable, f.total)} |`,
    `| False | ${rate(f.false, f.total)} |`,
    `| Noisy | ${rate(f.noisy, f.total)} |`,
    `| Unreviewed | ${rate(f.unreviewed, f.total)} |`, '',
    '## Times and reasons', '',
    `- Setup: ${time(s.setupMinutes)}`,
    ...s.first.flatMap(({command, counts, minutes: spent}) => [
      `- First command to useful \`9l ${command}\`, clean profile: ${time(spent)}`,
      `- Other first \`9l ${command}\` answers: ${n(counts['useful-existing'])} useful outside a clean profile, ${n(counts['useful-missing'])} useful with no profile recorded, ${n(counts['not-useful'])} not useful, ${n(counts['not-reached'])} not reached, ${n(counts.missing)} missing`,
    ]),
    `- CI tried without a complete result: ${n(s.ci.failed)}; not tried: ${n(s.ci['not-attempted'])}`,
    `- Setup failures: ${n(s.setup.failed)} (${reasons(s.setupReasons)})`,
    `- Dropouts, including after a failed setup: ${s.dropouts} (${reasons(s.dropoutReasons)})`,
    `- Gates disabled: ${n(s.gate.disabled)} (${reasons(s.gateReasons)}); never enabled: ${n(s.gate['never-enabled'])}`);
  if (demo) lines.push('', 'DEMONSTRATION DATA: do not cite these numbers.');
  return lines.join('\n') + '\n';
}

// Reads at most one byte over the cap from the one file it opened, so a file
// that grows or is replaced meanwhile cannot get past the limit.
function readBounded(file) {
  // Without O_NONBLOCK, opening a named pipe would wait for a writer.
  const fd = fs.openSync(file, fs.constants.O_RDONLY | (fs.constants.O_NONBLOCK ?? 0));
  try {
    if (!fs.fstatSync(fd).isFile()) refuse('the scorecard must be a regular file');
    const buffer = Buffer.alloc(MAX_BYTES + 1);
    let length = 0;
    while (length < buffer.length) {
      const got = fs.readSync(fd, buffer, length, buffer.length - length, null);
      if (got === 0) break;
      length += got;
    }
    if (length > MAX_BYTES) refuse(`the scorecard must be at most ${MAX_BYTES} bytes`);
    return buffer.toString('utf8', 0, length);
  } finally { fs.closeSync(fd); }
}

function read(file) {
  let text;
  try { text = readBounded(file); } catch (error) {
    if (error instanceof ScorecardError) throw error;
    refuse('the scorecard cannot be read');
  }
  // JSON.parse quotes the input in its message, so that message is dropped.
  try { return JSON.parse(text); } catch { return refuse('the scorecard is not valid JSON'); }
}

if (require.main === module) {
  const args = process.argv.slice(2);
  if (args.length !== 1) {
    console.error('usage: node scripts/adoption-scorecard.cjs <scorecard.json>');
    process.exit(2);
  }
  try {
    process.stdout.write(markdown(summarize(validate(read(args[0])))));
  } catch (error) {
    if (!(error instanceof ScorecardError)) throw error;
    console.error(`scorecard refused: ${error.message}`);
    process.exitCode = 1;
  }
}

module.exports = {validate, summarize, markdown, read, MAX_BYTES};
