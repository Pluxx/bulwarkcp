import { defineConfig, devices } from '@playwright/test';

/** Runs against the finished build with the real CSP: `pnpm build` first. Reports go to /tmp. */
export default defineConfig({
  testDir: 'tests/e2e',
  outputDir: '/tmp/bcp-e2e',
  fullyParallel: true,
  workers: 6,
  reporter: 'line',
  use: { ...devices['Desktop Chrome'], baseURL: 'http://localhost:4174', trace: 'retain-on-failure' },
  webServer: { command: 'node scripts/serve.ts 4174', url: 'http://localhost:4174/theme.js' },
});
