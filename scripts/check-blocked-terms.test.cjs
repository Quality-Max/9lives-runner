const assert = require('node:assert/strict');
const {execFileSync, spawnSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {addedLines, containsTerm, findBlocked, parseTerms} = require('./check-blocked-terms.cjs');

test('terms are split on lines and commas and normalized', () => {
  assert.deepEqual(parseTerms('Acme Corp\n, jane-doe,\n\nACME_CORP '), ['acmecorp', 'janedoe']);
  assert.deepEqual(parseTerms(undefined), []);
});

test('separators, case and accents do not hide a term', () => {
  const terms = parseTerms('acme corp,jane doe');
  for (const text of ['ACME-corp', 'feature/acme_corp-notes', 'AcmeCorp', 'Jáne Döe']) {
    assert.ok(containsTerm(text, terms), text);
  }
  assert.ok(!containsTerm('acme company', terms));
});

test('findings name the source, never the matching text', () => {
  const terms = parseTerms('jane doe');
  const found = findBlocked([
    {label: 'branch name', text: 'user/jane-doe-plan'},
    {label: 'title', text: 'Add target contract'},
    {label: 'commit abc1234 message', text: 'Merge into user/jane-doe-plan'},
  ], terms);
  assert.deepEqual(found, ['branch name', 'commit abc1234 message']);
});

test('only added lines are attributed to their destination file', () => {
  const diff = [
    'diff --git a/a.md b/a.md',
    '--- a/a.md',
    '+++ b/a.md',
    '@@ -1 +1 @@',
    '-removed line',
    '+added line',
    'diff --git a/gone.md b/gone.md',
    '--- a/gone.md',
    '+++ /dev/null',
    '@@ -1 +0,0 @@',
    '-deleted file',
    'diff --git a/new.md b/new.md',
    'new file mode 100644',
    '--- /dev/null',
    '+++ b/new.md',
    '@@ -0,0 +1,2 @@',
    '+first',
    '+++ b/looks-like-a-header',
  ].join('\n');
  assert.deepEqual([...addedLines(diff)], [['a.md', ['added line']], ['new.md', ['first', '++ b/looks-like-a-header']]]);
});

// The workflows' own shell steps run below against a local origin and a stub
// gh, with synthetic terms. Nothing here reaches GitHub.
const root = path.join(__dirname, '..');
const script = path.join(__dirname, 'check-blocked-terms.cjs');
const TERMS = 'Synthetic Marker, zz-placeholder';

function workflowStep(file, name) {
  const lines = fs.readFileSync(path.join(root, '.github/workflows', file), 'utf8').split('\n');
  const start = lines.indexOf(`      - name: ${name}`);
  assert.notEqual(start, -1, `${file} has no step "${name}"`);
  const run = lines.findIndex((line, index) => index > start && line.startsWith('        run: '));
  const inline = lines[run].slice('        run: '.length);
  if (inline !== '|') return inline;
  const end = lines.findIndex((line, index) => index > run && line && !line.startsWith('          '));
  return lines.slice(run + 1, end === -1 ? undefined : end).map(line => line.slice(10)).join('\n');
}

// A bare origin with main and refs/pull/7/head, and a checkout of main.
function fixture(t, {file = 'notes.txt', content = 'clean\n', message = 'Add notes', change} = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'blocked-terms-'));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const checkout = path.join(dir, 'checkout');
  const env = {
    PATH: `${path.join(dir, 'bin')}${path.delimiter}${process.env.PATH}`, HOME: dir, RUNNER_TEMP: dir,
    GIT_CONFIG_GLOBAL: os.devNull, GIT_CONFIG_NOSYSTEM: '1',
    GIT_AUTHOR_NAME: 'Test', GIT_AUTHOR_EMAIL: 'test@example.invalid',
    GIT_COMMITTER_NAME: 'Test', GIT_COMMITTER_EMAIL: 'test@example.invalid',
  };
  const git = (...args) => execFileSync('git', args, {cwd: checkout, env, encoding: 'utf8', stdio: 'pipe'}).trim();
  execFileSync('git', ['init', '-q', '--bare', path.join(dir, 'origin')], {env});
  execFileSync('git', ['init', '-q', '-b', 'main', checkout], {env});
  git('remote', 'add', 'origin', path.join(dir, 'origin'));
  fs.mkdirSync(path.join(checkout, 'scripts'));
  fs.copyFileSync(script, path.join(checkout, 'scripts/check-blocked-terms.cjs'));
  fs.writeFileSync(path.join(checkout, 'old.txt'), 'an existing file\n');
  git('add', '.');
  git('commit', '-qm', 'Base');
  const base = git('rev-parse', 'HEAD');
  git('checkout', '-qb', 'topic');
  if (change) change(checkout, git);
  else fs.writeFileSync(path.join(checkout, file), content);
  // Untrusted code: if the check ever ran the pull request's script, it passes.
  fs.writeFileSync(path.join(checkout, 'scripts/check-blocked-terms.cjs'), "console.log('untrusted code ran');\n");
  git('add', '.');
  git('commit', '-qm', message);
  const head = git('rev-parse', 'HEAD');
  git('push', '-q', 'origin', 'main', 'topic:refs/pull/7/head');
  git('checkout', '-q', 'main');
  git('branch', '-qD', 'topic');
  const pr = {number: 7, title: 'Add notes', body: null, base: {sha: base}, head: {sha: head, ref: 'topic'}};
  fs.mkdirSync(path.join(dir, 'bin'));
  fs.writeFileSync(path.join(dir, 'bin/gh'), '#!/bin/sh\n[ "$1 $2" = "api repos/example/repo/pulls/7" ] && cat "$RUNNER_TEMP/api.json"\n', {mode: 0o755});
  return {dir, checkout, env, git, pr};
}

function bash(repo, command, env) {
  const result = spawnSync('bash', ['-eo', 'pipefail', '-c', command], {cwd: repo.checkout, env: {...repo.env, ...env}, encoding: 'utf8'});
  return {status: result.status, output: result.stdout + result.stderr};
}

function recheck(repo, {number = '7', ref = 'refs/heads/main', terms = TERMS, pr = {}} = {}) {
  fs.writeFileSync(path.join(repo.dir, 'api.json'), JSON.stringify({...repo.pr, ...pr}));
  const env = {PR_NUMBER: number, GITHUB_REF: ref, GITHUB_REPOSITORY: 'example/repo'};
  const steps = [
    ['Accept only main and a pull request number', {}],
    ['Fetch the pull request as data without checking it out', {}],
    ['Check the pull request for blocked terms', {BLOCKED_TERMS: terms, PR_HEAD: 'refs/remotes/pull/head'}],
  ];
  let output = '';
  for (const [name, extra] of steps) {
    const result = bash(repo, workflowStep('blocked-terms-recheck.yml', name), {...env, ...extra});
    output += result.output;
    if (result.status !== 0) return {status: result.status, output, failedStep: name};
  }
  return {status: 0, output};
}

function assertBlocked(result, label) {
  assert.equal(result.status, 1, result.output);
  assert.ok(result.output.includes(`- ${label}\n`), result.output);
  assert.doesNotMatch(result.output, /synthetic.?marker|placeholder|untrusted code ran/i);
}

test('a recheck passes a clean pull request and names the commit it checked', t => {
  const repo = fixture(t);
  const result = recheck(repo);
  assert.equal(result.status, 0, result.output);
  assert.ok(result.output.includes(`Rechecking pull request #7 at ${repo.pr.head.sha}.`));
  assert.match(result.output, /No blocked terms found\./);
  assert.doesNotMatch(result.output, /untrusted code ran/);
  assert.equal(repo.git('rev-parse', 'HEAD'), repo.pr.base.sha);
});

test('a recheck still sees the changes after the pull request was merged', t => {
  const repo = fixture(t, {content: 'synthetic_marker\n'});
  repo.git('fetch', '-q', 'origin', 'refs/pull/7/head');
  repo.git('merge', '-q', '--no-ff', '-m', 'Merge', 'FETCH_HEAD');
  repo.git('checkout', '-q', 'HEAD', '--', '.');
  fs.copyFileSync(script, path.join(repo.checkout, 'scripts/check-blocked-terms.cjs'));
  assertBlocked(recheck(repo), 'added lines in changed file #1');
});

test('a recheck finds a term in every published source', async t => {
  const cases = [
    ['added lines in changed file #1', {content: 'about SyntheticMarker\n'}, {}],
    ['changed file #1 path', {file: 'a-zz_placeholder.txt'}, {}],
    ['title', {}, {title: 'Notes for synthetic marker'}],
    ['description', {}, {body: 'See ZZ placeholder'}],
  ];
  for (const [label, options, pr] of cases) {
    await t.test(label, t => assertBlocked(recheck(fixture(t, options), {pr}), label));
  }
  await t.test('branch name', t => {
    const repo = fixture(t);
    assertBlocked(recheck(repo, {pr: {head: {...repo.pr.head, ref: 'user/synthetic-marker'}}}), 'branch name');
  });
  await t.test('commit message', t => {
    const repo = fixture(t, {message: 'Ask Synthetic Marker'});
    assertBlocked(recheck(repo), `commit ${repo.pr.head.sha.slice(0, 7)} message`);
  });
});

test('paths without added lines are checked', async t => {
  const cases = {
    'pure rename': (dir, git) => git('mv', 'old.txt', 'a-synthetic-marker.txt'),
    'empty file': dir => fs.writeFileSync(path.join(dir, 'a-synthetic-marker.txt'), ''),
    'binary file': dir => fs.writeFileSync(path.join(dir, 'a-synthetic-marker.bin'), Buffer.from([0, 1, 2, 0])),
    'escaped path': dir => fs.writeFileSync(path.join(dir, 'a-synthetic\tmarker.txt'), ''),
  };
  for (const [name, change] of Object.entries(cases)) {
    await t.test(name, t => assertBlocked(recheck(fixture(t, {change})), 'changed file #2 path'));
  }
  await t.test('a deleted path does not count', t => {
    const repo = fixture(t, {change: (dir, git) => git('rm', '-q', 'old.txt')});
    const result = recheck(repo, {terms: 'old.txt'});
    assert.equal(result.status, 0, result.output);
  });
});

test('a recheck refuses to pass without complete and matching data', async t => {
  const gate = 'Accept only main and a pull request number';
  const fetch = 'Fetch the pull request as data without checking it out';
  const check = 'Check the pull request for blocked terms';
  const repo = fixture(t);
  const cases = [
    ['another branch', {ref: 'refs/heads/topic'}, gate],
    ['a tag named main', {ref: 'refs/tags/main'}, gate],
    ['no number', {number: ''}, gate],
    ['several numbers', {number: '7 8'}, gate],
    ['a shell expression', {number: '7;true'}, gate],
    ['a second line', {number: '7\n8'}, gate],
    ['an unknown pull request', {number: '8'}, fetch],
    ['no terms', {terms: ''}, check, 'BLOCKED_TERMS is not configured'],
    ['another pull request', {pr: {number: 9}}, check, 'for another pull request'],
    ['another head', {pr: {head: {ref: 'topic', sha: repo.pr.base.sha}}}, check, 'not the pull request head'],
    ['no head', {pr: {head: null}}, check, 'no base and head commit'],
    ['no title', {pr: {title: null}}, check, 'no title, description or branch name'],
    ['no commits', {pr: {base: {sha: repo.pr.head.sha}}}, check, 'no commits to check'],
    ['an unknown base', {pr: {base: {sha: '1'.repeat(40)}}}, check],
  ];
  for (const [name, options, step, reason] of cases) {
    await t.test(name, () => {
      const result = recheck(repo, options);
      assert.notEqual(result.status, 0, result.output);
      assert.equal(result.failedStep, step);
      if (reason) assert.ok(result.output.includes(reason), result.output);
      assert.doesNotMatch(result.output, /No blocked terms found/);
    });
  }
});

test('the pull request workflow checks a fork head as data', async t => {
  const runCheck = (repo, terms = TERMS) => {
    // A fork's commits reach the base repository only as refs/pull/<n>/head.
    const event = path.join(repo.dir, 'event.json');
    const pr = {...repo.pr, head: {...repo.pr.head, repo: {full_name: 'someone/fork', fork: true}}};
    fs.writeFileSync(event, JSON.stringify({pull_request: pr}));
    const file = 'blocked-terms.yml';
    const fetched = bash(repo, workflowStep(file, 'Fetch the pull request head without checking it out'), {PR_NUMBER: '7'});
    assert.equal(fetched.status, 0, fetched.output);
    return bash(repo, workflowStep(file, 'Check the pull request for blocked terms'),
      {BLOCKED_TERMS: terms, PR_HEAD: 'refs/remotes/pull/head', GITHUB_EVENT_PATH: event});
  };
  await t.test('clean', t => {
    const result = runCheck(fixture(t));
    assert.equal(result.status, 0, result.output);
    assert.match(result.output, /No blocked terms found\./);
  });
  await t.test('blocked', t => assertBlocked(runCheck(fixture(t, {content: 'synthetic marker\n'})), 'added lines in changed file #1'));
  await t.test('no terms', t => assert.equal(runCheck(fixture(t), '').status, 1));
});

test('only the pull request workflow can report the required check', () => {
  const read = file => fs.readFileSync(path.join(root, '.github/workflows', file), 'utf8');
  const jobNames = text => [...text.matchAll(/^    name: (.*)$/gm)].map(match => match[1]);
  const required = read('blocked-terms.yml');
  const manual = read('blocked-terms-recheck.yml');
  assert.deepEqual(jobNames(required), ['Blocked terms']);
  assert.deepEqual(jobNames(manual), ['Blocked terms recheck']);
  assert.doesNotMatch(required, /workflow_dispatch|^    if:/m);
  assert.doesNotMatch(manual, /pull_request_target|: write/);
  for (const file of fs.readdirSync(path.join(root, '.github/workflows'))) {
    if (file !== 'blocked-terms.yml') assert.ok(!jobNames(read(file)).includes('Blocked terms'), file);
  }
});
