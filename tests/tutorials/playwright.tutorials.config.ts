import path from 'node:path';
import { defineConfig, devices } from '@playwright/test';

// Tutorial recordings (README.md). Each run starts its own server on its own
// port (FERVID_TUTORIAL_PORT, default 4221) with a brand-new, empty company in
// output/tutorials/runtime/<port>/ — never the e2e (4173), audit (4301–4310)
// or demo (4197) servers or databases. Several videos can record at once on
// different ports.
const port = Number(process.env.FERVID_TUTORIAL_PORT ?? 4221);
const repo = path.resolve(__dirname, '../..');

export default defineConfig({
  testDir: '.',
  testMatch: /\d\d-.*\.spec\.ts$/,
  outputDir: path.join(repo, `output/tutorials/playwright-${port}`),
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  timeout: 20 * 60_000,
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    viewport: { width: 1280, height: 800 },
    actionTimeout: 15_000,
    navigationTimeout: 30_000,
    trace: 'off',
    video: 'off' // tutorial.ts records its own window
  },
  projects: [{ name: 'tutorial', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1 } }],
  webServer: {
    // serve.sh wipes and re-creates this port's database on every start, and
    // must run from the repo root (static files are served relative to it).
    command: `tests/tutorials/serve.sh ${port}`,
    cwd: repo,
    url: `http://127.0.0.1:${port}/login`,
    // Never reuse: every recording must start from the empty company.
    reuseExistingServer: false,
    timeout: 120_000,
    stdout: 'pipe',
    stderr: 'pipe'
  }
});
