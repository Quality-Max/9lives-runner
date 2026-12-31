import {test, expect} from '@9l/playwright';

// Playwright applies a declared fail in the worker, so before the first
// attempt these tests still read expectedStatus "passed" and carry only a
// "fail" annotation. The first three are declarations; the receipt counts
// only the last two, whose expectation exists because test.fail() ran.
test.fail('declared by its title form', () => {
  expect(1).toBe(2);
});

test.describe('unconditional suite modifier', () => {
  test.fail();
  test('declared by its suite', () => {
    expect(1).toBe(2);
  });
});

test.describe('static suite condition', () => {
  test.fail(true, 'known defect');
  test('declared by a static condition', () => {
    expect(1).toBe(2);
  });
});

test.describe('runtime suite condition', () => {
  test.fail(({browserName}) => browserName === 'chromium');
  test('expected by a condition function', () => {
    expect(1).toBe(2);
  });
});

test('expected by a call in the body', () => {
  test.fail();
  expect(1).toBe(2);
});

// Skip and fixme take precedence over a suite's fail.
test.describe('failing suite', () => {
  test.fail();
  test.fixme('declared fixme inside a failing suite', () => {});
});
