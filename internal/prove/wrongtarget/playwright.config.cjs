module.exports = {
  testDir: '.',
  workers: 1,
  retries: 0,
  timeout: 5000,
  expect: { timeout: 500 },
  use: {
    browserName: 'chromium',
    serviceWorkers: 'block',
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
};
