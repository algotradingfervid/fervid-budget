import { defineConfig, devices } from '@playwright/test';
import base from '../../playwright.config';

// The narrated demo recordings (see README.md): one desktop window, video always on, a little
// slow-motion so a viewer can follow. Runs on its own port and database.
process.env.FERVID_E2E_PORT ??= '4197';

export default defineConfig({
  ...base,
  testDir: '.',
  testIgnore: [],
  outputDir: '../../output/playwright/demo',
  reporter: [['list']],
  // The server must run from the repo root, or /static and ./cmd/server are not found.
  webServer: { ...(base.webServer as object), cwd: '../..' } as typeof base.webServer,
  use: {
    ...base.use,
    viewport: { width: 1280, height: 800 },
    video: { mode: 'on', size: { width: 1280, height: 800 } },
    launchOptions: { slowMo: 250 }
  },
  projects: [{ name: 'demo', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } } }]
});
