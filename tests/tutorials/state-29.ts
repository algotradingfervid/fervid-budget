import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { postForm, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 29 — Vikram's sent-back requests, built off camera on top of
 * companyAfter(page, 8), through the app's own screens:
 *   - Priya turns on "Accounts review before payment";
 *   - Vikram (approver Anita) raises three vendor invoice payments;
 *   - Anita returns `toFix` for correction, rejects `toReraise`, and approves
 *     `toReview`, which goes to Accounts review;
 *   - Suresh (Accounts Manager) sends `toReview` back to Anita with a comment.
 * Values for this video only; the story company is story.ts.
 */

export type Raise29 = {
  project: string;
  head: string;
  vendorSearch: string;
  vendor: string;
  shortTitle: string;
  purpose: string;
  invoiceNo: string;
  invoiceDaysAgo: number;
  amount: number;
  attachmentName: string;
};

const pune = story.projects[0].name;

/** Returned for correction by Anita; Vikram fixes it on camera. */
export const toFix: Raise29 = {
  project: pune,
  head: 'Equipment hire',
  vendorSearch: 'Sahyadri',
  vendor: 'Sahyadri Earthmovers',
  shortTitle: 'Scaffolding hire for pier P-17',
  purpose: 'Steel scaffolding with erection, for two weeks, for the P-17 pier cap.',
  invoiceNo: 'SE/26/0431',
  invoiceDaysAgo: 2,
  amount: 45000,
  attachmentName: 'Sahyadri quotation SE-26-0431.pdf'
};

/** Anita's reason for returning toFix. */
export const fixReason = 'This is the quotation. Please attach the final invoice. The invoice is for ₹48,000.';

/** What Vikram changes on camera. */
export const fixedAmount = 48000;
export const fixedAttachment = 'Sahyadri invoice SE-26-0431.pdf';

/** Approved by Anita, then sent back from Accounts review by Suresh. */
export const toReview: Raise29 = {
  project: pune,
  head: 'Cement and steel',
  vendorSearch: 'Deccan',
  vendor: 'Deccan Cement and Steel Traders',
  shortTitle: 'Binding wire for pier P-18',
  purpose: 'Two tonnes of binding wire for the P-18 reinforcement cage.',
  invoiceNo: 'DCST/2026/1261',
  invoiceDaysAgo: 3,
  amount: 36000,
  attachmentName: 'Deccan invoice DCST-2026-1261.pdf'
};

/** Suresh's comment when he sends toReview back. */
export const reviewComment = 'The invoice has no GST number on it. Please get a corrected invoice from Deccan.';

/** Rejected by Anita; Vikram raises it again on camera. */
export const toReraise: Raise29 = {
  project: pune,
  head: 'Equipment hire',
  vendorSearch: 'Sahyadri',
  vendor: 'Sahyadri Earthmovers',
  shortTitle: 'Crane hire for P-19 girder lift',
  purpose: 'A 100-tonne crane with operator for two days, to lift the P-19 girders.',
  invoiceNo: 'SE/26/0436',
  invoiceDaysAgo: 1,
  amount: 120000,
  attachmentName: 'Sahyadri invoice SE-26-0436.pdf'
};

/** Anita's reason for rejecting toReraise. */
export const rejectReason = 'The client has put the P-19 girder lift on hold. We will not hire the crane this month.';

function dayAgo(days: number) {
  const d = new Date();
  d.setDate(d.getDate() - days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** Raises one request through the form, signed in as its requester; returns its id. */
async function raise29(page: Page, r: Raise29) {
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(r.shortTitle);
  await page.locator('#project').selectOption({ label: r.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${r.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${r.project} / ${r.head}` });
  await page.locator('#amount').fill(String(r.amount));
  await page.locator('#vendor').fill(r.vendorSearch);
  await page.locator('#vendor-options .co', { hasText: r.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(r.invoiceNo);
  await page.locator('#invoice-date').fill(dayAgo(r.invoiceDaysAgo));
  await page.locator('#purpose').fill(r.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(r.attachmentName));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${r.shortTitle}`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(new URL(page.url()).pathname.split('/')[2]);
}

/** Opens a decision sheet on the request page, fills it and sends it. */
async function decide29(page: Page, id: number, button: RegExp, sheetId: string, fill: (sheet: ReturnType<Page['locator']>) => Promise<void>, submit: string) {
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: button }).click();
  const sheet = page.locator(`#${sheetId}`);
  await expect(sheet).toBeVisible();
  await fill(sheet);
  await sheet.getByRole('button', { name: submit }).click();
  await expect(page, `${submit} on request ${id}`).toHaveURL(/\/approvals$/);
}

export async function afterState29(page: Page) {
  // Priya (signed in by companyAfter): Accounts review before payment.
  await page.goto('/configuration');
  await postForm(page, '/configuration/accounts-review', [['enabled', 'on']]);

  await signIn(page, story.person('vikram').email, story.teamPassword);
  const reviewId = await raise29(page, toReview);
  const reraiseId = await raise29(page, toReraise);
  const fixId = await raise29(page, toFix);

  await signIn(page, story.person('anita').email, story.teamPassword);
  await decide29(page, reviewId, /^Approve ₹/, 'approve-sheet', async () => {}, 'Approve request');
  await decide29(page, reraiseId, /^Reject$/, 'reject-sheet', (s) => s.locator('#rj-reason').fill(rejectReason), 'Reject permanently');
  await decide29(page, fixId, /^Return for correction$/, 'return-sheet', (s) => s.locator('#rt-reason').fill(fixReason), 'Return request');

  await signIn(page, story.person('suresh').email, story.teamPassword);
  await page.goto(`/requests/${reviewId}/accounts-review`);
  await page.getByRole('button', { name: 'Send back' }).first().click();
  const sheet = page.locator('#send-back-sheet');
  await expect(sheet).toBeVisible();
  await sheet.locator('#sb-comment').fill(reviewComment);
  await sheet.getByRole('button', { name: 'Send back' }).click();
  await expect(page, 'Suresh sends it back').not.toHaveURL(/accounts-review$/);
}
