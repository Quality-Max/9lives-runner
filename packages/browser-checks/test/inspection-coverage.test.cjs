const assert = require('node:assert/strict');
const test = require('node:test');

const { inspectionCoverage } = require('../dist/inspect-page.js');

const seen = {
  domSettled: true, controls: { total: 3, examined: 3 }, namesEstimated: false,
  formsRequested: true, treeRequested: true, tree: { total: 9, examined: 9 },
};
const statuses = (coverage) => coverage.parts.map((entry) => `${entry.part} ${entry.status}`);

test('every part of an inspection is accounted for', () => {
  const all = inspectionCoverage(seen);
  assert.deepEqual(statuses(all), ['headings completed', 'controls completed', 'forms completed', 'accessibility_tree completed']);
  assert.equal(all.complete, true);
  const none = inspectionCoverage({ ...seen, formsRequested: false, treeRequested: false });
  assert.deepEqual(statuses(none).slice(2), ['forms not_run', 'accessibility_tree not_run']);
  assert.equal(none.complete, true);
});

test('an unreadable tree leaves the tree and the names incomplete', () => {
  const failed = inspectionCoverage({ ...seen, namesEstimated: true, tree: undefined });
  assert.equal(failed.complete, false);
  assert.deepEqual(statuses(failed), ['headings completed', 'controls incomplete', 'forms completed', 'accessibility_tree incomplete']);
  assert.ok(failed.parts.every((entry) => (entry.status === 'incomplete') === Boolean(entry.reason)));
  // A tree nobody asked for is not a gap, but the names still come from it.
  const unasked = inspectionCoverage({ ...seen, namesEstimated: true, tree: undefined, treeRequested: false });
  assert.deepEqual(statuses(unasked).slice(1), ['controls incomplete', 'forms completed', 'accessibility_tree not_run']);
  assert.equal(unasked.complete, false);
});

test('a bounded list is complete and says what it leaves out', () => {
  const bounded = inspectionCoverage({ ...seen, controls: { total: 400, examined: 250 }, domSettled: false });
  assert.equal(bounded.complete, true);
  assert.equal(bounded.domSettled, false);
  assert.deepEqual(bounded.parts[1], { part: 'controls', status: 'completed', total: 400, examined: 250 });
});
