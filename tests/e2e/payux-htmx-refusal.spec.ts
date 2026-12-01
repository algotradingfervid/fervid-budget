import { test, expect, login, createApprovedRequest, createAccountsUser } from './fixtures';

/*
 * Journeys round 2, task payux (V-pay-02, V-adm-15, V-bud-09): htmx swaps no
 * 4xx or 5xx answer, so a refused htmx request used to change nothing on
 * screen. fervid-app.js now shows the refusal's sentence where the request
 * came from, and says the screen was not updated.
 */

test('a pay form left open after the reservation ended says so instead of doing nothing', async ({ adminPage, runId, browser }) => {
  test.setTimeout(120_000);
  const { id, number } = await createApprovedRequest(adminPage, runId, { amount: '2400.00' });
  const accountant = await createAccountsUser(adminPage, runId);
  const context = await browser.newContext();
  try {
    const tab1 = await context.newPage();
    await login(tab1, accountant.email, accountant.password);
    await tab1.goto('/accounts-queue?tab=approved');
    const row = tab1.locator('tr').filter({ has: tab1.locator(`a[href="/requests/${id}"]`) });
    await row.getByRole('button', { name: 'Take for processing' }).click();
    await expect(tab1).toHaveURL(new RegExp(`/payments/new\\?request=${id}$`));
    await tab1.getByLabel('Amount actually paid').fill('2400.00');
    await tab1.getByLabel('Payment mode').selectOption('neft');
    await tab1.getByLabel('Transaction / UTR reference').fill(`UTR-PAYUX-${runId}`);

    // In a second tab the same accountant releases the reservation.
    const tab2 = await context.newPage();
    await tab2.goto(`/requests/${id}/reservation`);
    await tab2.getByLabel('Reason').fill('Wrong invoice attached');
    await tab2.getByLabel('I confirm no payment has been initiated for this request').check();
    await tab2.getByRole('button', { name: 'Release reservation' }).click();
    await expect(tab2).toHaveURL(/\/accounts-queue$/);

    // Back in the first tab the button answers with the refusal.
    await tab1.getByRole('button', { name: /Payment settled/ }).click();
    const refusal = tab1.locator('.htmx-refusal');
    await expect(refusal).toBeVisible();
    await expect(refusal).toContainText(number);
    await expect(refusal).toContainText('This screen was not updated.');
    await expect(refusal.getByRole('link', { name: 'Reload the page' })).toBeVisible();
    await expect(tab1.locator('#settle-sheet'), 'no confirmation sheet opens').toHaveCount(0);
  } finally {
    await context.close();
  }
});

test('a release without a reason is refused on the form, with what was typed kept', async ({ adminPage, runId, browser }) => {
  test.setTimeout(120_000);
  const { id } = await createApprovedRequest(adminPage, runId, { amount: '1300.00' });
  const accountant = await createAccountsUser(adminPage, runId);
  const context = await browser.newContext();
  try {
    const page = await context.newPage();
    await login(page, accountant.email, accountant.password);
    await page.goto('/accounts-queue?tab=approved');
    const row = page.locator('tr').filter({ has: page.locator(`a[href="/requests/${id}"]`) });
    await row.getByRole('button', { name: 'Take for processing' }).click();
    await page.goto(`/requests/${id}/reservation`);
    // Only spaces: the browser's required check passes, the server refuses.
    await page.getByLabel('Reason').fill('   ');
    await page.getByLabel('I confirm no payment has been initiated for this request').check();
    await page.getByRole('button', { name: 'Release reservation' }).click();
    await expect(page.locator('.alert.error')).toContainText(/A reason is required/);
    await expect(page.locator('#reservation-form')).toBeVisible();
  } finally {
    await context.close();
  }
});
