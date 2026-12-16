import {defineConfig} from '@playwright/test';

export default defineConfig({
  testDir: './batch', workers: 1, retries: 0, timeout: 420_000,
  projects: [{name: 'android:finance'}, {name: 'ios:finance'}],
});
