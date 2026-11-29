import { test, expect, login, today, createApprovedRequest, createAccountsUser, approverFor } from './fixtures';
import type { Page } from '@playwright/test';

/*
 * Bug-hunt round 2, task FLOW, driven in the browser.
 * USR-02 / R2-17: a decision on a request that changed comes back on the
 * request page with the typed reason kept and what changed listed; a comment
 * does not make an open page stale.
 * USR-05 / USR-06: a hold waits on the requester (Needs me) until they answer,
 * and the Accounts queue offers "Read reply" only once there is one.
 */

async function raisePending(page: Page, title: string, approverName: string): Promise<number> {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill('6500');
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill('Rent for November.');
  await page.getByLabel('Approver').selectOption({ label: approverName });
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

test('a stale reject keeps the typed reason, and a comment does not stale the page', async ({ adminPage, runId, browser }) => {
  test.setTimeout(120_000);
  // An approved request makes the approver; the admin raises two more to them.
  await createApprovedRequest(adminPage, runId, { amount: '100.00' });
  const approver = approverFor(runId);
  const commented = await raisePending(adminPage, `Commented ${runId}`, approver.name);
  const edited = await raisePending(adminPage, `Edited ${runId}`, approver.name);

  const context = await browser.newContext();
  const mp = await context.newPage();
  await login(mp, approver.email, approver.password);
  const reason = 'This invoice duplicates last month and the rate is wrong; please talk to facilities first.';
  const reject = async (id: number) => {
    await mp.getByRole('button', { name: 'Reject' }).click();
    await mp.locator('#rj-reason').fill(reason);
    await mp.locator('#reject-sheet').getByRole('button', { name: 'Reject permanently' }).click();
  };

  // A comment arrives while the approver has the page open: the reject goes through.
  await mp.goto(`/requests/${commented}`);
  await adminPage.goto(`/requests/${commented}`);
  await adminPage.getByLabel('Add a comment').fill('Attaching the signed copy tomorrow.');
  await adminPage.getByRole('button', { name: 'Post comment' }).click();
  await reject(commented);
  await expect(mp).toHaveURL(/\/approvals$/);

  // An edit arrives: the reject is refused on the request page, reason kept.
  await mp.goto(`/requests/${edited}`);
  await adminPage.goto(`/requests/${edited}/edit`);
  await adminPage.getByLabel('Purpose').fill('Rent for November per the new lease.');
  await adminPage.getByRole('button', { name: /^Save and notify/ }).click();
  await expect(adminPage).toHaveURL(new RegExp(`/requests/${edited}$`));
  await reject(edited);
  await expect(mp).toHaveURL(new RegExp(`/requests/${edited}/reject$`));
  await expect(mp.getByText('What changed since you opened it')).toBeVisible();
  await expect(mp.locator('.alert.error')).toContainText(/this request changed/i);
  await expect(mp.locator('#reject-sheet'), 'the sheet stays shut so the changes are read first').toBeHidden();
  await expect(mp.locator('#rj-reason')).toHaveValue(reason);
  // Pressing Reject again opens the sheet with the reason, and it goes through.
  await mp.getByRole('button', { name: 'Reject' }).click();
  await expect(mp.locator('#rj-reason')).toHaveValue(reason);
  await mp.locator('#reject-sheet').getByRole('button', { name: 'Reject permanently' }).click();
  await expect(mp).toHaveURL(/\/approvals$/);
  await context.close();
});

test('a hold waits on the requester until they answer, then on Accounts', async ({ adminPage, runId, browser }) => {
  test.setTimeout(120_000);
  const { id, number } = await createApprovedRequest(adminPage, runId, { amount: '2500.00' });
  const accountant = await createAccountsUser(adminPage, runId);
  const context = await browser.newContext();
  const ap = await context.newPage();
  await login(ap, accountant.email, accountant.password);
  await ap.goto(`/requests/${id}`);
  await ap.getByRole('button', { name: 'Put on hold' }).click();
  await ap.locator('#hold-reason').fill('Please upload the stamped invoice copy.');
  await ap.locator('#hold-sheet').getByRole('button', { name: 'Put on hold' }).click();

  const holdRow = () => ap.locator('tr', { has: ap.locator(`a[href="/requests/${id}"]`) });
  await ap.goto(`/accounts-queue?tab=hold&q=${encodeURIComponent(number)}`);
  await expect(holdRow().getByRole('link', { name: 'Read reply' })).toHaveCount(0);

  // The requester (the admin) owes the answer.
  await adminPage.goto('/requests?bucket=needs-me');
  await expect(adminPage.locator('.rc-no', { hasText: number })).toHaveCount(1);
  await adminPage.goto(`/requests/${id}`);
  await adminPage.getByLabel('Add a comment').fill('Uploaded the stamped copy to the shared drive.');
  await adminPage.getByRole('button', { name: 'Post comment' }).click();
  await expect(adminPage.getByText('You have replied.')).toBeVisible();
  await adminPage.goto('/requests?bucket=needs-me');
  await expect(adminPage.locator('.rc-no', { hasText: number })).toHaveCount(0);

  // Accounts is told, and the queue offers the reply.
  await ap.goto('/notifications');
  await expect(ap.getByText(`answered the hold on ${number}`).first()).toBeVisible();
  await ap.goto(`/accounts-queue?tab=hold&q=${encodeURIComponent(number)}`);
  await expect(holdRow().getByRole('link', { name: 'Read reply' })).toBeVisible();
  await context.close();
});
