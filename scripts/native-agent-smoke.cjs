'use strict';
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const {setupPhases, setupReasons, validTargetLayer} = require('../packages/playwright/dist/target-setup');
const {agentMilestones} = require('../packages/playwright/dist/ios-agent');

function smokeCases(args, defaults, failures, successes = []) {
  const all = ['healthy', ...successes, ...Object.keys(failures)];
  if (args.length === 1 && args[0] === '--all') return all;
  const cases = args.length ? args : defaults;
  assert(cases.length && cases.every(mode => all.includes(mode)), 'unknown native agent case');
  return cases;
}

// Each smoke uses an empty cache. Require the offline and host checks to
// identify exactly what was built, before exercising SDK discovery.
function installDriver(command, engine, platform) {
  function check(action) {
    const args = ['driver', action, platform, '--format', 'json'];
    if (action === 'install' && platform === 'ios') args.push('--paths');
    const result = command(engine, args);
    const report = JSON.parse(result.stdout);
    assert.equal(report.command, action);
    assert.equal(report.deviceProtocol, '9l.device/1');
    assert.equal(report.drivers.length, 1);
    const [driver] = report.drivers;
    assert.equal(driver.platform, platform);
    const failed = (driver.checks || []).filter(c => !c.ok).map(c => c.name);
    assert.equal(result.status, 0, `driver ${action} ${platform} failed (${failed.join(', ')})`);
    assert.deepEqual(failed, []);
    if (action === 'doctor') {
      const device = platform === 'android' ? 'avd' : 'simulator';
      assert(driver.checks.some(c => c.name === device && c.ok === true), `doctor did not check ${device}`);
    }
    assert.equal(driver.status, 'installed');
    assert.match(driver.sha256, /^[a-f0-9]{64}$/);
    return driver;
  }
  const installed = check('install');
  assert.equal(check('list').sha256, installed.sha256);
  assert.equal(check('doctor').sha256, installed.sha256);
  console.log(`${platform} driver install, list and doctor passed`);
  return installed;
}

const field = (value, allowed) => allowed.includes(value) ? value : 'unknown';
const count = value => Number.isSafeInteger(value) && value >= 0 ? value : 'unknown';
const operation = value => field(value, ['open', 'reset', 'fill', 'tap', 'screen-digest', 'assert-state', 'assert-visible', 'assert-text']);

// Only consult the validated attempt's own bounded stream. An unreadable or
// changed file must never replace the original failure with a parser or path error.
function lastTargetStep(evidence) {
  if (!evidence?.stdoutPath || !evidence.stdoutSha256 || evidence.stdoutTruncated) return 'unavailable';
  try {
    const file = fs.lstatSync(evidence.stdoutPath);
    if (!file.isFile() || file.size > (4 << 20)) return 'unavailable';
    const raw = fs.readFileSync(evidence.stdoutPath);
    if (createHash('sha256').update(raw).digest('hex') !== evidence.stdoutSha256) return 'unavailable';
    const last = raw.toString().trim().split('\n').map(JSON.parse).findLast(f => f.type === 'step_end' && f.operation);
    return last ? `${operation(last.operation)}/${field(last.status, ['passed', 'failed'])}` : 'none';
  } catch {
    return 'unavailable';
  }
}

function failureDetails(receipt) {
  const summary = receipt.failureSummary;
  const failure = summary?.tests?.[0];
  const stop = field(summary?.stop, ['test_failed', 'authored_partial', 'goal_failed', 'deadline', 'canceled',
    'invalid_evidence', 'evidence_truncated', 'exit_without_failure', 'provenance_changed', 'not_started',
    'infrastructure', 'verification_contradicted', 'verification_incomplete', 'verification_changed']);
  const kind = field(failure?.class, ['assertion', 'timeout', 'action-timeout', 'environment', 'unexpected-pass', 'setup', 'other']);
  const status = field(failure?.status, ['failed', 'timedOut', 'passed']);
  const step = field(failure?.step, ['assertion', 'action', 'browser', 'fixture', 'goal', 'other']);
  return `stop=${stop} class=${kind} status=${status} step=${step} ` +
    `assertions=${count(receipt.targetAssertions ?? 0)} last=${lastTargetStep(receipt.evidence)}`;
}

function checkedReceipt(run, platform, mode) {
  const data = JSON.parse(run.stdout);
  assert.equal(data.receipts.length, 1, 'no retries');
  const [receipt] = data.receipts;
  assert.equal(receipt.attempt, 1);
  assert.equal(receipt.validated, true);
  assert.equal(receipt.agentProvenance.status, 'matched');
  assert.equal(receipt.targetCleanup, undefined, 'worker should remove the device');
  const runtimes = receipt[platform + 'Runtimes'];
  const setup = receipt.targetSetup?.[0];
  const failure = receipt.failureSummary?.tests?.[0];
  const reason = field(failure?.reason, ['operation_timeout', 'deadline', 'operation_failed', 'assertion_failed',
    'missing_ios_runtime', 'missing_android_runtime', 'ambiguous', 'missing', 'ambiguous_test_id', 'missing_test_id',
    'invalid_property', 'canceled', 'setup_blocked', 'setup_dirty', 'setup_mismatch', 'setup_observer', 'setup_unknown']);
  const ms = count(receipt.durationMs);
  const phase = field(setup?.phase, setupPhases);
  const observation = field(setup?.reason, setupReasons.unknown);
  const detail = phase === 'launch' && observation.startsWith('launch-') ? `${reason} / ${observation}`
    : reason === 'operation_timeout' || reason === 'deadline' || reason === 'operation_failed' || !setup
    ? reason : field(setup.reason, Object.values(setupReasons).flat());
  assert.equal(runtimes?.length, 1,
    `${mode} did not reach a live session (${phase} / ${detail}, ${ms} ms)`);
  assert.equal(runtimes[0].deviceProtocol, '9l.device/1');
  assert.equal(receipt.verifiedAssertions, 0);
  // Both platforms seed a wrong receipt. Report an early stop with its
  // cause here, before the step sequence check can obscure it.
  const probes = receipt.targetLayers?.length ?? 0;
  const expected = ['healthy', 'login', 'save-password'].includes(mode) ? run.status === 0 && data.outcome === 'passed' && data.complete === true && probes === 0
    : run.status === 1 && data.outcome === 'failed' && probes === 1 && (mode !== 'defect' || failure?.operation === 'assert-text');
  if (!expected) {
    const layer = field(failure?.layer, ['test', 'automation', 'app', 'app-accessibility']);
    const outcome = field(data.outcome, ['passed', 'failed', 'incomplete']);
    assert.fail(`${mode} unexpected result (${operation(failure?.operation)} / ${reason} / ${layer}, ${ms} ms) ` +
      `exit=${count(run.status)} outcome=${outcome} complete=${data.complete === true} ${failureDetails(receipt)} probes=${count(probes)}`);
  }
  return receipt;
}

function checkedProbe(receipt, mode, operation, expected) {
  const [{testId, ...layer}] = receipt.targetLayers;
  assert(validTargetLayer(layer), 'invalid target layer');
  console.log(`${mode} probe (${layer.probeMs} ms) agent=${layer.agent} command=${layer.command} ` +
    `lookup=${layer.lookupBefore} control=${layer.control} snapshot=${layer.snapshot} process=${layer.appProcess}`);
  assert.equal(layer.operation, operation);
  assert.deepEqual([layer.reason, layer.layer, layer.control], expected);
  const [failure] = receipt.failureSummary.tests;
  assert.deepEqual([failure.operation, failure.reason, failure.layer], [layer.operation, layer.reason, layer.layer]);
  if (mode === 'defect') assert.deepEqual([layer.lookupBefore, layer.command], ['ok', 'none']);
  return layer;
}

// One line per open attempt from the spec's phase trace (#443): the phases
// in the order they began, with the attempt's elapsed time at each, and the
// driver's per-phase totals when open settled. A trace that ends without a
// settled open names the phase it stopped in. A native iOS open ends with the
// observations made inside its server phase, timed from entering that phase:
// first the steps in order, then when the host last looked, completely or not.
// Only known names and integer milliseconds are printed; any other line is skipped.
function startupTrace(text) {
  const lines = [];
  let current, agent = [];
  const finish = () => {
    if (current && agent.length) current.push('agent:', ...agent);
    if (current) lines.push(current.join(' '));
    current = undefined;
    agent = [];
  };
  // An open with no opened or failed entry was interrupted, even when another open follows it.
  const interrupted = () => { if (current) { current.push('not settled'); finish(); } };
  for (const raw of String(text).split('\n').slice(0, 2000)) {
    let entry;
    try { entry = JSON.parse(raw); } catch { continue; }
    const ms = count(entry?.ms);
    if (ms === 'unknown') continue;
    if (entry.event === 'open') { interrupted(); current = ['open:']; continue; }
    if (!current) continue;
    if (entry.event === 'phase' && setupPhases.includes(entry.phase)) current.push(`${entry.phase}@${ms}ms`);
    else if (entry.event === 'agent' && entry.at && typeof entry.at === 'object') {
      // Each entry repeats the observations so far; the last one stands.
      const look = step => /-(checked|incomplete)$/.test(step);
      agent = Object.entries(entry.at).filter(([step, value]) => agentMilestones.includes(step) && count(value) !== 'unknown')
        .sort(([a, x], [b, y]) => look(a) - look(b) || x - y).map(([step, value]) => `${step}+${value}ms`);
    } else if ((entry.event === 'opened' || entry.event === 'failed') && entry.phases && typeof entry.phases === 'object') {
      const totals = Object.entries(entry.phases).filter(([phase, value]) => setupPhases.includes(phase) && count(value) !== 'unknown')
        .map(([phase, value]) => `${phase}=${value}`);
      current.push(`${entry.event} after ${ms}ms`, totals.length ? `(${totals.join(', ')})` : '(no totals)');
      finish();
    }
  }
  interrupted();
  return lines;
}

// What the save-password case types and what the system sheet shows.
const saveContent = ['ada@example.com', 'synthetic-only', 'Save Password', 'Not Now', 'Securely store'];
// Runs whatever the outcome was. Evidence holding a typed value, sheet text or
// an image, or that cannot be read in full, is removed and the case fails. It
// finds plain text and common image or video files, not other encodings.
function discardContent(targets) {
  const holds = file => {
    const info = fs.lstatSync(file);
    if (info.isDirectory()) return fs.readdirSync(file).some(name => holds(path.join(file, name)));
    if (!info.isFile() || info.size > (16 << 20) || /\.(png|jpe?g|heic|gif|webp|mp4|mov|webm|zip|xcresult)$/i.test(file)) return true;
    const bytes = fs.readFileSync(file);
    return [Buffer.from('\x89PNG', 'latin1'), Buffer.from('\xff\xd8\xff', 'latin1'), ...saveContent].some(value => bytes.includes(value));
  };
  const present = targets.filter(target => fs.lstatSync(target, {throwIfNoEntry: false}));
  let found = true;
  try { found = present.some(holds); } catch { /* unreadable evidence is not kept */ }
  if (!found) return;
  for (const target of present) fs.rmSync(target, {recursive: true, force: true});
  assert.fail('save-password: login or screen content in evidence; the evidence was removed');
}

module.exports = {discardContent, smokeCases, installDriver, checkedReceipt, checkedProbe, startupTrace};
