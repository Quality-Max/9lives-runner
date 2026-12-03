import { defineConfig } from '@playwright/test';
import base from '../playwright.config';

export default defineConfig({
  ...base,
  // This control models a project that discovers the original file but not
  // its sibling candidate. The proposal itself remains a valid locator edit.
  testMatch: process.env.NINELIVES_REPAIR_ORIGINAL_ONLY === '1' ? '**/repair.spec.ts' : undefined,
});
