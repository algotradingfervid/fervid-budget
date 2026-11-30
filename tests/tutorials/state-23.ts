import { expect, type Page } from '@playwright/test';
import * as story from './story';
import * as s23 from './story-23';
import { editUser, monthKey, postForm, signIn } from './state';
import { validProofPdf } from '../e2e/fixtures';

/**
 * Video 23, off camera, after companyAfter(page, 8): Priya turns on
 * "Accounts review before payment" and gives Suresh a default approver;
 * three vendor invoices are raised by their requesters and approved by their
 * managers; Suresh raises last month's TDS and Rajesh approves it. All four
 * then wait in Accounts review. Everything goes through the app's own screens.
 * The page is left signed in as Priya.
 */
export async function reviewQueueFor23(page: Page) {
  // Priya: the switch, and Rajesh as Suresh's approver.
  await page.goto('/configuration');
  await postForm(page, '/configuration/accounts-review', [['enabled', 'on']]);
  await editUser(page, story.person('suresh').name, async (sheet) => {
    await sheet.getByLabel('Default approver for their own requests').selectOption({ label: story.person(s23.sureshApprover).name });
  });

  for (const inv of s23.reviewInvoices) {
    await signInAs(page, inv.raisedBy);
    const id = await raiseInvoice23(page, inv);
    await signInAs(page, inv.approvedBy);
    await approve23(page, id, inv.amount);
  }

  await signInAs(page, s23.statutoryTds.raisedBy);
  const tdsId = await raiseStatutoryTds23(page);
  await signInAs(page, s23.statutoryTds.approvedBy);
  await approve23(page, tdsId, s23.statutoryTds.amount);

  await signIn(page, story.admin.email, story.admin.password);
}

async function signInAs(page: Page, key: string) {
  await signIn(page, story.person(key).email, story.teamPassword);
}

function daysAgo(n: number) {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

const pdf = (name: string) => ({ name, mimeType: 'application/pdf', buffer: Buffer.from(validProofPdf) });

async function raiseInvoice23(page: Page, inv: s23.ReviewInvoice) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.getByLabel('Short title').fill(inv.shortTitle);
  await page.locator('#project').selectOption({ label: inv.project });
  await expect(page.locator('#head option', { hasText: `${inv.project} / ${inv.head}` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${inv.project} / ${inv.head}` });
  await page.locator('#vendor').pressSequentially(inv.vendor.slice(0, 8));
  await page.locator('#vendor-options .co[data-id]', { hasText: inv.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#amount').fill(String(inv.amount));
  await page.getByLabel('Invoice number').fill(inv.invoiceNo);
  await page.getByLabel('Invoice date').fill(daysAgo(inv.invoiceDaysAgo));
  await page.getByLabel('Purpose').fill(inv.purpose);
  await page.locator('#attachment').setInputFiles(pdf(inv.attachmentName));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${inv.shortTitle}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

async function raiseStatutoryTds23(page: Page) {
  const t = s23.statutoryTds;
  await page.goto('/requests/new?type=statutory');
  const swapped = page.waitForResponse((r) => r.url().includes('/requests/new/statutory-fields'));
  await page.getByLabel('Category').selectOption(t.categoryValue);
  await swapped;
  await page.waitForTimeout(200);
  await page.getByLabel('Period').fill(monthKey(-1));
  await page.getByLabel('Due by').fill(`${monthKey(0)}-07`);
  await page.locator('#amount').fill(String(t.amount));
  await page.getByLabel('Purpose').fill(t.purpose);
  await page.locator('#attachment').setInputFiles(pdf(t.attachmentName));
  await page.getByRole('button', { name: 'Submit for approval' }).click();
  await expect(page, 'raise the TDS statutory request').toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

async function approve23(page: Page, id: number, amount: number) {
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve / }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByLabel('Amount approved').fill(String(amount));
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve request ${id}`).toHaveURL(/\/approvals$/);
}
