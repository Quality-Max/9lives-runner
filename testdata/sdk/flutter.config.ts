import {defineConfig} from '@playwright/test';
export default defineConfig({
  testDir: './flutter', workers: 1, retries: 0, timeout: 450000,
  projects: [{name: 'ios:flutter'}, {name: 'android:flutter'}],
  use: {screenshot: 'off', trace: 'off', video: 'off'},
});
