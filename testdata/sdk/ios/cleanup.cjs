// Smoke-only reporter. Never print worker output, errors or annotation text.
module.exports = class {
  static marker = /ios-cleanup=((?:SIGTERM|SIGKILL|device|ownership|scratch)-(?:EACCES|EBUSY|ENOTEMPTY|EPERM|ENOENT|ENAMETOOLONG|EMFILE|ENFILE|unknown)-(?:unlink|rmdir|scandir|lstat|kill|unknown)|unknown)/;
  printsToStdio() { return true; }
  onTestEnd(_, result) {
    const marker = result.annotations.find(a => a.type === 'ios-cleanup');
    if (!marker) return;
    const text = 'ios-cleanup=' + marker.description;
    console.error(this.constructor.marker.exec(text)?.[0] === text ? text : 'ios-cleanup=unknown');
  }
};
