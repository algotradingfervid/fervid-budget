import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';

/*
 * Round 4, task STALE (ADM-06): the Roles screen draws the matrix twice, a
 * desktop table and a phone accordion, and only one of them submits. A data
 * scope chosen in one rendering must still be chosen after the screen
 * crosses 860px (a tablet rotation), and it is the scope that gets saved.
 */

const LANDSCAPE = { width: 1024, height: 768 };
const PORTRAIT = { width: 768, height: 1024 };

/** Copies the seeded Requester role (request scope Own) and opens the copy. */
async function r4StaleCopyRequester(page: Page, runId: string): Promise<string> {
  await page.goto('/roles');
  await page.locator('.segmented a', { hasText: /^Requester$/ }).click();
  await page.getByRole('button', { name: 'Copy this role' }).click();
  const name = `Scope ${runId}`;
  await page.locator('#cr-name').fill(name);
  await page.getByRole('button', { name: 'Copy role' }).click();
  await expect(page.locator('#rname')).toHaveValue(name);
  return page.url();
}

test.describe('roles scope survives a rotation (ADM-06)', () => {
  test('a scope chosen on the desktop table is kept by the phone accordion and saved', async ({ adminPage: page, runId }) => {
    await page.setViewportSize(LANDSCAPE);
    const roleURL = await r4StaleCopyRequester(page, runId);
    await expect(page.locator('input[name="scope_request"][value="own"]')).toBeChecked();

    await page.locator('input[name="scope_request"][value="all"]').check();
    await page.setViewportSize(PORTRAIT);

    const phoneAll = page.locator('input[name="m_scope_request"][value="all"]');
    await expect(phoneAll).toBeChecked();
    await expect(phoneAll).toBeEnabled();
    await expect(page.locator('label', { has: phoneAll })).toHaveClass(/is-on/);
    await expect(page.locator('label', { has: page.locator('input[name="m_scope_request"][value="own"]') })).not.toHaveClass(/is-on/);

    await page.getByRole('button', { name: 'Save role' }).click();
    await page.waitForURL(/\/roles\?role=\d+$/);
    await page.setViewportSize(LANDSCAPE);
    await page.goto(roleURL);
    await expect(page.locator('input[name="scope_request"][value="all"]')).toBeChecked();
  });

  test('a scope chosen on the phone accordion is kept by the desktop table and saved', async ({ adminPage: page, runId }) => {
    await page.setViewportSize(PORTRAIT);
    const roleURL = await r4StaleCopyRequester(page, runId);

    // The accordion row holding the request scope opens first.
    await page.locator('.pa-item', { has: page.locator('input[name="m_scope_request"]') }).locator('.pa-head').click();
    await page.locator('input[name="m_scope_request"][value="all"]').check();
    await page.setViewportSize(LANDSCAPE);

    const desktopAll = page.locator('input[name="scope_request"][value="all"]');
    await expect(desktopAll).toBeChecked();
    await expect(page.locator('label', { has: desktopAll })).toHaveClass(/is-on/);

    await page.getByRole('button', { name: 'Save role' }).click();
    await page.waitForURL(/\/roles\?role=\d+$/);
    await page.goto(roleURL);
    await expect(page.locator('input[name="scope_request"][value="all"]')).toBeChecked();
  });

  // Positive control: with no change of width, the chosen scope saves as before.
  test('a scope chosen without a rotation saves', async ({ adminPage: page, runId }) => {
    await page.setViewportSize(LANDSCAPE);
    const roleURL = await r4StaleCopyRequester(page, runId);
    await page.locator('input[name="scope_request"][value="assigned"]').check();
    await page.getByRole('button', { name: 'Save role' }).click();
    await page.waitForURL(/\/roles\?role=\d+$/);
    await page.goto(roleURL);
    await expect(page.locator('input[name="scope_request"][value="assigned"]')).toBeChecked();
  });
});
