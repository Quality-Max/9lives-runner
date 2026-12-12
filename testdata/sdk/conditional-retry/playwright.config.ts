import {defineConfig} from '@playwright/test';

export default defineConfig({
  workers: 1,
  retries: [{count: 1, condition: /temporary outage/}],
  retryStrategy: 'deferred',
  use: {locateOnlyVisible: true},
});
