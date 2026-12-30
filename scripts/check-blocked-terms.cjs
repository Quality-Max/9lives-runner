// Fails a pull request whose branch name, title, body, commit messages, added
// file paths or added lines contain a blocked term. The terms come from the
// BLOCKED_TERMS secret (one per line or comma-separated) so this public
// repository never lists them. Output names only where a term was found,
// never the term or the matching text.
const {execFileSync} = require('node:child_process');
const fs = require('node:fs');

// Lowercase ASCII letters and digits only, so "Foo Bar", "foo-bar", "foo_bar"
// and "FooBar" all compare equal and accents do not hide a match.
function normalize(text) {
  return String(text).normalize('NFKD').replace(/[̀-ͯ]/g, '').toLowerCase().replace(/[^a-z0-9]/g, '');
}

function parseTerms(raw) {
  return [...new Set(String(raw || '').split(/[\n,]/).map(normalize).filter(Boolean))];
}

function containsTerm(text, terms) {
  const value = normalize(text);
  return terms.some(term => value.includes(term));
}

// Labels of the sources that contain a blocked term, in order.
function findBlocked(sources, terms) {
  return [...new Set(sources.filter(source => containsTerm(source.text, terms)).map(source => source.label))];
}

// Added lines grouped by destination path from `git diff -U0` output.
function addedLines(diff) {
  const files = new Map();
  let current;
  let header = false;
  for (const line of diff.split('\n')) {
    if (line.startsWith('diff --git ')) {
      header = true;
      current = undefined;
    } else if (header && line.startsWith('@@')) {
      header = false;
    } else if (header && line.startsWith('+++ ')) {
      current = line === '+++ /dev/null' ? undefined : line.replace(/^\+\+\+ "?b\//, '').replace(/"$/, '');
      if (current !== undefined && !files.has(current)) files.set(current, []);
    } else if (!header && current !== undefined && line.startsWith('+')) {
      files.get(current).push(line.slice(1));
    }
  }
  return files;
}

// A reason not to pass. Its message is fixed text, never git output, pull
// request data or a term.
class Refusal extends Error {}

function git(args, options = {}) {
  try {
    return execFileSync('git', ['-c', 'core.quotePath=false', ...args], {
      encoding: 'utf8', maxBuffer: 512 * 1024 * 1024, ...options, stdio: ['pipe', 'pipe', 'ignore'],
    });
  } catch {
    throw new Refusal(`git ${args[0]} failed`);
  }
}

const isSha = value => typeof value === 'string' && /^[0-9a-f]{40}$/.test(value);
const isText = value => typeof value === 'string' && value.trim() !== '';

// Why the pull request data cannot be checked, or undefined.
function metadataProblem(pr, number) {
  if (!/^[1-9][0-9]{0,9}$/.test(number || '')) return 'the pull request number is not valid';
  if (pr === null || typeof pr !== 'object') return 'the pull request data is missing';
  if (pr.number !== Number(number)) return 'the pull request data is for another pull request';
  if (!isText(pr.title)) return 'the pull request data has no title';
  if (pr.body !== null && typeof pr.body !== 'string') return 'the pull request data has no description field';
  if (!isText(pr.head?.ref) || !isText(pr.base?.ref)) return 'the pull request data has no branch names';
  if (!isSha(pr.head.sha) || !isSha(pr.base.sha)) return 'the pull request data has no base and head commit';
  return undefined;
}

// Commit messages from `git cat-file --batch` output for the given commits.
// Each object is framed by its byte length, so nothing in a message can end
// its record early or be taken for another commit.
function commitMessages(output, shas) {
  const messages = [];
  let offset = 0;
  for (const sha of shas) {
    const lineEnd = output.indexOf('\n', offset);
    const header = output.toString('latin1', offset, Math.max(offset, lineEnd)).match(/^([0-9a-f]{40}) commit ([0-9]+)$/);
    if (!isSha(sha) || header?.[1] !== sha) throw new Refusal('the commit list could not be read');
    const start = lineEnd + 1;
    const end = start + Number(header[2]);
    const bodyStart = output.indexOf('\n\n', start);
    if (output[end] !== 10 || bodyStart === -1 || bodyStart >= end) throw new Refusal('a commit could not be read');
    const body = output.subarray(bodyStart + 2, end);
    messages.push({sha, text: body.toString('utf8')});
    // The declared encoding can be wrong, so the UTF-8 reading stays as well.
    const encoding = output.toString('latin1', start, bodyStart).match(/^encoding (.*)$/m)?.[1];
    if (encoding !== undefined) {
      try {
        messages.push({sha, text: new TextDecoder(encoding).decode(body)});
      } catch {
        throw new Refusal('a commit message has an unknown encoding');
      }
    }
    offset = end + 1;
  }
  if (offset !== output.length) throw new Refusal('the commit list could not be read');
  return messages;
}

// Every text a pull request publishes, labelled without repeating its content.
function pullRequestSources(pr) {
  const sources = [
    {label: 'branch name', text: pr.head.ref},
    {label: 'title', text: pr.title},
    {label: 'description', text: pr.body || ''},
  ];
  const head = pr.head.sha;
  const base = git(['merge-base', pr.base.sha, head]).trim();
  const shas = git(['rev-list', `${base}..${head}`]).split('\n').filter(Boolean);
  if (shas.length === 0) throw new Refusal('the pull request has no commits to check');
  const objects = git(['cat-file', '--batch'], {encoding: 'buffer', input: Buffer.from(`${shas.join('\n')}\n`)});
  for (const {sha, text} of commitMessages(objects, shas)) {
    sources.push({label: `commit ${sha.slice(0, 7)} message`, text});
  }
  const files = addedLines(git(['diff', '--no-color', '--no-ext-diff', '-U0', '-M', base, head]));
  let index = 0;
  for (const [file, lines] of files) {
    index += 1;
    sources.push({label: `changed file #${index} path`, text: file});
    sources.push({label: `added lines in changed file #${index}`, text: lines.join('\n')});
  }
  // A pure rename, an empty file and a binary file have no +++ line above, and
  // git escapes unusual characters in that line. -z lists every path verbatim.
  const paths = git(['diff', '--name-only', '-z', '--no-ext-diff', '--diff-filter=d', '-M', base, head]);
  for (const file of paths.split('\0').filter(file => file && !files.has(file))) {
    index += 1;
    sources.push({label: `changed file #${index} path`, text: file});
  }
  return sources;
}

// The workflow's event, or for a recheck the pull request from the API.
function readPullRequest() {
  const recheck = process.env.RECHECK_PR_PATH;
  try {
    const data = JSON.parse(fs.readFileSync(recheck || process.env.GITHUB_EVENT_PATH, 'utf8'));
    return recheck ? data : data.pull_request;
  } catch {
    throw new Refusal('the pull request data could not be read');
  }
}

function check() {
  const terms = parseTerms(process.env.BLOCKED_TERMS);
  // Git does not need the terms, so its processes do not inherit them.
  delete process.env.BLOCKED_TERMS;
  if (terms.length === 0) throw new Refusal('BLOCKED_TERMS is not configured');
  const pr = readPullRequest();
  const problem = metadataProblem(pr, process.env.PR_NUMBER);
  if (problem) throw new Refusal(problem);
  // The head can move between the event and the fetch. The result must be about
  // the commit the pull request data names; a newer push starts its own run.
  const fetched = git(['rev-parse', '--verify', `${process.env.PR_HEAD || pr.head.sha}^{commit}`]).trim();
  if (fetched !== pr.head.sha) throw new Refusal('the fetched commit is not the pull request head');
  console.log(`Checking pull request #${pr.number} at ${pr.head.sha}.`);
  return findBlocked(pullRequestSources(pr), terms);
}

function main() {
  let found;
  try {
    found = check();
  } catch (error) {
    const reason = error instanceof Refusal ? error.message : 'the check failed unexpectedly';
    console.error(`Refusing to pass the check: ${reason}.`);
    return 1;
  }
  if (found.length === 0) {
    console.log('No blocked terms found.');
    return 0;
  }
  console.error('Blocked terms found in:');
  for (const label of found) console.error(`- ${label}`);
  console.error('Remove them, rename the branch or rewrite the commits, then push again.');
  return 1;
}

if (require.main === module) process.exitCode = main();

module.exports = {addedLines, commitMessages, containsTerm, findBlocked, metadataProblem, normalize, parseTerms};
