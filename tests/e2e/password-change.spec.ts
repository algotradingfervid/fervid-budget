import type { Browser } from '@playwright/test';
import { createUser, expect, login, test } from './fixtures';

/*
 * PASSWORD: Change password (/account/password) works as a plain form with
 * JavaScript off. A refusal draws the form again with the reason; a change
 * keeps this browser signed in and signs every other session out.
 */

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'One browser proves the plain form.');
});

async function passwordSignIn(browser: Browser, email: string, password: string, js: boolean) {
  const context = await browser.newContext({ javaScriptEnabled: js });
  const page = await context.newPage();
  await login(page, email, password);
  return page;
}

test('change password with JavaScript off keeps this session and ends the others', async ({ adminPage, browser, runId }) => {
  const user = await createUser(adminPage, 'PwChange', runId, [/^Requester/]);
  const page = await passwordSignIn(browser, user.email, user.password, false);
  const other = await passwordSignIn(browser, user.email, user.password, true);
  try {
    await page.locator('.side-account').click();
    await expect(page).toHaveURL(/\/account\/password$/);
    await expect(page.getByRole('heading', { name: 'Change password' })).toBeVisible();

    // A wrong current password is refused in place.
    await page.getByLabel('Current password').fill('NotMyPassword123');
    await page.getByLabel('New password', { exact: true }).fill('ChangedPass12345');
    await page.getByLabel('Confirm new password').fill('ChangedPass12345');
    await page.getByRole('button', { name: 'Change password' }).click();
    await expect(page.locator('.alert.error')).toHaveText(/your current password is not correct/i);
    await expect(page).toHaveURL(/\/account\/password$/);

    // The right one changes it.
    await page.getByLabel('Current password').fill(user.password);
    await page.getByLabel('New password', { exact: true }).fill('ChangedPass12345');
    await page.getByLabel('Confirm new password').fill('ChangedPass12345');
    await page.getByRole('button', { name: 'Change password' }).click();
    await expect(page.locator('.alert.success')).toContainText('Your password has been changed.');

    // This browser is still signed in; the other one is not.
    await page.goto('/notifications');
    await expect(page).toHaveURL(/\/notifications$/);
    await other.goto('/notifications');
    await expect(other).toHaveURL(/\/login/);
    await login(other, user.email, 'ChangedPass12345');
  } finally {
    await page.context().close();
    await other.context().close();
  }
});
