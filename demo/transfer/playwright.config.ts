import {defineConfig} from '@playwright/test';

export default defineConfig({
  testDir: '.', workers: 1, retries: 0,
  projects: [
    {name: 'web:finance', use: {browserName: 'chromium'}},
    {name: 'android:finance', timeout: 240_000},
    {name: 'ios:finance', timeout: 720_000},
  ],
  use: {screenshot: 'off', trace: 'off', video: 'off'},
});
