const { createHash } = require('node:crypto');
const { realpathSync, writeFileSync } = require('node:fs');

const digest = value => createHash('sha256').update(value).digest('hex');

module.exports = class IsolationReporter {
  constructor() {
    this.order = new Map();
    this.files = new Map();
    this.hasError = false;
    this.limit = Number(process.env.NINELIVES_ISOLATION_MAX_TESTS);
  }

  onBegin(_config, suite) {
    this.suite = suite;
  }

  onTestBegin(test) {
    if (this.order.size < this.limit && !this.order.has(test.id)) this.order.set(test.id, this.order.size + 1);
  }

  onError() { this.hasError = true; }

  onEnd() {
    const tests = this.suite?.allTests() ?? [];
    if (this.hasError || tests.length === 0 || tests.length > this.limit) return;
    const rows = tests.map(test => {
      let file = test.parent;
      while (file && file.type !== 'file') file = file.parent;
      const path = file?.location?.file ?? test.location.file;
      if (!this.files.has(path)) {
        let canonical = realpathSync(path);
        if (process.platform === 'win32') canonical = canonical.toLowerCase();
        this.files.set(path, digest(canonical));
      }
      const project = test.parent.project();
      const status = test.outcome();
      return {
        testId: digest(test.id),
        fileId: this.files.get(path),
        projectId: project?.name ? digest(project.name) : undefined,
        hasProjectSetup: Boolean(project?.dependencies?.length || project?.teardown),
        line: test.location.line,
        order: this.order.get(test.id),
        status,
        unfinished: test.results.some(result => result.status === 'interrupted') ||
          (status === 'skipped' && test.expectedStatus !== 'skipped' &&
            test.results.every(result => result.status === 'skipped')),
        retried: test.results.some(result => result.retry > 0),
      };
    });
    writeFileSync(process.env.NINELIVES_ISOLATION_EVIDENCE, JSON.stringify(rows), { flag: 'wx', mode: 0o600 });
  }

  printsToStdio() { return false; }
};
