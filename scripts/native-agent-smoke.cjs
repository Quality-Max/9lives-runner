'use strict';
const assert = require('node:assert/strict');

function smokeCases(args, defaults, failures) {
  const all = ['healthy', ...Object.keys(failures)];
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

function checkedReceipt(run, platform, mode) {
  const data = JSON.parse(run.stdout);
  assert.equal(data.receipts.length, 1, 'no retries');
  const [receipt] = data.receipts;
  assert.equal(receipt.attempt, 1);
  assert.equal(receipt.validated, true);
  assert.equal(receipt.agentProvenance.status, 'matched');
  assert.equal(receipt.targetCleanup, undefined, 'worker should remove the device');
  const runtimes = receipt[platform + 'Runtimes'];
  // The operation timer can fire before the driver reports a setup phase.
  // Keep the diagnostic bounded even when the receipt has no setup record.
  const setup = receipt.targetSetup?.[0];
  const failure = receipt.failureSummary?.tests?.[0];
  const field = (value, allowed) => allowed.includes(value) ? value : 'unknown';
  const stop = field(failure?.reason, ['operation_timeout', 'deadline', 'operation_failed', 'assertion_failed',
    'missing_ios_runtime', 'missing_android_runtime', 'ambiguous', 'missing', 'canceled']);
  const ms = Number.isSafeInteger(receipt.durationMs) ? receipt.durationMs : 'unknown';
  assert.equal(runtimes?.length, 1,
    `${mode} did not reach a live session (${setup?.phase ?? 'unknown'} / ${setup?.reason ?? stop}, ${ms} ms)`);
  assert.equal(runtimes[0].deviceProtocol, '9l.device/1');
  assert.equal(receipt.verifiedAssertions, 0);
  const healthy = mode === 'healthy';
  const operation = field(failure?.operation, ['open', 'reset', 'fill', 'tap', 'assert-state', 'assert-visible', 'assert-text']);
  const layer = field(failure?.layer, ['test', 'automation', 'app']);
  const diagnostic = `${mode} unexpected result (${operation} / ${stop} / ${layer}, ${ms} ms)`;
  assert.equal(run.status, healthy ? 0 : 1, diagnostic);
  assert.equal(data.outcome, healthy ? 'passed' : 'failed', diagnostic);
  if (healthy) assert.equal(data.complete, true);
  return receipt;
}

module.exports = {smokeCases, installDriver, checkedReceipt};
