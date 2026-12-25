import {relative, isAbsolute, sep} from 'node:path';
import type {FullConfig, FullResult, Reporter, Suite, TestCase} from '@playwright/test/reporter';

// Native Playwright mode. No engine protocol, project imports or file writes.
const limit = 100;

function describe(test: TestCase, root: string) {
  const file = relative(root, test.location.file);
  const last = test.results.at(-1);
  return {
    id: /^[a-f0-9-]{1,128}$/i.test(test.id) ? test.id : undefined,
    file: file.length <= 256 && !isAbsolute(file) && !file.startsWith('..' + sep) ? file.split(sep).join('/') : undefined,
    line: test.location.line,
    outcome: last ? test.outcome() : 'notRun',
    expectedStatus: test.expectedStatus,
    status: last?.status ?? 'notRun',
    attempts: test.results.length,
    errorLine: last?.error?.location?.file === test.location.file ? last.error.location.line : undefined,
  };
}

export function agentReport(root: string, tests: TestCase[], status: FullResult['status'], errors: number) {
  const counts = {expected: 0, unexpected: 0, skipped: 0, flaky: 0, notRun: 0};
  const failures: TestCase[] = [], others: TestCase[] = [];
  for (const test of tests) {
    const outcome = test.results.length ? test.outcome() : 'notRun';
    counts[outcome]++;
    const target = outcome === 'unexpected' ? failures : others;
    if (target.length < limit) target.push(test);
  }
  return {
    format: '9lives/playwright', version: 1, status, errors, selected: tests.length, counts,
    truncated: tests.length > limit,
    tests: failures.concat(others).slice(0, limit).map(test => describe(test, root)),
  };
}

export default class AgentReporter implements Reporter {
  private root = '';
  private suite?: Suite;
  private errors = 0;

  printsToStdio() { return true; }
  onBegin(config: FullConfig, suite: Suite) {
    this.root = config.rootDir;
    this.suite = suite;
  }
  onError() { this.errors++; }
  onEnd(result: FullResult) {
    console.log(JSON.stringify(agentReport(this.root, this.suite?.allTests() ?? [], result.status, this.errors)));
  }
}
