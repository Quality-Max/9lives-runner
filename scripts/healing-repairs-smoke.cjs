const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');

const hash = bytes => crypto.createHash('sha256').update(bytes).digest('hex');
const oldRole = "page.getByRole('button', { name: 'Release', exact: true })";
const renamed = "page.getByRole('button', { name: 'Publish', exact: true })";
const missing = "page.locator('#old-control')";
const save = id => `page.locator('form[data-record-id="record-${id}"] button')`;
const edit = "page.locator('li[data-record-id=\"record-a\"] button')";
const resultAssertion = "await expect(page.getByTestId('result')).toHaveText('record-a');";

function source(layout, locator) {
  return `import { expect, test } from '@playwright/test';
import { installRepairApp } from '../fixture';

test('act on record-a', async ({ page }, info) => {
  const observe = await installRepairApp(page, '${layout}', info);
  try {
    await ${locator}.click({ timeout: 500 });
    ${resultAssertion}
  } finally {
    await observe();
  }
});
`;
}

function inspectRun(run, expected, label) {
  assert.equal(run.executedTests, expected.events ? 1 : 0, label);
  assert.equal(run.passed, expected.status === 'passed', label);
  const receipt = JSON.parse(fs.readFileSync(run.receipt));
  assert.equal(receipt.attempt, 1, label);
  assert.equal(receipt.executed, true, label);
  assert.equal(receipt.executedTests, run.executedTests, label);
  assert.equal(receipt.status, expected.status, label);
  assert.equal(path.dirname(receipt.spec), path.dirname(expected.source), label);
  if (expected.isolated) assert.notEqual(receipt.spec, expected.source, label);
  else assert.equal(receipt.spec, expected.source, label);
  const reportBytes = fs.readFileSync(receipt.evidence.stdoutPath);
  assert.equal(hash(reportBytes), receipt.evidence.stdoutSha256, label);
  const report = JSON.parse(reportBytes);
  const facts = {
    runId: receipt.runId, attemptId: receipt.attemptId, status: receipt.status,
    executedTests: receipt.executedTests, evidenceSHA256: receipt.evidence.stdoutSha256,
  };
  if (!expected.events) {
    assert.equal(report.suites.length, 0, label);
    assert(report.errors.some(error => /No tests found/i.test(error.message)), label);
    return facts;
  }
  assert.equal(receipt.validated, true, label);
  assert.equal(receipt.skippedTests, 0, label);
  assert.equal(report.errors.length, 0, label);
  const [suite] = report.suites;
  assert.equal(report.suites.length, 1, label);
  assert.equal(path.basename(suite.file), path.basename(receipt.spec), label);
  assert.equal(suite.specs.length, 1, label);
  assert.equal(suite.specs[0].title, 'act on record-a', label);
  const [test] = suite.specs[0].tests;
  assert.equal(suite.specs[0].tests.length, 1, label);
  assert.equal(test.expectedStatus, 'passed', label);
  assert.equal(test.results.length, 1, label);
  const [result] = test.results;
  assert.equal(result.retry, 0, label);
  assert.equal(result.status, expected.status, label);
  assert.equal(result.errors.length, expected.failure ? 1 : 0, label);
  if (expected.failure) {
    assert.match(result.errors[0].message, expected.failure, label);
    const location = result.errors[0].location;
    assert.equal(path.basename(location.file), path.basename(suite.file), label);
    assert.equal(location.line, expected.failureLine, label);
  }
  const attachments = result.attachments.filter(item => item.name === 'repair-observation');
  assert.equal(attachments.length, 1, label);
  assert.equal(attachments[0].contentType, 'application/json', label);
  assert(attachments[0].body.length < 4096, label);
  const observation = JSON.parse(Buffer.from(attachments[0].body, 'base64'));
  assert.deepEqual(observation, {
    initialRecordIds: expected.ids,
    namedButtons: expected.ids.length,
    nestedSpans: expected.ids.length,
    events: expected.events,
  }, label);
  return { ...facts, observation };
}

module.exports = function qualifyRepairs({ engine, work, project, evidenceDir, invoke, setStage }) {
  setStage('repair fixture setup');
  const repair = path.join(project, 'repair');
  const spec = path.join(repair, 'tests/repair.spec.ts');
  const stub = path.join(work, 'codex');
  fs.copyFileSync(path.join(project, 'package.json'), path.join(repair, 'package.json'));
  fs.mkdirSync(path.dirname(spec));
  const output = {};
  const cases = [
    { name: 'renamed', layout: 'single', locator: oldRole, replacement: renamed, target: ['published', 'record-a'], state: 'verified' },
    { name: 'duplicate-save-abstains', layout: 'forms',
      locator: "page.getByRole('button', { name: 'Store', exact: true })", state: 'unverified' },
    { name: 'scoped-save', layout: 'forms', locator: missing, replacement: save('a'), stub: true, apply: true,
      target: ['saved', 'record-a'], state: 'applied' },
    { name: 'entries', layout: 'entries', locator: missing, replacement: edit, stub: true,
      target: ['editor-opened', 'record-a'], state: 'verified' },
    { name: 'reordered-entries', layout: 'reordered-entries', locator: missing, replacement: edit, stub: true,
      target: ['editor-opened', 'record-a'], state: 'verified' },
    { name: 'chained', layout: 'entries',
      locator: "page.locator('span').getByRole('button', { name: 'Edit', exact: true })", state: 'unverified' },
    { name: 'regex', layout: 'entries', locator: "page.getByRole('button', { name: /^Old Edit$/ })", state: 'unverified' },
    { name: 'assertion-edit', layout: 'forms', locator: missing, replacement: save('a'), stub: true,
      weaken: true, state: 'unverified' },
    ...['save', 'apply'].flatMap(mode => [
      { name: `wrong-form-${mode}`, layout: 'forms', locator: missing, replacement: save('b'), stub: true,
        apply: mode === 'apply', target: ['saved', 'record-b'], state: 'needs_human' },
      { name: `zero-tests-${mode}`, layout: 'forms', locator: missing, replacement: save('a'), stub: true,
        apply: mode === 'apply', zero: true, state: 'unverified' },
    ]),
  ];

  for (const scenario of cases) {
    const { name, layout, locator, replacement, state } = scenario;
    setStage(`repair ${name} CLI`);
    const original = source(layout, locator);
    const candidate = replacement && source(layout, replacement);
    fs.writeFileSync(spec, original);
    const saved = spec + '.healed';
    fs.rmSync(saved, { force: true });
    const proposed = scenario.weaken
      ? candidate.replace(resultAssertion, "await expect(page.getByTestId('result')).toBeVisible();")
      : candidate;
    if (scenario.stub) {
      fs.writeFileSync(stub, "#!/bin/sh\ncat >/dev/null\ncat <<'PROPOSAL'\n```typescript\n" + proposed + '```\nPROPOSAL\n', { mode: 0o700 });
    }
    const receiptDir = path.join(work, 'repairs', name);
    const cli = invoke(engine, ['heal', spec, '--provider', scenario.stub ? 'codex' : 'none',
      '--max-proposals', '1', '--run-timeout', '15s', '--deadline', '35s', '--receipt-dir', receiptDir,
      '--pass-env', 'NINELIVES_REPAIR_ORIGINAL_ONLY', ...(scenario.apply ? ['--yes'] : [])],
    { PATH: `${work}${path.delimiter}${process.env.PATH}`, NINELIVES_REPAIR_ORIGINAL_ONLY: scenario.zero ? '1' : '0' });
    const successful = state === 'verified' || state === 'applied';
    const session = JSON.parse(cli.stdout);
    assert.equal(cli.status, successful ? 0 : 1, name);
    assert.equal(session.state, state, name);
    assert.equal(session.providerCalls, scenario.stub ? 1 : 0, name);
    assert.equal(session.applied, state === 'applied', name);
    assert.equal(session.savedPath, state === 'verified' ? saved : undefined, name);
    assert.equal(session.originalHash, hash(original), name);
    assert.equal(session.candidateHash, successful ? hash(candidate) : undefined, name);

    setStage(`repair ${name} evidence`);
    const ids = layout === 'single' ? ['record-a'] : layout === 'reordered-entries' ? ['record-b', 'record-a'] : ['record-a', 'record-b'];
    const baseline = inspectRun(session.original, {
      source: spec, status: 'failed', ids, events: [], failure: /waiting for/, failureLine: 7,
    }, name);
    if (scenario.weaken) {
      assert(session.attemptHistory.some(attempt => attempt.disposition === 'rejected' &&
        attempt.reason === 'outside_locator_literal'), name);
    }
    const verification = session.tier1 || session.verified;
    let verified;
    if (scenario.target || scenario.zero) {
      assert(verification, name);
      const events = scenario.target ? [{ action: scenario.target[0], recordId: scenario.target[1] }] : undefined;
      verified = inspectRun(verification, {
        source: spec, isolated: true, ids, events, status: scenario.zero ? 'error' : successful ? 'passed' : 'failed',
        ...(state === 'needs_human' ? { failure: /toHaveText/, failureLine: 8 } : {}),
      }, name);
      if (successful) {
        const review = verification.targetReview;
        assert.equal(review.status, 'observed', name);
        assert.equal(review.runId, verified.runId, name);
        assert.equal(review.attemptId, verified.attemptId, name);
        assert.equal(review.receipt, verification.receipt, name);
        assert.equal(review.target.key.value, verified.observation.events[0].recordId, name);
        verified.observedTargetKey = review.target.key.value;
      }
    } else {
      assert.equal(verification, null, name);
      assert.equal(fs.readdirSync(receiptDir).filter(entry => /^\d{2}-/.test(entry)).length, 1, name);
    }
    assert.equal(fs.readFileSync(spec, 'utf8'), state === 'applied' ? candidate : original, name);
    if (state === 'verified') assert.equal(fs.readFileSync(saved, 'utf8'), candidate, name);
    else assert.equal(fs.existsSync(saved), false, name);
    assert.deepEqual(fs.readdirSync(path.dirname(spec)).sort(),
      state === 'verified' ? ['repair.spec.ts', 'repair.spec.ts.healed'] : ['repair.spec.ts'], name);
    output[name] = {
      state, intendedRecordId: 'record-a', proposedSourceSHA256: proposed && hash(proposed),
      sourceSHA256: hash(original), candidateSHA256: session.candidateHash, baseline, verified,
    };
  }
  const version = invoke(engine, ['--version']);
  assert.equal(version.status, 0);
  const qualification = {
    version: 1, runner: version.stdout.trim(), node: process.version,
    playwright: require('@playwright/test/package.json').version,
    fixtureSHA256: hash(fs.readFileSync(path.join(repair, 'fixture.ts'))),
    configSHA256: hash(fs.readFileSync(path.join(repair, 'playwright.config.ts'))),
    scenarios: output,
  };
  fs.writeFileSync(path.join(evidenceDir, 'repairs.json'), JSON.stringify(qualification, null, 2) + '\n', { mode: 0o600 });
  console.log(`Healing repairs qualified in real Chromium: ${cases.length} deterministic controls.`);
};
