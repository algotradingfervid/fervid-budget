import { expect, type Page } from '@playwright/test';
import * as story from './story';
import { companyAfter, signIn } from './state';
import { pdfUpload } from '../e2e/fixtures';

/**
 * Video 31 (correcting a payment) — off camera, three vendor invoices are
 * raised through the real request form and approved in full by each
 * requester's default approver. Meera then pays the first one in full through
 * the real pay screen, with a deliberate mistake: two digits of the bank's
 * transaction reference swapped. The other two stay in her queue. The values
 * are video 31's own; story.ts is not changed.
 */

export type Raised = {
  key: string;
  raisedBy: string;
  project: string;
  head: string;
  vendor: string;
  /** Typed into the vendor search to find `vendor`. */
  vendorSearch: string;
  shortTitle: string;
  purpose: string;
  invoiceNo: string;
  amount: number;
  invoiceDaysAgo: number;
  neededInDays: number;
};

/** Raised in this order, so the queue (oldest approval first) lists them the same way. */
export const raised: Raised[] = [
  {
    key: 'steel',
    raisedBy: 'vikram',
    project: 'Pune Metro Package 4',
    head: 'Cement and steel',
    vendor: 'Deccan Cement and Steel Traders',
    vendorSearch: 'Deccan',
    shortTitle: 'TMT steel bars for pier P-15',
    purpose: '12 tonnes of Fe 500D TMT bars for the P-15 pier cage.',
    invoiceNo: 'DCST/2026/1242',
    amount: 472000,
    invoiceDaysAgo: 4,
    neededInDays: 3
  },
  {
    key: 'excavator',
    raisedBy: 'farhan',
    project: 'Nashik Highway Widening',
    head: 'Machinery hire',
    vendor: 'Sahyadri Earthmovers',
    vendorSearch: 'Sahyadri',
    shortTitle: 'Excavator hire, chainage 12 to 14 km',
    purpose: 'Two excavators for 20 days, for the cutting between chainage 12 and 14 km.',
    invoiceNo: 'SE/26-27/0318',
    amount: 360000,
    invoiceDaysAgo: 3,
    neededInDays: 5
  },
  {
    key: 'audit',
    raisedBy: 'kavya',
    project: 'Head Office',
    head: 'Professional fees',
    vendor: 'Kulkarni and Associates',
    vendorSearch: 'Kulkarni',
    shortTitle: 'Internal audit fees, first half-year',
    purpose: 'Internal audit of the first half-year, as per the engagement letter.',
    invoiceNo: 'KA/2026/207',
    amount: 59000,
    invoiceDaysAgo: 2,
    neededInDays: 7
  }
];

export const raisedRequest = (key: string) => {
  const q = raised.find((x) => x.key === key);
  if (!q) throw new Error(`state-31: no request "${key}"`);
  return q;
};

export const video31 = {
  /** Paid off camera, in full, by NEFT, with two digits of the reference swapped. */
  wrong: { key: 'steel', mode: 'NEFT', typedUtr: 'HDFCN26334104270', rightUtr: 'HDFCN26334104720' },
  /** Paid on camera: the amount is first typed one zero short, caught on the confirm sheet. */
  caught: { key: 'audit', mode: 'NEFT', utr: 'SBINN26335059000', slip: 5900 }
};

/** "YYYY-MM-DD", `days` from today, in local time. */
export function dayFromToday(days: number) {
  const d = new Date();
  d.setDate(d.getDate() + days);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

async function raise(page: Page, q: Raised) {
  const who = story.person(q.raisedBy);
  await signIn(page, who.email, story.teamPassword);
  await page.goto('/requests/new?type=vendor_invoice');
  await page.locator('#short-title').fill(q.shortTitle);
  await page.locator('#project').selectOption({ label: q.project });
  await expect(page.locator('#head option').filter({ hasNotText: `${q.project} /` })).toHaveCount(1);
  await page.locator('#head').selectOption({ label: `${q.project} / ${q.head}` });
  await page.locator('#amount').fill(String(q.amount));
  await page.locator('#vendor').fill(q.vendorSearch);
  await page.locator('#vendor-options .co', { hasText: q.vendor }).first().click();
  await expect(page.locator('#vendor-id')).not.toHaveValue('');
  await page.locator('#invoice-no').fill(q.invoiceNo);
  await page.locator('#invoice-date').fill(dayFromToday(-q.invoiceDaysAgo));
  await page.locator('#needed-by').fill(dayFromToday(q.neededInDays));
  await page.locator('#purpose').fill(q.purpose);
  await page.locator('#attachment').setInputFiles(pdfUpload(`Invoice ${q.invoiceNo.replace(/\//g, '-')}.pdf`));
  await page.getByRole('button', { name: 'Submit request' }).click();
  await expect(page, `raise "${q.shortTitle}"`).toHaveURL(/\/requests\/\d+\/submitted$/);
  return Number(/\/requests\/(\d+)\//.exec(page.url())![1]);
}

async function approve(page: Page, q: Raised, id: number) {
  const approver = story.person(story.person(q.raisedBy).approver!);
  await signIn(page, approver.email, story.teamPassword);
  await page.goto(`/requests/${id}`);
  await page.getByRole('button', { name: /^Approve ₹/ }).click();
  const sheet = page.locator('#approve-sheet');
  await expect(sheet).toBeVisible();
  await sheet.getByRole('button', { name: 'Approve request' }).click();
  await expect(page, `approve "${q.shortTitle}"`).toHaveURL(/\/approvals$/);
}

/** Meera pays the steel bill in full, through the queue, with the reference mistyped. */
async function payWithMistake(page: Page) {
  const q = raisedRequest(video31.wrong.key);
  const meera = story.person('meera');
  await signIn(page, meera.email, story.teamPassword);
  await page.goto('/accounts-queue');
  await page.locator('main tbody tr', { hasText: q.vendor }).getByRole('button', { name: 'Take for processing' }).click();
  await expect(page.getByRole('heading', { name: 'Record the payment' })).toBeVisible();
  await page.getByLabel('Payment mode').selectOption({ label: video31.wrong.mode });
  await page.getByLabel('Transaction / UTR reference').fill(video31.wrong.typedUtr);
  await page.getByRole('button', { name: /Payment settled/ }).click();
  const sheet = page.locator('.overlay .sheet');
  await expect(sheet).toBeVisible();
  await expect(sheet.locator('input[name="settlement"][value="settled"]')).toBeChecked();
  await sheet.getByRole('button', { name: 'Confirm and save payment' }).click();
  await expect(page).toHaveURL(/\/payments\/\d+$/);
  await expect(page.getByText('Payment saved. The request is completed.')).toBeVisible();
}

/** The company as video 8 leaves it, three approved requests, one paid with a wrong reference. Left signed in as Priya. */
export async function companyForVideo31(page: Page) {
  await companyAfter(page, 8);
  for (const q of raised) await approve(page, q, await raise(page, q));
  await payWithMistake(page);
  await signIn(page, story.admin.email, story.admin.password);
}
