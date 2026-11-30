import { defineConfig } from '@playwright/test';
import * as path from 'path';

const OUT = path.join(__dirname, '.out');

export default defineConfig({
  testDir: './specs',
  globalSetup: require.resolve('./fixtures/global-setup'),
  outputDir: path.join(OUT, 'test-results'),
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: true,
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: [['list'], ['html', { open: 'never', outputFolder: path.join(OUT, 'report') }]],
  use: {
    browserName: 'chromium',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    deviceScaleFactor: 1,
    colorScheme: 'light',
    // reducedMotion is a context option in this Playwright, not a top-level `use` key.
    contextOptions: { reducedMotion: 'reduce' },
    timezoneId: 'UTC',
    locale: 'en-US',
  },
  projects: [
    { name: 'desktop-1280', use: { viewport: { width: 1280, height: 800 } } },
    { name: 'desktop-1440', use: { viewport: { width: 1440, height: 900 } } },
    { name: 'desktop-1920', use: { viewport: { width: 1920, height: 1080 } } },
    { name: 'desktop-2560', use: { viewport: { width: 2560, height: 1440 } } },
  ],
});
