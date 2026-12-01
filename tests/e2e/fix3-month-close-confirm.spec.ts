import type { Page } from '@playwright/test';
import { admin, createApprovedRequest, expect, login, payerPage, test, today } from './fixtures';

/*
 * FIX3 (P1): Month Close after the variance grid redraws in place.
 *
 * The Lock and Unlock forms carry a <noscript> tick box for when there is no
 * confirm dialog. htmx parses a swapped response with scripting off, so the
 * noscript's hidden "noscript=1" field used to come back as a live field:
 * after changing the Month filter, Lock Month posted noscript=1 without the
 * tick and was refused even though the confirm dialog had been accepted.
 *
 * Far-off months keep these locks away from every other spec's data; each
 * test reopens its months first because the e2e database is reused locally.
 */

test.beforeEach(async ({}, testInfo) => {
  test.skip(testInfo.project.name !== 'chromium', 'Runs once; the forms are the same on mobile.');
});

// Four years ahead: far from every other spec's months, and inside the
// grid's range (January 2000 to five years from now).
const fix3Year = new Date().getFullYear() + 4;
const FIX3_A = `${fix3Year}-03`;
const FIX3_B = `${fix3Year}-04`;
const refusal = /tick the box to confirm/i;

/** Leaves `month` unlocked, through the grid's own form (JavaScript on). */
async function fix3Reopen(page: Page, month: string) {
  await page.goto(`/grid?month=${month}`);
  const unlock = page.getByRole('button', { name: 'Unlock Month' });
  if ((await unlock.count()) === 0) return;
  await page.getByLabel('Unlock reason').fill('FIX3 reset');
  page.once('dialog', dialog => dialog.accept());
  await unlock.click();
  await expect(page.getByRole('button', { name: 'Lock Month', exact: true })).toBeVisible();
}

/** Changes the grid's Month filter, which redraws Month Close through htmx. */
async function fix3PickMonth(page: Page, month: string) {
  await page.getByLabel('Month', { exact: true }).fill(month);
  await expect(page).toHaveURL(new RegExp(`month=${month}`));
  await expect(page.locator(`.month-close form[action^="/months/${month}/"]`)).toHaveCount(1);
}

test('Lock and Unlock Month work after the Month filter redraws the grid', async ({ adminPage: page }) => {
  await fix3Reopen(page, FIX3_A);
  await fix3Reopen(page, FIX3_B);

  await page.goto(`/grid?month=${FIX3_A}`);
  await fix3PickMonth(page, FIX3_B);
  await page.getByLabel('Lock reason').fill('FIX3 close after filter');
  page.once('dialog', dialog => dialog.accept());
  await page.getByRole('button', { name: 'Lock Month', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Unlock Month' })).toBeVisible();
  await expect(page.locator('body')).not.toContainText(refusal);
  await expect(page.locator('.locked')).toContainText(`Month ${FIX3_B} is locked`);
  if (process.env.FIX3_SHOTS) await page.screenshot({ path: `${process.env.FIX3_SHOTS}/locked-after-filter.png`, fullPage: true });

  // Away and back again, then unlock from the redrawn form.
  await fix3PickMonth(page, FIX3_A);
  await fix3PickMonth(page, FIX3_B);
  await page.getByLabel('Unlock reason').fill('FIX3 reopen after filter');
  page.once('dialog', dialog => dialog.accept());
  await page.getByRole('button', { name: 'Unlock Month' }).click();
  await expect(page.getByRole('button', { name: 'Lock Month', exact: true })).toBeVisible();
  await expect(page.locator('body')).not.toContainText(refusal);

  // And a redrawn form has no live no-JS fields.
  await fix3PickMonth(page, FIX3_A);
  await expect(page.locator('.month-close input[name="noscript"]')).toHaveCount(0);
  await expect(page.locator('.month-close input[name="confirm"]')).toHaveCount(0);
});

test('Lock and Unlock Month work on a fresh load, and a dismissed confirm changes nothing', async ({ adminPage: page }) => {
  await fix3Reopen(page, FIX3_A);

  await page.goto(`/grid?month=${FIX3_A}`);
  await page.getByLabel('Lock reason').fill('FIX3 dismissed');
  page.once('dialog', dialog => dialog.dismiss());
  await page.getByRole('button', { name: 'Lock Month', exact: true }).click();
  await page.goto(`/grid?month=${FIX3_A}`);
  await expect(page.getByRole('button', { name: 'Lock Month', exact: true })).toBeVisible();

  await page.getByLabel('Lock reason').fill('FIX3 close fresh');
  page.once('dialog', dialog => dialog.accept());
  await page.getByRole('button', { name: 'Lock Month', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Unlock Month' })).toBeVisible();
  await expect(page.locator('body')).not.toContainText(refusal);

  await page.getByLabel('Unlock reason').fill('FIX3 reopen fresh');
  page.once('dialog', dialog => dialog.accept());
  await page.getByRole('button', { name: 'Unlock Month' }).click();
  await expect(page.getByRole('button', { name: 'Lock Month', exact: true })).toBeVisible();
  await expect(page.locator('body')).not.toContainText(refusal);
});

test('With JavaScript off, Lock and Unlock Month still ask for the tick', async ({ adminPage, browser }) => {
  await fix3Reopen(adminPage, FIX3_A);

  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  try {
    await login(page, admin.email, admin.password);
    await page.goto(`/grid?month=${FIX3_A}`);

    await page.getByLabel('Lock reason').fill('FIX3 no-JS close');
    await page.getByRole('button', { name: 'Lock Month', exact: true }).click();
    await expect(page.locator('body')).toContainText(refusal);
    await expect(page.getByRole('button', { name: 'Lock Month', exact: true })).toBeVisible();

    await page.getByLabel('Lock reason').fill('FIX3 no-JS close');
    await page.getByRole('checkbox', { name: /Yes, lock/ }).check();
    await page.getByRole('button', { name: 'Lock Month', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Unlock Month' })).toBeVisible();

    await page.getByLabel('Unlock reason').fill('FIX3 no-JS reopen');
    await page.getByRole('button', { name: 'Unlock Month' }).click();
    await expect(page.locator('body')).toContainText(refusal);
    await page.getByLabel('Unlock reason').fill('FIX3 no-JS reopen');
    await page.getByRole('checkbox', { name: /Yes, unlock/ }).check();
    await page.getByRole('button', { name: 'Unlock Month' }).click();
    await expect(page.getByRole('button', { name: 'Lock Month', exact: true })).toBeVisible();
  } finally {
    await context.close();
  }
});

/*
 * FIX3: a payment's first recording refuses a placeholder reference ("N/A"),
 * as a correction already did, and draws the form again as typed.
 */
test('Recording a payment refuses a placeholder reference and keeps the form', async ({ adminPage, runId }) => {
  const request = await createApprovedRequest(adminPage, `fix3-${runId}`, { amount: '1500' });
  const pay = await payerPage(adminPage);
  try {
    await pay.goto('/accounts-queue?tab=approved');
    const row = pay.locator('tr').filter({ has: pay.locator(`a[href="/requests/${request.id}"]`) });
    await row.getByRole('button', { name: 'Take for processing' }).click();
    await expect(pay).toHaveURL(new RegExp(`/payments/new\\?request=${request.id}$`));

    const submit = async (reference: string) => {
      await pay.getByLabel('Amount actually paid').fill('1500');
      await pay.getByLabel('Paid on').fill(today());
      await pay.getByLabel('Payment mode').selectOption('neft');
      await pay.getByLabel('Transaction / UTR reference').fill(reference);
      await pay.getByRole('button', { name: /Payment settled/ }).click();
      const sheet = pay.locator('.overlay .sheet');
      await expect(sheet).toBeVisible();
      await sheet.locator('input[name="settlement"][value="settled"]').check();
      await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
    };

    await submit('N/A');
    await expect(pay.locator('body')).toContainText(/is not a transaction reference\. Enter the UTR/i);
    // The confirm sheet is drawn again over the form, which keeps what was typed.
    await expect(pay.locator('input[name="reference_no"]')).toHaveValue('N/A');
    await expect(pay).not.toHaveURL(/\/payments\/\d+$/);
    if (process.env.FIX3_SHOTS) await pay.screenshot({ path: `${process.env.FIX3_SHOTS}/payment-placeholder-refused.png`, fullPage: true });
    await pay.locator('.overlay .sheet').getByRole('button', { name: 'Go back' }).click();

    await submit(`UTR-FIX3-${runId}`);
    await expect(pay).toHaveURL(/\/payments\/\d+$/);
  } finally {
    await pay.context().close();
  }
});
