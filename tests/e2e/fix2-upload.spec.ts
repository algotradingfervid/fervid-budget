import { createApproverUser, expect, test, today } from './fixtures';
import type { Page } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

/*
 * Fix round 2, uploads (V-adm-07, V-adm-11).
 * A real invoice with a portal's page after %%EOF is attached and saved.
 * A file over the attachment limit is refused in the browser as soon as it is
 * chosen, before anything is uploaded, and the form keeps what was typed.
 */

async function uploadFillReimbursement(page: Page, title: string, approverName: string) {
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

test('a file over the limit is refused when chosen and a real portal PDF is accepted', async ({ adminPage, runId }) => {
  const approver = await createApproverUser(adminPage, runId);
  const title = `Upload ${runId}`;
  await uploadFillReimbursement(adminPage, title, approver.name);
  const file = adminPage.locator('#attachment');
  const maxMB = Number(await file.getAttribute('data-max-mb'));
  expect(maxMB).toBeGreaterThan(0);

  let posted = false;
  adminPage.on('request', (req) => {
    if (req.method() === 'POST' && new URL(req.url()).pathname === '/requests') posted = true;
  });
  await file.setInputFiles({ name: 'scan.pdf', mimeType: 'application/pdf', buffer: Buffer.alloc(maxMB * 1024 * 1024 + 1) });
  await expect(adminPage.locator('.client-field-error')).toContainText(`Files must be ${maxMB} MiB or smaller`);
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage).toHaveURL(/\/requests\/new/);
  expect(posted).toBe(false);
  await expect(adminPage.getByLabel('Short title')).toHaveValue(title);

  // Positive control: the real invoice a GST portal saved with its "Download
  // complete" page after %%EOF (V-adm-07) clears the message and is saved.
  const portal = readFileSync(join(process.cwd(), 'internal', 'app', 'testdata', 'upload', '10-trail-portal-html.pdf'));
  await file.setInputFiles({ name: `invoice-${runId}.pdf`, mimeType: 'application/pdf', buffer: portal });
  await expect(adminPage.locator('.client-field-error')).toHaveCount(0);
  await adminPage.getByRole('button', { name: 'Submit request' }).click();
  await expect(adminPage).toHaveURL(/\/requests\/\d+\/submitted$/);
  const id = Number(new URL(adminPage.url()).pathname.split('/')[2]);
  await adminPage.goto(`/requests/${id}`);
  await expect(adminPage.getByText(`invoice-${runId}.pdf`).first()).toBeVisible();
});
