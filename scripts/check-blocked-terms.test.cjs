const assert = require('node:assert/strict');
const {execFileSync, spawnSync} = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const {addedLines, commitMessages, containsTerm, findBlocked, metadataProblem, parseTerms} = require('./check-blocked-terms.cjs');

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

// Everything below uses synthetic terms and a local origin.
const root = path.join(__dirname, '..');
const script = path.join(__dirname, 'check-blocked-terms.cjs');
const TERMS = 'Synthetic Marker, zz-placeholder';
const SHA = {a: 'a'.repeat(40), b: 'b'.repeat(40)};
const windows = process.platform === 'win32';
// The workflows run on Linux. Their shell steps need a Unix shell and stubs.
const unixShell = {skip: windows && 'the workflow shell steps run on Linux only'};

const readWorkflow = file => fs.readFileSync(path.join(root, '.github/workflows', file), 'utf8').replace(/\r\n/g, '\n');

// The text of one named step, up to the next step.
function workflowStep(file, name) {
  const steps = readWorkflow(file).split(/^      - /m).slice(1);
  const step = steps.find(text => text.startsWith(`name: ${name}\n`));
  assert.ok(step, `${file} has no step "${name}"`);
  return step;
}

function stepCommand(file, name) {
  const [, run] = workflowStep(file, name).split(/^        run: /m);
  assert.ok(run, `${file} step "${name}" has no command`);
  return run.startsWith('|\n') ? run.slice(2).replace(/^ {10}/gm, '') : run;
}

const steps = {
  gate: 'Accept only main and a pull request number',
  fetch: 'Fetch the pull request as data without checking it out',
  fetchEvent: 'Fetch the pull request head without checking it out',
  check: 'Check the pull request for blocked terms',
};

function commitObject(sha, message, headers = '') {
  const body = Buffer.concat([Buffer.from(`tree ${SHA.a}\n${headers}\n`), Buffer.from(message)]);
  return Buffer.concat([Buffer.from(`${sha} commit ${body.length}\n`), body, Buffer.from('\n')]);
}

test('commit messages are framed by length, whatever they contain', () => {
  const messages = [
    `First\n\n${SHA.b} commit 5\n\x1eSynthetic Marker\n`,
    'before\0after\n',
    '',
  ];
  const shas = [SHA.a, SHA.b, 'c'.repeat(40)];
  const output = Buffer.concat(messages.map((message, index) => commitObject(shas[index], message)));
  assert.deepEqual(commitMessages(output, shas), messages.map((text, index) => ({sha: shas[index], text})));
});

test('a commit message is also read in its declared encoding', () => {
  const latin1 = commitObject(SHA.a, Buffer.from('Synthetic M\xe4rker\n', 'latin1'), 'encoding ISO-8859-1\n');
  const texts = commitMessages(latin1, [SHA.a]).map(message => message.text);
  assert.ok(texts.some(text => containsTerm(text, parseTerms(TERMS))));
  // A false declaration must not hide a term that is readable as UTF-8.
  const wrong = commitObject(SHA.a, 'Synthetic Marker\n', 'encoding UTF-16LE\n');
  assert.ok(commitMessages(wrong, [SHA.a]).some(message => containsTerm(message.text, parseTerms(TERMS))));
  assert.throws(() => commitMessages(commitObject(SHA.a, 'x', 'encoding synthetic-marker\n'), [SHA.a]), {message: 'a commit message has an unknown encoding'});
});

test('malformed commit output is refused without repeating it', () => {
  const good = commitObject(SHA.a, 'Synthetic Marker\n');
  const cases = {
    'no output': [Buffer.alloc(0), [SHA.a]],
    'another commit': [good, [SHA.b]],
    'a missing commit': [Buffer.from(`${SHA.a} missing\n`), [SHA.a]],
    'another object type': [Buffer.from(`${SHA.a} blob 1\nx\n`), [SHA.a]],
    'a short object': [good.subarray(0, -3), [SHA.a]],
    'a wrong length': [Buffer.from(good.toString().replace(/commit \d+/, 'commit 50')), [SHA.a]],
    'no message separator': [Buffer.from(`${SHA.a} commit 4\ntree\n`), [SHA.a]],
    'an extra object': [Buffer.concat([good, good]), [SHA.a]],
    'a name that is not a commit': [Buffer.from('synthetic-marker commit 1\nx\n'), ['synthetic-marker']],
  };
  for (const [name, [output, shas]] of Object.entries(cases)) {
    assert.throws(() => commitMessages(output, shas), error => /^(the commit list|a commit) could not be read$/.test(error.message), name);
  }
});

test('incomplete or mismatched pull request data is refused', () => {
  const pr = {number: 7, title: 'Add notes', body: null, base: {ref: 'main', sha: SHA.a}, head: {ref: 'topic', sha: SHA.b}};
  assert.equal(metadataProblem(pr, '7'), undefined);
  assert.equal(metadataProblem({...pr, body: ''}, '7'), undefined);
  assert.equal(metadataProblem({...pr, body: 'Text'}, '7'), undefined);
  for (const number of [undefined, '', '0', '07', '7 8', '7\n', '-7', '1'.repeat(11)]) {
    assert.match(metadataProblem(pr, number), /number is not valid/, String(number));
  }
  const {body, ...noBody} = pr;
  const cases = [
    [undefined, /missing/], [null, /missing/], ['text', /missing/],
    [{...pr, number: 8}, /another pull request/], [{...pr, number: '7'}, /another pull request/],
    [{...pr, title: undefined}, /no title/], [{...pr, title: ' '}, /no title/], [{...pr, title: 7}, /no title/],
    [noBody, /no description/], [{...pr, body: 7}, /no description/], [{...pr, body: {}}, /no description/],
    [{...pr, head: null}, /no branch names/], [{...pr, base: undefined}, /no branch names/],
    [{...pr, head: {sha: SHA.b}}, /no branch names/], [{...pr, base: {ref: '', sha: SHA.a}}, /no branch names/],
    [{...pr, head: {ref: 'topic'}}, /no base and head/], [{...pr, head: {ref: 'topic', sha: 'main'}}, /no base and head/],
    [{...pr, base: {ref: 'main', sha: SHA.a.slice(1)}}, /no base and head/], [{...pr, base: {ref: 'main', sha: `${SHA.a}\n`}}, /no base and head/],
  ];
  for (const [value, expected] of cases) assert.match(metadataProblem(value, '7') || 'accepted', expected);
});

// A bare origin with main and refs/pull/7/head, and a checkout of main.
function fixture(t, {file = 'notes.txt', content = 'clean\n', message = 'Add notes\n', change} = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'blocked-terms-'));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true, maxRetries: 3}));
  const checkout = path.join(dir, 'checkout');
  const config = path.join(dir, 'gitconfig');
  fs.writeFileSync(config, '');
  // An allowlist, so no token or CI setting reaches the check under test.
  const env = {HOME: dir, RUNNER_TEMP: dir, GIT_CONFIG_GLOBAL: config, GIT_CONFIG_NOSYSTEM: '1'};
  for (const key of ['PATH', 'SystemRoot', 'TEMP', 'TMP', 'TMPDIR', 'DEVELOPER_DIR']) {
    if (process.env[key] !== undefined) env[key] = process.env[key];
  }
  const identity = {
    GIT_AUTHOR_NAME: 'Test', GIT_AUTHOR_EMAIL: 'test@example.invalid',
    GIT_COMMITTER_NAME: 'Test', GIT_COMMITTER_EMAIL: 'test@example.invalid',
  };
  const run = (args, options) => execFileSync('git', args, {env: {...env, ...identity}, encoding: 'utf8', stdio: 'pipe', ...options}).trim();
  const git = (...args) => run(args, {cwd: checkout});
  const commit = text => {
    git('add', '.');
    run(['commit', '-q', '--cleanup=verbatim', '-F', '-'], {cwd: checkout, input: text});
    return git('rev-parse', 'HEAD');
  };
  run(['init', '-q', '--bare', path.join(dir, 'origin')]);
  run(['init', '-q', '-b', 'main', checkout]);
  git('remote', 'add', 'origin', path.join(dir, 'origin'));
  fs.mkdirSync(path.join(checkout, 'scripts'));
  fs.copyFileSync(script, path.join(checkout, 'scripts/check-blocked-terms.cjs'));
  fs.writeFileSync(path.join(checkout, 'old.txt'), 'an existing file\n');
  const base = commit('Base\n');
  git('checkout', '-qb', 'topic');
  if (change) change(checkout, git);
  else fs.writeFileSync(path.join(checkout, file), content);
  // Untrusted code: if the check ever ran the pull request's script, it passes.
  fs.writeFileSync(path.join(checkout, 'scripts/check-blocked-terms.cjs'), "console.log('untrusted code ran');\n");
  const head = commit(message);
  git('push', '-q', 'origin', 'main', 'topic:refs/pull/7/head');
  git('checkout', '-q', 'main');
  const pr = {number: 7, title: 'Add notes', body: null, base: {ref: 'main', sha: base}, head: {ref: 'topic', sha: head}};
  // Moves the pull request to a new commit, as a push after the event does.
  const pushAgain = text => {
    git('checkout', '-q', 'topic');
    fs.writeFileSync(path.join(checkout, 'notes.txt'), text);
    const sha = commit('Update notes\n');
    git('push', '-q', '-f', 'origin', 'topic:refs/pull/7/head');
    git('checkout', '-q', 'main');
    return sha;
  };
  return {dir, checkout, env, git, pr, pushAgain};
}

const eventFor = pr => ({pull_request: {...pr, head: pr.head && {...pr.head, repo: {full_name: 'someone/fork', fork: true}}}});

function finish(result) {
  assert.equal(result.error, undefined);
  const output = result.stdout + result.stderr;
  assert.ok(output.length < 2000, 'the output is not bounded');
  assert.doesNotMatch(output, /synthetic.?marker|placeholder|untrusted code ran|fatal:|\n    at /i);
  return {status: result.status, output};
}

// Runs the checked-out script the way each workflow does, without a shell.
function runScript(repo, mode, {pr = {}, raw, terms = TERMS, number = '7'} = {}) {
  const file = path.join(repo.dir, 'data.json');
  const data = {...repo.pr, ...pr};
  fs.writeFileSync(file, raw ?? JSON.stringify(mode === 'event' ? eventFor(data) : data));
  repo.git('fetch', '-q', '--no-tags', 'origin', '+refs/pull/7/head:refs/remotes/pull/head');
  return finish(spawnSync(process.execPath, ['scripts/check-blocked-terms.cjs'], {
    cwd: repo.checkout, encoding: 'utf8',
    env: {
      ...repo.env, BLOCKED_TERMS: terms, PR_NUMBER: number, PR_HEAD: 'refs/remotes/pull/head',
      [mode === 'event' ? 'GITHUB_EVENT_PATH' : 'RECHECK_PR_PATH']: file,
    },
  }));
}

function assertClean(result, sha) {
  assert.equal(result.status, 0, result.output);
  assert.equal(result.output, `Checking pull request #7 at ${sha}.\nNo blocked terms found.\n`);
}

function assertBlocked(result, ...labels) {
  assert.equal(result.status, 1, result.output);
  assert.deepEqual(result.output.split('\n').filter(line => line.startsWith('- ')), labels.map(label => `- ${label}`));
}

function assertRefused(result, reason) {
  assert.equal(result.status, 1, result.output);
  assert.ok(result.output.includes(`Refusing to pass the check: ${reason}.\n`), result.output);
  assert.doesNotMatch(result.output, /No blocked terms found/);
}

for (const mode of ['event', 'recheck']) {
  test(`${mode}: a clean pull request passes and each part of its data is checked`, t => {
    const repo = fixture(t);
    assertClean(runScript(repo, mode), repo.pr.head.sha);
    assertClean(runScript(repo, mode, {pr: {body: 'Text'}}), repo.pr.head.sha);
    assertBlocked(runScript(repo, mode, {pr: {title: 'Notes for synthetic marker'}}), 'title');
    assertBlocked(runScript(repo, mode, {pr: {body: 'See ZZ placeholder'}}), 'description');
    assertBlocked(runScript(repo, mode, {pr: {head: {...repo.pr.head, ref: 'user/synthetic-marker'}}}), 'branch name');
    assert.equal(repo.git('rev-parse', 'HEAD'), repo.pr.base.sha);
  });

  test(`${mode}: bad data is refused without repeating it`, t => {
    const repo = fixture(t);
    assertRefused(runScript(repo, mode, {terms: ''}), 'BLOCKED_TERMS is not configured');
    assertRefused(runScript(repo, mode, {raw: 'Synthetic Marker {'}), 'the pull request data could not be read');
    assertRefused(runScript(repo, mode, {raw: ''}), 'the pull request data could not be read');
    assertRefused(runScript(repo, mode, {raw: '{}'}), mode === 'event' ? 'the pull request data is missing' : 'the pull request data is for another pull request');
    assertRefused(runScript(repo, mode, {number: ''}), 'the pull request number is not valid');
    assertRefused(runScript(repo, mode, {number: '8'}), 'the pull request data is for another pull request');
    assertRefused(runScript(repo, mode, {pr: {title: ['Synthetic Marker']}}), 'the pull request data has no title');
    assertRefused(runScript(repo, mode, {pr: {base: repo.pr.head}}), 'the pull request has no commits to check');
    assertRefused(runScript(repo, mode, {pr: {base: {ref: 'main', sha: SHA.a}}}), 'git merge-base failed');
  });

  test(`${mode}: a head that moved after the data was read is refused`, t => {
    const repo = fixture(t, {content: 'synthetic marker\n'});
    const moved = repo.pushAgain('clean\n');
    // The new head is clean, but the data names the old one.
    assertRefused(runScript(repo, mode), 'the fetched commit is not the pull request head');
    assertClean(runScript(repo, mode, {pr: {head: {ref: 'topic', sha: moved}}}), moved);
    repo.pushAgain('zz-placeholder\n');
    assertRefused(runScript(repo, mode, {pr: {head: {ref: 'topic', sha: moved}}}), 'the fetched commit is not the pull request head');
  });
}

test('added lines, paths and unusual commit messages are checked', async t => {
  const cases = [
    ['added lines', {content: 'about SyntheticMarker\n'}, 'added lines in changed file #1'],
    ['added path', {file: 'a-zz_placeholder.txt'}, 'changed file #1 path'],
    ['pure rename', {change: (dir, git) => git('mv', 'old.txt', 'a-synthetic-marker.txt')}, 'changed file #2 path'],
    ['empty file', {file: 'a-synthetic-marker.txt', content: ''}, 'changed file #2 path'],
    ['binary file', {file: 'a-synthetic-marker.bin', content: Buffer.from([0, 1, 2, 0])}, 'changed file #2 path'],
    ['escaped path', {file: 'a-synthetic\tmarker.txt', content: ''}, 'changed file #2 path', windows && 'Windows file names cannot contain a tab'],
  ];
  for (const [name, options, label, skip = false] of cases) {
    await t.test(name, {skip}, t => assertBlocked(runScript(fixture(t, options), 'event'), label));
  }
  // The former \x1e separator let text after it become a label or go unread.
  for (const message of ['Notes\n\nsynthetic\nmarker\n', 'Notes\n\x1eSynthetic Marker\n', `Notes\n\n\x1e${SHA.b}\nzz placeholder`]) {
    await t.test(`message ${JSON.stringify(message.slice(0, 8))}`, t => {
      const repo = fixture(t, {message});
      assertBlocked(runScript(repo, 'event'), `commit ${repo.pr.head.sha.slice(0, 7)} message`);
    });
  }
  await t.test('a deleted path does not count', t => {
    const repo = fixture(t, {change: (dir, git) => git('rm', '-q', 'old.txt')});
    assertClean(runScript(repo, 'event', {terms: 'old.txt'}), repo.pr.head.sha);
  });
});

test('a recheck still sees the changes after the pull request was merged', t => {
  const repo = fixture(t, {content: 'synthetic_marker\n'});
  repo.git('merge', '-q', '--squash', 'topic');
  repo.git('reset', '-q');
  fs.copyFileSync(script, path.join(repo.checkout, 'scripts/check-blocked-terms.cjs'));
  repo.git('add', '.');
  repo.git('-c', 'user.name=Test', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'Squash');
  assertBlocked(runScript(repo, 'recheck'), 'added lines in changed file #1');
});

// Runs the workflows' own shell steps. PATH holds only the stubs below, so a
// real gh is never found. The git stub fails if it can see the terms.
function shell(t, repo) {
  const bin = path.join(repo.dir, 'bin');
  const ghLog = path.join(repo.dir, 'gh.log');
  const gitLog = path.join(repo.dir, 'git.log');
  const find = name => repo.env.PATH.split(path.delimiter).map(dir => path.join(dir, name)).find(file => path.isAbsolute(file) && fs.existsSync(file));
  const stub = (name, text) => fs.writeFileSync(path.join(bin, name), `#!/bin/sh\n${text}\n`, {mode: 0o755});
  fs.mkdirSync(bin);
  stub('node', `exec '${process.execPath}' "$@"`);
  stub('git', `if [ -n "\${BLOCKED_TERMS+set}" ]; then echo leaked >> '${gitLog}'; exit 1; fi\necho ran >> '${gitLog}'\nexec '${find('git')}' "$@"`);
  stub('gh', `echo "$*" >> '${ghLog}'\n[ "$*" = 'api repos/example/repo/pulls/7' ] || { echo 'Synthetic Marker'; echo 'Synthetic Marker' >&2; exit 1; }\nexec /bin/cat '${path.join(repo.dir, 'api.json')}'`);
  const read = file => fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : '';
  const run = (file, name, env) => finish(spawnSync('/bin/bash', ['-e', '-c', stepCommand(file, name)], {
    cwd: repo.checkout, encoding: 'utf8', env: {...repo.env, PATH: bin, ...env},
  }));
  t.after(() => assert.doesNotMatch(read(gitLog), /leaked/));
  return {run, ghCalls: () => read(ghLog), gitCalls: () => read(gitLog)};
}

test('the recheck workflow steps fetch and check one pull request', unixShell, async t => {
  const recheck = (t, repo, {number = '7', ref = 'refs/heads/main', pr = {}} = {}) => {
    const sh = shell(t, repo);
    fs.writeFileSync(path.join(repo.dir, 'api.json'), JSON.stringify({...repo.pr, ...pr}));
    const env = {PR_NUMBER: number, GITHUB_REF: ref, GITHUB_REPOSITORY: 'example/repo'};
    for (const step of ['gate', 'fetch', 'check']) {
      const secret = step === 'check' ? {BLOCKED_TERMS: TERMS, PR_HEAD: 'refs/remotes/pull/head'} : {};
      const result = sh.run('blocked-terms-recheck.yml', steps[step], {...env, ...secret});
      if (result.status !== 0 || step === 'check') return {...result, step, sh};
    }
  };
  await t.test('clean', t => {
    const repo = fixture(t);
    const result = recheck(t, repo);
    assertClean(result, repo.pr.head.sha);
    assert.equal(result.sh.ghCalls(), 'api repos/example/repo/pulls/7\n');
    assert.match(result.sh.gitCalls(), /^(ran\n){5,}$/);
  });
  await t.test('blocked', t => assertBlocked(recheck(t, fixture(t, {content: 'synthetic marker\n'})), 'added lines in changed file #1'));
  await t.test('an unknown pull request', t => {
    const result = recheck(t, fixture(t), {number: '8'});
    assert.deepEqual([result.step, result.status, result.output], ['fetch', 1, 'The pull request data could not be read.\n']);
  });
  await t.test('a pull request without a head ref', t => {
    const repo = fixture(t);
    repo.git('push', '-q', 'origin', ':refs/pull/7/head');
    const result = recheck(t, repo);
    assert.deepEqual([result.step, result.status, result.output], ['fetch', 1, 'The pull request head could not be fetched.\n']);
  });
  await t.test('only main and one number are accepted', t => {
    const repo = fixture(t);
    const sh = shell(t, repo);
    const gate = (GITHUB_REF, PR_NUMBER) => sh.run('blocked-terms-recheck.yml', steps.gate, {GITHUB_REF, PR_NUMBER}).status;
    assert.equal(gate('refs/heads/main', '7'), 0);
    for (const ref of ['refs/heads/topic', 'refs/tags/main', '']) assert.equal(gate(ref, '7'), 1, ref);
    for (const number of ['', '0', '7 8', '7;true', '7\n8', '$(true)']) assert.equal(gate('refs/heads/main', number), 1, number);
  });
});

test('the pull request workflow steps check a fork head as data', unixShell, async t => {
  const run = (t, repo) => {
    const sh = shell(t, repo);
    const event = path.join(repo.dir, 'event.json');
    fs.writeFileSync(event, JSON.stringify(eventFor(repo.pr)));
    const fetched = sh.run('blocked-terms.yml', steps.fetchEvent, {PR_NUMBER: '7'});
    if (fetched.status !== 0) return fetched;
    const result = sh.run('blocked-terms.yml', steps.check, {BLOCKED_TERMS: TERMS, PR_HEAD: 'refs/remotes/pull/head', PR_NUMBER: '7', GITHUB_EVENT_PATH: event});
    assert.equal(sh.ghCalls(), '');
    return result;
  };
  await t.test('clean', t => {
    const repo = fixture(t);
    assertClean(run(t, repo), repo.pr.head.sha);
  });
  await t.test('blocked', t => assertBlocked(run(t, fixture(t, {content: 'synthetic marker\n'})), 'added lines in changed file #1'));
  await t.test('a push after the event', t => {
    const repo = fixture(t, {content: 'synthetic marker\n'});
    repo.pushAgain('clean\n');
    assertRefused(run(t, repo), 'the fetched commit is not the pull request head');
  });
  await t.test('no head ref', t => {
    const repo = fixture(t);
    repo.git('push', '-q', 'origin', ':refs/pull/7/head');
    assert.deepEqual(run(t, repo), {status: 1, output: 'The pull request head could not be fetched.\n'});
  });
});

test('only the pull request workflow can report the required check', () => {
  const jobNames = text => [...text.matchAll(/^    name: (.*)$/gm)].map(match => match[1]);
  const required = readWorkflow('blocked-terms.yml');
  const manual = readWorkflow('blocked-terms-recheck.yml');
  assert.deepEqual(jobNames(required), ['Blocked terms']);
  assert.deepEqual(jobNames(manual), ['Blocked terms recheck']);
  assert.doesNotMatch(required, /workflow_dispatch|^    if:/m);
  assert.doesNotMatch(manual, /pull_request_target/);
  for (const file of fs.readdirSync(path.join(root, '.github/workflows'))) {
    if (file !== 'blocked-terms.yml') assert.ok(!jobNames(readWorkflow(file)).includes('Blocked terms'), file);
  }
});

test('both workflows give the check its number and head, and only that step the terms', () => {
  for (const [file, fetch, number] of [
    ['blocked-terms.yml', steps.fetchEvent, 'github.event.pull_request.number'],
    ['blocked-terms-recheck.yml', steps.fetch, 'inputs.pull_request'],
  ]) {
    const text = readWorkflow(file);
    const check = workflowStep(file, steps.check);
    for (const step of [check, workflowStep(file, fetch)]) assert.ok(step.includes(`PR_NUMBER: \${{ ${number} }}\n`), file);
    assert.match(check, /PR_HEAD: refs\/remotes\/pull\/head\n/);
    assert.match(check, /BLOCKED_TERMS: \$\{\{ secrets\.BLOCKED_TERMS \}\}\n/);
    assert.doesNotMatch(check, /token/i);
    assert.equal(text.split('secrets.').length, 2, `${file} reads a secret outside the check step`);
    assert.match(text, /persist-credentials: false/);
    assert.doesNotMatch(text, /: write/);
  }
});
