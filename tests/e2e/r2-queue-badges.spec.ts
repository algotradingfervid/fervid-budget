import { test, expect, login, today, createApprovedRequest, approverFor } from './fixtures';

/**
 * Bug-hunt round 2, task QUEUE (USR-12, ruling R2-14): the sidebar Approvals
 * badge is everything /approvals says is waiting on the approver, including a
 * cancellation the requester asked for.
 */
test.describe('R2 QUEUE · nav badges equal their lists', () => {
  test.beforeEach(async ({}, testInfo) => {
    test.skip(testInfo.project.name !== 'chromium', 'Reads the desktop side nav.');
  });

  test('the Approvals badge counts a requested cancellation', async ({ adminPage, runId, browser }) => {
    test.setTimeout(90_000);
    // An approved request the admin raised, and the approver it was sent to.
    const { id } = await createApprovedRequest(adminPage, runId, { amount: '2500.00' });
    const approver = approverFor(runId);

    // A second request, still waiting to be approved.
    await adminPage.goto('/requests/new?type=reimbursement');
    await adminPage.getByLabel('Short title').fill(`Badge pending ${runId}`);
    await adminPage.locator('#project').selectOption({ label: 'Operations' });
    await adminPage.locator('#head').selectOption({ index: 1 });
    await adminPage.getByLabel('Amount').fill('1200');
    await adminPage.getByLabel('Expense date').fill(today());
    await adminPage.getByLabel('Purpose').fill('Courier charges for the site.');
    await adminPage.getByLabel('Approver').selectOption({ label: approver.name });
    await adminPage.getByRole('button', { name: 'Submit request' }).click();
    await expect(adminPage).toHaveURL(/\/requests\/\d+\/submitted$/);

    const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const page = await context.newPage();
    await login(page, approver.email, approver.password);
    const badge = () => page.locator('.side-nav a[href="/approvals"] .n');
    const tab = (label: string) => page.locator(`.segmented a:has-text("${label}") .n`);

    // Positive control: before any cancellation, the badge is the one to approve.
    await page.goto('/approvals');
    await expect(tab('To approve')).toHaveText('1');
    await expect(tab('Cancellations')).toHaveText('0');
    await expect(badge()).toHaveText('1');

    // The requester asks to cancel the approved request.
    await adminPage.goto(`/requests/${id}/cancel`);
    await adminPage.getByLabel('Reason').fill('The vendor withdrew the invoice.');
    await adminPage.getByRole('button', { name: 'Send cancellation request' }).click();
    await expect(adminPage.locator('.rh-status .pill.cancelreq')).toBeVisible();

    await page.goto('/approvals');
    await expect(tab('Cancellations')).toHaveText('1');
    const waiting = Number(await tab('To approve').innerText()) + Number(await tab('Cancellations').innerText()) +
      Number(await tab('Partial review').innerText());
    expect(waiting).toBe(2);
    await expect(badge(), 'the badge is everything the page says is waiting').toHaveText(String(waiting));
    await page.screenshot({ path: 'output/playwright/r2-queue/approvals-badge.png' });
    await context.close();
  });
});
