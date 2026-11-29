import AxeBuilder from '@axe-core/playwright';
import { createApproverUser, createUser, expect, login, test, today } from './fixtures';

/*
 * An inactive requester's initials on the request list must meet colour
 * contrast. They were drawn at opacity .6 (2.99:1), which broke ux.spec's
 * axe check whenever such a request was listed.
 */
test('a list with an inactive requester passes colour contrast', async ({ adminPage, browser, runId }) => {
  test.setTimeout(120_000);
  const approver = await createApproverUser(adminPage, runId);
  const requester = await createUser(adminPage, 'Gone', runId, [/^Requester/]);
  const title = `Inactive contrast ${runId}`;

  const context = await browser.newContext({ viewport: adminPage.viewportSize() ?? undefined });
  try {
    const page = await context.newPage();
    await login(page, requester.email, requester.password);
    await page.goto('/requests/new?type=reimbursement');
    await page.getByLabel('Short title').fill(title);
    await page.locator('#project').selectOption({ label: 'Operations' });
    await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
    await page.locator('#head').selectOption({ index: 1 });
    await page.getByLabel('Amount').fill('320');
    await page.getByLabel('Expense date').fill(today());
    await page.getByLabel('Purpose').fill('Contrast check.');
    await page.getByLabel('Approver').selectOption({ label: approver.name });
    await page.getByRole('button', { name: 'Submit request' }).click();
    await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  } finally {
    await context.close();
  }

  // Deactivate the requester. Open requests ask for a confirmation first.
  await adminPage.goto(`/users?q=${encodeURIComponent(requester.email)}`);
  await adminPage.locator('tr', { hasText: requester.email }).getByRole('button', { name: 'Edit' }).click();
  const sheet = adminPage.locator('.overlay:not([hidden])');
  await sheet.getByRole('checkbox', { name: 'Active' }).uncheck();
  await sheet.getByRole('button', { name: 'Save user' }).click();
  const confirm = adminPage.locator('form input[name="confirm"]');
  if (await confirm.count()) {
    await confirm.check();
    await adminPage.getByRole('button', { name: 'Deactivate anyway' }).click();
  }

  await adminPage.goto(`/requests?scope=all&bucket=all&q=${encodeURIComponent(title)}`);
  const who = adminPage.locator('.who.is-inactive').first();
  await expect(who).toBeVisible();
  const report = await new AxeBuilder({ page: adminPage }).include('.who.is-inactive').withRules(['color-contrast']).analyze();
  expect(report.violations.flatMap(v => v.nodes.map(n => `${n.html}: ${n.failureSummary}`))).toEqual([]);
});
