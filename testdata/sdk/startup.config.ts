import {defineConfig} from '@playwright/test';
export default defineConfig({
  testDir: './startup', workers: 1, retries: 0, timeout: 720_000,
  projects: [{name: 'android:finance'}, {name: 'ios:finance'}],
  use: {screenshot: 'off', trace: 'off', video: 'off'},
});
