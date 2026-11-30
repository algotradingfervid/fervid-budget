import { createHash, randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { test, expect, createDataEntryUser, login } from './fixtures';

/*
 * The "Set a new password" page opened from an emailed reset link must be
 * submittable in a real browser. A no-referrer policy on that page once made
 * Chromium post the form with "Origin: null", which the cross-origin check
 * refused with 403, so no emailed reset could ever be finished.
 *
 * The e2e server has no mail set up, so the link is made the way
 * sendResetLink makes it: a random token whose SHA-256 is stored in
 * password_resets for 30 minutes, written straight into this run's database.
 */

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'One browser proves the form posts.');
});

function resetLinkFor(email: string): string {
  const db = process.env.FERVID_E2E_DB;
  if (!db) throw new Error('FERVID_E2E_DB is not set: run the spec through playwright.config.ts');
  const token = randomBytes(32).toString('hex');
  const hash = createHash('sha256').update(token).digest('hex');
  const now = Math.floor(Date.now() / 1000);
  execFileSync('sqlite3', ['-cmd', '.timeout 5000', db,
    `INSERT INTO password_resets(token_hash,user_id,expires_at,created_at) SELECT '${hash}', id, ${now + 1800}, ${now} FROM users WHERE email='${email.replace(/'/g, "''")}'`]);
  return `/login/reset?token=${token}`;
}

test('a password reset link can be completed in the browser', async ({ adminPage, browser, runId }) => {
  const user = await createDataEntryUser(adminPage, `reset-${runId}`);
  const link = resetLinkFor(user.email);
  const context = await browser.newContext();
  const page = await context.newPage();
  try {
    await page.goto(link);
    await expect(page.getByRole('heading', { name: 'Set a new password' })).toBeVisible();
    const newPassword = 'ResetFromLink12345';
    await page.getByLabel('New password').fill(newPassword);
    await page.getByLabel('Confirm password').fill(newPassword);
    const [response] = await Promise.all([
      page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/login/reset'),
      page.getByRole('button', { name: 'Reset password' }).click()
    ]);
    expect(response.status()).toBe(200);
    await expect(page.getByText('Your password has been reset. Sign in with your new password.')).toBeVisible();
    await login(page, user.email, newPassword);
  } finally {
    await context.close();
  }
});
