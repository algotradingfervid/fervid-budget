import { createApproverUser, expect, login, admin, test, today } from './fixtures';
import type { Browser, Page } from '@playwright/test';

/*
 * Journey fixes, task reqflow, driven in the browser.
 * V-req-07: Back after Submit, then Submit again, raises no second request,
 *           with JavaScript on and off.
 * V-req-06 / V-bud-16: scientific notation is refused on the request form
 *           and in the Budgets box.
 */

async function reqflowFill(page: Page, title: string, approverName: string, amount = '3480') {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  // Without JavaScript the head list is not narrowed to the project, so pick
  // one of Operations' own heads by its label.
  const head = await page.locator('#head option').filter({ hasText: /^Operations \// }).first().getAttribute('value');
  await page.locator('#head').selectOption(head!);
  await page.getByLabel('Amount').fill(amount);
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill(`Taxi for ${title}.`);
  await page.getByLabel('Approver').selectOption({ label: approverName });
}

async function reqflowCount(page: Page, title: string) {
  await page.goto(`/requests?bucket=all&q=${encodeURIComponent(title)}`);
  return page.locator('.rc-title', { hasText: title }).count();
}

async function reqflowNoJs(browser: Browser): Promise<Page> {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, javaScriptEnabled: false });
  const page = await context.newPage();
  await login(page, admin.email, admin.password);
  return page;
}

for (const js of [true, false]) {
  test(`Back then Submit raises no second request (JavaScript ${js ? 'on' : 'off'})`, async ({ adminPage, browser, runId }) => {
    const approver = await createApproverUser(adminPage, `${runId}${js ? 'j' : 'n'}`);
    const page = js ? adminPage : await reqflowNoJs(browser);
    const title = `Reqflow back ${js ? 'js' : 'nojs'} ${runId}`;
    await reqflowFill(page, title, approver.name);
    await page.getByRole('button', { name: 'Submit request' }).click();
    await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
    const first = Number(/\/requests\/(\d+)\//.exec(page.url())![1]);

    await page.goBack();
    await expect(page).toHaveURL(/\/requests\/new\?type=reimbursement/);
    // The browser may or may not restore what was typed; fill it as the
    // person sees it, then press Submit again.
    await reqflowFill(page, title, approver.name);
    await page.getByRole('button', { name: 'Submit request' }).click();
    await expect(page.locator('#recent-repeat')).toContainText('You already raised this request');
    await expect(page.locator(`#recent-repeat a[href="/requests/${first}"]`)).toBeVisible();
    expect(await reqflowCount(page, title)).toBe(1);
    if (!js) await page.context().close();
  });
}

test('scientific notation is refused on the request form and in the Budgets box', async ({ adminPage, runId }) => {
  const approver = await createApproverUser(adminPage, runId);
  const title = `Reqflow 2e5 ${runId}`;
  await reqflowFill(adminPage, title, approver.name, '2e5');
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage).toHaveURL(/\/requests\/new\?type=reimbursement/);
  await expect(adminPage.locator('.client-error-summary')).toBeVisible();
  expect(await reqflowCount(adminPage, title)).toBe(0);

  await adminPage.goto('/budgets');
  const box = adminPage.locator('input[name^="budget_"]:not([disabled])').first();
  await box.fill('1e6');
  await adminPage.getByRole('button', { name: /Save budgets/i }).click();
  await expect(adminPage.locator('.field-error').first()).toContainText('Enter the budget in rupees using digits');
});
