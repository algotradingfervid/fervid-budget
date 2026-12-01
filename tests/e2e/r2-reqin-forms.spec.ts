import { createApproverUser, expect, pdfUpload, test, today } from './fixtures';
import type { Page } from '@playwright/test';

/*
 * Round-2 REQIN fixes on the new-request form, driven in the browser.
 * DAT-01: posting one form twice raises one request.
 * USR-04: a refused form says which chosen file it did not keep.
 */

async function fillReimbursement(page: Page, title: string, approverName: string) {
  await page.goto('/requests/new?type=reimbursement');
  await page.getByLabel('Short title').fill(title);
  await page.locator('#project').selectOption({ label: 'Operations' });
  await expect(page.locator('#head option').filter({ hasNotText: 'Operations /' })).toHaveCount(1);
  await page.locator('#head').selectOption({ index: 1 });
  await page.getByLabel('Amount').fill('450');
  await page.getByLabel('Expense date').fill(today());
  await page.getByLabel('Purpose').fill(`Site visit for ${title}.`);
  await page.getByLabel('Approver').selectOption({ label: approverName });
}

test('one new-request form posted twice raises one request', async ({ adminPage, runId }) => {
  const approver = await createApproverUser(adminPage, runId);
  const title = `R2 double ${runId}`;
  await fillReimbursement(adminPage, title, approver.name);
  // The form as the browser would send it, posted twice: a double click, a
  // retried request, or the same form open in two tabs.
  const posts = await adminPage.locator('form[action="/requests"]').evaluate(async (form: HTMLFormElement) => {
    const send = () => fetch('/requests', { method: 'POST', body: new FormData(form), redirect: 'manual' }).then((r) => r.type);
    return Promise.all([send(), send()]);
  });
  expect(posts).toEqual(['opaqueredirect', 'opaqueredirect']);
  await adminPage.goto(`/requests?bucket=all&q=${encodeURIComponent(title)}`);
  await expect(adminPage.locator('.rc-title', { hasText: title })).toHaveCount(1);

  // Positive control: a second, freshly opened form raises a second request
  // once the requester confirms it is a separate one (V-req-07).
  await fillReimbursement(adminPage, title, approver.name);
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage.locator('#recent-repeat')).toContainText('You already raised this request');
  await adminPage.getByLabel('This is a separate request').check();
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage).toHaveURL(/\/requests\/\d+\/submitted$/);
  await adminPage.goto(`/requests?bucket=all&q=${encodeURIComponent(title)}`);
  await expect(adminPage.locator('.rc-title', { hasText: title })).toHaveCount(2);
});

test('a refused form names the file it did not keep', async ({ adminPage, runId }) => {
  const approver = await createApproverUser(adminPage, runId);
  await fillReimbursement(adminPage, `R2 file ${runId}`, approver.name);
  // A required-by date in the past is refused by the server (R2-8).
  await adminPage.locator('#needed-by').fill('2020-01-01');
  await adminPage.locator('#attachment').setInputFiles(pdfUpload(`bill-${runId}.pdf`));
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage.locator('.alert.error')).toContainText('needed-by date must be between today and five years from today');
  await expect(adminPage.getByRole('alert').filter({ hasText: `“bill-${runId}.pdf” was not saved` })).toBeVisible();
  // What was typed is kept.
  await expect(adminPage.getByLabel('Short title')).toHaveValue(`R2 file ${runId}`);

  // Positive control: with the date fixed and the file chosen again, it submits with the file.
  await adminPage.locator('#needed-by').fill(today());
  await adminPage.locator('#attachment').setInputFiles(pdfUpload(`bill-${runId}.pdf`));
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(adminPage.url()).pathname.split('/')[2]);
  await adminPage.goto(`/requests/${id}`);
  await expect(adminPage.getByText(`bill-${runId}.pdf`).first()).toBeVisible();
});
