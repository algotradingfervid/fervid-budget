import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 22 — Anita's approvals, built off camera on top of companyAfter(page, 8).
 * Vikram (approver Anita) raises three requests through the real form:
 *   - toApprove:  a normal request Anita approves on camera;
 *   - toReturn:   one whose amount does not match its invoice, which she sends back;
 *   - verbal:     an urgent one Meera pays on Anita's phone approval, so Anita
 *                 records her approval on camera.
 * Values for this video only; the story company is story.ts.
 */

export type Raise = {
  key: string;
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
  urgentReason?: string;
};

const pune = story.projects[0].name;

export const toApprove: Raise = {
  key: 'approve',
  project: pune,
  head: 'Equipment hire',
  vendorSearch: 'Sahyadri',
  vendor: 'Sahyadri Earthmovers',
  shortTitle: 'JCB hire for P-15 excavation',
  purpose: 'One JCB with operator for six days to dig the P-15 pier foundation.',
  invoiceNo: 'SE/26/0412',
  invoiceDaysAgo: 2,
  amount: 72000,
  attachmentName: 'Sahyadri invoice SE-26-0412.pdf'
};

export const toReturn: Raise = {
  key: 'return',
  project: pune,
  head: 'Cement and steel',
  vendorSearch: 'Deccan',
  vendor: 'Deccan Cement and Steel Traders',
  shortTitle: 'TMT steel bars for pier P-16',
  purpose: '12 tonnes of 16 mm TMT bars for the P-16 pier cage.',
  invoiceNo: 'DCST/2026/1204',
  invoiceDaysAgo: 1,
  amount: 840000,
  attachmentName: 'Deccan quotation DCST-2026-1204.pdf'
};

export const verbal: Raise = {
  key: 'verbal',
  project: pune,
  head: 'Equipment hire',
  vendorSearch: 'Sahyadri',
  vendor: 'Sahyadri Earthmovers',
  shortTitle: 'Generator hire for night pour',
  purpose: 'A 125 kVA generator for the P-14 night concrete pour.',
  invoiceNo: 'SE/26/0419',
  invoiceDaysAgo: 0,
  amount: 38000,
  attachmentName: 'Sahyadri invoice SE-26-0419.pdf',
  urgentReason: 'Night pour tonight, and the site power is down.'
};

/** What Anita types when she sends toReturn back. */
export const returnReason = 'This is a quotation. Please attach the final invoice and check the amount.';

/** Anita's note when she records her phone approval. */
export const recordNote = 'Confirmed. I approved this by phone.';

/** The bank reference of Meera's payment. */
export const verbalUtr = 'HDFCN26334080419';

/** How Anita gave her go-ahead for the urgent request, as Meera records it. */
export const verbalNote = 'Anita approved by phone from the client meeting.';

function dayAgo(days: number) {
  const d = new Date();
  d.setDate(d.getDate() - days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** Raises one request through the form, signed in as its requester. */
async function raise(page: Page, r: Raise) {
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
  if (r.urgentReason) {
    await page.locator('input[name="urgent"]').first().check();
    await page.locator('#urgency-reason').fill(r.urgentReason);
  }
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise ${r.shortTitle}`).toHaveURL(/\/requests\/\d+\/submitted$/);
}

/**
 * Meera pays the urgent request on Anita's verbal approval (a phone call
 * today), then records the payment in full, as video 8 does for a normal one.
 */
async function payOnVerbal(page: Page) {
  await page.goto('/accounts-queue?tab=verbal');
  const card = page.locator('.req-card, tr', { hasText: verbal.shortTitle }).first();
  await card.getByRole('link', { name: 'Pay on verbal approval' }).or(card.getByRole('button', { name: 'Pay on verbal approval' })).first().click();
  const sheet = page.locator('#pay-verbal-sheet');
  await expect(sheet).toBeVisible();
  await sheet.locator('#verbal_how').selectOption('phone');
  await sheet.locator('#verbal_on').fill(dayAgo(0));
  await sheet.locator('#verbal_note').fill(verbalNote);
  await sheet.locator('input[name="checked"]').check();
  await sheet.getByRole('button', { name: 'Pay on verbal approval' }).click();
  await expect(page.getByText('Reserved by you')).toBeVisible();
  await page.getByLabel('Payment mode').selectOption({ label: 'NEFT' });
  await page.getByLabel('Transaction / UTR reference').fill(verbalUtr);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const confirm = page.locator('.overlay .sheet');
  await expect(confirm).toBeVisible();
  await confirm.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);
}

export async function afterState22(page: Page) {
  const vikram = story.person('vikram');
  await signIn(page, vikram.email, story.teamPassword);
  for (const r of [toApprove, toReturn, verbal]) await raise(page, r);
  const meera = story.person('meera');
  await signIn(page, meera.email, story.teamPassword);
  await payOnVerbal(page);
}
